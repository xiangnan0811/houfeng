package runtime

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	agentconfig "houfeng/agent/config"
	"houfeng/agent/containersample"
	"houfeng/agent/enroll"
	agentexec "houfeng/agent/exec"
	"houfeng/agent/hostsample"
	agentipquality "houfeng/agent/ipquality"
	"houfeng/agent/probe"
	"houfeng/agent/syncqueue"
	"houfeng/internal/contracts/agentapi"
	au "houfeng/internal/contracts/agentupgrade"
)

const (
	defaultInterval = 3 * time.Second
	// Allow small scheduling jitter without losing an entire sync interval.
	hostSampleScheduleTolerance    = 100 * time.Millisecond
	maxBacklogSyncAttemptsPerRound = 2
	replayProgressLogInterval      = time.Minute
	replayProgressLogMessage       = "sync queue replay progress"
)

var agentVersion = "dev"

var ErrMissingSyncToken = errors.New("enrollment bound response missing sync token")

var errRemoteSync = errors.New("remote sync failed")

var errStaleSyncAuthority = errors.New("stale sync queue authority")

var errCurrentSyncQueueEntryMissing = errors.New("current sync queue entry missing")

var errCurrentSyncQueueEntryAmbiguous = errors.New("current sync queue entry ambiguous")

var errSyncQueueReplayRetry = errors.New("sync queue replay retry pending")

type syncQueueAction string

type syncFailureKind string

type syncQueueEntryDisposition string

type syncRoundResult struct {
	ackedEntries     int
	remainingEntries int
	contacted        bool
}

const (
	syncQueueActionDiscard     syncQueueAction           = "discard"
	syncQueueActionTerminal    syncQueueAction           = "terminal"
	syncQueueActionRetry       syncQueueAction           = "retry"
	syncFailureKindRemote      syncFailureKind           = "remote"
	syncFailureKindTransport   syncFailureKind           = "transport"
	syncQueueEntryAcknowledged syncQueueEntryDisposition = "acknowledged"
	syncQueueEntryDiscarded    syncQueueEntryDisposition = "discarded"
)

type syncAuthority struct {
	monitoringInstanceID string
	syncToken            string
	fingerprint          string
}

type syncPolicyError struct {
	kind       syncFailureKind
	action     syncQueueAction
	statusCode int
	code       string
	cause      error
}

type remoteOperationError struct {
	operation  string
	kind       syncFailureKind
	statusCode int
	code       string
	cause      error
}

func (e *remoteOperationError) Error() string {
	message := fmt.Sprintf("remote operation failed operation=%s kind=%s", e.operation, e.kind)
	if e.statusCode > 0 {
		message += fmt.Sprintf(" status=%d", e.statusCode)
	}
	if e.code != "" {
		message += fmt.Sprintf(" code=%s", e.code)
	}
	return message
}

func (e *remoteOperationError) Unwrap() error {
	return e.cause
}

type syncQueueOperationError struct {
	operation string
	cause     error
}

func (e *syncQueueOperationError) Error() string {
	message := fmt.Sprintf("sync queue operation failed operation=%s", e.operation)
	if errors.Is(e.cause, syncqueue.ErrLegacyQueueNotDrained) {
		return message + ": restore previous agent and drain before upgrading"
	}
	return message
}

func (e *syncQueueOperationError) Unwrap() error {
	return e.cause
}

type runtimeOperationError struct {
	operation string
	cause     error
}

func (e *runtimeOperationError) Error() string {
	message := fmt.Sprintf("runtime operation failed operation=%s", e.operation)
	if stage, elapsed, status := enroll.FailureDetails(e.cause); stage != "" {
		message += fmt.Sprintf(" stage=%s elapsed_ms=%d status=%d", stage, elapsed.Milliseconds(), status)
	}
	return message
}

func (e *runtimeOperationError) Unwrap() error {
	return e.cause
}

func (e *syncPolicyError) Error() string {
	message := fmt.Sprintf("sync failure kind=%s action=%s", e.kind, e.action)
	if e.statusCode > 0 {
		message += fmt.Sprintf(" status=%d", e.statusCode)
	}
	if e.code != "" {
		message += fmt.Sprintf(" code=%s", e.code)
	}
	return message
}

func (e *syncPolicyError) Unwrap() error {
	return e.cause
}

func (e *syncPolicyError) Is(target error) bool {
	return e.action == syncQueueActionRetry && target == errRemoteSync
}

type EnrollmentNotBoundError struct {
	BindingStatus string
}

func (e *EnrollmentNotBoundError) Error() string {
	if e.BindingStatus == "" {
		return "enrollment binding_status is not bound"
	}
	switch e.BindingStatus {
	case agentapi.BindingStatusUnbound, agentapi.BindingStatusPendingConfirmation:
		return fmt.Sprintf("enrollment binding_status is %q, want %q", e.BindingStatus, agentapi.BindingStatusBound)
	default:
		return fmt.Sprintf("enrollment binding_status is unrecognized, want %q", agentapi.BindingStatusBound)
	}
}

type Client interface {
	Enroll(context.Context, agentapi.EnrollmentRequest) (*agentapi.EnrollmentResponse, error)
	CheckSyncProtocol(context.Context) error
	Sync(context.Context, agentapi.SyncRequest) (*agentapi.SyncResponse, error)
}

type TokenSource interface {
	Token(context.Context) (string, error)
}

type SyncCredentialStore interface {
	SyncCredentials(context.Context) (monitoringInstanceID string, syncToken string, ok bool, err error)
	SaveSyncCredentials(context.Context, string, string) error
}

type FingerprintSource interface {
	Fingerprint(context.Context) (string, error)
}

type HostSampleProvider interface {
	Collect(time.Time) (agentapi.HostSamplePayload, error)
}

type ProbeProvider interface {
	CollectDue(context.Context, *agentapi.SyncPlan, time.Time) ([]agentapi.ProbeObservationPayload, error)
}

type IPQualityProvider interface {
	MaybeStart(context.Context, *agentapi.IPQualityPlan, time.Time) error
	DrainReports() []agentapi.IPQualityReportPayload
}

type SyncQueue interface {
	OpenSession(context.Context, string) error
	Close() error
	ReplayState(context.Context) (syncqueue.ReplayState, error)
	ReserveLiveSequences(context.Context, int64) (int64, int64, error)
	Enqueue(context.Context, agentapi.SyncRequest) (string, error)
	List(context.Context) ([]syncqueue.Entry, error)
	Delete(context.Context, string) error
	DeleteMany(context.Context, []string) error
	MarkAttempt(context.Context, string) error
	Prune(context.Context) error
}

