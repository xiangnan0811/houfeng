package enroll

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"houfeng/internal/contracts/agentapi"
	au "houfeng/internal/contracts/agentupgrade"
)

type Client struct {
	baseURL            string
	httpClient         *http.Client
	hostIOEnabled      atomic.Bool
	hostIOBlockedUntil atomic.Int64
}

type RemoteError struct {
	StatusCode int
	Code       string
	Message    string
	RetryAfter time.Duration
}

func (e *RemoteError) Error() string {
	parts := []string{fmt.Sprintf("remote error status %d", e.StatusCode)}
	if e.Code != "" {
		parts = append(parts, fmt.Sprintf("code=%s", e.Code))
	}
	if e.Message != "" {
		parts = append(parts, fmt.Sprintf("message=%s", e.Message))
	}
	return strings.Join(parts, " ")
}

func NewClient(baseURL string) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		httpClient: &http.Client{
			Timeout: 10 * time.Second,
		},
	}
}

func (c *Client) Enroll(ctx context.Context, request agentapi.EnrollmentRequest) (*agentapi.EnrollmentResponse, error) {
	response := &agentapi.EnrollmentResponse{}
	if _, err := c.postJSON(ctx, agentapi.EnrollPath, request, response, nil); err != nil {
		return nil, err
	}
	return response, nil
}

// ErrProtocolUnavailable identifies a retryable health transport or availability failure.
var ErrProtocolUnavailable = errors.New("sync protocol health unavailable")

// CheckSyncProtocol validates the Center capabilities before transmitting.
func (c *Client) CheckSyncProtocol(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/healthz", nil)
	if err != nil {
		return fmt.Errorf("build sync protocol check: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req, trace := traceRequest(req)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return trace.failure("", 0, fmt.Errorf("%w: %w", ErrProtocolUnavailable, err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		err := errors.New("unexpected health status")
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			err = ErrProtocolUnavailable
		}
		failure := trace.failure("http_status", resp.StatusCode, err)
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
			now := time.Now()
			failure.retryNotBefore = now.Add(parseRetryAfter(resp.Header.Get("Retry-After"), now))
		}
		return failure
	}
	var health struct {
		Name                      string          `json:"name"`
		Status                    string          `json:"status"`
		AgentSyncProtocolRevision int             `json:"agent_sync_protocol_revision"`
		AgentSyncReplayWindow     int64           `json:"agent_sync_replay_window"`
		AgentHostIORevision       json.RawMessage `json:"agent_host_io_revision"`
	}
	const maxHealthBytes = 64 << 10
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxHealthBytes+1))
	if err != nil {
		if interruptedRead(err) {
			err = fmt.Errorf("%w: %w", ErrProtocolUnavailable, err)
		}
		return trace.failure("read_response", resp.StatusCode, err)
	}
	if len(body) > maxHealthBytes {
		return trace.failure("response_too_large", resp.StatusCode, errors.New("health response too large"))
	}
	if err := json.Unmarshal(body, &health); err != nil {
		return trace.failure("decode_response", resp.StatusCode, err)
	}
	if health.Name != "houfeng-center" || health.Status != "ok" ||
		health.AgentSyncProtocolRevision != agentapi.SyncProtocolRevision ||
		health.AgentSyncReplayWindow != agentapi.SyncReplayWindow {
		return trace.failure("incompatible_protocol", resp.StatusCode, errors.New("incompatible Center health capabilities"))
	}
	// Optional capabilities cannot make an otherwise valid v2 peer incompatible.
	c.hostIOEnabled.Store(string(health.AgentHostIORevision) == strconv.Itoa(agentapi.HostIORevision))
	return nil
}

func (c *Client) Sync(ctx context.Context, request agentapi.SyncRequest) (*agentapi.SyncResponse, error) {
	response := &agentapi.SyncResponse{}
	headers := map[string]string{
		agentapi.SyncProtocolHeader: strconv.Itoa(agentapi.SyncProtocolRevision),
	}
	if strings.TrimSpace(request.SyncToken) != "" {
		headers["Authorization"] = "Bearer " + strings.TrimSpace(request.SyncToken)
	}
	if request.LiveSignal != nil {
		headers[agentapi.IPQualityCollectionRevisionHeader] = "5"
	}
	if request.LiveSignal != nil && request.UpgradeReport != nil {
		encoded, err := json.Marshal(request.UpgradeReport)
		if err != nil {
			return nil, fmt.Errorf("marshal upgrade report: %w", err)
		}
		if encodedHeader := base64.RawURLEncoding.EncodeToString(encoded); len(encodedHeader) <= au.MaxReportHeader {
			headers[au.ReportHeader] = encodedHeader
		}
	}
	var expected string
	enabled := c.hostIOEnabled.Load()
	if enabled && request.BatchSequence > 0 && len(request.HostSamples) > 0 && time.Now().Unix() >= c.hostIOBlockedUntil.Load() {
		if digest, err := agentapi.CanonicalSyncBatchDigest(request); err == nil {
			if header, ack := agentapi.EncodeHostIO(request.HostSamples, digest); header != "" {
				headers[agentapi.HostIOHeader], expected = header, ack
			}
		}
	}
	reply, err := c.postJSON(ctx, agentapi.SyncPath, syncRequestPayloadFrom(request), response, headers)
	if err != nil {
		// A proxy can reject the extra header before the Center sees the body.
		// Keep the entry and retry through the normal scheduler without the
		// extension. Only a bare v2 rejection can then discard the entry.
		if expected != "" {
			stage, elapsed, status := FailureDetails(err)
			switch status {
			case http.StatusBadRequest, http.StatusForbidden, http.StatusRequestEntityTooLarge, http.StatusRequestHeaderFieldsTooLarge:
				c.hostIOBlockedUntil.Store(time.Now().Add(30 * time.Minute).Unix())
				return nil, &requestFailure{stage: stage, elapsed: elapsed, status: status, cause: errors.New("retry without optional host I/O header")}
			}
		}
		return nil, err
	}
	// A Center switch between two successful syncs need not cause an outage.
	// Old Centers omit the capability, independently of the proxy cooldown.
	revisions := reply.Values(agentapi.HostIORevisionHeader)
	c.hostIOEnabled.Store(len(revisions) == 1 && revisions[0] == strconv.Itoa(agentapi.HostIORevision))
	if expected != "" {
		values := reply.Values(agentapi.HostIOAckHeader)
		response.HostIOConfirmed = new(response.Disposition == agentapi.SyncDispositionRecorded && len(values) == 1 && values[0] == expected)
	} else if enabled {
		for i := range request.HostSamples {
			if request.HostSamples[i].HostIO != nil {
				response.HostIOConfirmed = new(false)
				break
			}
		}
	}
	return response, nil
}

