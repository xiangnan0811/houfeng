//go:build linux

package composerecovery

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"golang.org/x/sys/unix"

	"houfeng/internal/center/deploy"
	"houfeng/internal/center/recordbackup"
)

var restoreSHA256 = regexp.MustCompile(`^[0-9a-f]{64}$`)

func restoreReadOperation(dir string) (restoreOperation, error) {
	var op restoreOperation
	var operationStat, recordStat unix.Stat_t
	path := filepath.Join(dir, "operation.json")
	if unix.Lstat(dir, &operationStat) != nil || operationStat.Mode&unix.S_IFMT != unix.S_IFDIR || operationStat.Mode&0777 != 0700 || operationStat.Uid != 0 || operationStat.Gid != 0 ||
		unix.Lstat(path, &recordStat) != nil || recordStat.Mode&unix.S_IFMT != unix.S_IFREG || recordStat.Mode&0777 != 0600 || recordStat.Uid != 0 || recordStat.Gid != 0 || recordStat.Nlink != 1 {
		return op, errors.New("restore operation record is unavailable")
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return op, err
	}
	if err = json.Unmarshal(body, &op); err != nil || (op.Version != 1 && op.Version != 2) {
		return restoreOperation{}, errors.New("invalid restore operation record")
	}
	return op, nil
}

func restoreSelectedImage(requested, source string) string {
	if requested == "" {
		return source
	}
	return requested
}

func restoreSelectedReport(stage string, summary recordbackup.ComposeBundleSummary, target string) Report {
	report := restoreReport(stage, summary)
	if target != summary.Identity.Build {
		report.TargetImageID = target
	}
	return report
}

