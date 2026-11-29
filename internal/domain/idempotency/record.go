package idempotency

import (
	"errors"
	"time"
)

type Status string

const (
	StatusInProgress Status = "IN_PROGRESS"
	StatusCompleted  Status = "COMPLETED"
)

var (
	ErrEmptyTenantID       = errors.New("tenant ID cannot be empty")
	ErrEmptyKey            = errors.New("idempotency key cannot be empty")
	ErrEmptyFingerprint    = errors.New("request fingerprint cannot be empty")
	ErrEmptyOperationID    = errors.New("operation ID cannot be empty")
	ErrInvalidExpiry       = errors.New("expiry must be in the future")
	ErrInvalidCompletion   = errors.New("only an in-progress record can be completed")
	ErrIdempotencyConflict = errors.New(
		"idempotency key was already used with a different request",
	)
)

// Record represents an idempotent client request.
type Record struct {
	TenantID    string
	Key         string
	Fingerprint string
	OperationID string
	Status      Status
	CreatedAt   time.Time
	ExpiresAt   time.Time
}

// NewRecord creates a new idempotency record.
func NewRecord(
	tenantID string,
	key string,
	fingerprint string,
	operationID string,
	expiresAt time.Time,
) (*Record, error) {

	if tenantID == "" {
		return nil, ErrEmptyTenantID
	}

	if key == "" {
		return nil, ErrEmptyKey
	}

	if fingerprint == "" {
		return nil, ErrEmptyFingerprint
	}

	if operationID == "" {
		return nil, ErrEmptyOperationID
	}

	now := time.Now().UTC()
	expiresAt = expiresAt.UTC()

	if !expiresAt.After(now) {
		return nil, ErrInvalidExpiry
	}

	return &Record{
		TenantID:    tenantID,
		Key:         key,
		Fingerprint: fingerprint,
		OperationID: operationID,
		Status:      StatusInProgress,
		CreatedAt:   now,
		ExpiresAt:   expiresAt,
	}, nil
}

// Complete marks the idempotency request as completed.
func (r *Record) Complete() error {
	if r.Status != StatusInProgress {
		return ErrInvalidCompletion
	}

	r.Status = StatusCompleted
	return nil
}
