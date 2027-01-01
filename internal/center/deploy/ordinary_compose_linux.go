//go:build linux

package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
	"golang.org/x/sys/unix"

	"houfeng/internal/center/attachments"
)

var ordinaryComposeVersion = regexp.MustCompile(`^v?([0-9]+)\.([0-9]+)\.([0-9]+)(?:[-+].*)?$`)

// The fixed override contains only image IDs and root-private file paths. It
// explicitly replaces all environment-backed Compose secret definitions.
func ordinaryComposeOverride(request ordinaryUpgradeRequest, continuity ...bool) ([]byte, error) {
	if !fenceRID.MatchString(request.OperationID) || !filepath.IsAbs(request.WorkingDirectory) || filepath.Clean(request.WorkingDirectory) != request.WorkingDirectory || !strings.HasPrefix(request.TargetImageID, "sha256:") || !fenceID.MatchString(strings.TrimPrefix(request.TargetImageID, "sha256:")) {
		return nil, errOrdinaryUpgrade
	}
	quote := func(value string) string {
		// Compose interpolates dollar signs even inside quoted YAML scalars.
		raw, _ := json.Marshal(strings.ReplaceAll(value, "$", "$$"))
		return string(raw)
	}
	current := len(continuity) > 3 && continuity[3]
	if current && (len(continuity) < 2 || !continuity[1]) {
		return nil, errOrdinaryUpgrade
	}
	var body strings.Builder
	body.WriteString("services:\n")
	services := []string{"houfeng-storage-init", "houfeng-secrets-init", "houfeng-db-init", "houfeng-local-namespace-init", "houfeng-record-authority", "houfeng", "houfeng-content-processor"}
	if len(continuity) > 1 && continuity[1] {
		services = append(services, "houfeng-record-deletion-worker")
	}
	for _, service := range services {
		body.WriteString("  ")
		body.WriteString(service)
		body.WriteString(":\n    image: ")
		body.WriteString(quote(request.TargetImageID))
		body.WriteByte('\n')
		managedService := request.ManagedLocalBoot && (service == "houfeng-local-namespace-init" || service == "houfeng-record-authority" || service == "houfeng" || service == "houfeng-content-processor" || service == "houfeng-record-deletion-worker")
		continuityService := !request.ManagedLocalBoot && len(continuity) >= 1 && continuity[0] && (service == "houfeng-local-namespace-init" || service == "houfeng" || service == "houfeng-content-processor" || service == "houfeng-record-deletion-worker")
		backendEnv := service == "houfeng-db-init" && ((len(continuity) > 2 && continuity[2]) || current)
		wiredEnv := current && (service == "houfeng-storage-init" || service == "houfeng-secrets-init" || service == "houfeng" || service == "houfeng-content-processor" || service == "houfeng-record-deletion-worker")
		worker := current && service == "houfeng-record-deletion-worker"
		if worker {
			body.WriteString("    logging:\n      driver: local\n      options: {max-size: \"10m\", max-file: \"3\", compress: \"true\"}\n    entrypoint: [\"/usr/local/bin/houfeng-record-deletion-worker\"]\n    user: \"10001:10001\"\n    restart: unless-stopped\n    stop_grace_period: 2m\n    read_only: true\n    cap_drop: [ALL]\n    security_opt: [\"no-new-privileges:true\"]\n    ulimits:\n      core: {soft: 0, hard: 0}\n    depends_on:\n      houfeng-storage-init: {condition: service_completed_successfully}\n      houfeng-secrets-init: {condition: service_completed_successfully}\n      houfeng-db-init: {condition: service_completed_successfully}\n      houfeng-local-namespace-init: {condition: service_completed_successfully}\n      houfeng-record-authority: {condition: service_healthy}\n      db: {condition: service_healthy}\n")
		}
		if backendEnv || wiredEnv || managedService || worker || (current && service == "houfeng-secrets-init") {
			body.WriteString("    environment:\n")
		}
		if backendEnv || worker || (current && service == "houfeng-secrets-init") {
			body.WriteString("      HOUFENG_ATTACHMENT_BLOB_BACKEND: \"${HOUFENG_ATTACHMENT_BLOB_BACKEND:-local}\"\n")
		}
		if wiredEnv {
			body.WriteString("      HOUFENG_RECORD_DELETION_WORKER_WIRED: \"true\"\n")
		}
		if worker {
			body.WriteString("      HOUFENG_BACKUP_FENCE_REQUIRED: \"true\"\n      HOUFENG_ATTACHMENT_S3_ENDPOINT: \"${HOUFENG_ATTACHMENT_S3_ENDPOINT:-}\"\n      HOUFENG_ATTACHMENT_S3_ACCESS_KEY_FILE: \"${HOUFENG_ATTACHMENT_S3_ACCESS_KEY_FILE:-}\"\n      HOUFENG_ATTACHMENT_S3_SECRET_KEY_FILE: \"${HOUFENG_ATTACHMENT_S3_SECRET_KEY_FILE:-}\"\n      HOUFENG_ATTACHMENT_S3_BUCKET: \"${HOUFENG_ATTACHMENT_S3_BUCKET:-}\"\n      HOUFENG_ATTACHMENT_S3_SECURE: \"${HOUFENG_ATTACHMENT_S3_SECURE:-true}\"\n")
		}
		if managedService {
			body.WriteString("      HOUFENG_MANAGED_LOCAL_BOOT: \"true\"\n")
			body.WriteString("      HOUFENG_MANAGED_LOCAL_BOOT_OPERATION: ")
			body.WriteString(quote(request.OperationID))
			body.WriteByte('\n')
		}
		if current && service == "houfeng-secrets-init" {
			body.WriteString("    secrets:\n      - houfeng_record_deletion_worker_password\n")
		}
		centerMounts := current && service == "houfeng"
		if managedService || continuityService || worker || centerMounts {
			body.WriteString("    volumes:\n")
		}
		if centerMounts {
			body.WriteString("      - ./maintenance/record-deletion/center:/run/houfeng-deletion/center\n      - ./maintenance/record-deletion/worker:/run/houfeng-deletion/worker:ro\n")
		}
		if worker {
			body.WriteString("      - ./data/attachments:/var/lib/houfeng/attachments\n      - ./maintenance/backup:/run/houfeng-backup:ro\n      - ./data/center-config:/run/houfeng/records-authority:ro\n      - ./data/secrets/deletion-worker:/run/secrets:ro\n      - ./maintenance/record-deletion/center:/run/houfeng-deletion/center:ro\n      - ./maintenance/record-deletion/worker:/run/houfeng-deletion/worker\n      - ./optional-secrets/${HOUFENG_ATTACHMENT_BLOB_BACKEND:-local}:/run/houfeng/optional-secrets/s3:ro\n")
		}
		if continuityService {
			body.WriteString("      - type: bind\n        source: ")
			body.WriteString(quote(filepath.Join(request.WorkingDirectory, "maintenance", "ordinary-operations", request.OperationID, "local-boot-continuity.json")))
			body.WriteString("\n        target: ")
			body.WriteString(quote(attachments.ComposeLocalBootContinuityPath))
			body.WriteString("\n        read_only: true\n        bind:\n          create_host_path: false\n")
		}
		if managedService {
			body.WriteString("      - type: bind\n        source: ")
			body.WriteString(quote(ordinaryManagedBootDirectory(request.WorkingDirectory)))
			body.WriteString("\n        target: ")
			body.WriteString(quote(attachments.ManagedLocalBootMountPath))
			body.WriteString("\n        read_only: true\n        bind:\n          create_host_path: false\n")
		}
	}
	body.WriteString("secrets:\n")
	for _, name := range ordinarySecretNames {
		body.WriteString("  ")
		body.WriteString(name)
		body.WriteString(": !override\n    file: ")
		body.WriteString(quote(filepath.Join(request.WorkingDirectory, "maintenance", "ordinary-secrets", request.OperationID, name)))
		body.WriteByte('\n')
	}
	return []byte(body.String()), nil
}

