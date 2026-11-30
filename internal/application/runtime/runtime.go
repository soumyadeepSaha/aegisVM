package runtime

import (
	"context"
	"errors"
	"time"
)

type RuntimeType string

const (
	RuntimeTypeSimulator   RuntimeType = "SIMULATOR"
	RuntimeTypeFirecracker RuntimeType = "FIRECRACKER"
)

type RuntimeState string

const (
	RuntimeStateCreated    RuntimeState = "CREATED"
	RuntimeStateRunning    RuntimeState = "RUNNING"
	RuntimeStateStopped    RuntimeState = "STOPPED"
	RuntimeStateTerminated RuntimeState = "TERMINATED"
	RuntimeStateFailed     RuntimeState = "FAILED"
)

type RuntimeSpec struct {
	VMID     string
	TenantID string
	CPU      int
	MemoryMB int
}

type RuntimeInstance struct {
	ID          string
	VMID        string
	TenantID    string
	CPU         int
	MemoryMB    int
	RuntimeType RuntimeType
	State       RuntimeState
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type Runtime interface {
	Create(ctx context.Context, spec RuntimeSpec) (*RuntimeInstance, error)
	Start(ctx context.Context, vmID string) error
	Stop(ctx context.Context, vmID string) error
	Terminate(ctx context.Context, vmID string) error
	Inspect(ctx context.Context, vmID string) (*RuntimeInstance, error)
}

var (
	ErrInvalidRuntimeSpec  = errors.New("invalid runtime spec")
	ErrRuntimeNotFound     = errors.New("runtime instance not found")
	ErrRuntimeConflict     = errors.New("runtime instance conflicts with existing instance")
	ErrInvalidRuntimeState = errors.New("invalid runtime state transition")
)
