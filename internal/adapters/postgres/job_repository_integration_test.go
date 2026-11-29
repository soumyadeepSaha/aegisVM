package postgres

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	applicationjobs "github.com/soumyadeepSaha/aegisVM/internal/application/jobs"
)

func setupJobIntegrationTest(
	t *testing.T,
) (*JobRepository, *pgxpool.Pool, string, string, string) {
	t.Helper()

	vmRepo, pool, tenantID := setupVMIntegrationTest(t)

	ctx, cancel := context.WithTimeout(
		context.Background(), 10*time.Second,
	)
	defer cancel()

	command := newIntegrationCommand(
		t,
		tenantID,
		integrationTestID(t, "request"),
		integrationTestID(t, "vm"),
		2,
		4096,
		integrationTestID(t, "operation"),
	)

	result, err := vmRepo.CreateIdempotently(ctx, command)
	if err != nil {
		t.Fatalf("create job fixture: %v", err)
	}

	// Isolate this test's queue activity.
	//
	// Claim() intentionally works across all tenants. Lock other
	// currently claimable jobs so test workers skip them through
	// FOR UPDATE SKIP LOCKED.
	guardTx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin integration isolation transaction: %v", err)
	}

	rows, err := guardTx.Query(ctx, `
		SELECT id
		FROM jobs
		WHERE tenant_id <> $1
		  AND (
		      (status = 'PENDING' AND available_at <= NOW())
		      OR
		      (status = 'RUNNING' AND locked_until <= NOW()
		       AND attempts < max_attempts)
		  )
		FOR UPDATE
	`, tenantID)
	if err != nil {
		_ = guardTx.Rollback(context.Background())
		t.Fatalf("lock unrelated available jobs: %v", err)
	}

	for rows.Next() {
		var ignoredID string
		if err := rows.Scan(&ignoredID); err != nil {
			rows.Close()
			_ = guardTx.Rollback(context.Background())
			t.Fatalf("scan unrelated job: %v", err)
		}
	}

	if err := rows.Err(); err != nil {
		rows.Close()
		_ = guardTx.Rollback(context.Background())
		t.Fatalf("iterate unrelated jobs: %v", err)
	}

	rows.Close()

	// Release the isolation locks before the underlying pool is closed.
	t.Cleanup(func() {
		_ = guardTx.Rollback(context.Background())
	})

	return NewJobRepository(pool), pool, tenantID,
		result.OperationID, command.JobID
}

