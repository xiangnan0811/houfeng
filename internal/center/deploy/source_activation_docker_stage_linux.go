//go:build linux

package deploy

import (
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"reflect"
	"strings"
	"time"
)

type sourceActivationStageInspect struct {
	ID     string `json:"Id"`
	Name   string `json:"Name"`
	Image  string `json:"Image"`
	Config struct {
		Image       string   `json:"Image"`
		User        string   `json:"User"`
		Entrypoint  []string `json:"Entrypoint"`
		Cmd         []string `json:"Cmd"`
		Healthcheck struct {
			Test        []string `json:"Test"`
			Interval    int64    `json:"Interval"`
			Timeout     int64    `json:"Timeout"`
			Retries     int      `json:"Retries"`
			StartPeriod int64    `json:"StartPeriod"`
		} `json:"Healthcheck"`
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
	HostConfig struct {
		NetworkMode    string                     `json:"NetworkMode"`
		ReadonlyRootfs bool                       `json:"ReadonlyRootfs"`
		RestartPolicy  fenceRestart               `json:"RestartPolicy"`
		CapDrop        []string                   `json:"CapDrop"`
		GroupAdd       []string                   `json:"GroupAdd"`
		SecurityOpt    []string                   `json:"SecurityOpt"`
		ExtraHosts     []string                   `json:"ExtraHosts"`
		PortBindings   map[string]json.RawMessage `json:"PortBindings"`
		Tmpfs          map[string]string          `json:"Tmpfs"`
	} `json:"HostConfig"`
	Mounts []fenceRuntimeMount `json:"Mounts"`
}

func (p sourceActivationDockerPlan) findStage(ctx context.Context) (string, fenceObservation, error) {
	var zero fenceObservation
	body, err := fenceDocker(ctx, "ps", "-a", "--no-trunc", "--filter", "name=^/"+p.StageName+"$", "--format", "{{.ID}}")
	if err != nil {
		return "", zero, errComposeOfflineFence
	}
	ids := strings.Fields(string(body))
	if len(ids) == 0 {
		return "", zero, nil
	}
	if len(ids) != 1 || !fenceID.MatchString(ids[0]) {
		return "", zero, errComposeOfflineFence
	}
	var records []sourceActivationStageInspect
	body, err = fenceDocker(ctx, "inspect", ids[0])
	if err != nil || json.Unmarshal(body, &records) != nil || len(records) != 1 {
		return "", zero, errComposeOfflineFence
	}
	x := records[0]
	if x.ID != ids[0] || x.Name != "/"+p.StageName || x.Image != p.ImageID || x.Config.Image != p.ImageID || x.Config.User != "10002:10002" || !reflect.DeepEqual(x.Config.Entrypoint, []string{"/usr/local/bin/houfeng-record-platform-admin"}) || !reflect.DeepEqual(x.Config.Cmd, []string{"record-authority", "--scope", "compose"}) || x.Config.Labels["houfeng.source.activation"] != p.TargetSHA256 || x.HostConfig.NetworkMode != p.MaintenanceID || !x.HostConfig.ReadonlyRootfs || x.HostConfig.RestartPolicy != (fenceRestart{Name: "no"}) || !reflect.DeepEqual(x.HostConfig.CapDrop, []string{"ALL"}) || !reflect.DeepEqual(x.HostConfig.GroupAdd, []string{"10001"}) || !reflect.DeepEqual(x.HostConfig.SecurityOpt, []string{"no-new-privileges:true"}) || len(x.HostConfig.PortBindings) != 0 || len(x.HostConfig.ExtraHosts) != 1 || !strings.HasPrefix(x.HostConfig.ExtraHosts[0], "db:") || net.ParseIP(strings.TrimPrefix(x.HostConfig.ExtraHosts[0], "db:")) == nil {
		return "", zero, errComposeOfflineFence
	}
	if !reflect.DeepEqual(x.Config.Healthcheck.Test, []string{"CMD-SHELL", "curl --fail --silent --show-error http://127.0.0.1:16002/healthz"}) || x.Config.Healthcheck.Interval != int64(10*time.Second) || x.Config.Healthcheck.Timeout != int64(5*time.Second) || x.Config.Healthcheck.Retries != 12 || x.Config.Healthcheck.StartPeriod != int64(10*time.Second) || len(x.HostConfig.Tmpfs) != 1 || x.HostConfig.Tmpfs["/var/lib/houfeng/secrets"] != "rw,size=4096,mode=000" {
		return "", zero, errComposeOfflineFence
	}
	wanted := map[string]struct {
		source string
		rw     bool
	}{
		"/var/lib/houfeng":             {filepath.Join(p.Request.WorkingDirectory, "data"), false},
		"/var/lib/houfeng-maintenance": {filepath.Join(p.Request.WorkingDirectory, "maintenance"), true},
	}
	if len(x.Mounts) != len(wanted) {
		return "", zero, errComposeOfflineFence
	}
	for _, m := range x.Mounts {
		w, ok := wanted[m.Destination]
		if !ok || m.Type != "bind" || m.Source != w.source || m.RW == nil || *m.RW != w.rw {
			return "", zero, errComposeOfflineFence
		}
		delete(wanted, m.Destination)
	}
	o, err := fenceInspect(ctx, ids[0])
	if err != nil || o.published || o.scheduler || len(o.anchor.Networks) > 1 || (len(o.anchor.Networks) == 1 && o.anchor.Networks[0].ID != p.MaintenanceID) || (o.state != "created" && o.state != "exited" && o.state != "running") {
		return "", zero, errComposeOfflineFence
	}
	return ids[0], o, nil
}

func (p sourceActivationDockerPlan) stage(ctx context.Context, e SourceActivationEvidence) (string, error) {
	state, err := p.observe(ctx, e)
	if err != nil || !state.Quarantined || state.MaintenanceAddress == "" || p.verifyRecipe() != nil {
		return "", errComposeOfflineFence
	}
	id, current, err := p.findStage(ctx)
	if err != nil {
		return "", errComposeOfflineFence
	}
	if id == "" {
		out, err := fenceDocker(ctx, "create", "--pull", "never", "--name", p.StageName, "--label", "houfeng.source.activation="+p.TargetSHA256, "--network", p.MaintenanceID, "--add-host", "db:"+state.MaintenanceAddress, "--restart", "no", "--read-only", "--user", "10002:10002", "--group-add", "10001", "--cap-drop", "ALL", "--security-opt", "no-new-privileges:true", "--mount", "type=bind,src="+filepath.Join(p.Request.WorkingDirectory, "data")+",dst=/var/lib/houfeng,readonly", "--mount", "type=bind,src="+filepath.Join(p.Request.WorkingDirectory, "maintenance")+",dst=/var/lib/houfeng-maintenance", "--tmpfs", "/var/lib/houfeng/secrets:rw,size=4096,mode=000", "--health-cmd", "curl --fail --silent --show-error http://127.0.0.1:16002/healthz", "--health-interval", "10s", "--health-timeout", "5s", "--health-retries", "12", "--health-start-period", "10s", "--entrypoint", "/usr/local/bin/houfeng-record-platform-admin", p.ImageID, "record-authority", "--scope", "compose")
		if err != nil || !fenceID.MatchString(strings.TrimSpace(string(out))) {
			return "", errComposeOfflineFence
		}
		id, current, err = p.findStage(ctx)
		if err != nil || id != strings.TrimSpace(string(out)) || current.state != "created" {
			return "", errComposeOfflineFence
		}
	}
	hosts, err := fenceDocker(ctx, "inspect", "--format", "{{json .HostConfig.ExtraHosts}}", id)
	var extraHosts []string
	if err != nil || json.Unmarshal(hosts, &extraHosts) != nil || !reflect.DeepEqual(extraHosts, []string{"db:" + state.MaintenanceAddress}) {
		return "", errComposeOfflineFence
	}
	if current.state != "running" {
		if current.state != "created" {
			return "", errComposeOfflineFence
		}
		if _, err := fenceDocker(ctx, "start", id); err != nil {
			return "", errComposeOfflineFence
		}
	}
	id2, current, err := p.findStage(ctx)
	if err != nil || id2 != id || current.state != "running" {
		return "", errComposeOfflineFence
	}
	return id, nil
}

func (p sourceActivationDockerPlan) stopStage(ctx context.Context, e SourceActivationEvidence) error {
	if !p.valid(e) {
		return errComposeOfflineFence
	}
	id, o, err := p.findStage(ctx)
	if err != nil || id == "" {
		return err
	}
	if o.state == "running" {
		if _, err := fenceDocker(ctx, "stop", id); err != nil {
			return errComposeOfflineFence
		}
	}
	id2, o, err := p.findStage(ctx)
	if err != nil || id2 != id || (o.state != "exited" && o.state != "created") {
		return errComposeOfflineFence
	}
	if _, err := fenceDocker(ctx, "rm", id); err != nil {
		return errComposeOfflineFence
	}
	id2, _, err = p.findStage(ctx)
	if err != nil || id2 != "" {
		return errComposeOfflineFence
	}
	return nil
}