func restoreImageExecutableDigest(ctx context.Context, image, path string) (string, error) {
	out, err := captureLimitedDocker(ctx, 1024, "run", "--rm", "--pull=never", "--network=none", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--entrypoint", "sha256sum", image, path)
	fields := strings.Fields(string(out))
	if err != nil || len(fields) != 2 || !restoreSHA256.MatchString(fields[0]) || fields[1] != path {
		return "", errors.New("cannot measure restore image executable")
	}
	return fields[0], nil
}

func restoreContract(ctx context.Context, image string) ([]byte, error) {
	return captureLimitedDocker(ctx, 8<<20, "run", "--rm", "--pull=never", "--network=none", "--user=0:0", "--read-only", "--cap-drop=ALL", "--cap-add=SETUID", "--cap-add=SETGID", "--security-opt=no-new-privileges", "--entrypoint", "/usr/bin/setpriv", image, "--reuid=10002", "--regid=10001", "--clear-groups", "/usr/bin/env", "-i", "/usr/local/bin/houfeng-record-platform-admin", "_ordinary-target-contract")
}

func restoreCheckForwardContracts(ctx context.Context, source, target string) error {
	from, err := restoreContract(ctx, source)
	if err != nil {
		return errors.New("cannot read source restore contract")
	}
	to, err := restoreContract(ctx, target)
	if err != nil {
		return errors.New("cannot read target restore contract")
	}
	if err = deploy.ValidateRestoreForwardContracts(from, to); err != nil {
		return errors.New("unsupported forward restore contracts")
	}
	return nil
}

func restoreWriteForwardSelection(ctx context.Context, dir string, op restoreOperation, summary recordbackup.ComposeBundleSummary) (string, error) {
	center, err := restoreImageExecutableDigest(ctx, summary.Identity.Build, "/usr/local/bin/houfeng-center")
	if err != nil {
		return "", err
	}
	processor, err := restoreImageExecutableDigest(ctx, summary.Identity.Build, "/usr/local/bin/houfeng-content-processor")
	if err != nil {
		return "", err
	}
	selection := deploy.RestoreForwardSelection{
		Version: 1, OperationID: op.OperationID, ManifestSHA256: summary.ManifestSHA256,
		DeploymentID: summary.Identity.DeploymentID, Platform: summary.Identity.Platform,
		SourceImageID: summary.Identity.Build, TargetImageID: op.TargetImageID,
		SourceCenterSHA256: center, SourceProcessorSHA256: processor,
	}
	if err := restoreWriteJSON(dir, "forward-selection.json", selection, 0440); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "forward-selection.json")
	if err := os.Chown(path, 0, 10002); err != nil {
		return "", err
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	err = f.Sync()
	f.Close()
	if err != nil {
		return "", err
	}
	if err = restoreSyncDir(dir); err != nil {
		return "", err
	}
	return restoreDigestFile(path)
}

func restoreReceiptSelection(dir string, op restoreOperation, summary recordbackup.ComposeBundleSummary) (string, error) {
	if op.Version == 1 {
		if op.TargetImageID != "" || op.SelectionSHA256 != "" {
			return "", errors.New("invalid legacy restore selection")
		}
		return summary.Identity.Build, nil
	}
	if op.Version != 2 || !immutableImagePattern.MatchString(op.TargetImageID) || op.TargetImageID == summary.Identity.Build || !restoreSHA256.MatchString(op.SelectionSHA256) {
		return "", errors.New("invalid forward restore selection")
	}
	path := filepath.Join(dir, "forward-selection.json")
	var st unix.Stat_t
	if unix.Lstat(path, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&07777 != 0440 || st.Uid != 0 || st.Gid != 10002 || st.Nlink != 1 || st.Size <= 0 || st.Size > 4096 {
		return "", errors.New("forward restore selection is not protected")
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return "", errors.New("cannot read forward restore selection")
	}
	return restoreValidateSelection(body, op, summary)
}

func restoreValidateSelection(body []byte, op restoreOperation, summary recordbackup.ComposeBundleSummary) (string, error) {
	sum := sha256.Sum256(body)
	var selection deploy.RestoreForwardSelection
	if hex.EncodeToString(sum[:]) != op.SelectionSHA256 || json.Unmarshal(body, &selection) != nil {
		return "", errors.New("forward restore selection changed")
	}
	canonical, err := json.Marshal(selection)
	if err != nil || !bytes.Equal(body, append(canonical, '\n')) || selection.Version != 1 || selection.OperationID != op.OperationID || selection.ManifestSHA256 != summary.ManifestSHA256 || selection.DeploymentID != summary.Identity.DeploymentID || selection.Platform != summary.Identity.Platform || selection.SourceImageID != summary.Identity.Build || selection.TargetImageID != op.TargetImageID || !restoreSHA256.MatchString(selection.SourceCenterSHA256) || !restoreSHA256.MatchString(selection.SourceProcessorSHA256) {
		return "", errors.New("forward restore selection does not match the operation")
	}
	return op.TargetImageID, nil
}

func restoreInstallComposeAssets(ctx context.Context, dir, image string) error {
	for _, name := range []string{"compose.yaml", "compose.proxy-host.yaml", "compose.proxy-network.yaml"} {
		body, err := captureLimitedDocker(ctx, 64<<10, "run", "--rm", "--pull=never", "--network=none", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--entrypoint=/bin/cat", image, "/usr/share/houfeng/compose/"+name)
		if err != nil {
			return errors.New("cannot read target Compose assets")
		}
		if err = os.WriteFile(filepath.Join(dir, name), body, 0644); err != nil {
			return err
		}
	}
	return verifyComposeAssets(ctx, dir, image)
}

type restoreConfigSnapshot struct {
	values  map[string]string
	config  captureCompose
	overlay string
}

var restoreEnvKey = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// restoreEnvAssignments identifies assignments, including multiline quoted
// values, without interpreting their contents. Compose resolves the values.
func restoreEnvAssignments(body string) ([]string, map[string]int) {
	lines := strings.Split(body, "\n")
	keys := make(map[string]int)
	var kept []string
	for i := 0; i < len(lines); i++ {
		start := i
		line := strings.TrimSpace(lines[i])
		if strings.HasPrefix(line, "export ") || strings.HasPrefix(line, "export\t") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "export"))
		}
		end := strings.IndexAny(line, "=:")
		if end < 0 || strings.HasPrefix(line, "#") {
			if line != "HOUFENG_IMAGE" && line != "COMPOSE_PROJECT_NAME" && !strings.HasPrefix(line, "DOCKER_CLI_PLUGIN_") {
				kept = append(kept, lines[i])
			}
			continue
		}
		key := strings.TrimSpace(line[:end])
		value := strings.TrimSpace(line[end+1:])
		if len(value) > 0 && (value[0] == '\'' || value[0] == '"') {
			quote, quoted := value[0], value[1:]
			escaped := false
			for {
				closed := false
				for j := range len(quoted) {
					if escaped {
						escaped = false
					} else if quoted[j] == '\\' {
						escaped = true
					} else if quoted[j] == quote {
						closed = true
						break
					}
				}
				if closed || i+1 == len(lines) {
					break
				}
				escaped = false
				i++
				quoted = lines[i]
			}
		}
		if strings.HasPrefix(key, "DOCKER_CLI_PLUGIN_") {
			continue
		}
		if restoreEnvKey.MatchString(key) {
			keys[key]++
		} else {
			kept = append(kept, lines[start:i+1]...)
		}
	}
	return kept, keys
}

