//go:build linux

package deploy

import (
	"context"
	"sort"
	"strconv"
	"time"
)

func sourceBackupResume(ctx context.Context, intent sourceBackupIntent, j *sourceBackupJournal, child *sourceBackupChild, fence ComposeOfflineFence, temporary sourceBackupFenceRecord) error {
	if sourceBackupPublishFenceRecord(j, "resuming.json", temporary) != nil || child.control("resume", fence.DatabaseAddress, intent.LaunchOpened) != nil || sourceBackupRestoreNetworks(ctx, intent, j) != nil {
		return errComposeOfflineFence
	}
	return nil
}

func sourceBackupOriginalRank(service string) int {
	switch service {
	case "db":
		return 0
	case "houfeng-record-authority":
		return 1
	case "houfeng-content-processor":
		return 3
	case "houfeng":
		return 4
	default:
		return 2
	}
}

func sourceBackupRenewalObservation(ctx context.Context, intent sourceBackupIntent) (SourceActivationObservation, error) {
	child, err := startSourceBackupChild(ctx, intent.Request, "renewal")
	if err != nil {
		return SourceActivationObservation{}, errComposeOfflineFence
	}
	defer child.abort()
	_, address, err := sourceBackupObserveProject(ctx, intent.Request, child.evidence)
	if err != nil {
		return SourceActivationObservation{}, errComposeOfflineFence
	}
	event, err := child.send("observe", address, [32]byte{}, nil)
	if sourceBackupReady(event, err) != nil || event.Observation == nil || child.finish() != nil {
		return SourceActivationObservation{}, errComposeOfflineFence
	}
	return *event.Observation, nil
}

func sourceBackupWaitRenewal(ctx context.Context, intent sourceBackupIntent, id string) error {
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
		if sourceActivationVerifyProcess(waitCtx, id, "houfeng-record-authority", intent.Evidence) != nil {
			return errComposeOfflineFence
		}
		current, currentStart, err := sourceActivationProcessIdentity(waitCtx, id)
		if err != nil || current != pid || currentStart != start {
			return errComposeOfflineFence
		}
		obs, err := sourceBackupRenewalObservation(waitCtx, intent)
		if err != nil || !obs.Opened {
			return errComposeOfflineFence
		}
		if obs.Live && obs.Expiry.After(obs.DBTime) && !obs.UpdatedAt.IsZero() {
			if !first.UpdatedAt.IsZero() && obs.UpdatedAt.After(first.UpdatedAt) && obs.Expiry.After(first.Expiry) {
				current, currentStart, err = sourceActivationProcessIdentity(waitCtx, id)
				if err != nil || current != pid || currentStart != start || sourceActivationVerifyProcess(waitCtx, id, "houfeng-record-authority", intent.Evidence) != nil {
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

// The stock reader entrypoint briefly runs as PID 1 before it execs the
// processor. Keep ingress closed until the actual signed executable appears.
func sourceBackupWaitProcessor(ctx context.Context, id string, evidence SourceActivationEvidence) error {
	return sourceBackupWaitProcessorObservation(ctx, func(probeCtx context.Context) error {
		return sourceActivationVerifyProcess(probeCtx, id, "houfeng-content-processor", evidence)
	})
}

func sourceBackupWaitProcessorObservation(ctx context.Context, verify func(context.Context) error) error {
	deadline, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		if verify(deadline) == nil {
			return nil
		}
		select {
		case <-deadline.Done():
			return errComposeOfflineFence
		case <-ticker.C:
		}
	}
}

// sourceBackupStartOriginal is called after the participant has released its
// exclusive guard, so the actual original authority can renew before ingress.
func sourceBackupStartOriginal(ctx context.Context, intent sourceBackupIntent, j *sourceBackupJournal, temporary sourceBackupFenceRecord) error {
	if !sourceBackupRecipeMatches(intent) || sourceBackupProtectedPaths(intent.Request) != nil || !j.valid() {
		return errComposeOfflineFence
	}
	items := append([]sourceBackupOriginalContainer(nil), intent.Containers...)
	sort.SliceStable(items, func(i, k int) bool {
		return sourceBackupOriginalRank(items[i].Anchor.Service) < sourceBackupOriginalRank(items[k].Anchor.Service)
	})
	for _, item := range items {
		observed, err := fenceInspect(ctx, item.Anchor.ID)
		if err != nil || !fenceSameAnchors(item.Anchor, observed.anchor) || !ordinaryExactNetworks(item.Anchor.Networks, observed.anchor.Networks) || (observed.anchor.Restart != item.Anchor.Restart && observed.anchor.Restart != (fenceRestart{Name: "no"})) {
			return errComposeOfflineFence
		}
		if item.State == "running" {
			if observed.state != "running" {
				if observed.state != "exited" && observed.state != "created" {
					return errComposeOfflineFence
				}
				if _, err := fenceDocker(ctx, "start", item.Anchor.ID); err != nil {
					return errComposeOfflineFence
				}
			}
		} else if observed.state != item.State {
			return errComposeOfflineFence
		}
		if observed.anchor.Restart != item.Anchor.Restart {
			policy := item.Anchor.Restart.Name
			if item.Anchor.Restart.MaximumRetryCount != 0 {
				if policy != "on-failure" || item.Anchor.Restart.MaximumRetryCount < 0 {
					return errComposeOfflineFence
				}
				policy += ":" + strconv.Itoa(item.Anchor.Restart.MaximumRetryCount)
			}
			if _, valid := ordinaryRecipeRestart(policy); !valid {
				return errComposeOfflineFence
			}
			if _, err := fenceDocker(ctx, "update", "--restart="+policy, item.Anchor.ID); err != nil {
				return errComposeOfflineFence
			}
		}
		observed, err = fenceInspect(ctx, item.Anchor.ID)
		if err != nil || !fenceSameAnchors(item.Anchor, observed.anchor) || !ordinaryExactNetworks(item.Anchor.Networks, observed.anchor.Networks) || observed.anchor.Restart != item.Anchor.Restart || observed.state != item.State {
			return errComposeOfflineFence
		}
		if item.State == "running" && item.Anchor.Service == "houfeng-record-authority" && intent.LaunchOpened {
			if sourceActivationWaitHealthy(ctx, item.Anchor.ID, 3*time.Minute) != nil || sourceBackupWaitRenewal(ctx, intent, item.Anchor.ID) != nil {
				return errComposeOfflineFence
			}
		}
		if item.State == "running" && item.Anchor.Service == "houfeng-content-processor" && sourceBackupWaitProcessor(ctx, item.Anchor.ID, intent.Evidence) != nil {
			return errComposeOfflineFence
		}
		if item.State == "running" && (item.Anchor.Service == "houfeng" || item.Anchor.Service == "clamav") && sourceActivationWaitHealthy(ctx, item.Anchor.ID, 7*time.Minute) != nil {
			return errComposeOfflineFence
		}
		if item.State == "running" && item.Anchor.Service == "houfeng" && sourceActivationVerifyProcess(ctx, item.Anchor.ID, item.Anchor.Service, intent.Evidence) != nil {
			return errComposeOfflineFence
		}
	}
	if sourceBackupOriginalTopology(ctx, intent, j) != nil {
		return errComposeOfflineFence
	}
	return sourceBackupPublishFenceRecord(j, "resumed.json", temporary)
}
