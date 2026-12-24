package store

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/evidence"
	"houfeng/internal/center/retention"
)

func TestPostgresIntegrationTelemetryRetentionBoundedBatches(t *testing.T) {
	ctx := context.Background()
	fixture := newRecordsPostgresFixture(t, ctx)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := fixture.db.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`create table if not exists public.telemetry_windows(monitoring_instance_id text not null references monitoring_instances(monitoring_instance_id) on delete cascade,kind text not null,bucket_at timestamptz not null,span_seconds integer not null,payload jsonb not null,primary key(monitoring_instance_id,kind,bucket_at,span_seconds))`)
	exec(`grant select,insert,update,delete on public.telemetry_windows to ` + pgx.Identifier{fixture.runtime}.Sanitize())
	exec(`insert into monitoring_instances(monitoring_instance_id,vps_id,display_name,region,city,provider,lifecycle_status,monitoring_status,binding_status) values('mi_batch',$1,'Batch','','','','已退役','暂停','未绑定')`, testStoreRecordVPSID)
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	old := now.Add(-96 * time.Hour)
	exec(`insert into host_samples(monitoring_instance_id,observed_at,received_at,cpu_usage_pct,load_1,load_5,load_15,mem_used_pct,mem_available_bytes,swap_used_pct,disk_used_pct,inode_used_pct,net_in_bytes_per_sec,net_out_bytes_per_sec,cpu_iowait_pct,cpu_steal_pct,disk_read_bytes_per_sec,disk_write_bytes_per_sec,disk_busy_pct,uptime_seconds,sync_batch_id)
		select 'mi_batch',$1::timestamptz+n*interval '10 milliseconds',$1,10,1,1,1,20,1,0,10,10,0,0,0,0,0,0,0,1,n::text from generate_series(0,5004) n`, old)
	// A complete previous day must exist as a baseline before its 72h expiry.
	exec(retentionTestInsertHostSQL, "mi_batch", now.Add(-24*time.Hour), 25.0)
	exec(retentionTestInsertHostSQL, "mi_batch", now.Add(-72*time.Hour), 35.0)
	runtime := fixture.openDirectRuntimePool(t, ctx, "telemetry-batches", 2)
	repo := NewPostgresRetentionRepository(runtime)
	policy := retention.Policy{RawLayerDays: 30, AggregateLayerDays: 365}
	first, err := repo.ApplyRetention(ctx, policy, now)
	if err != nil {
		t.Fatal(err)
	}
	if first.DeletedHostSamples != 5000 || !first.More {
		t.Fatalf("first batch=%+v", first)
	}
	var count int
	if err := fixture.db.QueryRow(ctx, `select count(*) from host_samples where monitoring_instance_id='mi_batch' and observed_at=$1`, now.Add(-72*time.Hour)).Scan(&count); err != nil || count != 1 {
		t.Fatalf("72h boundary count=%d err=%v", count, err)
	}
	if err := fixture.db.QueryRow(ctx, `select sample_count from monitoring_instance_host_sample_daily_aggregates where monitoring_instance_id='mi_batch' and bucket_date=$1::date`, now.Add(-24*time.Hour)).Scan(&count); err != nil || count != 1 {
		t.Fatalf("recent daily baseline count=%d err=%v", count, err)
	}
	capture, err := NewPostgresRuntimeFactsRepository(runtime).LoadMonitoringHostEvidence(ctx, "mi_batch", evidence.TimeWindow{Start: old, End: old.Add(time.Hour)}, time.Hour, []string{"cpu_usage_pct"})
	if err != nil {
		t.Fatal(err)
	}
	if len(capture.Buckets) != 1 || len(capture.Buckets[0].Metrics) != 1 {
		t.Fatalf("mixed evidence = %+v", capture.Buckets)
	}
	metric := capture.Buckets[0].Metrics[0]
	if metric.SampleCount != 5005 || metric.Average == nil || *metric.Average != 10 || metric.P95 != nil {
		t.Fatalf("partial migration changed evidence: %+v", metric)
	}
	policy.CompactOnly = true
	second, err := repo.ApplyRetention(ctx, policy, now)
	if err != nil {
		t.Fatal(err)
	}
	if second.DeletedHostSamples != 5 || second.More {
		t.Fatalf("second batch=%+v", second)
	}
	if err := fixture.db.QueryRow(ctx, `select coalesce(sum((payload->>'N')::bigint),0) from telemetry_windows where monitoring_instance_id='mi_batch' and kind='host'`).Scan(&count); err != nil || count != 5005 {
		t.Fatalf("compacted count=%d err=%v", count, err)
	}
	if err := fixture.db.QueryRow(ctx, `select sample_count from monitoring_instance_host_sample_daily_aggregates where monitoring_instance_id='mi_batch' and bucket_date=$1::date`, old).Scan(&count); err != nil || count != 5005 {
		t.Fatalf("frozen baseline count=%d err=%v", count, err)
	}
	// The last archived sample is the only available predecessor. The
	// first sample after midnight should record the reboot independently.
	midnight := old.Truncate(24 * time.Hour).Add(24 * time.Hour)
	exec(retentionTestInsertHostSQL, "mi_batch", midnight, 9.0)
	exec(`update host_samples set uptime_seconds=0 where monitoring_instance_id='mi_batch' and observed_at=$1`, midnight)
	if _, err := repo.ApplyRetention(ctx, policy, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := fixture.db.QueryRow(ctx, `select jsonb_array_length(payload->'Events') from telemetry_windows where monitoring_instance_id='mi_batch' and bucket_at=$1`, midnight).Scan(&count); err != nil || count != 1 {
		t.Fatalf("missing midnight reboot events=%d err=%v", count, err)
	}
}
