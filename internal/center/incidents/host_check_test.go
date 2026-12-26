package incidents

import (
	"context"
	"errors"
	"testing"
	"time"

	"houfeng/internal/center/monitoringinstances"
	"houfeng/internal/center/runtimefacts"
	centersettings "houfeng/internal/center/settings"
	"houfeng/internal/center/syncing"
	"houfeng/internal/center/targets"
)

type measuredHostReads struct {
	*fakeSnapshotReader
	trends, baselines, windows, disks int
}

func (r *measuredHostReads) GetHostTrendSummary(ctx context.Context, id string, since time.Time) (HostTrendSummary, error) {
	r.trends++
	return r.fakeSnapshotReader.GetHostTrendSummary(ctx, id, since)
}
func (r *measuredHostReads) ListMonitoringInstanceHostDailyAggregates(ctx context.Context, id string, from, to time.Time) ([]MonitoringInstanceHostDailyAggregate, error) {
	r.baselines++
	return r.fakeSnapshotReader.ListMonitoringInstanceHostDailyAggregates(ctx, id, from, to)
}
func (r *measuredHostReads) ListResourceWindowHostSamples(ctx context.Context, id string, now time.Time) ([]runtimefacts.HostSample, error) {
	r.windows++
	return r.fakeSnapshotReader.ListResourceWindowHostSamples(ctx, id, now)
}
func (r *measuredHostReads) GetLatestDiskSample(ctx context.Context, id string, since time.Time) (*runtimefacts.HostSample, error) {
	r.disks++
	return r.fakeSnapshotReader.GetLatestDiskSample(ctx, id, since)
}

func TestQueuedHostTrendCadencePreservesLiveIncidents(t *testing.T) {
	const id = "mi_trend"
	start := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	now := start
	samples := []runtimefacts.HostSample{{ObservedAt: start, Load5: 2}, {ObservedAt: start.Add(-time.Minute), Load5: 2}, {ObservedAt: start.Add(-time.Hour), Load5: 2}}
	reads := &measuredHostReads{fakeSnapshotReader: &fakeSnapshotReader{
		hostSamples: map[string][]runtimefacts.HostSample{id: samples}, activeByObject: map[string][]IncidentRecord{},
		monitoringInstanceAggregates: map[string][]MonitoringInstanceHostDailyAggregate{id: {{SampleCount: 5, AvgLoad5: 0.5, AvgCPUIOWaitPct: new(1.0), AvgCPUStealPct: new(1.0)}}},
	}}
	writer := &fakeMutationWriter{}
	repo := &fakeMonitoringInstanceRepo{getMonitoringInstanceResult: monitoringinstances.Record{MonitoringInstanceID: id, LastLiveHeartbeatAt: &now}}
	svc := NewService(repo, nil, reads, writer, nil, nil, 5*time.Second, 5*time.Second)
	svc.now = func() time.Time { return now }
	for i := range 21 {
		now = start.Add(time.Duration(i) * 3 * time.Second)
		if i > 0 {
			samples[0].ObservedAt = now
			for j := range samples {
				samples[j].Load5 = 0.1
			}
		}
		if i == 1 {
			samples[0].DiskUsedPct = 99
		}
		work, cancel := syncing.NewIncidentTask(t.Context())
		err := svc.AfterSuccessfulSync(work, syncing.Batch{MonitoringInstanceID: id}, syncing.Result{AcceptedAt: start})
		cancel()
		if err != nil || len(writer.mutations) != i+1 {
			t.Fatalf("sync %d: %v", i, err)
		}
		m := writer.mutations[i]
		reads.activeByObject["monitoring_instance:"+id] = m.Active
		if i == 1 && !mutationsContainIncident([]IncidentMutation{m}, IncidentMonitoringInstanceDiskPressure) {
			t.Fatal("disk alert deferred by trend cadence")
		}
		if i < 20 {
			if !mutationsContainIncident([]IncidentMutation{m}, IncidentMonitoringInstanceTrendDegradation) {
				t.Fatalf("trend missing at %d", i)
			}
			for _, a := range m.Active {
				if a.IncidentClass == IncidentMonitoringInstanceTrendDegradation && !a.LastEvaluatedAt.Equal(start) {
					t.Fatal("trend refreshed before due")
				}
			}
		} else if len(m.Events) != 1 || m.Events[0].IncidentClass != IncidentMonitoringInstanceTrendDegradation || m.Events[0].EventType != EventIncidentRecovered {
			t.Fatalf("missing due trend recovery: %+v", m.Events)
		}
	}
	if reads.trends != 2 || reads.baselines != 2 || reads.windows != 21 || reads.disks != 21 {
		t.Fatalf("21 live triggers: %+v", reads)
	}
}

