package vm

import (
	"context"
	"crypto/rand"
	"fmt"
	"strings"
	"time"

	"github.com/soumyadeepSaha/aegisVM/internal/domain/idempotency"
	domainvm "github.com/soumyadeepSaha/aegisVM/internal/domain/vm"
)

// CreateVMInput contains the client request.
type CreateVMInput struct {
	ID             string
	TenantID       string
	CPU            int
	MemoryMB       int
	IdempotencyKey string
}

// CreateVMCommand contains everything required for atomic persistence.
type CreateVMCommand struct {
	VM             *domainvm.VM
	OperationID    string
	IdempotencyKey string
	Fingerprint    string
	ExpiresAt      time.Time
}

// CreateVMRepositoryResult represents the persistence result.
type CreateVMRepositoryResult struct {
	VM          *domainvm.VM
	OperationID string
	Replayed    bool
}

// Repository defines the persistence operations required by VM use cases.
type Repository interface {
	CreateIdempotently(
		ctx context.Context,
		command CreateVMCommand,
	) (*CreateVMRepositoryResult, error)
}

// CreateVMResult is returned to the caller.
type CreateVMResult struct {
	VM          *domainvm.VM
	OperationID string
	Replayed    bool
}

type CreateVMUseCase struct {
	repository Repository
}

func NewCreateVMUseCase(repository Repository) *CreateVMUseCase {
	return &CreateVMUseCase{
		repository: repository,
	}
}

// Execute validates and persists a VM creation request idempotently.
func (uc *CreateVMUseCase) Execute(
	ctx context.Context,
	input CreateVMInput,
) (*CreateVMResult, error) {

	if strings.TrimSpace(input.IdempotencyKey) == "" {
		return nil, idempotency.ErrEmptyKey
	}

	machine, err := domainvm.NewVM(
		input.ID,
		input.TenantID,
		input.CPU,
		input.MemoryMB,
	)
	if err != nil {
		return nil, err
	}

	fingerprint, err := RequestFingerprint(input)
	if err != nil {
		return nil, fmt.Errorf("generate request fingerprint: %w", err)
	}

	operationID, err := newOperationID()
	if err != nil {
		return nil, fmt.Errorf("generate operation ID: %w", err)
	}

	command := CreateVMCommand{
		VM:             machine,
		OperationID:    operationID,
		IdempotencyKey: input.IdempotencyKey,
		Fingerprint:    fingerprint,
		ExpiresAt:      time.Now().UTC().Add(24 * time.Hour),
	}

	persisted, err := uc.repository.CreateIdempotently(ctx, command)
	if err != nil {
		return nil, fmt.Errorf("create VM idempotently: %w", err)
	}

	return &CreateVMResult{
		VM:          persisted.VM,
		OperationID: persisted.OperationID,
		Replayed:    persisted.Replayed,
	}, nil
}

// newOperationID generates a UUID v4 using the standard library.
func newOperationID() (string, error) {
	var id [16]byte

	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}

	id[6] = (id[6] & 0x0f) | 0x40
	id[8] = (id[8] & 0x3f) | 0x80

	return fmt.Sprintf(
		"%x-%x-%x-%x-%x",
		id[0:4],
		id[4:6],
		id[6:8],
		id[8:10],
		id[10:16],
	), nil
}