func ordinaryPrepareComposeOverride(ctx context.Context, operationDir int, intent ordinaryUpgradeIntent) (string, error) {
	if ctx == nil || ordinaryValidateIntent(intent) != nil {
		return "", errOrdinaryUpgrade
	}
	if err := ordinaryStageIntentComposeOverride(operationDir, ordinaryManagedRenderRequest(intent), intent, intent.LocalBootContinuity.Valid()); err != nil {
		return "", errOrdinaryUpgrade
	}
	version, err := fenceDocker(ctx, "compose", "version", "--short")
	if err != nil || !ordinaryComposeVersionSupported(strings.TrimSpace(string(version))) {
		return "", errOrdinaryUpgrade
	}
	override := filepath.Join(intent.Request.WorkingDirectory, "maintenance", "ordinary-operations", intent.Request.OperationID, "compose-override.yaml")
	if _, err := ordinaryComposeCommand(ctx, intent, override, "config", "--quiet"); err != nil {
		return "", errOrdinaryUpgrade
	}
	return override, nil
}

// The cold transition recreates ClamAV with --pull never. Check the sealed
// recipe before handoff, while the predecessor is still available.
func ordinaryCheckScannerImage(ctx context.Context, intent ordinaryUpgradeIntent, override, platform string) error {
	body, err := ordinaryComposeCommand(ctx, intent, override, "config", "--format", "json", "clamav")
	if err != nil {
		return err
	}
	defer clear(body)
	var config struct {
		Services map[string]struct{ Image string }
	}
	if json.Unmarshal(body, &config) != nil {
		return errOrdinaryUpgrade
	}
	return ordinaryInspectScannerImage(ctx, config.Services["clamav"].Image, platform)
}

