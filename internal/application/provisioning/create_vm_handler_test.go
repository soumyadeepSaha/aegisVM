package provisioning

import (
	"context"
	"errors"
	"testing"

	"github.com/soumyadeepSaha/aegisVM/internal/application/jobs"
	appruntime "github.com/soumyadeepSaha/aegisVM/internal/application/runtime"
	domainvm "github.com/soumyadeepSaha/aegisVM/internal/domain/vm"
)

func (r *fakeProvisioningRepository) GetByOperation(
	ctx context.Context,
	tenantID string,
	operationID string,
) (*domainvm.VM, error) {
	if r.machine == nil {
		return nil, ErrVMNotFound
	}

	if r.machine.TenantID != tenantID {
		return nil, ErrVMNotFound
	}

	return cloneVM(r.machine), nil
}

func (r *fakeProvisioningRepository) UpdateState(
	ctx context.Context,
	machine *domainvm.VM,
	expectedVersion int64,
) error {
	if r.machine == nil {
		return ErrVMNotFound
	}

	if machine == nil {
		return errors.New("VM cannot be nil")
	}

	if r.machine.Version != expectedVersion {
		return ErrConcurrentVMUpdate
	}

	if machine.Version != expectedVersion+1 {
		return errors.New("invalid version increment")
	}

	r.machine = cloneVM(machine)
	r.states = append(r.states, machine.State)

	return nil
}

// UpdateStateAndOpenUsageSession simulates the atomic database operation
// that transitions a VM to RUNNING and opens its usage session.
func (r *fakeProvisioningRepository) UpdateStateAndOpenUsageSession(
	ctx context.Context,
	machine *domainvm.VM,
	expectedVersion int64,
	operationID string,
) error {
	if r.machine == nil {
		return ErrVMNotFound
	}

	if machine == nil {
		return errors.New("VM cannot be nil")
	}

	if operationID == "" {
		return errors.New("operation ID is required")
	}

	if machine.ID != r.machine.ID ||
		machine.TenantID != r.machine.TenantID {
		return errors.New("VM identity mismatch")
	}

	if machine.State != domainvm.StateRunning {
		return errors.New("usage session can only open for a RUNNING VM")
	}

	if r.machine.Version != expectedVersion {
		return ErrConcurrentVMUpdate
	}

	if machine.Version != expectedVersion+1 {
		return errors.New("invalid version increment")
	}

	// Simulate the atomic persistence operation.
	// The VM state and usage session are recorded together.
	r.machine = cloneVM(machine)
	r.states = append(r.states, machine.State)
	r.usageSessions = append(r.usageSessions, operationID)

	return nil
}

func cloneVM(machine *domainvm.VM) *domainvm.VM {
	copy := *machine
	return &copy
}

type fakeProvisioningRepository struct {
	machine          *domainvm.VM
	states           []domainvm.State
	runtimeInstances map[string]*appruntime.RuntimeInstance
	upsertError      error
	usageSessions    []string
}

func (r *fakeProvisioningRepository) UpsertRuntimeInstance(
	ctx context.Context,
	instance *appruntime.RuntimeInstance,
) error {
	if instance == nil {
		return errors.New("runtime instance cannot be nil")
	}

	// Simulate a database persistence failure.
	if r.upsertError != nil {
		return r.upsertError
	}

	if r.runtimeInstances == nil {
		r.runtimeInstances = make(
			map[string]*appruntime.RuntimeInstance,
		)
	}

	key := instance.TenantID + ":" + instance.VMID

	existing := r.runtimeInstances[key]

	// A VM must not silently switch runtime identities.
	if existing != nil {
		if existing.ID != instance.ID ||
			existing.RuntimeType != instance.RuntimeType {
			return ErrRuntimeIdentityConflict
		}
	}

	// Store a copy to avoid sharing mutable pointers.
	instanceCopy := *instance
	r.runtimeInstances[key] = &instanceCopy

	return nil
}

type fakeRuntime struct {
	instance *appruntime.RuntimeInstance

	createCalls       int
	startCalls        int
	inspectCalls      int
	instanceCreations int

	createError  error
	startError   error
	inspectError error

	// inspectErrors allows individual Inspect calls to fail.
	// Errors are consumed in order, allowing one-time failures.
	inspectErrors []error
}

