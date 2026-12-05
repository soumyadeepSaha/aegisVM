package jobs

import (
	"context"
	"fmt"
)

type Dispatcher struct {
	handlers map[JobType]Handler
}

var _ Handler = (*Dispatcher)(nil)

func NewDispatcher(handlers map[JobType]Handler) (*Dispatcher, error) {
	if len(handlers) == 0 {
		return nil, fmt.Errorf("at least one job handler is required")
	}

	registered := make(map[JobType]Handler, len(handlers))

	for jobType, handler := range handlers {
		if handler == nil {
			return nil, fmt.Errorf("handler for job type %s cannot be nil", jobType)
		}

		switch jobType {
		case JobTypeCreateVM, JobTypeStartVM,
			JobTypeStopVM, JobTypeTerminateVM:
		default:
			return nil, fmt.Errorf("unsupported job type: %s", jobType)
		}

		registered[jobType] = handler
	}

	return &Dispatcher{handlers: registered}, nil
}

func (d *Dispatcher) Handle(ctx context.Context, job Job) error {
	handler, exists := d.handlers[job.Type]
	if !exists {
		return Permanent(fmt.Errorf("no handler registered for job type %s", job.Type))
	}

	return handler.Handle(ctx, job)
}
