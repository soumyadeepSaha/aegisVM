package postgres

import (
	"context"
	"testing"
	"time"

	applicationbilling "github.com/soumyadeepSaha/aegisVM/internal/application/billing"
)

func TestBillingRepositoryIntegration(t *testing.T) {
	_, pool, tenantID := setupVMIntegrationTest(t)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin integration transaction: %v", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	repo := NewBillingRepository(tx)

	vmID := integrationTestID(t, "billing-vm")
	operationID := integrationTestID(t, "billing-operation")
	sessionID := integrationTestID(t, "billing-session")

	startedAt := time.Date(
		2026, 12, 1, 10, 20, 0, 0, time.UTC,
	)

	firstHour := time.Date(
		2026, 12, 1, 10, 0, 0, 0, time.UTC,
	)

	secondHour := firstHour.Add(time.Hour)
	runAt := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	// Create a VM fixture.
	_, err = tx.Exec(ctx, `
		INSERT INTO virtual_machines (
			id,
			tenant_id,
			cpu,
			memory_mb,
			state
		)
		VALUES ($1, $2, 2, 1024, 'RUNNING')
	`,
		vmID,
		tenantID,
	)
	if err != nil {
		t.Fatalf("insert billing test VM: %v", err)
	}

	// Usage sessions reference their opening operation.
	_, err = tx.Exec(ctx, `
		INSERT INTO operations (
			id,
			tenant_id,
			vm_id,
			operation_type,
			status
		)
		VALUES ($1, $2, $3, 'CREATE_VM', 'SUCCEEDED')
	`,
		operationID,
		tenantID,
		vmID,
	)
	if err != nil {
		t.Fatalf("insert billing test operation: %v", err)
	}

	// Create an open usage session starting at 10:20 UTC.
	_, err = tx.Exec(ctx, `
		INSERT INTO usage_sessions (
			id,
			tenant_id,
			vm_id,
			opened_by_operation_id,
			cpu,
			memory_mb,
			started_at
		)
		VALUES ($1, $2, $3, $4, 2, 1024, $5)
	`,
		sessionID,
		tenantID,
		vmID,
		operationID,
		startedAt,
	)
	if err != nil {
		t.Fatalf("insert billing test usage session: %v", err)
	}

	// Pricing effective from 10:00 UTC.
	_, err = tx.Exec(ctx, `
		INSERT INTO tenant_pricing (
			tenant_id,
			cpu_rate_minor_per_vcpu_hour,
			memory_rate_minor_per_gib_hour,
			currency,
			effective_from
		)
		VALUES ($1, 1000, 100, 'USD', $2)
	`,
		tenantID,
		firstHour,
	)
	if err != nil {
		t.Fatalf("insert first pricing record: %v", err)
	}

	// New pricing becomes effective from 11:00 UTC.
	_, err = tx.Exec(ctx, `
		INSERT INTO tenant_pricing (
			tenant_id,
			cpu_rate_minor_per_vcpu_hour,
			memory_rate_minor_per_gib_hour,
			currency,
			effective_from
		)
		VALUES ($1, 2000, 200, 'EUR', $2)
	`,
		tenantID,
		secondHour,
	)
	if err != nil {
		t.Fatalf("insert second pricing record: %v", err)
	}

	// Verify that the repository generates two completed UTC-hour intervals.
	intervals, err := repo.ListUnbilledIntervals(
		ctx,
		runAt,
		10,
	)

	if err != nil {
		t.Fatalf("list unbilled intervals: %v", err)
	}
	intervals = filterBillingIntervalsByTenant(intervals, tenantID)

	if len(intervals) != 2 {
		t.Fatalf("interval count = %d, want 2", len(intervals))
	}

	first := intervals[0]
	second := intervals[1]

	if first.UsageSessionID != sessionID {
		t.Errorf("first session ID = %q, want %q", first.UsageSessionID, sessionID)
	}

	if !first.PeriodStart.Equal(firstHour) {
		t.Errorf("first period start = %v, want %v", first.PeriodStart, firstHour)
	}

	if !first.PeriodEnd.Equal(secondHour) {
		t.Errorf("first period end = %v, want %v", first.PeriodEnd, secondHour)
	}

	if first.BillableSeconds != 2400 {
		t.Errorf("first billable seconds = %d, want 2400", first.BillableSeconds)
	}

	if !first.BillableStartedAt.Equal(startedAt) {
		t.Errorf("first billable start = %v, want %v", first.BillableStartedAt, startedAt)
	}

	if second.BillableSeconds != 3600 {
		t.Errorf("second billable seconds = %d, want 3600", second.BillableSeconds)
	}

	if !second.PeriodStart.Equal(secondHour) {
		t.Errorf("second period start = %v, want %v", second.PeriodStart, secondHour)
	}

	// Verify effective-dated pricing.
	firstPricing, err := repo.GetPricing(ctx, tenantID, firstHour)
	if err != nil {
		t.Fatalf("get first effective pricing: %v", err)
	}

	if firstPricing.CPUPerVCPUHourMinor != 1000 ||
		firstPricing.MemoryPerGiBHourMinor != 100 ||
		firstPricing.Currency != "USD" {
		t.Errorf("unexpected first pricing: %+v", firstPricing)
	}

	secondPricing, err := repo.GetPricing(ctx, tenantID, secondHour)
	if err != nil {
		t.Fatalf("get second effective pricing: %v", err)
	}

	if secondPricing.CPUPerVCPUHourMinor != 2000 ||
		secondPricing.MemoryPerGiBHourMinor != 200 ||
		secondPricing.Currency != "EUR" {
		t.Errorf("unexpected second pricing: %+v", secondPricing)
	}

	// Persist the first interval.
	entry := applicationbilling.LedgerEntry{
		Interval: first,
		Pricing:  firstPricing,

		CPUAmountMinor:    1334,
		MemoryAmountMinor: 67,
		AmountMinor:       1401,
	}

	inserted, err := repo.CreateLedgerEntry(ctx, entry)
	if err != nil {
		t.Fatalf("create first ledger entry: %v", err)
	}

	if !inserted {
		t.Fatal("first ledger insertion should succeed")
	}

	// Repeating the same insertion must not create a second charge.
	inserted, err = repo.CreateLedgerEntry(ctx, entry)
	if err != nil {
		t.Fatalf("repeat ledger insertion: %v", err)
	}

	if inserted {
		t.Fatal("duplicate ledger insertion should return inserted=false")
	}

	// The first interval should now be absent from unbilled results.
	remaining, err := repo.ListUnbilledIntervals(
		ctx,
		runAt,
		10,
	)
	if err != nil {
		t.Fatalf("list remaining unbilled intervals: %v", err)
	}
	remaining = filterBillingIntervalsByTenant(remaining, tenantID)

	if len(remaining) != 1 {
		t.Fatalf("remaining interval count = %d, want 1", len(remaining))
	}

	if !remaining[0].PeriodStart.Equal(secondHour) {
		t.Errorf(
			"remaining period start = %v, want %v",
			remaining[0].PeriodStart,
			secondHour,
		)
	}

	// Run the actual billing application service against PostgreSQL.
	scopedRepo := &tenantScopedBillingRepository{
		repository: repo,
		tenantID:   tenantID,
	}

	service, err := applicationbilling.NewService(scopedRepo, 10)
	if err != nil {
		t.Fatalf("create billing service: %v", err)
	}

	summary, err := service.Run(ctx, runAt)
	if err != nil {
		t.Fatalf("run billing service: %v", err)
	}

	if summary.IntervalsExamined != 1 {
		t.Errorf("service examined %d intervals, want 1", summary.IntervalsExamined)
	}

	if summary.EntriesCreated != 1 {
		t.Errorf("service created %d entries, want 1", summary.EntriesCreated)
	}

	if summary.EntriesSkipped != 0 {
		t.Errorf("service skipped %d entries, want 0", summary.EntriesSkipped)
	}

	// Verify the second interval was charged using EUR pricing.
	var amountMinor int64
	var currency string

	err = tx.QueryRow(ctx, `
			SELECT amount_minor, currency
			FROM billing_ledger_entries
			WHERE tenant_id = $1
				AND usage_session_id = $2
				AND period_start = $3
		`,
		tenantID,
		sessionID,
		secondHour,
	).Scan(&amountMinor, &currency)

	if err != nil {
		t.Fatalf("read second billing ledger entry: %v", err)
	}

	if amountMinor != 4200 {
		t.Errorf("second interval amount = %d, want 4200", amountMinor)
	}

	if currency != "EUR" {
		t.Errorf("second interval currency = %q, want EUR", currency)
	}

}

