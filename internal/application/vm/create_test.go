package vm

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/soumyadeepSaha/aegisVM/internal/domain/idempotency"
	domainvm "github.com/soumyadeepSaha/aegisVM/internal/domain/vm"
)

type fakeRepository struct {
	result      *CreateVMRepositoryResult
	saveErr     error
	saveCalls   int
	lastCommand CreateVMCommand
}

func (r *fakeRepository) CreateIdempotently(
	ctx context.Context,
	command CreateVMCommand,
) (*CreateVMRepositoryResult, error) {
	r.saveCalls++
	r.lastCommand = command

	if r.saveErr != nil {
		return nil, r.saveErr
	}

	if r.result != nil {
		return r.result, nil
	}

	return &CreateVMRepositoryResult{
		VM:          command.VM,
		OperationID: command.OperationID,
		Replayed:    false,
	}, nil
}

func validInput() CreateVMInput {
	return CreateVMInput{
		TenantID:       "tenant-001",
		CPU:            2,
		MemoryMB:       4096,
		IdempotencyKey: "request-001",
	}
}

func TestCreateVMUseCaseSuccess(t *testing.T) {
	repo := &fakeRepository{}
	useCase := NewCreateVMUseCase(repo)

	result, err := useCase.Execute(context.Background(), validInput())

	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if result == nil || result.VM == nil {
		t.Fatal("expected VM result, got nil")
	}

	if result.VM.ID == "" {
		t.Error("expected server-generated VM ID")
	}

	if result.VM.TenantID != "tenant-001" {
		t.Errorf("expected tenant-001, got %s", result.VM.TenantID)
	}

	if result.VM.State != domainvm.StateRequested {
		t.Errorf("expected REQUESTED, got %s", result.VM.State)
	}

	if result.OperationID == "" {
		t.Error("expected operation ID")
	}

	if result.OperationID == result.VM.ID {
		t.Error("VM ID and operation ID should be different")
	}

	if result.Replayed {
		t.Error("new request should not be marked as replayed")
	}

	if repo.saveCalls != 1 {
		t.Errorf("expected 1 repository call, got %d", repo.saveCalls)
	}

	if repo.lastCommand.Fingerprint == "" {
		t.Error("expected request fingerprint")
	}

	if !repo.lastCommand.ExpiresAt.After(time.Now()) {
		t.Error("expected future expiry")
	}
}

func TestCreateVMUseCaseInvalidCPU(t *testing.T) {
	repo := &fakeRepository{}
	useCase := NewCreateVMUseCase(repo)

	input := validInput()
	input.CPU = 0

	result, err := useCase.Execute(context.Background(), input)

	if !errors.Is(err, domainvm.ErrInvalidCPU) {
		t.Fatalf("expected invalid CPU error, got %v", err)
	}

	if result != nil {
		t.Error("expected nil result for invalid input")
	}

	if repo.saveCalls != 0 {
		t.Errorf("repository should not be called, got %d calls", repo.saveCalls)
	}
}

func TestCreateVMUseCaseMissingIdempotencyKey(t *testing.T) {
	repo := &fakeRepository{}
	useCase := NewCreateVMUseCase(repo)

	input := validInput()
	input.IdempotencyKey = "   "

	result, err := useCase.Execute(context.Background(), input)

	if !errors.Is(err, idempotency.ErrEmptyKey) {
		t.Fatalf("expected empty idempotency key error, got %v", err)
	}

	if result != nil {
		t.Error("expected nil result")
	}

	if repo.saveCalls != 0 {
		t.Error("repository should not be called")
	}
}

func TestCreateVMUseCaseRepositoryFailure(t *testing.T) {
	expectedErr := errors.New("database unavailable")

	repo := &fakeRepository{
		saveErr: expectedErr,
	}

	useCase := NewCreateVMUseCase(repo)

	result, err := useCase.Execute(context.Background(), validInput())

	if !errors.Is(err, expectedErr) {
		t.Fatalf("expected repository error, got %v", err)
	}

	if result != nil {
		t.Error("expected nil result when persistence fails")
	}

	if repo.saveCalls != 1 {
		t.Errorf("expected 1 repository call, got %d", repo.saveCalls)
	}
}

func TestCreateVMUseCaseReplayedRequest(t *testing.T) {
	originalVM, err := domainvm.NewVM(
		"vm-original",
		"tenant-001",
		2,
		4096,
	)
	if err != nil {
		t.Fatal(err)
	}

	repo := &fakeRepository{
		result: &CreateVMRepositoryResult{
			VM:          originalVM,
			OperationID: "original-operation",
			Replayed:    true,
		},
	}

	useCase := NewCreateVMUseCase(repo)

	result, err := useCase.Execute(context.Background(), validInput())

	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if !result.Replayed {
		t.Error("expected request to be marked as replayed")
	}

	if result.OperationID != "original-operation" {
		t.Errorf("expected original operation ID, got %s", result.OperationID)
	}

	if result.VM != originalVM {
		t.Error("expected original VM to be returned")
	}
}