// Query the selected names through Compose's JSON rendering: --environment is
// line-oriented and cannot represent multiline values unambiguously. A private
// throwaway asset avoids interpreting or reimplementing dotenv interpolation.
func restoreEffectiveEnvironment(ctx context.Context, dir string, keys map[string]int) (map[string]string, error) {
	environment := make(map[string]string, len(keys))
	for key := range keys {
		environment[key] = "${" + key + "}"
	}
	asset, err := json.Marshal(map[string]any{"services": map[string]any{"env-probe": map[string]any{"image": "env-probe", "environment": environment}}})
	if err != nil {
		return nil, errors.New("cannot prepare restore Compose environment")
	}
	tmp, err := os.MkdirTemp("", "houfeng-restore-env-")
	if err != nil {
		return nil, errors.New("cannot prepare restore Compose environment")
	}
	defer os.RemoveAll(tmp)
	path := filepath.Join(tmp, "compose.json")
	if err = os.WriteFile(path, asset, 0600); err != nil {
		return nil, errors.New("cannot prepare restore Compose environment")
	}
	body, err := docker(ctx, "compose", "--project-directory", dir, "--env-file", filepath.Join(dir, ".env"), "-f", path, "config", "--format", "json")
	var result struct {
		Services map[string]struct {
			Environment map[string]string `json:"environment"`
		} `json:"services"`
	}
	if err != nil || json.Unmarshal(body, &result) != nil || len(result.Services["env-probe"].Environment) != len(keys) {
		return nil, errors.New("cannot resolve restore Compose environment values")
	}
	// Compose escapes dollar signs when serializing config for reuse. The
	// values written to dotenv below must start from the resolved literals.
	for key, value := range result.Services["env-probe"].Environment {
		result.Services["env-probe"].Environment[key] = strings.ReplaceAll(value, "$$", "$")
	}
	return result.Services["env-probe"].Environment, nil
}

func restoreMaterializeEnvironment(path, project, image string, values map[string]string) error {
	body, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	kept, keys := restoreEnvAssignments(string(body))
	if keys["HOUFENG_IMAGE"] != 1 {
		return errors.New("restore requires one ordinary Compose image setting")
	}
	names := make([]string, 0, len(values))
	for key := range values {
		if key != "HOUFENG_IMAGE" && key != "COMPOSE_PROJECT_NAME" {
			names = append(names, key)
		}
	}
	sort.Strings(names)
	quote := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", "$$", "\n", `\n`, "\r", `\r`, "\t", `\t`)
	for _, key := range names {
		kept = append(kept, key+`="`+quote.Replace(values[key])+`"`)
	}
	kept = append(kept, "HOUFENG_IMAGE="+image, "COMPOSE_PROJECT_NAME="+project, "")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(strings.Join(kept, "\n"))
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}

