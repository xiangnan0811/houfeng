//go:build linux

package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"golang.org/x/sys/unix"

	"houfeng/internal/center/attachments"
)

// The receipt retains scoped Docker safety settings, never credentials.
// Runtime addresses and state are excluded.
type ordinaryManagedContainerAnchor struct {
	Container    fenceContainer      `json:"container"`
	Mounts       []fenceRuntimeMount `json:"mounts"`
	NetworkMode  string              `json:"network_mode"`
	PIDMode      string              `json:"pid_mode"`
	ConfigSHA256 string              `json:"config_sha256"`
}

type ordinaryManagedInventory struct {
	Version    int                              `json:"version"`
	Containers []ordinaryManagedContainerAnchor `json:"containers"`
}

const ordinaryManagedInventoryName = "managed-boot-inventory.json"

type ordinaryManagedInventoryRecord struct {
	Version      int                      `json:"version"`
	OperationID  string                   `json:"operation_id"`
	IntentSHA256 string                   `json:"intent_sha256"`
	Physical     ordinaryPhysicalDatabase `json:"physical"`
	Inventory    ordinaryManagedInventory `json:"inventory"`
}

type ordinaryManagedDataRoot struct {
	Source      string `json:"source"`
	Destination string `json:"destination"`
	Device      uint64 `json:"device"`
	Inode       uint64 `json:"inode"`
}

type ordinaryManagedDependencyRoots struct {
	Database ordinaryManagedDataRoot `json:"database"`
	ClamAV   ordinaryManagedDataRoot `json:"clamav"`
}

func ordinaryManagedDependencyRootsValid(roots *ordinaryManagedDependencyRoots) bool {
	if roots == nil {
		return false
	}
	for _, root := range []ordinaryManagedDataRoot{roots.Database, roots.ClamAV} {
		if !filepath.IsAbs(root.Source) || filepath.Clean(root.Source) != root.Source || root.Device == 0 || root.Inode == 0 {
			return false
		}
	}
	return roots.Database.Destination == "/var/lib/postgresql/data" && roots.ClamAV.Destination == "/var/lib/clamav"
}

var ordinaryManagedServices = []string{"db", "clamav", "houfeng-local-namespace-init", "houfeng-record-authority", "houfeng", "houfeng-content-processor"}

func ordinarySelectedManagedServices(intent ordinaryUpgradeIntent) []string {
	services := append([]string(nil), ordinaryManagedServices...)
	if intent.Target.WorkerSHA256 != "" {
		services = append(services, "houfeng-record-deletion-worker")
	}
	return services
}

func ordinaryManagedInventoryMismatch(recorded, live *ordinaryManagedInventory) string {
	if recorded == nil || live == nil || recorded.Version != 1 || live.Version != 1 || len(recorded.Containers) != len(live.Containers) {
		return "boot-inventory-receipt"
	}
	services := ordinaryManagedServices
	if len(recorded.Containers) == len(ordinaryManagedServices)+1 {
		services = append(append([]string(nil), ordinaryManagedServices...), "houfeng-record-deletion-worker")
	}
	if len(recorded.Containers) != len(services) {
		return "boot-inventory-receipt"
	}
	for i, service := range services {
		expected, actual := recorded.Containers[i], live.Containers[i]
		if expected.Container.Service != service || !fenceID.MatchString(expected.Container.ID) || !fenceID.MatchString(expected.ConfigSHA256) {
			return "boot-inventory-receipt"
		}
		if expected.Container.ID != actual.Container.ID || expected.Container.Service != actual.Container.Service {
			return "boot-inventory-identity"
		}
		if !reflect.DeepEqual(expected.Container.Networks, actual.Container.Networks) || expected.NetworkMode != actual.NetworkMode || expected.PIDMode != actual.PIDMode {
			return "boot-inventory-network"
		}
		if !reflect.DeepEqual(expected.Mounts, actual.Mounts) || !reflect.DeepEqual(expected.Container.Mounts, actual.Container.Mounts) {
			return "boot-inventory-mounts"
		}
		expected.Container.Networks, actual.Container.Networks = nil, nil
		expected.Container.Mounts, actual.Container.Mounts = nil, nil
		if !reflect.DeepEqual(expected.Container, actual.Container) {
			return "boot-inventory-identity"
		}
		if expected.ConfigSHA256 != actual.ConfigSHA256 {
			return "boot-inventory-config"
		}
	}
	return ""
}

