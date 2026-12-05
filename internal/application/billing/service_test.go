package billing

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeBillingRepository struct {
	batches       [][]UsageInterval
	listCalls     int
	runAt         time.Time
	listErr       error
	pricing       Pricing
	pricingErr    error
	pricingCalls  int
	pricingTenant string
	pricingAt     time.Time
	entries       []LedgerEntry
	insertResults []bool
	createErr     error
}

func (f *fakeBillingRepository) ListUnbilledIntervals(
	ctx context.Context,
	runAt time.Time,
	limit int,
) ([]UsageInterval, error) {
	f.listCalls++
	f.runAt = runAt

	if f.listErr != nil {
		return nil, f.listErr
	}

	if f.listCalls > len(f.batches) {
		return nil, nil
	}

	batch := f.batches[f.listCalls-1]
	if len(batch) > limit {
		return batch[:limit], nil
	}

	return batch, nil
}

func (f *fakeBillingRepository) GetPricing(
	ctx context.Context,
	tenantID string,
	effectiveAt time.Time,
) (Pricing, error) {
	f.pricingCalls++
	f.pricingTenant = tenantID
	f.pricingAt = effectiveAt

	if f.pricingErr != nil {
		return Pricing{}, f.pricingErr
	}

	return f.pricing, nil
}

func (f *fakeBillingRepository) CreateLedgerEntry(
	ctx context.Context,
	entry LedgerEntry,
) (bool, error) {
	if f.createErr != nil {
		return false, f.createErr
	}

	f.entries = append(f.entries, entry)

	index := len(f.entries) - 1
	if index < len(f.insertResults) {
		return f.insertResults[index], nil
	}

	return true, nil
}

func validUsageInterval() UsageInterval {
	start := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)

	return UsageInterval{
		TenantID:          "tenant-1",
		UsageSessionID:    "session-1",
		VMID:              "vm-1",
		PeriodStart:       start,
		PeriodEnd:         end,
		BillableStartedAt: start.Add(20 * time.Minute),
		BillableEndedAt:   end,
		BillableSeconds:   2400,
		CPU:               2,
		MemoryMB:          1024,
	}
}

func validPricing() Pricing {
	return Pricing{
		CPUPerVCPUHourMinor:   1000,
		MemoryPerGiBHourMinor: 100,
		Currency:              "USD",
	}
}

func TestServiceRunCreatesLedgerEntry(t *testing.T) {
	interval := validUsageInterval()

	repo := &fakeBillingRepository{
		batches: [][]UsageInterval{
			{interval},
		},
		pricing: validPricing(),
	}

	service, err := NewService(repo, 10)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}

	runAt := time.Date(2026, 12, 1, 11, 45, 0, 0, time.UTC)

	summary, err := service.Run(context.Background(), runAt)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	if summary.IntervalsExamined != 1 {
		t.Errorf("IntervalsExamined = %d, want 1", summary.IntervalsExamined)
	}

	if summary.EntriesCreated != 1 {
		t.Errorf("EntriesCreated = %d, want 1", summary.EntriesCreated)
	}

	if summary.EntriesSkipped != 0 {
		t.Errorf("EntriesSkipped = %d, want 0", summary.EntriesSkipped)
	}

	if !repo.runAt.Equal(runAt.UTC()) {
		t.Errorf("repository runAt = %v, want %v", repo.runAt, runAt.UTC())
	}

	if repo.pricingCalls != 1 {
		t.Errorf("pricingCalls = %d, want 1", repo.pricingCalls)
	}

	if repo.pricingTenant != interval.TenantID {
		t.Errorf("pricing tenant = %q, want %q", repo.pricingTenant, interval.TenantID)
	}

	if !repo.pricingAt.Equal(interval.PeriodStart) {
		t.Errorf("pricing effectiveAt = %v, want %v", repo.pricingAt, interval.PeriodStart)
	}

	if len(repo.entries) != 1 {
		t.Fatalf("ledger entries = %d, want 1", len(repo.entries))
	}

	entry := repo.entries[0]

	if entry.CPUAmountMinor != 1334 {
		t.Errorf("CPU amount = %d, want 1334", entry.CPUAmountMinor)
	}

	if entry.MemoryAmountMinor != 67 {
		t.Errorf("memory amount = %d, want 67", entry.MemoryAmountMinor)
	}

	if entry.AmountMinor != 1401 {
		t.Errorf("total amount = %d, want 1401", entry.AmountMinor)
	}
}

