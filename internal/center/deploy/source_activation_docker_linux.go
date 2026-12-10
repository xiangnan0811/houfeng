//go:build linux

package deploy

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"net"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// The coordinator serializes this only in its root-private immutable intent.
// EnvironmentSHA256 binds the aggregate .env; no individual secret is recorded.
type sourceActivationDockerPlan struct {
	Version           int                        `json:"version"`
	Request           ComposeOfflineFenceRequest `json:"request"`
	TargetSHA256      string                     `json:"target_sha256"`
	ImageID           string                     `json:"image_id"`
	MaintenanceID     string                     `json:"maintenance_network_id"`
	ProxyNetworkID    string                     `json:"proxy_network_id,omitempty"`
	Journal           fenceJournal               `json:"journal"`
	Recipe            ordinaryComposeRecipe      `json:"recipe"`
	EnvironmentSHA256 string                     `json:"environment_sha256"`
	WorkerRecipe      bool                       `json:"worker_recipe,omitempty"`
	StageName         string                     `json:"stage_name"`
}

type sourceActivationDockerState struct {
	MaintenanceAddress string
	OriginalAddress    string
	Quarantined        bool
	Restored           bool
	StageAuthority     string
	Services           map[string]string
}

func sourceActivationPrivateEnvironment(work string, recipe ordinaryComposeRecipe) bool {
	var st unix.Stat_t
	return unix.Lstat(filepath.Join(work, ".env"), &st) == nil && st.Mode&unix.S_IFMT == unix.S_IFREG && st.Uid == 0 && st.Gid == 0 && st.Mode&0o7777 == 0o600 && st.Nlink == 1 && uint64(st.Dev) == recipe.Environment.Device && st.Ino == recipe.Environment.Inode
}

func (p sourceActivationDockerPlan) verifyRecipe() error {
	r, err := ordinaryCaptureComposeRecipe(p.Request.WorkingDirectory)
	if err != nil || !sourceActivationPrivateEnvironment(p.Request.WorkingDirectory, r) || r.Compose != p.Recipe.Compose || r.Proxy != p.Recipe.Proxy || r.ProxyName != p.Recipe.ProxyName || !ordinaryEnvironmentMetadataMatches(r.Environment, p.Recipe.Environment) || r.Environment.SHA256 != p.EnvironmentSHA256 {
		return errComposeOfflineFence
	}
	return nil
}

