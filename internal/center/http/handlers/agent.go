package handlers

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"houfeng/internal/center/agentplan"
	"houfeng/internal/center/diagnostics"
	"houfeng/internal/center/enrollment"
	"houfeng/internal/center/ipquality"
	"houfeng/internal/center/monitoringinstances"
	"houfeng/internal/center/observations"
	"houfeng/internal/center/syncing"
	"houfeng/internal/contracts/agentapi"
	"houfeng/internal/contracts/agentupgrade"
)

type AgentEnrollService interface {
	EnrollMonitoringInstance(ctx context.Context, input enrollment.EnrollInput) (enrollment.EnrollResult, error)
}

type AgentSyncService interface {
	SyncBatch(ctx context.Context, batch syncing.Batch) (syncing.Result, error)
}

const (
	agentIdentityMaxBytes      = 256
	agentSecretMaxBytes        = 512
	agentErrorSummaryMaxBytes  = 2048
	agentCommandOutputMaxBytes = 128 << 10
	agentRawJSONMaxBytes       = 128 << 10
)

var errSyncStopping = errors.New("sync receiver stopping")

type AgentEndpointOptions struct {
	TrustedProxies []string
	RateLimit      AgentRateLimitOptions
	Now            func() time.Time
	// ReceptionFailure invalidates archive observation when the receiver cannot
	// accept traffic. Rejected traffic is never evidence that any Agent is online.
	ReceptionFailure func(context.Context, string)
	IncidentTasks    *SyncIncidentTasks
	Diagnostics      *diagnostics.Sync
}

type AgentRateLimitOptions struct {
	MaxRequestsByIP   int
	MaxRequestsGlobal int
	MaxTrackedKeys    int
	Window            time.Duration
	SweepInterval     time.Duration
	MaxSyncInflight   int
}

type agentRequestLimiter struct {
	mu            sync.Mutex
	now           func() time.Time
	window        time.Duration
	sweepInterval time.Duration
	nextSweep     time.Time
	maxIP         int
	maxGlobal     int
	maxKeys       int
	byIP          map[string][]time.Time
	global        []time.Time
	resolver      trustedProxyResolver
}

func defaultAgentRateLimitOptions() AgentRateLimitOptions {
	return AgentRateLimitOptions{
		MaxRequestsByIP:   120,
		MaxRequestsGlobal: 1000,
		MaxTrackedKeys:    10000,
		Window:            time.Minute,
		SweepInterval:     time.Minute,
		MaxSyncInflight:   32,
	}
}

func defaultAgentSyncRateLimitOptions() AgentRateLimitOptions {
	defaults := defaultAgentRateLimitOptions()
	defaults.MaxRequestsByIP = 2400
	defaults.MaxRequestsGlobal = 2400
	return defaults
}

func normalizeAgentRateLimitOptions(opts, defaults AgentRateLimitOptions) AgentRateLimitOptions {
	if opts.MaxRequestsByIP <= 0 {
		opts.MaxRequestsByIP = defaults.MaxRequestsByIP
	}
	if opts.MaxRequestsGlobal <= 0 {
		opts.MaxRequestsGlobal = defaults.MaxRequestsGlobal
	}
	if opts.MaxTrackedKeys <= 0 {
		opts.MaxTrackedKeys = defaults.MaxTrackedKeys
	}
	if opts.Window <= 0 {
		opts.Window = defaults.Window
	}
	if opts.SweepInterval <= 0 {
		opts.SweepInterval = defaults.SweepInterval
	}
	if opts.MaxSyncInflight <= 0 {
		opts.MaxSyncInflight = defaults.MaxSyncInflight
	}
	return opts
}

func newAgentRequestLimiter(opts AgentEndpointOptions) *agentRequestLimiter {
	opts.RateLimit = normalizeAgentRateLimitOptions(opts.RateLimit, defaultAgentRateLimitOptions())
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &agentRequestLimiter{
		now:           now,
		window:        opts.RateLimit.Window,
		sweepInterval: opts.RateLimit.SweepInterval,
		maxIP:         opts.RateLimit.MaxRequestsByIP,
		maxGlobal:     opts.RateLimit.MaxRequestsGlobal,
		maxKeys:       opts.RateLimit.MaxTrackedKeys,
		byIP:          make(map[string][]time.Time),
		resolver:      newTrustedProxyResolver(opts.TrustedProxies),
	}
}

func (l *agentRequestLimiter) allow(r *http.Request) bool {
	if l == nil {
		return true
	}
	clientIP := l.resolver.clientIP(r)
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now().UTC()
	cutoff := now.Add(-l.window)
	l.sweepExpiredLocked(now, cutoff)
	ipEvents := l.eventsForKey(clientIP, cutoff)
	l.global = pruneTimes(l.global, cutoff)
	if l.maxIP > 0 && len(ipEvents) >= l.maxIP {
		return false
	}
	if l.maxGlobal > 0 && len(l.global) >= l.maxGlobal {
		return false
	}
	if events, ok := l.trackableEventsForKey(clientIP, cutoff); ok {
		l.byIP[clientIP] = append(events, now)
	}
	l.global = append(l.global, now)
	return true
}

func (l *agentRequestLimiter) admitted() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := l.now().UTC().Add(-l.window)
	for i, event := range l.global {
		if !event.Before(cutoff) {
			return len(l.global) - i
		}
	}
	return 0
}

func (l *agentRequestLimiter) eventsForKey(key string, cutoff time.Time) []time.Time {
	events, ok := l.byIP[key]
	if !ok {
		return nil
	}
	events = pruneTimes(events, cutoff)
	if len(events) == 0 {
		delete(l.byIP, key)
		return nil
	}
	l.byIP[key] = events
	return events
}

func (l *agentRequestLimiter) trackableEventsForKey(key string, cutoff time.Time) ([]time.Time, bool) {
	events := l.eventsForKey(key, cutoff)
	if events != nil {
		return events, true
	}
	if l.maxKeys > 0 && len(l.byIP) >= l.maxKeys {
		return nil, false
	}
	return nil, true
}

