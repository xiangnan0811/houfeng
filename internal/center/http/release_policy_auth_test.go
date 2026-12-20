package http

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"houfeng/internal/center/agentupgrade"
	"houfeng/internal/center/auth"
	"houfeng/internal/center/http/handlers"
)

func TestReleasePolicyRequiresSameOriginAdminAndExplicitWrite(t *testing.T) {
	const origin = "https://center.example"
	service, err := agentupgrade.New(nil, "", "", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		role, from, body string
		want             int
	}{
		{"viewer", origin, `{}`, http.StatusUnauthorized},
		{"admin", "https://evil.example", `{}`, http.StatusForbidden},
		{"admin", origin, `{"revision":0}`, http.StatusBadRequest},
		{"admin", origin, `{"policy":{"mode":"direct"}}`, http.StatusBadRequest},
		{"admin", origin, `{"revision":0,"policy":{"mode":"proxy","proxy":"https://u:secret@bad"}}`, http.StatusBadRequest},
		{"admin", origin, `{"revision":1,"policy":{"mode":"direct","url":"https://bad"}}`, http.StatusBadRequest},
	} {
		user := auth.User{UserID: middlewareTestUserID, Role: tc.role}
		protect := func(h http.Handler) http.Handler {
			return RequireSameOrigin(origin)(RequireSession(&stubAuthSvc{user: user}, &stubScopeRepository{})(h))
		}
		router := New(RouterOptions{AuthMiddleware: protect, AgentUpgradesHandler: handlers.AgentUpgrades(service, origin, "v1.42.0", "")})
		for _, path := range []string{"/api/agent-upgrades/release-source", "/api/agent-upgrades/hosts/mi_001/release-source"} {
			r := httptest.NewRequest(http.MethodPut, origin+path, strings.NewReader(tc.body))
			r.Header.Set("Origin", tc.from)
			r.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: "session"})
			w := httptest.NewRecorder()
			router.ServeHTTP(w, r)
			if w.Code != tc.want || strings.Contains(w.Body.String(), "secret") {
				t.Fatalf("%s %s status=%d, want %d", path, tc.role, w.Code, tc.want)
			}
		}
	}
}

func TestReleaseSourceProofRejectsArbitraryAttempts(t *testing.T) {
	s, err := agentupgrade.New(nil, "", "", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	router := New(RouterOptions{AgentUpgradeSetupHandler: handlers.AgentUpgradeSetup(s, "https://center.example")})
	r := httptest.NewRequest(http.MethodPost, "/api/agent/upgrade-source", strings.NewReader(`{"url":"https://other.example"}`))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status=%d headers=%v", w.Code, w.Header())
	}
}
