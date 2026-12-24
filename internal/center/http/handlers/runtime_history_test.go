package handlers_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"houfeng/internal/center/http/handlers"
)

func TestMonitoringRuntimeFactsExtendedWindows(t *testing.T) {
	for _, tc := range []struct {
		key      string
		duration time.Duration
	}{
		{"90d", 90 * 24 * time.Hour}, {"1y", 365 * 24 * time.Hour}, {"all", 0},
	} {
		t.Run(tc.key, func(t *testing.T) {
			repo := &fakeRuntimeFactsRepository{}
			recorder := httptest.NewRecorder()
			handlers.MonitoringInstanceRuntimeFacts(repo).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/monitoring-instances/mi_001/runtime-facts?window="+tc.key, nil))
			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", recorder.Code, recorder.Body.String())
			}
			got := repo.getMonitoringInstanceRuntimeFactsWindow
			if got.Key != tc.key || got.BucketCount <= 0 {
				t.Fatalf("window = %#v", got)
			}
			if tc.key == "all" {
				if got.StartedAt.Year() != 1 {
					t.Fatalf("all start = %s", got.StartedAt)
				}
			} else if got.EndedAt.Sub(got.StartedAt) != tc.duration {
				t.Fatalf("duration = %s", got.EndedAt.Sub(got.StartedAt))
			}
		})
	}
}
