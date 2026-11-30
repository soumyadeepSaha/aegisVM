package provisioning

import (
	"context"
	"errors"

	appruntime "github.com/soumyadeepSaha/aegisVM/internal/application/runtime"
	domainvm "github.com/soumyadeepSaha/aegisVM/internal/domain/vm"
)

var (
	ErrVMNotFound              = errors.New("VM not found for operation")
	ErrConcurrentVMUpdate      = errors.New("VM was modified by another operation")
	ErrRuntimeIdentityConflict = errors.New("runtime identity conflicts with persisted instance")
)

// Repository defines the persistence operations required
// by the VM provisioning workflow.
type Repository interface {
	// GetByOperation loads the VM associated with a tenant-scoped operation.
	GetByOperation(
		ctx context.Context,
		tenantID string,
		operationID string,
	) (*domainvm.VM, error)

	// UpdateState persists a domain-validated VM state transition.
	// expectedVersion protects against concurrent modifications.
	UpdateState(
		ctx context.Context,
		machine *domainvm.VM,
		expectedVersion int64,
	) error

	// UpsertRuntimeInstance persists the runtime identity and its
	// latest observed state. Repeated observations are idempotent.
	UpsertRuntimeInstance(
		ctx context.Context,
		instance *appruntime.RuntimeInstance,
	) error
}
