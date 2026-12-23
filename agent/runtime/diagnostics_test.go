package runtime

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"houfeng/agent/enroll"
	"houfeng/internal/contracts/agentapi"
)

func TestSyncAndProtocolShareRedactedRetryBudget(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodGet {
			w.WriteHeader(502)
		} else {
			w.WriteHeader(503)
		}
		_, _ = io.WriteString(w, `{"code":"secret_code","message":"secret_body"}`)
	}))
	defer server.Close()
	client := enroll.NewClient(server.URL + "/secret_path")
	_, syncErr := client.Sync(t.Context(), agentapi.SyncRequest{SyncToken: "secret_token"})
	protocolErr := client.CheckSyncProtocol(t.Context())
	if !errors.Is(protocolErr, enroll.ErrProtocolUnavailable) {
		t.Fatal("502 health should be retryable")
	}
	var logs bytes.Buffer
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	r := &Runtime{logger: slog.New(slog.NewTextHandler(&logs, nil)), now: func() time.Time { return now }}
	r.recordOfflineFailure(now)
	r.logSyncQueueReplayRetry(syncRoundResult{remainingEntries: 1}, classifySyncFailure(syncErr))
	r.clearOfflineFailure()
	now = now.Add(59 * time.Second)
	r.recordOfflineFailure(now)
	r.logProtocolRetry(protocolErr)
	now = now.Add(time.Second)
	r.logProtocolRetry(protocolErr)
	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	if len(lines) != 2 || strings.Contains(logs.String(), "secret") || strings.Contains(logs.String(), server.URL) {
		t.Fatal("retry budget or confidentiality violated")
	}
	for _, line := range lines {
		for _, key := range []string{"stage=http_status", "kind=remote", "elapsed_ms=", "retry_not_before="} {
			if !strings.Contains(line, key) {
				t.Fatalf("missing %s", key)
			}
		}
	}
	if !strings.Contains(lines[0], "operation=sync ") || !strings.Contains(lines[0], "status=503") || !strings.Contains(lines[0], "remaining_entries=1") ||
		!strings.Contains(lines[1], "operation=check_sync_protocol ") || !strings.Contains(lines[1], "status=502") || strings.Contains(lines[1], "_entries=") {
		t.Fatal("retry diagnostics misattributed the request or queue counts")
	}
}

func TestIncompatibleHealthTerminalDiagnosticIsSafe(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"name":"secret-body"}`)
	}))
	defer server.Close()
	err := enroll.NewClient(server.URL + "/secret-path").CheckSyncProtocol(t.Context())
	terminal := &runtimeOperationError{operation: "check_sync_protocol", cause: err}
	if errors.Is(terminal, enroll.ErrProtocolUnavailable) || !strings.Contains(terminal.Error(), "stage=incompatible_protocol") || strings.Contains(terminal.Error(), "secret") {
		t.Fatal("incompatible health was retryable, unclassified or leaked content")
	}
}
