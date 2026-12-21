package http_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	centerhttp "houfeng/internal/center/http"
	"houfeng/internal/center/releasecache"
)

type stalledReleaseOrigin struct{ started chan struct{} }

func (s stalledReleaseOrigin) RoundTrip(r *http.Request) (*http.Response, error) {
	select {
	case s.started <- struct{}{}:
	default:
	}
	<-r.Context().Done()
	return nil, r.Context().Err()
}

func TestReleaseDownloadsLeaveSyncAndProtectedUpgradeRoutesAvailable(t *testing.T) {
	origin := stalledReleaseOrigin{started: make(chan struct{}, 1)}
	cache := releasecache.New(t.TempDir(), "owner/repo", &http.Client{Transport: origin})
	accepted := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusAccepted) })
	handler := centerhttp.New(centerhttp.RouterOptions{
		AgentReleaseHandler: cache, AgentSyncHandler: accepted, AgentUpgradesHandler: accepted,
		AuthMiddleware: func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") == "" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				next.ServeHTTP(w, r)
			})
		},
	})
	ctx, cancel := context.WithCancel(t.Context())
	var downloads sync.WaitGroup
	defer func() { cancel(); downloads.Wait() }()
	for range 16 {
		downloads.Go(func() {
			r := httptest.NewRequestWithContext(ctx, "GET", "/api/agent/releases/bootstrap/minisign-0.12-linux.tar.gz", nil)
			handler.ServeHTTP(httptest.NewRecorder(), r)
		})
	}
	select {
	case <-origin.started:
	case <-time.After(3 * time.Second):
		t.Fatal("unregistered host could not reach release origin")
	}
	for _, tc := range []struct {
		path, auth string
		want       int
	}{
		{"/api/agent/sync", "", http.StatusAccepted},
		{"/api/agent-upgrades/batches", "", http.StatusUnauthorized},
		{"/api/agent-upgrades/batches", "admin", http.StatusAccepted},
	} {
		done := make(chan int, 1)
		go func() {
			w := httptest.NewRecorder()
			r := httptest.NewRequest("POST", tc.path, nil)
			r.Header.Set("Authorization", tc.auth)
			handler.ServeHTTP(w, r)
			done <- w.Code
		}()
		select {
		case got := <-done:
			if got != tc.want {
				t.Fatalf("%s: got %d, want %d", tc.path, got, tc.want)
			}
		case <-time.After(time.Second):
			t.Fatalf("%s blocked behind downloads", tc.path)
		}
	}
}