func TestBillingRepositoryClosedSessionFinalIntervals(t *testing.T) {
	_, pool, tenantID := setupVMIntegrationTest(t)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin integration transaction: %v", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	repo := NewBillingRepository(tx)

	startedAt := time.Date(2026, 12, 1, 10, 20, 0, 0, time.UTC)
	stoppedAt := time.Date(2026, 12, 1, 12, 35, 0, 0, time.UTC)
	exactHourStop := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	runAt := time.Date(2026, 12, 1, 13, 0, 0, 0, time.UTC)

	type fixture struct {
		name        string
		sessionID   string
		stopAt      time.Time
		wantSeconds []int64
		wantFinal   []bool
	}

	fixtures := []fixture{
		{
			name:        "partial final hour",
			sessionID:   integrationTestID(t, "billing-partial-session"),
			stopAt:      stoppedAt,
			wantSeconds: []int64{2400, 3600, 2100},
			wantFinal:   []bool{false, false, true},
		},
		{
			name:        "exact hour stop",
			sessionID:   integrationTestID(t, "billing-exact-session"),
			stopAt:      exactHourStop,
			wantSeconds: []int64{2400, 3600},
			wantFinal:   []bool{false, true},
		},
	}

	for _, tc := range fixtures {
		t.Run(tc.name, func(t *testing.T) {
			vmID := integrationTestID(t, "billing-closed-vm")
			openOperationID := integrationTestID(t, "billing-open-operation")
			stopOperationID := integrationTestID(t, "billing-stop-operation")

			_, err := tx.Exec(ctx, `
				INSERT INTO virtual_machines (
					id, tenant_id, cpu, memory_mb, state
				)
				VALUES ($1, $2, 2, 1024, 'STOPPED')
			`, vmID, tenantID)
			if err != nil {
				t.Fatalf("insert VM: %v", err)
			}

			_, err = tx.Exec(ctx, `
				INSERT INTO operations (
					id, tenant_id, vm_id, operation_type, status
				)
				VALUES
					($1, $3, $4, 'CREATE_VM', 'SUCCEEDED'),
					($2, $3, $4, 'STOP_VM', 'SUCCEEDED')
			`,
				openOperationID,
				stopOperationID,
				tenantID,
				vmID,
			)
			if err != nil {
				t.Fatalf("insert operations: %v", err)
			}

			_, err = tx.Exec(ctx, `
				INSERT INTO usage_sessions (
					id,
					tenant_id,
					vm_id,
					opened_by_operation_id,
					closed_by_operation_id,
					cpu,
					memory_mb,
					started_at,
					ended_at
				)
				VALUES ($1, $2, $3, $4, $5, 2, 1024, $6, $7)
			`,
				tc.sessionID,
				tenantID,
				vmID,
				openOperationID,
				stopOperationID,
				startedAt,
				tc.stopAt,
			)
			if err != nil {
				t.Fatalf("insert closed usage session: %v", err)
			}

			intervals, err := repo.ListUnbilledIntervals(
				ctx,
				runAt,
				100,
			)
			if err != nil {
				t.Fatalf("list unbilled intervals: %v", err)
			}

			var sessionIntervals []applicationbilling.UsageInterval

			for _, interval := range intervals {
				if interval.TenantID == tenantID &&
					interval.UsageSessionID == tc.sessionID {
					sessionIntervals = append(sessionIntervals, interval)
				}
			}

			if len(sessionIntervals) != len(tc.wantSeconds) {
				t.Fatalf(
					"interval count = %d, want %d; intervals: %+v",
					len(sessionIntervals),
					len(tc.wantSeconds),
					sessionIntervals,
				)
			}

			for i, interval := range sessionIntervals {
				if interval.BillableSeconds != tc.wantSeconds[i] {
					t.Errorf(
						"interval %d billable seconds = %d, want %d",
						i,
						interval.BillableSeconds,
						tc.wantSeconds[i],
					)
				}

				if interval.IsFinal != tc.wantFinal[i] {
					t.Errorf(
						"interval %d IsFinal = %v, want %v",
						i,
						interval.IsFinal,
						tc.wantFinal[i],
					)
				}

				expectedEnd := startedAt
				switch i {
				case 0:
					expectedEnd = time.Date(
						2026, 12, 1, 11, 0, 0, 0, time.UTC,
					)
				case 1:
					expectedEnd = time.Date(
						2026, 12, 1, 12, 0, 0, 0, time.UTC,
					)
				case 2:
					expectedEnd = stoppedAt
				}

				if !interval.BillableEndedAt.Equal(expectedEnd) {
					t.Errorf(
						"interval %d billable end = %v, want %v",
						i,
						interval.BillableEndedAt,
						expectedEnd,
					)
				}
			}

			if tc.name == "exact hour stop" {
				for _, interval := range sessionIntervals {
					if interval.PeriodStart.Equal(exactHourStop) {
						t.Error("exact-hour stop generated an empty 12:00-13:00 interval")
					}
				}
			}
		})
	}
}

