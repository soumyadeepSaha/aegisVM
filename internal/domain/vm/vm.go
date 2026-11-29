package vm

import (
	"errors"
	"time"
)

var (
	ErrInvalidVMID       = errors.New("VM ID cannot be empty")
	ErrInvalidTenantID   = errors.New("tenant ID cannot be empty")
	ErrInvalidCPU        = errors.New("CPU must be greater than zero")
	ErrInvalidMemory     = errors.New("memory must be greater than zero")
	ErrInvalidTransition = errors.New("invalid VM state transition")
)

// VM represents a virtual machine in the AegisVM domain.
type VM struct {
	ID        string
	TenantID  string
	CPU       int
	MemoryMB  int
	State     State
	Version   int64
	CreatedAt time.Time
	UpdatedAt time.Time
}

// NewVM creates a new VM in the REQUESTED state.
func NewVM(id, tenantID string, cpu, memoryMB int) (*VM, error) {
	if id == "" {
		return nil, ErrInvalidVMID
	}

	if tenantID == "" {
		return nil, ErrInvalidTenantID
	}

	if cpu <= 0 {
		return nil, ErrInvalidCPU
	}

	if memoryMB <= 0 {
		return nil, ErrInvalidMemory
	}

	now := time.Now().UTC()

	return &VM{
		ID:        id,
		TenantID:  tenantID,
		CPU:       cpu,
		MemoryMB:  memoryMB,
		State:     StateRequested,
		Version:   1,
		CreatedAt: now,
		UpdatedAt: now,
	}, nil
}

// Transition changes the VM state if the transition is allowed.
func (v *VM) Transition(next State) error {
	if !CanTransition(v.State, next) {
		return ErrInvalidTransition
	}

	v.State = next
	v.Version++
	v.UpdatedAt = time.Now().UTC()

	return nil
}
