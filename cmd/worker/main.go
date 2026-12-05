package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/soumyadeepSaha/aegisVM/internal/adapters/postgres"
	"github.com/soumyadeepSaha/aegisVM/internal/adapters/runtime/simulator"
	applicationbilling "github.com/soumyadeepSaha/aegisVM/internal/application/billing"
	"github.com/soumyadeepSaha/aegisVM/internal/application/jobs"
	applicationlifecycle "github.com/soumyadeepSaha/aegisVM/internal/application/lifecycle"
	"github.com/soumyadeepSaha/aegisVM/internal/application/provisioning"
	"github.com/soumyadeepSaha/aegisVM/internal/application/reconciliation"
	"log"
	"net/url"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

const (
	reconciliationInterval  = 30 * time.Second
	reconciliationBatchSize = 100

	billingInterval  = 1 * time.Minute
	billingBatchSize = 100
)

func envOrDefault(key, fallback string) string {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	return value
}

func run() error {
	// 1. Load database configuration.
	password := os.Getenv("POSTGRES_PASSWORD")
	if password == "" {
		return fmt.Errorf("POSTGRES_PASSWORD is not set")
	}

	user := envOrDefault("POSTGRES_USER", "aegisvm")
	database := envOrDefault("POSTGRES_DB", "aegisvm")
	host := envOrDefault("POSTGRES_HOST", "127.0.0.1")
	port := envOrDefault("POSTGRES_PORT", "5433")

	// 2. Build PostgreSQL connection URL.
	connectionURL := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(user, password),
		Host:   host + ":" + port,
		Path:   "/" + database,
	}

	query := url.Values{}
	query.Set("sslmode", "disable")
	connectionURL.RawQuery = query.Encode()

	// 3. Initialize PostgreSQL.
	dbCtx, dbCancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)

	pool, err := postgres.NewPool(dbCtx, connectionURL.String())
	dbCancel()

	if err != nil {
		return fmt.Errorf("initialize PostgreSQL: %w", err)
	}
	defer pool.Close()

	log.Println("Connected to PostgreSQL")

	// 4. Initialize application dependencies.
	jobRepository := postgres.NewJobRepository(pool)
	vmRepository := postgres.NewVMRepository(pool)
	billingRepository := postgres.NewBillingRepository(pool)

	runtimeAdapter := simulator.New()

	// 5. Create the VM provisioning handler.
	createVMHandler, err := provisioning.NewCreateVMHandler(
		vmRepository,
		runtimeAdapter,
	)
	if err != nil {
		return fmt.Errorf("initialize VM provisioning handler: %w", err)
	}

	stopVMHandler, err := applicationlifecycle.NewStopVMHandler(
		vmRepository,
		runtimeAdapter,
	)
	if err != nil {
		return fmt.Errorf("initialize VM stop handler: %w", err)
	}

	dispatcher, err := jobs.NewDispatcher(map[jobs.JobType]jobs.Handler{
		jobs.JobTypeCreateVM: createVMHandler,
		jobs.JobTypeStopVM:   stopVMHandler,
	})
	if err != nil {
		return fmt.Errorf("initialize job dispatcher: %w", err)
	}

	// 6. Initialize the reconciliation service.
	reconciliationService, err := reconciliation.NewService(
		vmRepository,
		runtimeAdapter,
		reconciliationBatchSize,
	)
	if err != nil {
		return fmt.Errorf("initialize reconciliation service: %w", err)
	}

	// 7. Initialize the billing service.
	billingService, err := applicationbilling.NewService(
		billingRepository,
		billingBatchSize,
	)
	if err != nil {
		return fmt.Errorf("initialize billing service: %w", err)
	}

	// 8. Generate a worker identity.
	hostname, err := os.Hostname()
	if err != nil {
		return fmt.Errorf("get hostname: %w", err)
	}

	defaultWorkerID := fmt.Sprintf(
		"%s-%d",
		hostname,
		os.Getpid(),
	)

	workerID := envOrDefault(
		"AEGISVM_WORKER_ID",
		defaultWorkerID,
	)

	// 9. Configure the job processor.
	processorConfig := jobs.ProcessorConfig{
		WorkerID:          workerID,
		LeaseDuration:     30 * time.Second,
		HeartbeatInterval: 10 * time.Second,
		PollInterval:      1 * time.Second,
		RetryBaseDelay:    1 * time.Second,
		RetryMaxDelay:     1 * time.Minute,
	}

	processor, err := jobs.NewProcessor(
		jobRepository,
		dispatcher,
		processorConfig,
	)
	if err != nil {
		return fmt.Errorf("initialize job processor: %w", err)
	}

	log.Printf("AegisVM worker started: %s", workerID)

	// 10. Handle graceful shutdown.
	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	// 11. Start independent background schedulers.
	var backgroundWG sync.WaitGroup

	backgroundWG.Add(2)

	go func() {
		defer backgroundWG.Done()

		runReconciliation(
			ctx,
			reconciliationService,
			reconciliationInterval,
		)
	}()

	go func() {
		defer backgroundWG.Done()

		runBilling(
			ctx,
			billingService,
			billingInterval,
		)
	}()

	// 12. Continuously poll and process VM jobs.
	for {
		if ctx.Err() != nil {
			break
		}

		processed, err := processor.ProcessOne(ctx)

		if err != nil {
			if errors.Is(err, context.Canceled) && ctx.Err() != nil {
				break
			}

			log.Printf("Job processing error: %v", err)

			if !waitForPoll(ctx, processorConfig.PollInterval) {
				break
			}

			continue
		}

		if !processed {
			if !waitForPoll(ctx, processorConfig.PollInterval) {
				break
			}

			continue
		}

		log.Println("Job processed successfully")
	}

	// 13. Wait for both schedulers before closing PostgreSQL.
	log.Println("AegisVM worker shutting down")

	backgroundWG.Wait()

	log.Println("All background schedulers stopped")

	return nil
}

