package http

import (
	"context"
	"net/http"
	"time"

	"houfeng/internal/center/backupfence"
	"houfeng/internal/center/diagnostics"
	"houfeng/internal/center/http/handlers"
	"houfeng/internal/contracts/agentapi"
)

// BackupFence gates mutation methods and the cleanup websocket, whose GET
// accepts acknowledgements that mutate durable state. Authenticated ordinary
// GETs retain their session touch and attachment serving leases.
func BackupFence(fence *backupfence.Participant, next http.Handler) http.Handler {
	return BackupFenceWithDiagnostics(fence, next, nil)
}

func BackupFenceWithDiagnostics(fence *backupfence.Participant, next http.Handler, metrics *diagnostics.Sync) http.Handler {
	if fence == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cleanupStream := r.URL.Path == "/api/records/client-cleanup" && r.Method == http.MethodGet
		if (r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions) && !cleanupStream {
			next.ServeHTTP(w, r)
			return
		}
		var started time.Time
		measureSync := metrics != nil && r.Method == http.MethodPost && r.URL.Path == agentapi.SyncPath
		if measureSync {
			started = time.Now()
		}
		release, err := fence.TryEffect()
		if err != nil {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Retry-After", "1")
			if measureSync {
				measured := &fenceResponseWriter{ResponseWriter: w}
				http.Error(measured, "backup in progress", http.StatusServiceUnavailable)
				metrics.Record(diagnostics.SyncEvent{Outcome: "frozen", Duration: time.Since(started), ResponseBytes: measured.bytes, WriteError: measured.writeError})
			} else {
				http.Error(w, "backup in progress", http.StatusServiceUnavailable)
			}
			return
		}
		if r.URL.Path == agentapi.SyncPath {
			var ctx context.Context
			ctx, release = handlers.WithSyncFence(r.Context(), release)
			r = r.WithContext(ctx)
		}
		defer release()
		if !cleanupStream {
			next.ServeHTTP(w, r)
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			ticker := time.NewTicker(20 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					probe, err := fence.TryEffect()
					if err != nil {
						cancel()
						return
					}
					probe()
				}
			}
		}()
		defer func() { cancel(); <-done }()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

type fenceResponseWriter struct {
	http.ResponseWriter
	bytes      int64
	writeError bool
}

func (w *fenceResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *fenceResponseWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	w.bytes += int64(n)
	if err != nil || n != len(p) {
		w.writeError = true
	}
	return n, err
}
