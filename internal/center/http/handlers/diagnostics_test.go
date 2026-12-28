package handlers

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"houfeng/internal/center/accessadmin"
	"houfeng/internal/center/http/sessionctx"
)

func TestCenterDiagnosticsRechecksManagementBeforeReading(t *testing.T) {
	repo := &accessAdminHandlerRepository{}
	reads := 0
	h := CenterDiagnostics(accessadmin.New(repo, accessadmin.Options{}), func() string {
		reads++
		return "private-snapshot"
	})
	for _, tc := range []struct {
		method string
		user   string
		err    error
		want   int
	}{
		{http.MethodPost, "usr_admin", nil, 405},
		{http.MethodGet, "", nil, 401},
		{http.MethodGet, "usr_admin", nil, 200},
		{http.MethodGet, "usr_admin", accessadmin.ErrManagementForbidden, 403},
		{http.MethodGet, "usr_admin", errors.New("secret-dsn"), 500},
	} {
		repo.supervisorErr = tc.err
		req := httptest.NewRequest(tc.method, "/api/settings/diagnostics", nil)
		if tc.user != "" {
			req = req.WithContext(sessionctx.WithUserID(req.Context(), tc.user))
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		body := w.Body.String()
		if w.Code != tc.want || w.Header().Get("Cache-Control") != "private, no-store" ||
			strings.Contains(body, "private-snapshot") != (tc.want == 200) || strings.Contains(body, "secret-dsn") {
			t.Fatalf("want %d private response, got %d %s", tc.want, w.Code, body)
		}
	}
	if reads != 1 {
		t.Fatalf("read snapshot %d times, expected only the authorized GET", reads)
	}
}