func ordinaryInspectScannerImage(ctx context.Context, ref, platform string) error {
	if ref == "" || strings.HasPrefix(ref, "-") {
		return errOrdinaryUpgrade
	}
	actual, err := fenceDocker(ctx, "image", "inspect", "--format", "{{.Os}}/{{.Architecture}}", ref)
	if err != nil || strings.TrimSpace(string(actual)) != platform {
		return errOrdinaryUpgrade
	}
	return nil
}

func ordinaryStageIntentComposeOverride(operationDir int, request ordinaryUpgradeRequest, intent ordinaryUpgradeIntent, continuity bool) error {
	return ordinaryStageComposeOverride(operationDir, request, intent.Recipe.OverrideSHA256, continuity, intent.Target.WorkerSHA256 != "", ordinaryIntentC85(intent), ordinaryIntentC87(intent) || ordinaryIntentC88(intent) || ordinaryIntentC89(intent) || ordinaryIntentC90(intent) || ordinaryIntentC91(intent) || ordinaryIntentC92(intent))
}

func ordinaryStageComposeOverride(operationDir int, request ordinaryUpgradeRequest, digest string, continuity ...bool) error {
	body, err := ordinaryComposeOverride(request, continuity...)
	if err != nil || ordinaryDigestHex(body) != digest {
		return errOrdinaryUpgrade
	}
	old, exists, err := ordinaryReadOperationFile(operationDir, "compose-override.yaml")
	if err != nil {
		return errOrdinaryUpgrade
	}
	if exists && !bytes.Equal(old, body) {
		return errOrdinaryUpgrade
	}
	temp := ".ordinary-launch-" + digest[:32]
	var stale unix.Stat_t
	if statErr := unix.Fstatat(operationDir, temp, &stale, unix.AT_SYMLINK_NOFOLLOW); statErr == nil {
		if stale.Mode&unix.S_IFMT != unix.S_IFREG || stale.Uid != 0 || (stale.Gid != 0 && stale.Gid != composeLaunchRuntimeGID) || stale.Nlink != 1 || (stale.Mode&0o7777 != 0o600 && stale.Mode&0o7777 != 0o440) || stale.Size > int64(len(body)) || unix.Unlinkat(operationDir, temp, 0) != nil || unix.Fsync(operationDir) != nil {
			return errOrdinaryUpgrade
		}
	} else if !errors.Is(statErr, unix.ENOENT) {
		return errOrdinaryUpgrade
	}
	if !exists {
		fd, err := unix.Openat2(operationDir, temp, &unix.OpenHow{Flags: unix.O_WRONLY | unix.O_CREAT | unix.O_EXCL | unix.O_CLOEXEC | unix.O_NOFOLLOW, Mode: 0o600, Resolve: maintenanceGuardResolve})
		if err != nil {
			return errOrdinaryUpgrade
		}
		file := os.NewFile(uintptr(fd), "compose override staging")
		if unix.Fchown(fd, 0, composeLaunchRuntimeGID) != nil || unix.Fchmod(fd, 0o440) != nil {
			_ = file.Close()
			return errOrdinaryUpgrade
		}
		n, writeErr := file.Write(body)
		syncErr, closeErr := file.Sync(), file.Close()
		if writeErr != nil || n != len(body) || syncErr != nil || closeErr != nil || unix.Renameat2(operationDir, temp, operationDir, "compose-override.yaml", unix.RENAME_NOREPLACE) != nil || unix.Fsync(operationDir) != nil {
			return errOrdinaryUpgrade
		}
		old, exists, err = ordinaryReadOperationFile(operationDir, "compose-override.yaml")
	}
	if err != nil || !exists || !bytes.Equal(old, body) || unix.Fsync(operationDir) != nil {
		return errOrdinaryUpgrade
	}
	return nil
}

