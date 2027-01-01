//go:build linux

package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"houfeng/internal/center/attachments"
)

var ordinaryLongRunningServices = [...]string{"clamav", "houfeng-record-authority", "houfeng", "houfeng-content-processor"}
var ordinaryOneShotServices = [...]string{"houfeng-storage-init", "houfeng-secrets-init", "houfeng-db-init", "houfeng-local-namespace-init"}

func ordinarySelectedLongRunningServices(intent ordinaryUpgradeIntent) []string {
	services := append([]string(nil), ordinaryLongRunningServices[:]...)
	if intent.Target.WorkerSHA256 != "" {
		services = append(services, "houfeng-record-deletion-worker")
	}
	return services
}

type ordinaryRuntimeRecipeService struct {
	Image       string                 `json:"image"`
	Restart     string                 `json:"restart"`
	Environment map[string]*string     `json:"environment"`
	Volumes     []ordinaryRecipeVolume `json:"volumes"`
	Networks    map[string]struct {
		Aliases []string `json:"aliases"`
	} `json:"networks"`
	Ports []struct {
		Target    int    `json:"target"`
		Published string `json:"published"`
		HostIP    string `json:"host_ip"`
		Protocol  string `json:"protocol"`
	} `json:"ports"`
}

func ordinaryRecipeRestart(value string) (fenceRestart, bool) {
	if value == "" {
		value = "no"
	}
	name, count, hasCount := strings.Cut(value, ":")
	if name != "no" && name != "always" && name != "unless-stopped" && name != "on-failure" {
		return fenceRestart{}, false
	}
	result := fenceRestart{Name: name}
	if hasCount {
		if name != "on-failure" {
			return fenceRestart{}, false
		}
		n, err := strconv.Atoi(count)
		if err != nil || n < 0 || strconv.Itoa(n) != count {
			return fenceRestart{}, false
		}
		result.MaximumRetryCount = n
	}
	return result, true
}