func TestBillingServiceClosedSessionEndToEndIntegration(t *testing.T) {
	_, pool, tenantID := setupVMIntegrationTest(t)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin integration transaction: %v", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	repo := NewBillingRepository(tx)

	vmID := integrationTestID(t, "billing-e2e-vm")
	openOperationID := integrationTestID(t, "billing-e2e-open")
	stopOperationID := integrationTestID(t, "billing-e2e-stop")
	sessionID := integrationTestID(t, "billing-e2e-session")

	startedAt := time.Date(2026, 12, 1, 10, 20, 0, 0, time.UTC)
	stoppedAt := time.Date(2026, 12, 1, 12, 35, 0, 0, time.UTC)
	runAt := time.Date(2026, 12, 1, 13, 0, 0, 0, time.UTC)
	pricingEffectiveAt := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	_, err = tx.Exec(ctx, `
		INSERT INTO virtual_machines (
			id, tenant_id, cpu, memory_mb, state
		)
		VALUES ($1, $2, 2, 1024, 'STOPPED')
	`, vmID, tenantID)
	if err != nil {
		t.Fatalf("insert VM: %v", err)
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO operations (
			id, tenant_id, vm_id, operation_type, status
		)
		VALUES
			($1, $3, $4, 'CREATE_VM', 'SUCCEEDED'),
			($2, $3, $4, 'STOP_VM', 'SUCCEEDED')
	`, openOperationID, stopOperationID, tenantID, vmID)
	if err != nil {
		t.Fatalf("insert operations: %v", err)
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO usage_sessions (
			id,
			tenant_id,
			vm_id,
			opened_by_operation_id,
			closed_by_operation_id,
			cpu,
			memory_mb,
			started_at,
			ended_at
		)
		VALUES ($1, $2, $3, $4, $5, 2, 1024, $6, $7)
	`,
		sessionID,
		tenantID,
		vmID,
		openOperationID,
		stopOperationID,
		startedAt,
		stoppedAt,
	)
	if err != nil {
		t.Fatalf("insert closed usage session: %v", err)
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO tenant_pricing (
			tenant_id,
			cpu_rate_minor_per_vcpu_hour,
			memory_rate_minor_per_gib_hour,
			currency,
			effective_from
		)
		VALUES ($1, 1000, 100, 'USD', $2)
	`, tenantID, pricingEffectiveAt)
	if err != nil {
		t.Fatalf("insert pricing: %v", err)
	}

	scopedRepo := &tenantScopedBillingRepository{
		repository: repo,
		tenantID:   tenantID,
	}

	service, err := applicationbilling.NewService(scopedRepo, 10)
	if err != nil {
		t.Fatalf("create billing service: %v", err)
	}

	// First run must persist all three intervals, including the final 35 minutes.
	firstSummary, err := service.Run(ctx, runAt)
	if err != nil {
		t.Fatalf("first billing run: %v", err)
	}

	if firstSummary.IntervalsExamined != 3 {
		t.Errorf("first run examined %d intervals, want 3",
			firstSummary.IntervalsExamined)
	}

	if firstSummary.EntriesCreated != 3 {
		t.Errorf("first run created %d entries, want 3",
			firstSummary.EntriesCreated)
	}

	if firstSummary.EntriesSkipped != 0 {
		t.Errorf("first run skipped %d entries, want 0",
			firstSummary.EntriesSkipped)
	}

	// Second run must not create duplicate ledger entries.
	secondSummary, err := service.Run(ctx, runAt)
	if err != nil {
		t.Fatalf("second billing run: %v", err)
	}

	if secondSummary.EntriesCreated != 0 {
		t.Errorf("second run created %d entries, want 0",
			secondSummary.EntriesCreated)
	}

	if secondSummary.IntervalsExamined != 0 {
		t.Errorf("second run examined %d intervals, want 0",
			secondSummary.IntervalsExamined)
	}

	// Verify the actual persisted ledger entries.
	rows, err := tx.Query(ctx, `
		SELECT period_start, billable_seconds, amount_minor, currency
		FROM billing_ledger_entries
		WHERE tenant_id = $1
			AND usage_session_id = $2
		ORDER BY period_start
	`, tenantID, sessionID)
	if err != nil {
		t.Fatalf("query billing ledger entries: %v", err)
	}
	defer rows.Close()

	type ledgerResult struct {
		periodStart     time.Time
		billableSeconds int64
		amountMinor     int64
		currency        string
	}

	var entries []ledgerResult

	for rows.Next() {
		var entry ledgerResult

		if err := rows.Scan(
			&entry.periodStart,
			&entry.billableSeconds,
			&entry.amountMinor,
			&entry.currency,
		); err != nil {
			t.Fatalf("scan ledger entry: %v", err)
		}

		entries = append(entries, entry)
	}

	if err := rows.Err(); err != nil {
		t.Fatalf("iterate ledger entries: %v", err)
	}

	expectedSeconds := []int64{2400, 3600, 2100}
	expectedAmounts := []int64{1401, 2100, 1226}

	if len(entries) != 3 {
		t.Fatalf("persisted ledger entries = %d, want 3", len(entries))
	}

	for i, entry := range entries {
		if entry.billableSeconds != expectedSeconds[i] {
			t.Errorf("entry %d billable seconds = %d, want %d",
				i, entry.billableSeconds, expectedSeconds[i])
		}

		if entry.amountMinor != expectedAmounts[i] {
			t.Errorf("entry %d amount = %d, want %d",
				i, entry.amountMinor, expectedAmounts[i])
		}

		if entry.currency != "USD" {
			t.Errorf("entry %d currency = %s, want USD",
				i, entry.currency)
		}
	}

	var totalEntries int
	err = tx.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM billing_ledger_entries
		WHERE tenant_id = $1
			AND usage_session_id = $2
	`, tenantID, sessionID).Scan(&totalEntries)
	if err != nil {
		t.Fatalf("count ledger entries: %v", err)
	}

	if totalEntries != 3 {
		t.Errorf("ledger entry count = %d, want 3", totalEntries)
	}
}

