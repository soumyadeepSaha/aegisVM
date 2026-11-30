package provisioning

import (
	"context"
	"errors"

	domainvm "github.com/soumyadeepSaha/aegisVM/internal/domain/vm"
)

var (
	ErrVMNotFound         = errors.New("VM not found for operation")
	ErrConcurrentVMUpdate = errors.New("VM was modified by another operation")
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
}
