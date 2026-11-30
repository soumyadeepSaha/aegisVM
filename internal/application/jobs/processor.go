package jobs

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"time"
)

var ErrInvalidProcessorConfig = errors.New("invalid processor configuration")

type ProcessorConfig struct {
	WorkerID          string
	LeaseDuration     time.Duration
	HeartbeatInterval time.Duration
	PollInterval      time.Duration
	RetryBaseDelay    time.Duration
	RetryMaxDelay     time.Duration
}

func (c ProcessorConfig) Validate() error {
	if c.WorkerID == "" {
		return fmt.Errorf("%w: worker ID is required", ErrInvalidProcessorConfig)
	}

	if c.LeaseDuration <= 0 {
		return fmt.Errorf("%w: lease duration must be positive", ErrInvalidProcessorConfig)
	}

	if c.HeartbeatInterval <= 0 ||
		c.HeartbeatInterval >= c.LeaseDuration {
		return fmt.Errorf("%w: heartbeat interval must be positive and shorter than lease duration", ErrInvalidProcessorConfig)
	}

	if c.PollInterval <= 0 {
		return fmt.Errorf("%w: poll interval must be positive", ErrInvalidProcessorConfig)
	}

	if c.RetryBaseDelay <= 0 ||
		c.RetryMaxDelay < c.RetryBaseDelay {
		return fmt.Errorf("%w: invalid retry delay configuration", ErrInvalidProcessorConfig)
	}

	return nil
}

// Processor claims and executes durable jobs.
type Processor struct {
	repository Repository
	handler    Handler
	config     ProcessorConfig
}

// NewProcessor constructs a validated job processor.
func NewProcessor(
	repository Repository,
	handler Handler,
	config ProcessorConfig,
) (*Processor, error) {
	if repository == nil {
		return nil, errors.New("job repository is required")
	}

	if handler == nil {
		return nil, errors.New("job handler is required")
	}

	if err := config.Validate(); err != nil {
		return nil, err
	}

	return &Processor{
		repository: repository,
		handler:    handler,
		config:     config,
	}, nil
}

// ProcessOne claims and processes at most one job.
// It returns false when no job was available.
func (p *Processor) ProcessOne(ctx context.Context) (bool, error) {
	job, err := p.repository.Claim(
		ctx,
		p.config.WorkerID,
		p.config.LeaseDuration,
	)
	if err != nil {
		return false, fmt.Errorf("claim job: %w", err)
	}

	if job == nil {
		return false, nil
	}

	if err := job.ValidateClaim(); err != nil {
		return true, fmt.Errorf("invalid claimed job: %w", err)
	}

	handlerErr, heartbeatErr := p.executeWithHeartbeat(ctx, *job)

	// Never acknowledge a job if lease renewal failed.
	// Another worker may now own it.
	if heartbeatErr != nil {
		return true, fmt.Errorf("job lease heartbeat failed: %w", heartbeatErr)
	}

	// Leave the job unacknowledged when the worker is shutting down.
	// Its lease will expire and another worker can reclaim it.
	if ctx.Err() != nil {
		return true, ctx.Err()
	}

	if handlerErr == nil {
		if err := p.repository.Complete(ctx, job.ID, job.LeaseToken); err != nil {
			return true, fmt.Errorf("complete job: %w", err)
		}

		return true, nil
	}

	if IsPermanent(handlerErr) {
		if err := p.repository.Fail(
			ctx,
			job.ID,
			job.LeaseToken,
			handlerErr.Error(),
		); err != nil {
			return true, fmt.Errorf("mark job as failed: %w", err)
		}

		return true, fmt.Errorf("permanent job failure: %w", handlerErr)
	}

	retryAt := time.Now().Add(p.retryDelay(job.Attempts))

	if err := p.repository.Retry(
		ctx,
		job.ID,
		job.LeaseToken,
		retryAt,
		handlerErr.Error(),
	); err != nil {
		return true, fmt.Errorf("schedule job retry: %w", err)
	}

	return true, fmt.Errorf("job failed and retry was scheduled: %w", handlerErr)
}

// executeWithHeartbeat runs the handler while periodically renewing its lease.
func (p *Processor) executeWithHeartbeat(
	ctx context.Context,
	job Job,
) (handlerErr error, heartbeatErr error) {
	handlerCtx, cancelHandler := context.WithCancel(ctx)
	defer cancelHandler()

	heartbeatDone := make(chan error, 1)

	go func() {
		ticker := time.NewTicker(p.config.HeartbeatInterval)
		defer ticker.Stop()

		for {
			select {
			case <-handlerCtx.Done():
				heartbeatDone <- nil
				return

			case <-ticker.C:
				renewCtx, cancelRenew := context.WithTimeout(
					handlerCtx,
					p.config.HeartbeatInterval,
				)

				err := p.repository.RenewLease(
					renewCtx,
					job.ID,
					job.LeaseToken,
					p.config.LeaseDuration,
				)

				cancelRenew()

				if err != nil {
					// Cancellation during shutdown is not lease loss.
					if handlerCtx.Err() != nil {
						heartbeatDone <- nil
						return
					}

					// Stop the handler immediately if ownership is uncertain.
					cancelHandler()
					heartbeatDone <- err
					return
				}
			}
		}
	}()

	handlerErr = p.handler.Handle(handlerCtx, job)

	// Stop heartbeat and wait for it before deciding the job outcome.
	cancelHandler()
	heartbeatErr = <-heartbeatDone

	return handlerErr, heartbeatErr
}

// retryDelay calculates capped exponential backoff with jitter.
func (p *Processor) retryDelay(attempt int) time.Duration {
	delay := p.config.RetryBaseDelay

	for i := 1; i < attempt; i++ {
		if delay >= p.config.RetryMaxDelay/2 {
			delay = p.config.RetryMaxDelay
			break
		}

		delay *= 2
	}

	// Random multiplier between 0.5 and 1.5.
	jittered := time.Duration(
		float64(delay) * (0.5 + rand.Float64()),
	)

	if jittered > p.config.RetryMaxDelay {
		return p.config.RetryMaxDelay
	}

	return jittered
}