type Runtime struct {
	cfg                   agentconfig.AgentConfig
	client                Client
	logger                *slog.Logger
	tokenSource           TokenSource
	syncCredentialStore   SyncCredentialStore
	fingerprintSource     FingerprintSource
	hostSampleProvider    HostSampleProvider
	probeProvider         ProbeProvider
	ipQualityProvider     IPQualityProvider
	interval              time.Duration
	syncQueue             SyncQueue
	currentPlan           *agentapi.SyncPlan
	collectionStopped     bool
	lastHostSampleAt      time.Time
	lastHostIOWarning     time.Time
	pendingResults        []agentexec.Result
	pendingIPReports      []agentapi.IPQualityReportPayload
	now                   func() time.Time
	replayActive          bool
	lastReplayProgressAt  time.Time
	backlogRetryNotBefore time.Time
	nextLiveSequence      int64
	lastLiveSequence      int64
	upgrade               *upgradeCoordinator
	fatalDurabilityErr    error
	offlineSince          time.Time
	lastOfflineSample     time.Time
	lastOfflineCheckpoint time.Time
	lastRetryLog          time.Time
	nextRetry             time.Time
	retryFailures         int
	protocolValidated     bool
	offlineBuffer         *agentapi.SyncRequest
	offlineProducer       string
}

func New(cfg agentconfig.AgentConfig, logger *slog.Logger, tokenSource TokenSource, fingerprintSource FingerprintSource) *Runtime {
	queue := syncqueue.NewFileStore(cfg.BufferFile, syncqueue.Options{
		MaxEntries: cfg.BufferMaxEntries,
		MaxAge:     cfg.BufferMaxAge,
		MaxBytes:   cfg.BufferMaxBytes,
	})
	ipStateStore := agentipquality.NewFileStateStore(cfg.IPQualityStateFile)
	ipCollector := agentipquality.NewHTTPCollector(agentipquality.HTTPCollectorOptions{})
	ipProvider := agentipquality.NewManager(ipStateStore, ipCollector)
	r := NewWithRuntimeDeps(cfg, logger, enroll.NewClient(cfg.ServerURL), tokenSource, fingerprintSource, hostsample.NewWithNetworkInterface(cfg.NetworkInterface, logger), probe.New(), defaultInterval, queue, ipProvider)
	r.upgrade = &upgradeCoordinator{}
	return r
}

func NewWithDeps(cfg agentconfig.AgentConfig, logger *slog.Logger, client Client, tokenSource TokenSource, fingerprintSource FingerprintSource, interval time.Duration) *Runtime {
	queue := syncqueue.NewFileStore(cfg.BufferFile, syncqueue.Options{
		MaxEntries: cfg.BufferMaxEntries,
		MaxAge:     cfg.BufferMaxAge,
		MaxBytes:   cfg.BufferMaxBytes,
	})
	return NewWithRuntimeDeps(cfg, logger, client, tokenSource, fingerprintSource, hostsample.NewWithNetworkInterface(cfg.NetworkInterface, logger), probe.New(), interval, queue)
}

func NewWithRuntimeDeps(
	cfg agentconfig.AgentConfig,
	logger *slog.Logger,
	client Client,
	tokenSource TokenSource,
	fingerprintSource FingerprintSource,
	hostSampleProvider HostSampleProvider,
	probeProvider ProbeProvider,
	interval time.Duration,
	optionalDeps ...any,
) *Runtime {
	if logger == nil {
		logger = slog.Default()
	}
	if interval <= 0 {
		interval = defaultInterval
	}
	var queue SyncQueue
	var ipQualityProvider IPQualityProvider
	now := time.Now
	for _, dep := range optionalDeps {
		switch typed := dep.(type) {
		case nil:
			continue
		case SyncQueue:
			if queue == nil {
				queue = typed
			}
		case IPQualityProvider:
			ipQualityProvider = typed
		case func() time.Time:
			if typed != nil {
				now = typed
			}
		}
	}
	var syncCredentialStore SyncCredentialStore
	if store, ok := tokenSource.(SyncCredentialStore); ok {
		syncCredentialStore = store
	}

	return &Runtime{
		cfg:                 cfg,
		client:              client,
		logger:              logger,
		tokenSource:         tokenSource,
		syncCredentialStore: syncCredentialStore,
		fingerprintSource:   fingerprintSource,
		hostSampleProvider:  hostSampleProvider,
		probeProvider:       probeProvider,
		ipQualityProvider:   ipQualityProvider,
		interval:            interval,
		syncQueue:           queue,
		now:                 now,
	}
}

