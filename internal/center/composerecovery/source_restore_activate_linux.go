//go:build linux

package composerecovery

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/jackc/pgx/v5"
	"golang.org/x/sys/unix"
)

var errSourceRestorePublish = errors.New("source restore publication failed or is uncertain")

// sourceRestoreVerifyCompleted independently checks the exact completed W2
// enrollment and sealed APP recovery/role state against the supplied root.
type sourceRestoreVerifyCompleted func(context.Context, *pgx.Conn, sourceRestorePrepared, string) error

type sourceRestorePublication struct {
	Version   int                   `json:"version"`
	Prepared  sourceRestorePrepared `json:"prepared"`
	Inventory string                `json:"inventory_sha256"`
}

// sourceRestoreRecord reads a root-private, canonical record. An absent record
// is distinct from an unreadable or noncanonical record.
func sourceRestoreRecord(path string, value any) (bool, error) {
	body, err := readPrivateRecoveryFile(path, 1<<20)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, errSourceRestorePublish
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if decoder.Decode(value) != nil {
		return false, errSourceRestorePublish
	}
	canonical, err := json.Marshal(value)
	if err != nil || !bytes.Equal(append(canonical, '\n'), body) {
		return false, errSourceRestorePublish
	}
	return true, nil
}

// sourceRestoreRecordOnce never replaces an existing record, including a
// record from an interrupted invocation or another request.
func sourceRestoreRecordOnce(dir, name string, value any) error {
	body, err := json.Marshal(value)
	if err != nil {
		return errSourceRestorePublish
	}
	body = append(body, '\n')
	f, err := os.CreateTemp(dir, ".source-publication-")
	if err != nil {
		return errSourceRestorePublish
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if f.Chmod(0600) != nil {
		f.Close()
		return errSourceRestorePublish
	}
	_, err = f.Write(body)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return errSourceRestorePublish
	}
	err = unix.Renameat2(unix.AT_FDCWD, tmp, unix.AT_FDCWD, filepath.Join(dir, name), unix.RENAME_NOREPLACE)
	if err != nil && !errors.Is(err, unix.EEXIST) {
		return errSourceRestorePublish
	}
	actual, err := readPrivateRecoveryFile(filepath.Join(dir, name), 1<<20)
	if err != nil || !bytes.Equal(actual, body) || restoreSyncDir(dir) != nil {
		return errSourceRestorePublish
	}
	return nil
}

func sourceRestoreResourceExists(ctx context.Context, kind, id string) (bool, error) {
	if !sourceCaptureHashPattern.MatchString(id) {
		return false, errSourceRestorePublish
	}
	args := []string{"container", "ls", "-aq", "--no-trunc", "--filter", "id=" + id}
	if kind == "network" {
		args = []string{"network", "ls", "-q", "--no-trunc", "--filter", "id=" + id}
	} else if kind != "container" {
		return false, errSourceRestorePublish
	}
	out, err := docker(ctx, args...)
	if err != nil {
		return false, errSourceRestorePublish
	}
	ids := strings.Fields(string(out))
	if len(ids) == 0 {
		return false, nil
	}
	if len(ids) != 1 || ids[0] != id {
		return false, errSourceRestorePublish
	}
	return true, nil
}

