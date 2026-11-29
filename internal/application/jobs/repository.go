package jobs

import (
	"context"
	"time"
)

// Repository defines the persistence operations required
// by the job processing application.
type Repository interface {
	// Claim atomically claims one available job for a worker.
	// It returns (nil, nil) when no job is available.
	Claim(
		ctx context.Context,
		workerID string,
		leaseDuration time.Duration,
	) (*Job, error)

	// RenewLease extends the lease if the worker still owns it.
	RenewLease(
		ctx context.Context,
		jobID string,
		leaseToken string,
		leaseDuration time.Duration,
	) error

	// Complete marks a claimed job as successfully completed.
	Complete(
		ctx context.Context,
		jobID string,
		leaseToken string,
	) error

	// Retry releases the job and schedules another attempt.
	Retry(
		ctx context.Context,
		jobID string,
		leaseToken string,
		availableAt time.Time,
		lastError string,
	) error

	// Fail permanently marks a claimed job as failed.
	Fail(
		ctx context.Context,
		jobID string,
		leaseToken string,
		lastError string,
	) error
}