func (r *Runtime) Run(ctx context.Context) (runErr error) {
	if r.fatalDurabilityErr != nil {
		return r.fatalDurabilityErr
	}
	defer func() {
		if errors.Is(runErr, syncqueue.ErrAmbiguousDurability) {
			r.fatalDurabilityErr = runErr
		}
	}()
	if r.client == nil {
		return fmt.Errorf("runtime client is nil")
	}
	if r.tokenSource == nil {
		return fmt.Errorf("runtime token source is nil")
	}
	if r.fingerprintSource == nil {
		return fmt.Errorf("runtime fingerprint source is nil")
	}
	if r.syncQueue == nil {
		return errors.New("runtime sync queue is nil")
	}
	protocolErr := r.client.CheckSyncProtocol(ctx)
	if protocolErr != nil && (ctx.Err() != nil || !errors.Is(protocolErr, enroll.ErrProtocolUnavailable)) {
		if ctx.Err() != nil {
			return nil
		}
		return &runtimeOperationError{operation: "check_sync_protocol", cause: protocolErr}
	}
	r.protocolValidated = protocolErr == nil

	serverURL := serverURLForLog(r.cfg.ServerURL)
	r.logger.Info("agent runtime started", "server_url", serverURL)
	defer r.logger.Info("agent runtime stopped", "server_url", serverURL)

	fingerprint, err := r.fingerprintSource.Fingerprint(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return &runtimeOperationError{operation: "load_fingerprint", cause: err}
	}

	monitoringInstanceID, syncToken, ok, err := r.loadSyncCredentials(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return &runtimeOperationError{operation: "load_sync_credentials", cause: err}
	}
	if !ok {
		if protocolErr != nil {
			return &runtimeOperationError{operation: "check_sync_protocol", cause: protocolErr}
		}
		enrollment, err := r.enroll(ctx, fingerprint)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		monitoringInstanceID = enrollment.MonitoringInstanceID
		syncToken = enrollment.SyncToken
	}
	authority := syncAuthority{
		monitoringInstanceID: monitoringInstanceID,
		syncToken:            syncToken,
		fingerprint:          fingerprint,
	}
	if protocolErr != nil {
		if err := r.loadOfflineCheckpoint(authority); err != nil {
			return &runtimeOperationError{operation: "check_sync_protocol", cause: protocolErr}
		}
		r.recordProtocolFailure(r.now(), protocolErr)
	}
	openCtx := ctx
	if protocolErr != nil {
		openCtx = syncqueue.ExistingSessionOnly(ctx, r.offlineProducer)
	}
	if err := r.syncQueue.OpenSession(openCtx, strings.SplitN(syncToken, ".", 2)[0]); err != nil {
		if ctx.Err() != nil && !errors.Is(err, syncqueue.ErrAmbiguousDurability) {
			return nil
		}
		return &syncQueueOperationError{operation: "open_session", cause: err}
	}
	defer func() {
		if runErr == nil && r.offlineBuffer != nil {
			flush, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			runErr = r.checkpointOfflineBuffer(flush)
			cancel()
		}
		if err := r.syncQueue.Close(); err != nil {
			runErr = errors.Join(runErr, &syncQueueOperationError{operation: "close", cause: err})
		}
	}()
	// Every Run starts beyond the last durable reservation, even when the
	// previous process exited without consuming its entire block.
	r.nextLiveSequence, r.lastLiveSequence = 0, 0

	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			// Keep the monotonic reading for retry deadlines across wall-clock corrections.
			tick := r.now()
			observedAt := tick.UTC()
			if !r.offlineSince.IsZero() {
				if err := r.collectOffline(ctx, authority, observedAt); err != nil {
					return err
				}
				if tick.Before(r.nextRetry) {
					continue
				}
				if !r.protocolValidated {
					if err := r.client.CheckSyncProtocol(ctx); err != nil {
						if ctx.Err() != nil {
							return nil
						}
						if !errors.Is(err, enroll.ErrProtocolUnavailable) {
							return &runtimeOperationError{operation: "check_sync_protocol", cause: err}
						}
						r.recordProtocolFailure(tick, err)
						continue
					}
					r.protocolValidated = true
				}
				if err := r.checkpointOfflineBuffer(ctx); err != nil {
					return err
				}
			}
			// The queue binds every fact to its durably allocated producer/sequence.
			request := r.buildSyncRequest(ctx, monitoringInstanceID, syncToken, observedAt, fingerprint, "")

			if r.collectionStopped {
				if err := r.sendControl(ctx, request, fingerprint); err != nil {
					if errors.Is(err, syncqueue.ErrAmbiguousDurability) {
						return err
					}
					if ctx.Err() != nil {
						return nil
					}
					var policyErr *syncPolicyError
					if errors.As(err, &policyErr) && policyErr.action == syncQueueActionRetry {
						r.recordOfflineFailure(tick)
						r.logSyncQueueReplayRetry(syncRoundResult{}, policyErr)
						continue
					}
					return err
				}
				r.clearOfflineFailure()
				continue
			}

			round, err := r.enqueueAndFlush(ctx, request, authority)
			if err != nil {
				if errors.Is(err, syncqueue.ErrAmbiguousDurability) {
					return err
				}
				if ctx.Err() != nil {
					return nil
				}
				var policyErr *syncPolicyError
				if errors.As(err, &policyErr) && policyErr.action == syncQueueActionTerminal {
					return fmt.Errorf("sync queue terminal failure: %w", err)
				}
				if errors.Is(err, errRemoteSync) {
					if round.contacted {
						r.clearOfflineFailure()
					} else {
						r.recordOfflineFailure(tick)
					}
					r.logSyncQueueReplayRetry(round, policyErr)
					continue
				}
				return fmt.Errorf("sync queue operation failed: %w", err)
			}
			r.clearOfflineFailure()
			r.logSyncQueueReplayProgress(round)
		}
	}
}

func (r *Runtime) loadSyncCredentials(ctx context.Context) (string, string, bool, error) {
	if r.syncCredentialStore == nil {
		return "", "", false, nil
	}
	monitoringInstanceID, syncToken, ok, err := r.syncCredentialStore.SyncCredentials(ctx)
	if err != nil {
		return "", "", false, fmt.Errorf("load sync credentials: %w", err)
	}
	return monitoringInstanceID, syncToken, ok, nil
}

func (r *Runtime) enroll(ctx context.Context, fingerprint string) (*agentapi.EnrollmentResponse, error) {
	token, err := r.tokenSource.Token(ctx)
	if err != nil {
		return nil, &runtimeOperationError{operation: "load_enrollment_token", cause: err}
	}

	enrollment, err := r.client.Enroll(ctx, agentapi.EnrollmentRequest{
		Token:       token,
		Fingerprint: fingerprint,
	})
	if err != nil {
		return nil, fmt.Errorf("enroll agent: %w", classifyRemoteOperationFailure("enroll", err))
	}

	if enrollment.BindingStatus != agentapi.BindingStatusBound {
		return nil, fmt.Errorf("enroll agent: %w", &EnrollmentNotBoundError{BindingStatus: enrollment.BindingStatus})
	}
	if enrollment.SyncToken == "" {
		return nil, fmt.Errorf("enroll agent: %w", ErrMissingSyncToken)
	}
	if r.syncCredentialStore != nil {
		if err := r.syncCredentialStore.SaveSyncCredentials(ctx, enrollment.MonitoringInstanceID, enrollment.SyncToken); err != nil {
			return nil, &runtimeOperationError{operation: "persist_sync_credentials", cause: err}
		}
	}
	enrollmentStatus := "unrecognized"
	if enrollment.Status == "accepted" {
		enrollmentStatus = enrollment.Status
	}
	r.logger.Info("agent enrolled", "status", enrollmentStatus, "binding_status", enrollment.BindingStatus)
	return enrollment, nil
}