func (l *agentRequestLimiter) sweepExpiredLocked(now, cutoff time.Time) {
	if l.sweepInterval <= 0 {
		return
	}
	if !l.nextSweep.IsZero() && now.Before(l.nextSweep) {
		return
	}
	sweepTimeMap(l.byIP, cutoff)
	l.nextSweep = now.Add(l.sweepInterval)
}

func rejectAgentRateLimited(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "5")
	writeAgentAPIError(w, http.StatusTooManyRequests, agentapi.ErrorCodeInvalidRequest, "too many requests")
}

type agentSyncInflightGate struct {
	mu      sync.Mutex
	slots   chan struct{}
	metrics *diagnostics.Sync
}

func newAgentSyncInflightGate(max int) *agentSyncInflightGate {
	if max <= 0 {
		max = defaultAgentRateLimitOptions().MaxSyncInflight
	}
	return &agentSyncInflightGate{slots: make(chan struct{}, max)}
}

func (g *agentSyncInflightGate) acquire() *syncSlotLease {
	g.mu.Lock()
	defer g.mu.Unlock()
	select {
	case g.slots <- struct{}{}:
		return &syncSlotLease{gate: g, tracking: g.metrics.AcquireSlot(), http: true}
	default:
		g.metrics.RecordCapacityExhaustion()
		return nil
	}
}

// The gate lock keeps ownership, diagnostics and physical admission in sync.
type syncSlotLease struct {
	gate       *agentSyncInflightGate
	tracking   *diagnostics.Slot
	http, task bool
}

func (l *syncSlotLease) startTask() {
	l.gate.mu.Lock()
	defer l.gate.mu.Unlock()
	l.task = true
	l.tracking.StartTask(diagnostics.PredecessorWait)
}

func (l *syncSlotLease) release(task bool) {
	l.gate.mu.Lock()
	defer l.gate.mu.Unlock()
	if task {
		l.task = false
		l.tracking.EndTask()
	} else {
		l.http = false
		l.tracking.EndHTTP()
	}
	if !l.http && !l.task {
		<-l.gate.slots
	}
}

func rejectAgentUnavailable(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "5")
	writeAgentAPIError(w, http.StatusServiceUnavailable, agentapi.ErrorCodeInvalidRequest, "service unavailable")
}

func AgentEnroll(svc AgentEnrollService) http.Handler {
	return AgentEnrollWithOptions(svc, AgentEndpointOptions{})
}

func AgentEnrollWithOptions(svc AgentEnrollService, opts AgentEndpointOptions) http.Handler {
	limiter := newAgentRequestLimiter(opts)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeAgentAPIError(w, http.StatusMethodNotAllowed, agentapi.ErrorCodeMethodNotAllowed, "method not allowed")
			return
		}
		if !limiter.allow(r) {
			rejectAgentRateLimited(w)
			return
		}

		var req agentapi.EnrollmentRequest
		if err := decodeJSONLimited(w, r, &req, AgentEnrollBodyLimit); err != nil {
			writeAgentAPIError(w, http.StatusBadRequest, agentapi.ErrorCodeInvalidJSON, "invalid json")
			return
		}
		if !isValidEnrollmentRequest(req) {
			writeAgentAPIError(w, http.StatusBadRequest, agentapi.ErrorCodeInvalidRequest, "invalid request")
			return
		}

		result, err := svc.EnrollMonitoringInstance(r.Context(), enrollment.EnrollInput{
			Token:       req.Token,
			Fingerprint: req.Fingerprint,
		})
		if err != nil {
			switch {
			case errors.Is(err, enrollment.ErrInvalidEnrollmentToken):
				writeAgentAPIError(w, http.StatusUnauthorized, agentapi.ErrorCodeInvalidEnrollmentToken, "invalid enrollment token")
			default:
				writeAgentAPIError(w, http.StatusInternalServerError, agentapi.ErrorCodeInternalError, "internal server error")
			}
			return
		}

		writeJSON(w, http.StatusOK, agentapi.EnrollmentResponse{
			SessionID:            result.SessionID,
			Capability:           result.Capability,
			MonitoringInstanceID: result.MonitoringInstanceID,
			BindingStatus:        result.BindingStatus,
			Status:               "accepted",
			SyncToken:            result.SyncToken,
		})
	})
}

func AgentSync(svc AgentSyncService) http.Handler {
	return AgentSyncWithOptions(svc, AgentEndpointOptions{})
}

