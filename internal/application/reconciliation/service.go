package reconciliation

import (
	"context"
	"errors"
	"fmt"

	appruntime "github.com/soumyadeepSaha/aegisVM/internal/application/runtime"
	domainvm "github.com/soumyadeepSaha/aegisVM/internal/domain/vm"
)

const defaultBatchSize = 100

// Service performs read-only reconciliation between persisted VM state
// and the actual runtime state.
type Service struct {
	repository Repository
	runtime    appruntime.Runtime
	batchSize  int
}

// NewService constructs a reconciliation service.
func NewService(
	repository Repository,
	runtime appruntime.Runtime,
	batchSize int,
) (*Service, error) {
	if repository == nil {
		return nil, fmt.Errorf("reconciliation repository is required")
	}

	if runtime == nil {
		return nil, fmt.Errorf("runtime adapter is required")
	}

	if batchSize <= 0 {
		batchSize = defaultBatchSize
	}

	return &Service{
		repository: repository,
		runtime:    runtime,
		batchSize:  batchSize,
	}, nil
}

// Reconcile scans all eligible VMs and returns their reconciliation results.
//
// The method is read-only: it does not change VM state, runtime state,
// or persisted runtime metadata.
func (s *Service) Reconcile(
	ctx context.Context,
) ([]Result, error) {
	var (
		results []Result
		cursor  string
	)

	for {
		if err := ctx.Err(); err != nil {
			return results, err
		}

		candidates, err := s.repository.ListCandidates(
			ctx,
			cursor,
			s.batchSize,
		)
		if err != nil {
			return results, fmt.Errorf(
				"list reconciliation candidates after %q: %w",
				cursor,
				err,
			)
		}

		if len(candidates) == 0 {
			return results, nil
		}

		for _, candidate := range candidates {
			if err := ctx.Err(); err != nil {
				return results, err
			}

			if candidate.VM == nil {
				return results, fmt.Errorf(
					"reconciliation candidate contains nil VM",
				)
			}

			result := s.reconcileCandidate(ctx, candidate)
			results = append(results, result)
		}

		// Advance the cursor using the final VM in this batch.
		cursor = candidates[len(candidates)-1].VM.ID
	}
}

// reconcileCandidate compares one VM's desired state with its actual runtime.
func (s *Service) reconcileCandidate(
	ctx context.Context,
	candidate Candidate,
) Result {
	machine := candidate.VM

	result := Result{
		VMID:         machine.ID,
		DesiredState: machine.State,
		LastSeenAt:   candidate.RuntimeLastSeenAt,
	}

	observed, err := s.runtime.Inspect(ctx, machine.ID)

	if err != nil {
		if errors.Is(err, appruntime.ErrRuntimeNotFound) {
			return s.classifyMissingRuntime(result)
		}

		result.Status = StatusInspectionError
		result.Details = "runtime inspection failed"
		result.Err = err

		return result
	}

	if observed == nil {
		result.Status = StatusInspectionError
		result.Details = "runtime inspection returned nil instance without an error"
		result.Err = fmt.Errorf("runtime inspection returned nil instance")

		return result
	}

	result.ObservedState = observed.State

	// Verify that the runtime belongs to the VM being reconciled.
	if observed.VMID != machine.ID ||
		observed.TenantID != machine.TenantID {
		result.Status = StatusDriftDetected
		result.Details = "runtime identity does not match VM identity"

		return result
	}

	// Verify resource configuration.
	if observed.CPU != machine.CPU ||
		observed.MemoryMB != machine.MemoryMB {
		result.Status = StatusDriftDetected
		result.Details = "runtime resource configuration differs from VM specification"

		return result
	}

	// A runtime that exists without corresponding persisted metadata
	// indicates a metadata consistency problem.
	if candidate.Runtime == nil {
		result.Status = StatusDriftDetected
		result.Details = "runtime exists but persisted runtime metadata is missing"

		return result
	}

	// Verify that the actual runtime identity matches persisted metadata.
	if observed.ID != candidate.Runtime.ID ||
		observed.RuntimeType != candidate.Runtime.RuntimeType {
		result.Status = StatusDriftDetected
		result.Details = "observed runtime identity differs from persisted metadata"

		return result
	}

	if isTransitionState(machine.State) {
		result.Status = StatusTransitionIncomplete
		result.Details = "VM is in a transitional state without an active operation"

		return result
	}

	expectedState, runtimeExpected := expectedRuntimeState(machine.State)

	if !runtimeExpected {
		result.Status = StatusDriftDetected
		result.Details = "runtime exists for a VM state that should not have an active runtime"

		return result
	}

	if observed.State != expectedState {
		result.Status = StatusDriftDetected
		result.Details = fmt.Sprintf(
			"runtime state mismatch: expected %s, observed %s",
			expectedState,
			observed.State,
		)

		return result
	}

	result.Status = StatusHealthy
	result.Details = "VM state and runtime state are consistent"

	return result
}

// classifyMissingRuntime determines whether runtime absence is expected
// for the VM's current lifecycle state.
func (s *Service) classifyMissingRuntime(result Result) Result {
	if isTransitionState(result.DesiredState) {
		result.Status = StatusTransitionIncomplete
		result.Details = "VM is in a transitional state without an active operation"

		return result
	}

	_, runtimeExpected := expectedRuntimeState(result.DesiredState)

	if runtimeExpected {
		result.Status = StatusRuntimeMissing
		result.Details = "VM requires a runtime but no runtime was found"

		return result
	}

	result.Status = StatusHealthy
	result.Details = "runtime absence is expected for this VM state"

	return result
}

// isTransitionState identifies lifecycle states that represent
// an operation in progress rather than a stable VM state.
func isTransitionState(state domainvm.State) bool {
	switch state {
	case domainvm.StateProvisioning,
		domainvm.StateStarting,
		domainvm.StateStopping,
		domainvm.StateTerminating:
		return true
	default:
		return false
	}
}

// expectedRuntimeState maps stable VM lifecycle states to their
// expected runtime states.
//
// The boolean is false when runtime absence is expected.
func expectedRuntimeState(
	state domainvm.State,
) (appruntime.RuntimeState, bool) {
	switch state {
	case domainvm.StateRequested,
		domainvm.StateScheduling,
		domainvm.StateFailed:
		return "", false

	case domainvm.StateRunning:
		return appruntime.RuntimeStateRunning, true

	case domainvm.StateStopped:
		return appruntime.RuntimeStateStopped, true

	case domainvm.StateTerminated:
		return appruntime.RuntimeStateTerminated, true

	default:
		return "", false
	}
}