func (r *Runtime) buildSyncRequest(ctx context.Context, monitoringInstanceID, syncToken string, observedAt time.Time, fingerprint, syncBatchID string) agentapi.SyncRequest {
	request := agentapi.SyncRequest{
		SessionID:            strings.SplitN(syncToken, ".", 2)[0],
		MonitoringInstanceID: monitoringInstanceID,
		SyncToken:            syncToken,
		Heartbeats: []agentapi.MonitoringInstanceHeartbeat{{
			ObservedAt:   observedAt,
			AgentVersion: agentVersion,
			Fingerprint:  fingerprint,
			SyncBatchID:  syncBatchID,
		}},
	}
	if r.collectionStopped {
		request.Heartbeats = nil
		return request
	}

	if r.offlineSince.IsZero() {
		if sample := r.collectHostSample(observedAt, fingerprint, syncBatchID); sample != nil {
			request.HostSamples = append(request.HostSamples, *sample)
		}
		probeObservations, err := r.collectProbeObservations(ctx, observedAt, fingerprint, syncBatchID)
		if err != nil {
			r.logger.Error("collect probe observations failed", "error", err)
		} else {
			request.ProbeObservations = append(request.ProbeObservations, probeObservations...)
		}
		r.pendingIPReports = append(r.pendingIPReports, r.drainIPQualityReports(observedAt, fingerprint, syncBatchID)...)
		r.startIPQualityCollection(ctx, observedAt)
	}
	request.IPQualityReports = append(request.IPQualityReports, r.pendingIPReports...)

	// Flush any pending command results from executed actions.
	for _, pr := range r.pendingResults {
		request.CommandResults = append(request.CommandResults, agentapi.CommandResult{
			ActionID:  pr.ActionID,
			CommandID: pr.CommandID,
			Stdout:    pr.Stdout,
			Stderr:    pr.Stderr,
			ExitCode:  pr.ExitCode,
		})
	}
	return request
}

func (r *Runtime) enqueueAndFlush(ctx context.Context, request agentapi.SyncRequest, authority syncAuthority) (syncRoundResult, error) {
	currentEntryID, err := r.syncQueue.Enqueue(ctx, request)
	if err != nil {
		return syncRoundResult{}, &syncQueueOperationError{operation: "enqueue", cause: err}
	}
	r.acknowledgePendingPayloads(len(request.CommandResults), len(request.IPQualityReports))
	round, err := r.flushSyncQueue(ctx, currentEntryID, authority)
	if err != nil {
		if cache, ok := r.syncQueue.(interface{ PersistHostIO(context.Context, string) }); ok && !errors.Is(err, syncqueue.ErrAmbiguousDurability) {
			cache.PersistHostIO(ctx, currentEntryID)
		}
		return round, fmt.Errorf("flush sync queue: %w", err)
	}
	return round, nil
}

func (r *Runtime) acknowledgePendingPayloads(commandResults, ipQualityReports int) {
	if commandResults >= len(r.pendingResults) {
		r.pendingResults = nil
	} else if commandResults > 0 {
		r.pendingResults = r.pendingResults[commandResults:]
	}
	if ipQualityReports >= len(r.pendingIPReports) {
		r.pendingIPReports = nil
	} else if ipQualityReports > 0 {
		r.pendingIPReports = r.pendingIPReports[ipQualityReports:]
	}
}

func (r *Runtime) flushSyncQueue(ctx context.Context, currentEntryID string, authority syncAuthority) (syncRoundResult, error) {
	entries, err := r.syncQueue.List(ctx)
	if err != nil {
		return syncRoundResult{}, &syncQueueOperationError{operation: "list", cause: err}
	}
	entries, err = r.discardStaleSyncQueueEntries(ctx, entries, authority)
	if err != nil {
		return syncRoundResult{}, err
	}
	backlog := make([]syncqueue.Entry, 0, len(entries))
	var current *syncqueue.Entry
	for i := range entries {
		entry := entries[i]
		if entry.ID != currentEntryID {
			backlog = append(backlog, entry)
			continue
		}
		if current != nil {
			return syncRoundResult{}, &syncQueueOperationError{operation: "locate_current", cause: errCurrentSyncQueueEntryAmbiguous}
		}
		current = &entry
	}
	if current == nil {
		return syncRoundResult{}, &syncQueueOperationError{operation: "locate_current", cause: errCurrentSyncQueueEntryMissing}
	}
	round := syncRoundResult{remainingEntries: len(backlog)}

	var backlogRetryErr error
	for i := 0; i < len(backlog) && i < maxBacklogSyncAttemptsPerRound; i++ {
		if !r.backlogRetryNotBefore.IsZero() {
			if r.now().Before(r.backlogRetryNotBefore) {
				break
			}
			r.backlogRetryNotBefore = time.Time{}
		}
		disposition, err := r.flushSyncQueueEntry(ctx, backlog[i], false)
		if err != nil {
			var policyErr *syncPolicyError
			if errors.As(err, &policyErr) && policyErr.action == syncQueueActionRetry {
				backlogRetryErr = err
				break
			}
			return round, err
		}
		round.remainingEntries--
		if disposition == syncQueueEntryAcknowledged {
			round.ackedEntries++
		}
		if r.collectionStopped {
			return syncRoundResult{}, nil
		}
	}

	if _, err := r.flushSyncQueueEntry(ctx, *current, true); err != nil {
		round.remainingEntries++
		return round, err
	}
	round.contacted = true
	if backlogRetryErr != nil {
		return round, backlogRetryErr
	}
	return round, nil
}

