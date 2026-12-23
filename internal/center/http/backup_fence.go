package http

import (
	"context"
	"net/http"
	"time"

	"houfeng/internal/center/backupfence"
	"houfeng/internal/center/http/handlers"
	"houfeng/internal/contracts/agentapi"
)

// BackupFence gates mutation methods and the cleanup websocket, whose GET
// accepts acknowledgements that mutate durable state. Authenticated ordinary
// GETs retain their session touch and attachment serving leases.
func BackupFence(fence *backupfence.Participant, next http.Handler) http.Handler {
	if fence == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cleanupStream := r.URL.Path == "/api/records/client-cleanup" && r.Method == http.MethodGet
		if (r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions) && !cleanupStream {
			next.ServeHTTP(w, r)
			return
		}
		release, err := fence.TryEffect()
		if err != nil {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Retry-After", "1")
			http.Error(w, "backup in progress", http.StatusServiceUnavailable)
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
