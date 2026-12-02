package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"houfeng/internal/center/agentupgrade"
	"houfeng/internal/center/http/sessionctx"
	au "houfeng/internal/contracts/agentupgrade"
)

func TestAgentUpgradesRequireAdminAndExposeUnavailable(t *testing.T) {
	s, err := agentupgrade.New(nil, "", "")
	if err != nil {
		t.Fatal(err)
	}
	h := AgentUpgrades(s, "", "", "")
	for _, tc := range []struct {
		name, method, path, body string
		authenticated            bool
		status                   int
		code                     string
	}{
		{"unauthenticated", http.MethodGet, "/api/agent-upgrades/releases", "", false, http.StatusUnauthorized, "unauthenticated"},
		{"disabled", http.MethodGet, "/api/agent-upgrades/releases", "", true, http.StatusServiceUnavailable, "upgrade_unavailable"},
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

func TestRetrofitCommandPreservesAgentVersionAndBindsInstance(t *testing.T) {
	for _, tc := range []struct{ current, flags, forbidden string }{
		{"v1.30.0", "--version 'v1.30.0' --upgrade-updater-version 'v1.30.1'", "--upgrade-from-version"},
		{"v1.29.0", "--version 'v1.30.1' --upgrade-from-version 'v1.29.0'", "--upgrade-updater-version"},
	} {
		command := retrofitSetupCommand("https://center.example", "owner/repo", au.LocalAuthority{InstanceID: "mi_001", SessionID: "session_001", ProducerID: "producer_001"}, tc.current, "v1.30.1", "opaque-grant")
		for _, want := range []string{tc.flags, "--install-missing-deps", "--enable-online-upgrades-existing", "--upgrade-setup-stdin", "--upgrade-expected-instance 'mi_001'", "--upgrade-expected-session 'session_001'", "--upgrade-expected-producer 'producer_001'", "\nopaque-grant\nHOUFENG_UPGRADE_SETUP"} {
			if !strings.Contains(command, want) {
				t.Fatalf("%s: missing %q", tc.current, want)
			}
		}
		for _, forbidden := range []string{tc.forbidden, "--server-url", "--enrollment-token"} {
			if strings.Contains(command, forbidden) {
				t.Fatalf("%s: unexpected %q", tc.current, forbidden)
			}
		}
	}
}
