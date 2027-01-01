package incidents

import (
	"context"
	"fmt"
	"testing"
	"time"

	"houfeng/internal/center/monitoringinstances"
	centersettings "houfeng/internal/center/settings"
)

const (
	receiverTestUnknown   = "Center 接收证据不足，原因待确认。"
	receiverTestFault     = "同期 Center 曾出现接收异常，原因待确认。"
	receiverTestHealthy   = "同期 Center 接收检查正常，请检查该 Agent 及网络。"
	receiverTestRecovered = "同期 Center 曾出现接收异常，接收检查已恢复。"
)

func receiverTestService(repo *fakeMonitoringInstanceRepo, snapshots *fakeSnapshotReader, writer *fakeMutationWriter, receiver *HeartbeatReceiverSnapshot) (*Service, *fakeNotificationDispatcher) {
	settings := centersettings.Default()
	settings.IncidentDefaults.HeartbeatIntervalSeconds = 5
	settings.IncidentDefaults.StaleThresholdIntervals = 12
	service := NewSettingsBackedService(repo, &fakeTargetRepo{}, snapshots, writer, nil,
		&fakeSettingsRepository{persistedIncidentDefaults: settings.IncidentDefaults, persistedIncidentExists: true}, nil, 5*time.Second, time.Minute)
	service.SetHeartbeatReceiver(func() HeartbeatReceiverSnapshot { return *receiver })
	dispatcher := &fakeNotificationDispatcher{deliveries: []NotificationDelivery{
		{Channel: NotificationChannelTelegram, Status: DeliveryStatusSent},
		{Channel: NotificationChannelFeishu, Status: DeliveryStatusSent},
	}}
	service.dispatcher = dispatcher
	return service, dispatcher
}

func receiverTestRecord(id string, last *time.Time) monitoringinstances.Record {
	return monitoringinstances.Record{MonitoringInstanceID: id, DisplayName: id,
		MonitoringStatus: monitoringinstances.MonitoringEnabled, LifecycleStatus: monitoringinstances.LifecycleInUse,
		LastLiveHeartbeatAt: last}
}

func receiverTestDetail(cycles int, evidence string) string {
	return fmt.Sprintf("最近 %d 个心跳周期未收到心跳。%s", cycles, evidence)
}

