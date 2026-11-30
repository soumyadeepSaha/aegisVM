package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/soumyadeepSaha/aegisVM/internal/adapters/postgres"
	"github.com/soumyadeepSaha/aegisVM/internal/adapters/runtime/simulator"
	"github.com/soumyadeepSaha/aegisVM/internal/application/jobs"
	"github.com/soumyadeepSaha/aegisVM/internal/application/provisioning"
	"github.com/soumyadeepSaha/aegisVM/internal/application/reconciliation"
)

const (
	reconciliationInterval  = 30 * time.Second
	reconciliationBatchSize = 100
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

	runtimeAdapter := simulator.New()

	// 5. Create the VM provisioning handler.
	createVMHandler, err := provisioning.NewCreateVMHandler(
		vmRepository,
		runtimeAdapter,
	)
	if err != nil {
		return fmt.Errorf("initialize VM provisioning handler: %w", err)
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

	// 7. Generate a worker identity.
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

	// 8. Configure the job processor.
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
		createVMHandler,
		processorConfig,
	)
	if err != nil {
		return fmt.Errorf("initialize job processor: %w", err)
	}

	log.Printf("AegisVM worker started: %s", workerID)

	// 9. Handle graceful shutdown.
	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	// 10. Start reconciliation independently.
	var reconciliationWG sync.WaitGroup

	reconciliationWG.Add(1)

	go func() {
		defer reconciliationWG.Done()

		runReconciliation(
			ctx,
			reconciliationService,
			reconciliationInterval,
		)
	}()

	// 11. Continuously poll and process jobs.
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

	// 12. Wait for reconciliation to finish before closing PostgreSQL.
	log.Println("AegisVM worker shutting down")

	reconciliationWG.Wait()

	log.Println("Reconciliation scheduler stopped")

	return nil
}

// runReconciliation periodically scans VMs independently
// of the job processor.
//
// Reconciliation errors are logged but never terminate job processing.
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
