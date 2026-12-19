//go:build linux

package composerecovery

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/deploy"
)

func sourceRestoreNamespace(ctx context.Context, app *pgx.Conn, p sourceRestorePrepared, begin []byte) (digest [32]byte, resultErr error) {
	const file = "source-namespace-expectation.json"
	if p.checkBtrfsRoots(p.deployment()) != nil {
		return digest, errSourceRestore
	}
	intent, err := sourceRestoreReadNamespaceIntent(ctx, app, p, begin, file)
	if err != nil {
		return digest, err
	}
	if p.checkBtrfsRoots(p.deployment()) != nil || !sourceRestoreNamespaceProofMatches(p, intent) || intent.DeploymentID != p.Summary.Bundle.Identity.DeploymentID || !bytes.Equal(intent.RecoveryRequest, begin) {
		return digest, errSourceRestore
	}
	if sourceRestoreJoinNamespaceWorker(ctx, p) != nil {
		return digest, errSourceRestore
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if sourceRestoreJoinNamespaceWorker(cleanup, p) != nil {
			digest, resultErr = [32]byte{}, errSourceRestore
		}
	}()
	data := filepath.Join(p.deployment(), "data")
	args := []string{"create", "--pull=never", "--name", sourceRestoreRebindName(p), "--label", "houfeng.restore.operation=" + p.OperationID, "--label", "houfeng.restore.recovery=" + p.RecoveryID, "--restart=no", "--network", p.NetworkID, "--user", "0:0", "--cap-drop=ALL", "--cap-add=CHOWN", "--cap-add=DAC_OVERRIDE", "--cap-add=FOWNER", "--security-opt=no-new-privileges:true", "--read-only",
		"--mount", restoreDockerMount(filepath.Join(data, "attachments"), "/var/lib/houfeng/attachments", false),
		"--mount", restoreDockerMount(filepath.Join(data, "local-namespace-init"), "/var/lib/houfeng/local-namespace-init", false),
		"--mount", restoreDockerMount(filepath.Join(data, "secrets", "db-init", "postgres_bootstrap_password"), "/run/secrets/postgres_bootstrap_password", true),
		"--mount", restoreDockerMount(filepath.Join(p.directory(), file), "/run/houfeng-restore/"+file, true),
		"--entrypoint", "/usr/local/bin/houfeng-record-platform-admin", p.TargetImage,
		"deploy-restore-source-local-namespace", "--scope", "compose",
	}
	created, err := docker(ctx, args...)
	id := strings.TrimSpace(string(created))
	if err != nil || !sourceCaptureHashPattern.MatchString(id) {
		return digest, errSourceRestore
	}
	worker, err := sourceRestoreInspectRebindWorker(ctx, p, id)
	if err != nil || worker.State.Status != "created" {
		return digest, errSourceRestore
	}
	out, err := captureLimitedDocker(ctx, 4096, "start", "--attach", id)
	if err != nil {
		return digest, errSourceRestore
	}
	worker, err = sourceRestoreInspectRebindWorker(ctx, p, id)
	if err != nil || worker.State.Status != "exited" || worker.State.ExitCode != 0 {
		return digest, errSourceRestore
	}
	var result struct {
		NamespaceHandoffSHA256 string `json:"namespace_handoff_sha256"`
	}
	if json.Unmarshal(out, &result) != nil || !sourceCaptureHashPattern.MatchString(result.NamespaceHandoffSHA256) {
		return digest, errSourceRestore
	}
	canonical, err := json.Marshal(result)
	if err != nil || !bytes.Equal(out, append(canonical, '\n')) {
		return digest, errSourceRestore
	}
	n, err := hex.Decode(digest[:], []byte(result.NamespaceHandoffSHA256))
	if err != nil || n != len(digest) || digest == [32]byte{} {
		return [32]byte{}, errSourceRestore
	}
	return digest, nil
}

func sourceRestoreRebindName(p sourceRestorePrepared) string {
	return "houfeng-source-rebind-" + p.OperationID
}

type sourceRestoreRebindContainer struct {
	ID, Name, Image string
	Config          struct {
		Image, User     string
		Entrypoint, Cmd []string
		Labels          map[string]string
	}
	State struct {
		Status   string
		Running  bool
		ExitCode int
	}
	HostConfig struct {
		NetworkMode                                 string
		ReadonlyRootfs, Privileged, PublishAllPorts bool
		PidMode                                     string
		CapDrop, CapAdd, SecurityOpt, ExtraHosts    []string
		PortBindings                                map[string]json.RawMessage
		RestartPolicy                               struct{ Name string }
	}
	NetworkSettings struct {
		Networks map[string]struct{ NetworkID string }
		Ports    map[string][]json.RawMessage
	}
	Mounts []struct {
		Type, Source, Destination string
		RW                        bool
	}
}

