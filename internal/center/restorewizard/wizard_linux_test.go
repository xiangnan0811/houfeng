//go:build linux

package restorewizard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testServer(t *testing.T) *server {
	t.Helper()
	return &server{ctx: context.Background(), stage: t.TempDir(), archives: t.TempDir(), origin: "http://127.0.0.1:12345", token: "test-token", state: status{Stage: "select"}}
}
func request(s *server, method, path, origin, token string, body *bytes.Buffer, contentType string) *httptest.ResponseRecorder {
	if body == nil {
		body = new(bytes.Buffer)
	}
	r := httptest.NewRequest(method, s.origin+path, body)
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}
func TestWizardExpiryDoesNotInterruptRecovery(t *testing.T) {
	s := testServer(t)
	s.set("applying", "", "", true)
	if s.expire(time.Now().Add(time.Hour)) {
		t.Fatal("expired an active restore")
	}
	s.set("started", "", "", false)
	if s.expire(time.Now()) || !s.expire(time.Now().Add(2*time.Minute)) || s.reserve("started") {
		t.Fatal("completed session lifetime")
	}
	s.set("ready", "", "", false)
	if !s.expire(time.Now().Add(time.Hour)) || s.reserve("ready") {
		t.Fatal("idle key retained")
	}
}

func TestAuthenticationAndOrigin(t *testing.T) {
	s := testServer(t)
	cases := []struct {
		method, path, origin, token string
		want                        int
	}{
		{"GET", "/", "", "", 200}, {"GET", "/api/status", "", "", 403}, {"GET", "/api/status", "", "test-token", 200},
		{"GET", "/api/status", "http://evil.invalid", "test-token", 403}, {"POST", "/api/restore", "", "test-token", 403},
		{"POST", "/api/restore", "http://evil.invalid", "test-token", 403}, {"POST", "/api/restore", s.origin, "wrong", 403},
	}
	for _, c := range cases {
		if got := request(s, c.method, c.path, c.origin, c.token, nil, "").Code; got != c.want {
			t.Errorf("%s %s origin=%q: got %d want %d", c.method, c.path, c.origin, got, c.want)
		}
	}
	r := httptest.NewRequest("GET", s.origin+"/api/status", nil)
	r.Host = "evil.invalid"
	r.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("host rebinding: %d", w.Code)
	}
}
func TestRestoreRequiresIsolationAndVerifiedState(t *testing.T) {
	s := testServer(t)
	s.state.Stage = "ready"
	w := request(s, "POST", "/api/restore", s.origin, s.token, bytes.NewBufferString(`{"isolated":false}`), "application/json")
	if w.Code != 400 || s.state.Stage != "ready" || s.state.Busy {
		t.Fatalf("isolation result: %d %+v", w.Code, s.state)
	}
	w = request(s, "POST", "/api/start", s.origin, s.token, nil, "")
	if w.Code != 409 {
		t.Fatalf("start before verify: %d", w.Code)
	}
}
func TestStartupFailureCanBeRetried(t *testing.T) {
	s := testServer(t)
	s.target = "/srv/restored"
	attempts := 0
	s.compose = func(_ context.Context, dir string) error {
		attempts++
		if dir != s.target {
			t.Errorf("compose ran in %q", dir)
		}
		if attempts == 1 {
			return errors.New("network houfeng-proxy not found")
		}
		return nil
	}
	s.state.Stage = "verified"
	if w := request(s, "POST", "/api/start", s.origin, s.token, nil, ""); w.Code != 202 {
		t.Fatalf("first start: %d", w.Code)
	}
	s.wg.Wait()
	if s.state.Stage != "start_error" || s.state.Busy || s.state.Error == "" {
		t.Fatalf("failed start state: %+v", s.state)
	}
	if w := request(s, "POST", "/api/start", s.origin, s.token, nil, ""); w.Code != 202 {
		t.Fatalf("retry start: %d", w.Code)
	}
	s.wg.Wait()
	if s.state.Stage != "started" || s.state.Busy || s.state.Error != "" || attempts != 2 {
		t.Fatalf("retried start state: %+v after %d attempts", s.state, attempts)
	}
	if w := request(s, "POST", "/api/start", s.origin, s.token, nil, ""); w.Code != 409 || attempts != 2 {
		t.Fatalf("start after success: %d after %d attempts", w.Code, attempts)
	}
}
func TestInspectRejectsTraversalAndCleansIdentity(t *testing.T) {
	s := testServer(t)
	var body bytes.Buffer
	m := multipart.NewWriter(&body)
	_ = m.WriteField("choice", "../secret.age")
	p, err := m.CreateFormFile("identity", "key.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = p.Write([]byte("private"))
	_ = m.Close()
	w := request(s, "POST", "/api/inspect", s.origin, s.token, &body, m.FormDataContentType())
	if w.Code != 400 {
		t.Fatalf("got %d", w.Code)
	}
	if _, err := os.Stat(filepath.Join(s.stage, "identity")); !os.IsNotExist(err) {
		t.Fatalf("identity was not removed: %v", err)
	}
	if s.state.Busy || s.state.Stage != "select" {
		t.Fatalf("state: %+v", s.state)
	}
}
func TestInvalidArchiveCleansPrivateFiles(t *testing.T) {
	s := testServer(t)
	if err := os.WriteFile(filepath.Join(s.archives, "backup.age"), []byte("not an age archive"), 0600); err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	m := multipart.NewWriter(&body)
	if err := m.WriteField("choice", "backup.age"); err != nil {
		t.Fatal(err)
	}
	part, err := m.CreateFormFile("identity", "identity.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write([]byte("invalid identity")); err != nil {
		t.Fatal(err)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	w := request(s, "POST", "/api/inspect", s.origin, s.token, &body, m.FormDataContentType())
	if w.Code != 202 {
		t.Fatalf("inspect returned %d: %s", w.Code, w.Body.String())
	}
	s.wg.Wait()
	if s.state.Stage != "error" || s.state.Busy {
		t.Fatalf("invalid archive state: %+v", s.state)
	}
	for _, name := range []string{"identity", "archive.age"} {
		if _, err := os.Stat(filepath.Join(s.stage, name)); !os.IsNotExist(err) {
			t.Fatalf("temporary %s remains: %v", name, err)
		}
	}
}

func TestStatusListsOnlyRegularArchives(t *testing.T) {
	s := testServer(t)
	_ = os.WriteFile(filepath.Join(s.archives, "good.age"), []byte("x"), 0600)
	_ = os.WriteFile(filepath.Join(s.archives, "other.txt"), []byte("x"), 0600)
	_ = os.Symlink("good.age", filepath.Join(s.archives, "link.age"))
	w := request(s, "GET", "/api/status", "", s.token, nil, "")
	var result status
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if strings.Join(result.Archives, ",") != "good.age" {
		t.Fatalf("archives: %v", result.Archives)
	}
}
