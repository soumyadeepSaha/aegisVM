package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	applicationlifecycle "github.com/soumyadeepSaha/aegisVM/internal/application/lifecycle"
	applicationprovisioning "github.com/soumyadeepSaha/aegisVM/internal/application/provisioning"
	applicationreconciliation "github.com/soumyadeepSaha/aegisVM/internal/application/reconciliation"
	appruntime "github.com/soumyadeepSaha/aegisVM/internal/application/runtime"
	applicationvm "github.com/soumyadeepSaha/aegisVM/internal/application/vm"
	"github.com/soumyadeepSaha/aegisVM/internal/domain/idempotency"
	domainvm "github.com/soumyadeepSaha/aegisVM/internal/domain/vm"
)

// VMRepository implements the application VM repository
// using PostgreSQL.
type VMRepository struct {
	pool *pgxpool.Pool
}

// NewVMRepository constructs a PostgreSQL-backed VM repository.
func NewVMRepository(pool *pgxpool.Pool) *VMRepository {
	return &VMRepository{
		pool: pool,
	}
}

// Compile-time checks: VMRepository must implement all application contracts.
var (
	_ applicationvm.Repository             = (*VMRepository)(nil)
	_ applicationprovisioning.Repository   = (*VMRepository)(nil)
	_ applicationreconciliation.Repository = (*VMRepository)(nil)
	_ applicationlifecycle.Repository      = (*VMRepository)(nil)
)

// GetByOperation loads the VM associated with a tenant-scoped operation.
func (r *VMRepository) GetByOperation(
	ctx context.Context,
	tenantID string,
	operationID string,
) (*domainvm.VM, error) {
	if tenantID == "" || operationID == "" {
		return nil, fmt.Errorf("tenant ID and operation ID are required")
	}

	var (
		machine domainvm.VM
		state   string
	)

	err := r.pool.QueryRow(ctx, `
		SELECT
			vm.id,
			vm.tenant_id,
			vm.cpu,
			vm.memory_mb,
			vm.state,
			vm.version,
			vm.created_at,
			vm.updated_at
		FROM operations o
		JOIN virtual_machines vm
			ON vm.id = o.vm_id
			AND vm.tenant_id = o.tenant_id
		WHERE o.id = $1
			AND o.tenant_id = $2
			AND o.operation_type IN (
    'CREATE_VM',
    'START_VM',
    'STOP_VM',
    'TERMINATE_VM'
)
	`,
		operationID,
		tenantID,
	).Scan(
		&machine.ID,
		&machine.TenantID,
		&machine.CPU,
		&machine.MemoryMB,
		&state,
		&machine.Version,
		&machine.CreatedAt,
		&machine.UpdatedAt,
	)

	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf(
			"%w: operation %s",
			applicationprovisioning.ErrVMNotFound,
			operationID,
		)
	}

	if err != nil {
		return nil, fmt.Errorf("load VM by operation: %w", err)
	}

	machine.State = domainvm.State(state)

	return &machine, nil
}

// UpdateState persists a VM state transition using optimistic locking.
func (r *VMRepository) UpdateState(
	ctx context.Context,
	machine *domainvm.VM,
	expectedVersion int64,
) error {
	if machine == nil {
		return fmt.Errorf("VM cannot be nil")
	}

	if machine.ID == "" || machine.TenantID == "" {
		return fmt.Errorf("VM ID and tenant ID are required")
	}

	if expectedVersion <= 0 || machine.Version != expectedVersion+1 {
		return fmt.Errorf("invalid VM version transition")
	}

	if machine.UpdatedAt.IsZero() {
		return fmt.Errorf("VM updated timestamp is required")
	}

	tag, err := r.pool.Exec(ctx, `
		UPDATE virtual_machines
		SET state = $1,
			version = $2,
			updated_at = $3
		WHERE id = $4
			AND tenant_id = $5
			AND version = $6
	`,
		machine.State,
		machine.Version,
		machine.UpdatedAt,
		machine.ID,
		machine.TenantID,
		expectedVersion,
	)

	if err != nil {
		return fmt.Errorf("update VM state: %w", err)
	}

	if tag.RowsAffected() != 1 {
		return applicationprovisioning.ErrConcurrentVMUpdate
	}

	return nil
}

