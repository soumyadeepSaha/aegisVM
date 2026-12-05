package postgres

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	applicationprovisioning "github.com/soumyadeepSaha/aegisVM/internal/application/provisioning"
	applicationvm "github.com/soumyadeepSaha/aegisVM/internal/application/vm"
	"github.com/soumyadeepSaha/aegisVM/internal/domain/idempotency"
	domainvm "github.com/soumyadeepSaha/aegisVM/internal/domain/vm"
)

func setupVMIntegrationTest(
	t *testing.T,
) (*VMRepository, *pgxpool.Pool, string) {
	t.Helper()

	if os.Getenv("AEGISVM_INTEGRATION_TESTS") != "1" {
		t.Skip("set AEGISVM_INTEGRATION_TESTS=1 to run database integration tests")
	}

	user := os.Getenv("POSTGRES_USER")
	password := os.Getenv("POSTGRES_PASSWORD")
	database := os.Getenv("POSTGRES_DB")

	if user == "" || password == "" || database == "" {
		t.Fatal("PostgreSQL environment variables are missing")
	}

	host := os.Getenv("POSTGRES_HOST")
	if host == "" {
		host = "127.0.0.1"
	}

	port := os.Getenv("POSTGRES_PORT")
	if port == "" {
		port = "5433"
	}

	dsn := fmt.Sprintf(
		"host=%s port=%s user=%s password=%s dbname=%s sslmode=disable",
		host, port, user, password, database,
	)

	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("create test database pool: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Fatalf("connect to test database: %v", err)
	}

	tenantID := integrationTestID(t, "tenant")

	_, err = pool.Exec(ctx,
		`INSERT INTO tenants (id, name) VALUES ($1, $2)`,
		tenantID,
		"integration-"+tenantID,
	)
	if err != nil {
		pool.Close()
		t.Fatalf("create integration test tenant: %v", err)
	}

	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(
			context.Background(),
			5*time.Second,
		)
		defer cleanupCancel()

		// Jobs reference operations, so jobs must be deleted first.
		_, err := pool.Exec(
			cleanupCtx,
			`DELETE FROM jobs WHERE tenant_id = $1`,
			tenantID,
		)
		if err != nil {
			t.Errorf("clean up jobs: %v", err)
		}

		// Idempotency records reference operations.
		_, err = pool.Exec(
			cleanupCtx,
			`DELETE FROM idempotency_keys WHERE tenant_id = $1`,
			tenantID,
		)
		// Usage sessions reference both VMs and operations.
		_, err = pool.Exec(
			cleanupCtx,
			`DELETE FROM usage_sessions WHERE tenant_id = $1`,
			tenantID,
		)
		if err != nil {
			t.Errorf("clean up usage sessions: %v", err)
		}
		if err != nil {
			t.Errorf("clean up idempotency records: %v", err)
		}

		// Operations reference VMs, so delete operations before VMs.
		_, err = pool.Exec(
			cleanupCtx,
			`DELETE FROM operations WHERE tenant_id = $1`,
			tenantID,
		)
		if err != nil {
			t.Errorf("clean up operations: %v", err)
		}

		// Runtime instances reference VMs, so delete them before VMs.
		_, err = pool.Exec(
			cleanupCtx,
			`DELETE FROM runtime_instances WHERE tenant_id = $1`,
			tenantID,
		)
		if err != nil {
			t.Errorf("clean up runtime instances: %v", err)
		}

		// Now VMs can safely be deleted.
		_, err = pool.Exec(
			cleanupCtx,
			`DELETE FROM virtual_machines WHERE tenant_id = $1`,
			tenantID,
		)
		if err != nil {
			t.Errorf("clean up VMs: %v", err)
		}

		// Delete the tenant after all dependent records are removed.
		_, err = pool.Exec(
			cleanupCtx,
			`DELETE FROM tenants WHERE id = $1`,
			tenantID,
		)
		if err != nil {
			t.Errorf("clean up tenant: %v", err)
		}

		pool.Close()
	})

	return NewVMRepository(pool), pool, tenantID
}

