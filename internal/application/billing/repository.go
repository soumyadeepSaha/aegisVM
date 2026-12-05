package billing

import (
	"context"
	"time"
)

// UsageInterval represents the billable portion of one UTC-hour period.
type UsageInterval struct {
	TenantID          string
	UsageSessionID    string
	VMID              string
	PeriodStart       time.Time
	PeriodEnd         time.Time
	BillableStartedAt time.Time
	BillableEndedAt   time.Time
	BillableSeconds   int64
	CPU               int64
	MemoryMB          int64
	IsFinal           bool
}

// Pricing contains the rates effective at the beginning of an interval.
type Pricing struct {
	CPUPerVCPUHourMinor   int64
	MemoryPerGiBHourMinor int64
	Currency              string
}

// LedgerEntry contains the immutable billing data to persist.
type LedgerEntry struct {
	Interval          UsageInterval
	Pricing           Pricing
	CPUAmountMinor    int64
	MemoryAmountMinor int64
	AmountMinor       int64
}

// Repository defines the persistence operations required by billing.
type Repository interface {
	// ListUnbilledIntervals returns unbilled completed hourly intervals
	// and eligible final intervals for closed usage sessions.
	ListUnbilledIntervals(
		ctx context.Context,
		runAt time.Time,
		limit int,
	) ([]UsageInterval, error)

	// GetPricing returns the latest pricing effective at or before
	// the supplied UTC-hour boundary.
	GetPricing(
		ctx context.Context,
		tenantID string,
		effectiveAt time.Time,
	) (Pricing, error)

	// CreateLedgerEntry inserts an immutable billing entry.
	// inserted is false when another billing run already inserted it.
	CreateLedgerEntry(
		ctx context.Context,
		entry LedgerEntry,
	) (inserted bool, err error)
}