// UpdateStateAndOpenUsageSession atomically transitions a VM to RUNNING
// and creates its corresponding usage session.
func (r *VMRepository) UpdateStateAndOpenUsageSession(
	ctx context.Context,
	machine *domainvm.VM,
	expectedVersion int64,
	operationID string,
) error {
	if machine == nil {
		return fmt.Errorf("VM cannot be nil")
	}

	if machine.ID == "" || machine.TenantID == "" {
		return fmt.Errorf("VM ID and tenant ID are required")
	}

	if operationID == "" {
		return fmt.Errorf("operation ID is required")
	}

	if expectedVersion <= 0 || machine.Version != expectedVersion+1 {
		return fmt.Errorf("invalid VM version transition")
	}

	if machine.State != domainvm.StateRunning {
		return fmt.Errorf("usage session can only open for a RUNNING VM")
	}

	if machine.CPU <= 0 || machine.MemoryMB <= 0 {
		return fmt.Errorf("VM CPU and memory must be positive")
	}

	if machine.UpdatedAt.IsZero() {
		return fmt.Errorf("VM updated timestamp is required")
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin VM running transaction: %w", err)
	}

	defer func() {
		_ = tx.Rollback(context.Background())
	}()

	// 1. Transition the VM using optimistic locking.
	tag, err := tx.Exec(ctx, `
		UPDATE virtual_machines
		SET state = $1,
			version = $2,
			updated_at = $3
		WHERE id = $4
			AND tenant_id = $5
			AND version = $6
			AND state = 'PROVISIONING'
	`,
		machine.State,
		machine.Version,
		machine.UpdatedAt,
		machine.ID,
		machine.TenantID,
		expectedVersion,
	)
	if err != nil {
		return fmt.Errorf("update VM state to RUNNING: %w", err)
	}

	if tag.RowsAffected() != 1 {
		return applicationprovisioning.ErrConcurrentVMUpdate
	}

	// 2. Create the usage session only if the opening operation
	// belongs to this exact VM and is a valid start operation.
	tag, err = tx.Exec(ctx, `
		INSERT INTO usage_sessions (
			tenant_id,
			vm_id,
			opened_by_operation_id,
			cpu,
			memory_mb
		)
		SELECT
			$1,
			$2,
			o.id,
			$3,
			$4
		FROM operations o
		WHERE o.id = $5
			AND o.tenant_id = $1
			AND o.vm_id = $2
			AND o.operation_type IN ('CREATE_VM', 'START_VM')
	`,
		machine.TenantID,
		machine.ID,
		machine.CPU,
		machine.MemoryMB,
		operationID,
	)
	if err != nil {
		return fmt.Errorf("insert usage session: %w", err)
	}

	if tag.RowsAffected() != 1 {
		return fmt.Errorf(
			"opening operation %s does not belong to VM %s",
			operationID,
			machine.ID,
		)
	}

	// 3. Both changes become visible together.
	if err := tx.Commit(ctx); err != nil {
		return r.resolveUsageSessionCommitOutcome(
			machine,
			expectedVersion,
			operationID,
			err,
		)
	}

	return nil
}