func sourceRestorePostgresAnchor(root string, p sourceRestorePrepared) error {
	if !p.validIdentity() {
		return errSourceRestorePublish
	}
	if p.Version == 2 {
		if p.checkBtrfsRoots(root) != nil {
			return errSourceRestorePublish
		}
		return nil
	}
	var st unix.Stat_t
	if unix.Lstat(filepath.Join(root, "data", "postgres"), &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR || uint64(st.Dev) != p.PostgresDevice || st.Ino != p.PostgresInode {
		return errSourceRestorePublish
	}
	return nil
}

// sourceRestorePublish commits only after the exact private APP and completed
// W2 state have been checked, PostgreSQL has stopped, and an inventory has been
// synced. Its durable intent precedes removal of the disposable container; the
// inventory and inode anchor permit an interrupted rename to be finished.
// The caller serializes this operation with all other work on the target.
func sourceRestorePublish(ctx context.Context, p sourceRestorePrepared, verify sourceRestoreVerifyCompleted) error {
	if ctx == nil || ctx.Err() != nil || verify == nil || privateRecoveryDirectory(p.directory()) != nil || checkLocalDocker(ctx) != nil || sourceRestoreImages(ctx, p.Summary, p.TargetImage) != nil {
		return errSourceRestorePublish
	}
	var prepared sourceRestorePrepared
	ok, err := sourceRestoreRecord(filepath.Join(p.directory(), "prepared.json"), &prepared)
	if err != nil || !ok || !reflect.DeepEqual(prepared, p) || p.RecoveryID == "" || !sourceCaptureIDPattern.MatchString(p.OperationID) || p.Network != "houfeng-source-restore-"+p.OperationID || p.Database != "houfeng-source-restore-db-"+p.OperationID || restoreNoProjectResources(ctx, p.Project) != nil {
		return errSourceRestorePublish
	}
	intentPath := filepath.Join(p.directory(), "publication-intent.json")
	var intent sourceRestorePublication
	ok, err = sourceRestoreRecord(intentPath, &intent)
	if err != nil {
		return errSourceRestorePublish
	}
	if !ok {
		if restoreEmptyTarget(p.Target) != nil || restoreCheckStopped(ctx, p.operation()) != nil || restoreInspectIsolation(ctx, p.DatabaseID, p.operation()) != nil || sourceRestoreNetwork(ctx, p, false) != nil || sourceRestoreMounts(ctx, p, false) != nil {
			return errSourceRestorePublish
		}
		watchdog, err := restoreStartWatchdog(p.DatabaseID, p.OperationID)
		if err != nil {
			return errSourceRestorePublish
		}
		defer watchdog.stop()
		if restoreWaitDatabase(ctx, p.DatabaseID) != nil {
			return errSourceRestorePublish
		}
		conn, err := sourceRestoreConnection(ctx, p)
		if err != nil {
			return errSourceRestorePublish
		}
		physical, checkErr := sourceRestorePhysical(ctx, conn, p)
		if checkErr == nil && physical == p.Application {
			checkErr = verify(ctx, conn, p, p.deployment())
		} else {
			checkErr = errSourceRestorePublish
		}
		closeErr := conn.Close(context.Background())
		if checkErr != nil || closeErr != nil || watchdog.stop() != nil || restoreCheckStopped(ctx, p.operation()) != nil || sourceRestoreMounts(ctx, p, false) != nil || sourceRestoreNetwork(ctx, p, false) != nil {
			return errSourceRestorePublish
		}
		if restoreSyncDir(filepath.Join(p.deployment(), "data")) != nil || restoreSyncDir(p.deployment()) != nil {
			return errSourceRestorePublish
		}
		inventory, err := restoreSealInventory(ctx, p.directory(), p.deployment(), restoreInventoryOptions{sourceAttachments: true, protected: &p})
		if err != nil {
			return errSourceRestorePublish
		}
		intent = sourceRestorePublication{Version: 1, Prepared: p, Inventory: inventory}
		if sourceRestoreRecordOnce(p.directory(), "publication-intent.json", intent) != nil {
			return errSourceRestorePublish
		}
	}
	if intent.Version != 1 || !reflect.DeepEqual(intent.Prepared, p) || !sourceCaptureHashPattern.MatchString(intent.Inventory) {
		return errSourceRestorePublish
	}
	root := p.deployment()
	_, stageErr := os.Lstat(root)
	if errors.Is(stageErr, os.ErrNotExist) {
		root = p.Target
	} else if stageErr != nil || restoreEmptyTarget(p.Target) != nil {
		return errSourceRestorePublish
	}
	if sourceRestorePostgresAnchor(root, p) != nil || sourceRestoreCheckPublicationInventory(ctx, p, root, intent.Inventory) != nil {
		return errSourceRestorePublish
	}
	container, err := sourceRestoreResourceExists(ctx, "container", p.DatabaseID)
	if err != nil {
		return errSourceRestorePublish
	}
	network, err := sourceRestoreResourceExists(ctx, "network", p.NetworkID)
	if err != nil {
		return errSourceRestorePublish
	}
	if container {
		if root != p.deployment() || !network || restoreCheckStopped(ctx, p.operation()) != nil || restoreInspectIsolation(ctx, p.DatabaseID, p.operation()) != nil || sourceRestoreMounts(ctx, p, false) != nil || sourceRestoreNetwork(ctx, p, false) != nil {
			return errSourceRestorePublish
		}
		if _, err := docker(ctx, "container", "rm", p.DatabaseID); err != nil {
			return errSourceRestorePublish
		}
	}
	if network {
		// Inspecting isolation before removal proves the network's ID, label and
		// internal setting. If the DB was already removed, corroborate them here.
		body, err := docker(ctx, "network", "inspect", p.NetworkID)
		var nets []struct {
			ID         string                     `json:"Id"`
			Internal   bool                       `json:"Internal"`
			Labels     map[string]string          `json:"Labels"`
			Containers map[string]json.RawMessage `json:"Containers"`
		}
		if err != nil || json.Unmarshal(body, &nets) != nil || len(nets) != 1 || nets[0].ID != p.NetworkID || !nets[0].Internal || nets[0].Labels["houfeng.restore.operation"] != p.OperationID || len(nets[0].Containers) != 0 {
			return errSourceRestorePublish
		}
		if _, err := docker(ctx, "network", "rm", p.NetworkID); err != nil {
			return errSourceRestorePublish
		}
	}
	// Recheck W2 and APP after any interruption, including one after the
	// original container was removed, before publishing or acknowledging it.
	if sourceRestoreVerifyRoot(ctx, p, root, intent, verify) != nil {
		return errSourceRestorePublish
	}
	if root == p.deployment() {
		if _, err := os.Lstat(p.Target); err == nil {
			if restoreEmptyTarget(p.Target) != nil || os.Remove(p.Target) != nil {
				return errSourceRestorePublish
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return errSourceRestorePublish
		}
		if unix.Renameat2(unix.AT_FDCWD, root, unix.AT_FDCWD, p.Target, unix.RENAME_NOREPLACE) != nil {
			return errSourceRestorePublish
		}
	}
	if restoreSyncDir(filepath.Join(p.directory(), "bundle")) != nil || restoreSyncDir(filepath.Dir(p.Target)) != nil || sourceRestorePostgresAnchor(p.Target, p) != nil || sourceRestoreCheckPublicationInventory(ctx, p, p.Target, intent.Inventory) != nil || sourceRestoreRecordOnce(p.directory(), "publication-receipt.json", intent) != nil {
		return errSourceRestorePublish
	}
	return nil
}

type sourceRestoreAttachmentLinks map[sourceLinkIdentity]uint8

func (links *sourceRestoreAttachmentLinks) observe(entry restoreInventoryEntry) bool {
	name, ok := strings.CutPrefix(entry.Path, "deployment/data/attachments/sha256/")
	obligation, hasVersion := strings.CutPrefix(string(entry.Xattrs["user.houfeng.blob-materialization"]), "local-v2-")
	if !ok || !hasVersion || !sourceLinkObligation.MatchString(obligation) {
		return false
	}
	var member uint8
	switch name {
	case ".blob-tmp-" + obligation:
		member = 1
	case entry.SHA256:
		member = 2
	default:
		return false
	}
	if *links == nil {
		*links = make(sourceRestoreAttachmentLinks)
	}
	key := sourceLinkIdentity{device: entry.Device, inode: entry.Inode}
	if (*links)[key]&member != 0 {
		return false
	}
	(*links)[key] |= member
	return true
}

func (links sourceRestoreAttachmentLinks) complete() bool {
	for _, members := range links {
		if members != 3 {
			return false
		}
	}
	return true
}

// The authenticated stopped tree is the reference for replay. PostgreSQL is
// checked independently. Once writers could have started, the actual active
// namespace and scanner own their mutable contents.
func sourceRestoreSkipInventory(path string, writers bool) bool {
	return path == "deployment/data/postgres" || strings.HasPrefix(path, "deployment/data/postgres/") ||
		writers && (path == "deployment/data/clamav" || strings.HasPrefix(path, "deployment/data/clamav/") || strings.HasPrefix(path, "deployment/data/attachments/"))
}

type sourceRestoreInventoryFilter struct {
	hash    io.Writer
	pending []byte
	writers bool
}

func (f *sourceRestoreInventoryFilter) Write(body []byte) (int, error) {
	n := len(body)
	f.pending = append(f.pending, body...)
	for {
		i := bytes.IndexByte(f.pending, '\n')
		if i < 0 {
			if len(f.pending) > 16<<20 {
				return 0, errSourceRestorePublish
			}
			return n, nil
		}
		line := f.pending[:i+1]
		var entry struct {
			Path string `json:"path"`
		}
		if json.Unmarshal(line, &entry) != nil || entry.Path == "" {
			return 0, errSourceRestorePublish
		}
		if !sourceRestoreSkipInventory(entry.Path, f.writers) {
			if f.writers && (entry.Path == "deployment/data" || entry.Path == "deployment/data/attachments") {
				var directory restoreInventoryEntry
				if json.Unmarshal(line, &directory) != nil {
					return 0, errSourceRestorePublish
				}
				directory.Mtime, directory.Ctime = [2]int64{}, nil
				if err := json.NewEncoder(f.hash).Encode(directory); err != nil {
					return 0, err
				}
			} else if _, err := f.hash.Write(line); err != nil {
				return 0, err
			}
		}
		f.pending = f.pending[i+1:]
	}
}

func sourceRestoreVerifyFilteredInventory(ctx context.Context, p sourceRestorePrepared, root, expected string, writers bool) error {
	if p.checkBtrfsRoots(root) != nil {
		return errSourceRestorePublish
	}
	f, before, err := backupOpenSource(filepath.Join(p.directory(), "inventory.jsonl"), unix.O_RDONLY)
	if err != nil {
		return errSourceRestorePublish
	}
	defer f.Close()
	if before.Mode&unix.S_IFMT != unix.S_IFREG || before.Mode&0777 != 0600 || before.Uid != 0 || before.Gid != 0 || before.Nlink != 1 {
		return errSourceRestorePublish
	}
	whole, original := sha256.New(), sha256.New()
	filter := &sourceRestoreInventoryFilter{hash: original, writers: writers}
	if _, err := io.Copy(io.MultiWriter(whole, filter), backupContextReader{ctx: ctx, reader: f}); err != nil || len(filter.pending) != 0 {
		return errSourceRestorePublish
	}
	var after unix.Stat_t
	if unix.Fstat(int(f.Fd()), &after) != nil || backupTreeStat(before) != backupTreeStat(after) || hex.EncodeToString(whole.Sum(nil)) != expected {
		return errSourceRestorePublish
	}
	options := restoreInventoryOptions{sourceAttachments: true, protected: &p, skip: func(path string) bool {
		return sourceRestoreSkipInventory(path, writers)
	}}
	for range 2 {
		current := sha256.New()
		check := &sourceRestoreInventoryFilter{hash: current, writers: writers}
		if restoreInventory(ctx, p.directory(), root, check, options) != nil || len(check.pending) != 0 || !bytes.Equal(original.Sum(nil), current.Sum(nil)) {
			return errSourceRestorePublish
		}
	}
	return nil
}

func sourceRestoreNonPostgresInventory(ctx context.Context, p sourceRestorePrepared, root, expected string) error {
	return sourceRestoreVerifyFilteredInventory(ctx, p, root, expected, false)
}

func sourceRestoreCheckActivationInventory(ctx context.Context, p sourceRestorePrepared, root, expected string, writers bool) error {
	if writers {
		return sourceRestoreVerifyFilteredInventory(ctx, p, root, expected, true)
	}
	return sourceRestoreCheckPublicationInventory(ctx, p, root, expected)
}

func sourceRestoreCheckPublicationInventory(ctx context.Context, p sourceRestorePrepared, root, expected string) error {
	var record sourceRestorePublication
	ok, err := sourceRestoreRecord(filepath.Join(p.directory(), "verify-intent.json"), &record)
	if err != nil {
		return errSourceRestorePublish
	}
	if !ok {
		return restoreVerifyInventory(ctx, p.directory(), root, expected, restoreInventoryOptions{sourceAttachments: true, protected: &p})
	}
	if record.Version != 1 || !reflect.DeepEqual(record.Prepared, p) || record.Inventory != expected {
		return errSourceRestorePublish
	}
	return sourceRestoreNonPostgresInventory(ctx, p, root, expected)
}

func sourceRestoreNamedResource(ctx context.Context, kind, name string) (string, error) {
	args := []string{"container", "ls", "-aq", "--no-trunc", "--filter", "name=^/" + name + "$"}
	if kind == "network" {
		args = []string{"network", "ls", "-q", "--no-trunc", "--filter", "name=^" + name + "$"}
	}
	out, err := docker(ctx, args...)
	if err != nil {
		return "", errSourceRestorePublish
	}
	ids := strings.Fields(string(out))
	if len(ids) == 0 {
		return "", nil
	}
	if len(ids) != 1 || !sourceCaptureHashPattern.MatchString(ids[0]) {
		return "", errSourceRestorePublish
	}
	return ids[0], nil
}

// sourceRestorePublishedDB checks the exact private network, container, bind
// mounts, image, process and PGDATA inode before any connection is accepted.
func sourceRestorePublishedDB(ctx context.Context, p sourceRestorePrepared, root, network, database, networkID, databaseID string, running bool) (string, error) {
	body, err := docker(ctx, "network", "inspect", networkID)
	var nets []struct {
		ID         string                     `json:"Id"`
		Name       string                     `json:"Name"`
		Internal   bool                       `json:"Internal"`
		Labels     map[string]string          `json:"Labels"`
		Containers map[string]json.RawMessage `json:"Containers"`
	}
	if err != nil || json.Unmarshal(body, &nets) != nil || len(nets) != 1 || nets[0].ID != networkID || nets[0].Name != network || !nets[0].Internal || nets[0].Labels["houfeng.restore.operation"] != p.OperationID {
		return "", errSourceRestorePublish
	}
	if running {
		if len(nets[0].Containers) != 1 || nets[0].Containers[databaseID] == nil {
			return "", errSourceRestorePublish
		}
	} else if len(nets[0].Containers) != 0 {
		return "", errSourceRestorePublish
	}
	body, err = docker(ctx, "inspect", databaseID)
	var cs []struct {
		ID     string `json:"Id"`
		Name   string `json:"Name"`
		Image  string `json:"Image"`
		Config struct {
			Labels               map[string]string `json:"Labels"`
			Entrypoint, Cmd, Env []string
			User                 string
		} `json:"Config"`
		State struct {
			Running bool `json:"Running"`
			Pid     int  `json:"Pid"`
		} `json:"State"`
		HostConfig struct {
			PortBindings  map[string]json.RawMessage `json:"PortBindings"`
			RestartPolicy struct {
				Name string `json:"Name"`
			} `json:"RestartPolicy"`
			Privileged bool     `json:"Privileged"`
			PidMode    string   `json:"PidMode"`
			CapAdd     []string `json:"CapAdd"`
			ExtraHosts []string `json:"ExtraHosts"`
		} `json:"HostConfig"`
		NetworkSettings struct {
			Networks map[string]struct {
				IPAddress string `json:"IPAddress"`
			} `json:"Networks"`
		} `json:"NetworkSettings"`
		Mounts []struct {
			Type, Source, Destination string
			RW                        bool
		} `json:"Mounts"`
	}
	if err != nil || json.Unmarshal(body, &cs) != nil || len(cs) != 1 {
		return "", errSourceRestorePublish
	}
	c := cs[0]
	imageBody, imageErr := docker(ctx, "image", "inspect", p.Summary.Bundle.Identity.DatabaseImage)
	var images []struct {
		Config struct {
			Entrypoint, Cmd, Env []string
			User                 string
		} `json:"Config"`
	}
	if imageErr != nil || json.Unmarshal(imageBody, &images) != nil || len(images) != 1 || !reflect.DeepEqual(c.Config.Entrypoint, images[0].Config.Entrypoint) || !reflect.DeepEqual(c.Config.Cmd, images[0].Config.Cmd) || c.Config.User != images[0].Config.User || c.HostConfig.Privileged || c.HostConfig.PidMode != "" || len(c.HostConfig.CapAdd) != 0 || len(c.HostConfig.ExtraHosts) != 0 {
		return "", errSourceRestorePublish
	}
	imageEnv := make(map[string]string, len(images[0].Config.Env)+3)
	for _, item := range images[0].Config.Env {
		key, value, ok := strings.Cut(item, "=")
		if !ok || key == "" {
			return "", errSourceRestorePublish
		}
		imageEnv[key] = value
	}
	imageEnv["POSTGRES_USER"], imageEnv["POSTGRES_DB"], imageEnv["POSTGRES_PASSWORD_FILE"] = "postgres", "postgres", "/run/secrets/postgres_bootstrap_password"
	observedEnv := make(map[string]string, len(c.Config.Env))
	for _, item := range c.Config.Env {
		key, value, ok := strings.Cut(item, "=")
		if !ok || key == "" {
			return "", errSourceRestorePublish
		}
		if _, exists := observedEnv[key]; exists {
			return "", errSourceRestorePublish
		}
		observedEnv[key] = value
	}
	if !reflect.DeepEqual(observedEnv, imageEnv) {
		return "", errSourceRestorePublish
	}
	if c.ID != databaseID || c.Name != "/"+database || c.Image != p.Summary.Bundle.Identity.DatabaseImage || c.Config.Labels["houfeng.restore.operation"] != p.OperationID || len(c.HostConfig.PortBindings) != 0 || c.HostConfig.RestartPolicy.Name != "no" || c.State.Running != running || len(c.NetworkSettings.Networks) != 1 || sourceRestorePostgresAnchor(root, p) != nil {
		return "", errSourceRestorePublish
	}
	address, exists := c.NetworkSettings.Networks[network]
	if !exists || (running && (c.State.Pid <= 0 || net.ParseIP(address.IPAddress) == nil)) {
		return "", errSourceRestorePublish
	}
	want := map[string]struct {
		source string
		rw     bool
	}{
		"/var/lib/postgresql/data":                 {filepath.Join(root, "data", "postgres"), true},
		"/run/secrets/postgres_bootstrap_password": {filepath.Join(root, "data", "secrets", "db-init", "postgres_bootstrap_password"), false},
	}
	if len(c.Mounts) != len(want) {
		return "", errSourceRestorePublish
	}
	for _, m := range c.Mounts {
		w, ok := want[m.Destination]
		if !ok || m.Type != "bind" || m.Source != w.source || m.RW != w.rw {
			return "", errSourceRestorePublish
		}
		delete(want, m.Destination)
	}
	if running {
		var host, mounted unix.Stat_t
		if unix.Lstat(filepath.Join(root, "data", "postgres"), &host) != nil || unix.Stat(fmt.Sprintf("/proc/%d/root/var/lib/postgresql/data", c.State.Pid), &mounted) != nil || host.Dev != mounted.Dev || host.Ino != mounted.Ino {
			return "", errSourceRestorePublish
		}
	}
	return address.IPAddress, nil
}

// sourceRestoreVerifyPublished independently reopens the exact completed APP
// on an internal network with no published port and calls the W2/APP verifier.
// A durable verification intent permits restart after PostgreSQL changes its
// own files; all other original inventory remains pinned for every replay.
func sourceRestoreVerifyPublished(ctx context.Context, p sourceRestorePrepared, verify sourceRestoreVerifyCompleted) error {
	if ctx == nil || ctx.Err() != nil || verify == nil || checkLocalDocker(ctx) != nil || privateRecoveryDirectory(p.directory()) != nil || restoreNoProjectResources(ctx, p.Project) != nil || sourceRestoreImages(ctx, p.Summary, p.TargetImage) != nil {
		return errSourceRestorePublish
	}
	var intent, receipt sourceRestorePublication
	ok, err := sourceRestoreRecord(filepath.Join(p.directory(), "publication-intent.json"), &intent)
	if err != nil || !ok || intent.Version != 1 || !reflect.DeepEqual(intent.Prepared, p) || !sourceCaptureHashPattern.MatchString(intent.Inventory) {
		return errSourceRestorePublish
	}
	ok, err = sourceRestoreRecord(filepath.Join(p.directory(), "publication-receipt.json"), &receipt)
	if err != nil || !ok || !reflect.DeepEqual(receipt, intent) || sourceRestorePostgresAnchor(p.Target, p) != nil || sourceRestoreCheckPublicationInventory(ctx, p, p.Target, intent.Inventory) != nil {
		return errSourceRestorePublish
	}
	return sourceRestoreVerifyRoot(ctx, p, p.Target, intent, verify)
}

func sourceRestoreVerifyRoot(ctx context.Context, p sourceRestorePrepared, root string, intent sourceRestorePublication, verify sourceRestoreVerifyCompleted) error {
	if sourceRestorePostgresAnchor(root, p) != nil || sourceRestoreCheckPublicationInventory(ctx, p, root, intent.Inventory) != nil {
		return errSourceRestorePublish
	}
	if sourceRestoreRecordOnce(p.directory(), "verify-intent.json", intent) != nil {
		return errSourceRestorePublish
	}
	network, database := "houfeng-source-verify-"+p.OperationID, "houfeng-source-verify-db-"+p.OperationID
	networkID, err := sourceRestoreNamedResource(ctx, "network", network)
	if err != nil {
		return errSourceRestorePublish
	}
	if networkID == "" {
		out, err := docker(ctx, "network", "create", "--internal", "--label", "houfeng.restore.operation="+p.OperationID, network)
		if err != nil {
			return errSourceRestorePublish
		}
		networkID = strings.TrimSpace(string(out))
	}
	if !sourceCaptureHashPattern.MatchString(networkID) {
		return errSourceRestorePublish
	}
	databaseID, err := sourceRestoreNamedResource(ctx, "container", database)
	if err != nil {
		return errSourceRestorePublish
	}
	if databaseID == "" {
		out, err := docker(ctx, "create", "--pull=never", "--name", database, "--label", "houfeng.restore.operation="+p.OperationID, "--restart=no", "--network", network, "--network-alias", "db", "--mount", restoreDockerMount(filepath.Join(root, "data", "postgres"), "/var/lib/postgresql/data", false), "--mount", restoreDockerMount(filepath.Join(root, "data", "secrets", "db-init", "postgres_bootstrap_password"), "/run/secrets/postgres_bootstrap_password", true), "-e", "POSTGRES_USER=postgres", "-e", "POSTGRES_DB=postgres", "-e", "POSTGRES_PASSWORD_FILE=/run/secrets/postgres_bootstrap_password", p.Summary.Bundle.Identity.DatabaseImage)
		if err != nil {
			return errSourceRestorePublish
		}
		databaseID = strings.TrimSpace(string(out))
	}
	if !sourceCaptureHashPattern.MatchString(databaseID) {
		return errSourceRestorePublish
	}
	if _, err := sourceRestorePublishedDB(ctx, p, root, network, database, networkID, databaseID, false); err != nil {
		return errSourceRestorePublish
	}
	watchdog, err := restoreStartWatchdog(databaseID, p.OperationID)
	if err != nil {
		return errSourceRestorePublish
	}
	defer watchdog.stop()
	if restoreWaitDatabase(ctx, databaseID) != nil {
		return errSourceRestorePublish
	}
	address, err := sourceRestorePublishedDB(ctx, p, root, network, database, networkID, databaseID, true)
	if err != nil {
		return errSourceRestorePublish
	}
	secret, err := os.ReadFile(filepath.Join(root, "data", "secrets", "db-init", "postgres_bootstrap_password"))
	if err != nil || len(secret) == 0 || len(secret) > 4096 {
		clear(secret)
		return errSourceRestorePublish
	}
	defer clear(secret)
	config, err := pgx.ParseConfig("")
	if err != nil {
		return errSourceRestorePublish
	}
	config.Host, config.Port, config.Database, config.User, config.Password = address, 5432, p.Application.DatabaseName, "postgres", string(secret)
	config.TLSConfig, config.Fallbacks, config.RuntimeParams = nil, nil, map[string]string{}
	conn, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		return errSourceRestorePublish
	}
	physical, checkErr := sourceRestorePhysical(ctx, conn, p)
	if checkErr == nil && physical == p.Application {
		checkErr = verify(ctx, conn, p, root)
	} else {
		checkErr = errSourceRestorePublish
	}
	if _, err := sourceRestorePublishedDB(ctx, p, root, network, database, networkID, databaseID, true); err != nil {
		checkErr = errSourceRestorePublish
	}
	closeErr := conn.Close(context.Background())
	if checkErr != nil || closeErr != nil || watchdog.stop() != nil {
		return errSourceRestorePublish
	}
	if _, err := sourceRestorePublishedDB(ctx, p, root, network, database, networkID, databaseID, false); err != nil {
		return errSourceRestorePublish
	}
	if _, err := docker(ctx, "container", "rm", databaseID); err != nil {
		return errSourceRestorePublish
	}
	if _, err := docker(ctx, "network", "rm", networkID); err != nil {
		return errSourceRestorePublish
	}
	if sourceRestorePostgresAnchor(root, p) != nil || sourceRestoreNonPostgresInventory(ctx, p, root, intent.Inventory) != nil {
		return errSourceRestorePublish
	}
	return nil
}
