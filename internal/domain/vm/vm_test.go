package vm

import (
	"errors"
	"testing"
)

func TestNewVM(t *testing.T) {
	vm, err := NewVM("vm-001", "tenant-001", 2, 4096)

	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if vm.State != StateRequested {
		t.Errorf("expected state REQUESTED, got %s", vm.State)
	}

	if vm.Version != 1 {
		t.Errorf("expected version 1, got %d", vm.Version)
	}

	if vm.CPU != 2 || vm.MemoryMB != 4096 {
		t.Errorf("unexpected VM resources")
	}

	if vm.CreatedAt.IsZero() || vm.UpdatedAt.IsZero() {
		t.Errorf("expected timestamps to be initialized")
	}
}

func TestNewVMRejectsInvalidInput(t *testing.T) {
	tests := []struct {
		name     string
		id       string
		tenantID string
		cpu      int
		memoryMB int
		wantErr  error
	}{
		{"empty VM ID", "", "tenant-001", 2, 4096, ErrInvalidVMID},
		{"empty tenant ID", "vm-001", "", 2, 4096, ErrInvalidTenantID},
		{"zero CPU", "vm-001", "tenant-001", 0, 4096, ErrInvalidCPU},
		{"negative CPU", "vm-001", "tenant-001", -1, 4096, ErrInvalidCPU},
		{"zero memory", "vm-001", "tenant-001", 2, 0, ErrInvalidMemory},
		{"negative memory", "vm-001", "tenant-001", 2, -1, ErrInvalidMemory},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewVM(tt.id, tt.tenantID, tt.cpu, tt.memoryMB)

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("expected error %v, got %v", tt.wantErr, err)
			}
		})
	}
}

func TestVMTransition(t *testing.T) {
	vm, err := NewVM("vm-001", "tenant-001", 2, 4096)
	if err != nil {
		t.Fatal(err)
	}

	err = vm.Transition(StateScheduling)
	if err != nil {
		t.Fatalf("expected valid transition, got %v", err)
	}

	if vm.State != StateScheduling {
		t.Errorf("expected SCHEDULING, got %s", vm.State)
	}

	if vm.Version != 2 {
		t.Errorf("expected version 2, got %d", vm.Version)
	}
}

func TestVMRejectsInvalidTransition(t *testing.T) {
	vm, err := NewVM("vm-001", "tenant-001", 2, 4096)
	if err != nil {
		t.Fatal(err)
	}

	err = vm.Transition(StateRunning)

	if !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("expected invalid transition error, got %v", err)
	}

	if vm.State != StateRequested {
		t.Errorf("state changed despite invalid transition: %s", vm.State)
	}

	if vm.Version != 1 {
		t.Errorf("version changed despite invalid transition: %d", vm.Version)
	}
}
