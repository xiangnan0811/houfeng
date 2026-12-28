package runtime

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	agentconfig "houfeng/agent/config"
	"houfeng/agent/enroll"
	agentexec "houfeng/agent/exec"
	"houfeng/agent/syncqueue"
	"houfeng/internal/contracts/agentapi"
)

type offlineReports struct {
	reports []agentapi.IPQualityReportPayload
}

func (p *offlineReports) MaybeStart(context.Context, *agentapi.IPQualityPlan, time.Time) error {
	return errors.New("unexpected offline collection")
}
func (p *offlineReports) DrainReports() []agentapi.IPQualityReportPayload {
	reports := p.reports
	p.reports = nil
	return reports
}

type offlineHost struct{ calls int }

func (h *offlineHost) Collect(time.Time) (agentapi.HostSamplePayload, error) {
	h.calls++
	return agentapi.HostSamplePayload{}, nil
}

func TestOfflineMultiDayCollectionIsBoundedAndCoalesced(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "queue.json")
	queue := syncqueue.NewFileStore(path, syncqueue.Options{SkipFsync: true})
	if err := queue.OpenSession(ctx, "session-current"); err != nil {
		t.Fatal(err)
	}
	defer queue.Close()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	clock := base
	queue.SetNowForTest(func() time.Time { return clock })
	host := &offlineHost{}
	r := &Runtime{syncQueue: queue, hostSampleProvider: host, currentPlan: &agentapi.SyncPlan{HostSampleFrequencyTier: agentapi.FrequencyTier5s}, offlineSince: base, lastOfflineCheckpoint: base}
	authority := syncAuthority{monitoringInstanceID: "instance-current", syncToken: "session-current.secret", fingerprint: "fp-current"}
	for elapsed := time.Duration(0); elapsed <= 4*24*time.Hour; elapsed += 30 * time.Second {
		clock = base.Add(elapsed)
		if err := r.collectOffline(ctx, authority, clock); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.checkpointOfflineBuffer(ctx); err != nil {
		t.Fatal(err)
	}
	entries, err := queue.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if host.calls < 1100 || host.calls > 1250 {
		t.Fatalf("host samples=%d", host.calls)
	}
	t.Logf("four-day outage: samples=%d retained batches=%d", host.calls, len(entries))
	if len(entries) > 90 || len(entries) < 85 {
		t.Fatalf("durable checkpoints=%d", len(entries))
	}
	for _, entry := range entries {
		if len(entry.Request.Heartbeats) > 10 {
			t.Fatal("unbounded checkpoint")
		}
		if len(entry.Request.ProbeObservations) != 0 || len(entry.Request.IPQualityReports) != 0 {
			t.Fatal("expensive offline collection")
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > 8*1024*1024 {
		t.Fatalf("queue bytes=%d", info.Size())
	}
	for i := 1; i < 20; i++ {
		delay := offlineRetryDelay(i)
		if delay <= 0 || delay > 5*time.Minute {
			t.Fatalf("retry delay=%s", delay)
		}
	}
}

func TestOfflinePendingPayloadsAreCheckpointedPromptly(t *testing.T) {
	ctx := context.Background()
	queue := syncqueue.NewFileStore(filepath.Join(t.TempDir(), "queue.json"), syncqueue.Options{SkipFsync: true})
	if err := queue.OpenSession(ctx, "session-current"); err != nil {
		t.Fatal(err)
	}
	defer queue.Close()
	now := time.Now()
	authority := syncAuthority{monitoringInstanceID: "instance-current", syncToken: "session-current.secret", fingerprint: "fp-current"}
	r := &Runtime{syncQueue: queue, offlineSince: now, lastOfflineSample: now, lastOfflineCheckpoint: now,
		ipQualityProvider: &offlineReports{reports: []agentapi.IPQualityReportPayload{{}}},
		pendingResults:    []agentexec.Result{{ActionID: "action", CommandID: "uptime"}}}
	if err := r.collectOffline(ctx, authority, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	entries, err := queue.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || len(entries[0].Request.CommandResults) != 1 || len(entries[0].Request.IPQualityReports) != 1 {
		t.Fatal("completed payloads were not durably checkpointed")
	}
	if len(r.pendingResults) != 0 || len(r.pendingIPReports) != 0 {
		t.Fatal("durably queued payloads remain pending")
	}
}

func TestOfflineCheckpointBindsIdentityAndExcludesActions(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "queue.json")
	queue := syncqueue.NewFileStore(path, syncqueue.Options{SkipFsync: true})
	if err := queue.OpenSession(ctx, "session-current"); err != nil {
		t.Fatal(err)
	}
	authority := syncAuthority{monitoringInstanceID: "instance-current", syncToken: "session-current.secret", fingerprint: "fp-current"}
	r := &Runtime{cfg: agentconfig.AgentConfig{ServerURL: "http://center", BufferFile: path}, syncQueue: queue, currentPlan: &agentapi.SyncPlan{HostSampleFrequencyTier: agentapi.FrequencyTier1m, ProbeAssignments: []agentapi.ProbeAssignment{{TargetHost: "private-target"}}, PendingAction: &agentapi.PendingAction{ActionID: "action"}, IPQualityPlan: &agentapi.IPQualityPlan{Enabled: true, CollectRequestID: "request"}}}
	if err := r.saveOfflineCheckpoint(ctx, authority); err != nil {
		t.Fatal(err)
	}
	if err := queue.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	checkpoint, err := os.ReadFile(path + ".plan")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(checkpoint, []byte(authority.syncToken)) {
		t.Fatal("checkpoint contains token")
	}
	restarted := &Runtime{cfg: r.cfg}
	if err := restarted.loadOfflineCheckpoint(authority); err != nil {
		t.Fatal(err)
	}
	if restarted.currentPlan == nil || restarted.currentPlan.PendingAction != nil || restarted.currentPlan.IPQualityPlan != nil || len(restarted.currentPlan.ProbeAssignments) != 0 {
		t.Fatal("checkpoint retained transient work")
	}
	for _, mismatch := range []syncAuthority{{monitoringInstanceID: "other", syncToken: authority.syncToken, fingerprint: authority.fingerprint}, {monitoringInstanceID: authority.monitoringInstanceID, syncToken: "session-current.other", fingerprint: authority.fingerprint}, {monitoringInstanceID: authority.monitoringInstanceID, syncToken: authority.syncToken, fingerprint: "other"}} {
		if err := restarted.loadOfflineCheckpoint(mismatch); err == nil {
			t.Fatal("accepted mismatched identity")
		}
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("identity check modified queue")
	}
}

func TestOfflineRestartResumesAfterValidationAndKeepsAuthenticationTerminal(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "queue.json")
	queue := syncqueue.NewFileStore(path, syncqueue.Options{SkipFsync: true})
	if err := queue.OpenSession(ctx, "session-current"); err != nil {
		t.Fatal(err)
	}
	cfg := agentconfig.AgentConfig{ServerURL: "http://center", BufferFile: path}
	authority := syncAuthority{monitoringInstanceID: "instance-current", syncToken: "session-current.secret", fingerprint: "fp-current"}
	request := agentapi.SyncRequest{SessionID: "session-current", MonitoringInstanceID: authority.monitoringInstanceID, SyncToken: authority.syncToken,
		Heartbeats: []agentapi.MonitoringInstanceHeartbeat{{ObservedAt: time.Now(), Fingerprint: authority.fingerprint}}}
	if _, err := queue.Enqueue(ctx, request); err != nil {
		t.Fatal(err)
	}
	r := &Runtime{cfg: cfg, syncQueue: queue, currentPlan: &agentapi.SyncPlan{HostSampleFrequencyTier: agentapi.FrequencyTier1m}}
	if err := r.saveOfflineCheckpoint(ctx, authority); err != nil {
		t.Fatal(err)
	}
	if err := queue.Close(); err != nil {
		t.Fatal(err)
	}
	client := &replayRuntimeClient{}
	client.protocol = func(context.Context) error {
		if client.checks == 1 {
			return enroll.ErrProtocolUnavailable
		}
		return nil
	}
	var sends []agentapi.SyncRequest
	client.sync = func(request agentapi.SyncRequest) (*agentapi.SyncResponse, error) {
		if client.checks < 2 {
			t.Fatal("sent before validation")
		}
		sends = append(sends, request)
		if request.LiveSignal != nil {
			return nil, &enroll.RemoteError{StatusCode: 401, Code: agentapi.ErrorCodeInvalidSyncToken}
		}
		return replayTestAck(t, request, agentapi.SyncDispositionRecorded), nil
	}
	clock := time.Now()
	r = NewWithRuntimeDeps(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), client, replayCredentials{}, replayFingerprint{}, &offlineHost{}, nil, time.Millisecond, syncqueue.NewFileStore(path, syncqueue.Options{SkipFsync: true}), func() time.Time { clock = clock.Add(time.Minute); return clock })
	err := r.Run(ctx)
	var remote *enroll.RemoteError
	if !errors.As(err, &remote) || remote.StatusCode != 401 {
		t.Fatalf("authentication failure=%v", err)
	}
	if len(sends) < 2 || !sends[0].Heartbeats[0].IsBackfilled || sends[len(sends)-1].LiveSignal == nil {
		t.Fatal("missing bounded history or fresh live request")
	}
	if client.enrolls != 0 {
		t.Fatal("terminal authentication error triggered reenrollment")
	}
}