// Proof covers recipe-derived restart policies and image/config identities as
// well as the absence of any active pre-fence container. Compose config output
// can include environment values and must never be logged or persisted here.
func ordinaryVerifyComposeRuntime(ctx context.Context, intent ordinaryUpgradeIntent) error {
	override := filepath.Join(intent.Request.WorkingDirectory, "maintenance", "ordinary-operations", intent.Request.OperationID, "compose-override.yaml")
	body, err := ordinaryComposeCommand(ctx, intent, override, "config", "--format", "json")
	if err != nil {
		return errOrdinaryUpgrade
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
		return errOrdinaryUpgrade
	}
	if !ordinaryDatabaseRecipeMatches(intent, config.Services) {
		return errOrdinaryUpgrade
	}
	originalDB, foundDB := ordinaryIntentDatabase(intent)
	database, err := fenceInspect(ctx, intent.Request.DatabaseContainerID)
	if !foundDB || err != nil || database.state != "running" || !fenceSameAnchors(originalDB, database.anchor) || !ordinaryExactNetworks(originalDB.Networks, database.anchor.Networks) || database.anchor.Restart != originalDB.Restart {
		return errOrdinaryUpgrade
	}
	_, databaseHealth, err := ordinaryRuntimePIDAndHealth(ctx, intent.Request.DatabaseContainerID)
	if err != nil || databaseHealth != "healthy" {
		return errOrdinaryUpgrade
	}
	services := append(ordinarySelectedLongRunningServices(intent), ordinaryOneShotServices[:]...)
	hashBody, err := ordinaryComposeCommand(ctx, intent, override, "config", "--hash", strings.Join(services, ","))
	if err != nil {
		return errOrdinaryUpgrade
	}
	hashes := make(map[string]string, len(services))
	for _, line := range strings.Split(strings.TrimSpace(string(hashBody)), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || !fenceID.MatchString(fields[1]) || hashes[fields[0]] != "" {
			return errOrdinaryUpgrade
		}
		hashes[fields[0]] = fields[1]
	}
	expectedImage := make(map[string]string, len(services))
	expectedRestart := make(map[string]fenceRestart, len(services))
	isOneShot := make(map[string]bool, len(ordinaryOneShotServices))
	for _, service := range ordinaryOneShotServices {
		isOneShot[service] = true
	}
	for _, service := range services {
		item, ok := config.Services[service]
		policy, valid := ordinaryRecipeRestart(item.Restart)
		managed := intent.ManagedBoot != nil && ordinaryManagedService(service)
		if !ok || !valid || item.Image == "" || hashes[service] == "" || (isOneShot[service] && policy != (fenceRestart{Name: "no"})) || (!isOneShot[service] && policy.Name == "no") || (managed && !isOneShot[service] && policy != (fenceRestart{Name: "unless-stopped"})) || (managed && !ordinaryManagedRecipeMatches(item, intent.Request.WorkingDirectory, intent.Request.OperationID)) {
			return errOrdinaryUpgrade
		}
		image, err := fenceDocker(ctx, "image", "inspect", "--format", "{{.Id}}", item.Image)
		id := strings.TrimSpace(string(image))
		if err != nil || !strings.HasPrefix(id, "sha256:") || !fenceID.MatchString(strings.TrimPrefix(id, "sha256:")) {
			return errOrdinaryUpgrade
		}
		expectedImage[service], expectedRestart[service] = id, policy
	}
	old := make(map[string]bool, len(intent.Fence.Containers))
	for _, container := range intent.Fence.Containers {
		if container.ID != intent.Request.DatabaseContainerID {
			old[container.ID] = true
		}
	}
	ids, err := ordinaryRuntimeContainerIDs(ctx, intent)
	if err != nil {
		return errOrdinaryUpgrade
	}
	found := make(map[string]bool, len(services))
	for _, id := range ids {
		item, err := fenceInspect(ctx, id)
		if err != nil {
			return errOrdinaryUpgrade
		}
		if old[id] && (item.state != "exited" && item.state != "created" || item.anchor.Restart != (fenceRestart{Name: "no"})) {
			return errOrdinaryUpgrade
		}
		if item.anchor.Project != intent.Request.Project {
			continue
		}
		image, selected := expectedImage[item.anchor.Service]
		if !selected || old[id] {
			continue
		}
		if found[item.anchor.Service] || item.anchor.WorkingDirectory != intent.Request.WorkingDirectory || item.anchor.Image != image || item.anchor.Restart != expectedRestart[item.anchor.Service] || item.scheduler {
			return errOrdinaryUpgrade
		}
		if intent.ManagedBoot != nil && ordinaryManagedService(item.anchor.Service) {
			if item.anchor.Image != intent.Request.TargetImageID || !ordinaryManagedMountMatches(item.mounts, ordinaryManagedBootDirectory(intent.Request.WorkingDirectory)) {
				return errOrdinaryUpgrade
			}
			value, envErr := fenceDocker(ctx, "inspect", "--format", `{{range .Config.Env}}{{if eq (index (split . "=") 0) "HOUFENG_MANAGED_LOCAL_BOOT"}}{{println .}}{{end}}{{if eq (index (split . "=") 0) "HOUFENG_MANAGED_LOCAL_BOOT_OPERATION"}}{{println .}}{{end}}{{end}}`, id)
			lines := strings.Fields(string(value))
			seen := map[string]bool{}
			for _, line := range lines {
				seen[line] = true
			}
			if envErr != nil || len(lines) != 2 || !seen[attachments.ManagedLocalBootEnv+"=true"] || !seen[attachments.ManagedLocalBootOperationEnv+"="+intent.Request.OperationID] {
				return errOrdinaryUpgrade
			}
		}
		if intent.ManagedBoot == nil && intent.LocalBootContinuity.Valid() && (item.anchor.Service == "houfeng-local-namespace-init" || item.anchor.Service == "houfeng" || item.anchor.Service == "houfeng-content-processor" || item.anchor.Service == "houfeng-record-deletion-worker") {
			source := filepath.Join(intent.Request.WorkingDirectory, "maintenance", "ordinary-operations", intent.Request.OperationID, ordinaryBootContinuityName)
			if item.anchor.Image != intent.Request.TargetImageID || !ordinaryContinuityMountMatches(item.mounts, source) {
				return errOrdinaryUpgrade
			}
		}
		if item.anchor.Service == "houfeng" && ordinaryVerifyCenterIngress(ctx, id, item.networks, config.Services["houfeng"], config.Networks) != nil {
			return errOrdinaryUpgrade
		}
		if item.anchor.Service == "houfeng-record-deletion-worker" {
			if ordinaryVerifyCenterIngress(ctx, id, item.networks, config.Services[item.anchor.Service], config.Networks) != nil || !ordinaryWorkerMountsMatch(intent, item.mounts, config.Services[item.anchor.Service].Volumes) {
				return errOrdinaryUpgrade
			}
			if ordinaryIntentC87(intent) || ordinaryIntentC88(intent) || ordinaryIntentC89(intent) || ordinaryIntentC90(intent) || ordinaryIntentC91(intent) || ordinaryIntentC92(intent) {
				observed, observeErr := ordinaryReadAttachmentRecipe(ctx, id)
				actualStorage, storageErr := ordinaryWorkerAttachmentStorage(observed)
				center := config.Services["houfeng"]
				expectedStorage, expectedErr := ordinaryAttachmentStorageFromRecipe(ordinaryNamespaceRecipe{Environment: center.Environment, Volumes: center.Volumes})
				if observeErr != nil || storageErr != nil || expectedErr != nil || actualStorage != expectedStorage {
					return errOrdinaryUpgrade
				}
				for _, key := range []string{"HOUFENG_RECORD_DELETION_WORKER_WIRED", "HOUFENG_ATTACHMENT_BLOB_BACKEND", "HOUFENG_ATTACHMENT_S3_ENDPOINT", "HOUFENG_ATTACHMENT_S3_ACCESS_KEY_FILE", "HOUFENG_ATTACHMENT_S3_SECRET_KEY_FILE", "HOUFENG_ATTACHMENT_S3_BUCKET", "HOUFENG_ATTACHMENT_S3_SECURE"} {
					a, b := observed.Environment[key], config.Services[item.anchor.Service].Environment[key]
					if a == nil || b == nil || *a != *b {
						return errOrdinaryUpgrade
					}
				}
			}
		}
		if isOneShot[item.anchor.Service] {
			started, restarts, code, err := ordinaryOneShotState(ctx, id)
			if err != nil || item.state != "exited" || started.IsZero() || restarts != 0 || code != 0 {
				return errOrdinaryUpgrade
			}
		} else {
			pid, health, err := ordinaryRuntimePIDAndHealth(ctx, id)
			if err != nil || item.state != "running" || pid <= 0 || (health != "" && health != "healthy") {
				return errOrdinaryUpgrade
			}
			if intent.ManagedBoot != nil && ordinaryManagedService(item.anchor.Service) && ordinaryVerifyManagedProcessMount(ctx, intent, id, pid, item.anchor) != nil {
				return errOrdinaryUpgrade
			}
			if intent.ManagedBoot == nil && intent.LocalBootContinuity.Valid() && (item.anchor.Service == "houfeng" || item.anchor.Service == "houfeng-content-processor" || item.anchor.Service == "houfeng-record-deletion-worker") && ordinaryVerifyContinuityProcessMount(ctx, intent, id, pid, item.anchor) != nil {
				return errOrdinaryUpgrade
			}
		}
		observedHash, err := fenceDocker(ctx, "inspect", "--format", `{{index .Config.Labels "com.docker.compose.config-hash"}}`, id)
		if err != nil || strings.TrimSpace(string(observedHash)) != hashes[item.anchor.Service] {
			return errOrdinaryUpgrade
		}
		found[item.anchor.Service] = true
	}
	if len(found) != len(services) {
		return errOrdinaryUpgrade
	}
	return nil
}

