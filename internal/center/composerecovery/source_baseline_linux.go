//go:build linux

package composerecovery

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"houfeng/internal/center/deploy"
)

// These checks only bind the host's running Compose recipe and signed state to
// the protected request. APP, W2 and guard admission remain the responsibility
// of the source participant under its own protected identity.
func sourceCaptureResolve(ctx context.Context, request sourceCaptureRequest, options Options) (captureSource, error) {
	if options.ProjectDir != request.WorkingDirectory || options.ProjectName != "" && options.ProjectName != request.Project {
		return captureSource{}, errors.New("source capture project differs from request")
	}
	fence, err := deploy.InspectSourceBackup(ctx, sourceCaptureFenceRequest(request, options.FreezeTimeout))
	if errors.Is(err, deploy.ErrSourceBackupEligibilityBlocked) {
		return captureSource{}, deploy.ErrSourceBackupEligibilityBlocked
	}
	if err != nil || fence.Application != request.Application.domain() || fence.Witness != request.Witness.domain() || fence.DatabaseContainerID != request.DatabaseContainerID {
		return captureSource{}, errors.New("source backup predecessor is not eligible")
	}
	source, err := captureResolveMode(ctx, options, request.ImageID)
	if err != nil {
		return captureSource{}, err
	}
	if source.dir != request.WorkingDirectory || source.project != request.Project ||
		source.containers["db"].ID != request.DatabaseContainerID || source.identity.Build != request.ImageID ||
		source.identity.DatabaseImage != request.DatabaseImageID || source.identity.DeploymentID != request.DeploymentID {
		return captureSource{}, errors.New("source capture baseline differs from request")
	}
	if err := sourceCaptureVerifyControllerImage(ctx, request.ControllerImageID, source.identity.Platform); err != nil {
		return captureSource{}, err
	}
	return source, nil
}

// Replay reads the pre-fence baseline from the immutable journal. The fence
// participant must re-observe its pinned inventory and database identity.
func sourceCaptureReplayBaseline(ctx context.Context, request sourceCaptureRequest, baseline sourceCaptureBaseline) (captureSource, error) {
	var source captureSource
	if baseline.Identity.Build != request.ImageID || baseline.Identity.DatabaseImage != request.DatabaseImageID ||
		baseline.Identity.DeploymentID != request.DeploymentID || !sourceCaptureHashPattern.MatchString(baseline.SessionSHA256) {
		return source, errors.New("source capture journal baseline differs from request")
	}
	digests, err := captureConfigDigests(request.WorkingDirectory)
	if err != nil || digests != baseline.ConfigDigests {
		return source, errors.New("source capture configuration changed after intent")
	}
	environment, err := composeConfigImageCommand(ctx, request.WorkingDirectory, request.Project, "", request.ImageID, "config", "--environment")
	if err != nil {
		return source, errors.New("source capture environment unavailable")
	}
	session := composeEnvironment(environment)["HOUFENG_SESSION_HMAC_KEY"]
	sum := sha256.Sum256([]byte(session))
	if session == "" || hex.EncodeToString(sum[:]) != baseline.SessionSHA256 {
		return source, errors.New("source capture session secret changed after intent")
	}
	if err := sourceCaptureVerifyControllerImage(ctx, request.ControllerImageID, baseline.Identity.Platform); err != nil {
		return source, err
	}
	source.dir, source.project, source.identity = request.WorkingDirectory, request.Project, baseline.Identity
	source.configDigests, source.session = baseline.ConfigDigests, session
	source.containers = map[string]captureContainer{"db": {ID: request.DatabaseContainerID}}
	return source, nil
}

func sourceCaptureArchiveOutsideState(archive string, request sourceCaptureRequest, agentStateDir string) error {
	if !sourceCapturePath(archive) {
		return errors.New("source capture requires an absolute archive filename")
	}
	archiveDir, err := filepath.EvalSymlinks(filepath.Dir(archive))
	if err != nil || archiveDir != filepath.Dir(archive) {
		return errors.New("source archive parent must be an existing canonical directory")
	}
	for _, root := range []string{filepath.Join(request.WorkingDirectory, "data"), filepath.Join(request.WorkingDirectory, "optional-secrets"), filepath.Join(request.WorkingDirectory, "maintenance"), agentStateDir} {
		if root == "" {
			continue
		}
		resolved, err := filepath.EvalSymlinks(root)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return errors.New("cannot inspect source capture root")
		}
		if err != nil {
			resolved = root
		}
		rel, err := filepath.Rel(resolved, archiveDir)
		if err != nil || rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			return errors.New("source archive must be outside captured and control state")
		}
	}
	return nil
}

func sourceCapturePathSeparation(request sourceCaptureRequest, requestPath, agentStateDir, archive string) error {
	protected := []string{requestPath, request.EnrollmentRequestFile, filepath.Dir(request.ControlConfigPath)}
	captured := []string{filepath.Join(request.WorkingDirectory, "data"), filepath.Join(request.WorkingDirectory, "optional-secrets"), agentStateDir}
	return deploy.ValidateSourceBackupPathSeparation(protected, captured, []string{filepath.Join(request.WorkingDirectory, "maintenance")}, archive)
}
