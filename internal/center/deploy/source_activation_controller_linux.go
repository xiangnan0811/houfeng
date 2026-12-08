//go:build linux

package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

const sourceActivationPhaseTimeout = 3 * time.Minute

// sourceActivationError does not expose child output, database URLs, or Docker
// command output. Only the fixed controller phase is reported to the operator.
type sourceActivationError struct {
	phase string
	cause error
}

func (e *sourceActivationError) Error() string {
	return "source activation failed at " + e.phase + ": operation rejected or uncertain"
}
func (e *sourceActivationError) Unwrap() error { return e.cause }
func sourceActivationPhase(phase string, err error) error {
	if err == nil {
		return nil
	}
	var existing *sourceActivationError
	if errors.As(err, &existing) {
		return err
	}
	return &sourceActivationError{phase: phase, cause: err}
}

// The only inherited environment is the existing APP/W2 bootstrap connection
// pair. The participant has no supplementary groups, Docker socket descriptor,
// or ambient controller environment. Its anonymous pipes are private.
func sourceActivationParticipant(ctx context.Context, input SourceActivationInput, ready func() error) (SourceActivationOutput, error) {
	var output SourceActivationOutput
	cmd := exec.CommandContext(ctx, "/proc/self/exe", "__source-compose-activation")
	cmd.Env = []string{}
	for _, key := range []string{"HOUFENG_SOURCE_APP_BOOTSTRAP_DATABASE_URL", "HOUFENG_SOURCE_WITNESS_BOOTSTRAP_DATABASE_URL"} {
		if value, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 10002, Gid: 10001, Groups: []uint32{}}, Pdeathsig: syscall.SIGKILL}
	in, err := cmd.StdinPipe()
	if err != nil {
		return output, errComposeOfflineFence
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		_ = in.Close()
		return output, errComposeOfflineFence
	}
	if err := cmd.Start(); err != nil {
		_ = in.Close()
		_ = out.Close()
		return output, errComposeOfflineFence
	}
	joined := false
	defer func() {
		_ = in.Close()
		if !joined {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	encoder := json.NewEncoder(in)
	decoder := json.NewDecoder(io.LimitReader(out, 2*fenceOutputLimit))
	decoder.DisallowUnknownFields()
	if encoder.Encode(input) != nil || decoder.Decode(&output) != nil {
		return SourceActivationOutput{}, errComposeOfflineFence
	}
	if ready != nil {
		if !output.Ready || output.Evidence != nil || output.Observation != nil || ready() != nil || encoder.Encode(input) != nil {
			return SourceActivationOutput{}, errComposeOfflineFence
		}
		output = SourceActivationOutput{}
		if decoder.Decode(&output) != nil {
			return SourceActivationOutput{}, errComposeOfflineFence
		}
	} else if output.Ready {
		return SourceActivationOutput{}, errComposeOfflineFence
	}
	if in.Close() != nil {
		return SourceActivationOutput{}, errComposeOfflineFence
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return SourceActivationOutput{}, errComposeOfflineFence
	}
	err = cmd.Wait()
	joined = true
	if err != nil || ctx.Err() != nil || output.Ready {
		return SourceActivationOutput{}, errComposeOfflineFence
	}
	return output, nil
}

func sourceActivationCall(ctx context.Context, input SourceActivationInput, ready func() error) (SourceActivationOutput, error) {
	phaseCtx, cancel := context.WithTimeout(ctx, sourceActivationPhaseTimeout)
	defer cancel()
	return sourceActivationParticipant(phaseCtx, input, ready)
}

func sourceActivationEvidence(ctx context.Context, input SourceActivationInput) (SourceActivationEvidence, error) {
	input.Action = "evidence"
	out, err := sourceActivationCall(ctx, input, nil)
	if err != nil || out.Evidence == nil || out.Observation != nil {
		return SourceActivationEvidence{}, errComposeOfflineFence
	}
	return *out.Evidence, nil
}

func sourceActivationObserve(ctx context.Context, input SourceActivationInput) (SourceActivationObservation, error) {
	input.Action = "observe"
	out, err := sourceActivationCall(ctx, input, nil)
	if err != nil || out.Observation == nil || out.Evidence != nil {
		return SourceActivationObservation{}, errComposeOfflineFence
	}
	if input.ManifestSHA256 != "" && out.Observation.ManifestSHA256 != input.ManifestSHA256 {
		return SourceActivationObservation{}, errComposeOfflineFence
	}
	return *out.Observation, nil
}

func sourceActivationDrain(ctx context.Context, input SourceActivationInput) error {
	input.Action = "drain"
	out, err := sourceActivationCall(ctx, input, nil)
	if err != nil || out.Evidence != nil || out.Observation != nil || out.Ready {
		return errComposeOfflineFence
	}
	return nil
}

func sourceActivationEqualEvidence(a, b SourceActivationEvidence) bool {
	left, err := json.Marshal(a)
	if err != nil {
		return false
	}
	right, err := json.Marshal(b)
	return err == nil && bytes.Equal(left, right)
}

func sourceActivationProcessIdentity(ctx context.Context, id string) (int, uint64, error) {
	pid, _, err := ordinaryRuntimePIDAndHealth(ctx, id)
	if err != nil || pid <= 0 {
		return 0, 0, errComposeOfflineFence
	}
	start, err := ledgerPredecessorStart(pid)
	if err != nil {
		return 0, 0, errComposeOfflineFence
	}
	return pid, start, nil
}

func sourceActivationWaitHealthy(ctx context.Context, id string, timeout time.Duration) error {
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	pid, start, err := sourceActivationProcessIdentity(waitCtx, id)
	if err != nil {
		return errComposeOfflineFence
	}
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		current, health, err := ordinaryRuntimePIDAndHealth(waitCtx, id)
		if err != nil || current != pid {
			return errComposeOfflineFence
		}
		actual, err := ledgerPredecessorStart(current)
		if err != nil || actual != start {
			return errComposeOfflineFence
		}
		if health == "healthy" {
			return nil
		}
		if health != "starting" {
			return errComposeOfflineFence
		}
		select {
		case <-waitCtx.Done():
			return errComposeOfflineFence
		case <-ticker.C:
		}
	}
}

