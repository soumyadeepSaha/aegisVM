package vm

import (
	"context"
	"errors"
	"testing"

	domainvm "github.com/soumyadeepSaha/aegisVM/internal/domain/vm"
)

// fakeRepository simulates VM persistence without a database.
type fakeRepository struct {
	saved     *domainvm.VM
	saveErr   error
	saveCalls int
}

func (r *fakeRepository) Save(
	ctx context.Context,
	machine *domainvm.VM,
) error {
	r.saveCalls++

	if r.saveErr != nil {
		return r.saveErr
	}

	r.saved = machine
	return nil
}

func TestCreateVMUseCaseSuccess(t *testing.T) {
	repo := &fakeRepository{}
	useCase := NewCreateVMUseCase(repo)

	input := CreateVMInput{
		ID:       "vm-001",
		TenantID: "tenant-001",
		CPU:      2,
		MemoryMB: 4096,
	}

	result, err := useCase.Execute(context.Background(), input)

	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if result == nil {
		t.Fatal("expected VM, got nil")
	}

	if result.State != domainvm.StateRequested {
		t.Errorf("expected REQUESTED, got %s", result.State)
	}

	if repo.saveCalls != 1 {
		t.Errorf("expected 1 save call, got %d", repo.saveCalls)
	}

	if repo.saved != result {
		t.Error("expected repository to save the created VM")
	}
}

func TestCreateVMUseCaseInvalidInput(t *testing.T) {
	repo := &fakeRepository{}
	useCase := NewCreateVMUseCase(repo)

	input := CreateVMInput{
		ID:       "",
		TenantID: "tenant-001",
		CPU:      2,
		MemoryMB: 4096,
	}

	result, err := useCase.Execute(context.Background(), input)

	if !errors.Is(err, domainvm.ErrInvalidVMID) {
		t.Fatalf("expected invalid VM ID error, got %v", err)
	}

	if result != nil {
		t.Error("expected nil VM for invalid input")
	}

	if repo.saveCalls != 0 {
		t.Errorf("repository should not be called, got %d calls", repo.saveCalls)
	}
}

func TestCreateVMUseCaseRepositoryFailure(t *testing.T) {
	expectedErr := errors.New("database unavailable")

	repo := &fakeRepository{
		saveErr: expectedErr,
	}

	useCase := NewCreateVMUseCase(repo)

	input := CreateVMInput{
		ID:       "vm-001",
		TenantID: "tenant-001",
		CPU:      2,
		MemoryMB: 4096,
	}

	result, err := useCase.Execute(context.Background(), input)

	if !errors.Is(err, expectedErr) {
		t.Fatalf("expected repository error, got %v", err)
	}

	if result != nil {
		t.Error("expected nil VM when persistence fails")
	}

	if repo.saveCalls != 1 {
		t.Errorf("expected 1 save call, got %d", repo.saveCalls)
	}
}
