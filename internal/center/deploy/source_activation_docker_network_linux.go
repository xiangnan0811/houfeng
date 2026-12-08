//go:build linux

package deploy

import (
	"context"
	"strconv"
	"time"
)

func (p sourceActivationDockerPlan) restore(ctx context.Context, e SourceActivationEvidence) error {
	state, err := p.observe(ctx, e)
	if err != nil || state.StageAuthority != "" {
		return errComposeOfflineFence
	}
	if state.Restored {
		return nil
	}
	if state.MaintenanceAddress == "" {
		return errComposeOfflineFence
	}
	for _, service := range []string{"houfeng", "houfeng-content-processor", "houfeng-record-authority"} {
		if id := state.Services[service]; id != "" {
			o, err := fenceInspect(ctx, id)
			if err != nil || (o.state != "created" && o.state != "exited") || o.anchor.Restart.Name != "no" {
				return errComposeOfflineFence
			}
		}
	}
	original := sourceActivationOriginalDB(p.Journal, p.Request.DatabaseContainerID)
	if len(original.Networks) != 1 {
		return errComposeOfflineFence
	}
	db, err := fenceInspect(ctx, original.ID)
	if err != nil {
		return errComposeOfflineFence
	}
	if _, ok := fenceDBNetwork(db, original.Networks[0].ID); !ok {
		args := []string{"network", "connect"}
		for _, alias := range original.Networks[0].Aliases {
			args = append(args, "--alias", alias)
		}
		args = append(args, original.Networks[0].ID, original.ID)
		if _, err := fenceDocker(ctx, args...); err != nil {
			return errComposeOfflineFence
		}
	}
	state, err = p.observe(ctx, e)
	if err != nil || state.OriginalAddress == "" || state.MaintenanceAddress == "" {
		return errComposeOfflineFence
	}
	if _, err := fenceDocker(ctx, "network", "disconnect", p.MaintenanceID, original.ID); err != nil {
		return errComposeOfflineFence
	}
	state, err = p.observe(ctx, e)
	if err != nil || !state.Restored {
		return errComposeOfflineFence
	}
	return nil
}

// Stop each independently verified local process before requiring a complete
// topology proof. Unknown containers and network members are never changed.
func (p sourceActivationDockerPlan) contain(ctx context.Context, e SourceActivationEvidence) error {
	if !p.valid(e) {
		return errComposeOfflineFence
	}
	failed := false
	ids, err := fenceListProjectContainers(ctx, p.Request.Project)
	if err != nil {
		failed = true
	} else if p.withCompose(ctx, func(override string) error {
		for _, service := range []string{"houfeng", "houfeng-content-processor", "houfeng-secrets-init", "houfeng-local-namespace-init", "houfeng-record-authority"} {
			hash, err := p.serviceHash(ctx, override, service)
			if err != nil {
				failed = true
				continue
			}
			for _, id := range ids {
				o, err := fenceInspect(ctx, id)
				if err != nil {
					failed = true
					continue
				}
				if o.anchor.Service != service {
					continue
				}
				if _, original := p.original(id); original {
					continue
				}
				if p.verifyTargetIdentity(ctx, id, service, hash, false) != nil {
					failed = true
					continue
				}
				if o.anchor.Restart != (fenceRestart{Name: "no"}) {
					if _, err := fenceDocker(ctx, "update", "--restart=no", id); err != nil {
						failed = true
					}
				}
				if o.state == "running" || o.state == "restarting" {
					if _, err := fenceDocker(ctx, "stop", id); err != nil {
						failed = true
						continue
					}
				}
				o, err = fenceInspect(ctx, id)
				if err != nil || o.anchor.Restart != (fenceRestart{Name: "no"}) || (o.state != "exited" && o.state != "created") {
					failed = true
				}
			}
		}
		return nil
	}) != nil {
		failed = true
	}
	if p.stopStage(ctx, e) != nil {
		failed = true
	}
	if failed {
		return errComposeOfflineFence
	}
	return nil
}

func (p sourceActivationDockerPlan) quarantine(ctx context.Context, e SourceActivationEvidence) error {
	if p.contain(ctx, e) != nil {
		return errComposeOfflineFence
	}
	state, err := p.observe(ctx, e)
	if err != nil {
		return errComposeOfflineFence
	}
	original := sourceActivationOriginalDB(p.Journal, p.Request.DatabaseContainerID)
	bridge, exists, err := fenceFindNetwork(ctx, p.Request)
	if err != nil || !exists || bridge.ID != p.MaintenanceID || fenceValidateNetworkMembers(bridge, original.ID) != nil {
		return errComposeOfflineFence
	}
	db, err := fenceInspect(ctx, original.ID)
	if err != nil {
		return errComposeOfflineFence
	}
	if db.anchor.Restart.Name != "no" {
		if _, err := fenceDocker(ctx, "update", "--restart=no", original.ID); err != nil {
			return errComposeOfflineFence
		}
	}
	if state.MaintenanceAddress == "" {
		if _, err := fenceDocker(ctx, "network", "connect", p.MaintenanceID, original.ID); err != nil {
			return errComposeOfflineFence
		}
	}
	state, err = p.observe(ctx, e)
	if err != nil || state.MaintenanceAddress == "" {
		return errComposeOfflineFence
	}
	if state.OriginalAddress != "" {
		if _, err := fenceDocker(ctx, "network", "disconnect", original.Networks[0].ID, original.ID); err != nil {
			return errComposeOfflineFence
		}
	}
	state, err = p.observe(ctx, e)
	if err != nil || !state.Quarantined {
		return errComposeOfflineFence
	}
	return nil
}

