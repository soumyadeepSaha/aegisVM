package simulator

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	appruntime "github.com/soumyadeepSaha/aegisVM/internal/application/runtime"
)

func testSpec() appruntime.RuntimeSpec {
	return appruntime.RuntimeSpec{
		VMID:     "vm-123",
		TenantID: "tenant-1",
		CPU:      2,
		MemoryMB: 2048,
	}
}

func TestCreate(t *testing.T) {
	s := New()

	instance, err := s.Create(context.Background(), testSpec())
	if err != nil {
		t.Fatalf("create runtime: %v", err)
	}

	if instance.VMID != "vm-123" {
		t.Errorf("expected VM ID vm-123, got %s", instance.VMID)
	}

	if instance.TenantID != "tenant-1" {
		t.Errorf("expected tenant-1, got %s", instance.TenantID)
	}

	if instance.CPU != 2 || instance.MemoryMB != 2048 {
		t.Errorf("unexpected runtime configuration: CPU=%d MemoryMB=%d",
			instance.CPU, instance.MemoryMB)
	}

	if instance.RuntimeType != appruntime.RuntimeTypeSimulator {
		t.Errorf("unexpected runtime type: %s", instance.RuntimeType)
	}

	if instance.State != appruntime.RuntimeStateCreated {
		t.Errorf("expected CREATED, got %s", instance.State)
	}

	if instance.ID == "" {
		t.Fatal("runtime instance ID must not be empty")
	}
}

func TestCreateIsIdempotent(t *testing.T) {
	s := New()
	ctx := context.Background()
	spec := testSpec()

	first, err := s.Create(ctx, spec)
	if err != nil {
		t.Fatalf("first create: %v", err)
	}

	second, err := s.Create(ctx, spec)
	if err != nil {
		t.Fatalf("second create: %v", err)
	}

	if first.ID != second.ID {
		t.Errorf("expected same runtime ID, got %s and %s",
			first.ID, second.ID)
	}

	if first.CreatedAt != second.CreatedAt {
		t.Error("repeated creation should preserve original creation time")
	}
}

func TestCreateRejectsConfigurationConflict(t *testing.T) {
	tests := []struct {
		name   string
		modify func(*appruntime.RuntimeSpec)
	}{
		{
			name: "different tenant",
			modify: func(spec *appruntime.RuntimeSpec) {
				spec.TenantID = "tenant-2"
			},
		},
		{
			name: "different CPU",
			modify: func(spec *appruntime.RuntimeSpec) {
				spec.CPU = 4
			},
		},
		{
			name: "different memory",
			modify: func(spec *appruntime.RuntimeSpec) {
				spec.MemoryMB = 4096
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := New()
			ctx := context.Background()

			_, err := s.Create(ctx, testSpec())
			if err != nil {
				t.Fatalf("initial create: %v", err)
			}

			conflictingSpec := testSpec()
			tt.modify(&conflictingSpec)

			_, err = s.Create(ctx, conflictingSpec)

			if !errors.Is(err, appruntime.ErrRuntimeConflict) {
				t.Fatalf("expected ErrRuntimeConflict, got %v", err)
			}
		})
	}
}

func TestCreateRejectsInvalidSpecification(t *testing.T) {
	tests := []struct {
		name   string
		modify func(*appruntime.RuntimeSpec)
	}{
		{
			name: "missing VM ID",
			modify: func(spec *appruntime.RuntimeSpec) {
				spec.VMID = ""
			},
		},
		{
			name: "missing tenant ID",
			modify: func(spec *appruntime.RuntimeSpec) {
				spec.TenantID = ""
			},
		},
		{
			name: "zero CPU",
			modify: func(spec *appruntime.RuntimeSpec) {
				spec.CPU = 0
			},
		},
		{
			name: "negative memory",
			modify: func(spec *appruntime.RuntimeSpec) {
				spec.MemoryMB = -1
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := New()
			spec := testSpec()
			tt.modify(&spec)

			_, err := s.Create(context.Background(), spec)

			if !errors.Is(err, appruntime.ErrInvalidRuntimeSpec) {
				t.Fatalf("expected ErrInvalidRuntimeSpec, got %v", err)
			}
		})
	}
}

func TestLifecycle(t *testing.T) {
	s := New()
	ctx := context.Background()

	_, err := s.Create(ctx, testSpec())
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	// CREATED -> RUNNING
	if err := s.Start(ctx, "vm-123"); err != nil {
		t.Fatalf("start: %v", err)
	}

	// Repeated start is idempotent.
	if err := s.Start(ctx, "vm-123"); err != nil {
		t.Fatalf("repeated start: %v", err)
	}

	instance, err := s.Inspect(ctx, "vm-123")
	if err != nil {
		t.Fatalf("inspect running instance: %v", err)
	}

	if instance.State != appruntime.RuntimeStateRunning {
		t.Fatalf("expected RUNNING, got %s", instance.State)
	}

	// RUNNING -> STOPPED
	if err := s.Stop(ctx, "vm-123"); err != nil {
		t.Fatalf("stop: %v", err)
	}

	// Repeated stop is idempotent.
	if err := s.Stop(ctx, "vm-123"); err != nil {
		t.Fatalf("repeated stop: %v", err)
	}

	// STOPPED -> RUNNING
	if err := s.Start(ctx, "vm-123"); err != nil {
		t.Fatalf("restart: %v", err)
	}

	// RUNNING -> TERMINATED
	if err := s.Terminate(ctx, "vm-123"); err != nil {
		t.Fatalf("terminate: %v", err)
	}

	// Repeated termination is idempotent.
	if err := s.Terminate(ctx, "vm-123"); err != nil {
		t.Fatalf("repeated terminate: %v", err)
	}

	instance, err = s.Inspect(ctx, "vm-123")
	if err != nil {
		t.Fatalf("inspect terminated instance: %v", err)
	}

	if instance.State != appruntime.RuntimeStateTerminated {
		t.Fatalf("expected TERMINATED, got %s", instance.State)
	}
}

