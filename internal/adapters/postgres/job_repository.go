package postgres

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	applicationjobs "github.com/soumyadeepSaha/aegisVM/internal/application/jobs"
)

// JobRepository implements durable job operations using PostgreSQL.
type JobRepository struct {
	pool *pgxpool.Pool
}

// NewJobRepository constructs a PostgreSQL-backed job repository.
func NewJobRepository(pool *pgxpool.Pool) *JobRepository {
	return &JobRepository{pool: pool}
}

// Compile-time check: JobRepository must implement the application contract.
var _ applicationjobs.Repository = (*JobRepository)(nil)

// Claim atomically claims one available job for a worker.
//
// FOR UPDATE SKIP LOCKED ensures concurrent workers do not claim
// the same job. An expired lease makes a job eligible for reclaiming.
func (r *JobRepository) Claim(
	ctx context.Context,
	workerID string,
	leaseDuration time.Duration,
) (*applicationjobs.Job, error) {
	workerID = strings.TrimSpace(workerID)

	if workerID == "" {
		return nil, fmt.Errorf("worker ID cannot be empty")
	}

	leaseMicros := leaseDuration.Microseconds()
	if leaseMicros <= 0 {
		return nil, fmt.Errorf("lease duration must be at least one microsecond")
	}

	leaseToken, err := generateLeaseToken()
	if err != nil {
		return nil, fmt.Errorf("generate lease token: %w", err)
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, fmt.Errorf("begin job claim transaction: %w", err)
	}

	defer func() {
		_ = tx.Rollback(context.Background())
	}()

	// 1. Permanently fail operations whose jobs exhausted all attempts
	// and whose leases have expired.
	_, err = tx.Exec(ctx, `
		UPDATE operations o
		SET status = 'FAILED',
		    error_message = 'job lease expired after maximum attempts',
		    updated_at = NOW()
		FROM jobs j
		WHERE j.tenant_id = o.tenant_id
		  AND j.operation_id = o.id
		  AND j.status = 'RUNNING'
		  AND j.locked_until <= NOW()
		  AND j.attempts >= j.max_attempts
		  AND o.status IN ('PENDING', 'RUNNING')
	`)
	if err != nil {
		return nil, fmt.Errorf("fail exhausted job operations: %w", err)
	}

	// 2. Mark exhausted jobs as permanently failed and release their leases.
	_, err = tx.Exec(ctx, `
		UPDATE jobs
		SET status = 'FAILED',
		    locked_by = NULL,
		    locked_until = NULL,
		    lease_token = NULL,
		    last_error = 'job lease expired after maximum attempts',
		    updated_at = NOW()
		WHERE status = 'RUNNING'
		  AND locked_until <= NOW()
		  AND attempts >= max_attempts
	`)
	if err != nil {
		return nil, fmt.Errorf("fail exhausted jobs: %w", err)
	}

	var job applicationjobs.Job

	// 3. Select and lock one available job.
	// Other workers skip rows locked by concurrent transactions.
	err = tx.QueryRow(ctx, `
		SELECT
		    id,
		    tenant_id,
		    operation_id,
		    job_type,
		    attempts,
		    max_attempts,
		    created_at
		FROM jobs
		WHERE (
		    (status = 'PENDING' AND available_at <= NOW())
		    OR
		    (status = 'RUNNING' AND locked_until <= NOW())
		)
		AND attempts < max_attempts
		ORDER BY available_at, created_at
		LIMIT 1
		FOR UPDATE SKIP LOCKED
	`).Scan(
		&job.ID,
		&job.TenantID,
		&job.OperationID,
		&job.Type,
		&job.Attempts,
		&job.MaxAttempts,
		&job.CreatedAt,
	)

	if errors.Is(err, pgx.ErrNoRows) {
		if err := tx.Commit(ctx); err != nil {
			return nil, fmt.Errorf("commit empty job claim: %w", err)
		}

		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("select available job: %w", err)
	}

	// 4. Assign the lease and increment attempts atomically.
	err = tx.QueryRow(ctx, `
		UPDATE jobs
		SET status = 'RUNNING',
		    attempts = attempts + 1,
		    locked_by = $2,
		    locked_until = NOW() + ($3 * INTERVAL '1 microsecond'),
		    lease_token = $4,
		    updated_at = NOW()
		WHERE id = $1
		RETURNING attempts, locked_until
	`,
		job.ID,
		workerID,
		leaseMicros,
		leaseToken,
	).Scan(
		&job.Attempts,
		&job.LeaseUntil,
	)
	if err != nil {
		return nil, fmt.Errorf("assign job lease: %w", err)
	}

	// 5. Update the associated operation in the same transaction.
	// A job claim means that its operation has started processing.
	tag, err := tx.Exec(ctx, `
		UPDATE operations
		SET status = 'RUNNING',
		    updated_at = NOW()
		WHERE id = $1
		  AND tenant_id = $2
		  AND status IN ('PENDING', 'RUNNING')
	`,
		job.OperationID,
		job.TenantID,
	)
	if err != nil {
		return nil, fmt.Errorf("update operation status: %w", err)
	}

	if tag.RowsAffected() != 1 {
		return nil, fmt.Errorf(
			"expected to update one operation, updated %d",
			tag.RowsAffected(),
		)
	}

	// 6. Populate and validate the claimed job.
	job.WorkerID = workerID
	job.LeaseToken = leaseToken

	if err := job.ValidateClaim(); err != nil {
		return nil, fmt.Errorf("validate claimed job: %w", err)
	}

	// 7. Commit both the job lease and operation status together.
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit job claim: %w", err)
	}

	return &job, nil
}

