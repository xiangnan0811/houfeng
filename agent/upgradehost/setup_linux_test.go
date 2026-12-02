//go:build linux

package upgradehost

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	au "houfeng/internal/contracts/agentupgrade"
)

func TestSetupHTTPSKeyAndChallengeProof(t *testing.T) {
	center, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	grant := "grant.exact-bytes_123"
	binding := au.LocalAuthority{InstanceID: "mi_1", SessionID: "session", ProducerID: "producer"}
	token := "session.secret"
	sum := sha256.Sum256([]byte(grant + "\n" + binding.InstanceID + "\n" + binding.SessionID + "\n" + binding.ProducerID))
	challenge := "houfeng-upgrade-setup:" + hex.EncodeToString(sum[:])
	calls := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/prefix/api/agent/upgrade-key":
			_ = json.NewEncoder(w).Encode(map[string]string{"center_public_key": base64.RawURLEncoding.EncodeToString(center)})
		case "/prefix/api/agent/upgrade-setup":
			var payload struct {
				Grant   string              `json:"grant"`
				Binding au.LocalAuthority   `json:"binding"`
				Proof   au.SignedHostReport `json:"proof"`
			}
			if json.NewDecoder(r.Body).Decode(&payload) != nil || payload.Grant != grant || payload.Binding != binding || r.Header.Get("Authorization") != "Bearer "+token || payload.Proof.Body.Challenge != challenge || payload.Proof.Body.PublicKey != base64.RawURLEncoding.EncodeToString(pub) || !au.VerifyHostReport(pub, payload.Proof) {
				t.Error("invalid setup claim")
			}
			calls++
			if calls == 1 {
				w.WriteHeader(http.StatusConflict)
			} else {
				w.WriteHeader(http.StatusNoContent)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := server.Client()
	client.CheckRedirect = setupClient().CheckRedirect
	key, err := fetchCenterKey(context.Background(), client, server.URL+"/prefix")
	if err != nil || key != base64.RawURLEncoding.EncodeToString(center) {
		t.Fatalf("key: %q %v", key, err)
	}
	proof := au.SignHostReport(private, au.HostReport{PublicKey: base64.RawURLEncoding.EncodeToString(pub), Challenge: challenge})
	for _, want := range []int{http.StatusConflict, http.StatusNoContent} {
		got, err := submitSetup(context.Background(), client, server.URL+"/prefix", grant, token, binding, proof)
		if err != nil || got != want {
			t.Fatalf("setup status %d, %v; want %d", got, err, want)
		}
	}
}

func TestSetupRejectsRedirectAndInvalidOrigins(t *testing.T) {
	redirected := false
	destination := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { redirected = true }))
	defer destination.Close()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	client := server.Client()
	client.CheckRedirect = setupClient().CheckRedirect
	if _, err := fetchCenterKey(context.Background(), client, server.URL); err == nil {
		t.Fatal("redirected key accepted")
	}
	status, err := submitSetup(context.Background(), client, server.URL, "secret", "session.secret", au.LocalAuthority{}, au.SignedHostReport{})
	if err != nil || status != http.StatusTemporaryRedirect || redirected {
		t.Fatalf("redirect followed: status=%d err=%v", status, err)
	}
	for _, origin := range []string{"http://center", "https://user@center", "https://center/a/../b", "https://center/%2fescape", "https://center?x=1", "https://center#fragment", "https://"} {
		if validCenterOrigin(origin) {
			t.Errorf("accepted %s", origin)
		}
	}
	if !validCenterOrigin("https://center.example:8443") || !validCenterOrigin("https://center/"+strings.Repeat("x", 10)) {
		t.Fatal("origin validation")
	}
}

func TestPinnedSetupRequiresMatchingHTTPSKey(t *testing.T) {
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/prefix/api/agent/upgrade-key" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"center_public_key": base64.RawURLEncoding.EncodeToString(public)})
	}))
	defer server.Close()
	client := server.Client()
	if err := verifyPinnedCenter(context.Background(), client, server.URL+"/prefix", base64.RawURLEncoding.EncodeToString(public)); err != nil {
		t.Fatal(err)
	}
	if err := verifyPinnedCenter(context.Background(), client, server.URL+"/prefix", base64.RawURLEncoding.EncodeToString(make([]byte, ed25519.PublicKeySize))); err == nil {
		t.Fatal("different Center key accepted")
	}
}
