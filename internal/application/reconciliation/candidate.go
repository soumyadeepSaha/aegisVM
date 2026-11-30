package reconciliation

import (
	"time"

	appruntime "github.com/soumyadeepSaha/aegisVM/internal/application/runtime"
	domainvm "github.com/soumyadeepSaha/aegisVM/internal/domain/vm"
)

// Candidate represents a VM and its last persisted runtime observation.
//
// Runtime is nil when no runtime metadata has been persisted yet.
type Candidate struct {
	VM                *domainvm.VM
	Runtime           *appruntime.RuntimeInstance
	RuntimeLastSeenAt *time.Time
}
