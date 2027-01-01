package store_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"houfeng/internal/center/diagnostics"
	"houfeng/internal/center/http/handlers"
	"houfeng/internal/center/store"
	"houfeng/internal/center/syncing"
)

func TestPostgresIntegrationIncidentRecoveryLoad(t *testing.T) {
	store.RunIncidentRecoveryLoad(t, recoveryHandler)
}

func recoveryHandler(t *testing.T, ctx context.Context, svc *syncing.Service, processor syncing.PostSyncProcessor, alerts *diagnostics.Alerts, slots *diagnostics.Sync, poolSize int32) (http.Handler, func()) {
	tasks := handlers.NewSyncIncidentTasks(processor, poolSize)
	tasks.SetDiagnostics(alerts)
	ctx, cancel := context.WithCancel(ctx)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		if err := tasks.Run(ctx); err != nil {
			t.Error(err)
		}
	}()
	stop := func() { cancel(); <-stopped }
	t.Cleanup(stop)
	h := handlers.AgentSyncWithOptions(svc, handlers.AgentEndpointOptions{IncidentTasks: tasks, Diagnostics: slots})
	released := make(chan struct{}, 6)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fenced, release := handlers.WithSyncFence(r.Context(), func() { released <- struct{}{} })
			defer release()
			h.ServeHTTP(w, r.WithContext(fenced))
		}), func() {
			for range 6 {
				select {
				case <-released:
				case <-time.After(15 * time.Second):
					t.Fatalf("pending leases: %+v", slots.Snapshot())
				}
			}
			stop()
		}
}
