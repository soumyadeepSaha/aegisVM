package vm

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// fingerprintPayload represents the meaningful
// configuration of a VM creation request.
type fingerprintPayload struct {
	ID       string `json:"id"`
	TenantID string `json:"tenant_id"`
	CPU      int    `json:"cpu"`
	MemoryMB int    `json:"memory_mb"`
}

// RequestFingerprint generates a deterministic SHA-256
// fingerprint for a VM creation request.
func RequestFingerprint(input CreateVMInput) (string, error) {
	payload := fingerprintPayload{
		ID:       input.ID,
		TenantID: input.TenantID,
		CPU:      input.CPU,
		MemoryMB: input.MemoryMB,
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	hash := sha256.Sum256(data)

	return hex.EncodeToString(hash[:]), nil
}
