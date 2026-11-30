package jobs

import "context"

// Handler executes the business operation represented by a job.
//
// Implementations must respect context cancellation and be safe
// to retry because job execution is at-least-once.
type Handler interface {
	Handle(ctx context.Context, job Job) error
}