func TestCheckpointFailureDoesNotExecuteCommand(t *testing.T) {
	ctx := context.Background()
	queue := syncqueue.NewFileStore(filepath.Join(t.TempDir(), "queue.json"), syncqueue.Options{SkipFsync: true})
	if err := queue.OpenSession(ctx, "session-current"); err != nil {
		t.Fatal(err)
	}
	defer queue.Close()
	request := agentapi.SyncRequest{SessionID: "session-current", MonitoringInstanceID: "instance-current", SyncToken: "session-current.secret", Heartbeats: []agentapi.MonitoringInstanceHeartbeat{{Fingerprint: "fp-current", ObservedAt: time.Now()}}}
	if _, err := queue.Enqueue(ctx, request); err != nil {
		t.Fatal(err)
	}
	entries, err := queue.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	client := &replayRuntimeClient{sync: func(request agentapi.SyncRequest) (*agentapi.SyncResponse, error) {
		response := replayTestAck(t, request, agentapi.SyncDispositionRecorded)
		response.Plan = &agentapi.SyncPlan{PendingAction: &agentapi.PendingAction{ActionID: "action", CommandID: "uptime"}}
		return response, nil
	}}
	r := &Runtime{cfg: agentconfig.AgentConfig{BufferFile: filepath.Join(t.TempDir(), "missing", "queue.json")}, client: client, syncQueue: queue}
	if _, err := r.flushSyncQueueEntry(ctx, entries[0], false); err == nil {
		t.Fatal("checkpoint failure was ignored")
	}
	if len(r.pendingResults) != 0 {
		t.Fatal("command ran after checkpoint failure")
	}
}

