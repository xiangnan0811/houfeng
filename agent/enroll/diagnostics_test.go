package enroll

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"houfeng/internal/contracts/agentapi"
)

type diagnosticTransport func(*http.Request) (*http.Response, error)

func (f diagnosticTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestProtocolRetryAfterAtResponse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, tc := range []struct {
			status int
			header string
			wait   int
		}{
			{429, "17", 17}, {503, "1", 1}, {429, "90", 60},
			{503, "", 5}, {429, "0", 5}, {503, "secret-invalid", 5},
			{502, "60", 0}, {401, "60", 0},
			{503, "+25s", 25}, {429, "-5s", 1}, {503, "+90s", 60},
		} {
			client := NewClient("https://center.invalid")
			client.httpClient.Transport = diagnosticTransport(func(*http.Request) (*http.Response, error) {
				time.Sleep(3 * time.Second)
				h := make(http.Header)
				value := tc.header
				if strings.HasSuffix(value, "s") {
					d, err := time.ParseDuration(value)
					if err != nil {
						t.Fatal(err)
					}
					value = time.Now().UTC().Add(d).Format(http.TimeFormat)
				}
				if value != "" {
					h.Set("Retry-After", value)
				}
				return &http.Response{StatusCode: tc.status, Header: h, Body: http.NoBody}, nil
			})
			err := client.CheckSyncProtocol(t.Context())
			if err == nil || errors.Is(err, ErrProtocolUnavailable) != (tc.status != 401) || strings.Contains(err.Error(), "secret") {
				t.Fatalf("status %d: %v", tc.status, err)
			}
			var want time.Time
			if tc.wait > 0 {
				want = time.Now().Add(time.Duration(tc.wait) * time.Second)
			}
			if got := ProtocolRetryNotBefore(err); !got.Equal(want) {
				t.Fatalf("%d %q: deadline %v, want %v", tc.status, tc.header, got, want)
			}
		}
	})
}

func TestHealthTransportPhaseIsSanitized(t *testing.T) {
	for _, phase := range []string{"dns", "connect", "tls", "write_request", "wait_response"} {
		t.Run(phase, func(t *testing.T) {
			client := NewClient("https://secret.invalid")
			client.httpClient.Transport = diagnosticTransport(func(req *http.Request) (*http.Response, error) {
				trace := httptrace.ContextClientTrace(req.Context())
				trace.DNSStart(httptrace.DNSStartInfo{Host: "secret.invalid"})
				if phase != "dns" {
					trace.ConnectStart("tcp", "secret.invalid:443")
				}
				if phase == "tls" {
					trace.TLSHandshakeStart()
				}
				if phase == "write_request" || phase == "wait_response" {
					trace.GotConn(httptrace.GotConnInfo{Reused: true})
				}
				if phase == "wait_response" {
					trace.WroteRequest(httptrace.WroteRequestInfo{})
				}
				return nil, errors.New("secret cause")
			})
			err := client.CheckSyncProtocol(t.Context())
			stage, elapsed, status := FailureDetails(err)
			if !errors.Is(err, ErrProtocolUnavailable) || stage != phase || elapsed < 0 || status != 0 || strings.Contains(err.Error(), "secret") {
				t.Fatalf("unexpected failure classification: %s %s %d", stage, elapsed, status)
			}
		})
	}
}

func TestHealthAndSyncDistinguishTruncatedTransportFromMalformedJSON(t *testing.T) {
	for _, tc := range []struct {
		name, stage string
		interrupted bool
	}{
		{"short HTTP body", "read_response", true},
		{"complete HTTP body", "decode_response", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.interrupted {
					w.Header().Set("Content-Length", "100")
				}
				_, _ = io.WriteString(w, `{"secret":`)
			}))
			defer server.Close()
			client := NewClient(server.URL)
			healthErr := client.CheckSyncProtocol(t.Context())
			if errors.Is(healthErr, ErrProtocolUnavailable) != tc.interrupted {
				t.Fatal("health retry policy changed")
			}
			_, syncErr := client.Sync(t.Context(), agentapi.SyncRequest{SyncToken: "secret"})
			for _, err := range []error{healthErr, syncErr} {
				stage, _, status := FailureDetails(err)
				if stage != tc.stage || status != 200 || strings.Contains(err.Error(), "secret") {
					t.Fatalf("unexpected stage=%s status=%d", stage, status)
				}
			}
		})
	}
}

type failedHealthBody struct{ err error }

func (b failedHealthBody) Read([]byte) (int, error) { return 0, b.err }

func TestHealthReadOnlyRetriesInterruptedTransfers(t *testing.T) {
	for _, tc := range []struct {
		err   error
		retry bool
	}{
		{context.DeadlineExceeded, true}, {syscall.ECONNRESET, true}, {syscall.ECONNABORTED, true},
		{context.Canceled, false}, {errors.New("secret invalid encoding"), false},
	} {
		client := NewClient("https://secret.invalid")
		client.httpClient.Transport = diagnosticTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(failedHealthBody{tc.err})}, nil
		})
		err := client.CheckSyncProtocol(t.Context())
		if !errors.Is(err, tc.err) || errors.Is(err, ErrProtocolUnavailable) != tc.retry || strings.Contains(err.Error(), "secret") {
			t.Fatalf("wrong retry policy for %T", tc.err)
		}
	}
}