type ordinaryWorkerMount struct {
	source   string
	readOnly bool
}

// The worker receives only its declared private channels, local storage,
// launch evidence and fence; compare both the recipe and Docker's live binds.
func ordinaryWorkerMounts(work, operation string, managed, continuity bool, backend string) map[string]ordinaryWorkerMount {
	want := map[string]ordinaryWorkerMount{
		"/var/lib/houfeng/attachments":   {filepath.Join(work, "data", "attachments"), false},
		"/run/houfeng-backup":            {filepath.Join(work, "maintenance", "backup"), true},
		"/run/houfeng/records-authority": {filepath.Join(work, "data", "center-config"), true},
		"/run/secrets":                   {filepath.Join(work, "data", "secrets", "deletion-worker"), true},
		"/run/houfeng-deletion/center":   {filepath.Join(work, "maintenance", "record-deletion", "center"), true},
		"/run/houfeng-deletion/worker":   {filepath.Join(work, "maintenance", "record-deletion", "worker"), false},
	}
	if backend == "local" || backend == "s3" {
		want[ordinaryS3SecretMount] = ordinaryWorkerMount{filepath.Join(work, "optional-secrets", backend), true}
	}
	if managed {
		want[attachments.ManagedLocalBootMountPath] = ordinaryWorkerMount{ordinaryManagedBootDirectory(work), true}
	} else if continuity {
		want[attachments.ComposeLocalBootContinuityPath] = ordinaryWorkerMount{filepath.Join(work, "maintenance", "ordinary-operations", operation, ordinaryBootContinuityName), true}
	}
	return want
}