// resolveUsageSessionCommitOutcome checks whether PostgreSQL committed
// both the VM transition and its usage session despite a commit error.
func (r *VMRepository) resolveUsageSessionCommitOutcome(
	machine *domainvm.VM,
	expectedVersion int64,
	operationID string,
	commitErr error,
) error {
	// The original request context may have expired.
	// Use a fresh, bounded context for recovery.
	ctx, cancel := context.WithTimeout(
		context.Background(),
		2*time.Second,
	)
	defer cancel()

	var (
		state    string
		version  int64
		cpu      int
		memoryMB int64
	)

	err := r.pool.QueryRow(ctx, `
		SELECT
			vm.state,
			vm.version,
			us.cpu,
			us.memory_mb
		FROM virtual_machines vm
		INNER JOIN usage_sessions us
			ON us.tenant_id = vm.tenant_id
			AND us.vm_id = vm.id
		WHERE vm.tenant_id = $1
			AND vm.id = $2
			AND us.opened_by_operation_id = $3
	`,
		machine.TenantID,
		machine.ID,
		operationID,
	).Scan(
		&state,
		&version,
		&cpu,
		&memoryMB,
	)

	if err != nil {
		return fmt.Errorf(
			"%w: commit error: %v; recovery lookup failed: %v",
			applicationprovisioning.ErrUsageSessionCommitOutcomeUnknown,
			commitErr,
			err,
		)
	}

	// Both the VM transition and the exact usage session
	// must match the intended transaction.
	if state != string(domainvm.StateRunning) ||
		version != machine.Version ||
		version != expectedVersion+1 ||
		cpu != machine.CPU ||
		memoryMB != int64(machine.MemoryMB) {
		return fmt.Errorf(
			"%w: commit error: %v; recovered database state does not match expected VM and usage session",
			applicationprovisioning.ErrUsageSessionCommitOutcomeUnknown,
			commitErr,
		)
	}

	// Both records match: PostgreSQL committed successfully.
	return nil
}

// UpsertRuntimeInstance persists a runtime's identity and latest observed state.
// Repeated observations update the existing record instead of creating duplicates.
// Runtime timestamps are preserved so retries do not change the actual stop time.
func (r *VMRepository) UpsertRuntimeInstance(
	ctx context.Context,
	instance *appruntime.RuntimeInstance,
) error {
	if instance == nil {
		return fmt.Errorf("runtime instance cannot be nil")
	}

	if instance.ID == "" ||
		instance.VMID == "" ||
		instance.TenantID == "" {
		return fmt.Errorf("runtime ID, VM ID and tenant ID are required")
	}

	if instance.CreatedAt.IsZero() || instance.UpdatedAt.IsZero() {
		return fmt.Errorf("runtime creation and update timestamps are required")
	}

	if instance.RuntimeType != appruntime.RuntimeTypeSimulator &&
		instance.RuntimeType != appruntime.RuntimeTypeFirecracker {
		return fmt.Errorf("invalid runtime type: %s", instance.RuntimeType)
	}

	switch instance.State {
	case appruntime.RuntimeStateCreated,
		appruntime.RuntimeStateRunning,
		appruntime.RuntimeStateStopped,
		appruntime.RuntimeStateTerminated,
		appruntime.RuntimeStateFailed:
		// Valid runtime state.
	default:
		return fmt.Errorf("invalid runtime state: %s", instance.State)
	}

	tag, err := r.pool.Exec(ctx, `
		INSERT INTO runtime_instances (
			id,
			tenant_id,
			vm_id,
			runtime_id,
			runtime_type,
			state,
			last_seen_at,
			created_at,
			updated_at
		)
		VALUES (
			gen_random_uuid()::text,
			$1,
			$2,
			$3,
			$4,
			$5,
			$6,
			$7,
			$6
		)
		ON CONFLICT (tenant_id, vm_id)
		DO UPDATE SET
			state = EXCLUDED.state,
			last_seen_at = EXCLUDED.last_seen_at,
			updated_at = EXCLUDED.updated_at
		WHERE runtime_instances.runtime_id = EXCLUDED.runtime_id
			AND runtime_instances.runtime_type = EXCLUDED.runtime_type
	`,
		instance.TenantID,
		instance.VMID,
		instance.ID,
		instance.RuntimeType,
		instance.State,
		instance.UpdatedAt.UTC(),
		instance.CreatedAt.UTC(),
	)

	if err != nil {
		var pgErr *pgconn.PgError

		if errors.As(err, &pgErr) &&
			pgErr.Code == "23505" &&
			pgErr.ConstraintName == "runtime_instances_runtime_id_unique" {
			return applicationprovisioning.ErrRuntimeIdentityConflict
		}

		return fmt.Errorf("upsert runtime instance: %w", err)
	}

	if tag.RowsAffected() != 1 {
		return applicationprovisioning.ErrRuntimeIdentityConflict
	}

	return nil
}

