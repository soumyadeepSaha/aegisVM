package reconciliation

import (
	"context"
	"errors"
	"testing"

	appruntime "github.com/soumyadeepSaha/aegisVM/internal/application/runtime"
	domainvm "github.com/soumyadeepSaha/aegisVM/internal/domain/vm"
)

type fakeRepository struct {
	candidates []Candidate
	err        error
}

func (f *fakeRepository) ListCandidates(
	ctx context.Context,
	afterVMID string,
	limit int,
) ([]Candidate, error) {
	if f.err != nil {
		return nil, f.err
	}

	var result []Candidate

	for _, candidate := range f.candidates {
		if candidate.VM == nil || candidate.VM.ID <= afterVMID {
			continue
		}

		result = append(result, candidate)

		if len(result) == limit {
			break
		}
	}

	return result, nil
}

type fakeRuntime struct {
	instances map[string]*appruntime.RuntimeInstance
	errors    map[string]error
}

func (f *fakeRuntime) Create(
	ctx context.Context,
	spec appruntime.RuntimeSpec,
) (*appruntime.RuntimeInstance, error) {
	return nil, errors.New("unexpected Create call")
}

func (f *fakeRuntime) Start(ctx context.Context, vmID string) error {
	return errors.New("unexpected Start call")
}

func (f *fakeRuntime) Stop(ctx context.Context, vmID string) error {
	return errors.New("unexpected Stop call")
}

func (f *fakeRuntime) Terminate(ctx context.Context, vmID string) error {
	return errors.New("unexpected Terminate call")
}

func (f *fakeRuntime) Inspect(
	ctx context.Context,
	vmID string,
) (*appruntime.RuntimeInstance, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if err := f.errors[vmID]; err != nil {
		return nil, err
	}

	instance, ok := f.instances[vmID]
	if !ok {
		return nil, appruntime.ErrRuntimeNotFound
	}

	if instance == nil {
		return nil, nil
	}

	copy := *instance
	return &copy, nil
}

func newTestCandidate(
	vmID string,
	vmState domainvm.State,
) Candidate {
	machine := &domainvm.VM{
		ID:       vmID,
		TenantID: "tenant-1",
		CPU:      2,
		MemoryMB: 4096,
		State:    vmState,
		Version:  1,
	}

	return Candidate{
		VM: machine,
		Runtime: &appruntime.RuntimeInstance{
			ID:          "sim-" + vmID,
			VMID:        vmID,
			TenantID:    "tenant-1",
			CPU:         2,
			MemoryMB:    4096,
			RuntimeType: appruntime.RuntimeTypeSimulator,
			State:       appruntime.RuntimeStateRunning,
		},
	}
}

func newTestRuntime(
	vmID string,
	state appruntime.RuntimeState,
) *appruntime.RuntimeInstance {
	return &appruntime.RuntimeInstance{
		ID:          "sim-" + vmID,
		VMID:        vmID,
		TenantID:    "tenant-1",
		CPU:         2,
		MemoryMB:    4096,
		RuntimeType: appruntime.RuntimeTypeSimulator,
		State:       state,
	}
}

