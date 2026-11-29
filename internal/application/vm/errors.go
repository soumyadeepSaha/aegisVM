package vm

import "errors"

var ErrCommitOutcomeUnknown = errors.New(
	"VM creation commit outcome is unknown; retry using the same idempotency key",
)