func TestHeartbeatReceiverEvidenceBoundaries(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	start := now.Add(-time.Minute)
	healthy := HeartbeatReceiverSnapshot{Status: "healthy", CheckedAt: &now, HealthySince: &start}
	fault := HeartbeatReceiverSnapshot{Status: "unhealthy", CheckedAt: &now, LastFault: "sync_rate_limited", LastFaultAt: new(start.Add(time.Nanosecond))}
	tests := []struct {
		name     string
		snapshot HeartbeatReceiverSnapshot
		want     string
	}{
		{"healthy covers start", healthy, receiverTestHealthy},
		{"healthy exactly 15s old", HeartbeatReceiverSnapshot{Status: "healthy", CheckedAt: new(now.Add(-15 * time.Second)), HealthySince: &start}, receiverTestHealthy},
		{"healthy just expired", HeartbeatReceiverSnapshot{Status: "healthy", CheckedAt: new(now.Add(-15*time.Second - time.Nanosecond)), HealthySince: &start}, receiverTestUnknown},
		{"healthy began after start", HeartbeatReceiverSnapshot{Status: "healthy", CheckedAt: &now, HealthySince: new(start.Add(time.Nanosecond))}, receiverTestUnknown},
		{"missing check", HeartbeatReceiverSnapshot{Status: "healthy", HealthySince: &start}, receiverTestUnknown},
		{"missing healthy start", HeartbeatReceiverSnapshot{Status: "healthy", CheckedAt: &now}, receiverTestUnknown},
		{"future check", HeartbeatReceiverSnapshot{Status: "healthy", CheckedAt: new(now.Add(time.Nanosecond)), HealthySince: &start}, receiverTestUnknown},
		{"future healthy start", HeartbeatReceiverSnapshot{Status: "healthy", CheckedAt: &now, HealthySince: new(now.Add(time.Nanosecond))}, receiverTestUnknown},
		{"fault just after start", fault, receiverTestFault},
		{"pending since last check", HeartbeatReceiverSnapshot{Status: "unhealthy", CheckedAt: new(now.Add(-5 * time.Second)), LastFault: "sync_capacity_exhausted", LastFaultAt: new(now.Add(-time.Second))}, receiverTestFault},
		{"clock reset", HeartbeatReceiverSnapshot{Status: "unhealthy", CheckedAt: &now, LastFault: "database_clock_jump", LastFaultAt: &now}, receiverTestUnknown},
		{"observation failed", HeartbeatReceiverSnapshot{Status: "unhealthy", CheckedAt: &now, LastFault: "health_observation_failed", LastFaultAt: &now}, receiverTestUnknown},
		{"fault at now", HeartbeatReceiverSnapshot{Status: "unhealthy", CheckedAt: &now, LastFault: "sync_internal_error", LastFaultAt: &now}, receiverTestFault},
		{"fault at start excluded", HeartbeatReceiverSnapshot{Status: "healthy", CheckedAt: &now, HealthySince: &start, LastFault: "sync_rate_limited", LastFaultAt: &start}, receiverTestHealthy},
		{"old fault excluded", HeartbeatReceiverSnapshot{Status: "healthy", CheckedAt: &now, HealthySince: &start, LastFault: "sync_persistence_failure", LastFaultAt: new(start.Add(-time.Nanosecond))}, receiverTestHealthy},
		{"future fault", HeartbeatReceiverSnapshot{Status: "unhealthy", CheckedAt: &now, LastFault: "sync_rate_limited", LastFaultAt: new(now.Add(time.Nanosecond))}, receiverTestUnknown},
		{"missing fault time", HeartbeatReceiverSnapshot{Status: "unhealthy", CheckedAt: &now, LastFault: "sync_rate_limited"}, receiverTestUnknown},
		{"expired fault", HeartbeatReceiverSnapshot{Status: "unhealthy", CheckedAt: new(now.Add(-15*time.Second - time.Nanosecond)), LastFault: "sync_rate_limited", LastFaultAt: new(start.Add(time.Second))}, receiverTestUnknown},
		{"unrelated reason", HeartbeatReceiverSnapshot{Status: "unhealthy", CheckedAt: &now, LastFault: "reception_fault", LastFaultAt: new(start.Add(time.Second))}, receiverTestUnknown},
		{"unknown status", HeartbeatReceiverSnapshot{Status: "stale", CheckedAt: &now}, receiverTestUnknown},
		{"recovered after fault", HeartbeatReceiverSnapshot{Status: "healthy", CheckedAt: &now, HealthySince: new(start.Add(2 * time.Second)), LastFault: "sync_rate_limited", LastFaultAt: new(start.Add(time.Second))}, receiverTestRecovered},
		{"healthy start equals fault", HeartbeatReceiverSnapshot{Status: "healthy", CheckedAt: &now, HealthySince: new(start.Add(time.Second)), LastFault: "sync_rate_limited", LastFaultAt: new(start.Add(time.Second))}, receiverTestFault},
		{"expired recovered check", HeartbeatReceiverSnapshot{Status: "healthy", CheckedAt: new(now.Add(-16 * time.Second)), HealthySince: new(start.Add(2 * time.Second)), LastFault: "sync_rate_limited", LastFaultAt: new(start.Add(time.Second))}, receiverTestUnknown},
	}
	for _, reason := range []string{"sync_capacity_exhausted", "sync_internal_error", "sync_persistence_failure"} {
		snapshot := fault
		snapshot.LastFault = reason
		tests = append(tests, struct {
			name     string
			snapshot HeartbeatReceiverSnapshot
			want     string
		}{reason, snapshot, receiverTestFault})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			record := receiverTestRecord("mi", &start)
			writer := &fakeMutationWriter{}
			service, _ := receiverTestService(&fakeMonitoringInstanceRepo{getMonitoringInstanceResult: record}, &fakeSnapshotReader{}, writer, &tt.snapshot)
			if err := service.evaluateMonitoringInstanceHeartbeatOnly(context.Background(), record.MonitoringInstanceID, now); err != nil {
				t.Fatal(err)
			}
			want := receiverTestDetail(12, tt.want)
			if len(writer.mutations) != 1 || len(writer.mutations[0].Events) != 1 || len(writer.mutations[0].Active) != 1 {
				t.Fatalf("expected heartbeat incident and event, got %#v", writer.mutations)
			}
			mutation := writer.mutations[0]
			if mutation.Events[0].EventType != EventIncidentStarted || mutation.Events[0].Summary != want || mutation.Active[0].SourceSummary != want {
				t.Fatalf("event = %#v, active = %#v; want started with %q", mutation.Events[0], mutation.Active[0], want)
			}
		})
	}
}