func ordinaryManagedInventoryMatches(recorded, live *ordinaryManagedInventory) bool {
	return ordinaryManagedInventoryMismatch(recorded, live) == ""
}

func ordinaryManagedRootMountMatches(root, target unix.Statx_t) bool {
	return root.Mask&unix.STATX_MNT_ID != 0 && target.Mask&unix.STATX_MNT_ID != 0 && root.Dev_major == target.Dev_major && root.Dev_minor == target.Dev_minor && root.Mnt_id == target.Mnt_id
}

func ordinaryManagedRoot(source, destination string) (ordinaryManagedDataRoot, error) {
	var root, target unix.Statx_t
	fd, err := unix.Open(source, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return ordinaryManagedDataRoot{}, errOrdinaryUpgrade
	}
	defer unix.Close(fd)
	if unix.Statx(unix.AT_FDCWD, "/", 0, unix.STATX_BASIC_STATS|unix.STATX_MNT_ID, &root) != nil || unix.Statx(fd, "", unix.AT_EMPTY_PATH, unix.STATX_BASIC_STATS|unix.STATX_MNT_ID, &target) != nil || !ordinaryManagedRootMountMatches(root, target) {
		return ordinaryManagedDataRoot{}, errOrdinaryUpgrade
	}
	var stat unix.Stat_t
	if unix.Fstat(fd, &stat) != nil || stat.Ino == 0 {
		return ordinaryManagedDataRoot{}, errOrdinaryUpgrade
	}
	return ordinaryManagedDataRoot{Source: source, Destination: destination, Device: uint64(stat.Dev), Inode: stat.Ino}, nil
}

func ordinaryManagedDependencyRoot(item fenceObservation, destination string) (ordinaryManagedDataRoot, error) {
	var result ordinaryManagedDataRoot
	for _, mount := range item.mounts {
		if mount.Destination != destination {
			continue
		}
		if result.Source != "" || mount.Type != "bind" || mount.RW == nil || !*mount.RW {
			return ordinaryManagedDataRoot{}, errOrdinaryUpgrade
		}
		var err error
		result, err = ordinaryManagedRoot(mount.Source, destination)
		if err != nil {
			return ordinaryManagedDataRoot{}, err
		}
	}
	if result.Source == "" {
		return ordinaryManagedDataRoot{}, errOrdinaryUpgrade
	}
	return result, nil
}

func ordinaryCaptureManagedDependencyRoots(ctx context.Context, request ordinaryUpgradeRequest) (*ordinaryManagedDependencyRoots, error) {
	ids, err := fenceListProjectContainers(ctx, request.Project)
	if err != nil {
		return nil, errOrdinaryUpgrade
	}
	var db, clam fenceObservation
	for _, id := range ids {
		item, err := fenceInspect(ctx, id)
		if err != nil {
			return nil, errOrdinaryUpgrade
		}
		if item.anchor.Project != request.Project || item.anchor.WorkingDirectory != request.WorkingDirectory {
			continue
		}
		switch item.anchor.Service {
		case "db":
			if db.anchor.ID != "" || id != request.DatabaseContainerID {
				return nil, errOrdinaryUpgrade
			}
			db = item
		case "clamav":
			if clam.anchor.ID != "" {
				return nil, errOrdinaryUpgrade
			}
			clam = item
		}
	}
	if db.anchor.ID == "" || clam.anchor.ID == "" {
		return nil, errOrdinaryUpgrade
	}
	pgdata, err := fenceDocker(ctx, "inspect", "--format", `{{range .Config.Env}}{{if eq (index (split . "=") 0) "PGDATA"}}{{println .}}{{end}}{{end}}`, db.anchor.ID)
	if err != nil || strings.TrimSpace(string(pgdata)) != "PGDATA=/var/lib/postgresql/data" {
		return nil, errOrdinaryUpgrade
	}
	database, err := ordinaryManagedDependencyRoot(db, "/var/lib/postgresql/data")
	if err != nil {
		return nil, err
	}
	clamav, err := ordinaryManagedDependencyRoot(clam, "/var/lib/clamav")
	if err != nil {
		return nil, err
	}
	roots := &ordinaryManagedDependencyRoots{Database: database, ClamAV: clamav}
	if ordinaryVerifyManagedDependencyRoots(ctx, request.DatabaseContainerID, roots) != nil {
		return nil, errOrdinaryUpgrade
	}
	return roots, nil
}

