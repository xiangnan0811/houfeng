package incidents

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"houfeng/internal/center/diagnostics"
	"houfeng/internal/center/monitoringinstances"
	"houfeng/internal/center/observations"
	"houfeng/internal/center/runtimefacts"
	"houfeng/internal/center/syncing"
	"houfeng/internal/center/targets"
)

func TestAlertDiagnosticsSwallowedObjectErrors(t *testing.T) {
	var alerts diagnostics.Alerts
	snapshots := &fakeSnapshotReader{rowVersionErrors: map[string][]error{
		"monitoring_instance:mi": {errors.New("host failure")},
		"target:target":          {errors.New("target failure")},
	}}
	service := NewService(&fakeMonitoringInstanceRepo{}, &fakeTargetRepo{}, snapshots, &fakeMutationWriter{}, nil, nil, 0, 0)
	service.SetDiagnostics(&alerts)
	ctx, task := alerts.Enqueue(context.Background())
	task.Start()
	err := service.AfterSuccessfulSync(ctx, syncing.Batch{MonitoringInstanceID: "mi", Observations: observations.BatchWrite{ProbeObservations: []observations.ProbeObservationWrite{{TargetID: "target"}, {TargetID: "target"}}}}, syncing.Result{})
	task.Finish(err)
	got := alerts.Snapshot()
	if err != nil || got.EvaluationErrors != 2 || got.Failed != 1 || got.Completed != 1 {
		t.Fatalf("err=%v counters=%+v", err, got)
	}
}

func TestAlertDiagnosticsConflictsCountBeforeWarningSuppression(t *testing.T) {
	var alerts diagnostics.Alerts
	service := NewService(nil, nil, nil, nil, nil, nil, 0, 0)
	service.SetDiagnostics(&alerts)
	now := time.Now()
	for range 2 {
		if err := service.evaluateObjectWithRetry(context.Background(), diagnostics.PostSync, ObjectTypeTarget, "target", now, func(time.Time) evaluationAttemptResult {
			return evaluationAttemptResult{conflict: true, err: ErrIncidentProjectionConflict}
		}); err != nil {
			t.Fatal(err)
		}
	}
	got := alerts.Snapshot()
	if got.Conflicts != 4 || got.Retries != 2 || got.Exhausted != 2 || got.EvaluationErrors != 2 {
		t.Fatalf("counters=%+v", got)
	}
}