func ordinaryComposeVersionSupported(version string) bool {
	parts := ordinaryComposeVersion.FindStringSubmatch(version)
	if len(parts) != 4 {
		return false
	}
	major, e1 := strconv.Atoi(parts[1])
	minor, e2 := strconv.Atoi(parts[2])
	patch, e3 := strconv.Atoi(parts[3])
	if e1 != nil || e2 != nil || e3 != nil {
		return false
	}
	if major == 2 && minor == 24 && patch == 4 && strings.Contains(version, "-") && !strings.Contains(version, "-desktop.") {
		return false
	}
	return major > 2 || (major == 2 && (minor > 24 || (minor == 24 && patch >= 4)))
}

// Compose 5.1 rejects duplicate security_opt entries when merging the stock
// worker with the C87+ override. Project only the exact stock list item out of
// the verified base at execution time. The override always supplies it, and
// neither persisted file nor its frozen digest changes. Leave aliases alone.
func ordinaryWorkerComposeBase(base []byte) []byte {
	var doc yaml.Node
	if yaml.Unmarshal(base, &doc) != nil || len(doc.Content) != 1 {
		return nil
	}
	node := doc.Content[0]
	for _, key := range []string{"services", "houfeng-record-deletion-worker", "security_opt"} {
		var ok bool
		node, _, ok = sourceActivationMappingEntry(node, key)
		if !ok || node.Anchor != "" {
			return nil
		}
	}
	if node.Kind != yaml.SequenceNode || node.Tag != "!!seq" {
		return nil
	}
	for _, item := range node.Content {
		if item.Value != "no-new-privileges:true" || item.Anchor != "" || item.Kind != yaml.ScalarNode {
			continue
		}
		start := 0
		for line := 1; line < item.Line; line++ {
			n := bytes.IndexByte(base[start:], '\n')
			if n < 0 {
				return nil
			}
			start += n + 1
		}
		const literal = "      - \"no-new-privileges:true\"\n"
		if !bytes.HasPrefix(base[start:], []byte(literal)) {
			return nil
		}
		end := start + len(literal)
		if len(node.Content) == 1 {
			const key = "    security_opt:\n"
			if !bytes.HasSuffix(base[:start], []byte(key)) {
				return nil
			}
			start -= len(key)
		}
		return append(base[:start], base[end:]...)
	}
	return nil
}