// sourceRestoreInspectRebindWorker checks effect-capable mounts and the
// operation-owned isolated network before starting or stopping this worker.
func sourceRestoreInspectRebindWorker(ctx context.Context, p sourceRestorePrepared, id string) (sourceRestoreRebindContainer, error) {
	var zero sourceRestoreRebindContainer
	if ctx == nil || !sourceCaptureIDPattern.MatchString(p.OperationID) || !sourceCaptureIDPattern.MatchString(p.RecoveryID) || !sourceCaptureHashPattern.MatchString(id) || !sourceCaptureHashPattern.MatchString(p.NetworkID) || !immutableImagePattern.MatchString(p.TargetImage) || restoreInspectIsolation(ctx, p.DatabaseID, p.operation()) != nil {
		return zero, errSourceRestore
	}
	body, err := docker(ctx, "inspect", id)
	var cs []sourceRestoreRebindContainer
	if err != nil || json.Unmarshal(body, &cs) != nil || len(cs) != 1 {
		return zero, errSourceRestore
	}
	c := cs[0]
	if c.ID != id || c.Name != "/"+sourceRestoreRebindName(p) || c.Image != p.TargetImage || c.Config.Image != p.TargetImage || c.Config.User != "0:0" || c.Config.Labels["houfeng.restore.operation"] != p.OperationID || c.Config.Labels["houfeng.restore.recovery"] != p.RecoveryID ||
		!reflect.DeepEqual(c.Config.Entrypoint, []string{"/usr/local/bin/houfeng-record-platform-admin"}) || !reflect.DeepEqual(c.Config.Cmd, []string{"deploy-restore-source-local-namespace", "--scope", "compose"}) ||
		c.HostConfig.NetworkMode != p.NetworkID || !c.HostConfig.ReadonlyRootfs || c.HostConfig.Privileged || c.HostConfig.PublishAllPorts || c.HostConfig.PidMode != "" || c.HostConfig.RestartPolicy.Name != "no" || len(c.HostConfig.ExtraHosts) != 0 || len(c.HostConfig.PortBindings) != 0 ||
		!reflect.DeepEqual(c.HostConfig.CapDrop, []string{"ALL"}) || !sourceRestoreCapabilitiesMatch(c.HostConfig.CapAdd, "CHOWN", "DAC_OVERRIDE", "FOWNER") || !reflect.DeepEqual(c.HostConfig.SecurityOpt, []string{"no-new-privileges:true"}) ||
		(c.State.Status != "created" && c.State.Status != "running" && c.State.Status != "exited") || c.State.Running != (c.State.Status == "running") {
		return zero, errSourceRestore
	}
	for _, bindings := range c.NetworkSettings.Ports {
		if len(bindings) != 0 {
			return zero, errSourceRestore
		}
	}
	if len(c.NetworkSettings.Networks) != 1 {
		return zero, errSourceRestore
	}
	network, ok := c.NetworkSettings.Networks[p.Network]
	if !ok || (network.NetworkID != p.NetworkID && (c.State.Running || network.NetworkID != "")) {
		return zero, errSourceRestore
	}
	data := filepath.Join(p.deployment(), "data")
	want := map[string]struct {
		source string
		rw     bool
	}{
		"/var/lib/houfeng/attachments":                           {filepath.Join(data, "attachments"), true},
		"/var/lib/houfeng/local-namespace-init":                  {filepath.Join(data, "local-namespace-init"), true},
		"/run/secrets/postgres_bootstrap_password":               {filepath.Join(data, "secrets", "db-init", "postgres_bootstrap_password"), false},
		"/run/houfeng-restore/source-namespace-expectation.json": {filepath.Join(p.directory(), "source-namespace-expectation.json"), false},
	}
	if len(c.Mounts) != len(want) {
		return zero, errSourceRestore
	}
	for _, mount := range c.Mounts {
		w, ok := want[mount.Destination]
		if !ok || mount.Type != "bind" || mount.Source != w.source || mount.RW != w.rw {
			return zero, errSourceRestore
		}
		delete(want, mount.Destination)
	}
	body, err = docker(ctx, "network", "inspect", p.NetworkID)
	var networks []struct{ Containers map[string]json.RawMessage }
	if err != nil || json.Unmarshal(body, &networks) != nil || len(networks) != 1 {
		return zero, errSourceRestore
	}
	for member := range networks[0].Containers {
		if member != p.DatabaseID && member != id {
			return zero, errSourceRestore
		}
	}
	return c, nil
}