func TestAlertDiagnosticsPeriodicSweepConflicts(t *testing.T) {
	var alerts diagnostics.Alerts
	writer := &fakeMutationWriter{applyErrors: []error{ErrIncidentProjectionConflict, ErrIncidentProjectionConflict, ErrIncidentProjectionConflict, nil}}
	repo := &fakeMonitoringInstanceRepo{listMonitoringInstancesResult: []monitoringinstances.Record{{MonitoringInstanceID: "mi"}}}
	service := NewService(repo, nil, &fakeSnapshotReader{}, writer, nil, nil, 0, 0)
	service.SetDiagnostics(&alerts)
	for range 2 {
		if err := service.EvaluatePeriodicState(context.Background(), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	got := alerts.Snapshot()
	if got.Conflicts != 3 || got.Retries != 2 || got.Exhausted != 1 || got.EvaluationErrors != 1 || len(writer.mutations) != 4 {
		t.Fatalf("sweep counters=%+v mutations=%d", got, len(writer.mutations))
	}
}

func TestAlertDiagnosticsConflictSourceAcrossEntrypoints(t *testing.T) {
	var alerts diagnostics.Alerts
	writer := &fakeMutationWriter{applyErrors: []error{
		ErrIncidentProjectionConflict, nil, ErrIncidentProjectionConflict, ErrIncidentProjectionConflict,
		ErrIncidentProjectionConflict, ErrIncidentProjectionConflict, ErrIncidentProjectionConflict, nil,
	}}
	repo := &fakeMonitoringInstanceRepo{listMonitoringInstancesResult: []monitoringinstances.Record{{MonitoringInstanceID: "mi"}}}
	targetsRepo := &fakeTargetRepo{listTargetsResult: []targets.TargetRecord{{TargetID: "target"}}}
	svc := NewService(repo, targetsRepo, &fakeSnapshotReader{}, writer, nil, nil, 0, 0)
	svc.SetDiagnostics(&alerts)
	batch := syncing.Batch{MonitoringInstanceID: "mi", Observations: observations.BatchWrite{ProbeObservations: []observations.ProbeObservationWrite{{TargetID: "target"}}}}
	// Direct post-sync calls have no queued task marker.
	if err := svc.AfterSuccessfulSync(t.Context(), batch, syncing.Result{}); err != nil {
		t.Fatal(err)
	}
	if err := svc.EvaluatePeriodicState(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}
	got := alerts.Snapshot()
	if got.Conflicts != 6 || got.Retries != 4 || got.Exhausted != 2 || got.Enqueued != 0 || got.Failed != 0 {
		t.Fatalf("totals %+v", got)
	}
	p := got.ProjectionConflicts
	for _, group := range []diagnostics.ConflictCounts{p.PostSync.MonitoringInstance, p.Periodic.Target} {
		if group.Conflicts != 1 || group.Retries != 1 || group.Exhausted != 0 || group.LastExhaustedAt != nil {
			t.Fatalf("expected successful retry, got %+v", group)
		}
	}
	for _, group := range []diagnostics.ConflictCounts{p.PostSync.Target, p.Periodic.MonitoringInstance} {
		if group.Conflicts != 2 || group.Retries != 1 || group.Exhausted != 1 || group.LastExhaustedAt == nil || group.LastExhaustedAt.IsZero() {
			t.Fatalf("expected exhausted retry, got %+v", group)
		}
	}
}

func TestAlertDiagnosticsRecordFailureIsNotEvaluationFailure(t *testing.T) {
	var alerts diagnostics.Alerts
	writer := &fakeMutationWriter{appendErrors: []error{errors.New("record failed")}}
	service := NewService(nil, nil, nil, writer, nil, nil, 0, 0)
	service.SetDiagnostics(&alerts)
	service.dispatcher = &fakeNotificationDispatcher{deliveries: []NotificationDelivery{{Status: DeliveryStatusSent}}}
	ctx, task := alerts.Enqueue(context.Background())
	task.Start()
	policy := notificationPolicy{notifyOnStarted: true}
	evaluation := classEvaluation{result: EvaluationResult{Notification: &NotificationDecision{ShouldSend: true, Reason: NotificationReasonStarted}}}
	err := service.evaluateObjectWithRetry(ctx, diagnostics.PostSync, ObjectTypeTarget, "target", time.Now(), func(time.Time) evaluationAttemptResult {
		return evaluationAttemptResult{appendNotification: true, evaluations: []classEvaluation{evaluation}, notificationPolicy: &policy}
	})
	task.Finish(nil) // The enclosing sync processor swallows object errors.
	got := alerts.Snapshot()
	if err == nil || got.RecordFailures != 1 || got.EvaluationErrors != 0 || got.NotificationFailures != 0 || got.Failed != 1 {
		t.Fatalf("err=%v counters=%+v", err, got)
	}
}

func TestAlertDiagnosticsSuccessfulRecordInReservedTail(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		var alerts diagnostics.Alerts
		work, cancel := syncing.NewIncidentTask(t.Context())
		defer cancel()
		work, task := alerts.Enqueue(work)
		task.Start()
		writer := &timedRecordWriter{}
		repo := &fakeMonitoringInstanceRepo{getMonitoringInstanceResult: monitoringinstances.Record{MonitoringInstanceID: "mi", LastHeartbeatAt: &start}}
		snapshots := &fakeSnapshotReader{hostSamples: map[string][]runtimefacts.HostSample{"mi": {{ObservedAt: start, DiskUsedPct: 92}}}}
		service := NewService(repo, &fakeTargetRepo{}, snapshots, writer, &fakeNotifier{}, nil, 5*time.Second, time.Minute)
		service.SetDiagnostics(&alerts)
		time.Sleep(12500 * time.Millisecond)
		err := service.AfterSuccessfulSync(work, syncing.Batch{MonitoringInstanceID: "mi"}, syncing.Result{AcceptedAt: start})
		task.Finish(err)
		got := alerts.Snapshot()
		if err != nil || work.Err() != context.DeadlineExceeded || time.Since(start) != 13500*time.Millisecond || len(writer.notifications) != 1 || got.Completed != 1 || got.Failed != 0 || got.TimedOut != 0 || got.RecordFailures != 0 || got.RunMeasurements != 1 {
			t.Fatalf("err=%v elapsed=%v writes=%d counters=%+v", err, time.Since(start), len(writer.notifications), got)
		}
	})
}

type deadlineDispatcher struct{}

func (deadlineDispatcher) Dispatch(ctx context.Context, _ string) []NotificationDelivery {
	<-ctx.Done()
	return []NotificationDelivery{{Status: DeliveryStatusFailed, Error: ctx.Err()}}
}