// generateLeaseToken creates an unpredictable token for each claim.
// A new token prevents an old worker from modifying a reclaimed job.
func generateLeaseToken() (string, error) {
	var token [32]byte

	if _, err := rand.Read(token[:]); err != nil {
		return "", err
	}

	return hex.EncodeToString(token[:]), nil
}

// RenewLease extends the lease only if the current worker still owns it.
// An expired lease cannot be renewed, even if another worker has not
// reclaimed the job yet.
func (r *JobRepository) RenewLease(
	ctx context.Context,
	jobID string,
	leaseToken string,
	leaseDuration time.Duration,
) error {
	leaseMicros := leaseDuration.Microseconds()
	if leaseMicros <= 0 {
		return fmt.Errorf("lease duration must be at least one microsecond")
	}

	tag, err := r.pool.Exec(ctx, `
		UPDATE jobs
		SET locked_until = NOW() + ($3 * INTERVAL '1 microsecond'),
		    updated_at = NOW()
		WHERE id = $1
		  AND lease_token = $2
		  AND status = 'RUNNING'
		  AND locked_until > NOW()
	`,
		jobID,
		leaseToken,
		leaseMicros,
	)
	if err != nil {
		return fmt.Errorf("renew job lease: %w", err)
	}

	if tag.RowsAffected() != 1 {
		return applicationjobs.ErrLeaseLost
	}

	return nil
}

// Complete marks the job and its operation as successfully completed.
// Both updates happen in one transaction.
func (r *JobRepository) Complete(
	ctx context.Context,
	jobID string,
	leaseToken string,
) error {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin job completion transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(context.Background())
	}()

	// First, verify lease ownership and complete the job.
	tag, err := tx.Exec(ctx, `
		UPDATE jobs
		SET status = 'SUCCEEDED',
		    locked_by = NULL,
		    locked_until = NULL,
		    lease_token = NULL,
		    last_error = NULL,
		    updated_at = NOW()
		WHERE id = $1
		  AND lease_token = $2
		  AND status = 'RUNNING'
		  AND locked_until > NOW()
	`,
		jobID,
		leaseToken,
	)
	if err != nil {
		return fmt.Errorf("complete job: %w", err)
	}

	if tag.RowsAffected() != 1 {
		return applicationjobs.ErrLeaseLost
	}

	// Then complete the associated operation.
	tag, err = tx.Exec(ctx, `
		UPDATE operations
		SET status = 'SUCCEEDED',
		    error_message = NULL,
		    updated_at = NOW()
		WHERE id = (
		    SELECT operation_id FROM jobs WHERE id = $1
		)
		AND tenant_id = (
		    SELECT tenant_id FROM jobs WHERE id = $1
		)
		AND status = 'RUNNING'
	`, jobID)
	if err != nil {
		return fmt.Errorf("complete job operation: %w", err)
	}

	if tag.RowsAffected() != 1 {
		return fmt.Errorf("expected to complete one operation, updated %d", tag.RowsAffected())
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit job completion: %w", err)
	}

	return nil
}