func AgentSyncWithOptions(svc AgentSyncService, opts AgentEndpointOptions) http.Handler {
	opts.RateLimit = normalizeAgentRateLimitOptions(opts.RateLimit, defaultAgentSyncRateLimitOptions())
	limiter := newAgentRequestLimiter(opts)
	inflight := newAgentSyncInflightGate(opts.RateLimit.MaxSyncInflight)
	inflight.metrics = opts.Diagnostics
	opts.Diagnostics.Configure(opts.Now, opts.RateLimit.MaxSyncInflight, opts.RateLimit.MaxRequestsGlobal, opts.RateLimit.MaxRequestsByIP, opts.RateLimit.Window, limiter.admitted)
	receptionFailure := func(ctx context.Context, reason string) {
		if opts.ReceptionFailure != nil {
			opts.ReceptionFailure(ctx, reason)
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeAgentAPIError(w, http.StatusMethodNotAllowed, agentapi.ErrorCodeMethodNotAllowed, "method not allowed")
			return
		}
		originalWriter := w
		var event diagnostics.SyncEvent
		var measured *syncResponseWriter
		if opts.Diagnostics != nil {
			started := time.Now()
			measured = &syncResponseWriter{ResponseWriter: w}
			body := &syncBodyReader{ReadCloser: r.Body}
			w = measured
			r.Body = body
			defer func() {
				event.Duration = time.Since(started)
				event.UploadBytes = body.bytes
				event.ResponseBytes = measured.bytes
				event.WriteError = measured.writeError
				if event.Outcome == "" {
					switch measured.status {
					case http.StatusOK:
						event.Outcome = "success"
					case http.StatusUnauthorized:
						event.Outcome = "unauthorized"
					case http.StatusConflict, http.StatusNotFound:
						event.Outcome = "conflicts"
					case http.StatusInternalServerError:
						event.Outcome = "internal_errors"
					default:
						event.Outcome = "invalid"
					}
				}
				opts.Diagnostics.Record(event)
			}()
		}
		if !limiter.allow(r) {
			event.Outcome = "rate_limited"
			receptionFailure(r.Context(), "sync_rate_limited")
			rejectAgentRateLimited(w)
			return
		}
		syncToken, ok := syncTokenFromAuthorizationHeader(r)
		if !ok {
			writeAgentAPIError(w, http.StatusUnauthorized, agentapi.ErrorCodeInvalidSyncToken, "invalid sync token")
			return
		}
		slot := inflight.acquire()
		if slot == nil {
			event.Outcome = "capacity_exhausted"
			receptionFailure(r.Context(), "sync_capacity_exhausted")
			rejectAgentUnavailable(w)
			return
		}
		defer slot.release(false)
		if measured != nil {
			measured.slot = slot.tracking
		}
		protocolHeaders := r.Header.Values(agentapi.SyncProtocolHeader)
		if len(protocolHeaders) != 1 || protocolHeaders[0] != strconv.Itoa(agentapi.SyncProtocolRevision) {
			writeAgentAPIError(w, http.StatusUpgradeRequired, agentapi.ErrorCodeSyncProtocolRequired, "sync protocol required")
			return
		}

		var req agentapi.SyncRequest
		if err := decodeJSONLimited(originalWriter, r, &req, AgentSyncBodyLimit); err != nil {
			writeAgentAPIError(w, http.StatusBadRequest, agentapi.ErrorCodeInvalidJSON, "invalid json")
			return
		}
		event.Backfill = syncHasBackfill(req)
		req.SyncToken = syncToken
		if req.ProtocolRevision != agentapi.SyncProtocolRevision {
			writeAgentAPIError(w, http.StatusUpgradeRequired, agentapi.ErrorCodeSyncProtocolRequired, "sync protocol required")
			return
		}
		if !isValidSyncRequest(req) {
			writeAgentAPIError(w, http.StatusBadRequest, agentapi.ErrorCodeInvalidRequest, "invalid request")
			return
		}

		digest, err := agentapi.CanonicalSyncBatchDigest(req)
		if err != nil {
			writeAgentAPIError(w, http.StatusBadRequest, agentapi.ErrorCodeInvalidRequest, "invalid request")
			return
		}
		batch := syncBatchFromRequest(req)
		batch.PayloadDigest = digest
		var hostIOAck string
		if values := r.Header.Values(agentapi.HostIOHeader); len(values) == 1 {
			hostIOAck = attachHostIO(batch.Observations.HostSamples, values[0], digest)
		}
		if req.LiveSignal != nil {
			batch.UpgradeReport = upgradeReportFromHeader(r.Header.Values(agentupgrade.ReportHeader))
		}
		values := r.Header.Values(agentapi.IPQualityCollectionRevisionHeader)
		if req.LiveSignal != nil && len(values) == 1 && values[0] == "5" {
			batch.IPQualityCollectionRevision = agentapi.IPQualitySelectiveCollectionRevision
		}
		var result syncing.Result
		err = syncing.ValidateBatchProtocol(batch)
		if err == nil {
			if opts.IncidentTasks != nil {
				result, err = opts.IncidentTasks.syncBatch(r.Context(), svc, batch, slot)
			} else {
				slot.tracking.SetHTTPStage(diagnostics.Committing)
				result, err = svc.SyncBatch(r.Context(), batch)
			}
		}
		if err != nil {
			switch {
			case errors.Is(err, errSyncStopping):
				event.Outcome = "stopping"
				rejectAgentUnavailable(w)
			case errors.Is(err, syncing.ErrSyncProtocolRequired):
				writeAgentAPIError(w, http.StatusUpgradeRequired, agentapi.ErrorCodeSyncProtocolRequired, "sync protocol required")
			case errors.Is(err, syncing.ErrSyncProducerMismatch):
				writeAgentAPIError(w, http.StatusConflict, agentapi.ErrorCodeSyncProducerMismatch, "sync producer mismatch")
			case errors.Is(err, syncing.ErrSyncBatchRetired):
				writeAgentAPIError(w, http.StatusConflict, agentapi.ErrorCodeSyncBatchRetired, "sync batch retired")
			case errors.Is(err, syncing.ErrSyncBatchIdentityConflict):
				writeAgentAPIError(w, http.StatusConflict, agentapi.ErrorCodeSyncBatchIdentityConflict, "sync batch identity conflict")
			case errors.Is(err, syncing.ErrInvalidReplayState), errors.Is(err, syncing.ErrHeartbeatRequired):
				writeAgentAPIError(w, http.StatusBadRequest, agentapi.ErrorCodeInvalidRequest, "invalid request")
			case errors.Is(err, syncing.ErrInvalidSyncToken):
				writeAgentAPIError(w, http.StatusUnauthorized, agentapi.ErrorCodeInvalidSyncToken, "invalid sync token")
			case errors.Is(err, syncing.ErrBindingNotAccepted):
				writeAgentAPIError(w, http.StatusConflict, agentapi.ErrorCodeBindingNotAccepted, "binding not accepted")
			case errors.Is(err, monitoringinstances.ErrMonitoringInstanceNotFound):
				writeAgentAPIError(w, http.StatusNotFound, agentapi.ErrorCodeMonitoringInstanceNotFound, "monitoring instance not found")
			case errors.Is(err, observations.ErrInvalidProbeObservation):
				writeAgentAPIError(w, http.StatusBadRequest, agentapi.ErrorCodeInvalidRequest, "invalid request")
			default:
				var pgError *pgconn.PgError
				var connectError *pgconn.ConnectError
				var pgTransport interface{ SafeToRetry() bool }
				if errors.As(err, &pgError) || errors.As(err, &connectError) || errors.As(err, &pgTransport) || pgconn.Timeout(err) || errors.Is(err, pgx.ErrNoRows) || errors.Is(err, pgx.ErrTxClosed) || errors.Is(err, pgx.ErrTxCommitRollback) {
					event.Outcome = "database_errors"
				}
				receptionFailure(r.Context(), "sync_internal_error")
				writeAgentAPIError(w, http.StatusInternalServerError, agentapi.ErrorCodeInternalError, "internal server error")
			}
			return
		}

		event.Disposition = string(result.Disposition)
		if req.LiveSignal != nil {
			event.LiveInstance = req.MonitoringInstanceID
		}
		var plan *agentapi.SyncPlan
		if result.Disposition != syncing.ResultDispositionDeferred {
			plan = syncPlanToAPI(result.Plan)
		}
		if hostIOAck != "" && result.HostIOPersisted && result.Disposition == syncing.ResultDispositionRecorded {
			w.Header().Set(agentapi.HostIOAckHeader, hostIOAck)
		}
		writeJSON(w, http.StatusOK, agentapi.SyncResponse{
			SessionID:      result.SessionID,
			ProducerID:     result.ProducerID,
			BatchSequence:  result.BatchSequence,
			BatchDigest:    result.BatchDigest,
			Disposition:    string(result.Disposition),
			RetiredThrough: result.RetiredThrough,
			StopCollection: result.StopCollection,
			AcceptedAt:     result.AcceptedAt,
			Status:         "accepted",
			Plan:           plan,
			Upgrade:        result.Upgrade,
		})
	})
}