func (p sourceActivationDockerPlan) startClamAV(ctx context.Context, e SourceActivationEvidence) (string, error) {
	var original fenceContainer
	for _, c := range p.Journal.Containers {
		if c.Service == "clamav" {
			if original.ID != "" {
				return "", errComposeOfflineFence
			}
			original = c
		}
	}
	if original.ID == "" {
		return "", errComposeOfflineFence
	}
	o, err := fenceInspect(ctx, original.ID)
	if err != nil || !fenceSameAnchors(original, o.anchor) || !fenceAllowedNetworks(original, o, "", false) || (o.anchor.Restart != (fenceRestart{Name: "no"}) && o.anchor.Restart != original.Restart) || (o.state != "created" && o.state != "exited" && o.state != "running") {
		return "", errComposeOfflineFence
	}
	if o.state != "running" {
		if _, err := fenceDocker(ctx, "start", original.ID); err != nil {
			return "", errComposeOfflineFence
		}
	}
	o, err = fenceInspect(ctx, original.ID)
	if err != nil || o.state != "running" || !fenceSameAnchors(original, o.anchor) || !fenceAllowedNetworks(original, o, "", false) {
		return "", errComposeOfflineFence
	}
	return original.ID, nil
}

func sourceActivationWaitStart(ctx context.Context, id, service string, e SourceActivationEvidence) error {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		o, err := fenceInspect(ctx, id)
		if err != nil {
			return errComposeOfflineFence
		}
		if service == "houfeng-secrets-init" || service == "houfeng-local-namespace-init" {
			if o.state == "exited" {
				started, restarts, code, err := ordinaryOneShotState(ctx, id)
				if err != nil || started.IsZero() || restarts != 0 || code != 0 {
					return errComposeOfflineFence
				}
				return nil
			}
		} else if service == "houfeng-content-processor" && o.state == "running" && sourceActivationVerifyProcess(ctx, id, service, e) == nil {
			return nil
		}
		if o.state != "created" && o.state != "running" {
			return errComposeOfflineFence
		}
		select {
		case <-ctx.Done():
			return errComposeOfflineFence
		case <-ticker.C:
		}
	}
}

func (p sourceActivationDockerPlan) finish(ctx context.Context, e SourceActivationEvidence) error {
	state, err := p.observe(ctx, e)
	if err != nil || !state.Restored || state.StageAuthority != "" {
		return errComposeOfflineFence
	}
	for _, service := range []string{"houfeng-record-authority", "houfeng-content-processor", "houfeng"} {
		id := state.Services[service]
		if id == "" || sourceActivationVerifyProcess(ctx, id, service, e) != nil {
			return errComposeOfflineFence
		}
	}
	clam := state.Services["clamav"]
	if clam == "" {
		return errComposeOfflineFence
	}
	_, health, err := ordinaryRuntimePIDAndHealth(ctx, clam)
	if err != nil || health != "healthy" {
		return errComposeOfflineFence
	}
	for _, service := range []string{"houfeng-secrets-init", "houfeng-local-namespace-init"} {
		id := state.Services[service]
		if id == "" || sourceActivationWaitStart(ctx, id, service, e) != nil {
			return errComposeOfflineFence
		}
	}
	for _, service := range []string{"houfeng-record-authority", "houfeng-content-processor", "houfeng", "clamav", "db"} {
		id := state.Services[service]
		var policy fenceRestart
		if service == "db" {
			id = p.Request.DatabaseContainerID
		}
		for _, c := range p.Journal.Containers {
			if c.Service == service {
				policy = c.Restart
				break
			}
		}
		if id == "" || policy.Name == "" {
			return errComposeOfflineFence
		}
		o, err := fenceInspect(ctx, id)
		if err != nil {
			return errComposeOfflineFence
		}
		if o.anchor.Restart != policy {
			value := policy.Name
			if policy.Name == "on-failure" && policy.MaximumRetryCount != 0 {
				value += ":" + strconv.Itoa(policy.MaximumRetryCount)
			}
			if _, err := fenceDocker(ctx, "update", "--restart="+value, id); err != nil {
				return errComposeOfflineFence
			}
			o, err = fenceInspect(ctx, id)
			if err != nil || o.anchor.Restart != policy {
				return errComposeOfflineFence
			}
		}
	}
	bridge, exists, err := fenceFindNetwork(ctx, p.Request)
	if err != nil || !exists || bridge.ID != p.MaintenanceID || len(bridge.Containers) != 0 {
		return errComposeOfflineFence
	}
	return nil
}