func (r *Runtime) flushSyncQueueEntry(ctx context.Context, entry syncqueue.Entry, current bool) (syncQueueEntryDisposition, error) {
	response, err := r.syncRequest(ctx, entry, current)
	if err != nil {
		// Local durability/read/reservation errors are never network retries and
		// must not trigger a second mutation after an ambiguous commit.
		var remotePolicy *syncPolicyError
		if !errors.As(err, &remotePolicy) {
			return "", err
		}
		if markErr := r.syncQueue.MarkAttempt(ctx, entry.ID); markErr != nil {
			return "", &syncQueueOperationError{operation: "mark_attempt", cause: markErr}
		}
		var policyErr *syncPolicyError
		if !errors.As(err, &policyErr) {
			return "", err
		}
		switch policyErr.action {
		case syncQueueActionDiscard:
			if deleteErr := r.syncQueue.Delete(ctx, entry.ID); deleteErr != nil {
				return "", &syncQueueOperationError{operation: "delete_rejected", cause: deleteErr}
			}
			r.logSyncQueuePolicy("discard rejected sync queue entry", policyErr)
			return syncQueueEntryDiscarded, nil
		case syncQueueActionTerminal, syncQueueActionRetry:
			return "", policyErr
		default:
			return "", err
		}
	}
	if response.Disposition == agentapi.SyncDispositionDeferred {
		return "", &syncPolicyError{kind: syncFailureKindRemote, action: syncQueueActionRetry, cause: errSyncQueueReplayRetry}
	}
	if response.HostIOConfirmed != nil && !*response.HostIOConfirmed {
		now := r.now()
		if r.lastHostIOWarning.IsZero() || now.Sub(r.lastHostIOWarning) >= time.Minute {
			r.lastHostIOWarning = now
			r.logger.Warn("optional host I/O diagnostics unconfirmed", "disposition", response.Disposition)
		}
	}
	if err := r.syncQueue.Delete(ctx, entry.ID); err != nil {
		return "", &syncQueueOperationError{operation: "delete_acknowledged", cause: err}
	}
	authority := syncAuthority{monitoringInstanceID: entry.Request.MonitoringInstanceID, syncToken: entry.Request.SyncToken, fingerprint: entry.Request.Heartbeats[0].Fingerprint}
	if response.Disposition == agentapi.SyncDispositionExactDuplicate && !response.StopCollection {
		// A duplicate carries no policy. A process that restarted while online
		// may not have loaded the last authenticated offline checkpoint yet.
		if r.currentPlan == nil && !r.collectionStopped {
			_ = r.loadOfflineCheckpoint(authority)
		}
		return syncQueueEntryAcknowledged, nil
	}
	if err := r.saveOfflineResponse(ctx, authority, response); err != nil {
		return "", &runtimeOperationError{operation: "persist_collection_plan", cause: err}
	}
	r.applySyncPlan(ctx, response)
	if response != nil && response.StopCollection {
		entries, err := r.syncQueue.List(ctx)
		if err != nil {
			return "", err
		}
		ids := make([]string, 0, len(entries))
		for _, queued := range entries {
			ids = append(ids, queued.ID)
		}
		if err := r.syncQueue.DeleteMany(ctx, ids); err != nil {
			return "", err
		}
	}
	if current {
		r.scheduleUpgrade(ctx, response)
	}
	return syncQueueEntryAcknowledged, nil
}

func (r *Runtime) discardStaleSyncQueueEntries(ctx context.Context, entries []syncqueue.Entry, authority syncAuthority) ([]syncqueue.Entry, error) {
	staleIDs := make([]string, 0)
	retained := make([]syncqueue.Entry, 0, len(entries))
	retainedIDs := make(map[string]struct{})
	reasonCounts := make(map[string]int)
	for _, entry := range entries {
		if _, stale := syncQueueAuthorityMismatch(entry.Request, authority); !stale {
			retained = append(retained, entry)
			retainedIDs[entry.ID] = struct{}{}
		}
	}
	for _, entry := range entries {
		reason, stale := syncQueueAuthorityMismatch(entry.Request, authority)
		if !stale {
			continue
		}
		if _, collidesWithRetained := retainedIDs[entry.ID]; collidesWithRetained {
			continue
		}
		staleIDs = append(staleIDs, entry.ID)
		reasonCounts[reason]++
	}
	if len(staleIDs) == 0 {
		return retained, nil
	}
	if err := r.syncQueue.DeleteMany(ctx, staleIDs); err != nil {
		return nil, &syncQueueOperationError{operation: "delete_stale", cause: err}
	}

	reasons := make([]string, 0, len(reasonCounts))
	for reason := range reasonCounts {
		reasons = append(reasons, reason)
	}
	sort.Strings(reasons)
	for _, reason := range reasons {
		r.logger.Error(
			"discard stale sync queue entries",
			"error", errStaleSyncAuthority,
			"action", syncQueueActionDiscard,
			"reason", reason,
			"discarded", reasonCounts[reason],
		)
	}
	return retained, nil
}

func (r *Runtime) syncRequest(ctx context.Context, entry syncqueue.Entry, current bool) (*agentapi.SyncResponse, error) {
	request := entry.Request
	if !current {
		request = syncqueue.WithBackfilledFacts(entry.Request, true)
	} else if err := r.attachLiveSignal(ctx, &request, request.Heartbeats[0].Fingerprint); err != nil {
		return nil, err
	}
	return r.transmitSyncRequest(ctx, request)
}

func (r *Runtime) transmitSyncRequest(ctx context.Context, request agentapi.SyncRequest) (*agentapi.SyncResponse, error) {
	if err := r.refreshReplayState(ctx, &request); err != nil {
		return nil, err
	}
	if r.upgrade != nil && request.LiveSignal != nil {
		challenge := au.LiveChallenge(request.SessionID, request.ProducerID, request.LiveSignal.Sequence)
		request.UpgradeReport = r.upgrade.reportFor(challenge)
	}
	response, err := r.client.Sync(ctx, request)
	if err != nil {
		var remoteErr *enroll.RemoteError
		if errors.As(err, &remoteErr) && remoteErr != nil &&
			(remoteErr.StatusCode == http.StatusTooManyRequests || remoteErr.StatusCode == http.StatusServiceUnavailable) {
			wait := remoteErr.RetryAfter
			if wait < time.Second || wait > time.Minute {
				wait = 5 * time.Second
			}
			notBefore := r.now().Add(wait)
			if notBefore.After(r.backlogRetryNotBefore) {
				r.backlogRetryNotBefore = notBefore
			}
		}
		return nil, classifySyncFailure(err)
	}
	if err := validateSyncAcknowledgement(request, response); err != nil {
		return nil, &syncPolicyError{kind: syncFailureKindRemote, action: syncQueueActionTerminal, cause: err}
	}
	return response, nil
}

func (r *Runtime) scheduleUpgrade(ctx context.Context, response *agentapi.SyncResponse) {
	if r.upgrade == nil {
		return
	}
	challenge := ""
	if r.nextLiveSequence != 0 {
		challenge = au.LiveChallenge(response.SessionID, response.ProducerID, r.nextLiveSequence)
	}
	r.upgrade.schedule(ctx, challenge, response.Upgrade)
}

