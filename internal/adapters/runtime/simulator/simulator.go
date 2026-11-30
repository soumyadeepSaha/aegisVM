package simulator

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	appruntime "github.com/soumyadeepSaha/aegisVM/internal/application/runtime"
)

type Simulator struct {
	mu        sync.RWMutex
	instances map[string]*appruntime.RuntimeInstance
}

func New() *Simulator {
	return &Simulator{
		instances: make(map[string]*appruntime.RuntimeInstance),
	}
}

var _ appruntime.Runtime = (*Simulator)(nil)

func (s *Simulator) Create(
	ctx context.Context,
	spec appruntime.RuntimeSpec,
) (*appruntime.RuntimeInstance, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if strings.TrimSpace(spec.VMID) == "" ||
		strings.TrimSpace(spec.TenantID) == "" ||
		spec.CPU <= 0 ||
		spec.MemoryMB <= 0 {
		return nil, appruntime.ErrInvalidRuntimeSpec
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if existing, exists := s.instances[spec.VMID]; exists {
		if existing.TenantID != spec.TenantID ||
			existing.CPU != spec.CPU ||
			existing.MemoryMB != spec.MemoryMB {
			return nil, appruntime.ErrRuntimeConflict
		}

		return cloneInstance(existing), nil
	}

	now := time.Now().UTC()

	instance := &appruntime.RuntimeInstance{
		ID:          fmt.Sprintf("sim-%s", spec.VMID),
		VMID:        spec.VMID,
		TenantID:    spec.TenantID,
		CPU:         spec.CPU,
		MemoryMB:    spec.MemoryMB,
		RuntimeType: appruntime.RuntimeTypeSimulator,
		State:       appruntime.RuntimeStateCreated,
		CreatedAt:   now,
		UpdatedAt:   now,
	}

	s.instances[spec.VMID] = instance

	return cloneInstance(instance), nil
}

func (s *Simulator) Inspect(
	ctx context.Context,
	vmID string,
) (*appruntime.RuntimeInstance, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if strings.TrimSpace(vmID) == "" {
		return nil, appruntime.ErrInvalidRuntimeSpec
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	instance, exists := s.instances[vmID]
	if !exists {
		return nil, appruntime.ErrRuntimeNotFound
	}

	return cloneInstance(instance), nil
}

func (s *Simulator) Start(ctx context.Context, vmID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if strings.TrimSpace(vmID) == "" {
		return appruntime.ErrInvalidRuntimeSpec
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	instance, exists := s.instances[vmID]
	if !exists {
		return appruntime.ErrRuntimeNotFound
	}

	if instance.State == appruntime.RuntimeStateRunning {
		return nil
	}

	if instance.State != appruntime.RuntimeStateCreated &&
		instance.State != appruntime.RuntimeStateStopped {
		return appruntime.ErrInvalidRuntimeState
	}

	instance.State = appruntime.RuntimeStateRunning
	instance.UpdatedAt = time.Now().UTC()

	return nil
}

func (s *Simulator) Stop(ctx context.Context, vmID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if strings.TrimSpace(vmID) == "" {
		return appruntime.ErrInvalidRuntimeSpec
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	instance, exists := s.instances[vmID]
	if !exists {
		return appruntime.ErrRuntimeNotFound
	}

	if instance.State == appruntime.RuntimeStateStopped {
		return nil
	}

	if instance.State != appruntime.RuntimeStateRunning {
		return appruntime.ErrInvalidRuntimeState
	}

	instance.State = appruntime.RuntimeStateStopped
	instance.UpdatedAt = time.Now().UTC()

	return nil
}

func (s *Simulator) Terminate(ctx context.Context, vmID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if strings.TrimSpace(vmID) == "" {
		return appruntime.ErrInvalidRuntimeSpec
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	instance, exists := s.instances[vmID]
	if !exists {
		return appruntime.ErrRuntimeNotFound
	}

	if instance.State == appruntime.RuntimeStateTerminated {
		return nil
	}

	instance.State = appruntime.RuntimeStateTerminated
	instance.UpdatedAt = time.Now().UTC()

	return nil
}

func cloneInstance(
	instance *appruntime.RuntimeInstance,
) *appruntime.RuntimeInstance {
	if instance == nil {
		return nil
	}

	cloned := *instance
	return &cloned
}
