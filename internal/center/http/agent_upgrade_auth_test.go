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

func TestUpgradeRoutesRequireActiveAdminAndSameOrigin(t *testing.T) {
	service, err := agentupgrade.New(nil, "", "", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, role, origin string
		want               int
		code               string
	}{
		{"ordinary admin", "admin", "https://center.example", http.StatusConflict, "upgrade_setup_https_required"},
		{"other role", "viewer", "https://center.example", http.StatusUnauthorized, ""},
		{"cross origin", "admin", "https://evil.example", http.StatusForbidden, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user := auth.User{UserID: middlewareTestUserID, Role: tc.role}
			protect := func(h http.Handler) http.Handler {
				return RequireSameOrigin("https://center.example")(RequireSession(&stubAuthSvc{user: user}, &stubScopeRepository{})(h))
			}
			router := New(RouterOptions{AuthMiddleware: protect, AgentUpgradesHandler: handlers.AgentUpgrades(service, "http://center.example", "v1.30.1", "")})
			req := httptest.NewRequest(http.MethodPost, "https://center.example/api/agent-upgrades/hosts/node/setup-command", nil)
			req.Header.Set("Origin", tc.origin)
			req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: "session"})
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != tc.want || (tc.code != "" && !strings.Contains(w.Body.String(), tc.code)) {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
			if tc.name == "ordinary admin" && w.Header().Get("Cache-Control") != "private, no-store" {
				t.Fatal("command response is cacheable")
			}
		})
	}
}