func ordinaryWorkerRecipeMountsMatch(work, operation string, managed, continuity bool, recipe []ordinaryRecipeVolume, current bool, backend *string) bool {
	selected := ""
	if current && backend != nil {
		selected = *backend
	}
	want := ordinaryWorkerMounts(work, operation, managed, continuity, selected)
	return ordinaryWorkerRecipeVolumesMatch(want, recipe)
}

func ordinaryWorkerRecipeVolumesMatch(want map[string]ordinaryWorkerMount, recipe []ordinaryRecipeVolume) bool {
	if len(recipe) != len(want) {
		return false
	}
	seen := make(map[string]bool, len(want))
	for _, item := range recipe {
		expected, ok := want[item.Target]
		if !ok || seen[item.Target] || item.Type != "bind" || item.Source != expected.source || item.ReadOnly != expected.readOnly {
			return false
		}
		seen[item.Target] = true
	}
	return true
}

func ordinaryWorkerMountsMatch(intent ordinaryUpgradeIntent, actual []fenceRuntimeMount, recipe []ordinaryRecipeVolume) bool {
	work := intent.Request.WorkingDirectory
	managed, continuity := intent.ManagedBoot != nil, intent.LocalBootContinuity.Valid()
	backend := ""
	if ordinaryIntentC87(intent) || ordinaryIntentC88(intent) || ordinaryIntentC89(intent) || ordinaryIntentC90(intent) || ordinaryIntentC91(intent) || ordinaryIntentC92(intent) {
		for _, volume := range recipe {
			if volume.Target == ordinaryS3SecretMount {
				for _, candidate := range []string{"local", "s3"} {
					if volume.Source == filepath.Join(work, "optional-secrets", candidate) {
						backend = candidate
					}
				}
			}
		}
		if backend == "" {
			return false
		}
	}
	want := ordinaryWorkerMounts(work, intent.Request.OperationID, managed, continuity, backend)
	if !ordinaryWorkerRecipeVolumesMatch(want, recipe) {
		return false
	}
	if len(actual) != len(want) {
		return false
	}
	seen := make(map[string]bool, len(want))
	for _, item := range actual {
		expected, ok := want[item.Destination]
		if !ok || seen[item.Destination] || item.Type != "bind" || item.Source != expected.source || item.RW == nil || *item.RW == expected.readOnly {
			return false
		}
		seen[item.Destination] = true
	}
	return true
}

func ordinaryContinuityMountMatches(mounts []fenceRuntimeMount, source string) bool {
	found := false
	for _, mount := range mounts {
		if mount.Destination != attachments.ComposeLocalBootContinuityPath {
			continue
		}
		if found || mount.Type != "bind" || mount.Source != source || mount.RW == nil || *mount.RW {
			return false
		}
		found = true
	}
	return found
}

