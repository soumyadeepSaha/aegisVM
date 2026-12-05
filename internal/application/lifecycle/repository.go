package lifecycle

import (
	"context"
	"time"

	appruntime "github.com/soumyadeepSaha/aegisVM/internal/application/runtime"
	domainvm "github.com/soumyadeepSaha/aegisVM/internal/domain/vm"
)

type Repository interface {
	GetByOperation(
		ctx context.Context,
		tenantID string,
		operationID string,
	) (*domainvm.VM, error)

	UpsertRuntimeInstance(
		ctx context.Context,
		instance *appruntime.RuntimeInstance,
	) error

	UpdateStateAndCloseUsageSession(
		ctx context.Context,
		machine *domainvm.VM,
		expectedVersion int64,
		operationID string,
		endedAt time.Time,
	) error
}
