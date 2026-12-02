package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"houfeng/internal/center/agentupgrade"
)

func TestAgentUpgradePublicKeyRequiresHTTPSConfiguration(t *testing.T) {
	service, err := agentupgrade.New(nil, "", "", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		base   string
		status int
	}{{"https://center.example", http.StatusOK}, {"http://center.example", http.StatusConflict}} {
		w := httptest.NewRecorder()
		AgentUpgradeSetup(service, tc.base).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/agent/upgrade-key", nil))
		if w.Code != tc.status || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("base=%s status=%d cache=%q", tc.base, w.Code, w.Header().Get("Cache-Control"))
		}
		if tc.status == http.StatusOK {
			var body struct {
				CenterPublicKey string `json:"center_public_key"`
			}
			if err = json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.CenterPublicKey != service.PublicKey() {
				t.Fatalf("key response error=%v", err)
			}
		}
	}
}

func TestAgentUpgradeClaimRequiresBearer(t *testing.T) {
	service, err := agentupgrade.New(nil, "", "", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	h := AgentUpgradeSetup(service, "https://center.example")
	for _, tc := range []struct {
		authorization string
		status        int
	}{
		{"", http.StatusForbidden},
		{"Basic secret", http.StatusForbidden},
		{"Bearer", http.StatusForbidden},
		{"Bearer secret extra", http.StatusForbidden},
		{"Bearer secret", http.StatusServiceUnavailable},
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/agent/upgrade-setup", strings.NewReader(`{"grant":"grant","binding":{"instance_id":"instance","session_id":"session","producer_id":"producer"},"proof":{}}`))
		req.Header.Set("Authorization", tc.authorization)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Errorf("authorization %q: status=%d body=%s", tc.authorization, w.Code, w.Body.String())
		}
	}
}