// ListCandidates returns VMs that do not currently have pending or running
// operations. It uses keyset pagination to avoid expensive OFFSET scans.
//
// The query is read-only. It does not modify VM state or runtime metadata.
func (r *VMRepository) ListCandidates(
	ctx context.Context,
	afterVMID string,
	limit int,
) ([]applicationreconciliation.Candidate, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("limit must be greater than zero")
	}

	rows, err := r.pool.Query(ctx, `
		SELECT
			vm.id,
			vm.tenant_id,
			vm.cpu,
			vm.memory_mb,
			vm.state,
			vm.version,
			vm.created_at,
			vm.updated_at,

			ri.runtime_id,
			ri.runtime_type,
			ri.state,
			ri.created_at,
			ri.updated_at,
			ri.last_seen_at

		FROM virtual_machines vm

		LEFT JOIN runtime_instances ri
			ON ri.tenant_id = vm.tenant_id
			AND ri.vm_id = vm.id

		WHERE vm.id > $1

			AND NOT EXISTS (
				SELECT 1
				FROM operations o
				WHERE o.tenant_id = vm.tenant_id
					AND o.vm_id = vm.id
					AND o.status IN ('PENDING', 'RUNNING')
			)

		ORDER BY vm.id ASC
		LIMIT $2
	`,
		afterVMID,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("list reconciliation candidates: %w", err)
	}
	defer rows.Close()

	candidates := make([]applicationreconciliation.Candidate, 0, limit)

	for rows.Next() {
		var (
			machine domainvm.VM
			vmState string

			runtimeID        pgtype.Text
			runtimeType      pgtype.Text
			runtimeState     pgtype.Text
			runtimeCreatedAt pgtype.Timestamptz
			runtimeUpdatedAt pgtype.Timestamptz
			runtimeLastSeen  pgtype.Timestamptz
		)

		err := rows.Scan(
			&machine.ID,
			&machine.TenantID,
			&machine.CPU,
			&machine.MemoryMB,
			&vmState,
			&machine.Version,
			&machine.CreatedAt,
			&machine.UpdatedAt,
			&runtimeID,
			&runtimeType,
			&runtimeState,
			&runtimeCreatedAt,
			&runtimeUpdatedAt,
			&runtimeLastSeen,
		)
		if err != nil {
			return nil, fmt.Errorf("scan reconciliation candidate: %w", err)
		}

		machine.State = domainvm.State(vmState)

		candidate := applicationreconciliation.Candidate{
			VM: &machine,
		}

		// LEFT JOIN returns NULL runtime columns when no runtime
		// metadata has been persisted for this VM.
		if runtimeID.Valid {
			candidate.Runtime = &appruntime.RuntimeInstance{
				ID:          runtimeID.String,
				VMID:        machine.ID,
				TenantID:    machine.TenantID,
				CPU:         machine.CPU,
				MemoryMB:    machine.MemoryMB,
				RuntimeType: appruntime.RuntimeType(runtimeType.String),
				State:       appruntime.RuntimeState(runtimeState.String),
				CreatedAt:   runtimeCreatedAt.Time,
				UpdatedAt:   runtimeUpdatedAt.Time,
			}
		}

		if runtimeLastSeen.Valid {
			lastSeen := runtimeLastSeen.Time
			candidate.RuntimeLastSeenAt = &lastSeen
		}

		candidates = append(candidates, candidate)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate reconciliation candidates: %w", err)
	}

	return candidates, nil
}

