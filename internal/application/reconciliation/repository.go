package reconciliation

import "context"

// Repository provides read-only access to VMs eligible for reconciliation.
type Repository interface {
	// ListCandidates returns VMs without pending or running operations.
	//
	// afterVMID provides keyset pagination.
	// Pass an empty string to start a new scan.
	ListCandidates(
		ctx context.Context,
		afterVMID string,
		limit int,
	) ([]Candidate, error)
}