func TestHeartbeatReceiverUsesCurrentBindingAndReconnectDeadline(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	start := now.Add(-time.Minute)
	old := start.Add(-time.Minute)
	faultAt := start.Add(-time.Second)
	snapshot := HeartbeatReceiverSnapshot{Status: "healthy", CheckedAt: &now, HealthySince: &start, LastFault: "sync_rate_limited", LastFaultAt: &faultAt}
	tests := []struct {
		name   string
		record monitoringinstances.Record
		want   string
	}{
		{"current live beats old observed time", monitoringinstances.Record{MonitoringInstanceID: "mi", LastLiveHeartbeatAt: &start, LastHeartbeatAt: &old}, receiverTestHealthy},
		{"observed time alone is not evidence", monitoringinstances.Record{MonitoringInstanceID: "mi", LastHeartbeatAt: &start}, receiverTestUnknown},
		{"reconnect deadline sets start", monitoringinstances.Record{MonitoringInstanceID: "mi", LastLiveHeartbeatAt: &old, LastHeartbeatAt: &old, HeartbeatReconnectUntil: &start}, receiverTestHealthy},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			writer := &fakeMutationWriter{}
			service, _ := receiverTestService(&fakeMonitoringInstanceRepo{getMonitoringInstanceResult: tt.record}, &fakeSnapshotReader{}, writer, &snapshot)
			if err := service.evaluateMonitoringInstanceHeartbeatOnly(context.Background(), "mi", now); err != nil {
				t.Fatal(err)
			}
			if len(writer.mutations) != 1 || len(writer.mutations[0].Events) != 1 || writer.mutations[0].Events[0].Summary != receiverTestDetail(12, tt.want) {
				t.Fatalf("mutations = %#v, want %q", writer.mutations, receiverTestDetail(12, tt.want))
			}
		})
	}
}

