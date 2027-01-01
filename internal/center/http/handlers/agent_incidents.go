package handlers

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"

	"houfeng/internal/center/diagnostics"
	"houfeng/internal/center/observations"
	"houfeng/internal/center/syncing"
)

// A request and its committed evaluation share the original admission and
// backup leases. Neither finishing first may release the other's protection.
type syncLease struct {
	refs atomic.Int32
	done func()
}

func newSyncLease(done func()) *syncLease {
	l := &syncLease{done: done}
	l.refs.Store(1)
	return l
}

func (l *syncLease) release() {
	if l.refs.Add(-1) == 0 {
		l.done()
	}
}

type syncFenceKey struct{}

// WithSyncFence shares the already admitted HTTP effect; reacquiring after
// commit could lose the evaluation to a concurrent freeze intent.
func WithSyncFence(ctx context.Context, release func()) (context.Context, func()) {
	lease := newSyncLease(release)
	return context.WithValue(ctx, syncFenceKey{}, lease), lease.release
}

// SyncIncidentTasks is a Center worker, not a restartable fenced worker. Each
// admitted evaluation retains its own request's effect until it has drained.
type SyncIncidentTasks struct {
	processor   syncing.PostSyncProcessor
	diagnostics *diagnostics.Alerts
	ctx         context.Context
	cancel      context.CancelFunc
	mu          sync.Mutex
	lanes       map[string]*incidentLane
	permits     chan struct{}
	active      sync.WaitGroup
}

type incidentLane struct {
	refs   int
	commit chan struct{}
	tail   chan struct{}
}

// NewSyncIncidentTasks bounds committed evaluations by the application pool.
// A one-connection pool can serialize evaluations but cannot spare a connection.
func NewSyncIncidentTasks(processor syncing.PostSyncProcessor, poolMaxConns int32) *SyncIncidentTasks {
	ctx, cancel := context.WithCancel(context.Background())
	limit := max(1, min(defaultAgentSyncRateLimitOptions().MaxSyncInflight, int(poolMaxConns)-1))
	return &SyncIncidentTasks{
		processor: processor, ctx: ctx, cancel: cancel,
		lanes: make(map[string]*incidentLane), permits: make(chan struct{}, limit),
	}
}

// SetDiagnostics configures counters before the worker is used.
func (s *SyncIncidentTasks) SetDiagnostics(alerts *diagnostics.Alerts) {
	s.diagnostics = alerts
}

func (s *SyncIncidentTasks) Run(ctx context.Context) error {
	<-ctx.Done()
	s.mu.Lock()
	s.cancel()
	s.mu.Unlock()
	s.active.Wait()
	return nil
}

func (s *SyncIncidentTasks) reserve(id string) *incidentLane {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return nil
	}
	s.active.Add(1)
	lane := s.lanes[id]
	if lane == nil {
		lane = &incidentLane{commit: make(chan struct{}, 1)}
		s.lanes[id] = lane
	}
	lane.refs++
	return lane
}

func (s *SyncIncidentTasks) release(id string, lane *incidentLane) {
	s.mu.Lock()
	lane.refs--
	if lane.refs == 0 {
		delete(s.lanes, id)
	}
	s.mu.Unlock()
}

// Serialize only persistence + publication per instance. The next commit can
// return its ACK while prior evaluations run, but cannot overtake their triggers.
func (s *SyncIncidentTasks) syncBatch(ctx context.Context, svc AgentSyncService, batch syncing.Batch, slot *syncSlotLease) (syncing.Result, error) {
	slot.tracking.SetHTTPStage(diagnostics.CommitWait)
	id := batch.MonitoringInstanceID
	lane := s.reserve(id)
	if lane == nil {
		return syncing.Result{}, errSyncStopping
	}
	defer s.active.Done()
	handedOff := false
	defer func() {
		if !handedOff {
			s.release(id, lane)
		}
	}()
	select {
	case lane.commit <- struct{}{}:
		defer func() { <-lane.commit }()
	case <-ctx.Done():
		return syncing.Result{}, ctx.Err()
	case <-s.ctx.Done():
		return syncing.Result{}, errSyncStopping
	}
	if s.ctx.Err() != nil {
		return syncing.Result{}, errSyncStopping
	}
	commitCtx, cancelCommit := context.WithCancel(ctx)
	stop := context.AfterFunc(s.ctx, cancelCommit)
	defer stop()
	defer cancelCommit()
	slot.tracking.SetHTTPStage(diagnostics.Committing)
	result, err := svc.SyncBatch(commitCtx, batch)
	if err != nil || result.Disposition != syncing.ResultDispositionRecorded {
		return result, err
	}

	trigger := incidentTrigger(batch)
	accepted := syncing.Result{Disposition: result.Disposition, AcceptedAt: result.AcceptedAt}
	previous, finished := lane.tail, make(chan struct{})
	lane.tail = finished
	slot.tracking.SetHTTPStage(diagnostics.Responding)
	slot.startTask()
	work, cancel := syncing.NewIncidentTask(diagnostics.WithSlot(s.ctx, slot.tracking))
	work, task := s.diagnostics.Enqueue(work)
	fence, _ := ctx.Value(syncFenceKey{}).(*syncLease)
	if fence != nil {
		fence.refs.Add(1)
	}
	handedOff = true
	// The reservation keeps the WaitGroup nonzero even if shutdown has begun.
	s.active.Go(func() {
		defer slot.release(true)
		if fence != nil {
			defer fence.release()
		}
		defer s.release(id, lane)
		defer close(finished)
		defer cancel()
		if previous != nil {
			// Do not let an expired waiter break FIFO for its successor.
			<-previous
		}
		// Never occupy a permit while waiting for the previous trigger. Keep
		// queue time on the original deadline, including contention across lanes.
		slot.tracking.SetTaskStage(diagnostics.PermitWait)
		stage := "queue"
		var taskErr error
		if work.Err() == nil {
			select {
			case s.permits <- struct{}{}:
				defer func() { <-s.permits }()
			case <-work.Done():
			}
		}
		// Cancellation and permit availability can win the same select.
		if work.Err() == nil {
			stage = "evaluate"
			slot.tracking.SetTaskStage(diagnostics.Evaluating)
			task.Start()
			taskErr = s.processor.AfterSuccessfulSync(work, trigger, accepted)
			if taskErr != nil && work.Err() == nil {
				slog.Error("post-sync incident evaluation failed", "stage", stage, "error", "evaluation_failed")
			}
		}
		if err := work.Err(); err != nil {
			if stage == "queue" {
				taskErr = err
			}
			slog.Error("post-sync incident evaluation interrupted", "stage", stage, "error", err)
		}
		task.Finish(taskErr)
	})
	return result, nil
}

// The incident evaluator rereads current facts and row versions. Retain only
// the carrier's backfill flags and touched targets, never credentials, payloads,
// mutable response plans or a request context.
func incidentTrigger(batch syncing.Batch) syncing.Batch {
	trigger := syncing.Batch{MonitoringInstanceID: batch.MonitoringInstanceID}
	trigger.Heartbeats = make([]syncing.HeartbeatPayload, len(batch.Heartbeats))
	for i, heartbeat := range batch.Heartbeats {
		trigger.Heartbeats[i].IsBackfilled = heartbeat.IsBackfilled
	}
	probes := batch.Observations.ProbeObservations
	trigger.Observations.ProbeObservations = make([]observations.ProbeObservationWrite, len(probes))
	for i, probe := range probes {
		trigger.Observations.ProbeObservations[i].TargetID = probe.TargetID
	}
	return trigger
}