// CreateIdempotently atomically creates a VM, its operation,
// and its idempotency record.
func (r *VMRepository) CreateIdempotently(
	ctx context.Context,
	command applicationvm.CreateVMCommand,
) (*applicationvm.CreateVMRepositoryResult, error) {

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, fmt.Errorf("begin VM creation transaction: %w", err)
	}

	// If the function exits before commit, roll back the transaction.
	defer func() {
		_ = tx.Rollback(context.Background())
	}()

	// 1. Create the operation first.
	// Its VM reference is temporarily NULL.
	_, err = tx.Exec(ctx, `
		INSERT INTO operations (
			id,
			tenant_id,
			operation_type,
			status
		)
		VALUES ($1, $2, 'CREATE_VM', 'PENDING')
	`,
		command.OperationID,
		command.VM.TenantID,
	)
	if err != nil {
		return nil, fmt.Errorf("insert VM operation: %w", err)
	}

	// 2. Attempt to claim the tenant-scoped idempotency key.
	tag, err := tx.Exec(ctx, `
		INSERT INTO idempotency_keys (
			tenant_id,
			idempotency_key,
			request_fingerprint,
			operation_id,
			status,
			expires_at
		)
		VALUES ($1, $2, $3, $4, 'IN_PROGRESS', $5)
		ON CONFLICT (tenant_id, idempotency_key) DO NOTHING
	`,
		command.VM.TenantID,
		command.IdempotencyKey,
		command.Fingerprint,
		command.OperationID,
		command.ExpiresAt,
	)
	if err != nil {
		return nil, fmt.Errorf("claim idempotency key: %w", err)
	}

	// Another request already owns this key.
	if tag.RowsAffected() == 0 {
		if err := tx.Rollback(ctx); err != nil {
			return nil, fmt.Errorf("rollback duplicate request: %w", err)
		}

		return r.loadExistingRequest(
			ctx,
			command.VM.TenantID,
			command.IdempotencyKey,
			command.Fingerprint,
		)
	}

	// 3. Insert the VM.
	_, err = tx.Exec(ctx, `
		INSERT INTO virtual_machines (
			id,
			tenant_id,
			cpu,
			memory_mb,
			state,
			version,
			created_at,
			updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`,
		command.VM.ID,
		command.VM.TenantID,
		command.VM.CPU,
		command.VM.MemoryMB,
		command.VM.State,
		command.VM.Version,
		command.VM.CreatedAt,
		command.VM.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("insert VM: %w", err)
	}

	// 4. Associate the operation with the newly created VM.
	tag, err = tx.Exec(ctx, `
		UPDATE operations
		SET vm_id = $1,
			updated_at = NOW()
		WHERE id = $2
			AND tenant_id = $3
	`,
		command.VM.ID,
		command.OperationID,
		command.VM.TenantID,
	)
	if err != nil {
		return nil, fmt.Errorf("associate VM with operation: %w", err)
	}

	if tag.RowsAffected() != 1 {
		return nil, fmt.Errorf(
			"expected to update one operation, updated %d",
			tag.RowsAffected(),
		)
	}

	// 5. Create the durable provisioning job.
	// This is part of the same transaction as VM and operation creation.
	_, err = tx.Exec(ctx, `
		INSERT INTO jobs (
			id,
			tenant_id,
			operation_id,
			job_type,
			status
		)
		VALUES ($1, $2, $3, 'CREATE_VM', 'PENDING')
	`,
		command.JobID,
		command.VM.TenantID,
		command.OperationID,
	)
	if err != nil {
		return nil, fmt.Errorf("insert VM provisioning job: %w", err)
	}

	// 6. The request is now durably accepted.
	// This does NOT mean VM provisioning has finished.
	tag, err = tx.Exec(ctx, `
		UPDATE idempotency_keys
		SET status = 'COMPLETED'
		WHERE tenant_id = $1
			AND idempotency_key = $2
	`,
		command.VM.TenantID,
		command.IdempotencyKey,
	)
	if err != nil {
		return nil, fmt.Errorf("complete idempotency record: %w", err)
	}

	if tag.RowsAffected() != 1 {
		return nil, fmt.Errorf(
			"expected to complete one idempotency record, updated %d",
			tag.RowsAffected(),
		)
	}

	// 7. All records become visible together.
	if err := tx.Commit(ctx); err != nil {
		return r.resolveCommitOutcome(
			command.VM.TenantID,
			command.IdempotencyKey,
			command.Fingerprint,
			err,
		)
	}

	return &applicationvm.CreateVMRepositoryResult{
		VM:          command.VM,
		OperationID: command.OperationID,
		Replayed:    false,
	}, nil
}