// A corrupt or unsupported optional header cannot invalidate a v2 batch.
func attachHostIO(samples []observations.HostSampleWrite, header string, digest [32]byte) string {
	readings, ack := agentapi.DecodeHostIO(header, digest, len(samples))
	for i, d := range readings {
		samples[i].DiskAwaitMS, samples[i].DiskQueueDepth = d.DiskAwaitMS, d.DiskQueueDepth
		samples[i].IOPSISomePct, samples[i].IOPSIFullPct = d.IOPSISomePct, d.IOPSIFullPct
	}
	return ack
}

func syncHasBackfill(req agentapi.SyncRequest) bool {
	for _, v := range req.Heartbeats {
		if v.IsBackfilled {
			return true
		}
	}
	for _, v := range req.HostSamples {
		if v.IsBackfilled {
			return true
		}
	}
	for _, v := range req.ProbeObservations {
		if v.IsBackfilled {
			return true
		}
	}
	for _, v := range req.IPQualityReports {
		if v.IsBackfilled {
			return true
		}
	}
	return false
}

type syncBodyReader struct {
	io.ReadCloser
	bytes int64
}

func (r *syncBodyReader) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	r.bytes += int64(n)
	return n, err
}

type syncResponseWriter struct {
	http.ResponseWriter
	status     int
	bytes      int64
	writeError bool
	slot       *diagnostics.Slot
}

func (w *syncResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *syncResponseWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.slot.SetHTTPStage(diagnostics.Responding)
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}
func (w *syncResponseWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.slot.SetHTTPStage(diagnostics.Responding)
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(p)
	w.bytes += int64(n)
	if err != nil || n != len(p) {
		w.writeError = true
	}
	return n, err
}
func (w *syncResponseWriter) ReadFrom(r io.Reader) (int64, error) {
	if w.status == 0 {
		w.slot.SetHTTPStage(diagnostics.Responding)
		w.status = http.StatusOK
	}
	var n int64
	var err error
	if rf, ok := w.ResponseWriter.(io.ReaderFrom); ok {
		n, err = rf.ReadFrom(r)
	} else {
		n, err = io.Copy(struct{ io.Writer }{w.ResponseWriter}, r)
	}
	w.bytes += n
	if err != nil {
		w.writeError = true
	}
	return n, err
}

// MeasureAgentReleases counts payload bytes actually delivered to the writer.
func MeasureAgentReleases(next http.Handler, metrics *diagnostics.Sync) http.Handler {
	if metrics == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		measured := &syncResponseWriter{ResponseWriter: w}
		defer func() { metrics.RecordRelease(measured.bytes, measured.writeError) }()
		next.ServeHTTP(measured, r)
	})
}

// A malformed optional upgrade report must not poison an otherwise valid batch.
func upgradeReportFromHeader(values []string) *agentupgrade.SignedHostReport {
	if len(values) != 1 || len(values[0]) > agentupgrade.MaxReportHeader {
		return nil
	}
	body, err := base64.RawURLEncoding.Strict().DecodeString(values[0])
	if err != nil {
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	var report agentupgrade.SignedHostReport
	if decoder.Decode(&report) != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		return nil
	}
	return &report
}

func syncTokenFromAuthorizationHeader(r *http.Request) (string, bool) {
	const bearerPrefix = "Bearer "
	authorization := r.Header.Get("Authorization")
	if !strings.HasPrefix(authorization, bearerPrefix) {
		return "", false
	}
	token := strings.TrimPrefix(authorization, bearerPrefix)
	if token == "" {
		return "", false
	}
	if len(token) > agentSecretMaxBytes {
		return "", false
	}
	for _, r := range token {
		if r <= ' ' || r == '"' || r == '\'' || r == '\\' {
			return "", false
		}
	}
	return token, true
}

func writeAgentAPIError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, agentapi.ErrorResponse{Code: code, Message: message})
}

func isValidEnrollmentRequest(req agentapi.EnrollmentRequest) bool {
	return requiredMax(req.Token, agentSecretMaxBytes) &&
		requiredMax(req.Fingerprint, agentIdentityMaxBytes)
}

