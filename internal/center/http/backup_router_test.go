package http

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBackupRoutesRequireSessionAndSameOrigin(t *testing.T) {
	called := false
	backup := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true; w.WriteHeader(http.StatusOK) })
	protect := func(h http.Handler) http.Handler {
		return RequireSameOrigin("https://center.example")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") == "" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			h.ServeHTTP(w, r)
		}))
	}
	router := New(RouterOptions{AuthMiddleware: protect, BackupSettingsHandler: backup})
	for _, tc := range []struct {
		method, path, origin, authorization string
		want                                int
	}{
		{http.MethodGet, "/api/settings/backups", "", "", 401},
		{http.MethodPost, "/api/settings/backups/run", "https://evil.example", "session", 403},
		{http.MethodPut, "/api/settings/backups", "https://center.example", "session", 200},
		{http.MethodGet, "/api/settings/backups/file/download", "", "", 401},
	} {
		called = false
		r := httptest.NewRequest(tc.method, "https://center.example"+tc.path, nil)
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("Authorization", tc.authorization)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != tc.want || called != (tc.want == 200) || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("%s %s: status=%d called=%v headers=%v", tc.method, tc.path, w.Code, called, w.Header())
		}
	}
}
