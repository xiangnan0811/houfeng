package http_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	centerhttp "houfeng/internal/center/http"
)

func TestRecordTrashSettingsRouteRequiresAuthenticationAndDisablesCaching(t *testing.T) {
	called := false
	router := centerhttp.New(centerhttp.RouterOptions{
		RecordTrashSettingsHandler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { called = true; w.WriteHeader(http.StatusOK) }),
		AuthMiddleware: func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusUnauthorized) })
		},
	})
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(method, "/api/settings/record-trash", nil))
		if response.Code != http.StatusUnauthorized || response.Header().Get("Cache-Control") != "private, no-store" || called {
			t.Fatalf("%s status=%d cache=%q handler=%v", method, response.Code, response.Header().Get("Cache-Control"), called)
		}
	}
}