func isValidSyncRequest(req agentapi.SyncRequest) bool {
	if req.ProtocolRevision != agentapi.SyncProtocolRevision ||
		!agentapi.ValidSyncProducerID(req.ProducerID) ||
		req.AllocatedThrough < 0 || req.RetiredThrough < 0 ||
		req.RetiredThrough > req.AllocatedThrough || req.BatchSequence < 0 {
		return false
	}
	hasFacts := len(req.Heartbeats)+len(req.HostSamples)+len(req.ProbeObservations)+len(req.IPQualityReports)+len(req.CommandResults) > 0
	if hasFacts {
		if req.BatchSequence == 0 || req.BatchSequence > req.AllocatedThrough {
			return false
		}
	} else if req.BatchSequence != 0 {
		return false
	}
	if !requiredMax(req.SessionID, agentIdentityMaxBytes) {
		return false
	}
	if req.LiveSignal != nil && (req.LiveSignal.Sequence <= 0 || !requiredMax(req.LiveSignal.Fingerprint, agentIdentityMaxBytes)) {
		return false
	}
	if !requiredMax(req.MonitoringInstanceID, agentIdentityMaxBytes) ||
		!requiredMax(req.SyncToken, agentSecretMaxBytes) {
		return false
	}
	if exceedsAgentBatchLimit(len(req.Heartbeats), len(req.HostSamples), len(req.ProbeObservations), len(req.IPQualityReports), len(req.CommandResults)) {
		return false
	}

	heartbeatSyncBatchID := req.ProducerID + ":" + strconv.FormatInt(req.BatchSequence, 10)
	if len(req.Heartbeats) == 0 && (len(req.HostSamples)+len(req.ProbeObservations)+len(req.IPQualityReports)+len(req.CommandResults) > 0) {
		return false
	}
	for _, heartbeat := range req.Heartbeats {
		if heartbeat.SyncBatchID != heartbeatSyncBatchID ||
			!isValidAgentCarrier(heartbeat.ObservedAt, heartbeat.AgentVersion, heartbeat.Fingerprint, heartbeat.SyncBatchID) {
			return false
		}
	}

	for _, sample := range req.HostSamples {
		if sample.SyncBatchID != heartbeatSyncBatchID ||
			!isValidAgentCarrier(sample.ObservedAt, sample.AgentVersion, sample.Fingerprint, sample.SyncBatchID) ||
			len(sample.Containers) > syncing.MaxBatchItems {
			return false
		}
		for _, container := range sample.Containers {
			if !optionalMax(container.ID, agentIdentityMaxBytes) ||
				!optionalMax(container.Name, agentIdentityMaxBytes) ||
				!optionalMax(container.Image, agentIdentityMaxBytes) ||
				!optionalMax(container.Status, agentIdentityMaxBytes) {
				return false
			}
		}
	}

	for _, observation := range req.ProbeObservations {
		if observation.SyncBatchID != heartbeatSyncBatchID ||
			!requiredMax(observation.TargetID, agentIdentityMaxBytes) ||
			!requiredMax(observation.ProbeItemID, agentIdentityMaxBytes) ||
			!requiredMax(observation.ProbeKind, agentIdentityMaxBytes) ||
			!isValidAgentCarrier(observation.ObservedAt, observation.AgentVersion, observation.Fingerprint, observation.SyncBatchID) ||
			!requiredMax(observation.ResultKind, agentIdentityMaxBytes) ||
			!optionalMax(observation.ErrorCode, agentIdentityMaxBytes) ||
			!optionalMax(observation.ErrorSummary, agentErrorSummaryMaxBytes) {
			return false
		}
	}
	for _, report := range req.IPQualityReports {
		if report.SyncBatchID != heartbeatSyncBatchID ||
			!isValidAgentCarrier(report.ObservedAt, report.AgentVersion, report.Fingerprint, report.SyncBatchID) ||
			!requiredMax(report.IPAddress, agentIdentityMaxBytes) ||
			report.IPVersion == 0 ||
			!requiredMax(report.Status, agentIdentityMaxBytes) ||
			!optionalMax(report.ASN, agentIdentityMaxBytes) ||
			!optionalMax(report.Organization, agentErrorSummaryMaxBytes) ||
			!optionalMax(report.UseRegionCode, agentIdentityMaxBytes) ||
			!optionalMax(report.UseRegionName, agentIdentityMaxBytes) ||
			!optionalMax(report.RegisteredRegionCode, agentIdentityMaxBytes) ||
			!optionalMax(report.RegisteredRegionName, agentIdentityMaxBytes) ||
			!optionalMax(report.RiskLevel, agentIdentityMaxBytes) ||
			!optionalMax(report.ErrorCode, agentIdentityMaxBytes) ||
			!optionalMax(report.ErrorSummary, agentErrorSummaryMaxBytes) ||
			len(report.RawJSON) > agentRawJSONMaxBytes ||
			len(report.DiagnosticsJSON) > agentRawJSONMaxBytes ||
			len(report.ProviderResults) > syncing.MaxBatchItems ||
			len(report.ServiceUnlocks) > syncing.MaxBatchItems {
			return false
		}
		if !isValidIPQualityReportStatus(report.Status) {
			return false
		}
		for _, provider := range report.ProviderResults {
			if !requiredMax(provider.Provider, agentIdentityMaxBytes) ||
				!optionalMax(provider.Status, agentIdentityMaxBytes) ||
				!optionalMax(provider.SourceType, agentIdentityMaxBytes) ||
				!optionalMax(provider.UsageType, agentIdentityMaxBytes) ||
				!optionalMax(provider.CompanyType, agentIdentityMaxBytes) ||
				!optionalMax(provider.RiskLevel, agentIdentityMaxBytes) ||
				!optionalMax(provider.RiskScore, agentIdentityMaxBytes) ||
				!optionalMax(provider.RegionCode, agentIdentityMaxBytes) ||
				!optionalMax(provider.RegionName, agentIdentityMaxBytes) ||
				!optionalMax(provider.ErrorCode, agentIdentityMaxBytes) ||
				!optionalMax(provider.ErrorSummary, agentErrorSummaryMaxBytes) ||
				len(provider.ExtraJSON) > agentRawJSONMaxBytes {
				return false
			}
			if provider.Status != "" && !isValidIPQualitySourceStatus(provider.Status) {
				return false
			}
			if provider.SourceType != "" && !isValidIPQualitySourceType(provider.SourceType) {
				return false
			}
		}
		for _, unlock := range report.ServiceUnlocks {
			if !requiredMax(unlock.Service, agentIdentityMaxBytes) ||
				!requiredMax(unlock.Status, agentIdentityMaxBytes) ||
				!optionalMax(unlock.Source, agentIdentityMaxBytes) ||
				!optionalMax(unlock.ProbeStatus, agentIdentityMaxBytes) ||
				!optionalMax(unlock.Region, agentIdentityMaxBytes) ||
				!optionalMax(unlock.UnlockType, agentIdentityMaxBytes) ||
				!optionalMax(unlock.ErrorCode, agentIdentityMaxBytes) ||
				!optionalMax(unlock.ErrorSummary, agentErrorSummaryMaxBytes) ||
				len(unlock.ExtraJSON) > agentRawJSONMaxBytes {
				return false
			}
			if !isValidIPQualityServiceStatus(unlock.Status) {
				return false
			}
			if unlock.ProbeStatus != "" && !isValidIPQualitySourceStatus(unlock.ProbeStatus) {
				return false
			}
		}
		if err := agentapi.ValidateIPQualityProduct(report); err != nil {
			return false
		}
	}
	for _, result := range req.CommandResults {
		if !requiredMax(result.ActionID, agentIdentityMaxBytes) ||
			!requiredMax(result.CommandID, agentIdentityMaxBytes) ||
			!optionalMax(result.Stdout, agentCommandOutputMaxBytes) ||
			!optionalMax(result.Stderr, agentCommandOutputMaxBytes) {
			return false
		}
	}

	return true
}

