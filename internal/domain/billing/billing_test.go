package billing

import (
	"errors"
	"math"
	"testing"
)

func TestCalculateChargeFullHour(t *testing.T) {
	usage := Usage{
		CPU:             2,
		MemoryMB:        2048,
		BillableSeconds: 3600,
	}

	pricing := Pricing{
		CPUPerVCPUHourMinor:   100,
		MemoryPerGiBHourMinor: 50,
		Currency:              "INR",
	}

	got, err := CalculateCharge(usage, pricing)
	if err != nil {
		t.Fatalf("CalculateCharge() error = %v", err)
	}

	if got.CPUAmountMinor != 200 {
		t.Errorf("CPU amount = %d, want 200", got.CPUAmountMinor)
	}

	if got.MemoryAmountMinor != 100 {
		t.Errorf("memory amount = %d, want 100", got.MemoryAmountMinor)
	}

	if got.AmountMinor != 300 {
		t.Errorf("total amount = %d, want 300", got.AmountMinor)
	}

	if got.Currency != "INR" {
		t.Errorf("currency = %s, want INR", got.Currency)
	}
}

func TestCalculateChargeHalfHour(t *testing.T) {
	usage := Usage{
		CPU:             2,
		MemoryMB:        2048,
		BillableSeconds: 1800,
	}

	pricing := Pricing{
		CPUPerVCPUHourMinor:   100,
		MemoryPerGiBHourMinor: 50,
		Currency:              "USD",
	}

	got, err := CalculateCharge(usage, pricing)
	if err != nil {
		t.Fatalf("CalculateCharge() error = %v", err)
	}

	if got.CPUAmountMinor != 100 {
		t.Errorf("CPU amount = %d, want 100", got.CPUAmountMinor)
	}

	if got.MemoryAmountMinor != 50 {
		t.Errorf("memory amount = %d, want 50", got.MemoryAmountMinor)
	}

	if got.AmountMinor != 150 {
		t.Errorf("total amount = %d, want 150", got.AmountMinor)
	}
}

func TestCalculateChargeRoundsUpFractionalMinorUnits(t *testing.T) {
	usage := Usage{
		CPU:             2,
		MemoryMB:        1024,
		BillableSeconds: 1800,
	}

	pricing := Pricing{
		CPUPerVCPUHourMinor:   101,
		MemoryPerGiBHourMinor: 203,
		Currency:              "INR",
	}

	got, err := CalculateCharge(usage, pricing)
	if err != nil {
		t.Fatalf("CalculateCharge() error = %v", err)
	}

	// CPU: 2 * 101 * 1800 / 3600 = 101.
	if got.CPUAmountMinor != 101 {
		t.Errorf("CPU amount = %d, want 101", got.CPUAmountMinor)
	}

	// Memory: 1024 * 203 * 1800 / (1024 * 3600) = 101.5.
	// The fractional minor unit rounds upward to 102.
	if got.MemoryAmountMinor != 102 {
		t.Errorf("memory amount = %d, want 102", got.MemoryAmountMinor)
	}

	if got.AmountMinor != 203 {
		t.Errorf("total amount = %d, want 203", got.AmountMinor)
	}
}

func TestCalculateChargeMinimumOneSecond(t *testing.T) {
	usage := Usage{
		CPU:             1,
		MemoryMB:        1,
		BillableSeconds: 1,
	}

	pricing := Pricing{
		CPUPerVCPUHourMinor:   1,
		MemoryPerGiBHourMinor: 1,
		Currency:              "INR",
	}

	got, err := CalculateCharge(usage, pricing)
	if err != nil {
		t.Fatalf("CalculateCharge() error = %v", err)
	}

	// Both resource components round up independently.
	if got.CPUAmountMinor != 1 {
		t.Errorf("CPU amount = %d, want 1", got.CPUAmountMinor)
	}

	if got.MemoryAmountMinor != 1 {
		t.Errorf("memory amount = %d, want 1", got.MemoryAmountMinor)
	}

	if got.AmountMinor != 2 {
		t.Errorf("total amount = %d, want 2", got.AmountMinor)
	}
}