func integrationTestID(t *testing.T, prefix string) string {
	t.Helper()

	var randomBytes [8]byte

	if _, err := rand.Read(randomBytes[:]); err != nil {
		t.Fatalf("generate test ID: %v", err)
	}

	return prefix + "-" + hex.EncodeToString(randomBytes[:])
}

func newIntegrationCommand(
	t *testing.T,
	tenantID string,
	key string,
	vmID string,
	cpu int,
	memoryMB int,
	operationID string,
) applicationvm.CreateVMCommand {
	t.Helper()

	machine, err := domainvm.NewVM(
		vmID,
		tenantID,
		cpu,
		memoryMB,
	)
	if err != nil {
		t.Fatalf("create test VM: %v", err)
	}

	input := applicationvm.CreateVMInput{
		TenantID: tenantID,
		CPU:      cpu,
		MemoryMB: memoryMB,
	}

	fingerprint, err := applicationvm.RequestFingerprint(input)
	if err != nil {
		t.Fatalf("generate test fingerprint: %v", err)
	}

	return applicationvm.CreateVMCommand{
		VM:             machine,
		OperationID:    operationID,
		JobID:          integrationTestID(t, "job"),
		IdempotencyKey: key,
		Fingerprint:    fingerprint,
		ExpiresAt:      time.Now().UTC().Add(24 * time.Hour),
	}
}

func TestVMRepositoryIdempotencyIntegration(t *testing.T) {
	repo, pool, tenantID := setupVMIntegrationTest(t)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	key := integrationTestID(t, "request")
	vmID := integrationTestID(t, "vm")

	// First request: create a new VM and operation.
	firstCommand := newIntegrationCommand(
		t, tenantID, key, vmID, 2, 4096,
		integrationTestID(t, "operation"),
	)

	first, err := repo.CreateIdempotently(ctx, firstCommand)
	if err != nil {
		t.Fatalf("first request failed: %v", err)
	}

	if first.Replayed {
		t.Fatal("first request should not be a replay")
	}

	if first.VM.ID != vmID {
		t.Fatalf("expected VM %s, got %s", vmID, first.VM.ID)
	}

	// Second request: same tenant, key and fingerprint.
	// It must return the original VM and operation.
	replayCommand := newIntegrationCommand(
		t, tenantID, key, vmID, 2, 4096,
		integrationTestID(t, "operation"),
	)

	replay, err := repo.CreateIdempotently(ctx, replayCommand)
	if err != nil {
		t.Fatalf("replayed request failed: %v", err)
	}

	if !replay.Replayed {
		t.Fatal("expected request to be marked as replayed")
	}

	if replay.OperationID != first.OperationID {
		t.Errorf(
			"expected original operation %s, got %s",
			first.OperationID,
			replay.OperationID,
		)
	}

	if replay.VM.ID != first.VM.ID {
		t.Errorf(
			"expected original VM %s, got %s",
			first.VM.ID,
			replay.VM.ID,
		)
	}

	// Third request: same key, different VM configuration.
	// It must be rejected.
	conflictCommand := newIntegrationCommand(
		t, tenantID, key, vmID, 4, 4096,
		integrationTestID(t, "operation"),
	)

	_, err = repo.CreateIdempotently(ctx, conflictCommand)

	if !errors.Is(err, idempotency.ErrIdempotencyConflict) {
		t.Fatalf(
			"expected idempotency conflict, got %v",
			err,
		)
	}

	// Verify that only one VM, operation, idempotency
	// record and durable job were created.
	var vmCount, operationCount, keyCount, jobCount int

	err = pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM virtual_machines
		WHERE tenant_id = $1
	`, tenantID).Scan(&vmCount)
	if err != nil {
		t.Fatal(err)
	}

	err = pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM operations
		WHERE tenant_id = $1
	`, tenantID).Scan(&operationCount)
	if err != nil {
		t.Fatal(err)
	}

	err = pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM idempotency_keys
		WHERE tenant_id = $1
		  AND idempotency_key = $2
	`, tenantID, key).Scan(&keyCount)
	if err != nil {
		t.Fatal(err)
	}

	err = pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM jobs
		WHERE tenant_id = $1
		  AND operation_id = $2
	`, tenantID, first.OperationID).Scan(&jobCount)
	if err != nil {
		t.Fatal(err)
	}

	if vmCount != 1 ||
		operationCount != 1 ||
		keyCount != 1 ||
		jobCount != 1 {
		t.Fatalf(
			"unexpected record counts: VMs=%d operations=%d keys=%d jobs=%d",
			vmCount, operationCount, keyCount, jobCount,
		)
	}
}

