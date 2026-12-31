package incidents

import (
	"context"
	"log/slog"
	"math"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/monitoringinstances"
	"houfeng/internal/center/runtimefacts"
	centersettings "houfeng/internal/center/settings"
)

// These temporary tables exercise the production SQL against PostgreSQL while
// keeping the raw oracle and all writes inside one disposable session.
func incidentSummaryTestDB(t *testing.T) (*pgx.Conn, context.Context) {
	t.Helper()
	if os.Getenv("HOUFENG_POSTGRES_INTEGRATION") != "1" {
		t.Skip("HOUFENG_POSTGRES_INTEGRATION=1 is required")
	}
	url := strings.TrimSpace(os.Getenv("HOUFENG_DATABASE_URL"))
	if url == "" {
		t.Fatal("HOUFENG_DATABASE_URL is required when integration tests are enabled")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatalf("connect PostgreSQL: %v", err)
	}
	t.Cleanup(func() { conn.Close(context.Background()) })
	_, err = conn.Exec(ctx, `
		create temporary table host_samples (
			id bigserial, monitoring_instance_id text, observed_at timestamptz, received_at timestamptz,
			is_backfilled boolean, maintenance_context boolean, cpu_usage_pct float8, cpu_rates_valid boolean,
			load_5 float8, mem_used_pct float8, mem_available_bytes bigint, swap_used_pct float8,
			cpu_iowait_pct float8, cpu_steal_pct float8, disk_used_pct float8, inode_used_pct float8);
		create temporary table probe_items (probe_item_id text, probe_kind text);
		create temporary table probe_observations (
			id bigserial, target_id text, probe_item_id text, monitoring_instance_id text,
			observed_at timestamptz, received_at timestamptz, is_backfilled boolean,
			maintenance_context boolean, result_kind text, latency_ms integer,
			tls_expiry_days integer, error_summary text)`)
	if err != nil {
		t.Fatalf("create temporary incident tables: %v", err)
	}
	return conn, ctx
}

// Use the real bounded disk and trend reads while isolating unrelated service dependencies.
type overflowServiceSnapshots struct {
	*fakeSnapshotReader
	postgres *PostgresSnapshotReader
}

func (s *overflowServiceSnapshots) GetLatestDiskSample(ctx context.Context, id string, since time.Time) (*runtimefacts.HostSample, error) {
	return s.postgres.GetLatestDiskSample(ctx, id, since)
}

func (s *overflowServiceSnapshots) GetHostTrendSummary(ctx context.Context, id string, since time.Time) (HostTrendSummary, error) {
	return s.postgres.GetHostTrendSummary(ctx, id, since)
}

