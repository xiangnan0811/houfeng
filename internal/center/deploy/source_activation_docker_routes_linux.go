//go:build linux

package deploy

import (
	"context"
	"encoding/json"
)

// Network and published-port checks use the merged, pinned stock recipe, and
// apply to never-started containers as well as live endpoints.
func (p sourceActivationDockerPlan) verifyServiceRoutes(ctx context.Context, id, service string, observed fenceObservation) error {
	return p.withCompose(ctx, func(override string) error {
		body, err := p.compose(ctx, override, "config", "--format", "json")
		if err != nil {
			return errComposeOfflineFence
		}
		var config struct {
			Services map[string]ordinaryRuntimeRecipeService `json:"services"`
			Networks map[string]struct {
				Name string `json:"name"`
			} `json:"networks"`
		}
		err = json.Unmarshal(body, &config)
		clear(body)
		if err != nil {
			return errComposeOfflineFence
		}
		recipe, ok := config.Services[service]
		if !ok || len(recipe.Networks) != len(observed.networks) {
			return errComposeOfflineFence
		}
		db := sourceActivationOriginalDB(p.Journal, p.Request.DatabaseContainerID)
		if len(db.Networks) != 1 {
			return errComposeOfflineFence
		}
		for key, requested := range recipe.Networks {
			n, ok := config.Networks[key]
			actual, attached := observed.networks[n.Name]
			if !ok || n.Name == "" || !attached || !sourceActivationAliasesMatch(actual.Aliases, requested.Aliases, p.Request.Project+"-"+service+"-1", service, observed.state == "created") {
				return errComposeOfflineFence
			}
			wantID := db.Networks[0].ID
			if key != "default" {
				if service != "houfeng" || key != "houfeng-proxy" || p.Recipe.ProxyName != "compose.proxy-network.yaml" {
					return errComposeOfflineFence
				}
				wantID = p.ProxyNetworkID
			}
			if !fenceID.MatchString(wantID) || (actual.ID != wantID && !(actual.ID == "" && actual.IP == "" && observed.state == "created")) {
				return errComposeOfflineFence
			}
			netBody, err := fenceDocker(ctx, "network", "inspect", "--format", "{{json .}}", n.Name)
			var network fenceDockerNetwork
			if err != nil || json.Unmarshal(netBody, &network) != nil || network.ID != wantID || network.Name != n.Name || network.Driver != "bridge" || network.Scope != "local" || network.Ingress {
				return errComposeOfflineFence
			}
		}
		if service == "houfeng" {
			actual := observed.networks
			if observed.state == "created" {
				// Docker may omit aliases until it starts the requested endpoint.
				actual = make(map[string]fenceNetwork, len(observed.networks))
				for key, requested := range recipe.Networks {
					n := observed.networks[config.Networks[key].Name]
					if len(n.Aliases) == 0 {
						n.Aliases = requested.Aliases
					}
					actual[config.Networks[key].Name] = n
				}
			}
			if ordinaryVerifyCenterIngress(ctx, id, actual, recipe, config.Networks) != nil {
				return errComposeOfflineFence
			}
		} else if observed.published || len(recipe.Ports) != 0 {
			return errComposeOfflineFence
		}
		return nil
	})
}

func sourceActivationAliasesMatch(actual, requested []string, name, service string, created bool) bool {
	if len(actual) == 0 && created {
		return true
	}
	wanted := map[string]bool{name: true, service: true}
	for _, alias := range requested {
		wanted[alias] = true
	}
	remaining := len(wanted)
	for _, alias := range actual {
		missing, known := wanted[alias]
		if !known {
			return false
		}
		if missing {
			wanted[alias] = false
			remaining--
		}
	}
	return remaining == 0
}