func restoreCaptureConfig(ctx context.Context, dir string) (restoreConfigSnapshot, error) {
	var snapshot restoreConfigSnapshot
	envBody, err := os.ReadFile(filepath.Join(dir, ".env"))
	if err != nil {
		return snapshot, errors.New("cannot read restore Compose environment")
	}
	_, keys := restoreEnvAssignments(string(envBody))
	snapshot.values, err = restoreEffectiveEnvironment(ctx, dir, keys)
	if err != nil {
		return snapshot, err
	}
	snapshot.overlay = composeProxyOverlay(snapshot.values["COMPOSE_FILE"])
	if snapshot.overlay == "" {
		return snapshot, errors.New("cannot resolve restore Compose proxy")
	}
	body, err := composeConfigCommand(ctx, dir, "", snapshot.overlay, "config", "--format", "json")
	if err != nil || json.Unmarshal(body, &snapshot.config) != nil {
		return snapshot, errors.New("cannot resolve restore Compose configuration")
	}
	return snapshot, nil
}

func restoreCompareConfig(ctx context.Context, dir, project string, before restoreConfigSnapshot) error {
	after, err := restoreCaptureConfig(ctx, dir)
	if err != nil {
		return err
	}
	for key, value := range before.values {
		if key != "HOUFENG_IMAGE" && key != "COMPOSE_PROJECT_NAME" {
			if actual, ok := after.values[key]; !ok || actual != value {
				return errors.New("restored Compose environment changed during pinning")
			}
		}
	}
	if before.overlay != after.overlay || before.config.Networks["houfeng-proxy"].Name != after.config.Networks["houfeng-proxy"].Name {
		return errors.New("restored Compose proxy configuration changed")
	}
	// Compare effective values, including defaults interpolated by the asset.
	keys := []string{"HOUFENG_PUBLIC_BASE_URL", "HOUFENG_TRUSTED_PROXIES", "HOUFENG_INITIAL_USERNAME", "HOUFENG_INITIAL_PASSWORD_FILE", "HOUFENG_SESSION_HMAC_KEY_FILE", "HOUFENG_SESSION_TTL", "HOUFENG_PASSWORD_BCRYPT_COST"}
	oldCenter, oldOK := before.config.Services["houfeng"]
	newCenter, newOK := after.config.Services["houfeng"]
	if !oldOK || !newOK {
		return errors.New("restored Compose center configuration missing")
	}
	for _, key := range keys {
		a, aok := oldCenter.Environment[key]
		b, bok := newCenter.Environment[key]
		if aok != bok || (a == nil) != (b == nil) || (a != nil && *a != *b) {
			return errors.New("restored Compose security configuration changed")
		}
	}
	if _, err := composeConfigCommand(ctx, dir, project, after.overlay, "config", "--quiet"); err != nil {
		return errors.New("restored Compose proxy configuration is invalid")
	}
	return nil
}

func restoreAdvanceForward(ctx context.Context, op restoreOperation, opdir, dir string) error {
	data := filepath.Join(dir, "data")
	_, err := docker(ctx, "run", "--rm", "--pull=never", "--network", op.Network, "--user=10002:10002", "--group-add=10001", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--read-only", "--mount", restoreDockerMount(filepath.Join(data, "center-config"), "/var/lib/houfeng/center-config", false), "--mount", restoreDockerMount(filepath.Join(data, "records-authority"), "/var/lib/houfeng/records-authority", true), "--mount", restoreDockerMount(filepath.Join(data, "secrets", "db-init", "houfeng_migrator_password"), "/run/houfeng-restore/db-init/houfeng_migrator_password", true), "--mount", restoreDockerMount(filepath.Join(opdir, "forward-selection.json"), "/run/houfeng-restore/forward-selection.json", true), "--mount", restoreDockerMount(filepath.Join(dir, "maintenance"), "/var/lib/houfeng-maintenance", false), "--entrypoint", "/usr/local/bin/houfeng-record-platform-admin", op.TargetImageID, "deploy-advance-restored-local-namespace")
	return err
}