func TestServiceRunProcessesMultipleBatches(t *testing.T) {
	first := validUsageInterval()
	second := validUsageInterval()
	second.UsageSessionID = "session-2"
	second.VMID = "vm-2"

	repo := &fakeBillingRepository{
		batches: [][]UsageInterval{
			{first},
			{second},
		},
		pricing: validPricing(),
	}

	service, err := NewService(repo, 1)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}

	runAt := time.Date(2026, 12, 1, 12, 30, 0, 0, time.UTC)

	summary, err := service.Run(context.Background(), runAt)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	if summary.IntervalsExamined != 2 {
		t.Errorf("IntervalsExamined = %d, want 2", summary.IntervalsExamined)
	}

	if summary.EntriesCreated != 2 {
		t.Errorf("EntriesCreated = %d, want 2", summary.EntriesCreated)
	}

	if repo.listCalls != 3 {
		t.Errorf("listCalls = %d, want 3", repo.listCalls)
	}
}

func TestServiceRunSkipsDuplicateLedgerEntry(t *testing.T) {
	repo := &fakeBillingRepository{
		batches: [][]UsageInterval{
			{validUsageInterval()},
		},
		pricing:       validPricing(),
		insertResults: []bool{false},
	}

	service, err := NewService(repo, 10)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}

	runAt := time.Date(2026, 12, 1, 11, 30, 0, 0, time.UTC)

	summary, err := service.Run(context.Background(), runAt)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	if summary.EntriesCreated != 0 {
		t.Errorf("EntriesCreated = %d, want 0", summary.EntriesCreated)
	}

	if summary.EntriesSkipped != 1 {
		t.Errorf("EntriesSkipped = %d, want 1", summary.EntriesSkipped)
	}
}

func TestServiceRunBillsFinalPartialHour(t *testing.T) {
	start := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	end := start.Add(35 * time.Minute)

	interval := UsageInterval{
		TenantID:          "tenant-1",
		UsageSessionID:    "session-final",
		VMID:              "vm-1",
		PeriodStart:       start,
		PeriodEnd:         start.Add(time.Hour),
		BillableStartedAt: start,
		BillableEndedAt:   end,
		BillableSeconds:   2100,
		CPU:               2,
		MemoryMB:          1024,
		IsFinal:           true,
	}

	repo := &fakeBillingRepository{
		batches: [][]UsageInterval{
			{interval},
		},
		pricing: validPricing(),
	}

	service, err := NewService(repo, 10)
	if err != nil {
		t.Fatal(err)
	}

	summary, err := service.Run(context.Background(), end)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	if summary.EntriesCreated != 1 {
		t.Errorf("EntriesCreated = %d, want 1", summary.EntriesCreated)
	}

	if len(repo.entries) != 1 {
		t.Fatalf("ledger entries = %d, want 1", len(repo.entries))
	}

	if repo.entries[0].Interval.BillableSeconds != 2100 {
		t.Errorf(
			"billable seconds = %d, want 2100",
			repo.entries[0].Interval.BillableSeconds,
		)
	}

	if !repo.entries[0].Interval.IsFinal {
		t.Error("expected final interval to be marked IsFinal")
	}
}

func TestServiceRunRejectsInvalidInterval(t *testing.T) {
	interval := validUsageInterval()
	interval.BillableSeconds = 100

	repo := &fakeBillingRepository{
		batches: [][]UsageInterval{
			{interval},
		},
		pricing: validPricing(),
	}

	service, err := NewService(repo, 10)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}

	runAt := time.Date(2026, 12, 1, 11, 30, 0, 0, time.UTC)

	_, err = service.Run(context.Background(), runAt)
	if err == nil {
		t.Fatal("Run() expected an invalid interval error")
	}

	if repo.pricingCalls != 0 {
		t.Errorf("pricingCalls = %d, want 0", repo.pricingCalls)
	}

	if len(repo.entries) != 0 {
		t.Errorf("ledger entries = %d, want 0", len(repo.entries))
	}
}

func TestServiceRunPropagatesRepositoryErrors(t *testing.T) {
	repositoryErr := errors.New("database unavailable")

	repo := &fakeBillingRepository{
		listErr: repositoryErr,
	}

	service, err := NewService(repo, 10)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}

	runAt := time.Date(2026, 12, 1, 11, 30, 0, 0, time.UTC)

	_, err = service.Run(context.Background(), runAt)

	if !errors.Is(err, repositoryErr) {
		t.Errorf("Run() error = %v, want wrapped repository error", err)
	}
}

func TestServiceRunRejectsZeroRunTime(t *testing.T) {
	repo := &fakeBillingRepository{}

	service, err := NewService(repo, 10)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}

	_, err = service.Run(context.Background(), time.Time{})

	if !errors.Is(err, ErrInvalidRunTime) {
		t.Errorf("Run() error = %v, want %v", err, ErrInvalidRunTime)
	}

	if repo.listCalls != 0 {
		t.Errorf("listCalls = %d, want 0", repo.listCalls)
	}
}
