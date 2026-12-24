package store

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/retention"
	"houfeng/internal/center/telemetry"
)

func TestPostgresIntegrationTelemetryRetention(t *testing.T) {
	ctx := context.Background()
	fixture := newRecordsPostgresFixture(t, ctx)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := fixture.db.Exec(ctx, query, args...); err != nil {
			t.Fatalf("fixture SQL: %v", err)
		}
	}
	// This fixture also exercises the ordinary schema on profiles whose root
	// migrations intentionally omit it.
	exec(`create table if not exists public.telemetry_windows (
		monitoring_instance_id text not null references monitoring_instances(monitoring_instance_id) on delete cascade,
		kind text not null, bucket_at timestamptz not null, span_seconds integer not null,
		payload jsonb not null, primary key(monitoring_instance_id,kind,bucket_at,span_seconds))`)
	exec(`grant select, insert, update, delete on public.telemetry_windows to ` + pgx.Identifier{fixture.runtime}.Sanitize())
	exec(`insert into monitoring_instances(monitoring_instance_id,vps_id,display_name,region,city,provider,lifecycle_status,monitoring_status,binding_status,binding_fingerprint,binding_epoch_started_at)
		values('mi_telemetry',$1,'Telemetry','','','','已接入','启用','已绑定','fp',$2)`, testStoreRecordVPSID, time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC))
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	old := now.Add(-96 * time.Hour).Truncate(5 * time.Minute)
	exec(retentionTestInsertHostSQL, "mi_telemetry", old, 10.0)
	exec(retentionTestInsertHostSQL, "mi_telemetry", old.Add(3*time.Second), 30.0)
	exec(`update host_samples set fingerprint='fp',agent_version='v1',network_rates_valid=false,mem_total_bytes=0 where monitoring_instance_id='mi_telemetry'`)
	exec(`insert into state_change_events(event_id,object_type,object_id,event_type,summary,created_at) values('evt_telemetry','monitoring_instance','mi_telemetry','test','retained',$1)`, old.Add(2*time.Second))
	exec(`insert into monitoring_instance_heartbeats(monitoring_instance_id,observed_at,received_at,agent_version,fingerprint,sync_batch_id,is_backfilled)
		select 'mi_telemetry',$1::timestamptz + n*interval '3 seconds',$1::timestamptz + n*interval '3 seconds','v1','fp',n::text,false from generate_series(0,770) n`, now.Add(-97*time.Hour))
	exec(`insert into monitoring_instance_heartbeats(monitoring_instance_id,observed_at,received_at,agent_version,fingerprint,sync_batch_id,is_backfilled)
		values('mi_telemetry',$1,$2,'v1','fp','backfill',true)`, old.Add(-time.Hour), now)
	runtime := fixture.openDirectRuntimePool(t, ctx, "telemetry-retention", 2)
	repo := NewPostgresRetentionRepository(runtime)
	policy := retention.Policy{RawLayerDays: 30, AggregateLayerDays: 365, LiveHeartbeatDays: 1}
	if _, err := repo.ApplyRetention(ctx, policy, now); err != nil {
		t.Fatal(err)
	}
	var rawHosts, rawHeartbeats int
	if err := fixture.db.QueryRow(ctx, `select (select count(*) from host_samples where monitoring_instance_id='mi_telemetry'),(select count(*) from monitoring_instance_heartbeats where monitoring_instance_id='mi_telemetry')`).Scan(&rawHosts, &rawHeartbeats); err != nil {
		t.Fatal(err)
	}
	if rawHosts != 1 || rawHeartbeats != 768 {
		t.Fatalf("protected raw host=%d heartbeat=%d", rawHosts, rawHeartbeats)
	}
	var payload []byte
	if err := fixture.db.QueryRow(ctx, `select payload from telemetry_windows where monitoring_instance_id='mi_telemetry' and kind='host' and bucket_at=$1 and span_seconds=300`, old).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	var window telemetry.Window
	if err := json.Unmarshal(payload, &window); err != nil {
		t.Fatal(err)
	}
	if window.N != 1 || window.Stats["cpu_usage_pct"].Sum != 10 || len(window.Events) != 1 {
		t.Fatalf("host window=%+v", window)
	}
	if _, ok := window.Stats["mem_total_bytes"]; ok {
		t.Fatal("unknown capacity became a value")
	}
	if _, ok := window.Stats["net_in_bytes_per_sec"]; ok || window.NetworkScope != "" {
		t.Fatal("invalid network contributed to window")
	}
	var baselineCount int
	var baselineAvg float64
	if err := fixture.db.QueryRow(ctx, `select sample_count,avg_cpu_usage_pct from monitoring_instance_host_sample_daily_aggregates where monitoring_instance_id='mi_telemetry' and bucket_date=$1::date`, old).Scan(&baselineCount, &baselineAvg); err != nil {
		t.Fatal(err)
	}
	if baselineCount != 2 || baselineAvg != 20 {
		t.Fatalf("baseline=%d/%v", baselineCount, baselineAvg)
	}

	// Late data merges once into the existing window, without replacing the
	// complete finalized daily baseline or deleting the latest binding sample.
	exec(retentionTestInsertHostSQL, "mi_telemetry", old.Add(time.Second), 50.0)
	if _, err := repo.ApplyRetention(ctx, policy, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := fixture.db.QueryRow(ctx, `select payload from telemetry_windows where monitoring_instance_id='mi_telemetry' and kind='host' and bucket_at=$1 and span_seconds=300`, old).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(payload, &window); err != nil {
		t.Fatal(err)
	}
	if window.N != 2 || window.Stats["cpu_usage_pct"].Sum != 60 {
		t.Fatalf("late window=%+v", window)
	}
	if err := fixture.db.QueryRow(ctx, `select sample_count,avg_cpu_usage_pct from monitoring_instance_host_sample_daily_aggregates where monitoring_instance_id='mi_telemetry' and bucket_date=$1::date`, old).Scan(&baselineCount, &baselineAvg); err != nil {
		t.Fatal(err)
	}
	if baselineCount != 2 || baselineAvg != 20 {
		t.Fatalf("late baseline=%d/%v", baselineCount, baselineAvg)
	}

	// Delete failure rolls back both the merge and source-row removal.
	exec(retentionTestInsertHostSQL, "mi_telemetry", old.Add(2*time.Second), 70.0)
	exec(`create function telemetry_retention_reject() returns trigger language plpgsql as $$ begin raise exception 'injected'; end; $$`)
	exec(`create trigger telemetry_retention_reject before delete on host_samples for each row execute function telemetry_retention_reject()`)
	if _, err := repo.ApplyRetention(ctx, policy, now.Add(2*time.Minute)); err == nil {
		t.Fatal("expected injected failure")
	}
	if err := fixture.db.QueryRow(ctx, `select payload from telemetry_windows where monitoring_instance_id='mi_telemetry' and kind='host' and bucket_at=$1 and span_seconds=300`, old).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(payload, &window); err != nil {
		t.Fatal(err)
	}
	if window.N != 2 {
		t.Fatalf("uncommitted merge visible: %+v", window)
	}
	if err := fixture.db.QueryRow(ctx, `select count(*) from host_samples where monitoring_instance_id='mi_telemetry'`).Scan(&rawHosts); err != nil || rawHosts != 2 {
		t.Fatalf("rollback raw=%d err=%v", rawHosts, err)
	}
	exec(`drop trigger telemetry_retention_reject on host_samples`)

	// Old events without a backfill flag still rely on their matching raw
	// evidence. These rows must not also appear in a window.
	legacyAt := old.Add(-2 * time.Hour)
	exec(retentionTestInsertHostSQL, "mi_telemetry", legacyAt, 80.0)
	exec(`update host_samples set is_backfilled=true where monitoring_instance_id='mi_telemetry' and observed_at=$1`, legacyAt)
	exec(`insert into monitoring_instance_heartbeats(monitoring_instance_id,observed_at,received_at,agent_version,fingerprint,sync_batch_id,is_backfilled) values('mi_telemetry',$1,$2,'v1','fp','legacy-event',true)`, legacyAt, now)
	exec(`insert into state_change_events(event_id,object_type,object_id,event_type,summary,created_at) values('evt_legacy_telemetry','monitoring_instance','mi_telemetry','test','backfill evidence',$1)`, legacyAt)
	if _, err := repo.ApplyRetention(ctx, policy, now.AddDate(0, 0, 32)); err != nil {
		t.Fatal(err)
	}
	if err := fixture.db.QueryRow(ctx, `select count(*) from host_samples where monitoring_instance_id='mi_telemetry' and observed_at=$1 and is_backfilled`, legacyAt).Scan(&rawHosts); err != nil || rawHosts != 1 {
		t.Fatalf("legacy host evidence=%d err=%v", rawHosts, err)
	}
	if err := fixture.db.QueryRow(ctx, `select count(*) from monitoring_instance_heartbeats where monitoring_instance_id='mi_telemetry' and observed_at=$1 and is_backfilled`, legacyAt).Scan(&rawHeartbeats); err != nil || rawHeartbeats != 1 {
		t.Fatalf("legacy heartbeat evidence=%d err=%v", rawHeartbeats, err)
	}
	if err := fixture.db.QueryRow(ctx, `select payload from telemetry_windows where monitoring_instance_id='mi_telemetry' and kind='host' and bucket_at=$1 and span_seconds=3600`, old.Truncate(time.Hour)).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(payload, &window); err != nil {
		t.Fatal(err)
	}
	if window.N != 3 || window.Stats["cpu_usage_pct"].Sum != 130 {
		t.Fatalf("hourly promotion=%+v", window)
	}
	if _, err := repo.ApplyRetention(ctx, policy, now.AddDate(0, 0, 366)); err != nil {
		t.Fatal(err)
	}
	if err := fixture.db.QueryRow(ctx, `select payload from telemetry_windows where monitoring_instance_id='mi_telemetry' and kind='host' and bucket_at=$1 and span_seconds=86400`, startOfUTCDay(old)).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(payload, &window); err != nil {
		t.Fatal(err)
	}
	if window.N != 3 || window.Stats["cpu_usage_pct"].Sum != 130 {
		t.Fatalf("daily promotion=%+v", window)
	}
}