func TestInvalidLifecycleTransitions(t *testing.T) {
	s := New()
	ctx := context.Background()

	_, err := s.Create(ctx, testSpec())
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	// CREATED -> STOPPED is not allowed.
	if err := s.Stop(ctx, "vm-123"); !errors.Is(err, appruntime.ErrInvalidRuntimeState) {
		t.Errorf("expected invalid state when stopping CREATED instance, got %v", err)
	}

	if err := s.Terminate(ctx, "vm-123"); err != nil {
		t.Fatalf("terminate: %v", err)
	}

	// TERMINATED -> RUNNING is not allowed.
	if err := s.Start(ctx, "vm-123"); !errors.Is(err, appruntime.ErrInvalidRuntimeState) {
		t.Errorf("expected invalid state when starting TERMINATED instance, got %v", err)
	}
}

func TestInspectReturnsCopy(t *testing.T) {
	s := New()
	ctx := context.Background()

	_, err := s.Create(ctx, testSpec())
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	instance, err := s.Inspect(ctx, "vm-123")
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}

	// Mutating the returned object must not mutate simulator state.
	instance.State = appruntime.RuntimeStateTerminated
	instance.TenantID = "attacker-tenant"

	actual, err := s.Inspect(ctx, "vm-123")
	if err != nil {
		t.Fatalf("inspect again: %v", err)
	}

	if actual.State != appruntime.RuntimeStateCreated {
		t.Errorf("internal state was unexpectedly modified: %s", actual.State)
	}

	if actual.TenantID != "tenant-1" {
		t.Errorf("internal tenant was unexpectedly modified: %s", actual.TenantID)
	}
}

func TestOperationsReturnNotFound(t *testing.T) {
	s := New()
	ctx := context.Background()

	tests := []struct {
		name string
		run  func() error
	}{
		{
			name: "start",
			run:  func() error { return s.Start(ctx, "missing-vm") },
		},
		{
			name: "stop",
			run:  func() error { return s.Stop(ctx, "missing-vm") },
		},
		{
			name: "terminate",
			run:  func() error { return s.Terminate(ctx, "missing-vm") },
		},
		{
			name: "inspect",
			run: func() error {
				_, err := s.Inspect(ctx, "missing-vm")
				return err
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.run()
			if !errors.Is(err, appruntime.ErrRuntimeNotFound) {
				t.Fatalf("expected ErrRuntimeNotFound, got %v", err)
			}
		})
	}
}

func TestOperationsRespectContextCancellation(t *testing.T) {
	s := New()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, createErr := s.Create(ctx, testSpec())
	if !errors.Is(createErr, context.Canceled) {
		t.Errorf("Create: expected context.Canceled, got %v", createErr)
	}

	_, inspectErr := s.Inspect(ctx, "vm-123")
	if !errors.Is(inspectErr, context.Canceled) {
		t.Errorf("Inspect: expected context.Canceled, got %v", inspectErr)
	}

	if err := s.Start(ctx, "vm-123"); !errors.Is(err, context.Canceled) {
		t.Errorf("Start: expected context.Canceled, got %v", err)
	}

	if err := s.Stop(ctx, "vm-123"); !errors.Is(err, context.Canceled) {
		t.Errorf("Stop: expected context.Canceled, got %v", err)
	}

	if err := s.Terminate(ctx, "vm-123"); !errors.Is(err, context.Canceled) {
		t.Errorf("Terminate: expected context.Canceled, got %v", err)
	}
}

func TestConcurrentCreateProducesSingleInstance(t *testing.T) {
	s := New()
	ctx := context.Background()

	const workers = 50

	var wg sync.WaitGroup
	var mu sync.Mutex

	ids := make(map[string]bool)
	errs := make([]error, 0)

	for i := 0; i < workers; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			instance, err := s.Create(ctx, testSpec())

			mu.Lock()
			defer mu.Unlock()

			if err != nil {
				errs = append(errs, err)
				return
			}

			ids[instance.ID] = true
		}()
	}

	wg.Wait()

	if len(errs) > 0 {
		t.Fatalf("concurrent creation errors: %v", errs)
	}

	if len(ids) != 1 {
		t.Fatalf("expected exactly one runtime instance, got %d", len(ids))
	}

	instance, err := s.Inspect(ctx, "vm-123")
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}

	if instance.ID != fmt.Sprintf("sim-%s", instance.VMID) {
		t.Errorf("unexpected runtime instance ID: %s", instance.ID)
	}
}