func (r *Runtime) logSyncQueuePolicy(message string, policyErr *syncPolicyError) {
	attributes := []any{
		"error", policyErr,
		"kind", policyErr.kind,
		"action", policyErr.action,
	}
	if policyErr.statusCode > 0 {
		attributes = append(attributes, "status", policyErr.statusCode)
	}
	if policyErr.code != "" {
		attributes = append(attributes, "code", policyErr.code)
	}
	r.logger.Error(message, attributes...)
}

func (r *Runtime) logSyncQueueReplayProgress(round syncRoundResult) {
	if round.ackedEntries == 0 {
		if round.remainingEntries > 0 {
			r.replayActive = true
			return
		}
		r.replayActive = false
		r.lastReplayProgressAt = time.Time{}
		return
	}
	if round.remainingEntries > 0 {
		enteringReplay := !r.replayActive
		r.replayActive = true
		now := r.now()
		if !enteringReplay && !r.lastReplayProgressAt.IsZero() && now.Before(r.lastReplayProgressAt.Add(replayProgressLogInterval)) {
			return
		}
		r.lastReplayProgressAt = now
		r.logger.Info(
			replayProgressLogMessage,
			"state", "catching_up",
			"acked_entries", round.ackedEntries,
			"remaining_entries", round.remainingEntries,
		)
		return
	}
	r.replayActive = false
	r.lastReplayProgressAt = time.Time{}
	r.logger.Info(
		replayProgressLogMessage,
		"state", "caught_up",
		"acked_entries", round.ackedEntries,
		"remaining_entries", 0,
	)
}

func (r *Runtime) recordProtocolFailure(tick time.Time, err error) {
	r.recordOfflineFailure(tick)
	if deadline := enroll.ProtocolRetryNotBefore(err); deadline.After(r.nextRetry) {
		r.nextRetry = deadline
	}
	r.logProtocolRetry(err)
}

func (r *Runtime) logProtocolRetry(err error) {
	policy := classifySyncFailure(err)
	if _, _, status := enroll.FailureDetails(err); status >= 400 {
		policy.kind = syncFailureKindRemote
	}
	r.logRetry("check_sync_protocol", nil, policy)
}

func (r *Runtime) logSyncQueueReplayRetry(round syncRoundResult, policyErr *syncPolicyError) {
	r.logRetry("sync", &round, policyErr)
}

func (r *Runtime) logRetry(operation string, round *syncRoundResult, policyErr *syncPolicyError) {
	now := r.now()
	if !r.lastRetryLog.IsZero() && now.Before(r.lastRetryLog.Add(time.Minute)) {
		return
	}
	r.lastRetryLog = now
	if round != nil && round.remainingEntries > 0 {
		r.replayActive = true
	}
	attributes := []any{
		"error", errSyncQueueReplayRetry,
		"state", "retrying",
		"kind", policyErr.kind,
		"action", policyErr.action,
		"operation", operation,
	}
	stage, elapsed, status := enroll.FailureDetails(policyErr)
	if stage != "" {
		attributes = append(attributes, "stage", stage, "elapsed_ms", elapsed.Milliseconds())
	}
	if policyErr.statusCode > 0 {
		status = policyErr.statusCode
	}
	if status > 0 {
		attributes = append(attributes, "status", status)
	}
	if policyErr.code != "" {
		attributes = append(attributes, "code", policyErr.code)
	}
	if !r.nextRetry.IsZero() {
		attributes = append(attributes, "retry_not_before", r.nextRetry)
	} else if r.backlogRetryNotBefore.After(now) {
		attributes = append(attributes, "backlog_retry_not_before", r.backlogRetryNotBefore)
	}
	if round != nil {
		attributes = append(attributes, "acked_entries", round.ackedEntries, "remaining_entries", round.remainingEntries)
	}
	r.logger.Error(replayProgressLogMessage, attributes...)
}

func classifyRemoteOperationFailure(operation string, err error) *remoteOperationError {
	operationErr := &remoteOperationError{
		operation: operation,
		kind:      syncFailureKindTransport,
		cause:     err,
	}
	var remoteErr *enroll.RemoteError
	if !errors.As(err, &remoteErr) || remoteErr == nil {
		return operationErr
	}
	operationErr.kind = syncFailureKindRemote
	operationErr.statusCode = remoteErr.StatusCode
	operationErr.code = allowlistedAgentErrorCode(remoteErr.Code)
	return operationErr
}

func serverURLForLog(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "invalid"
	}
	return parsed.Scheme + "://" + parsed.Host
}

func classifySyncFailure(err error) *syncPolicyError {
	policyErr := &syncPolicyError{
		kind:   syncFailureKindTransport,
		action: syncQueueActionRetry,
		cause:  err,
	}
	var remoteErr *enroll.RemoteError
	if !errors.As(err, &remoteErr) || remoteErr == nil {
		return policyErr
	}

	policyErr.kind = syncFailureKindRemote
	policyErr.statusCode = remoteErr.StatusCode
	policyErr.code = allowlistedAgentErrorCode(remoteErr.Code)
	if remoteErr.StatusCode == 429 || remoteErr.StatusCode >= 500 {
		return policyErr
	}
	if remoteErr.StatusCode == http.StatusBadRequest &&
		(remoteErr.Code == agentapi.ErrorCodeInvalidJSON || remoteErr.Code == agentapi.ErrorCodeInvalidRequest) {
		policyErr.action = syncQueueActionDiscard
		return policyErr
	}
	if remoteErr.StatusCode >= 400 && remoteErr.StatusCode < 500 {
		policyErr.action = syncQueueActionTerminal
	}
	return policyErr
}

func allowlistedAgentErrorCode(code string) string {
	switch code {
	case agentapi.ErrorCodeInvalidRequest,
		agentapi.ErrorCodeInvalidJSON,
		agentapi.ErrorCodeInvalidEnrollmentToken,
		agentapi.ErrorCodeInvalidSyncToken,
		agentapi.ErrorCodeBindingNotAccepted,
		agentapi.ErrorCodeMethodNotAllowed,
		agentapi.ErrorCodeMonitoringInstanceNotFound,
		agentapi.ErrorCodeInternalError,
		agentapi.ErrorCodeSyncProtocolRequired,
		agentapi.ErrorCodeSyncProducerMismatch,
		agentapi.ErrorCodeSyncBatchRetired,
		agentapi.ErrorCodeSyncBatchIdentityConflict:
		return code
	default:
		return ""
	}
}

