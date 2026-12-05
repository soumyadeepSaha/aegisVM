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

	runtimeNow := time.Now().UTC()

	instance := &appruntime.RuntimeInstance{
		ID:          "sim-" + created.VM.ID,
		VMID:        created.VM.ID,
		TenantID:    tenantID,
		CPU:         2,
		MemoryMB:    4096,
		RuntimeType: appruntime.RuntimeTypeSimulator,
		State:       appruntime.RuntimeStateCreated,
		CreatedAt:   runtimeNow,
		UpdatedAt:   runtimeNow,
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
		CreatedAt:   instance.CreatedAt,
		UpdatedAt:   instance.UpdatedAt,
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

func moveIntegrationVMToProvisioning(
	t *testing.T,
	ctx context.Context,
	repo *VMRepository,
	tenantID string,
	operationID string,
) *domainvm.VM {
	t.Helper()

	machine, err := repo.GetByOperation(ctx, tenantID, operationID)
	if err != nil {
		t.Fatalf("get VM: %v", err)
	}

	for _, next := range []domainvm.State{
		domainvm.StateScheduling,
		domainvm.StateProvisioning,
	} {
		expectedVersion := machine.Version

		if err := machine.Transition(next); err != nil {
			t.Fatalf("transition VM to %s: %v", next, err)
		}

		if err := repo.UpdateState(ctx, machine, expectedVersion); err != nil {
			t.Fatalf("persist VM state %s: %v", next, err)
		}
	}

	return machine
}

func TestVMRepositoryUpdateStateAndOpenUsageSessionIntegration(t *testing.T) {
	repo, pool, tenantID := setupVMIntegrationTest(t)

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

	machine := moveIntegrationVMToProvisioning(
		t,
		ctx,
		repo,
		tenantID,
		created.OperationID,
	)

	expectedVersion := machine.Version

	if err := machine.Transition(domainvm.StateRunning); err != nil {
		t.Fatalf("transition VM to RUNNING: %v", err)
	}

	// Persist the RUNNING transition and open the usage session atomically.
	if err := repo.UpdateStateAndOpenUsageSession(
		ctx,
		machine,
		expectedVersion,
		created.OperationID,
	); err != nil {
		t.Fatalf("update VM and open usage session: %v", err)
	}

	// Verify the VM state and version.
	var (
		actualState   string
		actualVersion int64
	)

	err = pool.QueryRow(ctx, `
		SELECT state, version
		FROM virtual_machines
		WHERE tenant_id = $1 AND id = $2
	`,
		tenantID,
		created.VM.ID,
	).Scan(&actualState, &actualVersion)

	if err != nil {
		t.Fatalf("load updated VM: %v", err)
	}

	if actualState != string(domainvm.StateRunning) {
		t.Errorf("VM state = %s, want RUNNING", actualState)
	}

	if actualVersion != expectedVersion+1 {
		t.Errorf(
			"VM version = %d, want %d",
			actualVersion,
			expectedVersion+1,
		)
	}

	// Verify exactly one usage session was created with the right data.
	var (
		sessionCount int
		openedBy     string
		cpu          int
		memoryMB     int64
		isOpen       bool
	)

	err = pool.QueryRow(ctx, `
		SELECT
			COUNT(*),
			COALESCE(MAX(opened_by_operation_id), ''),
			COALESCE(MAX(cpu), 0),
			COALESCE(MAX(memory_mb), 0),
			COALESCE(BOOL_OR(ended_at IS NULL), FALSE)
		FROM usage_sessions
		WHERE tenant_id = $1 AND vm_id = $2
	`,
		tenantID,
		created.VM.ID,
	).Scan(
		&sessionCount,
		&openedBy,
		&cpu,
		&memoryMB,
		&isOpen,
	)

	if err != nil {
		t.Fatalf("verify usage session: %v", err)
	}

	if sessionCount != 1 {
		t.Fatalf("usage session count = %d, want 1", sessionCount)
	}

	if openedBy != created.OperationID {
		t.Errorf(
			"opened_by_operation_id = %s, want %s",
			openedBy,
			created.OperationID,
		)
	}

	if cpu != 2 {
		t.Errorf("session CPU = %d, want 2", cpu)
	}

	if memoryMB != 4096 {
		t.Errorf("session memory = %d, want 4096", memoryMB)
	}

	if !isOpen {
		t.Error("new usage session should be open")
	}
}

func TestVMRepositoryUsageSessionFailureRollsBackVMUpdateIntegration(t *testing.T) {
	repo, pool, tenantID := setupVMIntegrationTest(t)

	ctx, cancel := context.WithTimeout(
		context.Background(),
		10*time.Second,
	)
	defer cancel()

	// Create the VM whose state we will attempt to update.
	firstCommand := newIntegrationCommand(
		t,
		tenantID,
		integrationTestID(t, "request"),
		integrationTestID(t, "vm"),
		2,
		4096,
		integrationTestID(t, "operation"),
	)

	firstCreated, err := repo.CreateIdempotently(ctx, firstCommand)
	if err != nil {
		t.Fatalf("create first VM: %v", err)
	}

	// Create another VM to obtain a valid operation belonging to
	// a different VM in the same tenant.
	secondCommand := newIntegrationCommand(
		t,
		tenantID,
		integrationTestID(t, "request"),
		integrationTestID(t, "vm"),
		4,
		8192,
		integrationTestID(t, "operation"),
	)

	secondCreated, err := repo.CreateIdempotently(ctx, secondCommand)
	if err != nil {
		t.Fatalf("create second VM: %v", err)
	}

	machine := moveIntegrationVMToProvisioning(
		t,
		ctx,
		repo,
		tenantID,
		firstCreated.OperationID,
	)

	expectedVersion := machine.Version

	if err := machine.Transition(domainvm.StateRunning); err != nil {
		t.Fatalf("transition VM to RUNNING: %v", err)
	}

	// The first VM is being updated, but the opening operation belongs
	// to the second VM. The usage-session INSERT must fail.
	err = repo.UpdateStateAndOpenUsageSession(
		ctx,
		machine,
		expectedVersion,
		secondCreated.OperationID,
	)

	if err == nil {
		t.Fatal("expected usage-session insertion to fail")
	}

	// Verify that the VM update was rolled back.
	var (
		actualState   string
		actualVersion int64
	)

	err = pool.QueryRow(ctx, `
		SELECT state, version
		FROM virtual_machines
		WHERE tenant_id = $1 AND id = $2
	`,
		tenantID,
		firstCreated.VM.ID,
	).Scan(&actualState, &actualVersion)

	if err != nil {
		t.Fatalf("load VM after rollback: %v", err)
	}

	if actualState != string(domainvm.StateProvisioning) {
		t.Errorf(
			"VM state = %s, want PROVISIONING after rollback",
			actualState,
		)
	}

	if actualVersion != expectedVersion {
		t.Errorf(
			"VM version = %d, want unchanged version %d",
			actualVersion,
			expectedVersion,
		)
	}

	// Verify no usage session was inserted for the first VM.
	var sessionCount int

	err = pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM usage_sessions
		WHERE tenant_id = $1 AND vm_id = $2
	`,
		tenantID,
		firstCreated.VM.ID,
	).Scan(&sessionCount)

	if err != nil {
		t.Fatalf("count usage sessions after rollback: %v", err)
	}

	if sessionCount != 0 {
		t.Errorf(
			"usage session count = %d, want 0 after rollback",
			sessionCount,
		)
	}
}
