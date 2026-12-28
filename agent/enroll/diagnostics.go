package enroll

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"sync/atomic"
	"syscall"
	"time"
)

// Callbacks may outlive Do. Keep only the phase, never addresses or headers.
type requestTrace struct {
	start time.Time
	phase atomic.Value
}

func traceRequest(req *http.Request) (*http.Request, *requestTrace) {
	t := &requestTrace{start: time.Now()}
	t.phase.Store("connect")
	trace := &httptrace.ClientTrace{
		DNSStart:          func(httptrace.DNSStartInfo) { t.phase.Store("dns") },
		ConnectStart:      func(string, string) { t.phase.Store("connect") },
		TLSHandshakeStart: func() { t.phase.Store("tls") },
		GotConn:           func(httptrace.GotConnInfo) { t.phase.Store("write_request") },
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err == nil {
				t.phase.Store("wait_response")
			}
		},
	}
	return req.WithContext(httptrace.WithClientTrace(req.Context(), trace)), t
}

type requestFailure struct {
	stage          string
	elapsed        time.Duration
	status         int
	cause          error
	retryNotBefore time.Time
}

func (e *requestFailure) Error() string { return "request failed at " + e.stage }
func (e *requestFailure) Unwrap() error { return e.cause }

func (t *requestTrace) failure(stage string, status int, cause error) *requestFailure {
	if stage == "" {
		stage = t.phase.Load().(string)
	}
	return &requestFailure{stage: stage, elapsed: time.Since(t.start), status: status, cause: cause}
}

// ProtocolRetryNotBefore returns the health response's retry deadline, or zero without a hint.
func ProtocolRetryNotBefore(err error) time.Time {
	var failure *requestFailure
	if errors.As(err, &failure) {
		return failure.retryNotBefore
	}
	return time.Time{}
}

// FailureDetails exposes only locally assigned diagnostics, not the underlying error.
func FailureDetails(err error) (stage string, elapsed time.Duration, status int) {
	var failure *requestFailure
	if errors.As(err, &failure) {
		return failure.stage, failure.elapsed, failure.status
	}
	return "", 0, 0
}

// A decoder can itself return unexpected EOF for a complete HTTP body.
// Mark only errors that actually came from the response stream.
type responseReader struct {
	io.Reader
}

type responseReadError struct{ error }

func (e *responseReadError) Unwrap() error { return e.error }

func (r responseReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if err != nil && err != io.EOF {
		err = &responseReadError{err}
	}
	return n, err
}

func interruptedRead(err error) bool {
	var networkErr net.Error
	return errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.ECONNABORTED) || errors.As(err, &networkErr) && networkErr.Timeout()
}
