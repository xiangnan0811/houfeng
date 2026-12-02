package handlers

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"houfeng/internal/center/agentupgrade"
	"houfeng/internal/center/http/sessionctx"
)

func TestAgentUpgradesCenterKeyAvailableBeforeReleaseLookup(t *testing.T) {
	seed := make([]byte, ed25519.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(file, []byte(base64.RawURLEncoding.EncodeToString(seed)), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := agentupgrade.New(nil, file, "")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/agent-upgrades/center-key", nil)
	req = req.WithContext(sessionctx.WithUserID(req.Context(), "admin"))
	w := httptest.NewRecorder()
	AgentUpgrades(s, "admin").ServeHTTP(w, req)
	var result struct {
		CenterPublicKey string `json:"center_public_key"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	want := base64.RawURLEncoding.EncodeToString(ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey))
	if w.Code != http.StatusOK || result.CenterPublicKey != want {
		t.Fatalf("status=%d key=%q", w.Code, result.CenterPublicKey)
	}
	for _, operators := range []string{"", "someone-else"} {
		w = httptest.NewRecorder()
		AgentUpgrades(s, operators).ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("admin outside operator allowlist: status %d", w.Code)
		}
	}
}