// Inspect the actual live mount as well as Docker's declared bind source.
func ordinaryVerifyContinuityProcessMount(ctx context.Context, intent ordinaryUpgradeIntent, id string, pid int, anchor fenceContainer) error {
	start, err := ledgerPredecessorStart(pid)
	if err != nil {
		return errOrdinaryUpgrade
	}
	path := filepath.Join(intent.Request.WorkingDirectory, "maintenance", "ordinary-operations", intent.Request.OperationID)
	dirs, err := ordinaryImageDirectories(path)
	if err != nil {
		return errOrdinaryUpgrade
	}
	defer func() {
		for _, dir := range dirs {
			_ = unix.Close(dir.fd)
		}
	}()
	parent := dirs[len(dirs)-1].fd
	body, err := json.Marshal(intent.LocalBootContinuity)
	if err != nil || !intent.LocalBootContinuity.Valid() {
		return errOrdinaryUpgrade
	}
	proof, err := ordinaryOpenBootContinuity(parent, append(body, '\n'))
	if err != nil {
		return errOrdinaryUpgrade
	}
	defer proof.Close()
	host := int(proof.Fd())
	mounted, err := unix.Open(fmt.Sprintf("/proc/%d/root%s", pid, attachments.ComposeLocalBootContinuityPath), unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return errOrdinaryUpgrade
	}
	defer unix.Close(mounted)
	var source, actual, named, after unix.Stat_t
	if unix.Fstat(host, &source) != nil || unix.Fstat(mounted, &actual) != nil || !ordinaryContinuityFileIdentityMatches(source, actual) || unix.Fstatat(parent, ordinaryBootContinuityName, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !sameSourceFile(source, named) || unix.Fstat(host, &after) != nil || !sameSourceFile(source, after) || !composeLaunchDirectoriesUnchanged(dirs) {
		return errOrdinaryUpgrade
	}
	afterStart, err := ledgerPredecessorStart(pid)
	afterPID, _, pidErr := ordinaryRuntimePIDAndHealth(ctx, id)
	observed, inspectErr := fenceInspect(ctx, id)
	sourcePath := filepath.Join(path, ordinaryBootContinuityName)
	if err != nil || pidErr != nil || inspectErr != nil || afterStart != start || afterPID != pid || observed.state != "running" || !fenceSameAnchors(anchor, observed.anchor) || !ordinaryContinuityMountMatches(observed.mounts, sourcePath) {
		return errOrdinaryUpgrade
	}
	return nil
}

func ordinaryContinuityFileIdentityMatches(source, mounted unix.Stat_t) bool {
	return source.Mode&unix.S_IFMT == unix.S_IFREG && source.Mode&0o7777 == 0o444 && source.Uid == 0 && source.Gid == 0 && source.Nlink == 1 && sameSourceFile(source, mounted)
}

// Compare actual Center attachments and published bindings to the merged recipe.
func ordinaryCenterNetworksMatch(actual map[string]fenceNetwork, center ordinaryRuntimeRecipeService, networks map[string]struct {
	Name string `json:"name"`
}) bool {
	if len(actual) != len(center.Networks) {
		return false
	}
	for key, expected := range center.Networks {
		name := networks[key].Name
		observed, ok := actual[name]
		if name == "" || !ok {
			return false
		}
		for _, alias := range expected.Aliases {
			found := false
			for _, got := range observed.Aliases {
				if got == alias {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
	}
	return true
}

func ordinaryVerifyCenterIngress(ctx context.Context, id string, actual map[string]fenceNetwork, center ordinaryRuntimeRecipeService, networks map[string]struct {
	Name string `json:"name"`
}) error {
	if !ordinaryCenterNetworksMatch(actual, center, networks) {
		return errOrdinaryUpgrade
	}
	type binding struct {
		HostIP   string `json:"HostIp"`
		HostPort string `json:"HostPort"`
	}
	expected := make(map[string][]binding)
	for _, port := range center.Ports {
		protocol := port.Protocol
		if protocol == "" {
			protocol = "tcp"
		}
		key := strconv.Itoa(port.Target) + "/" + protocol
		if port.Target <= 0 || port.Published == "" || port.HostIP == "" {
			return errOrdinaryUpgrade
		}
		expected[key] = append(expected[key], binding{HostIP: port.HostIP, HostPort: port.Published})
	}
	body, err := fenceDocker(ctx, "inspect", "--format", "{{json .HostConfig.PortBindings}}", id)
	var got map[string][]binding
	if err != nil || json.Unmarshal(body, &got) != nil || len(got) != len(expected) {
		return errOrdinaryUpgrade
	}
	for key, want := range expected {
		entries := got[key]
		if len(entries) != len(want) {
			return errOrdinaryUpgrade
		}
		for _, binding := range want {
			count := 0
			for _, entry := range entries {
				if entry == binding {
					count++
				}
			}
			if count != 1 {
				return errOrdinaryUpgrade
			}
		}
	}
	return nil
}