func TestDuplicateAckRetainsCheckpointAcrossRestartAndHonorsStop(t *testing.T) {
	for _, stop := range []bool{false, true} {
		for _, restarted := range []bool{false, true} {
			name := fmt.Sprintf("stop_%t_restarted_%t", stop, restarted)
			t.Run(name, func(t *testing.T) {
				ctx := context.Background()
				path := filepath.Join(t.TempDir(), "queue.json")
				cfg := agentconfig.AgentConfig{ServerURL: "http://center", BufferFile: path}
				queue := syncqueue.NewFileStore(path, syncqueue.Options{SkipFsync: true})
				if err := queue.OpenSession(ctx, "session-current"); err != nil {
					t.Fatal(err)
				}
				defer queue.Close()
				authority := syncAuthority{monitoringInstanceID: "instance-current", syncToken: "session-current.secret", fingerprint: "fp-current"}
				request := agentapi.SyncRequest{SessionID: "session-current", MonitoringInstanceID: authority.monitoringInstanceID, SyncToken: authority.syncToken, Heartbeats: []agentapi.MonitoringInstanceHeartbeat{{ObservedAt: time.Now(), Fingerprint: authority.fingerprint}}}
				if _, err := queue.Enqueue(ctx, request); err != nil {
					t.Fatal(err)
				}
				entries, err := queue.List(ctx)
				if err != nil {
					t.Fatal(err)
				}
				plan := &agentapi.SyncPlan{HostSampleFrequencyTier: agentapi.FrequencyTier1m}
				r := &Runtime{cfg: cfg, syncQueue: queue, currentPlan: plan}
				if err := r.saveOfflineCheckpoint(ctx, authority); err != nil {
					t.Fatal(err)
				}
				if restarted {
					r.currentPlan = nil
				}
				r.client = &replayRuntimeClient{sync: func(request agentapi.SyncRequest) (*agentapi.SyncResponse, error) {
					response := replayTestAck(t, request, agentapi.SyncDispositionExactDuplicate)
					response.Plan = &agentapi.SyncPlan{}
					response.StopCollection = stop
					return response, nil
				}}
				if _, err := r.flushSyncQueueEntry(ctx, entries[0], false); err != nil {
					t.Fatal(err)
				}
				remaining, err := queue.List(ctx)
				if err != nil || len(remaining) != 0 {
					t.Fatalf("acknowledged queue = %v, error = %v", remaining, err)
				}
				if r.collectionStopped != stop || (r.currentPlan == nil) != stop {
					t.Fatalf("in-memory stopped=%t plan=%+v", r.collectionStopped, r.currentPlan)
				}
				recovered := &Runtime{cfg: cfg}
				if err := recovered.loadOfflineCheckpoint(authority); err != nil {
					t.Fatal(err)
				}
				if recovered.collectionStopped != stop || (recovered.currentPlan == nil) != stop {
					t.Fatalf("checkpoint stopped=%t plan=%+v", recovered.collectionStopped, recovered.currentPlan)
				}
				if !stop {
					host := &offlineHost{}
					recovered.hostSampleProvider = host
					recovered.offlineSince = time.Now()
					recovered.lastOfflineCheckpoint = recovered.offlineSince
					if err := recovered.collectOffline(ctx, authority, recovered.offlineSince.Add(time.Minute)); err != nil {
						t.Fatal(err)
					}
					if host.calls != 1 || len(recovered.offlineBuffer.HostSamples) != 1 {
						t.Fatal("offline recovery lost host sampling policy")
					}
				}
			})
		}
	}
}