// resolveCommitOutcome checks whether PostgreSQL committed the transaction
// even though the application did not receive commit confirmation.
func (r *VMRepository) resolveCommitOutcome(
	tenantID string,
	key string,
	fingerprint string,
	commitErr error,
) (*applicationvm.CreateVMRepositoryResult, error) {

	// Use a fresh context because the original request context
	// may already be cancelled or expired.
	ctx, cancel := context.WithTimeout(
		context.Background(),
		2*time.Second,
	)
	defer cancel()

	var existingFingerprint string

	err := r.pool.QueryRow(ctx, `
		SELECT request_fingerprint
		FROM idempotency_keys
		WHERE tenant_id = $1
			AND idempotency_key = $2
	`, tenantID, key).Scan(&existingFingerprint)

	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf(
				"%w: commit error: %v; idempotency record not visible during recovery lookup",
				applicationvm.ErrCommitOutcomeUnknown,
				commitErr,
			)
		}

		return nil, fmt.Errorf(
			"%w: commit error: %v; recovery lookup failed: %v",
			applicationvm.ErrCommitOutcomeUnknown,
			commitErr,
			err,
		)
	}

	// The key exists, but it belongs to a different request.
	if existingFingerprint != fingerprint {
		return nil, idempotency.ErrIdempotencyConflict
	}

	// The key and fingerprint match. Recover the original result.
	result, err := r.loadExistingRequest(
		ctx,
		tenantID,
		key,
		fingerprint,
	)
	if err != nil {
		return nil, fmt.Errorf(
			"%w: commit error: %v; could not recover original VM: %v",
			applicationvm.ErrCommitOutcomeUnknown,
			commitErr,
			err,
		)
	}

	return result, nil
}

// loadExistingRequest returns the original VM and operation
// when a tenant retries an existing idempotency key.
func (r *VMRepository) loadExistingRequest(
	ctx context.Context,
	tenantID string,
	key string,
	fingerprint string,
) (*applicationvm.CreateVMRepositoryResult, error) {

	var (
		existingFingerprint string
		operationID         string
	)

	err := r.pool.QueryRow(ctx, `
		SELECT request_fingerprint, operation_id
		FROM idempotency_keys
		WHERE tenant_id = $1
			AND idempotency_key = $2
	`,
		tenantID,
		key,
	).Scan(&existingFingerprint, &operationID)

	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf(
				"idempotency record disappeared after conflict",
			)
		}

		return nil, fmt.Errorf("load existing idempotency record: %w", err)
	}

	// Same key, different request contents: reject it.
	if existingFingerprint != fingerprint {
		return nil, idempotency.ErrIdempotencyConflict
	}

	// Same key and same fingerprint: return the original VM.
	var (
		machine domainvm.VM
		state   string
	)

	err = r.pool.QueryRow(ctx, `
		SELECT
			vm.id,
			vm.tenant_id,
			vm.cpu,
			vm.memory_mb,
			vm.state,
			vm.version,
			vm.created_at,
			vm.updated_at
		FROM operations o
		JOIN virtual_machines vm
			ON vm.id = o.vm_id
			AND vm.tenant_id = o.tenant_id
		WHERE o.id = $1
			AND o.tenant_id = $2
	`,
		operationID,
		tenantID,
	).Scan(
		&machine.ID,
		&machine.TenantID,
		&machine.CPU,
		&machine.MemoryMB,
		&state,
		&machine.Version,
		&machine.CreatedAt,
		&machine.UpdatedAt,
	)

	if err != nil {
		return nil, fmt.Errorf("load original VM for idempotent replay: %w", err)
	}

	machine.State = domainvm.State(state)

	return &applicationvm.CreateVMRepositoryResult{
		VM:          &machine,
		OperationID: operationID,
		Replayed:    true,
	}, nil
}