func TestPostgresIntegrationHostTrendOverflowDoesNotBlockDiskIncident(t *testing.T) {
	conn, ctx := incidentSummaryTestDB(t)
	reader := &PostgresSnapshotReader{db: conn}
	now := time.Date(2026, 8, 31, 12, 0, 0, 0, time.UTC)
	type sample struct {
		at                      time.Time
		load                    float64
		maintenance, backfilled bool
	}
	samples := []sample{
		{at: now, load: 0},
		{at: now.Add(-time.Hour), load: 1e308},
		{at: now.Add(-2 * time.Hour), load: 1e308},
		{at: now.Add(-3 * time.Hour), load: 0},
		{at: now.Add(-4 * time.Hour), load: 1e308, maintenance: true},
		{at: now.Add(-5 * time.Hour), load: 1e308, backfilled: true},
		{at: now.Add(-25 * time.Hour), load: 1e308},
	}
	var raw []MonitoringInstanceResourceSample
	for _, s := range samples {
		_, err := conn.Exec(ctx, `insert into host_samples (monitoring_instance_id, observed_at, received_at, is_backfilled, maintenance_context, cpu_usage_pct, cpu_rates_valid, load_5, mem_used_pct, mem_available_bytes, swap_used_pct, cpu_iowait_pct, cpu_steal_pct, disk_used_pct, inode_used_pct) values ('host', $1, $1, $2, $3, 20, true, $4, 10, 100, 0, 1, 1, 99, 10)`, s.at, s.backfilled, s.maintenance, s.load)
		if err != nil {
			t.Fatal(err)
		}
		if !s.at.Before(now.Add(-24 * time.Hour)) {
			raw = append(raw, MonitoringInstanceResourceSample{ObservedAt: s.at, ReceivedAt: s.at, NormalizedLoad5: s.load, CPUUsagePct: 20, CPUIOWaitPct: 1, CPUStealPct: 1, MaintenanceContext: s.maintenance, IsBackfilled: s.backfilled})
		}
	}
	got, err := reader.GetHostTrendSummary(ctx, "host", now.Add(-24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	want := summarizeHostTrend(raw)
	if got.Head == nil || !got.Head.ObservedAt.Equal(now) || got.Head.MaintenanceContext || got.Head.IsBackfilled || got.Count != 4 || !got.Newest.Equal(now) || !got.Oldest.Equal(now.Add(-3*time.Hour)) || !math.IsInf(got.LoadTotal, 1) || got.LoadTotal != want.LoadTotal || got.IOWaitTotal != 4 || got.StealTotal != 4 || !got.CPUUsable {
		t.Fatalf("overflow summary = %#v, raw summary = %#v", got, want)
	}
	baselineCPU := 1.0
	baselines := []MonitoringInstanceHostDailyAggregate{{SampleCount: 10, AvgLoad5: 0.8, AvgCPUIOWaitPct: &baselineCPU, AvgCPUStealPct: &baselineCPU}}
	previous := &IncidentRecord{ObjectType: ObjectTypeMonitoringInstance, ObjectID: "host", IncidentClass: IncidentMonitoringInstanceTrendDegradation, Severity: SeverityAlert}
	result := evaluateMonitoringInstanceTrendSummary(previous, "host", got, baselines, centersettings.DefaultIncidentTriggers().HostTrend)
	if result.Current == nil || result.Current.Severity != SeverityNotice {
		t.Fatalf("overflow trend = %#v, want notice severity", result)
	}
	rawResult := EvaluateMonitoringInstanceTrendDegradation(previous, "host", raw, baselines)
	// pgx scans timestamptz in local time; compare the same instant, not its location.
	for _, r := range []*EvaluationResult{&result, &rawResult} {
		if r.Current != nil {
			r.Current.LastEvaluatedAt = r.Current.LastEvaluatedAt.UTC()
		}
	}
	if !reflect.DeepEqual(result, rawResult) {
		t.Fatalf("overflow trend = %#v (current %+v), raw trend = %#v (current %+v)", result, result.Current, rawResult, rawResult.Current)
	}

	snapshots := &overflowServiceSnapshots{fakeSnapshotReader: &fakeSnapshotReader{monitoringInstanceAggregates: map[string][]MonitoringInstanceHostDailyAggregate{"host": baselines}}, postgres: reader}
	writer := &fakeMutationWriter{}
	repo := &fakeMonitoringInstanceRepo{getMonitoringInstanceResult: monitoringinstances.Record{MonitoringInstanceID: "host", MonitoringStatus: monitoringinstances.MonitoringEnabled, LifecycleStatus: monitoringinstances.LifecycleInUse, LastHeartbeatAt: &now}}
	service := NewService(repo, &fakeTargetRepo{}, snapshots, writer, nil, slog.Default(), time.Minute, time.Minute)
	if err := service.evaluateMonitoringInstance(ctx, "host", now); err != nil {
		t.Fatalf("evaluate with overflowing trend: %v", err)
	}
	if !mutationsContainIncident(writer.mutations, IncidentMonitoringInstanceDiskPressure) {
		t.Fatalf("mutations = %#v, want fresh disk pressure incident", writer.mutations)
	}

	if _, err := conn.Exec(ctx, `update host_samples set cpu_rates_valid = false where observed_at = $1`, now); err != nil {
		t.Fatal(err)
	}
	invalid, err := reader.GetHostTrendSummary(ctx, "host", now.Add(-24*time.Hour))
	if err != nil || invalid.CPUUsable || !math.IsInf(invalid.LoadTotal, 1) {
		t.Fatalf("overflow summary with invalid CPU = %#v, error %v", invalid, err)
	}
	result = evaluateMonitoringInstanceTrendSummary(previous, "host", invalid, baselines, centersettings.DefaultIncidentTriggers().HostTrend)
	if result.Current == nil || result.Current.Severity != SeverityAlert || result.Transition != TransitionNoop {
		t.Fatalf("overflow trend with invalid CPU = %#v, want previous alert retained", result)
	}
}

func TestPostgresIntegrationIncidentSummaryParity(t *testing.T) {
	conn, ctx := incidentSummaryTestDB(t)
	reader := &PostgresSnapshotReader{db: conn}
	now := time.Date(2026, 8, 31, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name       string
		valid      *bool
		cpu        float64
		suppressed bool
	}{
		{"legacy", nil, 20, false},
		{"valid", new(true), 20, false},
		{"invalid marker", new(false), 20, false},
		{"invalid range", new(true), 101, false},
		{"nan", nil, math.NaN(), false},
		{"suppressed head", new(true), 20, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := conn.Exec(ctx, `truncate host_samples restart identity`); err != nil {
				t.Fatal(err)
			}
			for i := range 4 {
				at := now.Add(-time.Duration(i) * 15 * time.Minute)
				_, err := conn.Exec(ctx, `insert into host_samples (monitoring_instance_id, observed_at, received_at, is_backfilled, maintenance_context, cpu_usage_pct, cpu_rates_valid, load_5, mem_used_pct, mem_available_bytes, swap_used_pct, cpu_iowait_pct, cpu_steal_pct, disk_used_pct, inode_used_pct) values ('host', $1, $1, false, $2, $3, $4, $5, 10, 100, 0, 8, 3, $6, 40)`, at, tc.suppressed && i == 0, tc.cpu, tc.valid, 1.6, float64(85+i))
				if err != nil {
					t.Fatal(err)
				}
			}
			// Same timestamps and receipt: the last id wins, while both count.
			_, err := conn.Exec(ctx, `insert into host_samples (monitoring_instance_id, observed_at, received_at, is_backfilled, maintenance_context, cpu_usage_pct, cpu_rates_valid, load_5, mem_used_pct, mem_available_bytes, swap_used_pct, cpu_iowait_pct, cpu_steal_pct, disk_used_pct, inode_used_pct) values ('host', $1, $1, false, $2, $3, $4, 1.6, 10, 100, 0, 8, 3, 97, 41)`, now, tc.suppressed, tc.cpu, tc.valid)
			if err != nil {
				t.Fatal(err)
			}
			rows, err := conn.Query(ctx, `select observed_at, received_at, cpu_usage_pct, cpu_rates_valid, load_5, cpu_iowait_pct, cpu_steal_pct, maintenance_context, is_backfilled from host_samples where monitoring_instance_id='host' and observed_at >= $1 order by observed_at desc, is_backfilled asc, received_at desc, id desc`, now.Add(-24*time.Hour))
			if err != nil {
				t.Fatal(err)
			}
			var raw []MonitoringInstanceResourceSample
			for rows.Next() {
				var s MonitoringInstanceResourceSample
				if err := rows.Scan(&s.ObservedAt, &s.ReceivedAt, &s.CPUUsagePct, &s.CPURatesValid, &s.NormalizedLoad5, &s.CPUIOWaitPct, &s.CPUStealPct, &s.MaintenanceContext, &s.IsBackfilled); err != nil {
					t.Fatal(err)
				}
				raw = append(raw, s)
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			rows.Close()
			want := summarizeHostTrend(raw)
			got, err := reader.GetHostTrendSummary(ctx, "host", now.Add(-24*time.Hour))
			if err != nil {
				t.Fatal(err)
			}
			if got.Count != want.Count || !got.Newest.Equal(want.Newest) || !got.Oldest.Equal(want.Oldest) || got.LoadTotal != want.LoadTotal || got.CPUUsable != want.CPUUsable || got.Head.MaintenanceContext != want.Head.MaintenanceContext || (got.CPUUsable && (got.IOWaitTotal != want.IOWaitTotal || got.StealTotal != want.StealTotal)) {
				t.Fatalf("host summary = %#v, raw oracle = %#v", got, want)
			}
			baselineCPU := 1.0
			baselines := []MonitoringInstanceHostDailyAggregate{{SampleCount: 10, AvgLoad5: 0.8, AvgCPUIOWaitPct: &baselineCPU, AvgCPUStealPct: &baselineCPU}}
			previous := &IncidentRecord{ObjectType: ObjectTypeMonitoringInstance, ObjectID: "host", IncidentClass: IncidentMonitoringInstanceTrendDegradation, Severity: SeverityNotice}
			for _, prior := range []*IncidentRecord{nil, previous} {
				if gotResult, wantResult := evaluateMonitoringInstanceTrendSummary(prior, "host", got, baselines, centersettings.DefaultIncidentTriggers().HostTrend), EvaluateMonitoringInstanceTrendDegradation(prior, "host", raw, baselines); !reflect.DeepEqual(gotResult, wantResult) {
					t.Fatalf("host transition = %#v, raw = %#v", gotResult, wantResult)
				}
			}
			if !tc.suppressed {
				result := evaluateMonitoringInstanceTrendSummary(nil, "host", got, baselines, centersettings.DefaultIncidentTriggers().HostTrend)
				if result.Current == nil || (got.CPUUsable && result.Current.Severity != SeverityAlert) || (!got.CPUUsable && result.Current.Severity != SeverityNotice) {
					t.Fatalf("host trend with CPU usable=%v: %#v", got.CPUUsable, result)
				}
			}
			latest, err := reader.GetLatestDiskSample(ctx, "host", now.Add(-30*time.Minute))
			if err != nil || latest == nil || latest.DiskUsedPct != 97 || latest.InodeUsedPct != 41 {
				t.Fatalf("disk id winner = %#v, error %v", latest, err)
			}
		})
	}

	if _, err := conn.Exec(ctx, `insert into probe_items values ('item-a', 'http'), ('item-b', 'tcp'), ('item-c', 'tls')`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name       string
		result     string
		suppressed bool
		latency    int
	}{
		{"failures", "failure", false, 250}, {"success recovery", "success", false, 100}, {"suppressed recovery", "success", true, 100}, {"latency threshold", "success", false, 250},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := conn.Exec(ctx, `truncate probe_observations restart identity`); err != nil {
				t.Fatal(err)
			}
			for _, item := range []string{"item-a", "item-b", "item-c"} {
				for _, executor := range []string{"host-a", "host-b"} {
					for i := range 4 {
						at := now.Add(-time.Duration(i) * 15 * time.Minute)
						_, err := conn.Exec(ctx, `insert into probe_observations (target_id, probe_item_id, monitoring_instance_id, observed_at, received_at, is_backfilled, maintenance_context, result_kind, latency_ms, tls_expiry_days, error_summary) values ('target', $1, $2, $3, $3, false, $4, $5, $6, case when $1 = 'item-c' then 31 else null end, 'failure detail')`, item, executor, at, tc.suppressed && i == 0, tc.result, tc.latency)
						if err != nil {
							t.Fatal(err)
						}
					}
				}
			}
			if tc.name == "failures" {
				// Equal observed and received times use id descending, including when results differ.
				_, err := conn.Exec(ctx, `insert into probe_observations (target_id, probe_item_id, monitoring_instance_id, observed_at, received_at, is_backfilled, maintenance_context, result_kind, latency_ms, tls_expiry_days, error_summary) values ('target', 'item-b', 'host-b', $1, $1, false, false, 'success', 100, null, 'tie winner')`, now)
				if err != nil {
					t.Fatal(err)
				}
			}
			if tc.result == "success" {
				at := now.Add(-15 * time.Minute)
				_, err := conn.Exec(ctx, `insert into probe_observations (target_id, probe_item_id, monitoring_instance_id, observed_at, received_at, is_backfilled, maintenance_context, result_kind, latency_ms, error_summary) values ('target', 'item-a', 'host-a', $1, $1, false, false, 'success', $2, 'duplicate')`, at, tc.latency)
				if err != nil {
					t.Fatal(err)
				}
			}
			// A lower-bound row is included; an older failure must not extend the streak.
			_, err := conn.Exec(ctx, `insert into probe_observations (target_id, probe_item_id, monitoring_instance_id, observed_at, received_at, is_backfilled, maintenance_context, result_kind, latency_ms, error_summary) values ('target', 'item-a', 'host-a', $1, $1, false, false, 'failure', 250, 'boundary'), ('target', 'item-a', 'host-a', $2, $2, false, false, 'failure', 250, 'outside')`, now.Add(-6*time.Hour), now.Add(-6*time.Hour-time.Microsecond))
			if err != nil {
				t.Fatal(err)
			}
			readRaw := func(since time.Time) []runtimefacts.ProbeObservation {
				rows, err := conn.Query(ctx, `select po.probe_item_id, po.monitoring_instance_id, pi.probe_kind, po.observed_at, po.received_at, po.is_backfilled, po.maintenance_context, po.result_kind, po.latency_ms, po.tls_expiry_days, coalesce(po.error_summary, '') from probe_observations po join probe_items pi on pi.probe_item_id=po.probe_item_id where po.target_id='target' and po.observed_at >= $1 order by po.observed_at desc, po.is_backfilled asc, po.received_at desc, po.id desc`, since)
				if err != nil {
					t.Fatal(err)
				}
				defer rows.Close()
				var raw []runtimefacts.ProbeObservation
				for rows.Next() {
					var o runtimefacts.ProbeObservation
					if err := rows.Scan(&o.ProbeItemID, &o.MonitoringInstanceID, &o.ProbeKind, &o.ObservedAt, &o.ReceivedAt, &o.IsBackfilled, &o.MaintenanceContext, &o.ResultKind, &o.LatencyMS, &o.TLSExpiryDays, &o.ErrorSummary); err != nil {
						t.Fatal(err)
					}
					raw = append(raw, o)
				}
				if err := rows.Err(); err != nil {
					t.Fatal(err)
				}
				return raw
			}
			raw := readRaw(now.Add(-6 * time.Hour))
			got, err := reader.ListProbeSeriesSummaries(ctx, "target", now.Add(-6*time.Hour))
			if err != nil {
				t.Fatal(err)
			}
			want := summarizeProbeSeries(raw)
			for i := range want {
				want[i].Head.LatencyMS = nil
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("probe summaries = %#v, raw = %#v", got, want)
			}
			previous := &IncidentRecord{ObjectType: ObjectTypeTarget, ObjectID: "target", IncidentClass: IncidentTargetProbeFailure, Severity: SeverityNotice}
			for _, prior := range []*IncidentRecord{nil, previous} {
				if a, b := evaluateTargetProbeFailureSummaries(prior, "target", got, centersettings.DefaultIncidentTriggers().ProbeFailure), evaluateTargetProbeFailureAcrossSeries(prior, "target", raw, centersettings.DefaultIncidentTriggers().ProbeFailure); !reflect.DeepEqual(a, b) {
					t.Fatalf("probe transition = %#v, raw = %#v", a, b)
				}
			}
			result := evaluateTargetProbeFailureSummaries(previous, "target", got, centersettings.DefaultIncidentTriggers().ProbeFailure)
			if tc.name == "success recovery" && result.Transition != TransitionRecovered {
				t.Fatalf("successful probe recovery = %#v", result)
			}
			if tc.name == "suppressed recovery" && (result.Transition != TransitionRecovered || result.Notification == nil || result.Notification.ShouldSend) {
				t.Fatalf("suppressed probe recovery = %#v", result)
			}
			var heads []runtimefacts.ProbeObservation
			for _, item := range got {
				heads = append(heads, item.Head)
			}
			tlsPrevious := &IncidentRecord{ObjectType: ObjectTypeTarget, ObjectID: "target", IncidentClass: IncidentTargetTLSExpiry, Severity: SeverityNotice}
			for _, prior := range []*IncidentRecord{nil, tlsPrevious} {
				if a, b := evaluateTargetTLSExpiryAcrossSeries(prior, "target", heads, centersettings.DefaultIncidentTriggers().TLSExpiry), evaluateTargetTLSExpiryAcrossSeries(prior, "target", raw, centersettings.DefaultIncidentTriggers().TLSExpiry); !reflect.DeepEqual(a, b) {
					t.Fatalf("TLS transition = %#v, raw = %#v", a, b)
				}
			}
			trendRaw := readRaw(now.Add(-24 * time.Hour))
			trend, err := reader.GetTargetTrendSummary(ctx, "target", now.Add(-24*time.Hour))
			if err != nil {
				t.Fatal(err)
			}
			trendWant := summarizeTargetTrend(trendRaw)
			trendWant.Head = &runtimefacts.ProbeObservation{ObservedAt: trendWant.Head.ObservedAt, MaintenanceContext: trendWant.Head.MaintenanceContext, IsBackfilled: trendWant.Head.IsBackfilled}
			order := func(series []LatencySeriesSummary) {
				sort.Slice(series, func(i, j int) bool {
					if series[i].ProbeItemID != series[j].ProbeItemID {
						return series[i].ProbeItemID < series[j].ProbeItemID
					}
					return series[i].MonitoringInstanceID < series[j].MonitoringInstanceID
				})
			}
			order(trend.Items)
			order(trend.Executors)
			order(trendWant.Items)
			order(trendWant.Executors)
			if !reflect.DeepEqual(trend, trendWant) {
				t.Fatalf("target trend summary = %#v, raw = %#v", trend, trendWant)
			}
			baseline := 100.0
			baselines := []TargetProbeDailyAggregate{{ProbeItemID: "item-a", SuccessCount: 10, AvgLatencyMS: &baseline}, {ProbeItemID: "item-b", SuccessCount: 10, AvgLatencyMS: &baseline}}
			trendPrevious := &IncidentRecord{ObjectType: ObjectTypeTarget, ObjectID: "target", IncidentClass: IncidentTargetLatencyTrendDegradation, Severity: SeverityNotice}
			for _, prior := range []*IncidentRecord{nil, trendPrevious} {
				if a, b := evaluateTargetTrendSummary(prior, "target", trend, baselines, centersettings.DefaultIncidentTriggers().LatencyTrend), EvaluateTargetLatencyTrendDegradationAcrossSeries(prior, "target", trendRaw, baselines); !reflect.DeepEqual(a, b) {
					t.Fatalf("trend transition = %#v, raw = %#v", a, b)
				}
			}
			if tc.name == "latency threshold" {
				result := evaluateTargetTrendSummary(nil, "target", trend, baselines, centersettings.DefaultIncidentTriggers().LatencyTrend)
				if result.Current == nil || result.Current.Severity != SeverityAlert {
					t.Fatalf("latency threshold escalation = %#v", result)
				}
			}
		})
	}
}
