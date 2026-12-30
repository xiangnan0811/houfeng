package handlers_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"houfeng/internal/center/diagnostics"
	"houfeng/internal/center/http/handlers"
	"houfeng/internal/center/syncing"
	"houfeng/internal/contracts/agentapi"
)

type diagnosticSyncFunc func(context.Context, syncing.Batch) (syncing.Result, error)

func (f diagnosticSyncFunc) SyncBatch(ctx context.Context, b syncing.Batch) (syncing.Result, error) {
	return f(ctx, b)
}

type diagnosticBrokenWriter struct{ *httptest.ResponseRecorder }

func (w diagnosticBrokenWriter) Write(p []byte) (int, error) { return 0, errors.New("closed") }

type diagnosticPartialWriter struct{ *httptest.ResponseRecorder }

func (w diagnosticPartialWriter) Write(p []byte) (int, error) {
	return 3, errors.New("closed")
}

type diagnosticFlushWriter struct {
	*httptest.ResponseRecorder
	flushed bool
}

func (w *diagnosticFlushWriter) FlushError() error { w.flushed = true; return nil }

func TestSyncDiagnosticsBytesOutcomesAndBudget(t *testing.T) {
	var metrics diagnostics.Sync
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var fail bool
	svc := diagnosticSyncFunc(func(_ context.Context, b syncing.Batch) (syncing.Result, error) {
		if fail {
			return syncing.Result{}, fmt.Errorf("wrapped database error: %w", &pgconn.PgError{Code: "XX000"})
		}
		return recorded(b), nil
	})
	h := handlers.AgentSyncWithOptions(svc, handlers.AgentEndpointOptions{Diagnostics: &metrics, Now: func() time.Time { return now }, RateLimit: handlers.AgentRateLimitOptions{MaxRequestsGlobal: 3, MaxRequestsByIP: 3, Window: 2 * time.Minute}})
	req := incidentRequest(1, 1)
	raw, err := io.ReadAll(req.Body)
	if err != nil {
		t.Fatal(err)
	}
	body := strings.Replace(string(raw), `"heartbeats":`, `"live_signal":{"sequence":1,"fingerprint":"fp"},"heartbeats":`, 1)
	req = httptest.NewRequest(http.MethodPost, agentapi.SyncPath, strings.NewReader(body))
	setSyncAuth(req)
	out := httptest.NewRecorder()
	h.ServeHTTP(out, req)
	if out.Code != 200 {
		t.Fatalf("sync status %d: %s", out.Code, out.Body)
	}
	s := metrics.Snapshot()
	if s.Requests != 1 || s.Success != 1 || s.Recorded != 1 || s.Backfill != 1 || s.ActiveAgents != 1 || s.UploadBytes != int64(len(body)) || s.BackfillBytes != int64(len(body)) || s.ResponseBytes != int64(out.Body.Len()) || s.Admitted != 1 || s.BudgetSeconds != 120 {
		t.Fatalf("first snapshot %+v", s)
	}
	fail = true
	out = httptest.NewRecorder()
	h.ServeHTTP(out, incidentRequest(1, 2))
	out = httptest.NewRecorder()
	h.ServeHTTP(out, httptest.NewRequest(http.MethodPost, agentapi.SyncPath, nil))
	out = httptest.NewRecorder()
	h.ServeHTTP(out, httptest.NewRequest(http.MethodPost, agentapi.SyncPath, nil))
	s = metrics.Snapshot()
	if out.Code != 429 || s.DatabaseErrors != 1 || s.Unauthorized != 1 || s.RateLimited != 1 || s.Admitted != 3 || s.Requests != 4 {
		t.Fatalf("outcomes %+v status %d", s, out.Code)
	}
	now = now.Add(time.Minute + time.Second)
	s = metrics.Snapshot()
	if s.Requests != 0 || s.Admitted != 3 || s.ActiveAgents != 0 {
		t.Fatalf("distinct windows %+v", s)
	}
	now = now.Add(time.Minute)
	if s = metrics.Snapshot(); s.Admitted != 0 {
		t.Fatalf("expired budget %+v", s)
	}
}

func TestSyncDiagnosticsIgnoresOtherMethods(t *testing.T) {
	var metrics diagnostics.Sync
	h := handlers.AgentSyncWithOptions(diagnosticSyncFunc(func(context.Context, syncing.Batch) (syncing.Result, error) {
		t.Fatal("non-POST reached service")
		return syncing.Result{}, nil
	}), handlers.AgentEndpointOptions{Diagnostics: &metrics})
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		out := httptest.NewRecorder()
		h.ServeHTTP(out, httptest.NewRequest(method, agentapi.SyncPath, nil))
		if out.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s status %d", method, out.Code)
		}
	}
	if s := metrics.Snapshot(); s.Requests != 0 || s.Admitted != 0 || s.Invalid != 0 || s.ResponseBytes != 0 {
		t.Fatalf("non-POST counted: %+v", s)
	}
}