func (r *VMRepository) RequestStop(
	ctx context.Context,
	command applicationvm.StopVMCommand,
) error {
	if command.TenantID == "" ||
		command.VMID == "" ||
		command.OperationID == "" ||
		command.JobID == "" {
		return fmt.Errorf("tenant ID, VM ID, operation ID and job ID are required")
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin VM stop transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(context.Background())
	}()

	// Lock the tenant-scoped VM to serialize concurrent stop requests.
	var (
		state   string
		version int64
	)

	err = tx.QueryRow(ctx, `
		SELECT state, version
		FROM virtual_machines
		WHERE tenant_id = $1
		  AND id = $2
		FOR UPDATE
	`, command.TenantID, command.VMID).Scan(&state, &version)

	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("VM not found")
	}
	if err != nil {
		return fmt.Errorf("load VM for stop: %w", err)
	}

	if state != string(domainvm.StateRunning) {
		return fmt.Errorf("VM must be RUNNING to request stop; current state: %s", state)
	}

	// Persist RUNNING -> STOPPING.
	tag, err := tx.Exec(ctx, `
		UPDATE virtual_machines
		SET state = 'STOPPING',
		    version = version + 1,
		    updated_at = NOW()
		WHERE tenant_id = $1
		  AND id = $2
		  AND state = 'RUNNING'
		  AND version = $3
	`, command.TenantID, command.VMID, version)

	if err != nil {
		return fmt.Errorf("transition VM to STOPPING: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("VM was concurrently modified")
	}

	// Create the operation.
	_, err = tx.Exec(ctx, `
		INSERT INTO operations (
			id,
			tenant_id,
			vm_id,
			operation_type,
			status
		)
		VALUES ($1, $2, $3, 'STOP_VM', 'PENDING')
	`,
		command.OperationID,
		command.TenantID,
		command.VMID,
	)
	if err != nil {
		return fmt.Errorf("insert stop operation: %w", err)
	}

	// Create the durable stop job.
	_, err = tx.Exec(ctx, `
		INSERT INTO jobs (
			id,
			tenant_id,
			operation_id,
			job_type,
			status
		)
		VALUES ($1, $2, $3, 'STOP_VM', 'PENDING')
	`,
		command.JobID,
		command.TenantID,
		command.OperationID,
	)
	if err != nil {
		return fmt.Errorf("insert stop job: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit VM stop request: %w", err)
	}

	return nil
}

