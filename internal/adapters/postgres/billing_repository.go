package postgres

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	applicationbilling "github.com/soumyadeepSaha/aegisVM/internal/application/billing"
)

// billingDB abstracts the database operations required by BillingRepository.
//
// Both pgxpool.Pool and pgx.Tx implement this interface.
// This allows the repository to work with either a normal connection pool
// or a transaction, which is particularly useful for integration tests.
type billingDB interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

// BillingRepository implements the billing persistence contract using PostgreSQL.
type BillingRepository struct {
	db billingDB
}

// NewBillingRepository constructs a PostgreSQL billing repository.
func NewBillingRepository(db billingDB) *BillingRepository {
	return &BillingRepository{db: db}
}

var _ applicationbilling.Repository = (*BillingRepository)(nil)

// ListUnbilledIntervals returns completed UTC-hour intervals for open
// usage sessions that do not yet have a corresponding ledger entry.

func (r *BillingRepository) ListUnbilledIntervals(
	ctx context.Context,
	runAt time.Time,
	limit int,
) ([]applicationbilling.UsageInterval, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("billing interval limit must be positive")
	}

	if runAt.IsZero() {
		return nil, fmt.Errorf("billing run timestamp is required")
	}

	rows, err := r.db.Query(ctx, `
		SELECT
			us.tenant_id,
			us.id,
			us.vm_id,
			bounds.period_start,
			bounds.period_end,
			GREATEST(us.started_at, bounds.period_start),
			LEAST(
				bounds.period_end,
				COALESCE(us.ended_at, bounds.period_end)
			),
			CEIL(EXTRACT(EPOCH FROM (
				LEAST(
					bounds.period_end,
					COALESCE(us.ended_at, bounds.period_end)
				) - GREATEST(us.started_at, bounds.period_start)
			)))::BIGINT,
			us.cpu,
			us.memory_mb,
			(
				us.ended_at IS NOT NULL
				AND periods.period_start_utc =
					date_trunc(
						'hour',
						(us.ended_at - INTERVAL '1 microsecond')
							AT TIME ZONE 'UTC'
					)
			) AS is_final
		FROM usage_sessions us
		CROSS JOIN LATERAL generate_series(
			date_trunc('hour', us.started_at AT TIME ZONE 'UTC'),
			CASE
				WHEN us.ended_at IS NULL THEN
					date_trunc(
						'hour',
						$1::TIMESTAMPTZ AT TIME ZONE 'UTC'
					) - INTERVAL '1 hour'
				ELSE
					date_trunc(
						'hour',
						(us.ended_at - INTERVAL '1 microsecond')
							AT TIME ZONE 'UTC'
					)
			END,
			INTERVAL '1 hour'
		) AS periods(period_start_utc)
		CROSS JOIN LATERAL (
			SELECT
				periods.period_start_utc AT TIME ZONE 'UTC'
					AS period_start,
				(periods.period_start_utc + INTERVAL '1 hour')
					AT TIME ZONE 'UTC'
					AS period_end
		) AS bounds
		WHERE (
			us.ended_at IS NULL
			OR us.ended_at <= $1
		)
		AND NOT EXISTS (
			SELECT 1
			FROM billing_ledger_entries le
			WHERE le.tenant_id = us.tenant_id
				AND le.usage_session_id = us.id
				AND le.period_start = bounds.period_start
		)
		ORDER BY
			us.tenant_id,
			us.id,
			bounds.period_start
		LIMIT $2
	`,
		runAt.UTC(),
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("query unbilled usage intervals: %w", err)
	}
	defer rows.Close()

	var intervals []applicationbilling.UsageInterval

	for rows.Next() {
		var interval applicationbilling.UsageInterval

		if err := rows.Scan(
			&interval.TenantID,
			&interval.UsageSessionID,
			&interval.VMID,
			&interval.PeriodStart,
			&interval.PeriodEnd,
			&interval.BillableStartedAt,
			&interval.BillableEndedAt,
			&interval.BillableSeconds,
			&interval.CPU,
			&interval.MemoryMB,
			&interval.IsFinal,
		); err != nil {
			return nil, fmt.Errorf("scan unbilled usage interval: %w", err)
		}

		intervals = append(intervals, interval)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate unbilled usage intervals: %w", err)
	}

	return intervals, nil
}

