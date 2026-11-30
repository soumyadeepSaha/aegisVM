package jobs

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func validProcessorConfig() ProcessorConfig {
	return ProcessorConfig{
		WorkerID:          "worker-1",
		LeaseDuration:     time.Hour,
		HeartbeatInterval: 30 * time.Minute,
		PollInterval:      time.Second,
		RetryBaseDelay:    time.Second,
		RetryMaxDelay:     time.Minute,
	}
}

func TestProcessorConfigValidate(t *testing.T) {
	tests := []struct {
		name    string
		modify  func(*ProcessorConfig)
		wantErr bool
	}{
		{
			name:   "valid configuration",
			modify: func(c *ProcessorConfig) {},
		},
		{
			name: "missing worker ID",
			modify: func(c *ProcessorConfig) {
				c.WorkerID = ""
			},
			wantErr: true,
		},
		{
			name: "invalid lease duration",
			modify: func(c *ProcessorConfig) {
				c.LeaseDuration = 0
			},
			wantErr: true,
		},
		{
			name: "heartbeat longer than lease",
			modify: func(c *ProcessorConfig) {
				c.HeartbeatInterval = time.Hour
			},
			wantErr: true,
		},
		{
			name: "invalid poll interval",
			modify: func(c *ProcessorConfig) {
				c.PollInterval = 0
			},
			wantErr: true,
		},
		{
			name: "invalid retry base delay",
			modify: func(c *ProcessorConfig) {
				c.RetryBaseDelay = 0
			},
			wantErr: true,
		},
		{
			name: "maximum retry delay below base delay",
			modify: func(c *ProcessorConfig) {
				c.RetryMaxDelay = 500 * time.Millisecond
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := validProcessorConfig()
			tt.modify(&config)

			err := config.Validate()

			if tt.wantErr {
				if !errors.Is(err, ErrInvalidProcessorConfig) {
					t.Fatalf("expected ErrInvalidProcessorConfig, got %v", err)
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected validation error: %v", err)
			}
		})
	}
}

// fakeJobRepository simulates the job repository without PostgreSQL.
type fakeJobRepository struct {
	job *Job

	claimCalls    int
	completeCalls int
	retryCalls    int
	failCalls     int

	lastRetryAt time.Time
	lastError   string

	claimErr    error
	renewErr    error
	completeErr error
	retryErr    error
	failErr     error
}

func (f *fakeJobRepository) Claim(
	ctx context.Context,
	workerID string,
	leaseDuration time.Duration,
) (*Job, error) {
	f.claimCalls++

	if f.claimErr != nil {
		return nil, f.claimErr
	}

	if f.job == nil {
		return nil, nil
	}

	jobCopy := *f.job
	jobCopy.WorkerID = workerID

	return &jobCopy, nil
}

func (f *fakeJobRepository) RenewLease(
	ctx context.Context,
	jobID string,
	leaseToken string,
	leaseDuration time.Duration,
) error {
	return f.renewErr
}

func (f *fakeJobRepository) Complete(
	ctx context.Context,
	jobID string,
	leaseToken string,
) error {
	f.completeCalls++
	return f.completeErr
}

func (f *fakeJobRepository) Retry(
	ctx context.Context,
	jobID string,
	leaseToken string,
	availableAt time.Time,
	lastError string,
) error {
	f.retryCalls++
	f.lastRetryAt = availableAt
	f.lastError = lastError

	return f.retryErr
}

func (f *fakeJobRepository) Fail(
	ctx context.Context,
	jobID string,
	leaseToken string,
	lastError string,
) error {
	f.failCalls++
	f.lastError = lastError

	return f.failErr
}

type handlerFunc func(context.Context, Job) error

func (f handlerFunc) Handle(ctx context.Context, job Job) error {
	return f(ctx, job)
}

func newTestJob() *Job {
	return &Job{
		ID:          "job-1",
		TenantID:    "tenant-1",
		OperationID: "operation-1",
		Type:        JobTypeCreateVM,
		Attempts:    1,
		MaxAttempts: 5,
		WorkerID:    "worker-1",
		LeaseToken:  "lease-token-1",
		LeaseUntil:  time.Now().Add(time.Hour),
		CreatedAt:   time.Now(),
	}
}

func TestProcessorProcessOne(t *testing.T) {
	tests := []struct {
		name          string
		handlerErr    error
		wantComplete  int
		wantRetry     int
		wantFail      int
		wantErr       bool
		wantErrorText string
	}{
		{
			name:         "successful handler completes job",
			wantComplete: 1,
		},
		{
			name:          "temporary handler error schedules retry",
			handlerErr:    errors.New("runtime temporarily unavailable"),
			wantRetry:     1,
			wantErr:       true,
			wantErrorText: "retry was scheduled",
		},
		{
			name:          "permanent handler error fails job",
			handlerErr:    Permanent(errors.New("invalid VM configuration")),
			wantFail:      1,
			wantErr:       true,
			wantErrorText: "permanent job failure",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repository := &fakeJobRepository{
				job: newTestJob(),
			}

			handler := handlerFunc(func(ctx context.Context, job Job) error {
				return tt.handlerErr
			})

			processor, err := NewProcessor(
				repository,
				handler,
				validProcessorConfig(),
			)
			if err != nil {
				t.Fatalf("create processor: %v", err)
			}

			processed, err := processor.ProcessOne(context.Background())

			if !processed {
				t.Fatal("expected a job to be processed")
			}

			if (err != nil) != tt.wantErr {
				t.Fatalf("expected error %v, got %v", tt.wantErr, err)
			}

			if tt.wantErrorText != "" &&
				!strings.Contains(err.Error(), tt.wantErrorText) {
				t.Fatalf(
					"expected error containing %q, got %v",
					tt.wantErrorText,
					err,
				)
			}

			if repository.completeCalls != tt.wantComplete {
				t.Errorf(
					"expected %d completions, got %d",
					tt.wantComplete,
					repository.completeCalls,
				)
			}

			if repository.retryCalls != tt.wantRetry {
				t.Errorf(
					"expected %d retries, got %d",
					tt.wantRetry,
					repository.retryCalls,
				)
			}

			if repository.failCalls != tt.wantFail {
				t.Errorf(
					"expected %d failures, got %d",
					tt.wantFail,
					repository.failCalls,
				)
			}
		})
	}
}

