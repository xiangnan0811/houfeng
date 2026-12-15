//go:build linux

package composerecovery

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"

	"houfeng/internal/center/recordbackup"
)

type sourceCaptureStage struct {
	root       string
	deployment string
	attachment string
	versions   map[string]backupTreeVersion
}

// Precopy occurs before the exclusive fence; reconcile repeats the inventory
// after all writers have stopped and joined.
func prepareSourceCaptureStage(ctx context.Context, source captureSource, archive string) (sourceCaptureStage, error) {
	var stage sourceCaptureStage
	root, err := makeStage(archive)
	if err != nil {
		return stage, err
	}
	stage.root = root
	stage.deployment = filepath.Join(root, "deployment")
	stage.attachment = filepath.Join(stage.deployment, "data", "attachments")
	if err := os.Mkdir(stage.deployment, 0700); err != nil {
		os.RemoveAll(root)
		return sourceCaptureStage{}, err
	}
	if err := os.Mkdir(filepath.Join(stage.deployment, "data"), 0700); err != nil {
		os.RemoveAll(root)
		return sourceCaptureStage{}, err
	}
	stage.versions, err = backupTreeCopy(ctx, filepath.Join(source.dir, "data", "attachments"), stage.attachment)
	if err != nil {
		os.RemoveAll(root)
		return sourceCaptureStage{}, err
	}
	return stage, nil
}

// This runs only inside the held source fence with the old APP launch and
// admission closed. It closes its exporter before the final database stop.
func (stage sourceCaptureStage) capture(ctx context.Context, request sourceCaptureRequest, options Options, source captureSource, network string) (string, recordbackup.ComposeAgentCoverage, error) {
	var coverage recordbackup.ComposeAgentCoverage
	current, err := captureConfigDigests(source.dir)
	if err != nil || current != source.configDigests {
		return "", coverage, errors.New("source Compose configuration changed during capture")
	}
	for _, name := range captureConfigFiles {
		if err := captureCopy(ctx, filepath.Join(source.dir, name), filepath.Join(stage.deployment, name)); err != nil {
			return "", coverage, errors.New("cannot stage source deployment configuration")
		}
	}
	staged, err := captureConfigDigests(stage.deployment)
	if err != nil || staged != source.configDigests {
		return "", coverage, errors.New("source Compose configuration changed during capture")
	}
	optional := filepath.Join(source.dir, "optional-secrets")
	if _, err := os.Lstat(optional); err == nil {
		if err := captureCopy(ctx, optional, filepath.Join(stage.deployment, "optional-secrets")); err != nil {
			return "", coverage, errors.New("cannot stage source optional secrets")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", coverage, err
	}
	if err := backupTreeWalk(ctx, filepath.Join(source.dir, "data", "attachments"), stage.attachment, stage.versions, true, true); err != nil {
		return "", coverage, err
	}
	for _, name := range []string{"local-namespace-init", "records-authority", "center-config", "secrets"} {
		if err := captureCopy(ctx, filepath.Join(source.dir, "data", name), filepath.Join(stage.deployment, "data", name)); err != nil {
			return "", coverage, errors.New("cannot stage source recovery state")
		}
	}
	snapshotCtx, cancel := context.WithTimeout(ctx, options.FreezeTimeout)
	snapshot, err := captureStartSnapshot(snapshotCtx, ctx, source.containers["db"].ID)
	cancel()
	if err != nil {
		return "", coverage, err
	}
	defer snapshot.close()
	coverage, err = stageAgentState(ctx, source.containers["db"].ID, source.session, options.AgentStateDir, filepath.Join(stage.root, "agents"), snapshot.id, options.AllowMissingAgentState)
	if err != nil {
		return "", coverage, err
	}
	globals, err := captureLimitedDocker(ctx, 1<<20, "exec", "--user", "postgres", source.containers["db"].ID, "pg_dumpall", "--globals-only", "-U", "postgres")
	if err != nil {
		return "", coverage, errors.New("source database globals export failed")
	}
	if _, err := restoreGlobals(bytes.NewReader(globals)); err != nil {
		return "", coverage, errors.New("source database globals are unsupported")
	}
	if err := os.WriteFile(filepath.Join(stage.root, "roles.sql"), globals, 0600); err != nil {
		return "", coverage, err
	}
	if err := captureSequences(ctx, source.containers["db"].ID, stage.root); err != nil {
		return "", coverage, err
	}
	inventory, err := sourceCaptureVerifySnapshot(ctx, request, source, stage.root, snapshot.id, network)
	if err != nil {
		return "", coverage, err
	}
	file, err := os.OpenFile(filepath.Join(stage.root, "database.dump"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", coverage, err
	}
	err = dockerIO(ctx, nil, file, "exec", "--user", "postgres", source.containers["db"].ID, "pg_dump", "--format=custom", "--snapshot="+snapshot.id, "--no-password", "-U", "postgres", "-d", "houfeng")
	closeErr := file.Close()
	if err != nil {
		return "", coverage, errors.New("source database snapshot export failed")
	}
	if closeErr != nil {
		return "", coverage, closeErr
	}
	return inventory, coverage, nil
}