// GetPricing returns the latest pricing effective at or before effectiveAt.
func (r *BillingRepository) GetPricing(
	ctx context.Context,
	tenantID string,
	effectiveAt time.Time,
) (applicationbilling.Pricing, error) {
	if tenantID == "" {
		return applicationbilling.Pricing{}, fmt.Errorf("tenant ID is required")
	}

	if effectiveAt.IsZero() {
		return applicationbilling.Pricing{}, fmt.Errorf("pricing effective timestamp is required")
	}

	var pricing applicationbilling.Pricing

	err := r.db.QueryRow(ctx, `
		SELECT
			cpu_rate_minor_per_vcpu_hour,
			memory_rate_minor_per_gib_hour,
			currency
		FROM tenant_pricing
		WHERE tenant_id = $1
			AND effective_from <= $2
		ORDER BY effective_from DESC
		LIMIT 1
	`,
		tenantID,
		effectiveAt.UTC(),
	).Scan(
		&pricing.CPUPerVCPUHourMinor,
		&pricing.MemoryPerGiBHourMinor,
		&pricing.Currency,
	)

	if errors.Is(err, pgx.ErrNoRows) {
		return applicationbilling.Pricing{}, fmt.Errorf(
			"%w: tenant %s at %s",
			applicationbilling.ErrPricingNotFound,
			tenantID,
			effectiveAt.UTC().Format(time.RFC3339),
		)
	}

	if err != nil {
		return applicationbilling.Pricing{}, fmt.Errorf(
			"load effective tenant pricing: %w",
			err,
		)
	}

	return pricing, nil
}

// CreateLedgerEntry inserts an immutable billing entry.
//
// The unique tenant/session/hour constraint makes concurrent and repeated
// billing attempts safe. A conflicting entry is reported as inserted=false.
func (r *BillingRepository) CreateLedgerEntry(
	ctx context.Context,
	entry applicationbilling.LedgerEntry,
) (bool, error) {
	interval := entry.Interval
	pricing := entry.Pricing

	if interval.TenantID == "" || interval.UsageSessionID == "" {
		return false, fmt.Errorf("tenant ID and usage session ID are required")
	}

	if interval.CPU <= 0 || interval.MemoryMB <= 0 {
		return false, fmt.Errorf("CPU and memory must be positive")
	}

	if interval.CPU > math.MaxInt32 {
		return false, fmt.Errorf("CPU exceeds PostgreSQL INTEGER range")
	}

	if interval.BillableSeconds < 1 || interval.BillableSeconds > 3600 {
		return false, fmt.Errorf("billable seconds must be between 1 and 3600")
	}

	if entry.CPUAmountMinor < 0 ||
		entry.MemoryAmountMinor < 0 ||
		entry.AmountMinor < 0 {
		return false, fmt.Errorf("billing amounts cannot be negative")
	}

	if entry.CPUAmountMinor > math.MaxInt64-entry.MemoryAmountMinor ||
		entry.CPUAmountMinor+entry.MemoryAmountMinor != entry.AmountMinor {
		return false, fmt.Errorf("billing amount components do not match total")
	}

	var id string

	err := r.db.QueryRow(ctx, `
		INSERT INTO billing_ledger_entries (
			tenant_id,
			usage_session_id,
			period_start,
			period_end,
			billable_started_at,
			billable_ended_at,
			billable_seconds,
			cpu,
			memory_mb,
			cpu_rate_minor_per_vcpu_hour,
			memory_rate_minor_per_gib_hour,
			currency,
			cpu_amount_minor,
			memory_amount_minor
		)
		VALUES (
			$1, $2, $3, $4, $5, $6, $7,
			$8, $9, $10, $11, $12, $13, $14
		)
		ON CONFLICT (tenant_id, usage_session_id, period_start)
		DO NOTHING
		RETURNING id
	`,
		interval.TenantID,
		interval.UsageSessionID,
		interval.PeriodStart.UTC(),
		interval.PeriodEnd.UTC(),
		interval.BillableStartedAt.UTC(),
		interval.BillableEndedAt.UTC(),
		int32(interval.BillableSeconds),
		int32(interval.CPU),
		interval.MemoryMB,
		pricing.CPUPerVCPUHourMinor,
		pricing.MemoryPerGiBHourMinor,
		pricing.Currency,
		entry.CPUAmountMinor,
		entry.MemoryAmountMinor,
	).Scan(&id)

	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("insert billing ledger entry: %w", err)
	}

	return true, nil
}