func (r *fakeRuntime) Create(
	ctx context.Context,
	spec appruntime.RuntimeSpec,
) (*appruntime.RuntimeInstance, error) {
	r.createCalls++

	if r.createError != nil {
		return nil, r.createError
	}

	// Create only one actual runtime instance per VM.
	// Subsequent calls return the existing instance.
	if r.instance == nil {
		r.instanceCreations++

		r.instance = &appruntime.RuntimeInstance{
			ID:          "sim-" + spec.VMID,
			VMID:        spec.VMID,
			TenantID:    spec.TenantID,
			CPU:         spec.CPU,
			MemoryMB:    spec.MemoryMB,
			RuntimeType: appruntime.RuntimeTypeSimulator,
			State:       appruntime.RuntimeStateCreated,
		}
	}

	instance := *r.instance
	return &instance, nil
}

func (r *fakeRuntime) Start(
	ctx context.Context,
	vmID string,
) error {
	r.startCalls++

	if r.startError != nil {
		return r.startError
	}

	if r.instance == nil {
		return appruntime.ErrRuntimeNotFound
	}

	r.instance.State = appruntime.RuntimeStateRunning
	return nil
}

func (r *fakeRuntime) Stop(
	ctx context.Context,
	vmID string,
) error {
	return nil
}

func (r *fakeRuntime) Terminate(
	ctx context.Context,
	vmID string,
) error {
	return nil
}

func (r *fakeRuntime) Inspect(
	ctx context.Context,
	vmID string,
) (*appruntime.RuntimeInstance, error) {
	r.inspectCalls++

	// Consume queued inspection errors first.
	if len(r.inspectErrors) > 0 {
		err := r.inspectErrors[0]
		r.inspectErrors = r.inspectErrors[1:]

		if err != nil {
			return nil, err
		}
	}

	if r.inspectError != nil {
		return nil, r.inspectError
	}

	if r.instance == nil {
		return nil, appruntime.ErrRuntimeNotFound
	}

	instance := *r.instance
	return &instance, nil
}

func newTestVM(t *testing.T, state domainvm.State) *domainvm.VM {
	t.Helper()

	machine, err := domainvm.NewVM(
		"vm-test-123",
		"tenant-test-123",
		2,
		2048,
	)
	if err != nil {
		t.Fatalf("NewVM() error = %v", err)
	}

	for machine.State != state {
		var next domainvm.State

		switch machine.State {
		case domainvm.StateRequested:
			next = domainvm.StateScheduling

		case domainvm.StateScheduling:
			if state == domainvm.StateFailed {
				next = domainvm.StateFailed
			} else {
				next = domainvm.StateProvisioning
			}

		case domainvm.StateProvisioning:
			next = domainvm.StateRunning

		default:
			t.Fatalf(
				"cannot prepare test VM in state %s",
				state,
			)
		}

		if err := machine.Transition(next); err != nil {
			t.Fatalf("Transition() error = %v", err)
		}
	}

	return machine
}

func newTestJob() jobs.Job {
	return jobs.Job{
		ID:          "job-test-123",
		TenantID:    "tenant-test-123",
		OperationID: "operation-test-123",
		Type:        jobs.JobTypeCreateVM,
	}
}

func TestCreateVMHandlerSuccessfullyProvisionsVM(t *testing.T) {
	repo := &fakeProvisioningRepository{
		machine: newTestVM(t, domainvm.StateRequested),
	}
	runtime := &fakeRuntime{}

	handler, err := NewCreateVMHandler(repo, runtime)
	if err != nil {
		t.Fatalf("NewCreateVMHandler() error = %v", err)
	}

	err = handler.Handle(context.Background(), newTestJob())
	if err != nil {
		t.Fatalf("Handle() error = %v", err)
	}

	if repo.machine.State != domainvm.StateRunning {
		t.Fatalf("VM state = %s, want RUNNING", repo.machine.State)
	}

	// Verify runtime metadata was persisted.
	runtimeKey := repo.machine.TenantID + ":" + repo.machine.ID

	persistedRuntime, exists := repo.runtimeInstances[runtimeKey]
	if !exists {
		t.Fatal("expected runtime instance to be persisted")
	}

	if persistedRuntime.ID != "sim-"+repo.machine.ID {
		t.Errorf(
			"runtime ID = %s, want sim-%s",
			persistedRuntime.ID,
			repo.machine.ID,
		)
	}

	if persistedRuntime.State != appruntime.RuntimeStateRunning {
		t.Errorf(
			"runtime state = %s, want RUNNING",
			persistedRuntime.State,
		)
	}

	if persistedRuntime.RuntimeType != appruntime.RuntimeTypeSimulator {
		t.Errorf(
			"runtime type = %s, want SIMULATOR",
			persistedRuntime.RuntimeType,
		)
	}

	expectedStates := []domainvm.State{
		domainvm.StateScheduling,
		domainvm.StateProvisioning,
		domainvm.StateRunning,
	}

	if len(repo.states) != len(expectedStates) {
		t.Fatalf("persisted states = %v, want %v", repo.states, expectedStates)
	}

	for i, expected := range expectedStates {
		if repo.states[i] != expected {
			t.Errorf(
				"persisted state[%d] = %s, want %s",
				i,
				repo.states[i],
				expected,
			)
		}
	}

	if runtime.createCalls != 1 {
		t.Errorf("Create() calls = %d, want 1", runtime.createCalls)
	}

	if runtime.startCalls != 1 {
		t.Errorf("Start() calls = %d, want 1", runtime.startCalls)
	}

	if runtime.inspectCalls != 1 {
		t.Errorf("Inspect() calls = %d, want 1", runtime.inspectCalls)
	}

	if runtime.instanceCreations != 1 {
		t.Errorf(
			"runtime instances created = %d, want 1",
			runtime.instanceCreations,
		)
	}
}