type deadlineRecordWriter struct{ fakeMutationWriter }

func (*deadlineRecordWriter) AppendNotificationRecords(ctx context.Context, _ []NotificationRecordWrite) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestAlertDiagnosticsInterruptedEvaluation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var alerts diagnostics.Alerts
		work, cancel := syncing.NewIncidentTask(t.Context())
		defer cancel()
		work, task := alerts.Enqueue(work)
		task.Start()
		service := NewService(nil, nil, nil, nil, nil, nil, 0, 0)
		service.SetDiagnostics(&alerts)
		err := service.evaluateObjectWithRetry(work, diagnostics.PostSync, ObjectTypeTarget, "target", time.Now(), func(time.Time) evaluationAttemptResult {
			<-work.Done()
			return evaluationAttemptResult{err: work.Err()}
		})
		task.Finish(nil)
		got := alerts.Snapshot()
		if !errors.Is(err, context.DeadlineExceeded) || got.EvaluationErrors != 1 || got.Failed != 1 || got.TimedOut != 1 || got.RecordFailures != 0 {
			t.Fatalf("err=%v counters=%+v", err, got)
		}
	})
}

func TestAlertDiagnosticsInterruptedSendAndRecord(t *testing.T) {
	for _, stage := range []string{"send", "record"} {
		t.Run(stage, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var alerts diagnostics.Alerts
				work, cancel := syncing.NewIncidentTask(t.Context())
				defer cancel()
				work, task := alerts.Enqueue(work)
				task.Start()
				var writer MutationWriter = &fakeMutationWriter{}
				if stage == "record" {
					writer = &deadlineRecordWriter{}
				}
				service := NewService(nil, nil, nil, writer, nil, nil, 0, 0)
				service.SetDiagnostics(&alerts)
				if stage == "send" {
					service.dispatcher = deadlineDispatcher{}
				} else {
					service.dispatcher = &fakeNotificationDispatcher{deliveries: []NotificationDelivery{{Status: DeliveryStatusSent}}}
				}
				policy := notificationPolicy{notifyOnStarted: true}
				evaluation := classEvaluation{result: EvaluationResult{Notification: &NotificationDecision{ShouldSend: true, Reason: NotificationReasonStarted}}}
				err := service.evaluateObjectWithRetry(work, diagnostics.PostSync, ObjectTypeTarget, "target", time.Now(), func(time.Time) evaluationAttemptResult {
					return evaluationAttemptResult{appendNotification: true, evaluations: []classEvaluation{evaluation}, notificationPolicy: &policy}
				})
				task.Finish(nil) // The enclosing sync processor swallows object errors.
				got := alerts.Snapshot()
				if got.Failed != 1 || got.TimedOut != 1 || got.EvaluationErrors != 0 || (stage == "send" && (err != nil || got.NotificationFailures != 1 || got.RecordFailures != 0)) || (stage == "record" && (err == nil || got.NotificationFailures != 0 || got.RecordFailures != 1)) {
					t.Fatalf("err=%v counters=%+v", err, got)
				}
			})
		})
	}
}

func TestAlertDiagnosticsNotificationAndRecordFailures(t *testing.T) {
	var alerts diagnostics.Alerts
	writer := &fakeMutationWriter{appendErrors: []error{errors.New("record failed")}}
	service := NewService(nil, nil, nil, writer, nil, nil, 0, 0)
	service.SetDiagnostics(&alerts)
	service.dispatcher = &fakeNotificationDispatcher{deliveries: []NotificationDelivery{
		{Status: DeliveryStatusSent}, {Status: DeliveryStatusFailed, Error: errors.New("delivery failed")}, {Status: DeliveryStatusSuppressed},
	}}
	ctx, task := alerts.Enqueue(context.Background())
	task.Start()
	evaluation := classEvaluation{result: EvaluationResult{Notification: &NotificationDecision{ShouldSend: true, Reason: NotificationReasonStarted}}}
	err := service.appendNotificationRecordsWithPolicy(ctx, ObjectTypeTarget, "target", []classEvaluation{evaluation}, notificationPolicy{notifyOnStarted: true}, nil)
	task.Finish(nil)
	got := alerts.Snapshot()
	if err == nil || got.NotificationFailures != 1 || got.RecordFailures != 1 || got.Failed != 1 || len(writer.notifications) != 1 {
		t.Fatalf("err=%v counters=%+v", err, got)
	}
}