func TestServiceReconcile(t *testing.T) {
	tests := []struct {
		name           string
		candidate      Candidate
		runtime        *appruntime.RuntimeInstance
		runtimeError   error
		expectedStatus Status
	}{
		{
			name:           "healthy running VM",
			candidate:      newTestCandidate("vm-1", domainvm.StateRunning),
			runtime:        newTestRuntime("vm-1", appruntime.RuntimeStateRunning),
			expectedStatus: StatusHealthy,
		},
		{
			name:           "runtime state drift",
			candidate:      newTestCandidate("vm-2", domainvm.StateRunning),
			runtime:        newTestRuntime("vm-2", appruntime.RuntimeStateStopped),
			expectedStatus: StatusDriftDetected,
		},
		{
			name:           "runtime missing",
			candidate:      newTestCandidate("vm-3", domainvm.StateRunning),
			expectedStatus: StatusRuntimeMissing,
		},
		{
			name:           "runtime inspection error",
			candidate:      newTestCandidate("vm-4", domainvm.StateRunning),
			runtimeError:   errors.New("runtime connection failed"),
			expectedStatus: StatusInspectionError,
		},
		{
			name:      "runtime identity mismatch",
			candidate: newTestCandidate("vm-5", domainvm.StateRunning),
			runtime: &appruntime.RuntimeInstance{
				ID:          "sim-vm-5",
				VMID:        "different-vm",
				TenantID:    "tenant-1",
				CPU:         2,
				MemoryMB:    4096,
				RuntimeType: appruntime.RuntimeTypeSimulator,
				State:       appruntime.RuntimeStateRunning,
			},
			expectedStatus: StatusDriftDetected,
		},
		{
			name: "resource configuration mismatch",
			candidate: newTestCandidate(
				"vm-6",
				domainvm.StateRunning,
			),
			runtime: &appruntime.RuntimeInstance{
				ID:          "sim-vm-6",
				VMID:        "vm-6",
				TenantID:    "tenant-1",
				CPU:         4,
				MemoryMB:    4096,
				RuntimeType: appruntime.RuntimeTypeSimulator,
				State:       appruntime.RuntimeStateRunning,
			},
			expectedStatus: StatusDriftDetected,
		},
		{
			name: "runtime metadata missing",
			candidate: func() Candidate {
				candidate := newTestCandidate(
					"vm-7",
					domainvm.StateRunning,
				)
				candidate.Runtime = nil
				return candidate
			}(),
			runtime:        newTestRuntime("vm-7", appruntime.RuntimeStateRunning),
			expectedStatus: StatusDriftDetected,
		},
		{
			name:           "runtime missing for requested VM",
			candidate:      newTestCandidate("vm-8", domainvm.StateRequested),
			expectedStatus: StatusHealthy,
		},
		{
			name:           "nil runtime inspection result",
			candidate:      newTestCandidate("vm-9", domainvm.StateRunning),
			runtime:        nil,
			runtimeError:   nil,
			expectedStatus: StatusInspectionError,
		}, {
			name:           "provisioning with created runtime",
			candidate:      newTestCandidate("vm-10", domainvm.StateProvisioning),
			runtime:        newTestRuntime("vm-10", appruntime.RuntimeStateCreated),
			expectedStatus: StatusTransitionIncomplete,
		},
		{
			name:           "provisioning with missing runtime",
			candidate:      newTestCandidate("vm-11", domainvm.StateProvisioning),
			expectedStatus: StatusTransitionIncomplete,
		},
		{
			name:           "starting with stopped runtime",
			candidate:      newTestCandidate("vm-12", domainvm.StateStarting),
			runtime:        newTestRuntime("vm-12", appruntime.RuntimeStateStopped),
			expectedStatus: StatusTransitionIncomplete,
		},
		{
			name:           "stopping with running runtime",
			candidate:      newTestCandidate("vm-13", domainvm.StateStopping),
			runtime:        newTestRuntime("vm-13", appruntime.RuntimeStateRunning),
			expectedStatus: StatusTransitionIncomplete,
		},
		{
			name:           "terminating with stopped runtime",
			candidate:      newTestCandidate("vm-14", domainvm.StateTerminating),
			runtime:        newTestRuntime("vm-14", appruntime.RuntimeStateStopped),
			expectedStatus: StatusTransitionIncomplete,
		},
		{
			name:           "failed VM with missing runtime",
			candidate:      newTestCandidate("vm-15", domainvm.StateFailed),
			expectedStatus: StatusHealthy,
		},
		{
			name:           "failed VM with existing runtime",
			candidate:      newTestCandidate("vm-16", domainvm.StateFailed),
			runtime:        newTestRuntime("vm-16", appruntime.RuntimeStateRunning),
			expectedStatus: StatusDriftDetected,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vmID := tt.candidate.VM.ID

			repository := &fakeRepository{
				candidates: []Candidate{tt.candidate},
			}

			runtime := &fakeRuntime{
				instances: make(map[string]*appruntime.RuntimeInstance),
				errors:    make(map[string]error),
			}

			if tt.runtime != nil {
				runtime.instances[vmID] = tt.runtime
			}

			if tt.name == "nil runtime inspection result" {
				runtime.instances[vmID] = nil
			}

			if tt.runtimeError != nil {
				runtime.errors[vmID] = tt.runtimeError
			}

			service, err := NewService(repository, runtime, 10)
			if err != nil {
				t.Fatalf("create service: %v", err)
			}

			results, err := service.Reconcile(context.Background())
			if err != nil {
				t.Fatalf("reconcile: %v", err)
			}

			if len(results) != 1 {
				t.Fatalf("expected 1 result, got %d", len(results))
			}

			if results[0].Status != tt.expectedStatus {
				t.Errorf(
					"expected status %s, got %s",
					tt.expectedStatus,
					results[0].Status,
				)
			}
		})
	}
}