func TestOfflineCheckpointHonorsStoppedCollection(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "queue.json")
	queue := syncqueue.NewFileStore(path, syncqueue.Options{SkipFsync: true})
	if err := queue.OpenSession(ctx, "session-current"); err != nil {
		t.Fatal(err)
	}
	authority := syncAuthority{monitoringInstanceID: "instance-current", syncToken: "session-current.secret", fingerprint: "fp-current"}
	r := &Runtime{cfg: agentconfig.AgentConfig{ServerURL: "http://center", BufferFile: path}, syncQueue: queue, collectionStopped: true}
	if err := r.saveOfflineCheckpoint(ctx, authority); err != nil {
		t.Fatal(err)
	}
	if err := queue.Close(); err != nil {
		t.Fatal(err)
	}
	r = &Runtime{cfg: r.cfg}
	if err := r.loadOfflineCheckpoint(authority); err != nil {
		t.Fatal(err)
	}
	if !r.collectionStopped || r.currentPlan != nil {
		t.Fatal("stopped policy was not restored")
	}
}

func TestHealthRetryAfterOfflineRestart(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/startup/api/healthz" {
			w.Header().Set("Retry-After", "20")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	startup := enroll.NewClient(server.URL + "/startup").CheckSyncProtocol(t.Context())
	recheck := enroll.NewClient(server.URL).CheckSyncProtocol(t.Context())
	first, second := enroll.ProtocolRetryNotBefore(startup), enroll.ProtocolRetryNotBefore(recheck)
	if first.IsZero() || !second.After(first) {
		t.Fatal("missing protocol deadlines")
	}
	t.Run("later exponential backoff", func(t *testing.T) {
		now := first.Add(-20 * time.Second)
		r := &Runtime{retryFailures: 4, now: func() time.Time { return now }, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
		r.recordProtocolFailure(now, startup)
		if wait := r.nextRetry.Sub(now); wait < 40*time.Second || wait > 80*time.Second {
			t.Fatalf("fifth failure backoff shortened or extended: %s", wait)
		}
	})
	for _, scenario := range []string{"resume", "cancel", "no checkpoint", "later cooldown", "slow recheck"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			path := filepath.Join(t.TempDir(), "queue.json")
			cfg := agentconfig.AgentConfig{ServerURL: server.URL, BufferFile: path}
			queue := syncqueue.NewFileStore(path, syncqueue.Options{SkipFsync: true})
			if err := queue.OpenSession(ctx, "session-current"); err != nil {
				t.Fatal(err)
			}
			if scenario != "no checkpoint" {
				seed := &Runtime{cfg: cfg, syncQueue: queue, currentPlan: &agentapi.SyncPlan{HostSampleFrequencyTier: agentapi.FrequencyTier1m}}
				if err := seed.saveOfflineCheckpoint(ctx, syncAuthority{monitoringInstanceID: "instance-current", syncToken: "session-current.secret", fingerprint: "fp-current"}); err != nil {
					t.Fatal(err)
				}
			}
			if err := queue.Close(); err != nil {
				t.Fatal(err)
			}
			clock := first.Add(-20 * time.Second)
			want := first
			tolerance := time.Second
			client := &replayRuntimeClient{}
			client.protocol = func(context.Context) error {
				if client.checks == 1 {
					return startup
				}
				if clock.Before(want) || clock.Sub(want) >= tolerance {
					t.Fatalf("check %d at %v, expected first eligible tick at %v", client.checks, clock, want)
				}
				if client.checks == 2 {
					if scenario == "slow recheck" {
						// A nine-second transport failure consumes most of the 5–10s backoff.
						clock = clock.Add(9 * time.Second)
						want = clock
						tolerance = 5 * time.Second
						return enroll.ErrProtocolUnavailable
					}
					want = second
					return recheck
				}
				return nil
			}
			client.sync = func(req agentapi.SyncRequest) (*agentapi.SyncResponse, error) {
				if client.checks != 3 || scenario == "cancel" {
					t.Fatal("sync before protocol success or after cancellation")
				}
				if req.LiveSignal != nil {
					cancel()
				}
				return replayTestAck(t, req, agentapi.SyncDispositionRecorded), nil
			}
			now := func() time.Time {
				clock = clock.Add(time.Second)
				if scenario == "cancel" && client.checks == 2 && clock.Before(second) {
					cancel()
				}
				return clock
			}
			r := NewWithRuntimeDeps(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), client, replayCredentials{}, replayFingerprint{}, &offlineHost{}, nil, time.Millisecond, syncqueue.NewFileStore(path, syncqueue.Options{SkipFsync: true}), now)
			if scenario == "later cooldown" {
				want = first.Add(8 * time.Second)
				r.backlogRetryNotBefore = want
			}
			err := r.Run(ctx)
			if client.enrolls != 0 {
				t.Fatal("unexpected enrollment")
			}
			switch scenario {
			case "no checkpoint":
				if !errors.Is(err, enroll.ErrProtocolUnavailable) || client.checks != 1 || client.sends != 0 {
					t.Fatalf("invalid offline startup: %v, checks=%d sends=%d", err, client.checks, client.sends)
				}
			case "cancel":
				if err != nil || client.checks != 2 || client.sends != 0 {
					t.Fatalf("cancel: %v, checks=%d sends=%d", err, client.checks, client.sends)
				}
			default:
				if err != nil || client.checks != 3 || client.sends == 0 {
					t.Fatalf("resume: %v, checks=%d sends=%d", err, client.checks, client.sends)
				}
			}
		})
	}
}