// Require an actual, advancing lease from one continuously verified authority
// process. Every observation is classified by the participant against APP time.
func sourceActivationWaitRenewal(ctx context.Context, input SourceActivationInput, e SourceActivationEvidence, id string) error {
	waitCtx, cancel := context.WithTimeout(ctx, sourceActivationPhaseTimeout)
	defer cancel()
	pid, start, err := sourceActivationProcessIdentity(waitCtx, id)
	if err != nil {
		return errComposeOfflineFence
	}
	var first SourceActivationObservation
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		if sourceActivationVerifyProcess(waitCtx, id, "houfeng-record-authority", e) != nil {
			return errComposeOfflineFence
		}
		currentPID, currentStart, err := sourceActivationProcessIdentity(waitCtx, id)
		if err != nil || currentPID != pid || currentStart != start {
			return errComposeOfflineFence
		}
		obs, err := sourceActivationObserve(waitCtx, input)
		if err != nil {
			return errComposeOfflineFence
		}
		if !obs.Opened {
			return errComposeOfflineFence
		}
		if obs.Live && obs.Expiry.After(obs.DBTime) && !obs.UpdatedAt.IsZero() {
			if !first.UpdatedAt.IsZero() && obs.UpdatedAt.After(first.UpdatedAt) && obs.Expiry.After(first.Expiry) {
				if sourceActivationVerifyProcess(waitCtx, id, "houfeng-record-authority", e) != nil {
					return errComposeOfflineFence
				}
				currentPID, currentStart, err = sourceActivationProcessIdentity(waitCtx, id)
				if err != nil || currentPID != pid || currentStart != start {
					return errComposeOfflineFence
				}
				return nil
			}
			if first.UpdatedAt.IsZero() {
				first = obs
			}
		}
		select {
		case <-waitCtx.Done():
			return errComposeOfflineFence
		case <-ticker.C:
		}
	}
}