func TestSyncDiagnosticsWriteFailureAndReleaseController(t *testing.T) {
	var metrics diagnostics.Sync
	h := handlers.AgentSyncWithOptions(diagnosticSyncFunc(func(_ context.Context, b syncing.Batch) (syncing.Result, error) { return recorded(b), nil }), handlers.AgentEndpointOptions{Diagnostics: &metrics})
	h.ServeHTTP(diagnosticPartialWriter{httptest.NewRecorder()}, incidentRequest(1, 1))
	if s := metrics.Snapshot(); s.WriteErrors != 1 || s.ResponseBytes != 3 || s.Success != 1 || s.Recorded != 1 {
		t.Fatalf("write failure %+v", s)
	}
	release := handlers.MeasureAgentReleases(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Error(err)
		}
		_, _ = io.Copy(w, strings.NewReader("release payload"))
	}), &metrics)
	writer := &diagnosticFlushWriter{ResponseRecorder: httptest.NewRecorder()}
	release.ServeHTTP(writer, httptest.NewRequest(http.MethodGet, "/", nil))
	if s := metrics.Snapshot(); !writer.flushed || s.ReleaseRequests != 1 || s.ReleaseBytes != 15 {
		t.Fatalf("release %+v flushed=%v", s, writer.flushed)
	}
	release.ServeHTTP(diagnosticBrokenWriter{httptest.NewRecorder()}, httptest.NewRequest(http.MethodGet, "/", nil))
	if s := metrics.Snapshot(); s.ReleaseRequests != 2 || s.ReleaseBytes != 15 || s.ReleaseWriteErrors != 1 || s.WriteErrors != 1 {
		t.Fatalf("release write failure %+v", s)
	}
}

func TestSyncDiagnosticsOversizedBody(t *testing.T) {
	var metrics diagnostics.Sync
	h := handlers.AgentSyncWithOptions(diagnosticSyncFunc(func(context.Context, syncing.Batch) (syncing.Result, error) {
		t.Fatal("oversized request reached service")
		return syncing.Result{}, nil
	}), handlers.AgentEndpointOptions{Diagnostics: &metrics})
	body := strings.Repeat(" ", handlers.AgentSyncBodyLimit+1024)
	req := httptest.NewRequest(http.MethodPost, agentapi.SyncPath, strings.NewReader(body))
	setSyncAuth(req)
	out := httptest.NewRecorder()
	h.ServeHTTP(out, req)
	s := metrics.Snapshot()
	if out.Code != http.StatusBadRequest || s.UploadBytes != handlers.AgentSyncBodyLimit+1 || s.Invalid != 1 {
		t.Fatalf("oversized request status=%d metrics=%+v", out.Code, s)
	}
}

func BenchmarkSyncDiagnosticsHandler(b *testing.B) {
	for _, enabled := range []bool{false, true} {
		name := "disabled"
		var metrics *diagnostics.Sync
		if enabled {
			name = "enabled"
			metrics = &diagnostics.Sync{}
		}
		b.Run(name, func(b *testing.B) {
			svc := diagnosticSyncFunc(func(_ context.Context, batch syncing.Batch) (syncing.Result, error) { return recorded(batch), nil })
			h := handlers.AgentSyncWithOptions(svc, handlers.AgentEndpointOptions{Diagnostics: metrics, RateLimit: handlers.AgentRateLimitOptions{Window: time.Nanosecond}})
			req := incidentRequest(1, 1)
			body, err := io.ReadAll(req.Body)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				req := httptest.NewRequest(http.MethodPost, agentapi.SyncPath, strings.NewReader(string(body)))
				setSyncAuth(req)
				w := httptest.NewRecorder()
				h.ServeHTTP(w, req)
				if w.Code != http.StatusOK {
					b.Fatal(w.Code)
				}
			}
		})
	}
}

func TestSyncDiagnosticsTracksSharedSlot(t *testing.T) {
	var metrics diagnostics.Sync
	started, finish := make(chan struct{}), make(chan struct{})
	tasks := handlers.NewSyncIncidentTasks(incidentPostFunc(func(context.Context, syncing.Batch, syncing.Result) error { close(started); <-finish; return nil }), 1)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { _ = tasks.Run(ctx); close(done) }()
	repo := incidentRepoFunc(func(_ context.Context, b syncing.Batch) (syncing.Result, error) { return recorded(b), nil })
	h := handlers.AgentSyncWithOptions(syncing.NewService(repo), handlers.AgentEndpointOptions{Diagnostics: &metrics, IncidentTasks: tasks, RateLimit: handlers.AgentRateLimitOptions{MaxSyncInflight: 1}})
	out := httptest.NewRecorder()
	h.ServeHTTP(out, incidentRequest(1, 1))
	<-started
	if s := metrics.Snapshot(); out.Code != 200 || s.Inflight != 1 || s.PeakInflight != 1 {
		t.Fatalf("retained slot %+v", s)
	}
	out = httptest.NewRecorder()
	h.ServeHTTP(out, incidentRequest(2, 1))
	if s := metrics.Snapshot(); out.Code != 503 || s.CapacityExhausted != 1 || s.Inflight != 1 {
		t.Fatalf("capacity %+v", s)
	}
	close(finish)
	cancel()
	<-done
	if s := metrics.Snapshot(); s.Inflight != 0 {
		t.Fatalf("released slot %+v", s)
	}
}