func captureSourceActivationDocker(ctx context.Context, e SourceActivationEvidence) (sourceActivationDockerPlan, error) {
	var p sourceActivationDockerPlan
	if ctx == nil || ctx.Err() != nil || !fenceRequestValid(e.Request) || !fenceID.MatchString(e.TargetSHA256) || !fenceID.MatchString(e.SealSHA256) || !fenceID.MatchString(e.InventorySHA256) || !fenceID.MatchString(e.MaintenanceNetworkID) || !strings.HasPrefix(e.ImageID, "sha256:") || !fenceID.MatchString(strings.TrimPrefix(e.ImageID, "sha256:")) || fenceValidateDocker(ctx) != nil {
		return p, errComposeOfflineFence
	}
	if !fenceStockSourcePath(e.Request) {
		return p, errComposeOfflineFence
	}
	// The UID10002 participant already read the protected source config and
	// fence receipts under the original guard. Root corroborates that evidence
	// against Docker without reopening files restricted to the publisher UID.
	cfg := SourceMaintenanceConfig{GuardIdentity: e.GuardIdentity, portableGuard: true}
	var journal fenceJournal
	if fenceDecode(e.Inventory, &journal) != nil || journal.Version != 1 || journal.Request != e.Request || journal.GuardIdentity == nil || *journal.GuardIdentity != e.GuardIdentity {
		return p, errComposeOfflineFence
	}
	canonical, err := json.Marshal(journal)
	if err != nil || !bytes.Equal(canonical, e.Inventory) || ordinaryDigestHex(canonical) != e.InventorySHA256 {
		return p, errComposeOfflineFence
	}
	project, err := fenceSourceInventory(ctx, e.Request, &cfg)
	if err != nil || len(project) != len(journal.Containers) {
		return p, sourceActivationPhase("capture-inventory", errComposeOfflineFence)
	}
	for i, current := range project {
		isDB := current.anchor.ID == e.Request.DatabaseContainerID
		if !fenceSameAnchors(journal.Containers[i], current.anchor) || !fenceAllowedNetworks(journal.Containers[i], current, e.MaintenanceNetworkID, isDB) || current.anchor.Restart != (fenceRestart{Name: "no"}) || (isDB && (current.state != "running" || len(current.anchor.Networks) != 1)) || (!isDB && current.state != "exited" && current.state != "created") {
			return p, sourceActivationPhase("capture-inventory", errComposeOfflineFence)
		}
	}
	bridge, ok, err := fenceFindNetwork(ctx, e.Request)
	if err != nil || !ok || bridge.ID != e.MaintenanceNetworkID || len(bridge.Containers) != 1 || fenceValidateNetworkMembers(bridge, e.Request.DatabaseContainerID) != nil {
		return p, sourceActivationPhase("capture-maintenance-network", errComposeOfflineFence)
	}
	imageCenter, imageProcessor, imageAdmin, err := measureSourceLaunchImage(ctx, e.ImageID, e.TargetSHA256, true)
	if err != nil || hex.EncodeToString(imageCenter[:]) != e.CenterSHA256 || hex.EncodeToString(imageProcessor[:]) != e.ProcessorSHA256 || hex.EncodeToString(imageAdmin[:]) != e.AdminSHA256 {
		return p, sourceActivationPhase("capture-image", errComposeOfflineFence)
	}
	base, host, network, workerRecipe, err := sourceActivationImageRecipe(ctx, e)
	if err != nil {
		return p, sourceActivationPhase("capture-image-recipe", errComposeOfflineFence)
	}
	recipe, err := ordinaryCaptureComposeRecipe(e.Request.WorkingDirectory)
	if err != nil || !sourceActivationPrivateEnvironment(e.Request.WorkingDirectory, recipe) || recipe.Compose.SHA256 != base || (recipe.ProxyName == "compose.proxy-host.yaml" && recipe.Proxy.SHA256 != host) || (recipe.ProxyName == "compose.proxy-network.yaml" && recipe.Proxy.SHA256 != network) {
		return p, sourceActivationPhase("capture-compose-recipe", errComposeOfflineFence)
	}
	db := sourceActivationOriginalDB(journal, e.Request.DatabaseContainerID)
	if db.ID == "" || len(db.Networks) != 1 || sourceActivationCheckOriginalNetwork(ctx, db.Networks[0].ID, journal, nil) != nil {
		return p, sourceActivationPhase("capture-original-network", errComposeOfflineFence)
	}
	var center fenceContainer
	for _, c := range journal.Containers {
		if c.Service == "houfeng" {
			if center.ID != "" {
				return p, errComposeOfflineFence
			}
			center = c
		}
	}
	if center.ID == "" {
		return p, errComposeOfflineFence
	}
	var proxyID string
	for _, n := range center.Networks {
		if n.ID != db.Networks[0].ID {
			if proxyID != "" || !fenceID.MatchString(n.ID) {
				return p, errComposeOfflineFence
			}
			proxyID = n.ID
		}
	}
	if (recipe.ProxyName == "compose.proxy-host.yaml" && (len(center.Networks) != 1 || proxyID != "")) || (recipe.ProxyName == "compose.proxy-network.yaml" && (len(center.Networks) != 2 || proxyID == "")) {
		return p, errComposeOfflineFence
	}
	p = sourceActivationDockerPlan{Version: 1, Request: e.Request, TargetSHA256: e.TargetSHA256, ImageID: e.ImageID, MaintenanceID: e.MaintenanceNetworkID, ProxyNetworkID: proxyID, Journal: journal, Recipe: recipe, EnvironmentSHA256: recipe.Environment.SHA256, WorkerRecipe: workerRecipe, StageName: "houfeng-source-activation-" + e.TargetSHA256}
	// The captured environment digest is persisted only in the explicit field.
	p.Recipe.Environment.SHA256 = ""
	oldCenter, err := fenceInspect(ctx, center.ID)
	if err != nil || !fenceSameAnchors(center, oldCenter.anchor) || !ordinaryExactNetworks(center.Networks, oldCenter.anchor.Networks) || p.verifyServiceRoutes(ctx, center.ID, "houfeng", oldCenter) != nil {
		return sourceActivationDockerPlan{}, sourceActivationPhase("capture-ingress", errComposeOfflineFence)
	}
	state, err := p.observe(ctx, e)
	if err != nil || !state.Quarantined || state.StageAuthority != "" || len(state.Services) != 0 || p.verifyRecipe() != nil {
		return sourceActivationDockerPlan{}, sourceActivationPhase("capture-quarantine", errComposeOfflineFence)
	}
	project, err = fenceSourceInventory(ctx, e.Request, &cfg)
	if err != nil || len(project) != len(journal.Containers) {
		return sourceActivationDockerPlan{}, errComposeOfflineFence
	}
	for i, current := range project {
		isDB := current.anchor.ID == e.Request.DatabaseContainerID
		if !fenceSameAnchors(journal.Containers[i], current.anchor) || !fenceAllowedNetworks(journal.Containers[i], current, e.MaintenanceNetworkID, isDB) || current.anchor.Restart != (fenceRestart{Name: "no"}) || (isDB && (current.state != "running" || len(current.anchor.Networks) != 1)) || (!isDB && current.state != "exited" && current.state != "created") {
			return sourceActivationDockerPlan{}, errComposeOfflineFence
		}
	}
	return p, nil
}

