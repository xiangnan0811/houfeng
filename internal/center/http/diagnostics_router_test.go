package http_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	centerhttp "houfeng/internal/center/http"
)

func TestCenterDiagnosticsPrivateRoute(t *testing.T) {
	calls := 0
	h := centerhttp.New(centerhttp.RouterOptions{
		DiagnosticsHandler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("unauthorized read") }),
		AuthMiddleware: func(http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				w.WriteHeader(http.StatusUnauthorized)
			})
		},
	})
	for method, want := range map[string]int{"GET": 401, "HEAD": 405, "PUT": 405, "DELETE": 405} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, "/api/settings/diagnostics", nil))
		if w.Code != want || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Errorf("%s status=%d headers=%v", method, w.Code, w.Header())
		}
	}
	if calls != 1 {
		t.Fatalf("expected one protected GET, got %d auth calls", calls)
	}
}
