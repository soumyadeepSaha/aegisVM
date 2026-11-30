package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	applicationprovisioning "github.com/soumyadeepSaha/aegisVM/internal/application/provisioning"
	domainvm "github.com/soumyadeepSaha/aegisVM/internal/domain/vm"
)

func TestVMRepositoryGetByOperationIntegration(t *testing.T) {
	repo, _, tenantID := setupVMIntegrationTest(t)

	ctx, cancel := context.WithTimeout(
		context.Background(),
		10*time.Second,
	)
	defer cancel()

	command := newIntegrationCommand(
		t,
		tenantID,
		integrationTestID(t, "request"),
		integrationTestID(t, "vm"),
		2,
		4096,
		integrationTestID(t, "operation"),
	)

	created, err := repo.CreateIdempotently(ctx, command)
	if err != nil {
		t.Fatalf("create VM: %v", err)
	}

	machine, err := repo.GetByOperation(
		ctx,
		tenantID,
		created.OperationID,
	)
	if err != nil {
		t.Fatalf("get VM by operation: %v", err)
	}

	if machine.ID != created.VM.ID {
		t.Errorf(
			"expected VM %s, got %s",
			created.VM.ID,
			machine.ID,
		)
	}

	if machine.TenantID != tenantID {
		t.Errorf(
			"expected tenant %s, got %s",
			tenantID,
			machine.TenantID,
		)
	}

	if machine.State != domainvm.StateRequested {
		t.Errorf(
			"expected REQUESTED, got %s",
			machine.State,
		)
	}

	if machine.Version != 1 {
		t.Errorf(
			"expected version 1, got %d",
			machine.Version,
		)
	}

	// A nonexistent operation must return ErrVMNotFound.
	_, err = repo.GetByOperation(
		ctx,
		tenantID,
		integrationTestID(t, "missing-operation"),
	)

	if !errors.Is(err, applicationprovisioning.ErrVMNotFound) {
		t.Fatalf(
			"expected VM not found, got %v",
			err,
		)
	}
}

func TestVMRepositoryUpdateStateOptimisticLockIntegration(t *testing.T) {
	repo, _, tenantID := setupVMIntegrationTest(t)

	ctx, cancel := context.WithTimeout(
		context.Background(),
		10*time.Second,
	)
	defer cancel()

	command := newIntegrationCommand(
		t,
		tenantID,
		integrationTestID(t, "request"),
		integrationTestID(t, "vm"),
		2,
		4096,
		integrationTestID(t, "operation"),
	)

	created, err := repo.CreateIdempotently(ctx, command)
	if err != nil {
		t.Fatalf("create VM: %v", err)
	}

	// Simulate two workers loading the same VM version.
	workerA, err := repo.GetByOperation(
		ctx,
		tenantID,
		created.OperationID,
	)
	if err != nil {
		t.Fatal(err)
	}

	workerB, err := repo.GetByOperation(
		ctx,
		tenantID,
		created.OperationID,
	)
	if err != nil {
		t.Fatal(err)
	}

	expectedVersionA := workerA.Version

	if err := workerA.Transition(domainvm.StateScheduling); err != nil {
		t.Fatalf("worker A transition: %v", err)
	}

	// Worker A wins the update.
	if err := repo.UpdateState(
		ctx,
		workerA,
		expectedVersionA,
	); err != nil {
		t.Fatalf("worker A update: %v", err)
	}

	expectedVersionB := workerB.Version

	if err := workerB.Transition(domainvm.StateScheduling); err != nil {
		t.Fatalf("worker B transition: %v", err)
	}

	// Worker B must not overwrite worker A's update.
	err = repo.UpdateState(
		ctx,
		workerB,
		expectedVersionB,
	)

	if !errors.Is(err, applicationprovisioning.ErrConcurrentVMUpdate) {
		t.Fatalf(
			"expected concurrent VM update error, got %v",
			err,
		)
	}

	// Verify the database still contains worker A's update.
	actual, err := repo.GetByOperation(
		ctx,
		tenantID,
		created.OperationID,
	)
	if err != nil {
		t.Fatal(err)
	}

	if actual.State != domainvm.StateScheduling {
		t.Errorf(
			"expected SCHEDULING, got %s",
			actual.State,
		)
	}

	if actual.Version != 2 {
		t.Errorf(
			"expected version 2, got %d",
			actual.Version,
		)
	}
}

func TestVMRepositoryUpdateStateRejectsInvalidVersionIntegration(t *testing.T) {
	repo, _, tenantID := setupVMIntegrationTest(t)

	ctx, cancel := context.WithTimeout(
		context.Background(),
		10*time.Second,
	)
	defer cancel()

	command := newIntegrationCommand(
		t,
		tenantID,
		integrationTestID(t, "request"),
		integrationTestID(t, "vm"),
		2,
		4096,
		integrationTestID(t, "operation"),
	)

	created, err := repo.CreateIdempotently(ctx, command)
	if err != nil {
		t.Fatalf("create VM: %v", err)
	}

	machine, err := repo.GetByOperation(
		ctx,
		tenantID,
		created.OperationID,
	)
	if err != nil {
		t.Fatal(err)
	}

	expectedVersion := machine.Version

	if err := machine.Transition(domainvm.StateScheduling); err != nil {
		t.Fatal(err)
	}

	// Deliberately pass an incorrect expected version.
	err = repo.UpdateState(
		ctx,
		machine,
		expectedVersion+1,
	)

	if err == nil {
		t.Fatal("expected invalid VM version transition error")
	}
}
