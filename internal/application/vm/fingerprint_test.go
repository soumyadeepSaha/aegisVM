package vm

import "testing"

func TestRequestFingerprintDeterministic(t *testing.T) {
	input := CreateVMInput{
		TenantID: "tenant-001",
		CPU:      2,
		MemoryMB: 4096,
	}

	first, err := RequestFingerprint(input)
	if err != nil {
		t.Fatalf("generate first fingerprint: %v", err)
	}

	second, err := RequestFingerprint(input)
	if err != nil {
		t.Fatalf("generate second fingerprint: %v", err)
	}

	if first != second {
		t.Fatal("identical requests should produce identical fingerprints")
	}

	if len(first) != 64 {
		t.Fatalf("expected 64-character SHA-256 hash, got %d", len(first))
	}
}

func TestRequestFingerprintChangesWhenConfigurationChanges(t *testing.T) {
	original := CreateVMInput{
		TenantID: "tenant-001",
		CPU:      2,
		MemoryMB: 4096,
	}

	modified := original
	modified.CPU = 4

	first, err := RequestFingerprint(original)
	if err != nil {
		t.Fatal(err)
	}

	second, err := RequestFingerprint(modified)
	if err != nil {
		t.Fatal(err)
	}

	if first == second {
		t.Error("different CPU configurations should produce different fingerprints")
	}
}

func TestRequestFingerprintIncludesTenantID(t *testing.T) {
	firstInput := CreateVMInput{
		TenantID: "tenant-001",
		CPU:      2,
		MemoryMB: 4096,
	}

	secondInput := firstInput
	secondInput.TenantID = "tenant-002"

	first, err := RequestFingerprint(firstInput)
	if err != nil {
		t.Fatal(err)
	}

	second, err := RequestFingerprint(secondInput)
	if err != nil {
		t.Fatal(err)
	}

	if first == second {
		t.Error("different tenants should produce different fingerprints")
	}
}

func TestRequestFingerprintIgnoresIdempotencyKey(t *testing.T) {
	firstInput := CreateVMInput{
		TenantID:       "tenant-001",
		CPU:            2,
		MemoryMB:       4096,
		IdempotencyKey: "request-001",
	}

	secondInput := firstInput
	secondInput.IdempotencyKey = "request-002"

	first, err := RequestFingerprint(firstInput)
	if err != nil {
		t.Fatal(err)
	}

	second, err := RequestFingerprint(secondInput)
	if err != nil {
		t.Fatal(err)
	}

	if first != second {
		t.Error("idempotency key should not be part of the request fingerprint")
	}
}