// runReconciliation periodically scans VMs independently
// of the job processor.
func runReconciliation(
	ctx context.Context,
	service *reconciliation.Service,
	interval time.Duration,
) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	log.Printf(
		"Reconciliation scheduler started: interval=%s",
		interval,
	)

	// Run once immediately when the worker starts.
	reconcileOnce(ctx, service)

	for {
		select {
		case <-ctx.Done():
			log.Println("Reconciliation scheduler shutting down")
			return

		case <-ticker.C:
			reconcileOnce(ctx, service)
		}
	}
}

// reconcileOnce executes one complete reconciliation scan.
func reconcileOnce(
	ctx context.Context,
	service *reconciliation.Service,
) {
	results, err := service.Reconcile(ctx)

	if err != nil {
		if ctx.Err() != nil {
			return
		}

		log.Printf("Reconciliation scan failed: %v", err)
		return
	}

	var (
		healthy              int
		driftDetected        int
		runtimeMissing       int
		inspectionErrors     int
		transitionIncomplete int
	)

	for _, result := range results {
		switch result.Status {
		case reconciliation.StatusHealthy:
			healthy++

		case reconciliation.StatusDriftDetected:
			driftDetected++

			log.Printf(
				"RECONCILIATION DRIFT: VM=%s desired=%s observed=%s details=%s",
				result.VMID,
				result.DesiredState,
				result.ObservedState,
				result.Details,
			)

		case reconciliation.StatusRuntimeMissing:
			runtimeMissing++

			log.Printf(
				"RUNTIME MISSING: VM=%s desired=%s details=%s",
				result.VMID,
				result.DesiredState,
				result.Details,
			)

		case reconciliation.StatusInspectionError:
			inspectionErrors++

			log.Printf(
				"RUNTIME INSPECTION ERROR: VM=%s error=%v",
				result.VMID,
				result.Err,
			)

		case reconciliation.StatusTransitionIncomplete:
			transitionIncomplete++

			log.Printf(
				"INCOMPLETE VM TRANSITION: VM=%s desired=%s observed=%s details=%s",
				result.VMID,
				result.DesiredState,
				result.ObservedState,
				result.Details,
			)
		}
	}

	log.Printf(
		"Reconciliation scan completed: total=%d healthy=%d drift=%d missing=%d inspection_errors=%d transition_incomplete=%d",
		len(results),
		healthy,
		driftDetected,
		runtimeMissing,
		inspectionErrors,
		transitionIncomplete,
	)
}

// runBilling periodically processes completed hourly usage intervals.
//
// Billing runs independently of VM provisioning and reconciliation.
// Repeated execution is safe because the billing ledger enforces
// unique tenant/session/hour identity.
func runBilling(
	ctx context.Context,
	service *applicationbilling.Service,
	interval time.Duration,
) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	log.Printf(
		"Billing scheduler started: interval=%s",
		interval,
	)

	// Process existing completed intervals immediately at startup.
	billOnce(ctx, service)

	for {
		select {
		case <-ctx.Done():
			log.Println("Billing scheduler shutting down")
			return

		case <-ticker.C:
			billOnce(ctx, service)
		}
	}
}

// billOnce executes one complete billing run.
func billOnce(
	ctx context.Context,
	service *applicationbilling.Service,
) {
	runAt := time.Now().UTC()

	summary, err := service.Run(ctx, runAt)

	if err != nil {
		if ctx.Err() != nil {
			return
		}

		log.Printf("Billing run failed: %v", err)
		return
	}

	log.Printf(
		"Billing run completed: intervals_examined=%d entries_created=%d entries_skipped=%d completed_through=%s",
		summary.IntervalsExamined,
		summary.EntriesCreated,
		summary.EntriesSkipped,
		runAt.Truncate(time.Hour).Format(time.RFC3339),
	)
}

// waitForPoll waits for the next polling cycle or shutdown signal.
func waitForPoll(ctx context.Context, interval time.Duration) bool {
	timer := time.NewTimer(interval)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