func exceedsAgentBatchLimit(lengths ...int) bool {
	for _, length := range lengths {
		if length > syncing.MaxBatchItems {
			return true
		}
	}
	return false
}

func isValidAgentCarrier(observedAt time.Time, agentVersion, fingerprint, syncBatchID string) bool {
	return !observedAt.IsZero() &&
		requiredMax(agentVersion, agentIdentityMaxBytes) &&
		requiredMax(fingerprint, agentIdentityMaxBytes) &&
		requiredMax(syncBatchID, agentIdentityMaxBytes)
}

func requiredMax(value string, maxBytes int) bool {
	return value != "" && optionalMax(value, maxBytes)
}

func optionalMax(value string, maxBytes int) bool {
	return len(value) <= maxBytes
}

func isValidIPQualityReportStatus(value string) bool {
	switch value {
	case agentapi.IPQualityStatusSuccess, agentapi.IPQualityStatusPartial, agentapi.IPQualityStatusFailure:
		return true
	default:
		return false
	}
}

func isValidIPQualitySourceStatus(value string) bool {
	switch value {
	case "success", "failure", "skipped", "not_configured":
		return true
	default:
		return false
	}
}

func isValidIPQualitySourceType(value string) bool {
	switch value {
	case "default", "optional", "custom":
		return true
	default:
		return false
	}
}

func isValidIPQualityServiceStatus(value string) bool {
	switch value {
	case "unlocked", "blocked", "partial", "unknown":
		return true
	default:
		return false
	}
}

func observationBatchFromSyncRequest(req agentapi.SyncRequest) (observations.BatchWrite, bool) {
	if len(req.HostSamples) == 0 && len(req.ProbeObservations) == 0 {
		return observations.BatchWrite{}, false
	}

	batch := observations.BatchWrite{
		MonitoringInstanceID: req.MonitoringInstanceID,
		HostSamples:          make([]observations.HostSampleWrite, 0, len(req.HostSamples)),
		ProbeObservations:    make([]observations.ProbeObservationWrite, 0, len(req.ProbeObservations)),
	}

	for _, sample := range req.HostSamples {
		batch.HostSamples = append(batch.HostSamples, observations.HostSampleWrite{
			MonitoringInstanceID: req.MonitoringInstanceID,
			ObservedAt:           sample.ObservedAt,
			AgentVersion:         sample.AgentVersion,
			Fingerprint:          sample.Fingerprint,
			CPUUsagePct:          sample.CPUUsagePct,
			CPURatesValid:        normalizedCPURatesValid(sample.CPURatesValid, sample.CPUUsagePct, sample.CPUIOWaitPct, sample.CPUStealPct),
			Load1:                sample.Load1,
			Load5:                sample.Load5,
			Load15:               sample.Load15,
			MemUsedPct:           sample.MemUsedPct,
			MemAvailableBytes:    sample.MemAvailableBytes,
			MemTotalBytes:        sample.MemTotalBytes,
			SwapUsedPct:          sample.SwapUsedPct,
			DiskUsedPct:          sample.DiskUsedPct,
			DiskTotalBytes:       sample.DiskTotalBytes,
			InodeUsedPct:         sample.InodeUsedPct,
			NetInBytesPerSec:     sample.NetInBytesPerSec,
			NetOutBytesPerSec:    sample.NetOutBytesPerSec,
			NetworkRatesValid:    sample.NetworkRatesValid,
			CPUIOWaitPct:         sample.CPUIOWaitPct,
			CPUStealPct:          sample.CPUStealPct,
			DiskReadBytesPerSec:  sample.DiskReadBytesPerSec,
			DiskWriteBytesPerSec: sample.DiskWriteBytesPerSec,
			DiskBusyPct:          sample.DiskBusyPct,
			UptimeSeconds:        sample.UptimeSeconds,
			MaintenanceContext:   sample.MaintenanceContext,
			IsBackfilled:         sample.IsBackfilled,
			SyncBatchID:          sample.SyncBatchID,
			Containers:           sample.Containers,
		})
	}

	for _, observation := range req.ProbeObservations {
		batch.ProbeObservations = append(batch.ProbeObservations, observations.ProbeObservationWrite{
			MonitoringInstanceID: req.MonitoringInstanceID,
			TargetID:             observation.TargetID,
			ProbeItemID:          observation.ProbeItemID,
			ProbeKind:            observation.ProbeKind,
			ObservedAt:           observation.ObservedAt,
			AgentVersion:         observation.AgentVersion,
			Fingerprint:          observation.Fingerprint,
			ResultKind:           observation.ResultKind,
			LatencyMS:            observation.LatencyMS,
			HTTPStatus:           observation.HTTPStatus,
			TLSExpiryDays:        observation.TLSExpiryDays,
			ErrorCode:            observation.ErrorCode,
			ErrorSummary:         observation.ErrorSummary,
			MaintenanceContext:   observation.MaintenanceContext,
			IsBackfilled:         observation.IsBackfilled,
			SyncBatchID:          observation.SyncBatchID,
		})
	}

	return batch, true
}

