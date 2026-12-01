package nodebase

import (
	"context"

	nodestore "github.com/dracory/nodestore"
)

// TimerServiceProvider is the optional host capability exposed by runners
// with durable timer support. It is intentionally separate from NodeHost so
// existing hosts and test doubles remain source-compatible; nodes type-assert
// this narrow seam and keep their in-memory behavior when it is absent.
type TimerServiceProvider interface {
	TimerService() TimerService
}

// TimerService is the executor-facing durable timer seam. Nodes describe
// logical timers; the host owns persistence, claiming, due scanning, restart
// recovery, and write-set atomicity. The execute context is significant: when
// it belongs to a processing slice, schedule/cancel calls participate in that
// slice's durable write-set where the host supports transactional writes.
type TimerService interface {
	// PutTimer creates or replaces one logical timer. Replacing the same
	// workflow/node/key coalesces pending state to the newest row.
	PutTimer(ctx context.Context, timer *nodestore.RunTimer) error

	// CancelTimers removes pending timer rows in the selected scope. Empty
	// group/key are wildcards; materialized rows are already ordinary inbox
	// work and are not cancelled.
	CancelTimers(ctx context.Context, workflowID, nodeID, group, key string) error

	// ListTimers returns full timer rows for node-side state recovery. This
	// is a host-internal seam, not an operator inspection projection.
	ListTimers(ctx context.Context, workflowID, nodeID, group string) ([]nodestore.RunTimer, error)

	// FireTimers materializes matching pending rows immediately in due /
	// sequence order. limit <= 0 means every matching row. It returns the
	// number of rows admitted for execution.
	FireTimers(ctx context.Context, workflowID, nodeID, group string, limit int) (int, error)
}

// HostTimerService resolves the optional durable timer capability from a
// host. Nil means the host has no durable timer service.
func HostTimerService(host NodeHost) TimerService {
	provider, ok := host.(TimerServiceProvider)
	if !ok {
		return nil
	}
	return provider.TimerService()
}
