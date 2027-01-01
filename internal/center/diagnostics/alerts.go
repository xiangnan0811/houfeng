package diagnostics

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

// EvaluationSource identifies the evaluator that lost the CAS, not the writer.
type EvaluationSource string

const (
	PostSync EvaluationSource = "post_sync"
	Periodic EvaluationSource = "periodic"
)

type ConflictCounts struct {
	Conflicts       int64      `json:"conflicts"`
	Retries         int64      `json:"retries"`
	Exhausted       int64      `json:"exhausted"`
	LastExhaustedAt *time.Time `json:"last_exhausted_at"`
}

type ObjectConflicts struct {
	MonitoringInstance ConflictCounts `json:"monitoring_instance"`
	Target             ConflictCounts `json:"target"`
}

type ProjectionConflicts struct {
	PostSync ObjectConflicts `json:"post_sync"`
	Periodic ObjectConflicts `json:"periodic"`
}

// AlertSnapshot contains process-lifetime counters and current task gauges.
type AlertSnapshot struct {
	ProjectionConflicts  ProjectionConflicts `json:"projection_conflicts"`
	Queued               int64               `json:"queued"`
	Running              int64               `json:"running"`
	Enqueued             int64               `json:"enqueued"`
	Completed            int64               `json:"completed"`
	Failed               int64               `json:"failed"`
	TimedOut             int64               `json:"timed_out"`
	Canceled             int64               `json:"canceled"`
	AvgQueueMS           int64               `json:"avg_queue_ms"`
	MaxQueueMS           int64               `json:"max_queue_ms"`
	AvgRunMS             int64               `json:"avg_run_ms"`
	MaxRunMS             int64               `json:"max_run_ms"`
	RunMeasurements      int64               `json:"run_measurements"`
	EvaluationErrors     int64               `json:"evaluation_errors"`
	Conflicts            int64               `json:"conflicts"`
	Retries              int64               `json:"retries"`
	Exhausted            int64               `json:"exhausted"`
	NotificationFailures int64               `json:"notification_failures"`
	RecordFailures       int64               `json:"record_failures"`
	QueueTimeouts        int64               `json:"queue_timeouts"`
}

// Alerts is safe for concurrent use; its zero value is ready to use.
type Alerts struct {
	mu                         sync.Mutex
	snapshot                   AlertSnapshot
	queueDuration, runDuration time.Duration
	queueMeasurements          int64
}

type alertTaskKey struct{}

// AlertTask associates swallowed evaluation failures with their queued task.
type AlertTask struct {
	alerts              *Alerts
	queuedAt, startedAt time.Time
	failed              atomic.Bool
	interruption        atomic.Uint32
}

// Enqueue starts tracking a task and associates its context with the task.
func (a *Alerts) Enqueue(ctx context.Context) (context.Context, *AlertTask) {
	if a == nil {
		return ctx, nil
	}
	t := &AlertTask{alerts: a, queuedAt: time.Now()}
	a.mu.Lock()
	a.snapshot.Queued++
	a.snapshot.Enqueued++
	a.mu.Unlock()
	return context.WithValue(ctx, alertTaskKey{}, t), t
}

// Start records the completed queue measurement and starts running work.
func (t *AlertTask) Start() {
	if t == nil {
		return
	}
	t.startedAt = time.Now()
	a := t.alerts
	a.mu.Lock()
	a.snapshot.Queued--
	a.snapshot.Running++
	a.recordQueue(t.startedAt.Sub(t.queuedAt))
	a.mu.Unlock()
}

func (a *Alerts) recordQueue(d time.Duration) {
	a.queueDuration += d
	a.queueMeasurements++
	a.snapshot.AvgQueueMS = (a.queueDuration / time.Duration(a.queueMeasurements)).Milliseconds()
	if ms := d.Milliseconds(); ms > a.snapshot.MaxQueueMS {
		a.snapshot.MaxQueueMS = ms
	}
}

// Finish records an outcome. An unstarted task finished while waiting in its lane.
func (t *AlertTask) Finish(err error) {
	if t == nil {
		return
	}
	now := time.Now()
	a := t.alerts
	a.mu.Lock()
	defer a.mu.Unlock()
	if t.startedAt.IsZero() {
		a.snapshot.Queued--
		a.recordQueue(now.Sub(t.queuedAt))
		if errors.Is(err, context.DeadlineExceeded) {
			a.snapshot.QueueTimeouts++
		}
	} else {
		a.snapshot.Running--
		d := now.Sub(t.startedAt)
		a.runDuration += d
		a.snapshot.RunMeasurements++
		a.snapshot.AvgRunMS = (a.runDuration / time.Duration(a.snapshot.RunMeasurements)).Milliseconds()
		if ms := d.Milliseconds(); ms > a.snapshot.MaxRunMS {
			a.snapshot.MaxRunMS = ms
		}
	}
	a.snapshot.Completed++
	interruption := t.interruption.Load()
	if err != nil || t.failed.Load() || interruption != 0 {
		a.snapshot.Failed++
	}
	if errors.Is(err, context.DeadlineExceeded) || interruption == 1 {
		a.snapshot.TimedOut++
	} else if errors.Is(err, context.Canceled) || interruption == 2 {
		a.snapshot.Canceled++
	}
}

// Interrupted records an interruption that the incident service must swallow.
func (a *Alerts) Interrupted(ctx context.Context, err error) {
	if a == nil {
		return
	}
	if task, ok := ctx.Value(alertTaskKey{}).(*AlertTask); ok {
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			task.interruption.CompareAndSwap(0, 1)
		case errors.Is(err, context.Canceled):
			task.interruption.CompareAndSwap(0, 2)
		}
	}
}

func markAlertTaskFailed(ctx context.Context) {
	if task, ok := ctx.Value(alertTaskKey{}).(*AlertTask); ok {
		task.failed.Store(true)
	}
}

// EvaluationError counts one failed object evaluation.
func (a *Alerts) EvaluationError(ctx context.Context) {
	if a == nil {
		return
	}
	markAlertTaskFailed(ctx)
	a.mu.Lock()
	a.snapshot.EvaluationErrors++
	a.mu.Unlock()
}

// Conflict records a projection conflict and whether it will be retried.
func (a *Alerts) Conflict(ctx context.Context, source EvaluationSource, target, retry bool) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	objects := &a.snapshot.ProjectionConflicts.PostSync
	if source == Periodic {
		objects = &a.snapshot.ProjectionConflicts.Periodic
	}
	group := &objects.MonitoringInstance
	if target {
		group = &objects.Target
	}
	group.Conflicts++
	a.snapshot.Conflicts++
	if retry {
		group.Retries++
		a.snapshot.Retries++
	} else {
		now := time.Now().UTC()
		group.LastExhaustedAt = &now
		group.Exhausted++
		a.snapshot.Exhausted++
		markAlertTaskFailed(ctx)
	}
}

// NotificationFailure records one failed delivery.
func (a *Alerts) NotificationFailure(ctx context.Context) {
	if a == nil {
		return
	}
	markAlertTaskFailed(ctx)
	a.mu.Lock()
	a.snapshot.NotificationFailures++
	a.mu.Unlock()
}

// RecordFailure records a failure to persist notification outcomes.
func (a *Alerts) RecordFailure(ctx context.Context) {
	if a == nil {
		return
	}
	markAlertTaskFailed(ctx)
	a.mu.Lock()
	a.snapshot.RecordFailures++
	a.mu.Unlock()
}

// Snapshot returns a consistent copy of the aggregate counters.
func (a *Alerts) Snapshot() AlertSnapshot {
	if a == nil {
		return AlertSnapshot{}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.snapshot
}
