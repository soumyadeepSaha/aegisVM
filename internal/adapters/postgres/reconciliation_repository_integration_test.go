package postgres

import (
	"context"
	"testing"
	"time"

	applicationreconciliation "github.com/soumyadeepSaha/aegisVM/internal/application/reconciliation"
	appruntime "github.com/soumyadeepSaha/aegisVM/internal/application/runtime"
)

// TestVMRepositoryListCandidatesIntegration verifies that reconciliation
// candidates include completed VMs, preserve optional runtime metadata,
// and exclude VMs with active operations.
func TestVMRepositoryListCandidatesIntegration(t *testing.T) {
	repo, pool, tenantID := setupVMIntegrationTest(t)

	ctx, cancel := context.WithTimeout(
		context.Background(),
		10*time.Second,
	)
	defer cancel()

	// Create three VMs.
	withRuntime := newIntegrationCommand(
		t,
		tenantID,
		integrationTestID(t, "request"),
		integrationTestID(t, "vm"),
		2,
		4096,
		integrationTestID(t, "operation"),
	)

	withoutRuntime := newIntegrationCommand(
		t,
		tenantID,
		integrationTestID(t, "request"),
		integrationTestID(t, "vm"),
		1,
		2048,
		integrationTestID(t, "operation"),
	)

	activeVM := newIntegrationCommand(
		t,
		tenantID,
		integrationTestID(t, "request"),
		integrationTestID(t, "vm"),
		4,
		8192,
		integrationTestID(t, "operation"),
	)

	createdWithRuntime, err := repo.CreateIdempotently(ctx, withRuntime)
	if err != nil {
		t.Fatalf("create VM with runtime: %v", err)
	}

	createdWithoutRuntime, err := repo.CreateIdempotently(ctx, withoutRuntime)
	if err != nil {
		t.Fatalf("create VM without runtime: %v", err)
	}

	createdActive, err := repo.CreateIdempotently(ctx, activeVM)
	if err != nil {
		t.Fatalf("create active VM: %v", err)
	}

	// Mark the first two operations as completed.
	// The third operation remains PENDING and must be excluded.
	for _, operationID := range []string{
		createdWithRuntime.OperationID,
		createdWithoutRuntime.OperationID,
	} {
		_, err := pool.Exec(ctx, `
			UPDATE operations
			SET status = 'SUCCEEDED',
				updated_at = NOW()
			WHERE id = $1
				AND tenant_id = $2
		`, operationID, tenantID)

		if err != nil {
			t.Fatalf("complete operation %s: %v", operationID, err)
		}
	}

	// Persist runtime metadata for only the first VM.
	// Persist runtime metadata for only the first VM.
	runtimeNow := time.Now().UTC()

	err = repo.UpsertRuntimeInstance(ctx, &appruntime.RuntimeInstance{
		ID:          "sim-" + createdWithRuntime.VM.ID,
		VMID:        createdWithRuntime.VM.ID,
		TenantID:    tenantID,
		CPU:         2,
		MemoryMB:    4096,
		RuntimeType: appruntime.RuntimeTypeSimulator,
		State:       appruntime.RuntimeStateRunning,
		CreatedAt:   runtimeNow,
		UpdatedAt:   runtimeNow,
	})
	if err != nil {
		t.Fatalf("persist runtime metadata: %v", err)
	}

	// Fetch reconciliation candidates.
	candidates, err := repo.ListCandidates(ctx, "", 100)
	if err != nil {
		t.Fatalf("list reconciliation candidates: %v", err)
	}

	// The two completed VMs should be included.
	// The VM with a pending operation must be excluded.
	byVMID := make(map[string]applicationreconciliation.Candidate)

	for _, candidate := range candidates {
		if candidate.VM == nil {
			t.Fatal("candidate contains nil VM")
		}

		// This test creates its own tenant. Ignore candidates
		// belonging to other tenants in the shared database.
		if candidate.VM.TenantID != tenantID {
			continue
		}

		byVMID[candidate.VM.ID] = candidate
	}

	if len(byVMID) != 2 {
		t.Fatalf(
			"expected 2 candidates for tenant %s, got %d",
			tenantID,
			len(byVMID),
		)
	}

	// Verify runtime metadata is present for the first VM.
	candidateWithRuntime, ok := byVMID[createdWithRuntime.VM.ID]
	if !ok {
		t.Fatal("VM with runtime metadata was not returned")
	}

	if candidateWithRuntime.Runtime == nil {
		t.Fatal("expected persisted runtime metadata")
	}

	if candidateWithRuntime.Runtime.ID != "sim-"+createdWithRuntime.VM.ID {
		t.Errorf(
			"expected runtime ID %s, got %s",
			"sim-"+createdWithRuntime.VM.ID,
			candidateWithRuntime.Runtime.ID,
		)
	}

	if candidateWithRuntime.Runtime.State != appruntime.RuntimeStateRunning {
		t.Errorf(
			"expected runtime state RUNNING, got %s",
			candidateWithRuntime.Runtime.State,
		)
	}

	if candidateWithRuntime.RuntimeLastSeenAt == nil {
		t.Error("expected runtime last_seen_at to be populated")
	}

	// Verify a VM without runtime metadata is still returned.
	candidateWithoutRuntime, ok := byVMID[createdWithoutRuntime.VM.ID]
	if !ok {
		t.Fatal("VM without runtime metadata was not returned")
	}

	if candidateWithoutRuntime.Runtime != nil {
		t.Error("expected nil runtime metadata")
	}

	if candidateWithoutRuntime.RuntimeLastSeenAt != nil {
		t.Error("expected nil runtime last_seen_at")
	}

	// Verify the VM with a pending operation is excluded.
	if _, ok := byVMID[createdActive.VM.ID]; ok {
		t.Error("VM with a pending operation must not be reconciled")
	}
}

