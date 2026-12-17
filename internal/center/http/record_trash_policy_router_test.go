package http_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	centerhttp "houfeng/internal/center/http"
)

func TestRecordTrashControlRoutesRequireAuthentication(t *testing.T) {
	called := false
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { called = true; w.WriteHeader(http.StatusOK) })
	router := centerhttp.New(centerhttp.RouterOptions{
		RecordTrashActivationHandler: handler,
		RecordTrashItemsHandler:      handler,
		AuthMiddleware: func(http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) })
		},
	})
	for _, path := range []string{"/api/settings/record-trash/activation", "/api/settings/record-trash/items"} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusUnauthorized || response.Header().Get("Cache-Control") != "private, no-store" || called {
			t.Fatalf("%s status=%d cache=%q handler=%v", path, response.Code, response.Header().Get("Cache-Control"), called)
		}
	}
}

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
