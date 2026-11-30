package reconciliation

import (
	"time"

	appruntime "github.com/soumyadeepSaha/aegisVM/internal/application/runtime"
	domainvm "github.com/soumyadeepSaha/aegisVM/internal/domain/vm"
)

// Status represents the outcome of reconciling a VM.
type Status string

const (
	// StatusHealthy means runtime presence and state are consistent
    // with the VM's desired lifecycle state.
    StatusHealthy Status = "HEALTHY"

	// StatusDriftDetected means the runtime exists but differs
	// from the desired VM state.
	StatusDriftDetected Status = "DRIFT_DETECTED"

	// StatusRuntimeMissing means the runtime could not be found.
	StatusRuntimeMissing Status = "RUNTIME_MISSING"

	// StatusInspectionError means the runtime could not be inspected
	// because of an unexpected error.
	StatusInspectionError Status = "INSPECTION_ERROR"

	// StatusTransitionIncomplete means the VM is in a transitional
	// lifecycle state without an active operation.
	StatusTransitionIncomplete Status = "TRANSITION_INCOMPLETE"
)

// Result represents the reconciliation outcome for one VM.
type Result struct {
	VMID          string
	DesiredState  domainvm.State
	ObservedState appruntime.RuntimeState
	Status        Status

	// LastSeenAt is the timestamp of the last persisted runtime observation.
	LastSeenAt *time.Time

	// Details explains the reconciliation outcome.
	Details string

	// Err contains an inspection error, if one occurred.
	Err error
}