func ordinaryComposeExec(ctx context.Context, intent ordinaryUpgradeIntent, base []byte, override string, args ...string) *exec.Cmd {
	request := intent.Request
	file := filepath.Join(request.WorkingDirectory, "compose.yaml")
	var input []byte
	if ordinaryIntentC87(intent) || ordinaryIntentC88(intent) || ordinaryIntentC89(intent) || ordinaryIntentC90(intent) || ordinaryIntentC91(intent) || ordinaryIntentC92(intent) {
		input = ordinaryWorkerComposeBase(base)
		if input != nil {
			file = "-"
		}
	}
	flags := []string{"--host", "unix:///var/run/docker.sock", "compose", "--project-name", request.Project, "--project-directory", request.WorkingDirectory, "--file", file, "--file", filepath.Join(request.WorkingDirectory, intent.Recipe.ProxyName), "--file", override}
	command := exec.CommandContext(ctx, "/usr/bin/docker", append(flags, args...)...)
	if input != nil {
		command.Stdin = bytes.NewReader(input)
	}
	command.WaitDelay = 3 * time.Second
	command.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent", "DOCKER_CONFIG=/nonexistent", "HOUFENG_IMAGE=" + request.TargetImageID}
	return command
}

// Compose receives no raw credentials in its environment or arguments. It
// reads the root-owned fixed override and the pinned operator Compose recipe.
func ordinaryComposeCommand(ctx context.Context, intent ordinaryUpgradeIntent, override string, args ...string) ([]byte, error) {
	if ctx == nil || ordinaryValidateIntent(intent) != nil || override != filepath.Join(intent.Request.WorkingDirectory, "maintenance", "ordinary-operations", intent.Request.OperationID, "compose-override.yaml") {
		return nil, errOrdinaryUpgrade
	}
	var base []byte
	before, err := ordinaryReadComposeRecipe(intent.Request.WorkingDirectory, &base)
	defer clear(base)
	if err != nil || before.Compose != intent.Recipe.Compose || !ordinaryEnvironmentMetadataMatches(before.Environment, intent.Recipe.Environment) || !ordinaryVerifyEnvironmentCommitment(intent.Request, intent.SecretCommitmentSHA256, before.Environment.SHA256) || before.ProxyName != intent.Recipe.ProxyName || before.Proxy != intent.Recipe.Proxy || !ordinaryComposeOverrideMatches(intent) {
		return nil, errOrdinaryUpgrade
	}
	command := ordinaryComposeExec(ctx, intent, base, override, args...)
	var out, stderr fenceLimitedBuffer
	command.Stdout, command.Stderr = &out, &stderr
	if command.Run() != nil || out.overflow || stderr.overflow {
		return nil, errOrdinaryUpgrade
	}
	after, err := ordinaryCaptureComposeRecipe(intent.Request.WorkingDirectory)
	if err != nil || after.Compose != intent.Recipe.Compose || !ordinaryEnvironmentMetadataMatches(after.Environment, intent.Recipe.Environment) || !ordinaryVerifyEnvironmentCommitment(intent.Request, intent.SecretCommitmentSHA256, after.Environment.SHA256) || after.ProxyName != intent.Recipe.ProxyName || after.Proxy != intent.Recipe.Proxy || !ordinaryComposeOverrideMatches(intent) {
		return nil, errOrdinaryUpgrade
	}
	return out.Bytes(), nil
}

func ordinaryComposeOverrideMatches(intent ordinaryUpgradeIntent, continuity ...bool) bool {
	dirs, err := ordinaryOpenOperationDirectories(intent.Request.WorkingDirectory, intent.Request.OperationID, false)
	if err != nil {
		return false
	}
	defer dirs.Close()
	body, exists, err := ordinaryReadOperationFile(dirs.dirs[len(dirs.dirs)-1].fd, "compose-override.yaml")
	selected := intent.LocalBootContinuity.Valid()
	if len(continuity) >= 1 {
		selected = continuity[0]
	}
	expected, encodeErr := ordinaryComposeOverride(ordinaryManagedRenderRequest(intent), selected, intent.Target.WorkerSHA256 != "", ordinaryIntentC85(intent), ordinaryIntentC87(intent) || ordinaryIntentC88(intent) || ordinaryIntentC89(intent) || ordinaryIntentC90(intent) || ordinaryIntentC91(intent) || ordinaryIntentC92(intent))
	return err == nil && exists && encodeErr == nil && bytes.Equal(body, expected) && ordinaryDigestHex(body) == intent.Recipe.OverrideSHA256 && composeLaunchDirectoriesUnchanged(dirs.dirs)
}