type syncRequestPayload struct {
	ProtocolRevision     int                                    `json:"protocol_revision"`
	ProducerID           string                                 `json:"producer_id"`
	BatchSequence        int64                                  `json:"batch_sequence"`
	AllocatedThrough     int64                                  `json:"allocated_through"`
	RetiredThrough       int64                                  `json:"retired_through"`
	SessionID            string                                 `json:"session_id"`
	LiveSignal           *agentapi.LiveSignal                   `json:"live_signal,omitempty"`
	MonitoringInstanceID string                                 `json:"monitoring_instance_id"`
	Heartbeats           []agentapi.MonitoringInstanceHeartbeat `json:"heartbeats,omitempty"`
	HostSamples          []agentapi.HostSamplePayload           `json:"host_samples,omitempty"`
	ProbeObservations    []agentapi.ProbeObservationPayload     `json:"probe_observations,omitempty"`
	IPQualityReports     []agentapi.IPQualityReportPayload      `json:"ip_quality_reports,omitempty"`
	CommandResults       []agentapi.CommandResult               `json:"command_results,omitempty"`
}

func syncRequestPayloadFrom(request agentapi.SyncRequest) syncRequestPayload {
	return syncRequestPayload{
		ProtocolRevision:     request.ProtocolRevision,
		ProducerID:           request.ProducerID,
		BatchSequence:        request.BatchSequence,
		AllocatedThrough:     request.AllocatedThrough,
		RetiredThrough:       request.RetiredThrough,
		SessionID:            request.SessionID,
		LiveSignal:           request.LiveSignal,
		MonitoringInstanceID: request.MonitoringInstanceID,
		Heartbeats:           request.Heartbeats,
		HostSamples:          request.HostSamples,
		ProbeObservations:    request.ProbeObservations,
		IPQualityReports:     request.IPQualityReports,
		CommandResults:       request.CommandResults,
	}
}

func (c *Client) postJSON(ctx context.Context, path string, requestBody any, responseBody any, headers map[string]string) (http.Header, error) {
	payload, err := json.Marshal(requestBody)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	for key, value := range headers {
		req.Header.Set(key, value)
	}

	req, trace := traceRequest(req)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, trace.failure("", 0, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= http.StatusBadRequest {
		body, readErr := io.ReadAll(resp.Body)
		if readErr != nil {
			return nil, trace.failure("read_response", resp.StatusCode, readErr)
		}

		return nil, trace.failure("http_status", resp.StatusCode, decodeRemoteError(resp.StatusCode, body, resp.Header.Get("Retry-After"), time.Now()))
	}

	if err := json.NewDecoder(responseReader{resp.Body}).Decode(responseBody); err != nil {
		var readErr *responseReadError
		if errors.As(err, &readErr) {
			return nil, trace.failure("read_response", resp.StatusCode, err)
		}
		return nil, trace.failure("decode_response", resp.StatusCode, err)
	}

	return resp.Header, nil
}

func decodeRemoteError(statusCode int, body []byte, retryAfterHeader string, now time.Time) error {
	var retryAfter time.Duration
	if statusCode == http.StatusTooManyRequests || statusCode == http.StatusServiceUnavailable {
		retryAfter = parseRetryAfter(retryAfterHeader, now)
	}
	var response agentapi.ErrorResponse
	if err := json.Unmarshal(body, &response); err == nil && (response.Code != "" || response.Message != "") {
		return &RemoteError{
			StatusCode: statusCode,
			Code:       response.Code,
			Message:    response.Message,
			RetryAfter: retryAfter,
		}
	}

	message := strings.TrimSpace(string(body))
	if message == "" {
		message = http.StatusText(statusCode)
	}

	return &RemoteError{
		StatusCode: statusCode,
		Message:    message,
		RetryAfter: retryAfter,
	}
}

func parseRetryAfter(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	const fallback = 5 * time.Second
	if value == "" {
		return fallback
	}
	digitsOnly := true
	for _, char := range value {
		if char < '0' || char > '9' {
			digitsOnly = false
			break
		}
	}
	if digitsOnly {
		seconds, err := strconv.ParseUint(value, 10, 64)
		if err != nil || seconds == 0 {
			return fallback
		}
		if seconds > 60 {
			seconds = 60
		}
		return time.Duration(seconds) * time.Second
	}
	date, err := http.ParseTime(value)
	if err != nil {
		return fallback
	}
	wait := date.Sub(now)
	if wait < time.Second {
		return time.Second
	}
	if wait > time.Minute {
		return time.Minute
	}
	return wait
}