func TestCreateVMHandlerResumesProvisioning(t *testing.T) {
	repo := &fakeProvisioningRepository{
		machine: newTestVM(t, domainvm.StateProvisioning),
	}
	runtime := &fakeRuntime{}

	handler, err := NewCreateVMHandler(repo, runtime)
	if err != nil {
		t.Fatalf("NewCreateVMHandler() error = %v", err)
	}

	if err := handler.Handle(context.Background(), newTestJob()); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}

	if repo.machine.State != domainvm.StateRunning {
		t.Fatalf("VM state = %s, want RUNNING", repo.machine.State)
	}

	if len(repo.states) != 1 || repo.states[0] != domainvm.StateRunning {
		t.Errorf("persisted states = %v, want [RUNNING]", repo.states)
	}
}

func TestCreateVMHandlerAlreadyRunning(t *testing.T) {
	repo := &fakeProvisioningRepository{
		machine: newTestVM(t, domainvm.StateRunning),
	}

	runtime := &fakeRuntime{
		instance: &appruntime.RuntimeInstance{
			ID:          "sim-vm-test-123",
			VMID:        "vm-test-123",
			TenantID:    "tenant-test-123",
			CPU:         2,
			MemoryMB:    2048,
			RuntimeType: appruntime.RuntimeTypeSimulator,
			State:       appruntime.RuntimeStateRunning,
		},
	}

	handler, err := NewCreateVMHandler(repo, runtime)
	if err != nil {
		t.Fatalf("NewCreateVMHandler() error = %v", err)
	}

	// Handle should inspect the existing runtime and verify it is RUNNING.
	if err := handler.Handle(context.Background(), newTestJob()); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}

	// The VM is already RUNNING, so no additional VM state transitions
	// should be persisted.
	if len(repo.states) != 0 {
		t.Errorf("unexpected VM state updates: %v", repo.states)
	}

	// The existing runtime should be inspected exactly once.
	if runtime.inspectCalls != 1 {
		t.Errorf("Inspect() calls = %d, want 1", runtime.inspectCalls)
	}

	// Verify runtime metadata is persisted even when the VM is already RUNNING.
	runtimeKey := repo.machine.TenantID + ":" + repo.machine.ID

	persistedRuntime, exists := repo.runtimeInstances[runtimeKey]
	if !exists {
		t.Fatal("expected runtime instance to be persisted")
	}

	if persistedRuntime.ID != runtime.instance.ID {
		t.Errorf(
			"persisted runtime ID = %q, want %q",
			persistedRuntime.ID,
			runtime.instance.ID,
		)
	}

	if persistedRuntime.VMID != repo.machine.ID {
		t.Errorf(
			"persisted runtime VMID = %q, want %q",
			persistedRuntime.VMID,
			repo.machine.ID,
		)
	}

	if persistedRuntime.TenantID != repo.machine.TenantID {
		t.Errorf(
			"persisted runtime TenantID = %q, want %q",
			persistedRuntime.TenantID,
			repo.machine.TenantID,
		)
	}

	if persistedRuntime.State != appruntime.RuntimeStateRunning {
		t.Errorf(
			"persisted runtime state = %q, want %q",
			persistedRuntime.State,
			appruntime.RuntimeStateRunning,
		)
	}

	if persistedRuntime.RuntimeType != appruntime.RuntimeTypeSimulator {
		t.Errorf(
			"persisted runtime type = %q, want %q",
			persistedRuntime.RuntimeType,
			appruntime.RuntimeTypeSimulator,
		)
	}
}

