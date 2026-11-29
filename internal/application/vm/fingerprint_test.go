package vm

import "testing"

func TestRequestFingerprintDeterministic(t *testing.T) {
	input := CreateVMInput{
		ID:       "vm-001",
		TenantID: "tenant-001",
		CPU:      2,
		MemoryMB: 4096,
	}

	first, err := RequestFingerprint(input)
	if err != nil {
		t.Fatal(err)
	}

	second, err := RequestFingerprint(input)
	if err != nil {
		t.Fatal(err)
	}

	if first != second {
		t.Errorf("identical requests produced different fingerprints")
	}

	if len(first) != 64 {
		t.Errorf("expected 64 hexadecimal characters, got %d", len(first))
	}
}

func TestRequestFingerprintChangesWhenInputChanges(t *testing.T) {
	original := CreateVMInput{
		ID:       "vm-001",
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
		t.Error("different requests produced the same fingerprint")
	}
}

func TestRequestFingerprintChangesForDifferentTenants(t *testing.T) {
	firstInput := CreateVMInput{
		ID:       "vm-001",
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
		t.Error("different tenants produced the same fingerprint")
	}
}