func TestProcessorProcessOneWithoutAvailableJob(t *testing.T) {
	repository := &fakeJobRepository{}

	processor, err := NewProcessor(
		repository,
		handlerFunc(func(ctx context.Context, job Job) error {
			t.Fatal("handler must not run when no job is available")
			return nil
		}),
		validProcessorConfig(),
	)
	if err != nil {
		t.Fatalf("create processor: %v", err)
	}

	processed, err := processor.ProcessOne(context.Background())

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if processed {
		t.Fatal("expected no job to be processed")
	}

	if repository.claimCalls != 1 {
		t.Fatalf("expected one claim call, got %d", repository.claimCalls)
	}
}

func TestProcessorStopsWhenLeaseIsLost(t *testing.T) {
	repository := &fakeJobRepository{
		job:      newTestJob(),
		renewErr: ErrLeaseLost,
	}

	config := validProcessorConfig()
	config.LeaseDuration = 100 * time.Millisecond
	config.HeartbeatInterval = 5 * time.Millisecond

	processor, err := NewProcessor(
		repository,
		handlerFunc(func(ctx context.Context, job Job) error {
			// Simulate a long-running operation.
			// It must stop when the lease is lost.
			<-ctx.Done()
			return ctx.Err()
		}),
		config,
	)
	if err != nil {
		t.Fatalf("create processor: %v", err)
	}

	processed, err := processor.ProcessOne(context.Background())

	if !processed {
		t.Fatal("expected job to be processed")
	}

	if !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("expected ErrLeaseLost, got %v", err)
	}

	if repository.completeCalls != 0 {
		t.Errorf("job must not be completed after lease loss")
	}

	if repository.retryCalls != 0 {
		t.Errorf("job must not be retried after lease loss")
	}

	if repository.failCalls != 0 {
		t.Errorf("job must not be permanently failed after lease loss")
	}
}

func TestProcessorDoesNotCompleteJobAfterCancellation(t *testing.T) {
	repository := &fakeJobRepository{
		job: newTestJob(),
	}

	ctx, cancel := context.WithCancel(context.Background())

	handlerStarted := make(chan struct{})

	processor, err := NewProcessor(
		repository,
		handlerFunc(func(ctx context.Context, job Job) error {
			close(handlerStarted)
			<-ctx.Done()
			return ctx.Err()
		}),
		validProcessorConfig(),
	)
	if err != nil {
		t.Fatalf("create processor: %v", err)
	}

	result := make(chan error, 1)

	go func() {
		_, err := processor.ProcessOne(ctx)
		result <- err
	}()

	<-handlerStarted
	cancel()

	err = <-result

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}

	if repository.completeCalls != 0 {
		t.Fatal("cancelled job must not be completed")
	}

	if repository.retryCalls != 0 {
		t.Fatal("cancelled job must not be retried")
	}

	if repository.failCalls != 0 {
		t.Fatal("cancelled job must not be permanently failed")
	}
}