func syncQueueAuthorityMismatch(request agentapi.SyncRequest, authority syncAuthority) (string, bool) {
	if request.MonitoringInstanceID != authority.monitoringInstanceID {
		return "monitoring_instance_mismatch", true
	}
	if request.SyncToken != authority.syncToken {
		return "sync_token_mismatch", true
	}
	if len(request.Heartbeats) == 0 {
		return "missing_heartbeat", true
	}
	for _, heartbeat := range request.Heartbeats {
		if heartbeat.SyncBatchID == "" {
			return "missing_heartbeat_batch_id", true
		}
		if heartbeat.Fingerprint != authority.fingerprint {
			return "heartbeat_fingerprint_mismatch", true
		}
	}
	for _, sample := range request.HostSamples {
		if sample.Fingerprint != authority.fingerprint {
			return "host_sample_fingerprint_mismatch", true
		}
	}
	for _, observation := range request.ProbeObservations {
		if observation.Fingerprint != authority.fingerprint {
			return "probe_fingerprint_mismatch", true
		}
	}
	for _, report := range request.IPQualityReports {
		if report.Fingerprint != authority.fingerprint {
			return "ip_quality_fingerprint_mismatch", true
		}
	}
	return "", false
}

func (r *Runtime) applySyncPlan(ctx context.Context, response *agentapi.SyncResponse) {
	if response != nil && response.StopCollection {
		r.collectionStopped = true
		r.currentPlan = nil
		r.pendingResults = nil
		r.pendingIPReports = nil
		if stopper, ok := r.ipQualityProvider.(interface{ Stop() }); ok {
			stopper.Stop()
		}
		if r.ipQualityProvider != nil {
			r.ipQualityProvider.DrainReports()
		}
		return
	}
	r.collectionStopped = false
	if response != nil && response.Plan != nil {
		r.currentPlan = cloneSyncPlan(response.Plan)

		// Execute any pending action from the center.
		if response.Plan.PendingAction != nil {
			action := response.Plan.PendingAction
			bin, args, ok := agentexec.Lookup(action.CommandID)
			if ok {
				result := agentexec.Run(ctx, bin, args)
				result.ActionID = action.ActionID
				result.CommandID = action.CommandID
				r.pendingResults = append(r.pendingResults, result)
			}
			// Unknown command ID is silently ignored — the center
			// should not send IDs the agent doesn't know, but we
			// never block the sync loop on it.
		}
	} else {
		r.currentPlan = nil
	}
}

func (r *Runtime) attachLiveSignal(ctx context.Context, request *agentapi.SyncRequest, fingerprint string) error {
	if fingerprint == "" {
		return errors.New("live signal requires local identity")
	}
	if r.nextLiveSequence == 0 {
		first, last, err := r.syncQueue.ReserveLiveSequences(ctx, agentapi.LiveSequenceReservation)
		if err != nil {
			return &syncQueueOperationError{operation: "reserve_live_sequences", cause: err}
		}
		r.nextLiveSequence, r.lastLiveSequence = first, last
	}
	sequence := r.nextLiveSequence
	if sequence == r.lastLiveSequence {
		r.nextLiveSequence = 0
	} else {
		r.nextLiveSequence++
	}
	request.LiveSignal = &agentapi.LiveSignal{Sequence: sequence, Fingerprint: fingerprint}
	return nil
}

func (r *Runtime) refreshReplayState(ctx context.Context, request *agentapi.SyncRequest) error {
	state, err := r.syncQueue.ReplayState(ctx)
	if err != nil {
		return &syncQueueOperationError{operation: "replay_state", cause: err}
	}
	if request.SessionID != state.SessionID || (request.BatchSequence > 0 && request.ProducerID != state.ProducerID) {
		return errors.New("sync request does not match durable replay authority")
	}
	request.ProtocolRevision = agentapi.SyncProtocolRevision
	request.ProducerID = state.ProducerID
	request.AllocatedThrough = state.AllocatedThrough
	request.RetiredThrough = state.RetiredThrough
	return nil
}

func validateSyncAcknowledgement(request agentapi.SyncRequest, response *agentapi.SyncResponse) error {
	if response == nil || response.SessionID != request.SessionID || response.ProducerID != request.ProducerID ||
		response.BatchSequence != request.BatchSequence {
		return errors.New("sync acknowledgement authority or sequence mismatch")
	}
	digest, err := agentapi.CanonicalSyncBatchDigest(request)
	if err != nil {
		return err
	}
	if response.BatchDigest != hex.EncodeToString(digest[:]) {
		return errors.New("sync acknowledgement digest mismatch")
	}
	switch response.Disposition {
	case agentapi.SyncDispositionRecorded, agentapi.SyncDispositionExactDuplicate, agentapi.SyncDispositionSuppressed, agentapi.SyncDispositionDeferred:
		return nil
	default:
		return errors.New("sync acknowledgement disposition invalid")
	}
}

func (r *Runtime) sendControl(ctx context.Context, request agentapi.SyncRequest, fingerprint string) error {
	if err := r.attachLiveSignal(ctx, &request, fingerprint); err != nil {
		return err
	}
	response, err := r.transmitSyncRequest(ctx, request)
	if err != nil {
		return err
	}
	if response.Disposition != agentapi.SyncDispositionSuppressed {
		return errors.New("minimal sync control was not suppressed")
	}
	authority := syncAuthority{monitoringInstanceID: request.MonitoringInstanceID, syncToken: request.SyncToken, fingerprint: fingerprint}
	if err := r.saveOfflineResponse(ctx, authority, response); err != nil {
		return &runtimeOperationError{operation: "persist_collection_plan", cause: err}
	}
	r.scheduleUpgrade(ctx, response)
	r.applySyncPlan(ctx, response)
	return nil
}

