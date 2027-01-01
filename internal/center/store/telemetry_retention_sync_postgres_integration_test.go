package store

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/monitoringinstances"
	"houfeng/internal/center/retention"
	"houfeng/internal/center/syncing"
)

// Exercise both commit orders and sync during the open retention transaction.
func TestPostgresIntegrationTelemetryRetentionConcurrentSync(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	fixture := newRecordsPostgresFixture(t, ctx)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := fixture.db.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`create table if not exists public.telemetry_windows (
		monitoring_instance_id text not null references monitoring_instances(monitoring_instance_id) on delete cascade,
		kind text not null, bucket_at timestamptz not null, span_seconds integer not null,
		payload jsonb not null, primary key(monitoring_instance_id,kind,bucket_at,span_seconds))`)
	exec(`grant select, insert, update, delete on public.telemetry_windows to ` + pgx.Identifier{fixture.runtime}.Sanitize())
	runtime := fixture.openDirectRuntimePool(t, ctx, "telemetry-retention-sync", 4)
	now := syncInterleavingT2.Add(96 * time.Hour)
	policy := retention.Policy{RawLayerDays: 30, AggregateLayerDays: 365, CompactOnly: true}

	for _, order := range []string{"sync_first", "retention_open", "retention_commits_first"} {
		t.Run(order, func(t *testing.T) {
			prefix := "telemetry_" + order
			if order == "retention_open" {
				prefix += "_pending"
			} else if order == "retention_commits_first" {
				prefix = "telemetry_backfill_first"
			}
			seedSyncInterleavingFixture(t, ctx, fixture, prefix, monitoringinstances.LifecycleInUse)
			instance := "mi_" + prefix
			old := syncInterleavingT2.Add(-3 * time.Hour)
			exec(`update monitoring_instances set binding_epoch_started_at=$2 where monitoring_instance_id=$1`, instance, old.Add(-time.Hour))
			exec(retentionTestInsertHostSQL, instance, old, 10.0)
			exec(retentionTestInsertHostSQL, instance, old.Add(time.Second), 30.0)
			exec(`update host_samples set fingerprint=$2 where monitoring_instance_id=$1`, instance, "fp_"+prefix)

			tx, err := runtime.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(context.Background()) }()
			// Establish the same snapshot used by the retention pass and check
			// that it selects the older row but protects the latest bound row.
			hostIO, err := HostIOColumnsAvailable(ctx, tx)
			if err != nil {
				t.Fatal(err)
			}
			selected, err := loadTelemetryHosts(ctx, tx, now.Add(-72*time.Hour), now, hostIO)
			if err != nil {
				t.Fatal(err)
			}
			found := 0
			for _, row := range selected {
				if row.instance == instance {
					found++
					if !row.sample.At.Equal(old) {
						t.Fatalf("selected protected latest bound sample: %v", row.sample.At)
					}
				}
			}
			if found != 1 {
				t.Fatalf("selected %d old samples, want 1", found)
			}
			syncRepo := NewPostgresSyncRepository(runtime)
			syncRepo.now = func() time.Time { return syncInterleavingT2.Add(time.Second) }
			service := syncing.NewService(syncRepo, nil)
			batch, _ := syncInterleavingBatches(prefix)
			batch.Observations.ProbeObservations = nil
			batch.IPQualityReports = nil
			sync := func() {
				syncCtx, stop := context.WithTimeout(ctx, 3*time.Second)
				defer stop()
				requireSyncInterleavingSuccess(t, syncCtx, service, batch, syncing.ResultDispositionRecorded)
			}
			if order == "sync_first" {
				sync()
			}
			result, err := applyTelemetryRetention(ctx, tx, tx, policy, now, hostIO)
			if err != nil {
				t.Fatalf("retention after snapshot: %v", err)
			}
			if result.DeletedHostSamples < 1 {
				t.Fatalf("retention did not delete selected sample: %+v", result)
			}
			if order == "retention_open" {
				sync()
			}
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if order == "retention_commits_first" {
				sync()
			}
			var oldCount, latestCount, syncedCount, windowCount int
			if err := fixture.db.QueryRow(ctx, `select
				(select count(*) from host_samples where monitoring_instance_id=$1 and observed_at=$2),
				(select count(*) from host_samples where monitoring_instance_id=$1 and observed_at=$3),
				(select count(*) from host_samples where monitoring_instance_id=$1 and observed_at=$4),
				(select count(*) from telemetry_windows where monitoring_instance_id=$1 and kind='host')`,
				instance, old, old.Add(time.Second), syncInterleavingT2).Scan(&oldCount, &latestCount, &syncedCount, &windowCount); err != nil {
				t.Fatal(err)
			}
			if oldCount != 0 || latestCount != 1 || syncedCount != 1 || windowCount != 1 {
				t.Fatalf("old=%d latest=%d synced=%d windows=%d", oldCount, latestCount, syncedCount, windowCount)
			}
		})
	}
}