func TestHeartbeatReceiverFaultAfterIncidentStarts(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	start := now.Add(-time.Minute)
	snapshot := HeartbeatReceiverSnapshot{Status: "healthy", CheckedAt: &now, HealthySince: &start}
	record := receiverTestRecord("mi_late_fault", &start)
	reads := &fakeSnapshotReader{activeByObject: map[string][]IncidentRecord{}}
	writer := &fakeMutationWriter{}
	service, dispatcher := receiverTestService(&fakeMonitoringInstanceRepo{getMonitoringInstanceResult: record}, reads, writer, &snapshot)
	if err := service.evaluateMonitoringInstanceHeartbeatOnly(ctx, record.MonitoringInstanceID, now); err != nil {
		t.Fatal(err)
	}
	if len(writer.mutations) != 1 || len(writer.mutations[0].Active) != 1 || len(writer.mutations[0].Events) != 1 || writer.mutations[0].Events[0].Summary != receiverTestDetail(12, receiverTestHealthy) {
		t.Fatalf("initial incident = %#v", writer.mutations)
	}
	originalEvent := writer.mutations[0].Events[0]
	reads.activeByObject["monitoring_instance:"+record.MonitoringInstanceID] = writer.mutations[0].Active
	later := now.Add(time.Second)
	snapshot = HeartbeatReceiverSnapshot{Status: "unhealthy", CheckedAt: &later, LastFault: "sync_internal_error", LastFaultAt: &later}
	if err := service.evaluateMonitoringInstanceHeartbeatOnly(ctx, record.MonitoringInstanceID, later); err != nil {
		t.Fatal(err)
	}
	if len(writer.mutations) != 2 || len(writer.mutations[1].Active) != 1 || writer.mutations[1].Active[0].SourceSummary != receiverTestDetail(12, receiverTestFault) || len(writer.mutations[1].Events) != 0 || len(dispatcher.summaries) != 1 || len(writer.notifications) != 1 || writer.mutations[0].Events[0] != originalEvent {
		t.Fatalf("later fault mutations = %#v, notifications = %#v", writer.mutations, writer.notifications)
	}
}

