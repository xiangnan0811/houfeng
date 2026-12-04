package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"houfeng/internal/center/backupfence"
)

func TestBackupFenceAllowsReadsAndRejectsMutations(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "backup")
	if err := backupfence.Prepare(dir); err != nil {
		t.Fatal(err)
	}
	center, release, err := backupfence.Join(context.Background(), dir, "center")
	if err != nil {
		t.Fatal(err)
	}
	release()
	defer center.Close()
	processor, release, err := backupfence.Join(context.Background(), dir, "processor")
	if err != nil {
		t.Fatal(err)
	}
	release()
	defer processor.Close()
	entered := make(chan struct{})
	finish := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		result <- backupfence.WithFreeze(context.Background(), dir, func(context.Context) error { close(entered); <-finish; return nil })
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("freeze did not start")
	}
	handler := BackupFence(center, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{http.MethodGet, "/api/attachments/a/content", http.StatusNoContent},
		{http.MethodPost, "/api/agent/sync", http.StatusServiceUnavailable},
		{http.MethodGet, "/api/records/client-cleanup", http.StatusServiceUnavailable},
	} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(tc.method, tc.path, nil))
		if recorder.Code != tc.status {
			t.Fatalf("%s %s: status %d", tc.method, tc.path, recorder.Code)
		}
		if tc.status == http.StatusServiceUnavailable && (recorder.Header().Get("Cache-Control") != "no-store" || recorder.Header().Get("Retry-After") == "") {
			t.Fatal("retry response must not be cached")
		}
	}
	close(finish)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}
