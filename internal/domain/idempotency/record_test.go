package idempotency

import (
	"errors"
	"testing"
	"time"
)

func TestNewRecord(t *testing.T) {
	expiry := time.Now().Add(24 * time.Hour)

	record, err := NewRecord(
		"tenant-001",
		"key-001",
		"fingerprint-001",
		"operation-001",
		expiry,
	)

	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if record.Status != StatusInProgress {
		t.Errorf("expected IN_PROGRESS, got %s", record.Status)
	}

	if record.TenantID != "tenant-001" {
		t.Errorf("unexpected tenant ID: %s", record.TenantID)
	}

	if record.OperationID != "operation-001" {
		t.Errorf("unexpected operation ID: %s", record.OperationID)
	}

	if record.CreatedAt.IsZero() || record.ExpiresAt.IsZero() {
		t.Error("expected timestamps to be initialized")
	}
}

func TestNewRecordRejectsInvalidInput(t *testing.T) {
	tests := []struct {
		name        string
		tenantID    string
		key         string
		fingerprint string
		operationID string
		expiry      time.Time
		wantErr     error
	}{
		{
			name:        "empty tenant ID",
			tenantID:    "",
			key:         "key-001",
			fingerprint: "fp-001",
			operationID: "op-001",
			expiry:      time.Now().Add(time.Hour),
			wantErr:     ErrEmptyTenantID,
		},
		{
			name:        "empty key",
			tenantID:    "tenant-001",
			key:         "",
			fingerprint: "fp-001",
			operationID: "op-001",
			expiry:      time.Now().Add(time.Hour),
			wantErr:     ErrEmptyKey,
		},
		{
			name:        "empty fingerprint",
			tenantID:    "tenant-001",
			key:         "key-001",
			fingerprint: "",
			operationID: "op-001",
			expiry:      time.Now().Add(time.Hour),
			wantErr:     ErrEmptyFingerprint,
		},
		{
			name:        "empty operation ID",
			tenantID:    "tenant-001",
			key:         "key-001",
			fingerprint: "fp-001",
			operationID: "",
			expiry:      time.Now().Add(time.Hour),
			wantErr:     ErrEmptyOperationID,
		},
		{
			name:        "expired timestamp",
			tenantID:    "tenant-001",
			key:         "key-001",
			fingerprint: "fp-001",
			operationID: "op-001",
			expiry:      time.Now().Add(-time.Hour),
			wantErr:     ErrInvalidExpiry,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewRecord(
				tt.tenantID,
				tt.key,
				tt.fingerprint,
				tt.operationID,
				tt.expiry,
			)

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("expected %v, got %v", tt.wantErr, err)
			}
		})
	}
}

func TestCompleteRecord(t *testing.T) {
	record, err := NewRecord(
		"tenant-001",
		"key-001",
		"fp-001",
		"op-001",
		time.Now().Add(time.Hour),
	)

	if err != nil {
		t.Fatal(err)
	}

	err = record.Complete()

	if err != nil {
		t.Fatalf("expected completion to succeed, got %v", err)
	}

	if record.Status != StatusCompleted {
		t.Errorf("expected COMPLETED, got %s", record.Status)
	}
}

func TestCannotCompleteRecordTwice(t *testing.T) {
	record, err := NewRecord(
		"tenant-001",
		"key-001",
		"fp-001",
		"op-001",
		time.Now().Add(time.Hour),
	)

	if err != nil {
		t.Fatal(err)
	}

	if err := record.Complete(); err != nil {
		t.Fatal(err)
	}

	err = record.Complete()

	if !errors.Is(err, ErrInvalidCompletion) {
		t.Errorf("expected invalid completion error, got %v", err)
	}
}