func TestVMRepositoryRollbackIntegration(t *testing.T) {
	repo, pool, tenantID := setupVMIntegrationTest(t)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	vmID := integrationTestID(t, "vm")
	key := integrationTestID(t, "request")
	operationID := integrationTestID(t, "operation")

	// Create an existing VM to deliberately cause a duplicate ID.
	existingVM, err := domainvm.NewVM(
		vmID,
		tenantID,
		2,
		4096,
	)
	if err != nil {
		t.Fatal(err)
	}

	_, err = pool.Exec(ctx, `
		INSERT INTO virtual_machines (
			id, tenant_id, cpu, memory_mb, state, version,
			created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`,
		existingVM.ID,
		existingVM.TenantID,
		existingVM.CPU,
		existingVM.MemoryMB,
		existingVM.State,
		existingVM.Version,
		existingVM.CreatedAt,
		existingVM.UpdatedAt,
	)
	if err != nil {
		t.Fatalf("insert existing VM: %v", err)
	}

	// The repository will insert the operation and idempotency
	// record, but VM insertion must fail due to the duplicate ID.
	command := newIntegrationCommand(
		t,
		tenantID,
		key,
		vmID,
		4,
		8192,
		operationID,
	)

	_, err = repo.CreateIdempotently(ctx, command)
	if err == nil {
		t.Fatal("expected duplicate VM ID error")
	}

	// Verify the failed transaction left no operation behind.
	var operationCount int

	err = pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM operations
		WHERE id = $1 AND tenant_id = $2
	`, operationID, tenantID).Scan(&operationCount)
	if err != nil {
		t.Fatal(err)
	}

	if operationCount != 0 {
		t.Errorf("expected 0 operations after rollback, got %d", operationCount)
	}

	// Verify the idempotency record was also rolled back.
	var keyCount int

	err = pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM idempotency_keys
		WHERE tenant_id = $1 AND idempotency_key = $2
	`, tenantID, key).Scan(&keyCount)
	if err != nil {
		t.Fatal(err)
	}

	if keyCount != 0 {
		t.Errorf("expected 0 idempotency records after rollback, got %d", keyCount)
	}

	// Verify that no durable job survived the failed transaction.
	var jobCount int

	err = pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM jobs
		WHERE tenant_id = $1 AND operation_id = $2
	`, tenantID, operationID).Scan(&jobCount)
	if err != nil {
		t.Fatal(err)
	}

	if jobCount != 0 {
		t.Errorf("expected 0 jobs after rollback, got %d", jobCount)
	}
}

func TestVMRepositoryConcurrentIdempotencyIntegration(t *testing.T) {
	repo, pool, tenantID := setupVMIntegrationTest(t)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	const requestCount = 20

	key := integrationTestID(t, "request")
	vmID := integrationTestID(t, "vm")

	baseCommand := newIntegrationCommand(
		t,
		tenantID,
		key,
		vmID,
		2,
		4096,
		integrationTestID(t, "operation"),
	)

	// Give every caller a different candidate operation ID.
	// Only the winning request's operation should be persisted.
	commands := make([]applicationvm.CreateVMCommand, requestCount)

	for i := range commands {
		commands[i] = baseCommand
		commands[i].OperationID = integrationTestID(t, "operation")
	}

	start := make(chan struct{})
	var wg sync.WaitGroup

	type outcome struct {
		result *applicationvm.CreateVMRepositoryResult
		err    error
	}

	outcomes := make(chan outcome, requestCount)

	for i := 0; i < requestCount; i++ {
		wg.Add(1)

		go func(command applicationvm.CreateVMCommand) {
			defer wg.Done()

			// All callers start after the same signal.
			<-start

			result, err := repo.CreateIdempotently(ctx, command)

			outcomes <- outcome{
				result: result,
				err:    err,
			}
		}(commands[i])
	}

	close(start)

	wg.Wait()
	close(outcomes)

	var (
		successCount int
		replayCount  int
		originalID   string
	)

	for outcome := range outcomes {
		if outcome.err != nil {
			t.Errorf("concurrent request failed: %v", outcome.err)
			continue
		}

		if outcome.result == nil {
			t.Error("expected a result, got nil")
			continue
		}

		successCount++

		if outcome.result.Replayed {
			replayCount++
		} else {
			if originalID != "" {
				t.Error("more than one request created a new operation")
			}

			originalID = outcome.result.OperationID
		}
	}

	if successCount != requestCount {
		t.Errorf(
			"expected %d successful requests, got %d",
			requestCount,
			successCount,
		)
	}

	if replayCount != requestCount-1 {
		t.Errorf(
			"expected %d replayed requests, got %d",
			requestCount-1,
			replayCount,
		)
	}

	if originalID == "" {
		t.Fatal("expected one original operation ID")
	}

	var vmCount, operationCount, keyCount, jobCount int

	err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM virtual_machines
		WHERE tenant_id = $1
	`, tenantID).Scan(&vmCount)
	if err != nil {
		t.Fatal(err)
	}

	err = pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM operations
		WHERE tenant_id = $1
	`, tenantID).Scan(&operationCount)
	if err != nil {
		t.Fatal(err)
	}

	err = pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM idempotency_keys
		WHERE tenant_id = $1
		  AND idempotency_key = $2
	`, tenantID, key).Scan(&keyCount)
	if err != nil {
		t.Fatal(err)
	}

	err = pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM jobs
		WHERE tenant_id = $1
	`, tenantID).Scan(&jobCount)
	if err != nil {
		t.Fatal(err)
	}

	if vmCount != 1 ||
		operationCount != 1 ||
		keyCount != 1 ||
		jobCount != 1 {
		t.Errorf(
			"expected one record of each type; VMs=%d operations=%d keys=%d jobs=%d",
			vmCount,
			operationCount,
			keyCount,
			jobCount,
		)
	}
}

func TestVMRepositoryCommitOutcomeRecoveryIntegration(t *testing.T) {
	t.Run("recovers committed request", func(t *testing.T) {
		repo, pool, tenantID := setupVMIntegrationTest(t)

		ctx, cancel := context.WithTimeout(
			context.Background(), 10*time.Second,
		)
		defer cancel()

		key := integrationTestID(t, "request")
		vmID := integrationTestID(t, "vm")

		command := newIntegrationCommand(
			t,
			tenantID,
			key,
			vmID,
			2,
			4096,
			integrationTestID(t, "operation"),
		)

		original, err := repo.CreateIdempotently(ctx, command)
		if err != nil {
			t.Fatalf("create original request: %v", err)
		}

		// Simulate the application losing the COMMIT acknowledgement.
		recovered, err := repo.resolveCommitOutcome(
			tenantID,
			key,
			command.Fingerprint,
			errors.New("simulated lost commit acknowledgement"),
		)
		if err != nil {
			t.Fatalf("recover committed request: %v", err)
		}

		if !recovered.Replayed {
			t.Fatal("expected recovered request to be marked as replayed")
		}

		if recovered.VM.ID != original.VM.ID {
			t.Errorf("expected VM %s, got %s",
				original.VM.ID, recovered.VM.ID)
		}

		if recovered.OperationID != original.OperationID {
			t.Errorf("expected operation %s, got %s",
				original.OperationID, recovered.OperationID)
		}

		// Recovery must not create a second durable job.
		var jobCount int

		err = pool.QueryRow(ctx, `
			SELECT COUNT(*)
			FROM jobs
			WHERE tenant_id = $1 AND operation_id = $2
		`, tenantID, original.OperationID).Scan(&jobCount)
		if err != nil {
			t.Fatal(err)
		}

		if jobCount != 1 {
			t.Errorf("expected 1 durable job after recovery, got %d", jobCount)
		}
	})

	t.Run("returns unknown when record is absent", func(t *testing.T) {
		repo, _, tenantID := setupVMIntegrationTest(t)

		_, err := repo.resolveCommitOutcome(
			tenantID,
			integrationTestID(t, "missing-request"),
			"some-fingerprint",
			errors.New("simulated commit error"),
		)

		if !errors.Is(err, applicationvm.ErrCommitOutcomeUnknown) {
			t.Fatalf(
				"expected ErrCommitOutcomeUnknown, got %v",
				err,
			)
		}
	})

	t.Run("rejects a different fingerprint", func(t *testing.T) {
		repo, _, tenantID := setupVMIntegrationTest(t)

		ctx, cancel := context.WithTimeout(
			context.Background(), 10*time.Second,
		)
		defer cancel()

		key := integrationTestID(t, "request")

		command := newIntegrationCommand(
			t,
			tenantID,
			key,
			integrationTestID(t, "vm"),
			2,
			4096,
			integrationTestID(t, "operation"),
		)

		_, err := repo.CreateIdempotently(ctx, command)
		if err != nil {
			t.Fatalf("create original request: %v", err)
		}

		_, err = repo.resolveCommitOutcome(
			tenantID,
			key,
			"different-fingerprint",
			errors.New("simulated commit error"),
		)

		if !errors.Is(err, idempotency.ErrIdempotencyConflict) {
			t.Fatalf(
				"expected ErrIdempotencyConflict, got %v",
				err,
			)
		}
	})
}
func TestVMRepositoryResolveUsageSessionCommitOutcomeCommittedIntegration(
	t *testing.T,
) {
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

	// Simulate a transaction that committed successfully.
	if err := repo.UpdateStateAndOpenUsageSession(
		ctx,
		machine,
		expectedVersion,
		created.OperationID,
	); err != nil {
		t.Fatalf("commit VM and usage session: %v", err)
	}

	// Simulate the application losing the commit acknowledgement.
	simulatedCommitError := errors.New("simulated lost commit acknowledgement")

	err = repo.resolveUsageSessionCommitOutcome(
		machine,
		expectedVersion,
		created.OperationID,
		simulatedCommitError,
	)

	if err != nil {
		t.Fatalf("expected recovery to confirm commit, got: %v", err)
	}
}

func TestVMRepositoryResolveUsageSessionCommitOutcomeUnknownIntegration(
	t *testing.T,
) {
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

	// Deliberately do not commit the RUNNING transition
	// or create a usage session.
	simulatedCommitError := errors.New("simulated lost commit acknowledgement")

	err = repo.resolveUsageSessionCommitOutcome(
		machine,
		expectedVersion,
		created.OperationID,
		simulatedCommitError,
	)

	if !errors.Is(
		err,
		applicationprovisioning.ErrUsageSessionCommitOutcomeUnknown,
	) {
		t.Fatalf(
			"expected unknown commit outcome, got: %v",
			err,
		)
	}
}
func TestVMRepositoryResolveUsageSessionCommitOutcomeInconsistentIntegration(
	t *testing.T,
) {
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

	if err := repo.UpdateStateAndOpenUsageSession(
		ctx,
		machine,
		expectedVersion,
		created.OperationID,
	); err != nil {
		t.Fatalf("commit VM and usage session: %v", err)
	}

	// Deliberately corrupt the session's resource snapshot.
	_, err = pool.Exec(ctx, `
		UPDATE usage_sessions
		SET cpu = 4
		WHERE tenant_id = $1
			AND vm_id = $2
			AND opened_by_operation_id = $3
	`,
		tenantID,
		machine.ID,
		created.OperationID,
	)
	if err != nil {
		t.Fatalf("alter usage session for test: %v", err)
	}

	simulatedCommitError := errors.New("simulated lost commit acknowledgement")

	err = repo.resolveUsageSessionCommitOutcome(
		machine,
		expectedVersion,
		created.OperationID,
		simulatedCommitError,
	)

	if !errors.Is(
		err,
		applicationprovisioning.ErrUsageSessionCommitOutcomeUnknown,
	) {
		t.Fatalf(
			"expected unknown commit outcome for inconsistent data, got: %v",
			err,
		)
	}
}