func normalizedCPURatesValid(valid *bool, usage, iowait, steal float64) *bool {
	if agentapi.CPURatesUsable(valid, usage, iowait, steal) {
		return valid
	}
	return new(false)
}

func syncBatchFromRequest(req agentapi.SyncRequest) syncing.Batch {
	heartbeats := make([]syncing.HeartbeatPayload, 0, len(req.Heartbeats))
	for _, heartbeat := range req.Heartbeats {
		heartbeats = append(heartbeats, syncing.HeartbeatPayload{
			ObservedAt:   heartbeat.ObservedAt,
			AgentVersion: heartbeat.AgentVersion,
			Fingerprint:  heartbeat.Fingerprint,
			SyncBatchID:  heartbeat.SyncBatchID,
			IsBackfilled: heartbeat.IsBackfilled,
		})
	}

	batch := syncing.Batch{
		ProtocolRevision:     req.ProtocolRevision,
		ProducerID:           req.ProducerID,
		BatchSequence:        req.BatchSequence,
		AllocatedThrough:     req.AllocatedThrough,
		RetiredThrough:       req.RetiredThrough,
		SessionID:            req.SessionID,
		LiveSignal:           req.LiveSignal,
		MonitoringInstanceID: req.MonitoringInstanceID,
		SyncToken:            req.SyncToken,
		Heartbeats:           heartbeats,
	}
	if observationBatch, ok := observationBatchFromSyncRequest(req); ok {
		batch.Observations = observationBatch
	}
	if len(req.IPQualityReports) > 0 {
		batch.IPQualityReports = ipQualityReportsFromRequest(req)
	}

	if len(req.CommandResults) > 0 {
		results := make([]syncing.CommandResult, 0, len(req.CommandResults))
		for _, cr := range req.CommandResults {
			results = append(results, syncing.CommandResult{
				ActionID:  cr.ActionID,
				CommandID: cr.CommandID,
				Stdout:    cr.Stdout,
				Stderr:    cr.Stderr,
				ExitCode:  cr.ExitCode,
			})
		}
		batch.CommandResults = results
	}

	return batch
}

func ipQualityReportsFromRequest(req agentapi.SyncRequest) []ipquality.ReportWrite {
	reports := make([]ipquality.ReportWrite, 0, len(req.IPQualityReports))
	for _, report := range req.IPQualityReports {
		metadata := agentapi.ParseCollectionMetadata(report.DiagnosticsJSON)
		write := ipquality.ReportWrite{
			MonitoringInstanceID: req.MonitoringInstanceID,
			ObservedAt:           report.ObservedAt,
			AgentVersion:         report.AgentVersion,
			Fingerprint:          report.Fingerprint,
			SyncBatchID:          report.SyncBatchID,
			IPAddress:            report.IPAddress,
			IPVersion:            report.IPVersion,
			Status:               report.Status,
			ASN:                  report.ASN,
			Organization:         report.Organization,
			Latitude:             report.Latitude,
			Longitude:            report.Longitude,
			UseRegionCode:        report.UseRegionCode,
			UseRegionName:        report.UseRegionName,
			RegisteredRegionCode: report.RegisteredRegionCode,
			RegisteredRegionName: report.RegisteredRegionName,
			RiskLevel:            report.RiskLevel,
			ErrorCode:            report.ErrorCode,
			ErrorSummary:         report.ErrorSummary,
			IsBackfilled:         report.IsBackfilled,
			RawJSON:              ipquality.SanitizeRawJSON(report.RawJSON),
			CoverageJSON:         coveragePayloadJSON(report.Coverage),
			DiagnosticsJSON:      ipquality.SanitizeCollectionDiagnostics(report.DiagnosticsJSON),
			CollectionMetadata:   metadata,
			ProviderResults:      make([]ipquality.ProviderResultWrite, 0, len(report.ProviderResults)),
			ServiceUnlocks:       make([]ipquality.ServiceUnlockWrite, 0, len(report.ServiceUnlocks)),
			Product:              cloneIPQualityProduct(report.Product),
		}
		for _, provider := range report.ProviderResults {
			write.ProviderResults = append(write.ProviderResults, ipquality.ProviderResultWrite{
				Provider:     provider.Provider,
				Status:       provider.Status,
				SourceType:   provider.SourceType,
				LatencyMS:    provider.LatencyMS,
				UsageType:    provider.UsageType,
				CompanyType:  provider.CompanyType,
				RiskLevel:    provider.RiskLevel,
				RiskScore:    provider.RiskScore,
				RegionCode:   provider.RegionCode,
				RegionName:   provider.RegionName,
				IsProxy:      provider.IsProxy,
				IsTor:        provider.IsTor,
				IsVPN:        provider.IsVPN,
				IsServer:     provider.IsServer,
				IsAbuser:     provider.IsAbuser,
				IsRobot:      provider.IsRobot,
				ErrorCode:    provider.ErrorCode,
				ErrorSummary: provider.ErrorSummary,
				ExtraJSON:    ipquality.SanitizeExtraJSON(provider.ExtraJSON),
				Details:      cloneIPQualityProviderDetails(provider.Details),
			})
		}
		for _, unlock := range report.ServiceUnlocks {
			write.ServiceUnlocks = append(write.ServiceUnlocks, ipquality.ServiceUnlockWrite{
				Service:      unlock.Service,
				Source:       unlock.Source,
				Status:       unlock.Status,
				ProbeStatus:  unlock.ProbeStatus,
				LatencyMS:    unlock.LatencyMS,
				Region:       unlock.Region,
				UnlockType:   unlock.UnlockType,
				ErrorCode:    unlock.ErrorCode,
				ErrorSummary: unlock.ErrorSummary,
				ExtraJSON:    ipquality.SanitizeExtraJSON(unlock.ExtraJSON),
				Checks:       cloneIPQualityServiceChecks(unlock.Checks),
			})
		}
		reports = append(reports, write)
	}
	return reports
}

