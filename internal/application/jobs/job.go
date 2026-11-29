package jobs

import (
	"errors"
	"time"
)

type JobType string

const (
	JobTypeCreateVM    JobType = "CREATE_VM"
	JobTypeStartVM     JobType = "START_VM"
	JobTypeStopVM      JobType = "STOP_VM"
	JobTypeTerminateVM JobType = "TERMINATE_VM"
)

var (
	ErrInvalidJob    = errors.New("invalid job")
	ErrInvalidLease  = errors.New("invalid job lease")
	ErrLeaseLost     = errors.New("job lease is no longer owned by this worker")
	ErrJobNotClaimed = errors.New("job has not been claimed")
)

type Job struct {
	ID          string
	TenantID    string
	OperationID string

	Type        JobType
	Attempts    int
	MaxAttempts int

	WorkerID   string
	LeaseToken string
	LeaseUntil time.Time

	CreatedAt time.Time
}

func (j Job) ValidateClaim() error {
	if j.ID == "" {
		return ErrInvalidJob
	}

	if j.TenantID == "" {
		return ErrInvalidJob
	}

	if j.OperationID == "" {
		return ErrInvalidJob
	}

	switch j.Type {
	case JobTypeCreateVM,
		JobTypeStartVM,
		JobTypeStopVM,
		JobTypeTerminateVM:
	default:
		return ErrInvalidJob
	}

	if j.Attempts <= 0 || j.MaxAttempts <= 0 {
		return ErrInvalidJob
	}

	if j.Attempts > j.MaxAttempts {
		return ErrInvalidJob
	}

	if j.WorkerID == "" || j.LeaseToken == "" {
		return ErrInvalidLease
	}

	if j.LeaseUntil.IsZero() {
		return ErrInvalidLease
	}

	return nil
}
