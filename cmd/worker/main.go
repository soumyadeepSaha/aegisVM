package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/signal"

	"syscall"
	"time"

	"github.com/soumyadeepSaha/aegisVM/internal/adapters/postgres"
	"github.com/soumyadeepSaha/aegisVM/internal/adapters/runtime/simulator"
	"github.com/soumyadeepSaha/aegisVM/internal/application/jobs"
	"github.com/soumyadeepSaha/aegisVM/internal/application/provisioning"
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

	// 6. Generate a worker identity.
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

	// 7. Configure the job processor.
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

	// 8. Handle graceful shutdown.
	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	// 9. Continuously poll and process jobs.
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
			// No available job. Avoid continuously querying PostgreSQL.
			if !waitForPoll(ctx, processorConfig.PollInterval) {
				break
			}

			continue
		}

		// A job was processed successfully.
		log.Println("Job processed successfully")
	}

	log.Println("AegisVM worker shutting down")
	return nil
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