// ActivateComposeSource is the explicitly authorized host-owned launch route.
// The first evidence read is read-only and discovers the permanent lock root;
// it is repeated under the lock before any durable state or Docker effect.
func ActivateComposeSource(ctx context.Context, requestFile, imageID string) (SourceLaunchContinuation, error) {
	var result SourceLaunchContinuation
	if ctx == nil || ctx.Err() != nil || requestFile == "" || !strings.HasPrefix(imageID, "sha256:") || !fenceID.MatchString(strings.TrimPrefix(imageID, "sha256:")) || ordinaryControllerExecutablePreflight() != nil {
		return result, sourceActivationPhase("preflight", errComposeOfflineFence)
	}
	attemptCtx, cancelAttempt := context.WithTimeout(ctx, 20*time.Minute)
	defer cancelAttempt()
	ctx = attemptCtx
	if fenceValidateDocker(ctx) != nil {
		return result, sourceActivationPhase("preflight", errComposeOfflineFence)
	}
	input := SourceActivationInput{RequestFile: requestFile, ImageID: imageID}
	first, err := sourceActivationEvidence(ctx, input)
	if err != nil {
		return result, sourceActivationPhase("evidence", err)
	}
	lockCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	err = ordinaryWithControllerLock(lockCtx, first.Request.WorkingDirectory, func() error {
		e, err := sourceActivationEvidence(ctx, input)
		if err != nil || !sourceActivationEqualEvidence(first, e) || e.ImageID != imageID || !fenceRequestValid(e.Request) {
			return sourceActivationPhase("evidence", errComposeOfflineFence)
		}
		input.RequestSHA256 = e.RequestSHA256
		j, err := sourceActivationOpenJournal(e.Request.WorkingDirectory, e.Request.RecoveryID)
		if err != nil {
			return sourceActivationPhase("journal", err)
		}
		defer j.close()
		stored, exists, err := j.read("intent.json")
		if err != nil {
			return sourceActivationPhase("journal", err)
		}
		var plan sourceActivationDockerPlan
		var manifest, digest string
		if exists {
			var intent sourceActivationIntent
			if fenceDecode(stored, &intent) != nil || intent.Version != 1 || !fenceID.MatchString(intent.ManifestSHA256) || json.Unmarshal(intent.Docker, &plan) != nil {
				return sourceActivationPhase("intent", errComposeOfflineFence)
			}
			manifest = intent.ManifestSHA256
			body, id, err := sourceActivationIntentBody(e, manifest, plan)
			if err != nil || !bytes.Equal(stored, body) {
				return sourceActivationPhase("intent", errComposeOfflineFence)
			}
			digest = id
		} else {
			plan, err = captureSourceActivationDocker(ctx, e)
			if err != nil {
				return sourceActivationPhase("capture", err)
			}
			state, err := plan.observe(ctx, e)
			if err != nil || !state.Quarantined || state.MaintenanceAddress == "" {
				return sourceActivationPhase("capture", errComposeOfflineFence)
			}
			input.Address = state.MaintenanceAddress
			obs, err := sourceActivationObserve(ctx, input)
			if err != nil || obs.Opened || !obs.Pending || !fenceID.MatchString(obs.ManifestSHA256) {
				return sourceActivationPhase("initial-state", errComposeOfflineFence)
			}
			manifest = obs.ManifestSHA256
			body, id, err := sourceActivationIntentBody(e, manifest, plan)
			if err != nil || j.publish("intent.json", body) != nil {
				return sourceActivationPhase("intent", errComposeOfflineFence)
			}
			digest = id
		}
		input.IntentSHA256, input.ManifestSHA256 = digest, manifest
		exposed, err := j.hasReceipt("exposed.json", digest)
		if err != nil {
			_ = plan.quarantine(ctx, e)
			return sourceActivationPhase("journal", err)
		}
		complete, err := j.hasReceipt("complete.json", digest)
		if err != nil || complete && !exposed {
			_ = plan.quarantine(ctx, e)
			return sourceActivationPhase("journal", errComposeOfflineFence)
		}
		if j.sync() != nil {
			return sourceActivationPhase("journal", errComposeOfflineFence)
		}
		state, err := plan.observe(ctx, e)
		if err != nil {
			if exposed {
				_ = plan.quarantine(ctx, e)
			}
			return sourceActivationPhase("docker-observe", err)
		}
		if complete && sourceActivationComplete(ctx, plan, state, e, input) == nil {
			result = SourceLaunchContinuation{RecoveryID: e.Request.RecoveryID, Revision: e.Revision, Status: "restored"}
			return nil
		}
		if exposed {
			if plan.quarantine(ctx, e) != nil {
				return sourceActivationPhase("quarantine", errComposeOfflineFence)
			}
			state, err = plan.observe(ctx, e)
			if err != nil || !state.Quarantined {
				return sourceActivationPhase("quarantine", errComposeOfflineFence)
			}
			input.Address = state.MaintenanceAddress
			if sourceActivationDrain(ctx, input) != nil {
				return sourceActivationPhase("drain", errComposeOfflineFence)
			}
		} else {
			if !state.Quarantined || state.MaintenanceAddress == "" {
				return sourceActivationPhase("quarantine", errComposeOfflineFence)
			}
			input.Address = state.MaintenanceAddress
			obs, err := sourceActivationObserve(ctx, input)
			if err != nil || obs.Opened || !obs.Pending {
				return sourceActivationPhase("initial-state", errComposeOfflineFence)
			}
		}
		// After exposure, all failed attempts try to withhold ingress and join
		// known writers. Failure remains uncertain and replay repeats the drain.
		succeeded := false
		defer func() {
			if exposed && !succeeded {
				cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 45*time.Second)
				defer cancel()
				_ = plan.quarantine(cleanup, e)
			}
		}()
		if j.receipt("exposed.json", digest) != nil {
			return sourceActivationPhase("exposure", errComposeOfflineFence)
		}
		exposed = true
		input.Address = state.MaintenanceAddress
		input.Action = "open"
		opened, err := sourceActivationCall(ctx, input, func() error {
			current, err := plan.observe(ctx, e)
			if err != nil || !current.Quarantined || current.MaintenanceAddress != input.Address {
				return errComposeOfflineFence
			}
			body, ok, err := j.read("intent.json")
			if err != nil || !ok || !bytes.Equal(body, storedOrIntent(stored, e, manifest, plan)) {
				return errComposeOfflineFence
			}
			if sourceActivationStageReader(e) != nil || sourceActivationVerifyReader(e) != nil {
				return errComposeOfflineFence
			}
			current, err = plan.observe(ctx, e)
			body, ok, readErr := j.read("intent.json")
			recordedExposure, receiptErr := j.hasReceipt("exposed.json", digest)
			if err != nil || !current.Quarantined || current.MaintenanceAddress != input.Address || readErr != nil || !ok || !bytes.Equal(body, storedOrIntent(stored, e, manifest, plan)) || receiptErr != nil || !recordedExposure {
				return errComposeOfflineFence
			}
			return nil
		})
		if err != nil || opened.Observation == nil || !opened.Observation.Opened || opened.Observation.ManifestSHA256 != manifest {
			return sourceActivationPhase("open", errComposeOfflineFence)
		}
		stageID, err := plan.stage(ctx, e)
		if err != nil || sourceActivationWaitHealthy(ctx, stageID, 3*time.Minute) != nil || sourceActivationWaitRenewal(ctx, input, e, stageID) != nil {
			return sourceActivationPhase("staged-authority", errComposeOfflineFence)
		}
		if plan.stopStage(ctx, e) != nil || plan.restore(ctx, e) != nil {
			return sourceActivationPhase("restore-network", errComposeOfflineFence)
		}
		state, err = plan.observe(ctx, e)
		if err != nil || !state.Restored || state.OriginalAddress == "" {
			return sourceActivationPhase("restore-network", errComposeOfflineFence)
		}
		input.Address = state.OriginalAddress
		id, err := plan.start(ctx, e, "houfeng-record-authority")
		if err != nil || sourceActivationWaitHealthy(ctx, id, 3*time.Minute) != nil || sourceActivationWaitRenewal(ctx, input, e, id) != nil {
			return sourceActivationPhase("authority", errComposeOfflineFence)
		}
		for _, service := range []string{"houfeng-secrets-init", "houfeng-local-namespace-init", "clamav", "houfeng-content-processor", "houfeng"} {
			serviceID, err := plan.start(ctx, e, service)
			if err != nil {
				return sourceActivationPhase("start-"+service, err)
			}
			if (service == "clamav" || service == "houfeng") && sourceActivationWaitHealthy(ctx, serviceID, 7*time.Minute) != nil {
				return sourceActivationPhase("health-"+service, errComposeOfflineFence)
			}
			if service == "houfeng-content-processor" && sourceActivationVerifyProcess(ctx, serviceID, service, e) != nil {
				return sourceActivationPhase("processor", errComposeOfflineFence)
			}
		}
		if plan.finish(ctx, e) != nil {
			return sourceActivationPhase("finish", errComposeOfflineFence)
		}
		state, err = plan.observe(ctx, e)
		if err != nil || sourceActivationComplete(ctx, plan, state, e, input) != nil || j.receipt("complete.json", digest) != nil {
			return sourceActivationPhase("verify", errComposeOfflineFence)
		}
		succeeded = true
		result = SourceLaunchContinuation{RecoveryID: e.Request.RecoveryID, Revision: e.Revision, Status: "restored"}
		return nil
	})
	if err != nil {
		return SourceLaunchContinuation{}, sourceActivationPhase("controller", err)
	}
	return result, nil
}

func storedOrIntent(stored []byte, e SourceActivationEvidence, manifest string, plan sourceActivationDockerPlan) []byte {
	if stored != nil {
		return stored
	}
	body, _, _ := sourceActivationIntentBody(e, manifest, plan)
	return body
}

func sourceActivationComplete(ctx context.Context, plan sourceActivationDockerPlan, state sourceActivationDockerState, e SourceActivationEvidence, input SourceActivationInput) error {
	if !state.Restored || state.StageAuthority != "" || state.OriginalAddress == "" || sourceActivationVerifyReader(e) != nil || plan.verifyComplete(ctx, e) != nil {
		return errComposeOfflineFence
	}
	for _, service := range []string{"houfeng-record-authority", "houfeng-content-processor", "houfeng"} {
		id := state.Services[service]
		if id == "" || sourceActivationVerifyProcess(ctx, id, service, e) != nil {
			return errComposeOfflineFence
		}
	}
	input.Address = state.OriginalAddress
	obs, err := sourceActivationObserve(ctx, input)
	if err != nil || !obs.Opened || !obs.Live || !obs.Expiry.After(obs.DBTime) {
		return errComposeOfflineFence
	}
	return nil
}