func TestQueuedHostCheckInvalidation(t *testing.T) {
	start := time.Date(2026, 12, 25, 23, 59, 30, 0, time.UTC)
	now := start
	const id = "mi_queued"
	samples := []runtimefacts.HostSample{{ObservedAt: start}, {ObservedAt: start.Add(-31 * time.Minute)}}
	reads := &measuredHostReads{fakeSnapshotReader: &fakeSnapshotReader{hostSamples: map[string][]runtimefacts.HostSample{id: samples}, activeByObject: map[string][]IncidentRecord{}}}
	repo := &fakeMonitoringInstanceRepo{getMonitoringInstanceResult: monitoringinstances.Record{MonitoringInstanceID: id, LastLiveHeartbeatAt: &now}}
	writer := &fakeMutationWriter{}
	svc := NewService(repo, nil, reads, writer, nil, nil, 5*time.Second, 5*time.Second)
	eval := func(sec int, wantWindows, wantTrends int) error {
		t.Helper()
		now = start.Add(time.Duration(sec) * time.Second)
		ctx, cancel := syncing.NewIncidentTask(t.Context())
		defer cancel()
		err := svc.evaluateMonitoringInstance(ctx, id, now)
		if reads.windows != wantWindows || reads.trends != wantTrends || reads.baselines != wantTrends {
			t.Fatalf("at +%ds: %+v, err=%v", sec, reads, err)
		}
		return err
	}
	ok := func(sec, w, tr int) {
		t.Helper()
		if err := eval(sec, w, tr); err != nil {
			t.Fatal(err)
		}
	}
	ok(0, 1, 1)
	ok(3, 1, 1)
	reads.hostSamples[id] = append(samples, runtimefacts.HostSample{ObservedAt: start, IsBackfilled: true})
	ok(6, 2, 1)
	reads.hostSamples[id] = append(reads.hostSamples[id], runtimefacts.HostSample{ObservedAt: start.Add(-30 * time.Minute), IsBackfilled: true})
	ok(9, 3, 1)
	reads.activeByObject["monitoring_instance:"+id] = []IncidentRecord{activeIncident(ObjectTypeMonitoringInstance, id, IncidentMonitoringInstanceResourcePressure, start)}
	ok(12, 4, 1)
	delete(reads.activeByObject, "monitoring_instance:"+id)
	ok(15, 5, 1)
	repo.getMonitoringInstanceResult.BindingEpochStartedAt = &start
	ok(18, 6, 2)
	writer.applyErrors = []error{ErrIncidentProjectionConflict, nil}
	svc.now = func() time.Time { return now }
	ok(21, 7, 3)
	fail := errors.New("write failed")
	writer.applyErrors = []error{fail}
	if !errors.Is(eval(24, 7, 3), fail) {
		t.Fatal("lost writer failure")
	}
	ok(27, 8, 4)
	ok(30, 9, 5)
	ok(29, 10, 6)
}

func TestQueuedHostChecksRespectPolicyAndInstance(t *testing.T) {
	start := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	settings := &fakeSettingsRepository{getSettingsResult: centersettings.Default()}
	settings.getSettingsResult.HostSampleFrequencyTier = targets.FrequencyTier6h
	reads := &measuredHostReads{fakeSnapshotReader: &fakeSnapshotReader{hostSamples: make(map[string][]runtimefacts.HostSample)}}
	for i := range 31 {
		reads.hostSamples["a"] = append(reads.hostSamples["a"], runtimefacts.HostSample{ObservedAt: start.Add(-time.Duration(i) * time.Minute), CPUUsagePct: 97, MemUsedPct: 10, MemAvailableBytes: 1 << 30})
	}
	writer := &fakeMutationWriter{}
	svc := NewSettingsBackedService(&fakeMonitoringInstanceRepo{getMonitoringInstanceResult: monitoringinstances.Record{LastLiveHeartbeatAt: &start}}, nil, reads, writer, nil, settings, nil, 5*time.Second, time.Minute)
	eval := func(id string, sec int) {
		t.Helper()
		ctx, cancel := syncing.NewIncidentTask(t.Context())
		defer cancel()
		if err := svc.evaluateMonitoringInstance(ctx, id, start.Add(time.Duration(sec)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	eval("a", 0)
	eval("b", 1)
	eval("a", 2)
	if reads.trends != 2 || reads.windows != 2 || mutationsContainIncident(writer.mutations, IncidentMonitoringInstanceResourcePressure) {
		t.Fatalf("unexpected initial reads or pressure: %+v", reads)
	}
	settings.getSettingsResult.HostSampleFrequencyTier = targets.FrequencyTier1m
	eval("a", 3)
	if reads.trends != 3 || !mutationsContainIncident(writer.mutations[3:], IncidentMonitoringInstanceResourcePressure) {
		t.Fatal("cadence change did not reevaluate the same observations")
	}
}

func TestPostgresIntegrationResourceWindowCount(t *testing.T) {
	conn, ctx := incidentSummaryTestDB(t)
	r := &PostgresSnapshotReader{db: conn}
	now := time.Now().UTC().Truncate(time.Microsecond)
	if _, err := conn.Exec(ctx, `insert into host_samples (monitoring_instance_id,observed_at) values ('x',$1::timestamptz),('x',$1),('x',$2),('x',$2::timestamptz+interval '1 second'),('y',$1)`, now.Add(-30*time.Minute), now); err != nil {
		t.Fatal(err)
	}
	count, err := r.CountHostSamples(ctx, "x", now.Add(-30*time.Minute), now)
	if err != nil || count != 3 {
		t.Fatalf("inclusive count=%d, err=%v", count, err)
	}
}