// TestVMRepositoryListCandidatesPaginationIntegration verifies that
// keyset pagination returns every candidate exactly once and in order.
func TestVMRepositoryListCandidatesPaginationIntegration(t *testing.T) {
	repo, pool, tenantID := setupVMIntegrationTest(t)

	ctx, cancel := context.WithTimeout(
		context.Background(),
		10*time.Second,
	)
	defer cancel()

	// Create three VMs that are eligible for reconciliation.
	var createdVMIDs []string

	for i := 0; i < 3; i++ {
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
			t.Fatalf("create VM %d: %v", i, err)
		}

		createdVMIDs = append(createdVMIDs, created.VM.ID)

		// Complete the operation so the VM becomes eligible.
		_, err = pool.Exec(ctx, `
			UPDATE operations
			SET status = 'SUCCEEDED',
				updated_at = NOW()
			WHERE id = $1
				AND tenant_id = $2
		`, created.OperationID, tenantID)

		if err != nil {
			t.Fatalf("complete operation for VM %s: %v", created.VM.ID, err)
		}
	}

	// Fetch the complete result in one query.
	expected, err := repo.ListCandidates(ctx, "", 10000)
	if err != nil {
		t.Fatalf("fetch complete candidate list: %v", err)
	}

	// Fetch the same candidates in small batches.
	const pageSize = 2

	var (
		actualIDs []string
		cursor    string
	)

	seen := make(map[string]bool)

	for {
		page, err := repo.ListCandidates(ctx, cursor, pageSize)
		if err != nil {
			t.Fatalf("fetch page after %q: %v", cursor, err)
		}

		if len(page) > pageSize {
			t.Fatalf("expected at most %d candidates, got %d", pageSize, len(page))
		}

		if len(page) == 0 {
			break
		}

		for _, candidate := range page {
			if candidate.VM == nil {
				t.Fatal("pagination returned a nil VM")
			}

			vmID := candidate.VM.ID

			if seen[vmID] {
				t.Fatalf("duplicate VM returned during pagination: %s", vmID)
			}

			if cursor != "" && vmID <= cursor {
				t.Fatalf(
					"pagination order violation: VM %s is not after cursor %s",
					vmID,
					cursor,
				)
			}

			seen[vmID] = true
			actualIDs = append(actualIDs, vmID)
		}

		// Continue from the final VM ID in this page.
		cursor = page[len(page)-1].VM.ID
	}

	// Both retrieval strategies must return the same ordered IDs.
	if len(actualIDs) != len(expected) {
		t.Fatalf(
			"pagination returned %d candidates, complete query returned %d",
			len(actualIDs),
			len(expected),
		)
	}

	for i := range expected {
		if actualIDs[i] != expected[i].VM.ID {
			t.Fatalf(
				"candidate mismatch at index %d: expected %s, got %s",
				i,
				expected[i].VM.ID,
				actualIDs[i],
			)
		}
	}

	// Confirm that all three VMs created by this test were encountered.
	for _, vmID := range createdVMIDs {
		if !seen[vmID] {
			t.Errorf("created VM %s was missing from paginated results", vmID)
		}
	}
}
