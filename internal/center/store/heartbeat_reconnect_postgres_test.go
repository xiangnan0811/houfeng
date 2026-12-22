package store

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/incidents"
	centersettings "houfeng/internal/center/settings"
)

func TestPostgresHeartbeatRecoverySurvivesFailedBootAndReconnectsPerBinding(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	fixture := newRecordsPostgresFixture(t, ctx)
	pool := fixture.openDirectRuntimePool(t, ctx, "heartbeat-recovery", 4)
	_, err := fixture.db.Exec(ctx, `
		insert into vps_assets(vps_id,display_name,lifecycle_status,usage_status)
		values ('vps_recovery','Recovery','active','in_use'), ('vps_recovery_b','Recovery B','active','in_use');
		insert into monitoring_instances(monitoring_instance_id,vps_id,display_name,region,city,provider,lifecycle_status,monitoring_status,binding_status,binding_fingerprint,binding_epoch_started_at,ever_connected)
		values ('mi_recovery_a','vps_recovery','A','','','','已接入','启用','已绑定','fp_a',clock_timestamp()-interval '1 day',true),
		       ('mi_recovery_b','vps_recovery_b','B','','','','已接入','启用','已绑定','fp_b',clock_timestamp()-interval '1 day',true);
		insert into receiver_health(id,boot_id,healthy_since,checked_at,healthy)
		values(true,'previous',clock_timestamp()-interval '8 hours',clock_timestamp()-interval '5 hours 20 minutes',true);
		insert into monitoring_instance_heartbeats(monitoring_instance_id,observed_at,received_at,agent_version,fingerprint,sync_batch_id,is_backfilled)
		values ('mi_recovery_a',clock_timestamp()-interval '6 hours',clock_timestamp()-interval '6 hours','test','fp_a','old_a',false),
		       ('mi_recovery_b',clock_timestamp()-interval '6 hours',clock_timestamp()-interval '6 hours','test','fp_b','old_b',false)`)
	if err != nil {
		t.Fatal(err)
	}
	// A process that resets archive evidence but never binds a listener must not
	// turn the next process's long outage into a short outage.
	if _, err := NewReceiverHealthObserver(ctx, pool); err != nil {
		t.Fatal(err)
	}
	observer, err := NewReceiverHealthObserver(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := observer.OnReady(ctx); err != nil {
		t.Fatal(err)
	}
	var healthy bool
	var since *time.Time
	if err := pool.QueryRow(ctx, `select healthy,healthy_since from receiver_health where id`).Scan(&healthy, &since); err != nil || healthy || since != nil {
		t.Fatalf("archive continuity after boot: healthy=%v since=%v err=%v", healthy, since, err)
	}
	repo := NewPostgresMonitoringInstanceRepository(pool)
	a, err := repo.GetMonitoringInstance(ctx, "mi_recovery_a")
	if err != nil || a.HeartbeatReconnectUntil == nil || a.LastLiveHeartbeatAt == nil {
		t.Fatalf("initial recovery record: %#v %v", a, err)
	}
	var ready time.Time
	if err := pool.QueryRow(ctx, `select created_at from state_change_events where object_type='center' and object_id=$1 order by created_at desc limit 1`, heartbeatRecoveryObjectID).Scan(&ready); err != nil {
		t.Fatal(err)
	}
	firstDeadline := *a.HeartbeatReconnectUntil
	if grace := firstDeadline.Sub(ready); grace != 330*time.Second {
		t.Fatalf("long outage grace = %v", grace)
	}
	service := incidents.NewService(repo, nil, incidents.NewPostgresSnapshotReader(pool), NewPostgresIncidentRepository(pool), nil, nil, 5*time.Second, time.Minute)
	if err := service.EvaluateStaleMonitoringInstances(ctx, ready); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := pool.QueryRow(ctx, `select count(*) from active_incidents where object_id='mi_recovery_a'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("waiting produced incident: count=%d err=%v", count, err)
	}
	observer, err = NewReceiverHealthObserver(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := observer.OnReady(ctx); err != nil {
		t.Fatal(err)
	}
	a, err = repo.GetMonitoringInstance(ctx, "mi_recovery_a")
	if err != nil || a.HeartbeatReconnectUntil == nil || !a.HeartbeatReconnectUntil.Equal(firstDeadline) {
		t.Fatalf("reboot extended deadline: %#v %v", a.HeartbeatReconnectUntil, err)
	}
	// Simulate time passing by recording an already-expired unresolved deadline.
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	state, err := loadHeartbeatRecovery(ctx, tx)
	if err != nil {
		t.Fatal(err)
	}
	var dbNow time.Time
	if err := tx.QueryRow(ctx, `select clock_timestamp()`).Scan(&dbNow); err != nil {
		t.Fatal(err)
	}
	entry := state.Instances["mi_recovery_b"]
	entry.Until = dbNow.Add(-time.Minute)
	entry.Since = entry.Until.Add(-330 * time.Second)
	state.Instances["mi_recovery_b"] = entry
	if err := writeHeartbeatRecovery(ctx, tx, state, dbNow); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	observer, err = NewReceiverHealthObserver(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := observer.OnReady(ctx); err != nil {
		t.Fatal(err)
	}
	b, err := repo.GetMonitoringInstance(ctx, "mi_recovery_b")
	if err != nil || b.HeartbeatReconnectUntil == nil || !b.HeartbeatReconnectUntil.Equal(entry.Until) {
		t.Fatalf("expired deadline changed on reboot: %#v %v", b.HeartbeatReconnectUntil, err)
	}
	_, err = fixture.db.Exec(ctx, `insert into monitoring_instance_heartbeats(monitoring_instance_id,observed_at,received_at,agent_version,fingerprint,sync_batch_id,is_backfilled)
		values ('mi_recovery_a',clock_timestamp()-interval '1 day',clock_timestamp(),'test','fp_a','live_a',false),
		       ('mi_recovery_b',clock_timestamp(),clock_timestamp(),'test','fp_b','backfill_b',true)`)
	if err != nil {
		t.Fatal(err)
	}
	records, err := repo.ListMonitoringInstances(ctx)
	if err != nil {
		t.Fatal(err)
	}
	byID := make(map[string]bool)
	for _, record := range records {
		switch record.MonitoringInstanceID {
		case "mi_recovery_a":
			byID[record.MonitoringInstanceID] = record.HeartbeatReconnectUntil == nil && record.LastLiveHeartbeatAt != nil && record.LastLiveHeartbeatAt.After(*a.LastLiveHeartbeatAt)
		case "mi_recovery_b":
			byID[record.MonitoringInstanceID] = record.HeartbeatReconnectUntil != nil && record.HeartbeatReconnectUntil.Equal(entry.Until)
		}
	}
	if !byID["mi_recovery_a"] || !byID["mi_recovery_b"] {
		t.Fatalf("live/backfill recovery projection = %#v", byID)
	}
	if err := service.EvaluateStaleMonitoringInstances(ctx, dbNow); err != nil {
		t.Fatal(err)
	}
	var severity, instance string
	if err := pool.QueryRow(ctx, `select count(*), coalesce(max(object_id),''), coalesce(max(severity),'') from active_incidents where incident_class='monitoring_instance_heartbeat_missing'`).Scan(&count, &instance, &severity); err != nil || count != 1 || instance != "mi_recovery_b" || severity != string(incidents.SeverityNotice) {
		t.Fatalf("expired recovery count=%d instance=%q severity=%q err=%v", count, instance, severity, err)
	}
	dashboard := NewPostgresDashboardRepository(pool, centersettings.DeploymentDefaults{IncidentSweepIntervalSeconds: 5, IncidentSweepSource: centersettings.ConfigSourceDefault})
	events, err := dashboard.ListEvents(ctx, EventsFilter{IncludeBackfilled: true})
	if err != nil || len(events) != 1 || events[0].ObjectID != "mi_recovery_b" {
		t.Fatalf("public events should contain only the real incident: %+v, %v", events, err)
	}
	overview, err := dashboard.GetDashboardOverview(ctx, 10)
	if err != nil || len(overview.RecentEvents) != 1 || overview.RecentEvents[0].ObjectID != "mi_recovery_b" {
		t.Fatalf("unexpected dashboard events: %+v, %v", overview.RecentEvents, err)
	}
	if _, err := fixture.db.Exec(ctx, `update monitoring_instances set binding_fingerprint='new_fp',binding_epoch_started_at=clock_timestamp() where monitoring_instance_id='mi_recovery_b'`); err != nil {
		t.Fatal(err)
	}
	b, err = repo.GetMonitoringInstance(ctx, "mi_recovery_b")
	if err != nil || b.HeartbeatReconnectUntil != nil || b.LastLiveHeartbeatAt != nil {
		t.Fatalf("binding reset retained recovery evidence: %#v %v", b, err)
	}
}

func TestHeartbeatReconnectGraceIsBounded(t *testing.T) {
	for _, test := range []struct{ gap, want time.Duration }{
		{0, 30 * time.Second}, {time.Minute, 150 * time.Second}, {4 * time.Minute, 330 * time.Second},
		{5 * time.Minute, 330 * time.Second}, {6 * time.Hour, 330 * time.Second},
	} {
		if got := heartbeatReconnectGrace(test.gap); got != test.want {
			t.Fatalf("gap %v: got %v, want %v", test.gap, got, test.want)
		}
	}
}
