package syncing

import (
	"context"
	"time"
)

// Leave time for the snapshot cut within the 20s freeze budget. Both clocks
// start at handoff, so even a queued task cannot renew its lease on dequeue.
const (
	incidentTaskLimit = 15 * time.Second
	recordWriteLimit  = 2 * time.Second
)

type incidentLeaseKey struct{}

// NewIncidentTask bounds queueing, evaluation and delivery while reserving the
// tail of the same service-owned lease for recording provider outcomes.
func NewIncidentTask(parent context.Context) (context.Context, context.CancelFunc) {
	end := time.Now().Add(incidentTaskLimit)
	lease, release := context.WithDeadline(parent, end)
	work, stop := context.WithDeadline(context.WithValue(lease, incidentLeaseKey{}, lease), end.Add(-recordWriteLimit))
	return work, func() {
		stop()
		release()
	}
}

// IsIncidentTask distinguishes a queued trigger from inline evaluation.
func IsIncidentTask(ctx context.Context) bool {
	return ctx.Value(incidentLeaseKey{}) != nil
}

// IncidentRecordContext can outlive the send deadline only for admitted sync
// tasks. Periodic evaluations and other callers retain their original fence.
func IncidentRecordContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if lease, ok := ctx.Value(incidentLeaseKey{}).(context.Context); ok {
		return context.WithTimeout(lease, recordWriteLimit)
	}
	return ctx, func() {}
}