func TestHeartbeatReceiverFleetTransitionsAndChannelRecords(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	start := now.Add(-time.Minute)
	faultAt := start.Add(time.Second)
	snapshot := HeartbeatReceiverSnapshot{Status: "unhealthy", CheckedAt: &now, LastFault: "sync_capacity_exhausted", LastFaultAt: &faultAt}
	repo := &fakeMonitoringInstanceRepo{listMonitoringInstancesResult: []monitoringinstances.Record{receiverTestRecord("mi_a", &start), receiverTestRecord("mi_b", &start)}}
	reads := &fakeSnapshotReader{activeByObject: map[string][]IncidentRecord{}}
	writer := &fakeMutationWriter{}
	service, dispatcher := receiverTestService(repo, reads, writer, &snapshot)
	if err := service.EvaluateStaleMonitoringInstances(ctx, now); err != nil {
		t.Fatal(err)
	}
	if len(writer.mutations) != 2 || len(dispatcher.summaries) != 2 || len(writer.notifications) != 2 {
		t.Fatalf("fleet mutations = %#v, notifications = %#v", writer.mutations, writer.notifications)
	}
	for i, mutation := range writer.mutations {
		wantDetail := receiverTestDetail(12, receiverTestFault)
		if len(mutation.Active) != 1 || len(mutation.Events) != 1 || mutation.Events[0].EventType != EventIncidentStarted || mutation.Events[0].Summary != wantDetail {
			t.Fatalf("fleet mutation = %#v", mutation)
		}
		wantMessage := fmt.Sprintf("VPS/监控实例：%s（%s）\n事件：心跳缺失\n详情：%s", mutation.ObjectID, mutation.ObjectID, wantDetail)
		if dispatcher.summaries[i] != wantMessage || len(writer.notifications[i]) != 2 {
			t.Fatalf("summary = %q, records = %#v", dispatcher.summaries[i], writer.notifications[i])
		}
		channels := map[NotificationChannel]bool{}
		for _, record := range writer.notifications[i] {
			channels[record.Channel] = true
			if record.Summary != wantMessage {
				t.Fatalf("record summary = %q, want %q", record.Summary, wantMessage)
			}
		}
		if !channels[NotificationChannelTelegram] || !channels[NotificationChannelFeishu] {
			t.Fatalf("channels = %#v", channels)
		}
		reads.activeByObject["monitoring_instance:"+mutation.ObjectID] = append([]IncidentRecord(nil), mutation.Active...)
	}
	originalEvent := writer.mutations[0].Events[0]
	// A recovered check updates the active evidence without sending another
	// notification or changing the earlier event.
	recoveredAt := now.Add(time.Second)
	snapshot = HeartbeatReceiverSnapshot{Status: "healthy", CheckedAt: &recoveredAt, HealthySince: &recoveredAt, LastFault: "sync_capacity_exhausted", LastFaultAt: &faultAt}
	if err := service.evaluateMonitoringInstanceHeartbeatOnly(ctx, "mi_a", recoveredAt); err != nil {
		t.Fatal(err)
	}
	refresh := writer.mutations[len(writer.mutations)-1]
	if len(refresh.Active) != 1 || refresh.Active[0].SourceSummary != receiverTestDetail(12, receiverTestRecovered) || len(refresh.Events) != 0 || len(dispatcher.summaries) != 2 || len(writer.notifications) != 2 || writer.mutations[0].Events[0] != originalEvent {
		t.Fatalf("same-severity refresh = %#v, notifications = %#v", refresh, writer.notifications)
	}
	reads.activeByObject["monitoring_instance:mi_a"] = refresh.Active
	escalatedAt := start.Add(24 * 5 * time.Second)
	snapshot.CheckedAt = &escalatedAt
	if err := service.evaluateMonitoringInstanceHeartbeatOnly(ctx, "mi_a", escalatedAt); err != nil {
		t.Fatal(err)
	}
	escalated := writer.mutations[len(writer.mutations)-1]
	if len(escalated.Active) != 1 || len(escalated.Events) != 1 || escalated.Events[0].EventType != EventIncidentEscalated || escalated.Events[0].Summary != receiverTestDetail(24, receiverTestRecovered) {
		t.Fatalf("escalation = %#v", escalated)
	}
	wantEscalation := "VPS/监控实例：mi_a（mi_a）\n事件：心跳缺失升级\n详情：" + receiverTestDetail(24, receiverTestRecovered)
	if len(dispatcher.summaries) != 3 || dispatcher.summaries[2] != wantEscalation || len(writer.notifications) != 3 || len(writer.notifications[2]) != 2 {
		t.Fatalf("escalation notifications = %#v", writer.notifications)
	}
	for _, record := range writer.notifications[2] {
		if record.Summary != wantEscalation {
			t.Fatalf("escalation record = %#v", record)
		}
	}
	reads.activeByObject["monitoring_instance:mi_a"] = escalated.Active
	live := escalatedAt.Add(20 * time.Second)
	repo.listMonitoringInstancesResult[0].LastLiveHeartbeatAt = &live
	reads.liveHeartbeatReceipts = map[string][]LiveHeartbeatReceipt{"mi_a": {
		{SyncBatchID: "3", ReceivedAt: live}, {SyncBatchID: "2", ReceivedAt: live.Add(-5 * time.Second)}, {SyncBatchID: "1", ReceivedAt: live.Add(-10 * time.Second)},
	}}
	if err := service.evaluateMonitoringInstanceHeartbeatOnly(ctx, "mi_a", live); err != nil {
		t.Fatal(err)
	}
	recovery := writer.mutations[len(writer.mutations)-1]
	if len(recovery.Active) != 0 || len(recovery.Events) != 1 || recovery.Events[0].EventType != EventIncidentRecovered || recovery.Events[0].Summary != "心跳已恢复" {
		t.Fatalf("recovery = %#v", recovery)
	}
	wantRecovery := "VPS/监控实例：mi_a（mi_a）\n事件：心跳恢复\n详情：心跳已恢复"
	if len(dispatcher.summaries) != 4 || dispatcher.summaries[3] != wantRecovery || len(writer.notifications) != 4 || len(writer.notifications[3]) != 2 {
		t.Fatalf("recovery notifications = %#v", writer.notifications)
	}
	for _, record := range writer.notifications[3] {
		if record.Summary != wantRecovery {
			t.Fatalf("recovery record = %#v", record)
		}
	}
}