// Retry releases the current lease and schedules another attempt.
// If the maximum number of attempts has been reached, the job and
// its operation are permanently failed instead.
func (r *JobRepository) Retry(
	ctx context.Context,
	jobID string,
	leaseToken string,
	availableAt time.Time,
	lastError string,
) error {
	if availableAt.IsZero() {
		return fmt.Errorf("retry availability time cannot be zero")
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin job retry transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(context.Background())
	}()

	// Lock the job and verify that the caller still owns an active lease.
	var (
		attempts    int
		maxAttempts int
		tenantID    string
		operationID string
	)

	err = tx.QueryRow(ctx, `
		SELECT attempts, max_attempts, tenant_id, operation_id
		FROM jobs
		WHERE id = $1
		  AND lease_token = $2
		  AND status = 'RUNNING'
		  AND locked_until > NOW()
		FOR UPDATE
	`,
		jobID,
		leaseToken,
	).Scan(
		&attempts,
		&maxAttempts,
		&tenantID,
		&operationID,
	)

	if errors.Is(err, pgx.ErrNoRows) {
		return applicationjobs.ErrLeaseLost
	}
	if err != nil {
		return fmt.Errorf("load job for retry: %w", err)
	}

	// Maximum attempts exhausted: permanently fail the job.
	if attempts >= maxAttempts {
		_, err = tx.Exec(ctx, `
			UPDATE jobs
			SET status = 'FAILED',
			    locked_by = NULL,
			    locked_until = NULL,
			    lease_token = NULL,
			    last_error = $2,
			    updated_at = NOW()
			WHERE id = $1
		`, jobID, lastError)
		if err != nil {
			return fmt.Errorf("permanently fail exhausted job: %w", err)
		}

		tag, err := tx.Exec(ctx, `
			UPDATE operations
			SET status = 'FAILED',
			    error_message = $3,
			    updated_at = NOW()
			WHERE id = $1
			  AND tenant_id = $2
			  AND status = 'RUNNING'
		`,
			operationID,
			tenantID,
			lastError,
		)
		if err != nil {
			return fmt.Errorf("fail exhausted job operation: %w", err)
		}

		if tag.RowsAffected() != 1 {
			return fmt.Errorf("expected to fail one operation, updated %d", tag.RowsAffected())
		}

		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit exhausted job failure: %w", err)
		}

		return nil
	}

	// Attempts remain: release the lease and schedule another attempt.
	_, err = tx.Exec(ctx, `
		UPDATE jobs
		SET status = 'PENDING',
		    available_at = $2,
		    locked_by = NULL,
		    locked_until = NULL,
		    lease_token = NULL,
		    last_error = $3,
		    updated_at = NOW()
		WHERE id = $1
	`,
		jobID,
		availableAt,
		lastError,
	)
	if err != nil {
		return fmt.Errorf("schedule job retry: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit job retry: %w", err)
	}

	return nil
}

// Fail permanently marks a job and its operation as failed.
// Only the worker holding the current, unexpired lease can do this.

func (r *JobRepository) Fail(
	ctx context.Context,
	jobID string,
	leaseToken string,
	lastError string,
) error {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin job failure transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(context.Background())
	}()

	var tenantID, operationID string

	// Lock the job and verify current lease ownership.
	err = tx.QueryRow(ctx, `
		SELECT tenant_id, operation_id
		FROM jobs
		WHERE id = $1
		  AND lease_token = $2
		  AND status = 'RUNNING'
		  AND locked_until > NOW()
		FOR UPDATE
	`, jobID, leaseToken).Scan(&tenantID, &operationID)

	if errors.Is(err, pgx.ErrNoRows) {
		return applicationjobs.ErrLeaseLost
	}
	if err != nil {
		return fmt.Errorf("verify job lease: %w", err)
	}

	// Permanently fail the job and release its lease.
	_, err = tx.Exec(ctx, `
		UPDATE jobs
		SET status = 'FAILED',
		    locked_by = NULL,
		    locked_until = NULL,
		    lease_token = NULL,
		    last_error = $2,
		    updated_at = NOW()
		WHERE id = $1
	`, jobID, lastError)
	if err != nil {
		return fmt.Errorf("fail job: %w", err)
	}

	// Permanently fail the corresponding operation.
	tag, err := tx.Exec(ctx, `
		UPDATE operations
		SET status = 'FAILED',
		    error_message = $3,
		    updated_at = NOW()
		WHERE id = $1
		  AND tenant_id = $2
		  AND status = 'RUNNING'
	`, operationID, tenantID, lastError)
	if err != nil {
		return fmt.Errorf("fail job operation: %w", err)
	}

	if tag.RowsAffected() != 1 {
		return fmt.Errorf(
			"expected to fail one operation, updated %d",
			tag.RowsAffected(),
		)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit job failure: %w", err)
	}

	return nil
}
