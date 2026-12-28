package handlers_test

import (
	"context"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"houfeng/internal/center/diagnostics"
	"houfeng/internal/center/http/handlers"
	"houfeng/internal/center/incidents"
	"houfeng/internal/center/monitoringinstances"
	"houfeng/internal/center/runtimefacts"
	"houfeng/internal/center/syncing"
)

type tailMonitoringRepo struct {
	incidents.MonitoringInstanceRepository
}

func (tailMonitoringRepo) GetMonitoringInstance(_ context.Context, id string) (monitoringinstances.Record, error) {
	return monitoringinstances.Record{MonitoringInstanceID: id}, nil
}

type tailSnapshots struct {
	incidents.SnapshotReader
	at time.Time
}

func (tailSnapshots) GetObjectRowVersion(context.Context, incidents.ObjectType, string) (string, error) {
	return "1", nil
}
func (tailSnapshots) ListActiveIncidents(context.Context, incidents.ObjectType, string) ([]incidents.IncidentRecord, error) {
	return nil, nil
}
func (s tailSnapshots) GetLatestDiskSample(context.Context, string, time.Time) (*runtimefacts.HostSample, error) {
	return &runtimefacts.HostSample{ObservedAt: s.at, DiskUsedPct: 92}, nil
}
func (tailSnapshots) ListResourceWindowHostSamples(context.Context, string, time.Time) ([]runtimefacts.HostSample, error) {
	return nil, nil
}
func (tailSnapshots) GetHostTrendSummary(context.Context, string, time.Time) (incidents.HostTrendSummary, error) {
	return incidents.HostTrendSummary{}, nil
}
func (tailSnapshots) ListMonitoringInstanceHostDailyAggregates(context.Context, string, time.Time, time.Time) ([]incidents.MonitoringInstanceHostDailyAggregate, error) {
	return nil, nil
}

type tailWriter struct{ records int }

func (*tailWriter) ApplyIncidentMutation(context.Context, incidents.IncidentMutation) error {
	return nil
}
func (w *tailWriter) AppendNotificationRecords(ctx context.Context, records []incidents.NotificationRecordWrite) error {
	select {
	case <-time.After(time.Second):
		w.records += len(records)
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type tailNotifier struct{}

func (tailNotifier) Send(context.Context, string) error {
	time.Sleep(12500 * time.Millisecond)
	return nil
}

func TestAgentIncidentDiagnosticsSuccessfulReservedTail(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var alerts diagnostics.Alerts
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		writer := &tailWriter{}
		service := incidents.NewService(tailMonitoringRepo{}, nil, tailSnapshots{at: time.Now()}, writer, tailNotifier{}, nil, 5*time.Second, time.Minute)
		service.SetDiagnostics(&alerts)
		tasks := handlers.NewSyncIncidentTasks(service)
		tasks.SetDiagnostics(&alerts)
		done := make(chan struct{})
		go func() { _ = tasks.Run(ctx); close(done) }()
		repo := incidentRepoFunc(func(_ context.Context, b syncing.Batch) (syncing.Result, error) { return recorded(b), nil })
		h := handlers.AgentSyncWithOptions(syncing.NewService(repo), handlers.AgentEndpointOptions{IncidentTasks: tasks})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, incidentRequest(1, 1))
		if w.Code != 200 {
			t.Fatalf("ACK: %d", w.Code)
		}
		time.Sleep(14 * time.Second)
		synctest.Wait()
		got := alerts.Snapshot()
		if writer.records != 1 || got.Completed != 1 || got.Failed != 0 || got.TimedOut != 0 || got.Canceled != 0 || got.RunMeasurements != 1 || got.MaxRunMS != 13500 {
			t.Fatalf("reserved-tail records=%d counters: %+v", writer.records, got)
		}
		cancel()
		<-done
	})
}

func TestAgentIncidentDiagnosticsQueueAndDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var alerts diagnostics.Alerts
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		tasks := handlers.NewSyncIncidentTasks(incidentPostFunc(func(ctx context.Context, _ syncing.Batch, _ syncing.Result) error {
			<-ctx.Done()
			write, stop := syncing.IncidentRecordContext(ctx)
			defer stop()
			<-write.Done()
			return write.Err()
		}))
		tasks.SetDiagnostics(&alerts)
		done := make(chan struct{})
		go func() { _ = tasks.Run(ctx); close(done) }()
		repo := incidentRepoFunc(func(_ context.Context, b syncing.Batch) (syncing.Result, error) { return recorded(b), nil })
		h := handlers.AgentSyncWithOptions(syncing.NewService(repo), handlers.AgentEndpointOptions{IncidentTasks: tasks})
		for _, seq := range []int64{1, 2} {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, incidentRequest(1, seq))
			if w.Code != 200 {
				t.Fatalf("ACK %d: %d", seq, w.Code)
			}
		}
		synctest.Wait()
		got := alerts.Snapshot()
		if got.Queued != 1 || got.Running != 1 || got.Enqueued != 2 || got.Completed != 0 {
			t.Fatalf("pending counters: %+v", got)
		}
		time.Sleep(14 * time.Second)
		synctest.Wait()
		got = alerts.Snapshot()
		if got.Queued != 1 || got.Running != 1 || got.Completed != 0 {
			t.Fatalf("recording lease: %+v", got)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		got = alerts.Snapshot()
		if got.Queued != 0 || got.Running != 0 || got.Completed != 2 || got.Failed != 2 || got.TimedOut != 2 || got.QueueTimeouts != 1 || got.MaxQueueMS != 15000 || got.MaxRunMS != 15000 {
			t.Fatalf("finished counters: %+v", got)
		}
		cancel()
		<-done
	})
}
