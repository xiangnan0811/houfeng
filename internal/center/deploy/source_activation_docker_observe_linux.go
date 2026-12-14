//go:build linux

package deploy

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
)

type sourceActivationTargetInspect struct {
	ID     string `json:"Id"`
	Name   string `json:"Name"`
	Image  string `json:"Image"`
	Config struct {
		Image      string            `json:"Image"`
		User       string            `json:"User"`
		Env        []string          `json:"Env"`
		Entrypoint []string          `json:"Entrypoint"`
		Cmd        []string          `json:"Cmd"`
		Labels     map[string]string `json:"Labels"`
	} `json:"Config"`
	HostConfig struct {
		ReadonlyRootfs bool              `json:"ReadonlyRootfs"`
		CapDrop        []string          `json:"CapDrop"`
		SecurityOpt    []string          `json:"SecurityOpt"`
		GroupAdd       []string          `json:"GroupAdd"`
		Tmpfs          map[string]string `json:"Tmpfs"`
		Mounts         []json.RawMessage `json:"Mounts"`
	} `json:"HostConfig"`
}

func (p sourceActivationDockerPlan) original(id string) (fenceContainer, bool) {
	for _, c := range p.Journal.Containers {
		if c.ID == id {
			return c, true
		}
	}
	return fenceContainer{}, false
}

func (p sourceActivationDockerPlan) verifyTargetService(ctx context.Context, id, service, hash string) error {
	return p.verifyTargetIdentity(ctx, id, service, hash, true)
}

// Containment proves the local container independently of its network topology.
func (p sourceActivationDockerPlan) verifyTargetIdentity(ctx context.Context, id, service, hash string, routes bool) error {
	var records []sourceActivationTargetInspect
	body, err := fenceDocker(ctx, "inspect", id)
	if err != nil || json.Unmarshal(body, &records) != nil || len(records) != 1 {
		return errComposeOfflineFence
	}
	x := records[0]
	o, err := fenceInspect(ctx, id)
	if err != nil || x.ID != id || x.Name != "/"+p.Request.Project+"-"+service+"-1" || x.Image != p.ImageID || x.Config.Image != p.ImageID || x.Config.Labels["com.docker.compose.project"] != p.Request.Project || x.Config.Labels["com.docker.compose.service"] != service || x.Config.Labels["com.docker.compose.project.working_dir"] != p.Request.WorkingDirectory || x.Config.Labels["com.docker.compose.config-hash"] != hash || x.Config.Labels["houfeng.source.activation"] != p.TargetSHA256 || o.oneOff || o.scheduler || (o.anchor.Restart != (fenceRestart{Name: "no"}) && o.anchor.Restart != (fenceRestart{Name: "unless-stopped"})) {
		return errComposeOfflineFence
	}
	var user string
	var entrypoint, command []string
	switch service {
	case "houfeng":
		user = "houfeng:houfeng"
		entrypoint = []string{"/bin/sh", "-ec", sourceActivationReaderEntrypoint, "houfeng-source"}
		command = []string{"/usr/local/bin/houfeng-center"}
	case "houfeng-content-processor":
		user = "houfeng:houfeng"
		entrypoint = []string{"/bin/sh", "-ec", sourceActivationReaderEntrypoint, "houfeng-source"}
		command = []string{"/usr/local/bin/houfeng-content-processor"}
	case "houfeng-record-authority":
		user = "10002:10002"
		entrypoint = []string{"/usr/local/bin/houfeng-record-platform-admin"}
		command = []string{"record-authority", "--scope", "compose"}
	case "houfeng-secrets-init":
		user = "10002:10002"
		entrypoint = []string{"/usr/local/bin/houfeng-record-platform-admin"}
		command = []string{"deploy-stage-secrets", "--scope", "compose"}
	case "houfeng-local-namespace-init":
		user = "10001:10001"
		entrypoint = []string{"/usr/local/bin/houfeng-record-platform-admin"}
		command = []string{"deploy-local-namespace", "--scope", "compose"}
	default:
		return errComposeOfflineFence
	}
	if x.Config.User != user || !reflect.DeepEqual(x.Config.Entrypoint, entrypoint) || !reflect.DeepEqual(x.Config.Cmd, command) {
		return errComposeOfflineFence
	}
	if service != "houfeng" && (!reflect.DeepEqual(x.HostConfig.CapDrop, []string{"ALL"}) || !reflect.DeepEqual(x.HostConfig.SecurityOpt, []string{"no-new-privileges:true"})) {
		return errComposeOfflineFence
	}
	if service == "houfeng" || service == "houfeng-secrets-init" || service == "houfeng-content-processor" {
		for _, entry := range x.Config.Env {
			if entry == "HOUFENG_RECORD_DELETION_WORKER_WIRED" || strings.HasPrefix(entry, "HOUFENG_RECORD_DELETION_WORKER_WIRED=") {
				return errComposeOfflineFence
			}
		}
	}
	if (service == "houfeng-record-authority" || service == "houfeng-content-processor" || service == "houfeng-local-namespace-init") && !x.HostConfig.ReadonlyRootfs {
		return errComposeOfflineFence
	}
	shadow := service == "houfeng-record-authority" || service == "houfeng-secrets-init"
	if !sourceActivationStockTmpfs(x.HostConfig.Mounts, shadow) {
		return errComposeOfflineFence
	}
	if service == "houfeng-content-processor" {
		if len(x.HostConfig.Tmpfs) != 1 || x.HostConfig.Tmpfs["/var/lib/houfeng/processor-workspace"] != "rw,noexec,nosuid,nodev,size=536870912,mode=0700,uid=10001,gid=10001" {
			return errComposeOfflineFence
		}
	} else if len(x.HostConfig.Tmpfs) != 0 {
		return errComposeOfflineFence
	}
	work := p.Request.WorkingDirectory
	type expectedMount struct {
		source string
		rw     bool
	}
	wanted := map[string]expectedMount{}
	add := func(target, source string, rw bool) { wanted[target] = expectedMount{filepath.Join(work, source), rw} }
	switch service {
	case "houfeng-record-authority":
		add("/var/lib/houfeng", "data", false)
		add("/var/lib/houfeng-maintenance", "maintenance", true)
	case "houfeng-secrets-init":
		add("/state/secrets", "data/secrets", true)
		add("/var/lib/houfeng", "data", false)
		add("/var/lib/houfeng-maintenance", "maintenance", true)
	case "houfeng-local-namespace-init":
		add("/var/lib/houfeng/attachments", "data/attachments", true)
		add("/var/lib/houfeng/local-namespace-init", "data/local-namespace-init", true)
		add("/run/secrets", "data/secrets/local-namespace-init", false)
		add("/var/lib/houfeng-maintenance", "maintenance", false)
	case "houfeng", "houfeng-content-processor":
		add("/var/lib/houfeng/attachments", "data/attachments", true)
		add("/run/houfeng-backup", "maintenance/backup", false)
		add("/run/houfeng/records-authority", "data/center-config", false)
		add("/run/houfeng/optional-secrets/s3", "optional-secrets/s3", false)
		if service == "houfeng" {
			add("/run/houfeng/optional-secrets/comparison-keyring", "optional-secrets/comparison-keyring", false)
		} else {
			add("/run/secrets", "data/secrets/processor", false)
		}
	}
	for _, m := range o.mounts {
		if shadow && m.Destination == "/var/lib/houfeng/secrets" && m.Type == "tmpfs" && m.Source == "" && m.RW != nil && *m.RW {
			shadow = false
			continue
		}
		w, ok := wanted[m.Destination]
		if !ok {
			// Compose's individual secrets are read-only and the image has no
			// path under /run/secrets that is executable or writable.
			if (service == "houfeng" || service == "houfeng-secrets-init") && strings.HasPrefix(m.Destination, "/run/secrets/") && m.Type == "bind" && m.RW != nil && !*m.RW {
				continue
			}
			return errComposeOfflineFence
		}
		if m.Type != "bind" || m.Source != w.source || m.RW == nil || *m.RW != w.rw {
			return errComposeOfflineFence
		}
		delete(wanted, m.Destination)
	}
	if shadow || len(wanted) != 0 || (routes && p.verifyServiceRoutes(ctx, id, service, o) != nil) {
		return errComposeOfflineFence
	}
	return nil
}