func TestJobClaimRenewReclaimAndCompleteIntegration(t *testing.T) {
	repo, pool, tenantID, operationID, jobID :=
		setupJobIntegrationTest(t)

	ctx, cancel := context.WithTimeout(
		context.Background(), 15*time.Second,
	)
	defer cancel()

	// 1. Claim the pending job.
	first, err := repo.Claim(ctx, "worker-001", time.Minute)
	if err != nil {
		t.Fatalf("claim job: %v", err)
	}
	if first == nil {
		t.Fatal("expected a claimed job, got nil")
	}

	if first.ID != jobID {
		t.Errorf("expected job %s, got %s", jobID, first.ID)
	}
	if first.Attempts != 1 {
		t.Errorf("expected 1 attempt, got %d", first.Attempts)
	}
	if first.WorkerID != "worker-001" {
		t.Errorf("expected worker-001, got %s", first.WorkerID)
	}
	if first.LeaseToken == "" {
		t.Fatal("expected a lease token")
	}

	// 2. Verify that the associated operation is RUNNING.
	var operationStatus string
	err = pool.QueryRow(ctx, `
		SELECT status
		FROM operations
		WHERE id = $1 AND tenant_id = $2
	`, operationID, tenantID).Scan(&operationStatus)
	if err != nil {
		t.Fatal(err)
	}
	if operationStatus != "RUNNING" {
		t.Fatalf("expected operation RUNNING, got %s", operationStatus)
	}

	// 3. Renew the current lease.
	err = repo.RenewLease(
		ctx,
		jobID,
		first.LeaseToken,
		2*time.Minute,
	)
	if err != nil {
		t.Fatalf("renew lease: %v", err)
	}

	var renewedLeaseUntil time.Time
	err = pool.QueryRow(ctx, `
		SELECT locked_until
		FROM jobs
		WHERE id = $1
	`, jobID).Scan(&renewedLeaseUntil)
	if err != nil {
		t.Fatal(err)
	}

	if !renewedLeaseUntil.After(first.LeaseUntil) {
		t.Fatal("expected renewed lease to extend expiration")
	}

	// 4. Simulate worker failure by expiring its lease.
	_, err = pool.Exec(ctx, `
		UPDATE jobs
		SET locked_until = NOW() - INTERVAL '1 second'
		WHERE id = $1
	`, jobID)
	if err != nil {
		t.Fatalf("expire job lease: %v", err)
	}

	// 5. Another worker reclaims the expired job.
	second, err := repo.Claim(ctx, "worker-002", time.Minute)
	if err != nil {
		t.Fatalf("reclaim expired job: %v", err)
	}
	if second == nil {
		t.Fatal("expected another worker to reclaim the job")
	}

	if second.Attempts != 2 {
		t.Errorf("expected 2 attempts after reclaim, got %d", second.Attempts)
	}
	if second.WorkerID != "worker-002" {
		t.Errorf("expected worker-002, got %s", second.WorkerID)
	}
	if second.LeaseToken == first.LeaseToken {
		t.Fatal("expected a new lease token after reclaim")
	}

	// 6. The previous worker must no longer have authority.
	err = repo.RenewLease(ctx, jobID, first.LeaseToken, time.Minute)
	if !errors.Is(err, applicationjobs.ErrLeaseLost) {
		t.Fatalf("expected ErrLeaseLost from stale renewal, got %v", err)
	}

	err = repo.Complete(ctx, jobID, first.LeaseToken)
	if !errors.Is(err, applicationjobs.ErrLeaseLost) {
		t.Fatalf("expected ErrLeaseLost from stale completion, got %v", err)
	}

	// 7. The current lease owner completes the job.
	err = repo.Complete(ctx, jobID, second.LeaseToken)
	if err != nil {
		t.Fatalf("complete job: %v", err)
	}

	var jobStatus string
	err = pool.QueryRow(ctx, `
		SELECT status
		FROM jobs
		WHERE id = $1
	`, jobID).Scan(&jobStatus)
	if err != nil {
		t.Fatal(err)
	}
	if jobStatus != "SUCCEEDED" {
		t.Fatalf("expected job SUCCEEDED, got %s", jobStatus)
	}

	err = pool.QueryRow(ctx, `
		SELECT status
		FROM operations
		WHERE id = $1 AND tenant_id = $2
	`, operationID, tenantID).Scan(&operationStatus)
	if err != nil {
		t.Fatal(err)
	}
	if operationStatus != "SUCCEEDED" {
		t.Fatalf("expected operation SUCCEEDED, got %s", operationStatus)
	}

	// A completed job must not retain a lease.
	var remainingLeaseToken *string
	err = pool.QueryRow(ctx, `
		SELECT lease_token
		FROM jobs
		WHERE id = $1
	`, jobID).Scan(&remainingLeaseToken)
	if err != nil {
		t.Fatal(err)
	}
	if remainingLeaseToken != nil {
		t.Fatal("expected completed job to have no lease token")
	}
}

func TestJobRetryAndExhaustionIntegration(t *testing.T) {
	repo, pool, tenantID, operationID, jobID :=
		setupJobIntegrationTest(t)

	ctx, cancel := context.WithTimeout(
		context.Background(), 15*time.Second,
	)
	defer cancel()

	// First attempt.
	first, err := repo.Claim(ctx, "worker-001", time.Minute)
	if err != nil {
		t.Fatalf("claim first attempt: %v", err)
	}
	if first == nil {
		t.Fatal("expected first claim")
	}

	// Reduce maximum attempts to two for this test.
	_, err = pool.Exec(ctx, `
		UPDATE jobs
		SET max_attempts = 2
		WHERE id = $1
	`, jobID)
	if err != nil {
		t.Fatalf("set maximum attempts: %v", err)
	}

	// Schedule a retry immediately.
	err = repo.Retry(
		ctx,
		jobID,
		first.LeaseToken,
		time.Now().UTC().Add(-time.Second),
		"simulated runtime failure",
	)
	if err != nil {
		t.Fatalf("schedule first retry: %v", err)
	}

	var jobStatus string
	err = pool.QueryRow(ctx, `
		SELECT status FROM jobs WHERE id = $1
	`, jobID).Scan(&jobStatus)
	if err != nil {
		t.Fatal(err)
	}
	if jobStatus != "PENDING" {
		t.Fatalf("expected job PENDING after retry, got %s", jobStatus)
	}

	// The second attempt should now be claimable.
	second, err := repo.Claim(ctx, "worker-002", time.Minute)
	if err != nil {
		t.Fatalf("claim second attempt: %v", err)
	}
	if second == nil {
		t.Fatal("expected second claim")
	}
	if second.Attempts != 2 {
		t.Fatalf("expected 2 attempts, got %d", second.Attempts)
	}

	// Retrying after the maximum attempts must permanently fail the job.
	err = repo.Retry(
		ctx,
		jobID,
		second.LeaseToken,
		time.Now().UTC().Add(time.Minute),
		"maximum attempts reached",
	)
	if err != nil {
		t.Fatalf("handle exhausted retry: %v", err)
	}

	err = pool.QueryRow(ctx, `
		SELECT status FROM jobs WHERE id = $1
	`, jobID).Scan(&jobStatus)
	if err != nil {
		t.Fatal(err)
	}
	if jobStatus != "FAILED" {
		t.Fatalf("expected job FAILED, got %s", jobStatus)
	}

	var operationStatus string
	err = pool.QueryRow(ctx, `
		SELECT status
		FROM operations
		WHERE id = $1 AND tenant_id = $2
	`, operationID, tenantID).Scan(&operationStatus)
	if err != nil {
		t.Fatal(err)
	}
	if operationStatus != "FAILED" {
		t.Fatalf("expected operation FAILED, got %s", operationStatus)
	}
}

