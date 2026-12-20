package handlers

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"houfeng/internal/center/accessadmin"
	"houfeng/internal/center/http/sessionctx"
)

func TestBackupsProxyAuthorizationAndUnixSocket(t *testing.T) {
	// The CI worktree and temporary directory can exceed sockaddr_un.sun_path.
	t.Chdir(t.TempDir())
	socket := "manage.sock"
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	requests := make(chan string, 10)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		requests <- r.Method + " " + r.URL.RequestURI() + " " + string(body)
		switch {
		case strings.HasSuffix(r.URL.Path, "/download"):
			_, _ = w.Write([]byte("encrypted archive"))
		case r.Method == http.MethodPost:
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"running":true}`))
		case r.Method == http.MethodPut:
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":"正在运行"}`))
		default:
			_, _ = w.Write([]byte(`{"policy":{"enabled":true},"archives":[]}`))
		}
	})}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	client := NewBackupClient(socket)
	service := accessadmin.New(&accessAdminHandlerRepository{}, accessadmin.Options{})
	handler := Backups(service, client)
	id := "houfeng-20261219T123456Z-daily-0123456789abcdef.age"
	for _, tc := range []struct {
		method, path, body string
		code               int
		fragment           string
	}{
		{http.MethodGet, backupAPIPath + "?untrusted=1", "", 200, `"enabled":true`},
		{http.MethodPost, backupAPIPath + "/run", `{}`, 202, `"running":true`},
		{http.MethodPut, backupAPIPath, `{"enabled":true}`, 409, "正在运行"},
		{http.MethodGet, backupAPIPath + "/" + id + "/download", "", 200, "encrypted archive"},
		{http.MethodGet, backupAPIPath + "/evil.age/download", "", 400, "无效"},
	} {
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		r = r.WithContext(sessionctx.WithUserID(r.Context(), "usr_supervisor"))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != tc.code || !strings.Contains(w.Body.String(), tc.fragment) {
			t.Fatalf("%s %s: status %d body %q", tc.method, tc.path, w.Code, w.Body.String())
		}
		if w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal("missing no-store")
		}
		if strings.HasSuffix(tc.path, "/"+id+"/download") && w.Header().Get("Content-Disposition") != `attachment; filename="`+id+`"` {
			t.Fatal("unsafe download disposition")
		}
	}
	if got := <-requests; got != "GET /api/settings/backups " {
		t.Fatalf("forwarded query: %q", got)
	}
	if got := <-requests; got != "POST /api/settings/backups/run {}" {
		t.Fatalf("unexpected run: %q", got)
	}
	if got := <-requests; !strings.HasPrefix(got, "PUT /api/settings/backups ") {
		t.Fatalf("unexpected update: %q", got)
	}
	if got := <-requests; got != "GET /api/settings/backups/"+id+"/download " {
		t.Fatalf("unexpected download: %q", got)
	}
	select {
	case got := <-requests:
		t.Fatalf("invalid id reached daemon: %q", got)
	default:
	}

	for _, tc := range []struct {
		actor   string
		failure error
		want    int
	}{
		{"", nil, 401}, {"operator", accessadmin.ErrManagementForbidden, 403}, {"operator", errors.New("database unavailable"), 503},
	} {
		h := Backups(accessadmin.New(&accessAdminHandlerRepository{supervisorErr: tc.failure}, accessadmin.Options{}), client)
		r := httptest.NewRequest(http.MethodGet, backupAPIPath, nil)
		if tc.actor != "" {
			r = r.WithContext(sessionctx.WithUserID(r.Context(), tc.actor))
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Fatalf("authorization status %d, want %d", w.Code, tc.want)
		}
	}
}

func TestBackupsUnavailableDoesNotExposeSocketPath(t *testing.T) {
	service := accessadmin.New(&accessAdminHandlerRepository{}, accessadmin.Options{})
	r := httptest.NewRequest(http.MethodGet, backupAPIPath, nil)
	r = r.WithContext(sessionctx.WithUserID(r.Context(), "usr_supervisor"))
	w := httptest.NewRecorder()
	Backups(service, NewBackupClient(filepath.Join(t.TempDir(), "missing.sock"))).ServeHTTP(w, r)
	if w.Code != 503 || !strings.Contains(w.Body.String(), "backup_service_unavailable") || strings.Contains(w.Body.String(), "sock") {
		t.Fatalf("status %d body %q", w.Code, w.Body.String())
	}
}
