package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"houfeng/internal/center/agentupgrade"
	"houfeng/internal/center/http/sessionctx"
)

func TestAgentUpgradesRequireAdminAndExposeUnavailable(t *testing.T) {
	s, err := agentupgrade.New(nil, "", "")
	if err != nil {
		t.Fatal(err)
	}
	h := AgentUpgrades(s, "admin")
	for _, tc := range []struct {
		name, method, path, body string
		authenticated            bool
		status                   int
		code                     string
	}{
		{"unauthenticated", http.MethodGet, "/api/agent-upgrades/releases", "", false, http.StatusUnauthorized, "unauthenticated"},
		{"disabled", http.MethodGet, "/api/agent-upgrades/releases", "", true, http.StatusServiceUnavailable, "upgrade_unavailable"},
		{"disabled key", http.MethodGet, "/api/agent-upgrades/center-key", "", true, http.StatusServiceUnavailable, "upgrade_unavailable"},
		{"disabled input", http.MethodPost, "/api/agent-upgrades/preview", `{"instance_ids":[],"unknown":true}`, true, http.StatusServiceUnavailable, "upgrade_unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			if tc.authenticated {
				req = req.WithContext(sessionctx.WithUserID(req.Context(), "admin"))
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.code) {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			if rec.Header().Get("Cache-Control") != "private, no-store" {
				t.Fatal("upgrade responses must not be cached")
			}
		})
	}
}
