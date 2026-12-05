package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/soumyadeepSaha/aegisVM/internal/application/jobs"
	appruntime "github.com/soumyadeepSaha/aegisVM/internal/application/runtime"
	domainvm "github.com/soumyadeepSaha/aegisVM/internal/domain/vm"
)

type StopVMHandler struct {
	repo    Repository
	runtime appruntime.Runtime
}

var _ jobs.Handler = (*StopVMHandler)(nil)

func NewStopVMHandler(
	repo Repository,
	runtime appruntime.Runtime,
) (*StopVMHandler, error) {
	if repo == nil || runtime == nil {
		return nil, ErrInvalidStopHandlerDependencies
	}

	return &StopVMHandler{
		repo:    repo,
		runtime: runtime,
	}, nil
}

func (h *StopVMHandler) Handle(
	ctx context.Context,
	job jobs.Job,
) error {
	if job.Type != jobs.JobTypeStopVM {
		return jobs.Permanent(
			fmt.Errorf("unsupported job type for stop handler: %s", job.Type),
		)
	}

	if job.TenantID == "" || job.OperationID == "" {
		return jobs.Permanent(ErrInvalidStopJob)
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	machine, err := h.repo.GetByOperation(
		ctx,
		job.TenantID,
		job.OperationID,
	)
	if err != nil {
		return err
	}

	if machine == nil || machine.TenantID != job.TenantID {
		return jobs.Permanent(ErrInvalidStopJob)
	}

	// A previous attempt may have committed the entire stop transaction
	// but crashed before acknowledging the job.
	if machine.State == domainvm.StateStopped {
		return nil
	}

	if machine.State != domainvm.StateStopping {
		return jobs.Permanent(
			fmt.Errorf(
				"VM %s cannot be stopped from state %s",
				machine.ID,
				machine.State,
			),
		)
	}

	// Stop is idempotent in the simulator. A retry after a runtime stop
	// will therefore safely continue to the verification step.
	if err := h.runtime.Stop(ctx, machine.ID); err != nil {
		return classifyStopRuntimeError(err)
	}

	observed, err := h.runtime.Inspect(ctx, machine.ID)
	if err != nil {
		return classifyStopRuntimeError(err)
	}

	if observed == nil {
		return fmt.Errorf("runtime Inspect returned a nil instance")
	}

	if observed.VMID != machine.ID ||
		observed.TenantID != machine.TenantID ||
		observed.CPU != machine.CPU ||
		observed.MemoryMB != machine.MemoryMB {
		return jobs.Permanent(
			fmt.Errorf("runtime identity does not match VM %s", machine.ID),
		)
	}

	if observed.State != appruntime.RuntimeStateStopped {
		return ErrRuntimeNotStopped
	}

	if observed.UpdatedAt.IsZero() || observed.CreatedAt.IsZero() {
		return fmt.Errorf("runtime timestamps are missing")
	}

	// Persist the runtime observation before closing the usage session.
	// On retry, Inspect returns the same stop timestamp.
	if err := h.repo.UpsertRuntimeInstance(ctx, observed); err != nil {
		return err
	}

	expectedVersion := machine.Version

	if err := machine.Transition(domainvm.StateStopped); err != nil {
		return jobs.Permanent(err)
	}

	// PostgreSQL stores TIMESTAMPTZ with microsecond precision.
	endedAt := observed.UpdatedAt.UTC().Truncate(time.Microsecond)

	return h.repo.UpdateStateAndCloseUsageSession(
		ctx,
		machine,
		expectedVersion,
		job.OperationID,
		endedAt,
	)
}

func classifyStopRuntimeError(err error) error {
	if errors.Is(err, appruntime.ErrRuntimeNotFound) ||
		errors.Is(err, appruntime.ErrInvalidRuntimeSpec) ||
		errors.Is(err, appruntime.ErrInvalidRuntimeState) {
		return jobs.Permanent(err)
	}

	return err
}