func TestCreateVMHandlerRejectsUnsupportedJobType(t *testing.T) {
	repo := &fakeProvisioningRepository{
		machine: newTestVM(t, domainvm.StateRequested),
	}
	runtime := &fakeRuntime{}

	handler, err := NewCreateVMHandler(repo, runtime)
	if err != nil {
		t.Fatalf("NewCreateVMHandler() error = %v", err)
	}

	job := newTestJob()
	job.Type = jobs.JobTypeStopVM

	err = handler.Handle(context.Background(), job)

	if err == nil {
		t.Fatal("expected unsupported job type error")
	}

	if !jobs.IsPermanent(err) {
		t.Error("expected permanent error")
	}

	if runtime.createCalls != 0 {
		t.Errorf("Create() calls = %d, want 0", runtime.createCalls)
	}
}

func TestCreateVMHandlerRejectsFailedVM(t *testing.T) {
	repo := &fakeProvisioningRepository{
		machine: newTestVM(t, domainvm.StateFailed),
	}
	runtime := &fakeRuntime{}

	handler, err := NewCreateVMHandler(repo, runtime)
	if err != nil {
		t.Fatalf("NewCreateVMHandler() error = %v", err)
	}

	err = handler.Handle(context.Background(), newTestJob())

	if err == nil {
		t.Fatal("expected failed VM provisioning error")
	}

	if !jobs.IsPermanent(err) {
		t.Error("expected permanent error")
	}

	if runtime.createCalls != 0 {
		t.Errorf("Create() calls = %d, want 0", runtime.createCalls)
	}
}

func TestCreateVMHandlerRetriesTemporaryRuntimeError(t *testing.T) {
	transientErr := errors.New("temporary runtime failure")

	repo := &fakeProvisioningRepository{
		machine: newTestVM(t, domainvm.StateProvisioning),
	}
	runtime := &fakeRuntime{
		createError: transientErr,
	}

	handler, err := NewCreateVMHandler(repo, runtime)
	if err != nil {
		t.Fatalf("NewCreateVMHandler() error = %v", err)
	}

	err = handler.Handle(context.Background(), newTestJob())

	if !errors.Is(err, transientErr) {
		t.Fatalf("Handle() error = %v, want %v", err, transientErr)
	}

	if jobs.IsPermanent(err) {
		t.Error("temporary runtime error should not be permanent")
	}

	if repo.machine.State != domainvm.StateProvisioning {
		t.Errorf("VM state = %s, want PROVISIONING", repo.machine.State)
	}
}

func TestCreateVMHandlerRetryDoesNotCreateDuplicateRuntime(t *testing.T) {
	transientErr := errors.New("temporary inspect failure")

	repo := &fakeProvisioningRepository{
		machine: newTestVM(t, domainvm.StateProvisioning),
	}

	runtime := &fakeRuntime{
		inspectErrors: []error{transientErr},
	}

	handler, err := NewCreateVMHandler(repo, runtime)
	if err != nil {
		t.Fatalf("NewCreateVMHandler() error = %v", err)
	}

	job := newTestJob()

	// First attempt:
	// Create succeeds, Start succeeds, Inspect fails temporarily.
	err = handler.Handle(context.Background(), job)

	if !errors.Is(err, transientErr) {
		t.Fatalf("first Handle() error = %v, want %v", err, transientErr)
	}

	if repo.machine.State != domainvm.StateProvisioning {
		t.Fatalf(
			"VM state after first attempt = %s, want PROVISIONING",
			repo.machine.State,
		)
	}

	if runtime.instance == nil {
		t.Fatal("runtime instance should exist after first attempt")
	}

	if runtime.instance.State != appruntime.RuntimeStateRunning {
		t.Fatalf(
			"runtime state after first attempt = %s, want RUNNING",
			runtime.instance.State,
		)
	}

	if runtime.instanceCreations != 1 {
		t.Fatalf(
			"runtime instances after first attempt = %d, want 1",
			runtime.instanceCreations,
		)
	}

	// Second attempt:
	// Create must return the existing instance, not create another one.
	err = handler.Handle(context.Background(), job)
	if err != nil {
		t.Fatalf("second Handle() error = %v", err)
	}

	if repo.machine.State != domainvm.StateRunning {
		t.Fatalf(
			"VM state after retry = %s, want RUNNING",
			repo.machine.State,
		)
	}

	if runtime.createCalls != 2 {
		t.Errorf("Create() calls = %d, want 2", runtime.createCalls)
	}

	if runtime.instanceCreations != 1 {
		t.Errorf(
			"runtime instances created = %d, want exactly 1",
			runtime.instanceCreations,
		)
	}

	if runtime.startCalls != 2 {
		t.Errorf("Start() calls = %d, want 2", runtime.startCalls)
	}

	if runtime.inspectCalls != 2 {
		t.Errorf("Inspect() calls = %d, want 2", runtime.inspectCalls)
	}
}

