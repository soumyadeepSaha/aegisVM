package vm

import (
	"context"
	"fmt"

	domainvm "github.com/soumyadeepSaha/aegisVM/internal/domain/vm"
)

// Repository defines the persistence operations required by VM use cases.
type Repository interface {
	Save(ctx context.Context, machine *domainvm.VM) error
}

// CreateVMInput contains the data required to create a VM.
type CreateVMInput struct {
	ID       string
	TenantID string
	CPU      int
	MemoryMB int
}

// CreateVMUseCase coordinates VM creation.
type CreateVMUseCase struct {
	repository Repository
}

// NewCreateVMUseCase constructs the use case.
func NewCreateVMUseCase(repository Repository) *CreateVMUseCase {
	return &CreateVMUseCase{
		repository: repository,
	}
}

// Execute creates and persists a VM.
func (uc *CreateVMUseCase) Execute(
	ctx context.Context,
	input CreateVMInput,
) (*domainvm.VM, error) {

	// Create a valid domain entity.
	machine, err := domainvm.NewVM(
		input.ID,
		input.TenantID,
		input.CPU,
		input.MemoryMB,
	)
	if err != nil {
		return nil, err
	}

	// Persist the VM through the repository abstraction.
	if err := uc.repository.Save(ctx, machine); err != nil {
		return nil, fmt.Errorf("persist VM: %w", err)
	}

	return machine, nil
}