func coveragePayloadJSON(coverage *agentapi.IPQualityCoveragePayload) json.RawMessage {
	if coverage == nil {
		return nil
	}
	payload, err := json.Marshal(coverage)
	if err != nil {
		return nil
	}
	return ipquality.SanitizeExtraJSON(payload)
}

func syncPlanToAPI(plan agentplan.SyncPlan) *agentapi.SyncPlan {
	assignments := make([]agentapi.ProbeAssignment, 0, len(plan.ProbeAssignments))
	for _, assignment := range plan.ProbeAssignments {
		assignments = append(assignments, agentapi.ProbeAssignment{
			TargetID:           assignment.TargetID,
			TargetHost:         assignment.TargetHost,
			TargetBasePort:     assignment.TargetBasePort,
			MaintenanceContext: assignment.MaintenanceContext,
			ProbeItemID:        assignment.ProbeItemID,
			ProbeKind:          assignment.ProbeKind,
			FrequencyTier:      assignment.FrequencyTier,
			TimeoutSeconds:     assignment.TimeoutSeconds,
			Config:             append([]byte(nil), assignment.Config...),
		})
	}

	apiPlan := &agentapi.SyncPlan{
		HostSampleFrequencyTier:      plan.HostSampleFrequencyTier,
		HostSampleMaintenanceContext: plan.HostSampleMaintenanceContext,
		ProbeAssignments:             assignments,
	}

	if plan.PendingAction != nil {
		apiPlan.PendingAction = &agentapi.PendingAction{
			CommandID: plan.PendingAction.CommandID,
			ActionID:  plan.PendingAction.ActionID,
		}
	}
	if plan.IPQualityPlan != nil {
		apiPlan.IPQualityPlan = ipQualityPlanToAPI(plan.IPQualityPlan)
	}

	return apiPlan
}

func ipQualityPlanToAPI(plan *agentplan.IPQualityPlan) *agentapi.IPQualityPlan {
	revision := plan.ProductRevision
	if revision == 0 {
		revision = agentapi.IPQualityProductRevision
	}
	var mailEnabled *bool
	if plan.MailEnabled != nil {
		value := *plan.MailEnabled
		mailEnabled = &value
	}
	return &agentapi.IPQualityPlan{
		Enabled:            plan.Enabled,
		FrequencySeconds:   plan.FrequencySeconds,
		TimeoutSeconds:     plan.TimeoutSeconds,
		Services:           append([]string(nil), plan.Services...),
		ProductRevision:    revision,
		MailEnabled:        mailEnabled,
		CollectRequestID:   plan.CollectRequestID,
		CollectionRevision: plan.CollectionRevision,
		CollectIPVersions:  append([]int(nil), plan.CollectIPVersions...),
	}
}

func cloneIPQualityProduct(product *agentapi.IPQualityAgentProduct) *agentapi.IPQualityAgentProduct {
	if product == nil {
		return nil
	}
	cloned := *product
	if product.PTRNames != nil {
		cloned.PTRNames = make([]string, len(product.PTRNames))
		copy(cloned.PTRNames, product.PTRNames)
	}
	if product.Mail != nil {
		cloned.Mail = make([]agentapi.IPQualityMailResult, len(product.Mail))
		for i, row := range product.Mail {
			cloned.Mail[i] = row
			cloned.Mail[i].MXPreference = cloneOptionalUint16(row.MXPreference)
			cloned.Mail[i].GreetingCode = cloneOptionalInt(row.GreetingCode)
			cloned.Mail[i].LatencyMS = cloneOptionalInt(row.LatencyMS)
		}
	}
	return &cloned
}

func cloneIPQualityProviderDetails(details *agentapi.IPQualityProviderDetails) *agentapi.IPQualityProviderDetails {
	if details == nil {
		return nil
	}
	cloned := *details
	cloned.Latitude = cloneOptionalFloat(details.Latitude)
	cloned.Longitude = cloneOptionalFloat(details.Longitude)
	cloned.IsMobile = cloneOptionalBool(details.IsMobile)
	cloned.IsAnycast = cloneOptionalBool(details.IsAnycast)
	cloned.IsBogon = cloneOptionalBool(details.IsBogon)
	if details.Scores != nil {
		cloned.Scores = make([]agentapi.IPQualityScore, len(details.Scores))
		for i, score := range details.Scores {
			cloned.Scores[i] = score
			cloned.Scores[i].Value = cloneOptionalFloat(score.Value)
			cloned.Scores[i].Min = cloneOptionalFloat(score.Min)
			cloned.Scores[i].Max = cloneOptionalFloat(score.Max)
		}
	}
	if details.FieldStates != nil {
		cloned.FieldStates = make(map[string]string, len(details.FieldStates))
		for key, value := range details.FieldStates {
			cloned.FieldStates[key] = value
		}
	}
	return &cloned
}

func cloneIPQualityServiceChecks(checks []agentapi.IPQualityServiceCheck) []agentapi.IPQualityServiceCheck {
	if checks == nil {
		return nil
	}
	cloned := make([]agentapi.IPQualityServiceCheck, len(checks))
	for i, check := range checks {
		cloned[i] = check
		cloned[i].HTTPStatus = cloneOptionalInt(check.HTTPStatus)
	}
	return cloned
}

func cloneOptionalInt(value *int) *int {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

func cloneOptionalUint16(value *uint16) *uint16 {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

func cloneOptionalFloat(value *float64) *float64 {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

func cloneOptionalBool(value *bool) *bool {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}