func sourceActivationOriginalDB(journal fenceJournal, id string) fenceContainer {
	for _, c := range journal.Containers {
		if c.ID == id && c.Service == "db" {
			return c
		}
	}
	return fenceContainer{}
}

func (p sourceActivationDockerPlan) valid(e SourceActivationEvidence) bool {
	if p.Version != 1 || p.Request != e.Request || p.ImageID != e.ImageID || p.TargetSHA256 != e.TargetSHA256 || p.MaintenanceID != e.MaintenanceNetworkID || p.StageName != "houfeng-source-activation-"+e.TargetSHA256 || !fenceID.MatchString(p.EnvironmentSHA256) {
		return false
	}
	if (p.Recipe.ProxyName == "compose.proxy-network.yaml" && !fenceID.MatchString(p.ProxyNetworkID)) || (p.Recipe.ProxyName == "compose.proxy-host.yaml" && p.ProxyNetworkID != "") {
		return false
	}
	body, err := json.Marshal(p.Journal)
	return err == nil && bytes.Equal(body, e.Inventory) && ordinaryDigestHex(body) == e.InventorySHA256 && p.Journal.Request == e.Request
}

func sourceActivationCheckOriginalNetwork(ctx context.Context, id string, journal fenceJournal, allowed map[string]bool) error {
	if !fenceID.MatchString(id) {
		return errComposeOfflineFence
	}
	body, err := fenceDocker(ctx, "network", "inspect", "--format", "{{json .}}", id)
	var n fenceDockerNetwork
	if err != nil || json.Unmarshal(body, &n) != nil || n.ID != id || n.Driver != "bridge" || n.Internal || n.Scope != "local" || n.Ingress {
		return errComposeOfflineFence
	}
	known := make(map[string]bool, len(journal.Containers))
	for _, c := range journal.Containers {
		known[c.ID] = true
	}
	for member := range n.Containers {
		if !known[member] && !allowed[member] {
			return errComposeOfflineFence
		}
		if known[member] && !allowed[member] && member != journal.Request.DatabaseContainerID {
			o, err := fenceInspect(ctx, member)
			if err != nil || (o.state != "created" && o.state != "exited") {
				return errComposeOfflineFence
			}
		}
	}
	return nil
}

func sourceActivationAddress(o fenceObservation, id string) string {
	n, ok := fenceDBNetwork(o, id)
	if !ok || net.ParseIP(n.IP) == nil {
		return ""
	}
	return n.IP
}
