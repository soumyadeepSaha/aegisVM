package jobs

import (
	"errors"
	"testing"
	"time"
)

func validJob() Job {
	return Job{
		ID:          "job-001",
		TenantID:    "tenant-001",
		OperationID: "operation-001",
		Type:        JobTypeCreateVM,
		Attempts:    1,
		MaxAttempts: 5,
		WorkerID:    "worker-001",
		LeaseToken:  "lease-token-001",
		LeaseUntil:  time.Now().Add(time.Minute),
		CreatedAt:   time.Now(),
	}
}

func TestValidateClaim(t *testing.T) {
	tests := []struct {
		name    string
		modify  func(*Job)
		wantErr error
	}{
		{
			name: "valid job",
		},
		{
			name: "missing job ID",
			modify: func(j *Job) {
				j.ID = ""
			},
			wantErr: ErrInvalidJob,
		},
		{
			name: "missing tenant ID",
			modify: func(j *Job) {
				j.TenantID = ""
			},
			wantErr: ErrInvalidJob,
		},
		{
			name: "missing operation ID",
			modify: func(j *Job) {
				j.OperationID = ""
			},
			wantErr: ErrInvalidJob,
		},
		{
			name: "unsupported job type",
			modify: func(j *Job) {
				j.Type = "UNKNOWN"
			},
			wantErr: ErrInvalidJob,
		},
		{
			name: "zero attempts",
			modify: func(j *Job) {
				j.Attempts = 0
			},
			wantErr: ErrInvalidJob,
		},
		{
			name: "attempts exceed maximum",
			modify: func(j *Job) {
				j.Attempts = 6
			},
			wantErr: ErrInvalidJob,
		},
		{
			name: "missing worker ID",
			modify: func(j *Job) {
				j.WorkerID = ""
			},
			wantErr: ErrInvalidLease,
		},
		{
			name: "missing lease token",
			modify: func(j *Job) {
				j.LeaseToken = ""
			},
			wantErr: ErrInvalidLease,
		},
		{
			name: "missing lease expiration",
			modify: func(j *Job) {
				j.LeaseUntil = time.Time{}
			},
			wantErr: ErrInvalidLease,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			job := validJob()

			if tt.modify != nil {
				tt.modify(&job)
			}

			err := job.ValidateClaim()

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("expected error %v, got %v", tt.wantErr, err)
			}
		})
	}
}
