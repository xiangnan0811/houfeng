package incidents

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"houfeng/internal/center/monitoringinstances"
	centersettings "houfeng/internal/center/settings"
	"houfeng/internal/center/syncing"
)

func TestHeartbeatReconnectFleetAfterCenterOutage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ready := time.Date(2026, 12, 22, 5, 42, 19, 0, time.UTC)
	old := ready.Add(-5*time.Hour - 20*time.Minute)
	deadline := ready.Add(330 * time.Second)
	repo := &fakeMonitoringInstanceRepo{}
	for i := range 16 {
		repo.listMonitoringInstancesResult = append(repo.listMonitoringInstancesResult, monitoringinstances.Record{
			MonitoringInstanceID:    fmt.Sprintf("mi_%02d", i),
			MonitoringStatus:        monitoringinstances.MonitoringEnabled,
			LifecycleStatus:         monitoringinstances.LifecycleInUse,
			LastHeartbeatAt:         &old,
			HeartbeatReconnectUntil: &deadline,
		})
	}
	writer := &fakeMutationWriter{}
	notifier := &fakeNotifier{}
	service := NewService(repo, &fakeTargetRepo{}, &fakeSnapshotReader{}, writer, notifier, nil, 5*time.Second, time.Minute)
	sweep := func(at time.Time) {
		t.Helper()
		if err := service.EvaluateStaleMonitoringInstances(ctx, at); err != nil {
			t.Fatal(err)
		}
	}
	// Two instances have reconnected by the first sweep. The others are
	// backing off or sending their offline backlog, including recent samples.
	for i := range repo.listMonitoringInstancesResult {
		r := &repo.listMonitoringInstancesResult[i]
		if i < 2 {
			live := ready.Add(75 * time.Second)
			r.LastLiveHeartbeatAt, r.HeartbeatReconnectUntil = &live, nil
		}
		if i == 15 {
			backfill := ready.Add(79 * time.Second)
			r.LastHeartbeatAt = &backfill
		}
	}
	sweep(ready.Add(80 * time.Second))
	for i := range 15 {
		r := &repo.listMonitoringInstancesResult[i]
		live := ready.Add(time.Duration(90+i*15) * time.Second)
		r.LastLiveHeartbeatAt, r.HeartbeatReconnectUntil = &live, nil
		if err := service.AfterSuccessfulSync(ctx, syncing.Batch{MonitoringInstanceID: r.MonitoringInstanceID, Heartbeats: []syncing.HeartbeatPayload{{SyncBatchID: "fresh"}}}, syncing.Result{AcceptedAt: live}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 15 {
		live := deadline.Add(55 * time.Second)
		repo.listMonitoringInstancesResult[i].LastLiveHeartbeatAt = &live
	}
	sweep(deadline.Add(60*time.Second - time.Nanosecond))
	for _, mutation := range writer.mutations {
		if len(mutation.Events) != 0 || len(mutation.Active) != 0 {
			t.Fatalf("outage created an incident: %+v", mutation)
		}
	}
	if len(notifier.messages) != 0 || len(writer.notifications) != 0 {
		t.Fatalf("unexpected notifications: %v, %v", notifier.messages, writer.notifications)
	}
	sweep(deadline.Add(time.Minute))
	if len(notifier.messages) != 1 || !strings.Contains(notifier.messages[0], "mi_15") || !strings.Contains(notifier.messages[0], "12 个心跳周期") {
		t.Fatalf("expected just the instance still missing after N observable intervals: %v", notifier.messages)
	}
}

func TestHeartbeatReconnectPreservesExistingIncident(t *testing.T) {
	t.Parallel()
	deadline := time.Date(2026, 12, 22, 5, 47, 49, 0, time.UTC)
	started := deadline.Add(-6 * time.Hour)
	previous := heartbeatActiveIncidentForTest("mi_old", SeverityAlert, started)
	r := monitoringinstances.Record{MonitoringInstanceID: "mi_old", LastHeartbeatAt: &started, HeartbeatReconnectUntil: &deadline}
	snapshots := &fakeSnapshotReader{liveHeartbeatReceipts: map[string][]LiveHeartbeatReceipt{"mi_old": {
		{SyncBatchID: "a", ReceivedAt: started.Add(time.Second)},
		{SyncBatchID: "b", ReceivedAt: started.Add(6 * time.Second)},
		{SyncBatchID: "c", ReceivedAt: started.Add(11 * time.Second)},
	}}}
	svc := NewService(nil, nil, snapshots, nil, nil, nil, 5*time.Second, time.Minute)
	policy := HeartbeatIncidentPolicy{HeartbeatInterval: 5 * time.Second, MissingThreshold: 20, RecoverySuccesses: 3, RecoveryMaxIntervalGap: 10 * time.Second}
	for _, seconds := range []int{-1, 0, 99, 100, 200, 399, 400} {
		result, err := svc.evaluateHeartbeat(context.Background(), &r, deadline.Add(time.Duration(seconds)*time.Second), previous, policy)
		if err != nil || result.Current == nil || !result.Current.StartedAt.Equal(started) {
			t.Fatalf("at %ds: lost original incident: %+v, %v", seconds, result, err)
		}
		if seconds < 400 {
			if result.Current.Severity != SeverityAlert || result.Event != nil || result.Notification != nil {
				t.Fatalf("at %ds: expected unchanged alert, got %+v", seconds, result)
			}
		} else if result.Transition != TransitionEscalated || result.Current.Severity != SeverityCritical {
			t.Fatalf("expected escalation after 4N intervals, got %+v", result)
		}
	}
}

func TestHeartbeatReconnectCASAndSubsequentLoss(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Date(2026, 12, 22, 6, 0, 0, 0, time.UTC)
	deadline := now.Add(-100 * time.Second)
	stale := monitoringinstances.Record{MonitoringInstanceID: "mi_cas", HeartbeatReconnectUntil: &deadline}
	fresh := monitoringinstances.Record{MonitoringInstanceID: "mi_cas", LastLiveHeartbeatAt: &now}
	repo := &fakeMonitoringInstanceRepo{getMonitoringInstanceResults: map[string][]monitoringinstances.Record{"mi_cas": {stale, fresh}}, getMonitoringInstanceResult: fresh}
	writer := &fakeMutationWriter{applyErrors: []error{ErrIncidentProjectionConflict}}
	notifier := &fakeNotifier{}
	settings := centersettings.Default().IncidentDefaults
	settings.HeartbeatIntervalSeconds, settings.StaleThresholdIntervals = 5, 20
	svc := NewSettingsBackedService(repo, &fakeTargetRepo{}, &fakeSnapshotReader{}, writer, notifier, &fakeSettingsRepository{persistedIncidentDefaults: settings, persistedIncidentExists: true}, nil, 5*time.Second, time.Minute)
	svc.now = func() time.Time { return now }
	if err := svc.evaluateMonitoringInstanceHeartbeatOnly(ctx, "mi_cas", now); err != nil {
		t.Fatal(err)
	}
	if len(writer.mutations) != 2 || len(writer.mutations[0].Active) != 1 || len(writer.mutations[1].Active) != 0 || len(notifier.messages) != 0 {
		t.Fatalf("conflicting sweep failed to respect concurrent reconnection: %+v %v", writer.mutations, notifier.messages)
	}
	if err := svc.evaluateMonitoringInstanceHeartbeatOnly(ctx, "mi_cas", now.Add(100*time.Second)); err != nil {
		t.Fatal(err)
	}
	if len(notifier.messages) != 1 || !strings.Contains(notifier.messages[0], "20 个心跳周期") {
		t.Fatalf("new loss after reconnection did not use custom N: %v", notifier.messages)
	}
}