func ordinaryVerifyManagedDependencyRoots(ctx context.Context, databaseID string, roots *ordinaryManagedDependencyRoots) error {
	if roots == nil {
		return errOrdinaryUpgrade
	}
	for _, expected := range []ordinaryManagedDataRoot{roots.Database, roots.ClamAV} {
		if !filepath.IsAbs(expected.Source) || filepath.Clean(expected.Source) != expected.Source {
			return errOrdinaryUpgrade
		}
		current, err := ordinaryManagedRoot(expected.Source, expected.Destination)
		if err != nil || current != expected {
			return errOrdinaryUpgrade
		}
	}
	pid, _, err := ordinaryRuntimePIDAndHealth(ctx, databaseID)
	if err != nil {
		return errOrdinaryUpgrade
	}
	if pid > 0 {
		start, err := ledgerPredecessorStart(pid)
		if err != nil {
			return errOrdinaryUpgrade
		}
		fd, err := unix.Open(fmt.Sprintf("/proc/%d/root%s", pid, roots.Database.Destination), unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
		if err != nil {
			return errOrdinaryUpgrade
		}
		var stat unix.Stat_t
		err = unix.Fstat(fd, &stat)
		_ = unix.Close(fd)
		after, afterErr := ledgerPredecessorStart(pid)
		otherPID, _, pidErr := ordinaryRuntimePIDAndHealth(ctx, databaseID)
		if err != nil || afterErr != nil || pidErr != nil || start != after || pid != otherPID || uint64(stat.Dev) != roots.Database.Device || stat.Ino != roots.Database.Inode {
			return errOrdinaryUpgrade
		}
	}
	return nil
}

type ordinaryManagedSafetyConfig struct {
	Healthcheck    any            `json:"healthcheck"`
	Privileged     bool           `json:"privileged"`
	CapAdd         []string       `json:"cap_add"`
	SecurityOpt    []string       `json:"security_opt"`
	ReadonlyRootfs bool           `json:"readonly_rootfs"`
	PortBindings   map[string]any `json:"port_bindings"`
}

func ordinaryManagedConfigDigest(body []byte) (string, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var config ordinaryManagedSafetyConfig
	if len(bytes.TrimSpace(body)) == 0 || bytes.TrimSpace(body)[0] != '{' || decoder.Decode(&config) != nil {
		return "", errOrdinaryUpgrade
	}
	var extra any
	if !errors.Is(decoder.Decode(&extra), io.EOF) {
		return "", errOrdinaryUpgrade
	}
	if len(config.CapAdd) == 0 {
		config.CapAdd = nil
	}
	if len(config.SecurityOpt) == 0 {
		config.SecurityOpt = nil
	}
	if len(config.PortBindings) == 0 {
		config.PortBindings = nil
	}
	canonical, err := json.Marshal(config)
	if err != nil {
		return "", errOrdinaryUpgrade
	}
	return ordinaryDigestHex(canonical), nil
}

func ordinaryManagedAnchor(ctx context.Context, item fenceObservation) (ordinaryManagedContainerAnchor, error) {
	// Config identity is pinned by container ID. Inspect only controls relevant
	// to privilege, health and ingress, excluding environment and commands.
	body, err := fenceDocker(ctx, "inspect", "--format", `{"healthcheck":{{json .Config.Healthcheck}},"privileged":{{json .HostConfig.Privileged}},"cap_add":{{json .HostConfig.CapAdd}},"security_opt":{{json .HostConfig.SecurityOpt}},"readonly_rootfs":{{json .HostConfig.ReadonlyRootfs}},"port_bindings":{{json .HostConfig.PortBindings}}}`, item.anchor.ID)
	if err != nil {
		return ordinaryManagedContainerAnchor{}, errOrdinaryUpgrade
	}
	digest, err := ordinaryManagedConfigDigest(body)
	clear(body)
	if err != nil {
		return ordinaryManagedContainerAnchor{}, ordinaryUpgradePhase("boot-inventory-config", errOrdinaryUpgrade)
	}
	mounts := append([]fenceRuntimeMount(nil), item.mounts...)
	sort.Slice(mounts, func(i, j int) bool { return mounts[i].Destination < mounts[j].Destination })
	for i, m := range mounts {
		if m.Destination == "" || m.RW == nil || (i > 0 && mounts[i-1].Destination == m.Destination) {
			return ordinaryManagedContainerAnchor{}, ordinaryUpgradePhase("boot-inventory-mounts", errOrdinaryUpgrade)
		}
	}
	return ordinaryManagedContainerAnchor{Container: item.anchor, Mounts: mounts, NetworkMode: item.networkMode, PIDMode: item.pidMode, ConfigSHA256: digest}, nil
}

func ordinaryCaptureManagedInventory(ctx context.Context, intent ordinaryUpgradeIntent) (*ordinaryManagedInventory, error) {
	ids, err := fenceListProjectContainers(ctx, intent.Request.Project)
	if err != nil {
		return nil, errOrdinaryUpgrade
	}
	services := ordinarySelectedManagedServices(intent)
	selected := make(map[string]fenceObservation, len(services))
	old := make(map[string]bool, len(intent.Fence.Containers))
	for _, item := range intent.Fence.Containers {
		if item.ID != intent.Request.DatabaseContainerID {
			old[item.ID] = true
		}
	}
	// Old IDs remain relevant even if their Compose labels were changed.
	for id := range old {
		present, err := fenceListContainerByID(ctx, id)
		if err != nil {
			return nil, ordinaryUpgradePhase("boot-inventory-identity", errOrdinaryUpgrade)
		}
		if len(present) != 0 {
			item, err := fenceInspect(ctx, id)
			if err != nil || (item.state != "created" && item.state != "exited") || item.anchor.Restart != (fenceRestart{Name: "no"}) {
				return nil, ordinaryUpgradePhase("boot-inventory-identity", errOrdinaryUpgrade)
			}
		}
	}
	for _, id := range ids {
		if old[id] {
			continue
		}
		item, err := fenceInspect(ctx, id)
		if err != nil {
			return nil, errOrdinaryUpgrade
		}
		if item.anchor.Project != intent.Request.Project {
			continue
		}
		wanted := false
		for _, service := range services {
			if item.anchor.Service == service {
				wanted = true
				break
			}
		}
		if !wanted {
			continue
		}
		if selected[item.anchor.Service].anchor.ID != "" || item.scheduler || item.anchor.WorkingDirectory != intent.Request.WorkingDirectory {
			return nil, ordinaryUpgradePhase("boot-inventory-identity", errOrdinaryUpgrade)
		}
		if item.anchor.Service == "db" && id != intent.Request.DatabaseContainerID {
			return nil, ordinaryUpgradePhase("boot-inventory-identity", errOrdinaryUpgrade)
		}
		if ordinaryManagedService(item.anchor.Service) {
			if item.anchor.Image != intent.Request.TargetImageID || (item.anchor.Service == "houfeng-local-namespace-init" && item.anchor.Restart != (fenceRestart{Name: "no"})) || (item.anchor.Service != "houfeng-local-namespace-init" && item.anchor.Restart != (fenceRestart{Name: "unless-stopped"})) {
				return nil, ordinaryUpgradePhase("boot-inventory-identity", errOrdinaryUpgrade)
			}
			if !ordinaryManagedMountMatches(item.mounts, ordinaryManagedBootDirectory(intent.Request.WorkingDirectory)) {
				return nil, ordinaryUpgradePhase("boot-inventory-mounts", errOrdinaryUpgrade)
			}
			started, _, _, err := ordinaryOneShotState(ctx, id)
			if err != nil || started.IsZero() || !ordinaryManagedContainerMarker(ctx, id, intent.Request.OperationID) {
				return nil, ordinaryUpgradePhase("boot-inventory-identity", errOrdinaryUpgrade)
			}
		}
		selected[item.anchor.Service] = item
	}
	if len(selected) != len(services) {
		return nil, ordinaryUpgradePhase("boot-inventory-identity", errOrdinaryUpgrade)
	}
	if ordinaryVerifyManagedDependencyRoots(ctx, intent.Request.DatabaseContainerID, intent.ManagedBoot.DependencyRoots) != nil {
		return nil, ordinaryUpgradePhase("boot-inventory-roots", errOrdinaryUpgrade)
	}
	database, dbErr := ordinaryManagedDependencyRoot(selected["db"], "/var/lib/postgresql/data")
	clamav, clamErr := ordinaryManagedDependencyRoot(selected["clamav"], "/var/lib/clamav")
	if dbErr != nil || clamErr != nil || intent.ManagedBoot.DependencyRoots == nil || database != intent.ManagedBoot.DependencyRoots.Database || clamav != intent.ManagedBoot.DependencyRoots.ClamAV {
		return nil, ordinaryUpgradePhase("boot-inventory-roots", errOrdinaryUpgrade)
	}
	inventory := &ordinaryManagedInventory{Version: 1}
	for _, service := range services {
		anchor, err := ordinaryManagedAnchor(ctx, selected[service])
		if err != nil {
			return nil, err
		}
		inventory.Containers = append(inventory.Containers, anchor)
	}
	return inventory, nil
}

func ordinaryManagedContainerMarker(ctx context.Context, id, operationID string) bool {
	// Project only the two non-secret marker variables, never the complete environment.
	body, err := fenceDocker(ctx, "inspect", "--format", `{{range .Config.Env}}{{if eq (index (split . "=") 0) "HOUFENG_MANAGED_LOCAL_BOOT"}}{{println .}}{{end}}{{if eq (index (split . "=") 0) "HOUFENG_MANAGED_LOCAL_BOOT_OPERATION"}}{{println .}}{{end}}{{end}}`, id)
	if err != nil {
		return false
	}
	lines := strings.Fields(string(body))
	clear(body)
	return len(lines) == 2 && ((lines[0] == attachments.ManagedLocalBootEnv+"=true" && lines[1] == attachments.ManagedLocalBootOperationEnv+"="+operationID) || (lines[1] == attachments.ManagedLocalBootEnv+"=true" && lines[0] == attachments.ManagedLocalBootOperationEnv+"="+operationID))
}

func ordinaryReadManagedInventory(dir int, intent ordinaryUpgradeIntent, digest string) (*ordinaryManagedInventory, bool, error) {
	body, present, err := ordinaryReadOperationFile(dir, ordinaryManagedInventoryName)
	if err != nil {
		var stat unix.Stat_t
		statErr := unix.Fstatat(dir, ordinaryManagedInventoryName, &stat, unix.AT_SYMLINK_NOFOLLOW)
		return nil, statErr == nil || !errors.Is(statErr, unix.ENOENT), errOrdinaryUpgrade
	}
	if !present {
		return nil, false, nil
	}
	var record ordinaryManagedInventoryRecord
	intentBody, marshalErr := json.Marshal(intent)
	if marshalErr != nil || !fenceID.MatchString(digest) || ordinaryDigestHex(intentBody) != digest || intent.ManagedBoot == nil || fenceDecode(body, &record) != nil {
		return nil, true, errOrdinaryUpgrade
	}
	canonical, err := json.Marshal(record)
	services := ordinarySelectedManagedServices(intent)
	if err != nil || !bytes.Equal(canonical, body) || record.Version != 1 || record.OperationID != intent.Request.OperationID || record.IntentSHA256 != digest || !ordinarySamePhysical(record.Physical, intent.Physical) || record.Inventory.Version != 1 || len(record.Inventory.Containers) != len(services) {
		return nil, true, errOrdinaryUpgrade
	}
	seen := make(map[string]bool, len(record.Inventory.Containers))
	for i, item := range record.Inventory.Containers {
		container := item.Container
		if container.Service != services[i] || !fenceID.MatchString(container.ID) || seen[container.ID] || !fenceID.MatchString(item.ConfigSHA256) || container.Project != intent.Request.Project || container.WorkingDirectory != intent.Request.WorkingDirectory || (container.Service == "db" && container.ID != intent.Request.DatabaseContainerID) || (ordinaryManagedService(container.Service) && container.Image != intent.Request.TargetImageID) {
			return nil, true, errOrdinaryUpgrade
		}
		seen[container.ID] = true
	}
	return &record.Inventory, true, nil
}

func ordinaryManagedInventoryIDs(inventory *ordinaryManagedInventory) map[string]string {
	ids := make(map[string]string, len(inventory.Containers))
	for _, item := range inventory.Containers {
		ids[item.Container.Service] = item.Container.ID
	}
	return ids
}

func ordinarySealManagedInventory(ctx context.Context, intent ordinaryUpgradeIntent, dir int, digest string) (map[string]string, error) {
	if recorded, present, err := ordinaryReadManagedInventory(dir, intent, digest); err != nil {
		return nil, err
	} else if present {
		return managedLocalBootDurableInventory(ctx, intent, dir, recorded)
	}
	if intent.ManagedBoot == nil || ordinaryValidateIntent(intent) != nil {
		return nil, errOrdinaryUpgrade
	}
	intentBody, err := json.Marshal(intent)
	storedIntent, present, readErr := ordinaryReadOperationFile(dir, "intent.json")
	if err != nil || readErr != nil || !present || !fenceID.MatchString(digest) || ordinaryDigestHex(intentBody) != digest || !bytes.Equal(storedIntent, intentBody) {
		return nil, errOrdinaryUpgrade
	}
	live, err := ordinaryCaptureManagedInventory(ctx, intent)
	if err != nil {
		return nil, err
	}
	ids := ordinaryManagedInventoryIDs(live)
	started, restarts, code, err := ordinaryOneShotState(ctx, ids["houfeng-local-namespace-init"])
	initializer, inspectErr := fenceInspect(ctx, ids["houfeng-local-namespace-init"])
	_, health, healthErr := ordinaryRuntimePIDAndHealth(ctx, ids["clamav"])
	clamav, clamErr := fenceInspect(ctx, ids["clamav"])
	if err != nil || inspectErr != nil || started.IsZero() || restarts != 0 || code != 0 || initializer.state != "exited" || healthErr != nil || clamErr != nil || clamav.state != "running" || health != "healthy" {
		return nil, ordinaryUpgradePhase("boot-inventory-start", errOrdinaryUpgrade)
	}
	record := ordinaryManagedInventoryRecord{Version: 1, OperationID: intent.Request.OperationID, IntentSHA256: digest, Physical: intent.Physical, Inventory: *live}
	body, err := json.Marshal(record)
	if err != nil || ordinaryPublishOperationFile(dir, ordinaryManagedInventoryName, body) != nil {
		return nil, errOrdinaryUpgrade
	}
	stored, present, err := ordinaryReadManagedInventory(dir, intent, digest)
	if err != nil || !present || !ordinaryManagedInventoryMatches(stored, live) {
		return nil, errOrdinaryUpgrade
	}
	return ids, nil
}

func managedLocalBootInventory(ctx context.Context, intent ordinaryUpgradeIntent, dir int, digest string) (map[string]string, error) {
	recorded, present, err := ordinaryReadManagedInventory(dir, intent, digest)
	if err != nil || !present {
		return nil, ordinaryUpgradePhase("boot-inventory-receipt", errOrdinaryUpgrade)
	}
	return ordinaryVerifyManagedInventory(ctx, intent, recorded)
}

func ordinaryVerifyManagedInventory(ctx context.Context, intent ordinaryUpgradeIntent, recorded *ordinaryManagedInventory) (map[string]string, error) {
	live, err := ordinaryCaptureManagedInventory(ctx, intent)
	if err != nil {
		return nil, err
	}
	if mismatch := ordinaryManagedInventoryMismatch(recorded, live); mismatch != "" {
		return nil, ordinaryUpgradePhase(mismatch, errOrdinaryUpgrade)
	}
	return ordinaryManagedInventoryIDs(recorded), nil
}

// A visible seal may have been renamed just before a process died, so reuse
// must sync its operation directory before a new gate can depend on it.
func managedLocalBootDurableInventory(ctx context.Context, intent ordinaryUpgradeIntent, dir int, recorded *ordinaryManagedInventory) (map[string]string, error) {
	ids, err := ordinaryVerifyManagedInventory(ctx, intent, recorded)
	if err != nil {
		return nil, err
	}
	if err := ordinarySyncManagedInventory(dir); err != nil {
		return nil, err
	}
	return ids, nil
}

func ordinarySyncManagedInventory(dir int) error {
	if unix.Fsync(dir) != nil {
		return ordinaryUpgradePhase("boot-inventory-sync", errOrdinaryUpgrade)
	}
	return nil
}

// Fence replay reads the seal without requiring pre-fence restart policies live.
func ordinaryManagedRecordedInventoryIDs(dir int, intent ordinaryUpgradeIntent, digest string) (map[string]string, error) {
	recorded, present, err := ordinaryReadManagedInventory(dir, intent, digest)
	if err != nil || !present {
		return nil, errOrdinaryUpgrade
	}
	return ordinaryManagedInventoryIDs(recorded), nil
}
