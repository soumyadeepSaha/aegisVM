package provisioning

import "errors"

var ErrUsageSessionCommitOutcomeUnknown = errors.New(
	"VM running and usage session commit outcome is unknown",
)
