package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"time"

	"houfeng/agent/syncqueue"
	"houfeng/internal/contracts/agentapi"
)

// A checkpoint contains only a previously authenticated collection policy. The
// authority digest binds it to the complete credentials without storing them.
type offlineCheckpoint struct {
	Version   int                `json:"version"`
	Authority string             `json:"authority"`
	Stopped   bool               `json:"stopped"`
	Plan      *agentapi.SyncPlan `json:"plan,omitempty"`
}

func (r *Runtime) checkpointAuthority(authority syncAuthority, producer string) string {
	b, _ := json.Marshal([]string{r.cfg.ServerURL, authority.monitoringInstanceID, authority.syncToken, authority.fingerprint, producer})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (r *Runtime) loadOfflineCheckpoint(authority syncAuthority) error {
	if r.cfg.BufferFile == "" {
		return errors.New("offline checkpoint unavailable")
	}
	producer, err := syncqueue.ReadExistingProducer(r.cfg.BufferFile, sessionID(authority.syncToken))
	if err != nil {
		return err
	}
	data, err := os.ReadFile(r.cfg.BufferFile + ".plan")
	if err != nil {
		return err
	}
	var checkpoint offlineCheckpoint
	if err := json.Unmarshal(data, &checkpoint); err != nil {
		return err
	}
	if checkpoint.Version != 1 || checkpoint.Authority != r.checkpointAuthority(authority, producer) ||
		(checkpoint.Plan != nil && (checkpoint.Plan.PendingAction != nil || checkpoint.Plan.IPQualityPlan != nil || len(checkpoint.Plan.ProbeAssignments) != 0)) ||
		(checkpoint.Stopped && checkpoint.Plan != nil) {
		return errors.New("offline checkpoint authority or policy invalid")
	}
	r.currentPlan, r.collectionStopped = checkpoint.Plan, checkpoint.Stopped
	r.offlineProducer = producer
	return nil
}

// Persist the received policy before executing any command or upgrade effect.
func (r *Runtime) saveOfflineResponse(ctx context.Context, authority syncAuthority, response *agentapi.SyncResponse) error {
	previousPlan, previousStopped := r.currentPlan, r.collectionStopped
	defer func() { r.currentPlan, r.collectionStopped = previousPlan, previousStopped }()
	r.currentPlan, r.collectionStopped = nil, response.StopCollection
	if !response.StopCollection {
		r.currentPlan = response.Plan
	}
	return r.saveOfflineCheckpoint(ctx, authority)
}

func (r *Runtime) saveOfflineCheckpoint(ctx context.Context, authority syncAuthority) error {
	if r.cfg.BufferFile == "" {
		return nil
	}
	state, err := r.syncQueue.ReplayState(ctx)
	if err != nil {
		return err
	}
	plan := cloneSyncPlan(r.currentPlan)
	if plan != nil {
		plan.PendingAction = nil
		plan.IPQualityPlan = nil
		plan.ProbeAssignments = nil
	}
	checkpoint := offlineCheckpoint{Version: 1, Authority: r.checkpointAuthority(authority, state.ProducerID), Stopped: r.collectionStopped, Plan: plan}
	data, err := json.Marshal(checkpoint)
	if err != nil {
		return err
	}
	path := r.cfg.BufferFile + ".plan"
	if old, err := os.ReadFile(path); err == nil && string(old) == string(data) {
		return nil
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".agent-plan-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err = file.Chmod(0600); err == nil {
		_, err = file.Write(data)
	}
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(file.Name(), path)
	}
	if err != nil {
		return fmt.Errorf("persist offline collection checkpoint: %w", err)
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func offlineSampleInterval(elapsed time.Duration) time.Duration {
	if elapsed < 10*time.Minute {
		return 30 * time.Second
	}
	if elapsed < time.Hour {
		return time.Minute
	}
	return 5 * time.Minute
}

func offlineRetryDelay(failures int) time.Duration {
	delay := 5 * time.Second
	for i := 1; i < failures && delay < 5*time.Minute; i++ {
		delay *= 2
	}
	if delay > 5*time.Minute {
		delay = 5 * time.Minute
	}
	// Equal jitter keeps retries spread over time while retaining a hard cap.
	return delay/2 + time.Duration(rand.Int64N(int64(delay/2)+1))
}

func sessionID(token string) string {
	for i := range token {
		if token[i] == '.' {
			return token[:i]
		}
	}
	return token
}

func (r *Runtime) recordOfflineFailure(now time.Time) {
	if r.offlineSince.IsZero() {
		r.offlineSince = now
		r.lastOfflineSample = now
		r.lastOfflineCheckpoint = now
	}
	r.retryFailures++
	r.protocolValidated = false
	r.nextRetry = now.Add(offlineRetryDelay(r.retryFailures))
	if r.backlogRetryNotBefore.After(r.nextRetry) {
		r.nextRetry = r.backlogRetryNotBefore
	}
}

func (r *Runtime) clearOfflineFailure() {
	r.offlineSince = time.Time{}
	r.lastOfflineSample = time.Time{}
	r.lastOfflineCheckpoint = time.Time{}
	r.nextRetry = time.Time{}
	r.retryFailures = 0
}

func (r *Runtime) collectOffline(ctx context.Context, authority syncAuthority, now time.Time) error {
	if r.collectionStopped {
		return nil
	}
	r.pendingIPReports = append(r.pendingIPReports, r.drainIPQualityReports(now, authority.fingerprint, "")...)
	if r.lastOfflineSample.IsZero() || !now.Before(r.lastOfflineSample.Add(offlineSampleInterval(now.Sub(r.offlineSince)))) {
		r.lastOfflineSample = now
		request := agentapi.SyncRequest{
			SessionID: sessionID(authority.syncToken), MonitoringInstanceID: authority.monitoringInstanceID, SyncToken: authority.syncToken,
			Heartbeats: []agentapi.MonitoringInstanceHeartbeat{{ObservedAt: now, AgentVersion: agentVersion, Fingerprint: authority.fingerprint}},
		}
		if sample := r.collectHostSample(now, authority.fingerprint, ""); sample != nil {
			request.HostSamples = append(request.HostSamples, *sample)
		}
		if r.offlineBuffer == nil {
			r.offlineBuffer = &request
		} else {
			r.offlineBuffer.Heartbeats = append(r.offlineBuffer.Heartbeats, request.Heartbeats...)
			r.offlineBuffer.HostSamples = append(r.offlineBuffer.HostSamples, request.HostSamples...)
		}
	}
	if len(r.pendingResults) > 0 || len(r.pendingIPReports) > 0 {
		if r.offlineBuffer == nil {
			r.offlineBuffer = &agentapi.SyncRequest{SessionID: sessionID(authority.syncToken), MonitoringInstanceID: authority.monitoringInstanceID, SyncToken: authority.syncToken,
				Heartbeats: []agentapi.MonitoringInstanceHeartbeat{{ObservedAt: now, AgentVersion: agentVersion, Fingerprint: authority.fingerprint}}}
		}
		for _, result := range r.pendingResults {
			r.offlineBuffer.CommandResults = append(r.offlineBuffer.CommandResults, agentapi.CommandResult{ActionID: result.ActionID, CommandID: result.CommandID, Stdout: result.Stdout, Stderr: result.Stderr, ExitCode: result.ExitCode})
		}
		r.offlineBuffer.IPQualityReports = append(r.offlineBuffer.IPQualityReports, r.pendingIPReports...)
		return r.checkpointOfflineBuffer(ctx)
	}
	// A five-minute sample cadence must not force a full v2 file rewrite
	// for each single heartbeat. Keep the tail bounded even if samples stop.
	checkpointInterval := 10 * offlineSampleInterval(now.Sub(r.offlineSince))
	if r.offlineBuffer != nil && (len(r.offlineBuffer.Heartbeats) >= 10 || !now.Before(r.lastOfflineCheckpoint.Add(checkpointInterval))) {
		if err := r.checkpointOfflineBuffer(ctx); err != nil {
			return err
		}
		r.lastOfflineCheckpoint = now
	}
	return nil
}

func (r *Runtime) checkpointOfflineBuffer(ctx context.Context) error {
	if r.offlineBuffer == nil {
		return nil
	}
	request := r.offlineBuffer
	enqueue := r.syncQueue.Enqueue
	if queue, ok := r.syncQueue.(interface {
		EnqueueOffline(context.Context, agentapi.SyncRequest) (string, error)
	}); ok {
		enqueue = queue.EnqueueOffline
	}
	if _, err := enqueue(ctx, *request); err != nil {
		return &syncQueueOperationError{operation: "enqueue_offline", cause: err}
	}
	r.acknowledgePendingPayloads(len(request.CommandResults), len(request.IPQualityReports))
	r.offlineBuffer = nil
	return nil
}
