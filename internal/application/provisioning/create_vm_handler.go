package provisioning

import (
	"context"
	"errors"
	"fmt"

	"github.com/soumyadeepSaha/aegisVM/internal/application/jobs"
	appruntime "github.com/soumyadeepSaha/aegisVM/internal/application/runtime"
	domainvm "github.com/soumyadeepSaha/aegisVM/internal/domain/vm"
)

var (
	ErrInvalidHandlerDependencies = errors.New("invalid handler dependencies")
	ErrInvalidProvisioningJob     = errors.New("invalid VM provisioning job")
	ErrUnsupportedJobType         = errors.New("unsupported job type for VM provisioning")
	ErrRuntimeNotRunning          = errors.New("runtime did not reach RUNNING state")
)

// CreateVMHandler provisions a VM using the configured runtime.
type CreateVMHandler struct {
	repo    Repository
	runtime appruntime.Runtime
}

// Compile-time check: CreateVMHandler implements jobs.Handler.
var _ jobs.Handler = (*CreateVMHandler)(nil)

func NewCreateVMHandler(
	repo Repository,
	runtime appruntime.Runtime,
) (*CreateVMHandler, error) {
	if repo == nil || runtime == nil {
		return nil, ErrInvalidHandlerDependencies
	}

	return &CreateVMHandler{
		repo:    repo,
		runtime: runtime,
	}, nil
}

// Handle executes the CREATE_VM operation.
//
// It is safe to retry because runtime creation and starting are
// expected to be idempotent for a given logical VM ID.
func (h *CreateVMHandler) Handle(ctx context.Context, job jobs.Job) error {
	if job.Type != jobs.JobTypeCreateVM {
		return jobs.Permanent(
			fmt.Errorf("%w: %s", ErrUnsupportedJobType, job.Type),
		)
	}

	if job.TenantID == "" || job.OperationID == "" {
		return jobs.Permanent(ErrInvalidProvisioningJob)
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
		if errors.Is(err, ErrVMNotFound) {
			return jobs.Permanent(err)
		}
		return err
	}

	if machine == nil {
		return jobs.Permanent(ErrVMNotFound)
	}

	if machine.TenantID != job.TenantID {
		return jobs.Permanent(ErrInvalidProvisioningJob)
	}

	// Resume the persisted lifecycle rather than restarting it.
	for {
		switch machine.State {
		case domainvm.StateRequested:
			if err := h.transition(
				ctx,
				machine,
				domainvm.StateScheduling,
			); err != nil {
				return err
			}

		case domainvm.StateScheduling:
			if err := h.transition(
				ctx,
				machine,
				domainvm.StateProvisioning,
			); err != nil {
				return err
			}

		default:
			goto provisioning
		}
	}

provisioning:
	switch machine.State {
	case domainvm.StateProvisioning:
		if err := h.ensureRuntimeRunning(ctx, machine); err != nil {
			return err
		}

		// The runtime is verified as RUNNING.
		// Persist the VM transition and open its billing session
		// atomically in PostgreSQL.
		return h.transitionAndOpenUsageSession(
			ctx,
			machine,
			job.OperationID,
		)

	case domainvm.StateRunning:
		// A previous attempt may have committed the VM state and
		// usage session but crashed before the job was acknowledged.
		// Verify the runtime again without opening another session.
		return h.ensureRuntimeRunning(ctx, machine)

	case domainvm.StateFailed:
		return jobs.Permanent(
			fmt.Errorf("cannot automatically provision failed VM %s", machine.ID),
		)

	default:
		return jobs.Permanent(
			fmt.Errorf(
				"VM %s cannot be provisioned from state %s",
				machine.ID,
				machine.State,
			),
		)
	}
}

// transition applies a domain transition and persists it using
// optimistic locking.
func (h *CreateVMHandler) transition(
	ctx context.Context,
	machine *domainvm.VM,
	next domainvm.State,
) error {
	expectedVersion := machine.Version

	if err := machine.Transition(next); err != nil {
		return jobs.Permanent(err)
	}

	if err := h.repo.UpdateState(ctx, machine, expectedVersion); err != nil {
		return err
	}

	return nil
}

// transitionAndOpenUsageSession applies the RUNNING transition
// and opens a billing usage session in one database transaction.
func (h *CreateVMHandler) transitionAndOpenUsageSession(
	ctx context.Context,
	machine *domainvm.VM,
	operationID string,
) error {
	expectedVersion := machine.Version

	if err := machine.Transition(domainvm.StateRunning); err != nil {
		return jobs.Permanent(err)
	}

	if err := h.repo.UpdateStateAndOpenUsageSession(
		ctx,
		machine,
		expectedVersion,
		operationID,
	); err != nil {
		return err
	}

	return nil
}

// ensureRuntimeRunning creates the runtime if necessary, starts it,
// and verifies its observed state.
func (h *CreateVMHandler) ensureRuntimeRunning(
	ctx context.Context,
	machine *domainvm.VM,
) error {
	spec := appruntime.RuntimeSpec{
		VMID:     machine.ID,
		TenantID: machine.TenantID,
		CPU:      machine.CPU,
		MemoryMB: machine.MemoryMB,
	}

	instance, err := h.runtime.Create(ctx, spec)
	if err != nil {
		return classifyRuntimeError(err)
	}

	if instance == nil {
		return errors.New("runtime Create returned a nil instance")
	}

	if err := h.runtime.Start(ctx, machine.ID); err != nil {
		return classifyRuntimeError(err)
	}

	observed, err := h.runtime.Inspect(ctx, machine.ID)
	if err != nil {
		return classifyRuntimeError(err)
	}

	if observed == nil {
		return errors.New("runtime Inspect returned a nil instance")
	}

	// Verify that Inspect returned the same runtime identity
	// that Create originally established.
	if observed.ID != instance.ID ||
		observed.VMID != machine.ID ||
		observed.TenantID != machine.TenantID ||
		observed.RuntimeType != instance.RuntimeType {
		return jobs.Permanent(
			fmt.Errorf("runtime identity mismatch for VM %s", machine.ID),
		)
	}

	// Persist the actual observed runtime state before changing
	// the VM's desired lifecycle state to RUNNING.
	if err := h.repo.UpsertRuntimeInstance(ctx, observed); err != nil {
		if errors.Is(err, ErrRuntimeIdentityConflict) {
			return jobs.Permanent(err)
		}

		return fmt.Errorf("persist runtime instance: %w", err)
	}

	if observed.State != appruntime.RuntimeStateRunning {
		return jobs.Permanent(
			fmt.Errorf(
				"%w: VM %s has runtime state %s",
				ErrRuntimeNotRunning,
				machine.ID,
				observed.State,
			),
		)
	}

	return nil
}

// classifyRuntimeError distinguishes errors that cannot succeed through
// ordinary retries from potentially transient infrastructure errors.
func classifyRuntimeError(err error) error {
	if errors.Is(err, appruntime.ErrInvalidRuntimeSpec) ||
		errors.Is(err, appruntime.ErrRuntimeConflict) ||
		errors.Is(err, appruntime.ErrInvalidRuntimeState) {
		return jobs.Permanent(err)
	}

	return err
}
