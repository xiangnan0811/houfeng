package store

import (
	"context"
	"reflect"
	"testing"
	"time"

	"houfeng/db/migrations"
	"houfeng/internal/center/retention"
	"houfeng/internal/center/runtimefacts"
)

func TestPostgresIntegrationHostIOHistory(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	db := openTemporaryRuntimeFactsPostgresDatabase(t, ctx)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	const id = "mi_io_history"
	now := time.Now().UTC().Truncate(time.Hour)
	old := now.Add(-96 * time.Hour)
	insertRuntimeFactsMonitoringInstance(t, ctx, db, id, "bound", old.Add(-time.Hour))
	insert := func(at time.Time, backfilled bool, batch string) {
		t.Helper()
		insertRuntimeFactsHostSample(t, ctx, db, id, at, now, "bound", 10, 0, backfilled, batch)
	}
	insert(old, false, "legacy")
	insert(now.Add(-3*time.Second), false, "missing")
	insert(now.Add(-2*time.Second), true, "zero")
	insert(now.Add(-time.Second), false, "latest")
	repo := NewPostgresRuntimeFactsRepository(db)
	read := func(w runtimefacts.WindowRequest) runtimefacts.MonitoringInstanceRuntimeFacts {
		t.Helper()
		facts, err := repo.GetMonitoringInstanceRuntimeFacts(ctx, id, w)
		if err != nil {
			t.Fatal(err)
		}
		return facts
	}
	realtime := runtimefacts.WindowRequest{Key: "realtime", StartedAt: now.Add(-time.Hour), EndedAt: now, BucketCount: 720}
	checkLegacy := func() {
		t.Helper()
		if available, err := HostIOColumnsAvailable(ctx, db); err != nil || available {
			t.Fatalf("legacy capability=%v err=%v", available, err)
		}
		f := read(realtime)
		last := f.HostMetricPoints[719]
		if f.LatestHostSample == nil || f.LatestHostSample.DiskAwaitMS != nil || len(f.RecentHostSamples) != 3 || f.RecentHostSamples[2].DiskAwaitMS != nil || last.SampleCount != 3 || last.DiskAwaitMS != nil || last.DiskQueueDepth != nil || last.IOPSISomePct != nil || last.IOPSIFullPct != nil || last.CPUUsagePct == nil || *last.CPUUsagePct != 10 {
			t.Fatalf("legacy projection: %#v", last)
		}
	}
	checkLegacy()
	applyFragment := func(name string) {
		t.Helper()
		fragment, err := migrations.OrdinaryComposeFS.ReadFile("ordinary_compose/" + name)
		if err != nil {
			t.Fatal(err)
		}
		exec(string(fragment))
	}
	applyFragment("0091_telemetry_windows.sql")
	checkLegacy()
	compact := func(at time.Time) {
		t.Helper()
		_, err := NewPostgresRetentionRepository(db).ApplyRetention(ctx, retention.Policy{RawLayerDays: 30, AggregateLayerDays: 365, CompactOnly: true}, at)
		if err != nil {
			t.Fatal(err)
		}
	}
	compact(now)
	func() {
		tx, err := db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		if _, err := tx.Exec(ctx, `alter table host_samples add disk_await_ms float8, add disk_queue_depth float8, add io_psi_some_pct float8`); err != nil {
			t.Fatal(err)
		}
		if ok, err := HostIOColumnsAvailable(ctx, tx); err != nil || ok {
			t.Fatalf("partial schema capability=%v err=%v", ok, err)
		}
		windows, io, err := telemetryCapabilities(ctx, tx)
		if err != nil || !windows || io {
			t.Fatalf("partial read schema: windows=%v I/O=%v err=%v", windows, io, err)
		}
	}()
	applyFragment("0092_host_io_pressure.sql")
	exec(`update host_samples set disk_await_ms=12, disk_queue_depth=0.5, io_psi_some_pct=100 where sync_batch_id='latest'`)
	if available, err := HostIOColumnsAvailable(ctx, db); err != nil || !available {
		t.Fatalf("full capability=%v err=%v", available, err)
	}
	exec(`update host_samples set disk_await_ms=0, io_psi_full_pct=0 where sync_batch_id='zero'`)
	exec(`update host_samples set io_psi_full_pct=2, cpu_rates_valid=false, network_rates_valid=false where sync_batch_id='latest'`)
	exec(`update host_samples set disk_await_ms='NaN', disk_queue_depth=-1, io_psi_some_pct=101, io_psi_full_pct='Infinity' where sync_batch_id='missing'`)
	f := read(realtime)
	latest := f.LatestHostSample
	if latest == nil || latest.DiskAwaitMS == nil || *latest.DiskAwaitMS != 12 || latest.DiskQueueDepth == nil || *latest.DiskQueueDepth != 0.5 || latest.IOPSISomePct == nil || *latest.IOPSISomePct != 100 || latest.IOPSIFullPct == nil || *latest.IOPSIFullPct != 2 {
		t.Fatalf("latest=%#v", latest)
	}
	missing, zero := f.RecentHostSamples[0], f.RecentHostSamples[1]
	if missing.DiskAwaitMS != nil || missing.DiskQueueDepth != nil || missing.IOPSISomePct != nil || missing.IOPSIFullPct != nil || !zero.IsBackfilled || zero.DiskAwaitMS == nil || *zero.DiskAwaitMS != 0 || zero.IOPSIFullPct == nil || *zero.IOPSIFullPct != 0 {
		t.Fatalf("seed did not preserve independent nulls and zeros: %#v %#v", missing, zero)
	}
	// Merge a new backfill into an archive created before these metrics existed.
	late := old.Add(time.Minute)
	insert(late, true, "late")
	exec(`update host_samples set disk_await_ms=99,disk_queue_depth=2.5,io_psi_some_pct=8,io_psi_full_pct=0 where sync_batch_id='late'`)
	compact(now)
	for _, tc := range []struct {
		key            string
		hours, buckets int
	}{
		{"realtime", 1, 720}, {"24h", 24, 288}, {"7d", 168, 336}, {"30d", 720, 720}, {"90d", 2160, 720}, {"1y", 8760, 730}, {"all", 0, 720},
	} {
		t.Run(tc.key, func(t *testing.T) {
			w := runtimefacts.WindowRequest{Key: tc.key, StartedAt: now.Add(-time.Duration(tc.hours) * time.Hour), EndedAt: now, BucketCount: tc.buckets}
			facts := read(w)
			p := facts.HostMetricPoints[len(facts.HostMetricPoints)-1]
			if p.SampleCount != 3 || p.DiskAwaitMS == nil || *p.DiskAwaitMS != 6 || p.DiskQueueDepth == nil || *p.DiskQueueDepth != 0.5 || p.IOPSISomePct == nil || *p.IOPSISomePct != 100 || p.IOPSIFullPct == nil || *p.IOPSIFullPct != 1 {
				t.Fatalf("bucket averages=%#v", p)
			}
			if tc.hours == 1 || tc.hours == 24 {
				return
			}
			var legacySeen, lateSeen bool
			for _, point := range facts.HostMetricPoints {
				if point.ObservedAt.Equal(old) && point.PrecisionSeconds > 0 {
					legacySeen = point.DiskAwaitMS == nil
				}
				if point.ObservedAt.Equal(late) && point.PrecisionSeconds > 0 {
					lateSeen = point.DiskAwaitMS != nil && *point.DiskAwaitMS == 99 && point.DiskQueueDepth != nil && *point.DiskQueueDepth == 2.5 && point.IOPSISomePct != nil && *point.IOPSISomePct == 8 && point.IOPSIFullPct != nil && *point.IOPSIFullPct == 0
				}
			}
			if !legacySeen || !lateSeen {
				t.Fatalf("legacy=%v late=%v", legacySeen, lateSeen)
			}
			if tc.key == "30d" {
				w.HostPointsOnly = true
				if !reflect.DeepEqual(facts.HostMetricPoints, read(w).HostMetricPoints) {
					t.Fatal("baseline changed I/O points")
				}
			}
		})
	}
	for _, stage := range []struct{ days, span int }{{0, 300}, {31, 3600}, {366, 86400}} {
		if stage.days > 0 {
			compact(now.AddDate(0, 0, stage.days))
		}
		windows, err := LoadTelemetryWindows(ctx, db, id, "host", old, late)
		if err != nil || len(windows) != 1 || windows[0].SpanSeconds != stage.span {
			t.Fatalf("stage %d: %d windows, %v", stage.span, len(windows), err)
		}
		payload := windows[0].Payload
		stat := payload.Stats["disk_await_ms"]
		if payload.N != 2 || payload.Backfilled != 1 || stat.N != 1 || stat.Backfilled != 1 || stat.Sum != 99 || !stat.MaxAt.Equal(late) || payload.Stats["io_psi_full_pct"].N != 1 {
			t.Fatalf("stage %d lost I/O or counted missing values: %#v", stage.span, stat)
		}
	}
}