func (r *VMRepository) UpdateStateAndCloseUsageSession(
	ctx context.Context,
	machine *domainvm.VM,
	expectedVersion int64,
	operationID string,
	endedAt time.Time,
) error {
	if machine == nil {
		return fmt.Errorf("VM cannot be nil")
	}

	if machine.ID == "" || machine.TenantID == "" || operationID == "" {
		return fmt.Errorf("VM identity and operation ID are required")
	}

	if expectedVersion <= 0 || machine.Version != expectedVersion+1 {
		return fmt.Errorf("invalid VM version transition")
	}

	if machine.State != domainvm.StateStopped {
		return fmt.Errorf("usage session can only close for a STOPPED VM")
	}

	if endedAt.IsZero() {
		return fmt.Errorf("usage session end timestamp is required")
	}

	endedAt = endedAt.UTC().Truncate(time.Microsecond)

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin VM stop transaction: %w", err)
	}

	defer func() {
		_ = tx.Rollback(context.Background())
	}()

	// 1. Transition STOPPING -> STOPPED using optimistic locking.
	tag, err := tx.Exec(ctx, `
		UPDATE virtual_machines
		SET state = 'STOPPED',
		    version = $1,
		    updated_at = $2
		WHERE id = $3
		  AND tenant_id = $4
		  AND state = 'STOPPING'
		  AND version = $5
	`,
		machine.Version,
		machine.UpdatedAt,
		machine.ID,
		machine.TenantID,
		expectedVersion,
	)
	if err != nil {
		return fmt.Errorf("update VM state to STOPPED: %w", err)
	}

	if tag.RowsAffected() != 1 {
		return applicationprovisioning.ErrConcurrentVMUpdate
	}

	// 2. Close exactly one open usage session using the STOP_VM operation.
	tag, err = tx.Exec(ctx, `
		UPDATE usage_sessions
		SET ended_at = $1,
		    closed_by_operation_id = $2
		WHERE tenant_id = $3
		  AND vm_id = $4
		  AND ended_at IS NULL
		  AND EXISTS (
		      SELECT 1
		      FROM operations o
		      WHERE o.id = $2
		        AND o.tenant_id = $3
		        AND o.vm_id = $4
		        AND o.operation_type = 'STOP_VM'
		  )
	`,
		endedAt,
		operationID,
		machine.TenantID,
		machine.ID,
	)
	if err != nil {
		return fmt.Errorf("close VM usage session: %w", err)
	}

	if tag.RowsAffected() != 1 {
		return fmt.Errorf(
			"expected one open usage session for VM %s, updated %d",
			machine.ID,
			tag.RowsAffected(),
		)
	}

	// 3. Commit both changes together.
	if err := tx.Commit(ctx); err != nil {
		return r.resolveStopCommitOutcome(
			machine,
			expectedVersion,
			operationID,
			endedAt,
			err,
		)
	}

	return nil
}

func (r *VMRepository) resolveStopCommitOutcome(
	machine *domainvm.VM,
	expectedVersion int64,
	operationID string,
	endedAt time.Time,
	commitErr error,
) error {
	ctx, cancel := context.WithTimeout(
		context.Background(),
		2*time.Second,
	)
	defer cancel()

	var (
		state             string
		version           int64
		sessionEndedAt    time.Time
		closedByOperation string
	)

	err := r.pool.QueryRow(ctx, `
		SELECT
			vm.state,
			vm.version,
			us.ended_at,
			us.closed_by_operation_id
		FROM virtual_machines vm
		INNER JOIN usage_sessions us
			ON us.tenant_id = vm.tenant_id
			AND us.vm_id = vm.id
		WHERE vm.tenant_id = $1
		  AND vm.id = $2
		  AND us.closed_by_operation_id = $3
	`,
		machine.TenantID,
		machine.ID,
		operationID,
	).Scan(
		&state,
		&version,
		&sessionEndedAt,
		&closedByOperation,
	)

	if err != nil {
		return fmt.Errorf(
			"%w: commit error: %v; recovery lookup failed: %v",
			applicationlifecycle.ErrStopCommitOutcomeUnknown,
			commitErr,
			err,
		)
	}

	if state != string(domainvm.StateStopped) ||
		version != machine.Version ||
		version != expectedVersion+1 ||
		closedByOperation != operationID ||
		!sessionEndedAt.Equal(endedAt) {
		return fmt.Errorf(
			"%w: commit error: %v; recovered state does not match expected stop transaction",
			applicationlifecycle.ErrStopCommitOutcomeUnknown,
			commitErr,
		)
	}

	return nil
}