// Docker inspect can return the same capability names with a CAP_ prefix.
func sourceRestoreCapabilitiesMatch(observed []string, expected ...string) bool {
	if len(observed) != len(expected) {
		return false
	}
	for i, capability := range observed {
		if strings.TrimPrefix(capability, "CAP_") != expected[i] {
			return false
		}
	}
	return true
}

// sourceRestoreJoinNamespaceWorker settles a prior attempt before the isolated
// network and PGDATA can be admitted to the next controller. The DB watchdog
// remains responsible for stopping PostgreSQL and its former backends.
func sourceRestoreJoinNamespaceWorker(ctx context.Context, p sourceRestorePrepared) error {
	if ctx == nil || !sourceCaptureIDPattern.MatchString(p.OperationID) || !sourceCaptureIDPattern.MatchString(p.RecoveryID) {
		return errSourceRestore
	}
	id, err := sourceRestoreNamedResource(ctx, "container", sourceRestoreRebindName(p))
	if err != nil {
		return errSourceRestore
	}
	if id == "" {
		return nil
	}
	worker, err := sourceRestoreInspectRebindWorker(ctx, p, id)
	if err != nil {
		return errSourceRestore
	}
	if worker.State.Running {
		if _, err := docker(ctx, "stop", "--time", "10", id); err != nil {
			return errSourceRestore
		}
	}
	worker, err = sourceRestoreInspectRebindWorker(ctx, p, id)
	if err != nil || worker.State.Running {
		return errSourceRestore
	}
	if _, err := docker(ctx, "rm", id); err != nil {
		return errSourceRestore
	}
	remaining, err := sourceRestoreNamedResource(ctx, "container", sourceRestoreRebindName(p))
	if err != nil || remaining != "" {
		return errSourceRestore
	}
	return nil
}

func sourceRestoreNamespaceProofMatches(p sourceRestorePrepared, intent deploy.SourceRestoreNamespaceExpectation) bool {
	return intent.Btrfs == p.Btrfs.Binding && intent.Device == p.Btrfs.Device && intent.RootInode == p.Btrfs.AttachmentsInode
}

func sourceRestoreReadNamespaceIntent(ctx context.Context, app *pgx.Conn, p sourceRestorePrepared, begin []byte, name string) (deploy.SourceRestoreNamespaceExpectation, error) {
	var intent deploy.SourceRestoreNamespaceExpectation
	file := filepath.Join(p.directory(), name)
	exists, err := sourceRestoreFilePresent(file)
	if err != nil {
		return intent, errSourceRestore
	}
	if exists {
		body, err := readPrivateRecoveryFile(file, 1<<20)
		if err != nil || json.Unmarshal(body, &intent) != nil {
			return deploy.SourceRestoreNamespaceExpectation{}, errSourceRestore
		}
		canonical, err := json.Marshal(intent)
		if err != nil || !bytes.Equal(body, append(canonical, '\n')) || intent.Version != 1 || !sourceRestoreNamespaceProofMatches(p, intent) {
			return deploy.SourceRestoreNamespaceExpectation{}, errSourceRestore
		}
		return intent, nil
	}
	intent.Version = 1
	intent.Btrfs = p.Btrfs.Binding
	intent.Device = p.Btrfs.Device
	intent.RootInode = p.Btrfs.AttachmentsInode
	intent.DeploymentID = p.Summary.Bundle.Identity.DeploymentID
	intent.RecoveryRequest = begin
	if err := app.QueryRow(ctx, `select namespace_id::text,current_incarnation_id::text,provision_request_id::text
		from public.local_blob_namespaces where root_path='/var/lib/houfeng/attachments' and source_recovery_id is null`).Scan(
		&intent.NamespaceID, &intent.PreviousIncarnationID, &intent.PreviousRequestID); err != nil {
		return deploy.SourceRestoreNamespaceExpectation{}, errSourceRestore
	}
	intent.IncarnationID, err = restoreNewUUID()
	if err != nil {
		return deploy.SourceRestoreNamespaceExpectation{}, errSourceRestore
	}
	intent.RequestID, err = restoreNewUUID()
	if err != nil || restoreWriteJSON(p.directory(), name, intent, 0400) != nil {
		return deploy.SourceRestoreNamespaceExpectation{}, errSourceRestore
	}
	return intent, nil
}