func filterBillingIntervalsByTenant(
	intervals []applicationbilling.UsageInterval,
	tenantID string,
) []applicationbilling.UsageInterval {
	var filtered []applicationbilling.UsageInterval

	for _, interval := range intervals {
		if interval.TenantID == tenantID {
			filtered = append(filtered, interval)
		}
	}

	return filtered
}

type tenantScopedBillingRepository struct {
	repository applicationbilling.Repository
	tenantID   string
}

func (r *tenantScopedBillingRepository) ListUnbilledIntervals(
	ctx context.Context,
	runAt time.Time,
	limit int,
) ([]applicationbilling.UsageInterval, error) {
	// Fetch a larger global batch before filtering for this test tenant.
	intervals, err := r.repository.ListUnbilledIntervals(
		ctx,
		runAt,
		10000,
	)
	if err != nil {
		return nil, err
	}

	filtered := filterBillingIntervalsByTenant(intervals, r.tenantID)

	if len(filtered) > limit {
		filtered = filtered[:limit]
	}

	return filtered, nil
}

func (r *tenantScopedBillingRepository) GetPricing(
	ctx context.Context,
	tenantID string,
	effectiveAt time.Time,
) (applicationbilling.Pricing, error) {
	return r.repository.GetPricing(ctx, tenantID, effectiveAt)
}

func (r *tenantScopedBillingRepository) CreateLedgerEntry(
	ctx context.Context,
	entry applicationbilling.LedgerEntry,
) (bool, error) {
	return r.repository.CreateLedgerEntry(ctx, entry)
}