// Docker omits the zero mode from the structured tmpfs options.
func sourceActivationStockTmpfs(mounts []json.RawMessage, required bool) bool {
	if !required {
		return len(mounts) == 0
	}
	if len(mounts) != 1 {
		return false
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(mounts[0], &m) != nil || len(m) != 3 || string(m["Type"]) != `"tmpfs"` || string(m["Target"]) != `"/var/lib/houfeng/secrets"` {
		return false
	}
	var opts map[string]json.RawMessage
	if json.Unmarshal(m["TmpfsOptions"], &opts) != nil || (len(opts) != 1 && len(opts) != 2) || string(opts["SizeBytes"]) != "4096" {
		return false
	}
	mode, present := opts["Mode"]
	return (len(opts) == 1 && !present) || (len(opts) == 2 && present && string(mode) == "0")
}

func (p sourceActivationDockerPlan) findTargetService(ctx context.Context, service, hash string) (string, error) {
	ids, err := fenceListProjectContainers(ctx, p.Request.Project)
	if err != nil {
		return "", errComposeOfflineFence
	}
	var found string
	for _, id := range ids {
		o, err := fenceInspect(ctx, id)
		if err != nil {
			return "", errComposeOfflineFence
		}
		if o.anchor.Service != service {
			continue
		}
		if original, ok := p.original(id); ok {
			if !fenceSameAnchors(original, o.anchor) || o.anchor.Restart.Name != "no" || (o.state != "exited" && o.state != "created") {
				return "", errComposeOfflineFence
			}
			continue
		}
		if found != "" || p.verifyTargetService(ctx, id, service, hash) != nil {
			return "", errComposeOfflineFence
		}
		found = id
	}
	return found, nil
}

func (p sourceActivationDockerPlan) observe(ctx context.Context, e SourceActivationEvidence) (sourceActivationDockerState, error) {
	state := sourceActivationDockerState{Services: make(map[string]string)}
	if ctx == nil || !p.valid(e) || p.verifyRecipe() != nil {
		return state, errComposeOfflineFence
	}
	dbOriginal := sourceActivationOriginalDB(p.Journal, p.Request.DatabaseContainerID)
	if len(dbOriginal.Networks) != 1 {
		return state, errComposeOfflineFence
	}
	stage, stageObservation, err := p.findStage(ctx)
	if err != nil {
		return state, errComposeOfflineFence
	}
	state.StageAuthority = stage
	ids, err := fenceListProjectContainers(ctx, p.Request.Project)
	if err != nil {
		return state, errComposeOfflineFence
	}
	var targets []fenceObservation
	writersStopped := true
	known := map[string]bool{}
	for _, id := range ids {
		o, err := fenceInspect(ctx, id)
		if err != nil || o.anchor.Project != p.Request.Project || o.anchor.WorkingDirectory != p.Request.WorkingDirectory || o.scheduler {
			return state, errComposeOfflineFence
		}
		if original, ok := p.original(id); ok {
			if !fenceSameAnchors(original, o.anchor) || (id != p.Request.DatabaseContainerID && !fenceAllowedNetworks(original, o, "", false)) {
				return state, errComposeOfflineFence
			}
			if id == p.Request.DatabaseContainerID {
				continue
			}
			if o.anchor.Service == "clamav" && (o.state == "running" || o.state == "exited" || o.state == "created") && (o.anchor.Restart == (fenceRestart{Name: "no"}) || o.anchor.Restart == original.Restart) {
				if o.state == "running" {
					state.Services["clamav"] = id
					known[id] = true
				}
				continue
			}
			if o.anchor.Restart.Name != "no" || (o.state != "created" && o.state != "exited") {
				return state, errComposeOfflineFence
			}
			continue
		}
		if !sourceActivationServiceAllowed(o.anchor.Service) || o.anchor.Service == "clamav" || state.Services[o.anchor.Service] != "" {
			return state, errComposeOfflineFence
		}
		state.Services[o.anchor.Service] = id
		if o.oneOff {
			return state, errComposeOfflineFence
		}
		known[id] = true
		if o.anchor.Service == "houfeng" || o.anchor.Service == "houfeng-content-processor" || o.anchor.Service == "houfeng-record-authority" || o.anchor.Service == "houfeng-secrets-init" || o.anchor.Service == "houfeng-local-namespace-init" {
			writersStopped = writersStopped && (o.state == "created" || o.state == "exited") && o.anchor.Restart.Name == "no"
		}
		targets = append(targets, o)
	}
	if len(targets) != 0 {
		err = p.withCompose(ctx, func(override string) error {
			for _, o := range targets {
				hash, err := p.serviceHash(ctx, override, o.anchor.Service)
				if err != nil || p.verifyTargetService(ctx, o.anchor.ID, o.anchor.Service, hash) != nil {
					return errComposeOfflineFence
				}
			}
			return nil
		})
		if err != nil {
			return state, errComposeOfflineFence
		}
	}
	if stage != "" {
		known[stage] = true
	}
	if sourceActivationCheckOriginalNetwork(ctx, dbOriginal.Networks[0].ID, p.Journal, known) != nil {
		return state, errComposeOfflineFence
	}
	db, err := fenceInspect(ctx, p.Request.DatabaseContainerID)
	if err != nil || db.state != "running" || !fenceSameAnchors(dbOriginal, db.anchor) || !fenceAllowedNetworks(dbOriginal, db, p.MaintenanceID, true) || (db.anchor.Restart != (fenceRestart{Name: "no"}) && db.anchor.Restart != dbOriginal.Restart) {
		return state, errComposeOfflineFence
	}
	bridge, exists, err := fenceFindNetwork(ctx, p.Request)
	if err != nil || (exists && bridge.ID != p.MaintenanceID) {
		return state, errComposeOfflineFence
	}
	state.MaintenanceAddress = sourceActivationAddress(db, p.MaintenanceID)
	state.OriginalAddress = sourceActivationAddress(db, dbOriginal.Networks[0].ID)
	if exists {
		for id := range bridge.Containers {
			if id != p.Request.DatabaseContainerID && id != stage {
				return state, errComposeOfflineFence
			}
		}
		_, dbMember := bridge.Containers[p.Request.DatabaseContainerID]
		_, stageMember := bridge.Containers[stage]
		if dbMember != (state.MaintenanceAddress != "") || (stageMember && stage == "") || (stage != "" && stageObservation.state == "running" && (!stageMember || !dbMember)) {
			return state, errComposeOfflineFence
		}
	} else if stage != "" || state.MaintenanceAddress != "" {
		return state, errComposeOfflineFence
	}
	state.Quarantined = exists && state.MaintenanceAddress != "" && state.OriginalAddress == "" && len(db.anchor.Networks) == 1 && writersStopped
	state.Restored = state.OriginalAddress != "" && state.MaintenanceAddress == "" && ordinaryExactNetworks(dbOriginal.Networks, db.anchor.Networks)
	return state, nil
}
