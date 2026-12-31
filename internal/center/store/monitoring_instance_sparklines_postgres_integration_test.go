package store

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/contracts/agentapi"
)

func TestPostgresMonitoringSparklinesListEquivalence(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	db := openTemporaryRuntimeFactsPostgresDatabase(t, ctx)
	now := time.Now().UTC().Truncate(time.Second)
	since := now.Add(-24 * time.Hour)
	metrics := []string{"disk_used_pct", "cpu_usage_pct", "mem_used_pct"}
	for _, id := range []string{"edge", "empty", "archive", "dense"} {
		insertRuntimeFactsMonitoringInstance(t, ctx, db, id, "fp", since.Add(-time.Hour))
	}
	for i, offset := range []time.Duration{-time.Microsecond, 0, time.Hour - time.Microsecond, time.Hour, time.Hour, 2 * time.Hour, 3 * time.Hour, 24 * time.Hour, 25 * time.Hour} {
		at := since.Add(offset)
		insertRuntimeFactsHostSample(t, ctx, db, "edge", at, at, "fp", int64(i*10), 0, i == 4, fmt.Sprint(i))
	}
	// 0.1 + 1 + 0.55 rounds to 0.6 on average. Reversing the tied rows gives 0.5.
	for i, offset := range []time.Duration{4 * time.Hour, 4*time.Hour + time.Second, 4*time.Hour + time.Second} {
		at := since.Add(offset)
		insertRuntimeFactsHostSample(t, ctx, db, "edge", at, at, "fp", 0, 0, i == 2, fmt.Sprintf("tie-%d", i))
	}
	if _, err := db.Exec(ctx, `update host_samples set
		cpu_rates_valid = case when sync_batch_id = '1' then false when sync_batch_id = '2' then null else true end,
		cpu_iowait_pct = case when sync_batch_id = '5' then 101 else 0 end,
		cpu_steal_pct = case when sync_batch_id = '6' then -1 else 0 end,
		mem_used_pct = case sync_batch_id when '5' then 'NaN'::float8 when 'tie-0' then 0.1 when 'tie-1' then 1 when 'tie-2' then 0.55 else 0 end,
		disk_used_pct = case when sync_batch_id = '6' then 'Infinity'::float8 else 5 end`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `insert into host_samples
		(monitoring_instance_id, observed_at, received_at, agent_version, fingerprint, cpu_usage_pct,
		load_1, load_5, load_15, mem_used_pct, mem_available_bytes, mem_total_bytes, swap_used_pct,
		disk_used_pct, disk_total_bytes, inode_used_pct, net_in_bytes_per_sec, net_out_bytes_per_sec,
		cpu_iowait_pct, cpu_steal_pct, disk_read_bytes_per_sec, disk_write_bytes_per_sec, disk_busy_pct,
		uptime_seconds, maintenance_context, is_backfilled, sync_batch_id)
		select 'dense', $1::timestamptz + i * interval '15 seconds', $1, 'test', 'fp', (i%100)+0.05,
		0,0,0, (i%80)+0.15,0,0,0, (i%90)+0.25,0,0,0,0,0,0,0,0,0,i,false,false,'dense-'||i
		from generate_series(0,5759) i`, since); err != nil {
		t.Fatal(err)
	}
	repo := NewPostgresMonitoringInstanceSparklinesRepository(db)
	if result, err := repo.GetMonitoringInstanceSparklines(ctx, metrics, since, 24); err != nil || len(result) != 2 {
		t.Fatalf("raw-only list: instances=%d err=%v", len(result), err)
	}
	if _, err := db.Exec(ctx, `create table public.telemetry_windows (monitoring_instance_id text, kind text, bucket_at timestamptz, span_seconds int, payload jsonb)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `insert into public.telemetry_windows values
		('edge','host',$1,300,'{"Stats":{"cpu_usage_pct":{"N":3,"Sum":120}}}'),
		('archive','host',$1,7200,jsonb_build_object('First',$2::timestamptz,'Stats','{"disk_used_pct":{"N":2,"Sum":0}}'::jsonb))`, since.Add(59*time.Minute), since.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	snapshot := &PostgresMonitoringInstanceSparklinesRepository{db: tx, hasTelemetryWindows: true}
	for _, start := range []time.Time{since, since.Add(387 * time.Nanosecond)} {
		want, err := snapshot.readSparklineHistory(ctx, metrics, start, now, 24, false)
		if err != nil {
			t.Fatal(err)
		}
		got, err := snapshot.readSparklineHistory(ctx, metrics, start, now, 24, true)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("bucket mismatch at %v: got %v, want %v, err=%v", start, got, want, err)
		}
		if start == since {
			cpu := got["edge"]["cpu_usage_pct"]
			if value := got["edge"]["mem_used_pct"][4]; value == nil || *value != 0.6 {
				t.Fatalf("tied observations changed one-decimal rounding: %v", value)
			}
			if *cpu[0] != 35 || *cpu[1] != 35 || cpu[2] != nil || cpu[3] != nil || *cpu[23] != 75 || *got["archive"]["disk_used_pct"][1] != 0 || got["empty"] != nil {
				t.Fatal("unexpected weighted average, gap, endpoint, or archive-only result")
			}
		}
	}
	// Count binary DataRow frames independently of decoding and timing.
	for _, grouped := range []bool{false, true} {
		query, args := getRecentMonitoringInstanceSparklinesSQL, []any{since, false, agentapi.HostNetworkUplinkVersionSuffix}
		if grouped {
			query, args = listSparklineBucketsSQL, []any{since, listSparklineThresholds(since, now.Sub(since))}
		}
		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			t.Fatal(err)
		}
		count, bytes := 0, 0
		for rows.Next() {
			count++
			bytes += 7
			for _, field := range rows.RawValues() {
				bytes += 4 + len(field)
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if grouped && count > 2*24 {
			t.Fatalf("returned %d rows for two instances", count)
		}
		var elapsed []time.Duration
		for range 7 {
			start := time.Now()
			if _, err := snapshot.readSparklineHistory(ctx, metrics, since, now, 24, grouped); err != nil {
				t.Fatal(err)
			}
			elapsed = append(elapsed, time.Since(start))
		}
		slices.Sort(elapsed)
		t.Logf("grouped=%t rows=%d DataRow bytes=%d median read=%s", grouped, count, bytes, elapsed[3])
	}
}

func TestPostgresIntegrationMonitoringSparklinesNetworkScopes(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	db := openTemporaryRuntimeFactsPostgresDatabase(t, ctx)
	valid, invalid := true, false
	legacy := "v1.27.4"
	uplink := "dev" + agentapi.HostNetworkUplinkVersionSuffix
	samples := []struct {
		bucket  int
		version string
		valid   *bool
		in, out int64
	}{
		{0, legacy, &valid, 20, 40},
		{0, legacy, &valid, 60, 80},
		{1, uplink, &valid, 100, 200},
		{1, uplink, &valid, 300, 400},
		{2, uplink, &valid, 250, 350},
		{3, legacy, &valid, 1000, 2000},
		{3, uplink, &valid, 10, 20},
		{4, uplink, &valid, 7, 9},
		{4, legacy, &invalid, 9999, 9999},
		{5, legacy, nil, 1000, 1000},
		{5, uplink, &invalid, 1000, 1000},
		{6, legacy, &valid, 0, 0},
		{6, uplink, &invalid, 9999, 9999},
	}
	wantIn := []*float64{new(float64(40)), nil, new(float64(250)), nil, new(float64(7)), nil, new(float64(0)), nil}
	wantOut := []*float64{new(float64(60)), nil, new(float64(350)), nil, new(float64(9)), nil, new(float64(0)), nil}
	for _, duration := range []time.Duration{8 * time.Hour, 80 * time.Hour} {
		t.Run(duration.String(), func(t *testing.T) {
			start := time.Now().UTC().Add(-duration)
			id := fmt.Sprintf("mi_sparkline_network_%d", int(duration.Hours()))
			insertRuntimeFactsMonitoringInstance(t, ctx, db, id, "fp-network", start.Add(-time.Hour))
			for index, sample := range samples {
				observedAt := start.Add(duration*time.Duration(2*sample.bucket+1)/16 + time.Duration(index)*time.Second)
				batchID := fmt.Sprintf("sparkline-network-%d", index)
				insertRuntimeFactsHostSample(t, ctx, db, id, observedAt, observedAt.Add(time.Second), "fp-network", 20, sample.in, false, batchID)
				if _, err := db.Exec(ctx, `update host_samples set agent_version = $1, network_rates_valid = $2,
					net_out_bytes_per_sec = $3 where monitoring_instance_id = $4 and sync_batch_id = $5`,
					sample.version, sample.valid, sample.out, id, batchID); err != nil {
					t.Fatalf("set network sample %s: %v", batchID, err)
				}
			}
			repo := NewPostgresMonitoringInstanceSparklinesRepository(db)
			for _, metrics := range [][]string{{"net_in_bytes_per_sec", "net_out_bytes_per_sec", "mem_used_pct"}, {"mem_used_pct"}} {
				result, err := repo.GetMonitoringInstanceSparklines(ctx, metrics, start, 8)
				if err != nil {
					t.Fatal(err)
				}
				memory := result[id]["mem_used_pct"]
				if len(memory) != 8 || memory[3] == nil || *memory[3] != 0 {
					t.Fatalf("memory buckets = %v, want 8 buckets retaining mixed-scope samples", memory)
				}
				if len(metrics) == 1 {
					continue
				}
				for metric, want := range map[string][]*float64{"net_in_bytes_per_sec": wantIn, "net_out_bytes_per_sec": wantOut} {
					got := result[id][metric]
					if len(got) != len(want) {
						t.Fatalf("%s bucket count = %d, want %d", metric, len(got), len(want))
					}
					for index := range want {
						if (got[index] == nil) != (want[index] == nil) || got[index] != nil && *got[index] != *want[index] {
							t.Errorf("%s bucket %d = %v, want %v", metric, index, got[index], want[index])
						}
					}
				}
			}
		})
	}
}
