package postgres

import (
	"context"
	"errors"
	applicationprovisioning "github.com/soumyadeepSaha/aegisVM/internal/application/provisioning"
	appruntime "github.com/soumyadeepSaha/aegisVM/internal/application/runtime"
	domainvm "github.com/soumyadeepSaha/aegisVM/internal/domain/vm"
	"testing"
	"time"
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

func TestVMRepositoryUpsertRuntimeInstanceIntegration(t *testing.T) {
	repo, pool, tenantID := setupVMIntegrationTest(t)

	ctx, cancel := context.WithTimeout(
		context.Background(),
		10*time.Second,
	)
	defer cancel()

	// Create the first VM.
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

	instance := &appruntime.RuntimeInstance{
		ID:          "sim-" + created.VM.ID,
		VMID:        created.VM.ID,
		TenantID:    tenantID,
		CPU:         2,
		MemoryMB:    4096,
		RuntimeType: appruntime.RuntimeTypeSimulator,
		State:       appruntime.RuntimeStateCreated,
	}

	// 1. First observation should insert a runtime record.
	if err := repo.UpsertRuntimeInstance(ctx, instance); err != nil {
		t.Fatalf("insert runtime instance: %v", err)
	}

	var (
		runtimeID   string
		runtimeType string
		state       string
		count       int
	)

	err = pool.QueryRow(ctx, `
		SELECT runtime_id, runtime_type, state
		FROM runtime_instances
		WHERE tenant_id = $1 AND vm_id = $2
	`,
		tenantID,
		created.VM.ID,
	).Scan(&runtimeID, &runtimeType, &state)

	if err != nil {
		t.Fatalf("load persisted runtime instance: %v", err)
	}

	if runtimeID != instance.ID {
		t.Errorf("expected runtime ID %s, got %s", instance.ID, runtimeID)
	}

	if runtimeType != string(appruntime.RuntimeTypeSimulator) {
		t.Errorf("expected SIMULATOR, got %s", runtimeType)
	}

	if state != string(appruntime.RuntimeStateCreated) {
		t.Errorf("expected CREATED, got %s", state)
	}

	// 2. Repeated observation should update the existing record.
	instance.State = appruntime.RuntimeStateRunning

	if err := repo.UpsertRuntimeInstance(ctx, instance); err != nil {
		t.Fatalf("update runtime instance: %v", err)
	}

	err = pool.QueryRow(ctx, `
		SELECT state, COUNT(*) OVER ()
		FROM runtime_instances
		WHERE tenant_id = $1 AND vm_id = $2
	`,
		tenantID,
		created.VM.ID,
	).Scan(&state, &count)

	if err != nil {
		t.Fatalf("verify updated runtime instance: %v", err)
	}

	if state != string(appruntime.RuntimeStateRunning) {
		t.Errorf("expected RUNNING, got %s", state)
	}

	if count != 1 {
		t.Errorf("expected exactly one runtime record, got %d", count)
	}

	// 3. A different runtime identity for the same VM must be rejected.
	conflictingInstance := *instance
	conflictingInstance.ID = "different-runtime-id"

	err = repo.UpsertRuntimeInstance(ctx, &conflictingInstance)

	if !errors.Is(err, applicationprovisioning.ErrRuntimeIdentityConflict) {
		t.Fatalf(
			"expected runtime identity conflict, got %v",
			err,
		)
	}

	// Verify the original runtime identity was not overwritten.
	err = pool.QueryRow(ctx, `
		SELECT runtime_id
		FROM runtime_instances
		WHERE tenant_id = $1 AND vm_id = $2
	`,
		tenantID,
		created.VM.ID,
	).Scan(&runtimeID)

	if err != nil {
		t.Fatalf("verify original runtime identity: %v", err)
	}

	if runtimeID != instance.ID {
		t.Errorf(
			"expected original runtime ID %s, got %s",
			instance.ID,
			runtimeID,
		)
	}

	// 4. Create a second VM belonging to the same tenant.
	secondCommand := newIntegrationCommand(
		t,
		tenantID,
		integrationTestID(t, "request"),
		integrationTestID(t, "vm"),
		2,
		4096,
		integrationTestID(t, "operation"),
	)

	secondCreated, err := repo.CreateIdempotently(ctx, secondCommand)
	if err != nil {
		t.Fatalf("create second VM: %v", err)
	}

	// Attempt to assign the first VM's runtime identity to the second VM.
	duplicateRuntimeIdentity := &appruntime.RuntimeInstance{
		ID:          instance.ID,
		VMID:        secondCreated.VM.ID,
		TenantID:    tenantID,
		CPU:         2,
		MemoryMB:    4096,
		RuntimeType: appruntime.RuntimeTypeSimulator,
		State:       appruntime.RuntimeStateCreated,
	}

	err = repo.UpsertRuntimeInstance(ctx, duplicateRuntimeIdentity)

	if !errors.Is(err, applicationprovisioning.ErrRuntimeIdentityConflict) {
		t.Fatalf(
			"expected duplicate runtime identity conflict, got %v",
			err,
		)
	}

	// Verify the second VM did not receive a runtime record.
	err = pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM runtime_instances
		WHERE tenant_id = $1 AND vm_id = $2
	`,
		tenantID,
		secondCreated.VM.ID,
	).Scan(&count)

	if err != nil {
		t.Fatalf("verify second VM runtime records: %v", err)
	}

	if count != 0 {
		t.Errorf(
			"expected no runtime record for second VM, got %d",
			count,
		)
	}
}