func TestJobPermanentFailureIntegration(t *testing.T) {
	repo, pool, tenantID, operationID, jobID :=
		setupJobIntegrationTest(t)

	ctx, cancel := context.WithTimeout(
		context.Background(), 10*time.Second,
	)
	defer cancel()

	claimed, err := repo.Claim(ctx, "worker-001", time.Minute)
	if err != nil {
		t.Fatalf("claim job: %v", err)
	}
	if claimed == nil {
		t.Fatal("expected a claimed job")
	}

	err = repo.Fail(
		ctx,
		jobID,
		claimed.LeaseToken,
		"unrecoverable runtime error",
	)
	if err != nil {
		t.Fatalf("fail job: %v", err)
	}

	var jobStatus, operationStatus string

	err = pool.QueryRow(ctx, `
		SELECT status FROM jobs WHERE id = $1
	`, jobID).Scan(&jobStatus)
	if err != nil {
		t.Fatal(err)
	}

	err = pool.QueryRow(ctx, `
		SELECT status
		FROM operations
		WHERE id = $1 AND tenant_id = $2
	`, operationID, tenantID).Scan(&operationStatus)
	if err != nil {
		t.Fatal(err)
	}

	if jobStatus != "FAILED" || operationStatus != "FAILED" {
		t.Fatalf(
			"expected both job and operation FAILED; job=%s operation=%s",
			jobStatus,
			operationStatus,
		)
	}

	// The old token must not be usable again.
	err = repo.Fail(
		ctx,
		jobID,
		claimed.LeaseToken,
		"stale failure attempt",
	)
	if !errors.Is(err, applicationjobs.ErrLeaseLost) {
		t.Fatalf("expected ErrLeaseLost, got %v", err)
	}
}

func TestJobConcurrentClaimIntegration(t *testing.T) {
	repo, _, _, _, _ := setupJobIntegrationTest(t)

	ctx, cancel := context.WithTimeout(
		context.Background(), 20*time.Second,
	)
	defer cancel()

	const workerCount = 20

	start := make(chan struct{})
	var wg sync.WaitGroup

	type outcome struct {
		workerID string
		job      *applicationjobs.Job
		err      error
	}

	outcomes := make(chan outcome, workerCount)

	for i := 0; i < workerCount; i++ {
		wg.Add(1)

		go func(index int) {
			defer wg.Done()

			workerID := fmt.Sprintf("worker-%02d", index)

			<-start

			job, err := repo.Claim(ctx, workerID, time.Minute)

			outcomes <- outcome{
				workerID: workerID,
				job:      job,
				err:      err,
			}
		}(i)
	}

	// Release all workers at approximately the same time.
	close(start)

	wg.Wait()
	close(outcomes)

	var claimedCount int
	var claimedJobID string

	for result := range outcomes {
		if result.err != nil {
			t.Errorf(
				"worker %s failed to claim: %v",
				result.workerID,
				result.err,
			)
			continue
		}

		if result.job == nil {
			continue
		}

		claimedCount++

		if claimedJobID != "" && claimedJobID != result.job.ID {
			t.Errorf(
				"workers claimed different jobs: %s and %s",
				claimedJobID,
				result.job.ID,
			)
		}

		claimedJobID = result.job.ID
	}

	if claimedCount != 1 {
		t.Fatalf(
			"expected exactly one worker to claim the job, got %d",
			claimedCount,
		)
	}
}
