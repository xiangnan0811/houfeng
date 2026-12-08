//go:build linux

package deploy

import "context"

// verifyComplete never starts, stops, reconnects or updates a container.
func (p sourceActivationDockerPlan) verifyComplete(ctx context.Context, e SourceActivationEvidence) error {
	state, err := p.observe(ctx, e)
	if err != nil || !state.Restored || state.StageAuthority != "" {
		return errComposeOfflineFence
	}
	bridge, exists, err := fenceFindNetwork(ctx, p.Request)
	if err != nil || !exists || bridge.ID != p.MaintenanceID || len(bridge.Containers) != 0 {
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
		if id == "" {
			return errComposeOfflineFence
		}
		o, err := fenceInspect(ctx, id)
		started, restarts, code, stateErr := ordinaryOneShotState(ctx, id)
		if err != nil || stateErr != nil || o.state != "exited" || started.IsZero() || restarts != 0 || code != 0 || o.anchor.Restart != (fenceRestart{Name: "no"}) {
			return errComposeOfflineFence
		}
	}
	for _, service := range []string{"houfeng-record-authority", "houfeng-content-processor", "houfeng", "clamav", "db"} {
		id := state.Services[service]
		if service == "db" {
			id = p.Request.DatabaseContainerID
		}
		var policy fenceRestart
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
		if err != nil || o.state != "running" || o.anchor.Restart != policy {
			return errComposeOfflineFence
		}
	}
	return nil
}