func (r *Runtime) collectHostSample(observedAt time.Time, fingerprint, syncBatchID string) *agentapi.HostSamplePayload {
	if r.hostSampleProvider == nil || r.currentPlan == nil {
		return nil
	}
	if !hostSampleDue(r.currentPlan.HostSampleFrequencyTier, r.lastHostSampleAt, observedAt) {
		return nil
	}

	sample, err := r.hostSampleProvider.Collect(observedAt)
	if err != nil {
		r.logger.Error("collect host sample failed", "error", err)
		return nil
	}
	if provider, ok := r.hostSampleProvider.(interface {
		LastIODiagnostics() hostsample.IODiagnostics
	}); ok {
		if d := provider.LastIODiagnostics(); d != (hostsample.IODiagnostics{}) {
			sample.HostIO = new(agentapi.HostIODiagnostics(d))
		}
	}
	sample.ObservedAt = observedAt
	sample.AgentVersion = agentVersion + agentapi.HostNetworkUplinkVersionSuffix
	sample.Fingerprint = fingerprint
	sample.SyncBatchID = syncBatchID
	sample.MaintenanceContext = r.currentPlan.HostSampleMaintenanceContext
	interval, _ := frequencyTierDuration(r.currentPlan.HostSampleFrequencyTier)
	if r.lastHostSampleAt.IsZero() {
		r.lastHostSampleAt = observedAt
	} else {
		steps := observedAt.Add(hostSampleScheduleTolerance).Sub(r.lastHostSampleAt) / interval
		r.lastHostSampleAt = r.lastHostSampleAt.Add(steps * interval)
	}

	// Attach Docker container info if available. Failure is silent
	// — container collection is best-effort and must not block host
	// sample delivery.
	if r.offlineSince.IsZero() {
		if containers, ccErr := containersample.Collect(context.Background()); ccErr == nil && len(containers) > 0 {
			sample.Containers = containers
		}
	}

	return &sample
}

func (r *Runtime) collectProbeObservations(ctx context.Context, observedAt time.Time, fingerprint, syncBatchID string) ([]agentapi.ProbeObservationPayload, error) {
	if r.probeProvider == nil || r.currentPlan == nil || len(r.currentPlan.ProbeAssignments) == 0 {
		return nil, nil
	}
	observations, err := r.probeProvider.CollectDue(ctx, r.currentPlan, observedAt)
	if err != nil {
		return nil, err
	}
	for i := range observations {
		observations[i].ObservedAt = observedAt
		observations[i].AgentVersion = agentVersion
		observations[i].Fingerprint = fingerprint
		observations[i].SyncBatchID = syncBatchID
	}
	return observations, nil
}

func (r *Runtime) drainIPQualityReports(observedAt time.Time, fingerprint, syncBatchID string) []agentapi.IPQualityReportPayload {
	if r.ipQualityProvider == nil {
		return nil
	}
	reports := r.ipQualityProvider.DrainReports()
	for i := range reports {
		if reports[i].ObservedAt.IsZero() {
			reports[i].ObservedAt = observedAt
		}
		if reports[i].AgentVersion == "" {
			reports[i].AgentVersion = agentVersion
		}
		if reports[i].Fingerprint == "" {
			reports[i].Fingerprint = fingerprint
		}
		if reports[i].SyncBatchID == "" {
			reports[i].SyncBatchID = syncBatchID
		}
	}
	return reports
}

func (r *Runtime) startIPQualityCollection(ctx context.Context, observedAt time.Time) {
	if r.ipQualityProvider == nil || r.currentPlan == nil || r.currentPlan.IPQualityPlan == nil || !r.currentPlan.IPQualityPlan.Enabled {
		return
	}
	if err := r.ipQualityProvider.MaybeStart(ctx, r.currentPlan.IPQualityPlan, observedAt); err != nil {
		r.logger.Error("start ip quality collection failed", "error", err)
	}
}

func hostSampleDue(frequencyTier string, lastAt, observedAt time.Time) bool {
	duration, ok := frequencyTierDuration(frequencyTier)
	if !ok {
		return false
	}
	if lastAt.IsZero() {
		return true
	}
	return !observedAt.Add(hostSampleScheduleTolerance).Before(lastAt.Add(duration))
}

func frequencyTierDuration(tier string) (time.Duration, bool) {
	switch tier {
	case agentapi.FrequencyTier5s:
		return 3 * time.Second, true
	case agentapi.FrequencyTier1m:
		return time.Minute, true
	case agentapi.FrequencyTier5m:
		return 5 * time.Minute, true
	case agentapi.FrequencyTier15m:
		return 15 * time.Minute, true
	case agentapi.FrequencyTier6h:
		return 6 * time.Hour, true
	default:
		return 0, false
	}
}

func cloneSyncPlan(plan *agentapi.SyncPlan) *agentapi.SyncPlan {
	if plan == nil {
		return nil
	}
	cloned := &agentapi.SyncPlan{
		HostSampleFrequencyTier:      plan.HostSampleFrequencyTier,
		HostSampleMaintenanceContext: plan.HostSampleMaintenanceContext,
		ProbeAssignments:             make([]agentapi.ProbeAssignment, 0, len(plan.ProbeAssignments)),
	}
	if plan.PendingAction != nil {
		cloned.PendingAction = &agentapi.PendingAction{
			CommandID: plan.PendingAction.CommandID,
			ActionID:  plan.PendingAction.ActionID,
		}
	}
	if plan.IPQualityPlan != nil {
		var mailEnabled *bool
		if plan.IPQualityPlan.MailEnabled != nil {
			value := *plan.IPQualityPlan.MailEnabled
			mailEnabled = &value
		}
		cloned.IPQualityPlan = &agentapi.IPQualityPlan{
			Enabled:            plan.IPQualityPlan.Enabled,
			FrequencySeconds:   plan.IPQualityPlan.FrequencySeconds,
			TimeoutSeconds:     plan.IPQualityPlan.TimeoutSeconds,
			Services:           append([]string(nil), plan.IPQualityPlan.Services...),
			CollectRequestID:   plan.IPQualityPlan.CollectRequestID,
			CollectionRevision: plan.IPQualityPlan.CollectionRevision,
			CollectIPVersions:  append([]int(nil), plan.IPQualityPlan.CollectIPVersions...),
			ProductRevision:    plan.IPQualityPlan.ProductRevision,
			MailEnabled:        mailEnabled,
		}
	}
	for _, assignment := range plan.ProbeAssignments {
		var basePort *int
		if assignment.TargetBasePort != nil {
			value := *assignment.TargetBasePort
			basePort = &value
		}
		cloned.ProbeAssignments = append(cloned.ProbeAssignments, agentapi.ProbeAssignment{
			TargetID:           assignment.TargetID,
			TargetHost:         assignment.TargetHost,
			TargetBasePort:     basePort,
			MaintenanceContext: assignment.MaintenanceContext,
			ProbeItemID:        assignment.ProbeItemID,
			ProbeKind:          assignment.ProbeKind,
			FrequencyTier:      assignment.FrequencyTier,
			TimeoutSeconds:     assignment.TimeoutSeconds,
			Config:             append([]byte(nil), assignment.Config...),
		})
	}
	return cloned
}