func TestCalculateChargeZeroRates(t *testing.T) {
	usage := Usage{
		CPU:             4,
		MemoryMB:        8192,
		BillableSeconds: 3600,
	}

	pricing := Pricing{
		CPUPerVCPUHourMinor:   0,
		MemoryPerGiBHourMinor: 0,
		Currency:              "INR",
	}

	got, err := CalculateCharge(usage, pricing)
	if err != nil {
		t.Fatalf("CalculateCharge() error = %v", err)
	}

	if got.AmountMinor != 0 {
		t.Errorf("amount = %d, want 0", got.AmountMinor)
	}
}

func TestCalculateChargeRejectsInvalidInput(t *testing.T) {
	tests := []struct {
		name    string
		usage   Usage
		pricing Pricing
		wantErr error
	}{
		{
			name: "zero CPU",
			usage: Usage{
				CPU: 0, MemoryMB: 1024, BillableSeconds: 3600,
			},
			pricing: Pricing{Currency: "INR"},
			wantErr: ErrInvalidCPU,
		},
		{
			name: "negative CPU",
			usage: Usage{
				CPU: -1, MemoryMB: 1024, BillableSeconds: 3600,
			},
			pricing: Pricing{Currency: "INR"},
			wantErr: ErrInvalidCPU,
		},
		{
			name: "zero memory",
			usage: Usage{
				CPU: 1, MemoryMB: 0, BillableSeconds: 3600,
			},
			pricing: Pricing{Currency: "INR"},
			wantErr: ErrInvalidMemory,
		},
		{
			name: "zero duration",
			usage: Usage{
				CPU: 1, MemoryMB: 1024, BillableSeconds: 0,
			},
			pricing: Pricing{Currency: "INR"},
			wantErr: ErrInvalidBillableSeconds,
		},
		{
			name: "duration exceeds hour",
			usage: Usage{
				CPU: 1, MemoryMB: 1024, BillableSeconds: 3601,
			},
			pricing: Pricing{Currency: "INR"},
			wantErr: ErrInvalidBillableSeconds,
		},
		{
			name: "negative CPU rate",
			usage: Usage{
				CPU: 1, MemoryMB: 1024, BillableSeconds: 3600,
			},
			pricing: Pricing{
				CPUPerVCPUHourMinor: -1,
				Currency:            "INR",
			},
			wantErr: ErrInvalidRate,
		},
		{
			name: "negative memory rate",
			usage: Usage{
				CPU: 1, MemoryMB: 1024, BillableSeconds: 3600,
			},
			pricing: Pricing{
				MemoryPerGiBHourMinor: -1,
				Currency:              "INR",
			},
			wantErr: ErrInvalidRate,
		},
		{
			name: "lowercase currency",
			usage: Usage{
				CPU: 1, MemoryMB: 1024, BillableSeconds: 3600,
			},
			pricing: Pricing{Currency: "inr"},
			wantErr: ErrInvalidCurrency,
		},
		{
			name: "invalid currency length",
			usage: Usage{
				CPU: 1, MemoryMB: 1024, BillableSeconds: 3600,
			},
			pricing: Pricing{Currency: "IN"},
			wantErr: ErrInvalidCurrency,
		},
		{
			name: "currency contains digit",
			usage: Usage{
				CPU: 1, MemoryMB: 1024, BillableSeconds: 3600,
			},
			pricing: Pricing{Currency: "IN1"},
			wantErr: ErrInvalidCurrency,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := CalculateCharge(tt.usage, tt.pricing)

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestCalculateChargeDetectsOverflow(t *testing.T) {
	usage := Usage{
		CPU:             math.MaxInt64,
		MemoryMB:        1,
		BillableSeconds: 3600,
	}

	pricing := Pricing{
		CPUPerVCPUHourMinor: math.MaxInt64,
		Currency:            "INR",
	}

	_, err := CalculateCharge(usage, pricing)

	if !errors.Is(err, ErrAmountOverflow) {
		t.Fatalf("error = %v, want %v", err, ErrAmountOverflow)
	}
}
