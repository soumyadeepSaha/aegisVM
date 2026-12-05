package billing

import (
	"context"
	"errors"
	"fmt"
	"time"

	domainbilling "github.com/soumyadeepSaha/aegisVM/internal/domain/billing"
)

var (
	ErrInvalidBatchSize = errors.New("billing batch size must be positive")
	ErrInvalidRunTime   = errors.New("billing run time is required")
	ErrPricingNotFound  = errors.New("no pricing exists for billing interval")
)

const defaultBatchSize = 100

// Summary describes the outcome of one billing run.
type Summary struct {
	IntervalsExamined int
	EntriesCreated    int
	EntriesSkipped    int
}

// Service processes completed hourly usage intervals.
type Service struct {
	repository Repository
	batchSize  int
}

// NewService constructs a billing service.
func NewService(repository Repository, batchSize int) (*Service, error) {
	if repository == nil {
		return nil, errors.New("billing repository is required")
	}

	if batchSize <= 0 {
		batchSize = defaultBatchSize
	}

	return &Service{
		repository: repository,
		batchSize:  batchSize,
	}, nil
}

// Run processes completed hourly intervals and eligible final intervals.
//
// Open usage sessions are billed only through completed UTC hours.
// Closed usage sessions also include their final partial hour.
func (s *Service) Run(
	ctx context.Context,
	runAt time.Time,
) (Summary, error) {
	var summary Summary

	if runAt.IsZero() {
		return summary, ErrInvalidRunTime
	}

	runAt = runAt.UTC()

	for {
		if err := ctx.Err(); err != nil {
			return summary, err
		}

		intervals, err := s.repository.ListUnbilledIntervals(
			ctx,
			runAt,
			s.batchSize,
		)
		if err != nil {
			return summary, fmt.Errorf("list unbilled intervals: %w", err)
		}

		if len(intervals) == 0 {
			return summary, nil
		}

		for _, interval := range intervals {
			if err := ctx.Err(); err != nil {
				return summary, err
			}

			summary.IntervalsExamined++

			if err := validateInterval(interval, runAt); err != nil {
				return summary, fmt.Errorf(
					"validate usage interval for session %s: %w",
					interval.UsageSessionID,
					err,
				)
			}

			pricing, err := s.repository.GetPricing(
				ctx,
				interval.TenantID,
				interval.PeriodStart,
			)
			if err != nil {
				return summary, fmt.Errorf(
					"load pricing for tenant %s at %s: %w",
					interval.TenantID,
					interval.PeriodStart.Format(time.RFC3339),
					err,
				)
			}

			charge, err := domainbilling.CalculateCharge(
				domainbilling.Usage{
					CPU:             interval.CPU,
					MemoryMB:        interval.MemoryMB,
					BillableSeconds: interval.BillableSeconds,
				},
				domainbilling.Pricing{
					CPUPerVCPUHourMinor:   pricing.CPUPerVCPUHourMinor,
					MemoryPerGiBHourMinor: pricing.MemoryPerGiBHourMinor,
					Currency:              pricing.Currency,
				},
			)
			if err != nil {
				return summary, fmt.Errorf(
					"calculate charge for session %s: %w",
					interval.UsageSessionID,
					err,
				)
			}

			inserted, err := s.repository.CreateLedgerEntry(
				ctx,
				LedgerEntry{
					Interval:          interval,
					Pricing:           pricing,
					CPUAmountMinor:    charge.CPUAmountMinor,
					MemoryAmountMinor: charge.MemoryAmountMinor,
					AmountMinor:       charge.AmountMinor,
				},
			)
			if err != nil {
				return summary, fmt.Errorf(
					"persist billing entry for session %s: %w",
					interval.UsageSessionID,
					err,
				)
			}

			if inserted {
				summary.EntriesCreated++
			} else {
				summary.EntriesSkipped++
			}
		}
	}
}

// validateInterval protects the billing service from invalid repository data.
func validateInterval(
	interval UsageInterval,
	runAt time.Time,
) error {
	if interval.TenantID == "" ||
		interval.UsageSessionID == "" ||
		interval.VMID == "" {
		return errors.New("tenant, usage session, and VM IDs are required")
	}

	if interval.CPU <= 0 || interval.MemoryMB <= 0 {
		return errors.New("CPU and memory must be positive")
	}

	start := interval.PeriodStart.UTC()
	end := interval.PeriodEnd.UTC()

	if !start.Equal(interval.PeriodStart) ||
		start.Minute() != 0 ||
		start.Second() != 0 ||
		start.Nanosecond() != 0 {
		return errors.New("period start must be aligned to a UTC hour")
	}

	if !end.Equal(start.Add(time.Hour)) {
		return errors.New("billing period must be exactly one hour")
	}

	runAt = runAt.UTC()
	completedThrough := runAt.Truncate(time.Hour)

	if interval.IsFinal {
		// A final interval can extend beyond the last completed hour,
		// but its actual billable end must not be in the future.
		if interval.BillableEndedAt.After(runAt) {
			return errors.New("final interval has not ended yet")
		}
	} else if end.After(completedThrough) {
		return errors.New("billing period has not fully elapsed")
	}

	billableStart := interval.BillableStartedAt.UTC()
	billableEnd := interval.BillableEndedAt.UTC()

	if billableStart.Before(start) ||
		!billableEnd.After(billableStart) ||
		billableEnd.After(end) {
		return errors.New("invalid billable time window")
	}

	expectedSeconds := int64(
		(billableEnd.Sub(billableStart) + time.Second - 1) / time.Second,
	)

	if interval.BillableSeconds != expectedSeconds ||
		interval.BillableSeconds < 1 ||
		interval.BillableSeconds > 3600 {
		return errors.New("billable seconds do not match billable time window")
	}

	return nil
}
