//go:build linux

package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"

	"golang.org/x/sys/unix"
)

// Select at most one ordinary worker by its actual Compose identity. The
// subsequent fence inventory seals the full anchor and checks it again.
func ordinaryDirectWorkerID(ctx context.Context, request ComposeOfflineFenceRequest) (string, error) {
	ids, err := fenceListContainers(ctx)
	if err != nil {
		return "", errOrdinaryUpgrade
	}
	var worker, center fenceContainer
	for _, id := range ids {
		observed, err := fenceInspect(ctx, id)
		if err != nil {
			return "", errOrdinaryUpgrade
		}
		if observed.anchor.Project != request.Project || observed.oneOff {
			continue
		}
		switch observed.anchor.Service {
		case "houfeng":
			if center.ID != "" || observed.anchor.WorkingDirectory != request.WorkingDirectory {
				return "", errOrdinaryUpgrade
			}
			center = observed.anchor
		case "houfeng-record-deletion-worker":
			if worker.ID != "" || observed.anchor.WorkingDirectory != request.WorkingDirectory {
				return "", errOrdinaryUpgrade
			}
			worker = observed.anchor
		}
	}
	if center.ID == "" || (worker.ID != "" && worker.Image != center.Image) {
		return "", errOrdinaryUpgrade
	}
	return worker.ID, nil
}

// Capture the same Docker anchors consumed by fencePerform before ACTIVE is
// published, so the immutable intent binds the original restart and networks.
func ordinaryCaptureFenceIntent(ctx context.Context, request ComposeOfflineFenceRequest, allowedRestarting ...map[string]string) (fenceJournal, error) {
	var journal fenceJournal
	if ctx == nil || !fenceRequestValid(request) || fenceDockerBinary() != nil {
		return journal, errOrdinaryUpgrade
	}
	swarm, err := fenceDocker(ctx, "info", "--format", "{{.Swarm.LocalNodeState}}")
	if err != nil || strings.TrimSpace(string(swarm)) != "inactive" {
		return journal, errOrdinaryUpgrade
	}
	project, err := fenceInventory(ctx, request, allowedRestarting...)
	if err != nil {
		return journal, errOrdinaryUpgrade
	}
	journal = fenceJournal{Version: 1, Request: request}
	for _, observed := range project {
		journal.Containers = append(journal.Containers, observed.anchor)
	}
	return journal, nil
}

// Publish and sync the exact inventory record consumed by the private fence
// engine. The caller holds the project controller lock and ordinary EX.
func ordinaryPersistFenceIntent(journal fenceJournal) error {
	if journal.Version != 1 || !fenceRequestValid(journal.Request) {
		return errOrdinaryUpgrade
	}
	dir, err := fenceJournalDir(journal.Request.ControlConfigPath)
	if err != nil {
		return errOrdinaryUpgrade
	}
	defer unix.Close(dir)
	stored, exists, err := fenceReadJournal(dir, journal.Request)
	if err != nil {
		return errOrdinaryUpgrade
	}
	if !exists {
		if err := fencePublish(dir, journal.Request.RecoveryID+".json", journal); err != nil {
			return errOrdinaryUpgrade
		}
		stored, exists, err = fenceReadJournal(dir, journal.Request)
	}
	expected, err1 := json.Marshal(journal)
	actual, err2 := json.Marshal(stored)
	if err != nil || !exists || err1 != nil || err2 != nil || !bytes.Equal(expected, actual) || unix.Fsync(dir) != nil || !fenceJournalDirMatches(journal.Request.ControlConfigPath, dir) {
		return errOrdinaryUpgrade
	}
	return nil
}