func TestNewServiceValidation(t *testing.T) {
	runtime := &fakeRuntime{
		instances: make(map[string]*appruntime.RuntimeInstance),
		errors:    make(map[string]error),
	}

	repository := &fakeRepository{}

	if _, err := NewService(nil, runtime, 10); err == nil {
		t.Error("expected error for nil repository")
	}

	if _, err := NewService(repository, nil, 10); err == nil {
		t.Error("expected error for nil runtime")
	}

	service, err := NewService(repository, runtime, 0)
	if err != nil {
		t.Fatalf("expected default batch size, got error: %v", err)
	}

	if service.batchSize != defaultBatchSize {
		t.Errorf(
			"expected default batch size %d, got %d",
			defaultBatchSize,
			service.batchSize,
		)
	}
}

func TestServiceReconcilePagination(t *testing.T) {
	candidates := []Candidate{
		newTestCandidate("vm-1", domainvm.StateRunning),
		newTestCandidate("vm-2", domainvm.StateRunning),
		newTestCandidate("vm-3", domainvm.StateRunning),
		newTestCandidate("vm-4", domainvm.StateRunning),
		newTestCandidate("vm-5", domainvm.StateRunning),
	}

	runtime := &fakeRuntime{
		instances: make(map[string]*appruntime.RuntimeInstance),
		errors:    make(map[string]error),
	}

	for _, candidate := range candidates {
		runtime.instances[candidate.VM.ID] = newTestRuntime(
			candidate.VM.ID,
			appruntime.RuntimeStateRunning,
		)
	}

	repository := &fakeRepository{
		candidates: candidates,
	}

	service, err := NewService(repository, runtime, 2)
	if err != nil {
		t.Fatalf("create service: %v", err)
	}

	results, err := service.Reconcile(context.Background())
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	if len(results) != 5 {
		t.Fatalf("expected 5 results, got %d", len(results))
	}

	for i, result := range results {
		expectedVMID := candidates[i].VM.ID

		if result.VMID != expectedVMID {
			t.Errorf(
				"result %d: expected VM %s, got %s",
				i,
				expectedVMID,
				result.VMID,
			)
		}

		if result.Status != StatusHealthy {
			t.Errorf(
				"expected HEALTHY for %s, got %s",
				result.VMID,
				result.Status,
			)
		}
	}
}

func TestServiceReconcileCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	repository := &fakeRepository{
		candidates: []Candidate{
			newTestCandidate("vm-1", domainvm.StateRunning),
		},
	}

	runtime := &fakeRuntime{
		instances: make(map[string]*appruntime.RuntimeInstance),
		errors:    make(map[string]error),
	}

	service, err := NewService(repository, runtime, 10)
	if err != nil {
		t.Fatalf("create service: %v", err)
	}

	results, err := service.Reconcile(ctx)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}

	if len(results) != 0 {
		t.Errorf("expected no results, got %d", len(results))
	}
}