func TestCreateVMHandlerRejectsNilDependencies(t *testing.T) {
	_, err := NewCreateVMHandler(nil, &fakeRuntime{})

	if !errors.Is(err, ErrInvalidHandlerDependencies) {
		t.Errorf("error = %v, want ErrInvalidHandlerDependencies", err)
	}

	_, err = NewCreateVMHandler(&fakeProvisioningRepository{}, nil)

	if !errors.Is(err, ErrInvalidHandlerDependencies) {
		t.Errorf("error = %v, want ErrInvalidHandlerDependencies", err)
	}
}

func TestCreateVMHandlerRejectsWrongTenant(t *testing.T) {
	repo := &fakeProvisioningRepository{
		machine: newTestVM(t, domainvm.StateRequested),
	}
	runtime := &fakeRuntime{}

	handler, err := NewCreateVMHandler(repo, runtime)
	if err != nil {
		t.Fatalf("NewCreateVMHandler() error = %v", err)
	}

	job := newTestJob()
	job.TenantID = "different-tenant"

	err = handler.Handle(context.Background(), job)

	if err == nil {
		t.Fatal("expected tenant validation error")
	}

	if !jobs.IsPermanent(err) {
		t.Error("expected permanent error")
	}
}

func TestCreateVMHandlerDoesNotMarkVMRunningWhenRuntimePersistenceFails(
	t *testing.T,
) {
	persistenceErr := errors.New("database unavailable")

	repo := &fakeProvisioningRepository{
		machine:     newTestVM(t, domainvm.StateProvisioning),
		upsertError: persistenceErr,
	}

	runtime := &fakeRuntime{}

	handler, err := NewCreateVMHandler(repo, runtime)
	if err != nil {
		t.Fatalf("NewCreateVMHandler() error = %v", err)
	}

	err = handler.Handle(context.Background(), newTestJob())

	if !errors.Is(err, persistenceErr) {
		t.Fatalf("Handle() error = %v, want %v", err, persistenceErr)
	}

	if repo.machine.State != domainvm.StateProvisioning {
		t.Errorf(
			"VM state = %s, want PROVISIONING",
			repo.machine.State,
		)
	}

	if len(repo.states) != 0 {
		t.Errorf(
			"unexpected VM state updates: %v",
			repo.states,
		)
	}

	if len(repo.runtimeInstances) != 0 {
		t.Errorf(
			"runtime instances persisted = %d, want 0",
			len(repo.runtimeInstances),
		)
	}
}

func TestCreateVMHandlerRejectsRuntimeIdentityConflict(t *testing.T) {
	machine := newTestVM(t, domainvm.StateProvisioning)

	repo := &fakeProvisioningRepository{
		machine: machine,
		runtimeInstances: map[string]*appruntime.RuntimeInstance{
			machine.TenantID + ":" + machine.ID: {
				ID:          "different-runtime-id",
				VMID:        machine.ID,
				TenantID:    machine.TenantID,
				RuntimeType: appruntime.RuntimeTypeSimulator,
				State:       appruntime.RuntimeStateRunning,
			},
		},
	}

	runtime := &fakeRuntime{}

	handler, err := NewCreateVMHandler(repo, runtime)
	if err != nil {
		t.Fatalf("NewCreateVMHandler() error = %v", err)
	}

	err = handler.Handle(context.Background(), newTestJob())

	if !errors.Is(err, ErrRuntimeIdentityConflict) {
		t.Fatalf(
			"Handle() error = %v, want ErrRuntimeIdentityConflict",
			err,
		)
	}

	if !jobs.IsPermanent(err) {
		t.Error("runtime identity conflict should be permanent")
	}

	if repo.machine.State != domainvm.StateProvisioning {
		t.Errorf(
			"VM state = %s, want PROVISIONING",
			repo.machine.State,
		)
	}

	if repo.runtimeInstances[machine.TenantID+":"+machine.ID].ID != "different-runtime-id" {
		t.Error("existing runtime identity was unexpectedly overwritten")
	}
}