func TestOfflineRestartNeverTransmitsBeforeProtocolValidation(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "queue.json")
	queue := syncqueue.NewFileStore(path, syncqueue.Options{SkipFsync: true})
	if err := queue.OpenSession(ctx, "session-current"); err != nil {
		t.Fatal(err)
	}
	cfg := agentconfig.AgentConfig{ServerURL: "http://center", BufferFile: path}
	authority := syncAuthority{monitoringInstanceID: "instance-current", syncToken: "session-current.secret", fingerprint: "fp-current"}
	r := &Runtime{cfg: cfg, syncQueue: queue, currentPlan: &agentapi.SyncPlan{HostSampleFrequencyTier: agentapi.FrequencyTier1m}}
	if err := r.saveOfflineCheckpoint(ctx, authority); err != nil {
		t.Fatal(err)
	}
	if err := queue.Close(); err != nil {
		t.Fatal(err)
	}
	client := &replayRuntimeClient{protocol: func(context.Context) error { return enroll.ErrProtocolUnavailable }}
	runCtx, cancel := context.WithCancel(ctx)
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	client.protocol = func(context.Context) error {
		if client.checks >= 5 {
			cancel()
		}
		return enroll.ErrProtocolUnavailable
	}
	client.sync = func(agentapi.SyncRequest) (*agentapi.SyncResponse, error) {
		t.Fatal("sent without protocol validation")
		return nil, nil
	}
	var logs bytes.Buffer
	r = NewWithRuntimeDeps(cfg, slog.New(slog.NewTextHandler(&logs, nil)), client, replayCredentials{}, replayFingerprint{}, &offlineHost{}, nil, time.Millisecond, syncqueue.NewFileStore(path, syncqueue.Options{SkipFsync: true}), func() time.Time { clock = clock.Add(5 * time.Minute); return clock })
	if err := r.Run(runCtx); err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if got := bytes.Count(logs.Bytes(), []byte("operation=check_sync_protocol")); got != 4 {
		t.Fatalf("expected startup and three unavailable rechecks, got %d", got)
	}
	if client.checks < 5 || client.sends != 0 || client.enrolls != 0 {
		t.Fatalf("checks=%d sends=%d enrolls=%d", client.checks, client.sends, client.enrolls)
	}
}
