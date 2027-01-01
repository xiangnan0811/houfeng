package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/monitoringinstances"
	"houfeng/internal/center/syncing"
	"houfeng/internal/contracts/agentapi"
)

type hostIOFailCommitTx struct{ pgx.Tx }

func (tx hostIOFailCommitTx) Commit(context.Context) error {
	return errors.New("injected commit failure")
}

func TestPostgresIntegrationHostIOSyncPersistence(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	fixture := newRecordsPostgresFixture(t, ctx)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := fixture.db.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	// Support fixtures at either the preceding or the current schema revision.
	exec(`alter table public.host_samples
		add column if not exists disk_await_ms double precision,
		add column if not exists disk_queue_depth double precision,
		add column if not exists io_psi_some_pct double precision,
		add column if not exists io_psi_full_pct double precision`)
	const prefix = "host_io_sync"
	seedSyncInterleavingFixture(t, ctx, fixture, prefix, monitoringinstances.LifecycleInUse)
	pool := fixture.openDirectRuntimePool(t, ctx, "host-io-sync", 4)
	repo := NewPostgresSyncRepository(pool)
	base, _ := syncInterleavingBatches(prefix)
	base.Observations.ProbeObservations = nil
	base.IPQualityReports = nil
	base.LiveSignal = nil
	makeBatch := func(sequence int64) syncing.Batch {
		batch := base
		batch.BatchSequence = sequence
		batch.AllocatedThrough = sequence
		return prepareSyncFixture(batch)
	}
	apply := func(batch syncing.Batch, disposition syncing.ResultDisposition, persisted bool) {
		t.Helper()
		result, err := repo.ApplyBatch(ctx, batch)
		if err != nil {
			t.Fatalf("sequence %d: %v", batch.BatchSequence, err)
		}
		if result.Disposition != disposition || result.HostIOPersisted != persisted {
			t.Fatalf("sequence %d: disposition=%s persisted=%v, want %s %v", batch.BatchSequence, result.Disposition, result.HostIOPersisted, disposition, persisted)
		}
	}
	zero, await, depth, some, full := 0.0, 12.5, 2.25, 30.0, 4.0
	first := makeBatch(1)
	first.Observations.HostSamples[0].DiskAwaitMS = &zero
	first.Observations.HostSamples[0].IOPSISomePct = &some
	backfill := first.Observations.HostSamples[0]
	backfill.ObservedAt = backfill.ObservedAt.Add(-time.Minute)
	backfill.IsBackfilled = true
	backfill.DiskAwaitMS, backfill.DiskQueueDepth = &await, &depth
	backfill.IOPSISomePct, backfill.IOPSIFullPct = nil, &full
	first.Observations.HostSamples = append(first.Observations.HostSamples, backfill)
	// Compute the ordinary receipt identity over the actual batch, independently
	// of the supplemental values.
	first = prepareSyncFixture(first)
	apply(first, syncing.ResultDispositionRecorded, true)

	rows, err := pool.Query(ctx, `select disk_await_ms, disk_queue_depth, io_psi_some_pct, io_psi_full_pct, is_backfilled
		from host_samples where monitoring_instance_id=$1 and sync_batch_id=$2 order by observed_at`, first.MonitoringInstanceID, first.Observations.HostSamples[0].SyncBatchID)
	if err != nil {
		t.Fatal(err)
	}
	var readings [][4]*float64
	var backfilled []bool
	for rows.Next() {
		var values [4]*float64
		var b bool
		if err := rows.Scan(&values[0], &values[1], &values[2], &values[3], &b); err != nil {
			t.Fatal(err)
		}
		readings = append(readings, values)
		backfilled = append(backfilled, b)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	rows.Close()
	valueIs := func(p *float64, want float64) bool { return p != nil && *p == want }
	if len(readings) != 2 || !backfilled[0] || backfilled[1] ||
		!valueIs(readings[0][0], await) || !valueIs(readings[0][1], depth) || readings[0][2] != nil || !valueIs(readings[0][3], full) ||
		!valueIs(readings[1][0], zero) || readings[1][1] != nil || !valueIs(readings[1][2], some) || readings[1][3] != nil {
		t.Fatalf("unexpected persisted readings: %#v backfilled=%v", readings, backfilled)
	}

	// A replay with altered supplemental data has the same core receipt and
	// must not update the committed row or claim a second persistence.
	retry := first
	retry.Observations.HostSamples = append(retry.Observations.HostSamples[:0:0], first.Observations.HostSamples...)
	retry.Observations.HostSamples[0].DiskAwaitMS = &await
	apply(retry, syncing.ResultDispositionExactDuplicate, false)
	var count int
	var saved *float64
	if err := pool.QueryRow(ctx, `select count(*), min(disk_await_ms) from host_samples where monitoring_instance_id=$1 and sync_batch_id=$2`, first.MonitoringInstanceID, first.Observations.HostSamples[0].SyncBatchID).Scan(&count, &saved); err != nil {
		t.Fatal(err)
	}
	if count != 2 || !valueIs(saved, 0) {
		t.Fatalf("replay changed rows: count=%d minimum=%v", count, saved)
	}

	plain := makeBatch(2)
	apply(plain, syncing.ResultDispositionRecorded, false)
	var allNull bool
	if err := pool.QueryRow(ctx, `select disk_await_ms is null and disk_queue_depth is null and io_psi_some_pct is null and io_psi_full_pct is null
		from host_samples where monitoring_instance_id=$1 and sync_batch_id=$2`, plain.MonitoringInstanceID, plain.Observations.HostSamples[0].SyncBatchID).Scan(&allNull); err != nil || !allNull {
		t.Fatalf("ordinary sample diagnostics: all null=%v err=%v", allNull, err)
	}

	// The independent observation writer uses the same insertion path.
	direct := makeBatch(6).Observations
	direct.HostSamples[0].ReceivedAt = time.Now().UTC()
	direct.HostSamples[0].DiskQueueDepth = &zero
	if err := NewPostgresObservationRepository(pool).RecordBatch(ctx, direct); err != nil {
		t.Fatalf("direct observation writer: %v", err)
	}
	if err := pool.QueryRow(ctx, `select disk_queue_depth from host_samples where monitoring_instance_id=$1 and sync_batch_id=$2`, direct.MonitoringInstanceID, direct.HostSamples[0].SyncBatchID).Scan(&saved); err != nil || !valueIs(saved, zero) {
		t.Fatalf("direct observation diagnostic=%v err=%v", saved, err)
	}

	// A failure after recording the receipt must roll back both receipt and
	// sample, and retrying the same identity must actually record it.
	exec(`alter table public.host_samples add constraint host_io_sync_test_failure check (disk_await_ms is distinct from 999::float8)`)
	failValue := 999.0
	failed := makeBatch(3)
	failed.Observations.HostSamples[0].DiskAwaitMS = &failValue
	result, err := repo.ApplyBatch(ctx, failed)
	if err == nil || result.HostIOPersisted {
		t.Fatalf("failed insertion: result=%+v err=%v", result, err)
	}
	if err := pool.QueryRow(ctx, `select (select count(*) from agent_batch_receipts where session_id=$1 and batch_sequence=$2) +
		(select count(*) from host_samples where monitoring_instance_id=$3 and sync_batch_id=$4)`, failed.SessionID, failed.BatchSequence, failed.MonitoringInstanceID, failed.Observations.HostSamples[0].SyncBatchID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("failed batch left %d receipts or samples", count)
	}
	exec(`alter table public.host_samples drop constraint host_io_sync_test_failure`)
	apply(failed, syncing.ResultDispositionRecorded, true)

	commitBatch := makeBatch(8)
	commitBatch.Observations.HostSamples[0].DiskAwaitMS = &zero
	commitRepo := NewPostgresSyncRepository(pool)
	commitRepo.beginTx = func(ctx context.Context, options pgx.TxOptions) (syncBatchTx, error) {
		tx, err := pool.BeginTx(ctx, options)
		if err != nil {
			return nil, err
		}
		return hostIOFailCommitTx{Tx: tx}, nil
	}
	result, err = commitRepo.ApplyBatch(ctx, commitBatch)
	if err == nil || result.HostIOPersisted {
		t.Fatalf("failed commit: result=%+v err=%v", result, err)
	}
	if err := pool.QueryRow(ctx, `select (select count(*) from agent_batch_receipts where session_id=$1 and batch_sequence=$2) +
		(select count(*) from host_samples where monitoring_instance_id=$3 and sync_batch_id=$4)`, commitBatch.SessionID, commitBatch.BatchSequence, commitBatch.MonitoringInstanceID, commitBatch.Observations.HostSamples[0].SyncBatchID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("failed commit left %d receipts or samples: %v", count, err)
	}
	apply(commitBatch, syncing.ResultDispositionRecorded, true)

	deferred := makeBatch(int64(agentapi.SyncReplayWindow) + 1)
	deferred.Observations.HostSamples[0].DiskAwaitMS = &await
	apply(deferred, syncing.ResultDispositionDeferred, false)
	exec(`update monitoring_instances set monitoring_status=$2 where monitoring_instance_id=$1`, first.MonitoringInstanceID, monitoringinstances.MonitoringPaused)
	suppressed := makeBatch(4)
	suppressed.Observations.HostSamples[0].DiskAwaitMS = &await
	apply(suppressed, syncing.ResultDispositionSuppressed, false)
	exec(`update monitoring_instances set monitoring_status=$2 where monitoring_instance_id=$1`, first.MonitoringInstanceID, monitoringinstances.MonitoringEnabled)

	// Partial capability also uses the legacy insert, without persisting a
	// misleading subset of the supplemental values.
	exec(`alter table public.host_samples drop column io_psi_full_pct`)
	partial := makeBatch(5)
	partial.Observations.HostSamples[0].DiskAwaitMS = &await
	apply(partial, syncing.ResultDispositionRecorded, false)
	if err := pool.QueryRow(ctx, `select disk_await_ms is null from host_samples where monitoring_instance_id=$1 and sync_batch_id=$2`, partial.MonitoringInstanceID, partial.Observations.HostSamples[0].SyncBatchID).Scan(&allNull); err != nil || !allNull {
		t.Fatalf("partial schema persisted a subset: null=%v err=%v", allNull, err)
	}

	// The previous schema has none of the columns; core data still commits.
	exec(`alter table public.host_samples drop column disk_await_ms, drop column disk_queue_depth,
		drop column io_psi_some_pct`)
	legacy := makeBatch(7)
	legacy.Observations.HostSamples[0].DiskAwaitMS = &zero
	apply(legacy, syncing.ResultDispositionRecorded, false)
	if err := pool.QueryRow(ctx, `select count(*) from host_samples where monitoring_instance_id=$1 and sync_batch_id=$2`, legacy.MonitoringInstanceID, legacy.Observations.HostSamples[0].SyncBatchID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("old schema stored %d samples, want 1", count)
	}
}
