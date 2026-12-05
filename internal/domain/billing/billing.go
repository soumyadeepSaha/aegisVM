package billing

import (
	"errors"
	"math/big"
	"strings"
)

var (
	ErrInvalidCPU             = errors.New("CPU must be greater than zero")
	ErrInvalidMemory          = errors.New("memory must be greater than zero")
	ErrInvalidBillableSeconds = errors.New("billable seconds must be between 1 and 3600")
	ErrInvalidRate            = errors.New("billing rates cannot be negative")
	ErrInvalidCurrency        = errors.New("currency must be a three-letter uppercase code")
	ErrAmountOverflow         = errors.New("billing amount exceeds supported integer range")
)

// Usage represents the resources consumed during one billing interval.
type Usage struct {
	CPU             int64
	MemoryMB        int64
	BillableSeconds int64
}

// Pricing contains the hourly prices for VM resources.
//
// CPU rate is expressed per vCPU-hour.
// Memory rate is expressed per GiB-hour.
// All rates are integer minor currency units.
type Pricing struct {
	CPUPerVCPUHourMinor   int64
	MemoryPerGiBHourMinor int64
	Currency              string
}

// Charge represents the calculated cost of one usage interval.
type Charge struct {
	CPUAmountMinor    int64
	MemoryAmountMinor int64
	AmountMinor       int64
	Currency          string
}

// CalculateCharge calculates the cost of a usage interval.
//
// Calculations use exact integer arithmetic.
// Each resource component is rounded up independently
// to the nearest minor currency unit.
//
// Memory is measured in MiB, with 1024 MiB = 1 GiB.
func CalculateCharge(usage Usage, pricing Pricing) (Charge, error) {
	if usage.CPU <= 0 {
		return Charge{}, ErrInvalidCPU
	}

	if usage.MemoryMB <= 0 {
		return Charge{}, ErrInvalidMemory
	}

	if usage.BillableSeconds < 1 || usage.BillableSeconds > 3600 {
		return Charge{}, ErrInvalidBillableSeconds
	}

	if pricing.CPUPerVCPUHourMinor < 0 ||
		pricing.MemoryPerGiBHourMinor < 0 {
		return Charge{}, ErrInvalidRate
	}

	if !validCurrency(pricing.Currency) {
		return Charge{}, ErrInvalidCurrency
	}

	cpuAmount, err := calculateRoundedAmount(
		usage.CPU,
		pricing.CPUPerVCPUHourMinor,
		usage.BillableSeconds,
		3600,
	)
	if err != nil {
		return Charge{}, err
	}

	memoryAmount, err := calculateRoundedAmount(
		usage.MemoryMB,
		pricing.MemoryPerGiBHourMinor,
		usage.BillableSeconds,
		1024*3600,
	)
	if err != nil {
		return Charge{}, err
	}

	total := new(big.Int).Add(
		big.NewInt(cpuAmount),
		big.NewInt(memoryAmount),
	)

	if !total.IsInt64() {
		return Charge{}, ErrAmountOverflow
	}

	return Charge{
		CPUAmountMinor:    cpuAmount,
		MemoryAmountMinor: memoryAmount,
		AmountMinor:       total.Int64(),
		Currency:          pricing.Currency,
	}, nil
}

// calculateRoundedAmount calculates:
//
//	ceil(quantity * hourlyRate * seconds / denominator)
//
// big.Int prevents intermediate integer overflow.
func calculateRoundedAmount(
	quantity int64,
	hourlyRate int64,
	seconds int64,
	denominator int64,
) (int64, error) {
	numerator := new(big.Int).Mul(
		big.NewInt(quantity),
		big.NewInt(hourlyRate),
	)

	numerator.Mul(
		numerator,
		big.NewInt(seconds),
	)

	divisor := big.NewInt(denominator)

	quotient := new(big.Int)
	remainder := new(big.Int)

	quotient.QuoRem(numerator, divisor, remainder)

	// Round upward if any fractional minor unit remains.
	if remainder.Sign() > 0 {
		quotient.Add(quotient, big.NewInt(1))
	}

	if !quotient.IsInt64() {
		return 0, ErrAmountOverflow
	}

	return quotient.Int64(), nil
}

func validCurrency(currency string) bool {
	if len(currency) != 3 || currency != strings.ToUpper(currency) {
		return false
	}

	for _, character := range currency {
		if character < 'A' || character > 'Z' {
			return false
		}
	}

	return true
}
