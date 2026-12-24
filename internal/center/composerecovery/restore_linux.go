//go:build linux

package composerecovery

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"houfeng/internal/center/recordauthority"
	"houfeng/internal/center/recordbackup"
)

// A restore is staged outside the named project, on an internal network. The
// durable operation directory is deliberately retained even on failure.
type restoreOperation struct {
	Version          int                                `json:"version"`
	Target           string                             `json:"target"`
	Project          string                             `json:"project"`
	OperationID      string                             `json:"operation_id"`
	ManifestSHA256   string                             `json:"manifest_sha256"`
	Identity         recordbackup.ComposeBundleIdentity `json:"identity"`
	Files            int                                `json:"files"`
	Bytes            int64                              `json:"bytes"`
	Stage            string                             `json:"stage"`
	Network          string                             `json:"network"`
	Database         string                             `json:"database"`
	NetworkID        string                             `json:"network_id"`
	DatabaseID       string                             `json:"database_id"`
	SystemID         string                             `json:"system_id"`
	InventorySHA256  string                             `json:"inventory_sha256"`
	EvidenceRecovery string                             `json:"evidence_recovery,omitempty"`
	ControllerSHA256 string                             `json:"controller_sha256,omitempty"`
	TargetImageID    string                             `json:"target_image_id,omitempty"`
	SelectionSHA256  string                             `json:"selection_sha256,omitempty"`
	DisasterRecovery bool                               `json:"disaster_recovery,omitempty"`
	ExcludedSessions string                             `json:"excluded_sessions,omitempty"`
	MarkerSHA256     string                             `json:"marker_sha256"`
}

type restoreIntent struct {
	Version          int    `json:"version"`
	DeploymentID     string `json:"deployment_id"`
	OperationID      string `json:"operation_id"`
	ManifestSHA256   string `json:"manifest_sha256"`
	DisasterRecovery bool   `json:"disaster_recovery,omitempty"`
	ExcludedSessions string `json:"excluded_sessions,omitempty"`
}

var restoreProjectName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
var restoreSystemID = regexp.MustCompile(`^[0-9]+$`)

func restoreTarget(o Options) (string, string, error) {
	return restoreTargetPath(o, true)
}

func restoreTargetPath(o Options, allowStickyWritable bool) (string, string, error) {
	path := o.ProjectDir
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || path == "/" || strings.ContainsAny(path, ",\n\r") {
		return "", "", errors.New("restore target must be a canonical absolute project path")
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil || parent != filepath.Dir(path) {
		return "", "", errors.New("restore target parent must exist without symlinks")
	}
	for ancestor := parent; ; ancestor = filepath.Dir(ancestor) {
		var st unix.Stat_t
		if unix.Lstat(ancestor, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Uid != 0 || (st.Mode&0022 != 0 && st.Mode&unix.S_ISVTX == 0) {
			return "", "", errors.New("restore target ancestry must be root controlled")
		}
		if !allowStickyWritable && st.Mode&0022 != 0 {
			return "", "", fmt.Errorf("restore target ancestor %q must not be writable by group or others", ancestor)
		}
		if st.Mode&0001 == 0 && !(st.Gid == 10001 && st.Mode&0010 != 0) {
			return "", "", errors.New("restore target ancestry is not traversable by the ordinary manager")
		}
		if ancestor == "/" {
			break
		}
	}
	name := o.ProjectName
	if name == "" {
		name = strings.ToLower(filepath.Base(path))
	}
	if !restoreProjectName.MatchString(name) {
		return "", "", errors.New("invalid restore Compose project name")
	}
	return path, name, nil
}

func restoreEmptyTarget(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("restore target is not a new empty directory")
	}
	entries, err := os.ReadDir(path)
	if err != nil || len(entries) != 0 {
		return errors.New("restore target is not a new empty directory")
	}
	return nil
}

func restoreNoProjectResources(ctx context.Context, project string) error {
	for _, command := range [][]string{
		{"ps", "-aq", "--filter", "label=com.docker.compose.project=" + project},
		{"network", "ls", "-q", "--filter", "label=com.docker.compose.project=" + project},
		{"volume", "ls", "-q", "--filter", "label=com.docker.compose.project=" + project},
	} {
		out, err := docker(ctx, command...)
		if err != nil {
			return err
		}
		if len(bytes.TrimSpace(out)) != 0 {
			return errors.New("restore Compose project already has Docker resources")
		}
	}
	return nil
}

func restoreWriteJSON(dir, name string, value any, mode os.FileMode) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dir, ".write-")
	if err != nil {
		return err
	}
	nameTmp := tmp.Name()
	defer os.Remove(nameTmp)
	if err = tmp.Chmod(mode); err == nil {
		_, err = tmp.Write(data)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(nameTmp, filepath.Join(dir, name))
	}
	if err != nil {
		return err
	}
	return restoreSyncDir(dir)
}

func restoreSyncDir(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func restoreNewUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:]), nil
}

func restoreReport(stage string, s recordbackup.ComposeBundleSummary) Report {
	return Report{Stage: stage, Identity: s.Identity, Files: s.Files, Bytes: s.Bytes, AgentState: s.AgentState}
}

// Only the deployment's portable state and the exact source expectation may
// come from the authenticated archive.
func restoreDeploymentScope(deployment string, source *sourceCaptureSnapshotExpectation) error {
	allowed := map[string]bool{".env": true, "compose.yaml": true, "compose.proxy-host.yaml": true, "compose.proxy-network.yaml": true, "data": true, "optional-secrets": true}
	if source != nil {
		path := filepath.Join(deployment, sourceCaptureExpectationFile)
		var st unix.Stat_t
		if unix.Lstat(path, &st) != nil || st.Mode != unix.S_IFREG|0400 {
			return errors.New("source restore expectation is missing or unsafe")
		}
		body, err := readPrivateRecoveryFile(path, 16384)
		canonical, encodeErr := json.Marshal(source)
		if err != nil || encodeErr != nil || !bytes.Equal(body, append(canonical, '\n')) {
			return errors.New("source restore expectation differs from the authenticated recovery request")
		}
		allowed[sourceCaptureExpectationFile] = true
	}
	entries, err := os.ReadDir(deployment)
	if err != nil {
		return errors.New("restore deployment is missing")
	}
	for _, entry := range entries {
		if !allowed[entry.Name()] {
			return errors.New("unsupported deployment artifact in restore bundle")
		}
		delete(allowed, entry.Name())
	}
	for _, required := range []string{".env", "compose.yaml", "compose.proxy-host.yaml", "compose.proxy-network.yaml", "data"} {
		if allowed[required] {
			return errors.New("required deployment artifact is missing")
		}
	}
	dataAllowed := map[string]bool{"attachments": true, "records-authority": true, "center-config": true, "local-namespace-init": true, "secrets": true}
	entries, err = os.ReadDir(filepath.Join(deployment, "data"))
	if err != nil {
		return errors.New("restore deployment data is missing")
	}
	for _, entry := range entries {
		if !dataAllowed[entry.Name()] || !entry.IsDir() {
			return errors.New("unsupported restore data artifact")
		}
		delete(dataAllowed, entry.Name())
	}
	if len(dataAllowed) != 0 {
		return errors.New("required restore data is missing")
	}
	secretGroups := map[string]map[string]bool{
		"db-init":              {"postgres_bootstrap_password": true, "houfeng_runtime_password": true, "houfeng_platform_admin_password": true, "houfeng_record_deletion_worker_password": true, "houfeng_migrator_password": true},
		"processor":            {"houfeng_runtime_password": true},
		"local-namespace-init": {"houfeng_platform_admin_password": true},
	}
	secrets := filepath.Join(deployment, "data", "secrets")
	groups, err := os.ReadDir(secrets)
	if err != nil || len(groups) != len(secretGroups) {
		return errors.New("restore secret groups differ from ordinary Compose")
	}
	for _, group := range groups {
		allowedFiles, ok := secretGroups[group.Name()]
		if !ok || !group.IsDir() {
			return errors.New("unexpected restore secret group")
		}
		children, err := os.ReadDir(filepath.Join(secrets, group.Name()))
		if err != nil || len(children) != len(allowedFiles) {
			return errors.New("incomplete restore secret group")
		}
		for _, child := range children {
			if !allowedFiles[child.Name()] || !child.Type().IsRegular() {
				return errors.New("unexpected restore secret file")
			}
			var st unix.Stat_t
			mode, gid := uint32(0400), uint32(10002)
			if group.Name() == "processor" {
				mode, gid = 0040, 10001
			}
			if group.Name() == "local-namespace-init" {
				mode, gid = 0440, 10001
			}
			if unix.Lstat(filepath.Join(secrets, group.Name(), child.Name()), &st) != nil || st.Mode&0777 != mode || st.Uid != 10002 || st.Gid != gid || st.Nlink != 1 {
				return errors.New("restore secret file permissions differ from ordinary Compose")
			}
		}
	}
	optional := filepath.Join(deployment, "optional-secrets")
	if _, err := os.Lstat(optional); err == nil {
		children, err := os.ReadDir(optional)
		if err != nil {
			return err
		}
		for _, child := range children {
			if !child.IsDir() || (child.Name() != "comparison-keyring" && child.Name() != "s3") {
				return errors.New("unexpected optional secret scope")
			}
		}
		if err := filepath.WalkDir(optional, func(path string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			var st unix.Stat_t
			if unix.Lstat(path, &st) != nil || st.Uid != 10001 || st.Gid != 10001 {
				return errors.New("invalid optional secret ownership")
			}
			if entry.IsDir() {
				if st.Mode&0777 != 0700 {
					return errors.New("invalid optional secret directory mode")
				}
			} else if !entry.Type().IsRegular() || st.Mode&0777 != 0400 || st.Nlink != 1 {
				return errors.New("invalid optional secret file")
			}
			return nil
		}); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func restoreCheckImages(ctx context.Context, id recordbackup.ComposeBundleIdentity, target string) error {
	if !immutableImagePattern.MatchString(id.Build) || !immutableImagePattern.MatchString(id.DatabaseImage) || !immutableImagePattern.MatchString(target) || id.Platform == "" {
		return errors.New("restore bundle does not contain immutable image identities")
	}
	for _, image := range []string{id.Build, id.DatabaseImage, target} {
		actual, err := imageID(ctx, image)
		if err != nil || actual != image {
			return errors.New("restore requires the exact locally available images")
		}
		out, err := docker(ctx, "image", "inspect", "--format", "{{.Os}}/{{.Architecture}}", image)
		if err != nil || strings.TrimSpace(string(out)) != id.Platform {
			return errors.New("restore image platform mismatch")
		}
	}
	pg, err := imageID(ctx, "postgres:16.12")
	if err != nil || pg != id.DatabaseImage {
		return errors.New("ordinary PostgreSQL image tag does not match the bundle")
	}
	if target != id.Build {
		return restoreCheckForwardContracts(ctx, id.Build, target)
	}
	return nil
}

// Fresh admission fixes the participant choice before the operation can start
// resources. Only a proven historical same-image C84/C85 may use another CLI.
func restoreAdmitController(ctx context.Context, id recordbackup.ComposeBundleIdentity, target string) (bool, string, error) {
	if err := restoreCheckImages(ctx, id, target); err != nil {
		return false, "", err
	}
	controller, err := restoreDigestFile("/proc/self/exe")
	if err != nil {
		return false, "", errors.New("restore controller identity unavailable")
	}
	imageController, err := restoreImageExecutableDigest(ctx, target, "/usr/local/bin/houfeng-restore")
	if err != nil {
		return false, "", err
	}
	evidence, version, err := restoreEvidenceAdmission(ctx, target)
	if err != nil {
		return false, "", err
	}
	binding, err := restoreSelectController(evidence, version, id.Build, target, controller, imageController)
	return evidence, binding, err
}

func restoreSelectController(evidence bool, version uint64, source, target, controller, imageController string) (string, error) {
	if controller == imageController {
		return "", nil
	}
	if !evidence && source == target && (version == 84 || version == 85) {
		return controller, nil
	}
	return "", errors.New("restore controller does not match the candidate image")
}

func restoreValidateControllerBinding(op restoreOperation, target string) error {
	if op.Version == 5 {
		if target != op.Identity.Build || !restoreSHA256.MatchString(op.ControllerSHA256) {
			return errors.New("invalid restore controller binding")
		}
		return nil
	}
	if op.ControllerSHA256 != "" {
		return errors.New("invalid restore controller binding")
	}
	return nil
}

// The protected binding is applicable only to historical same-image receipts.
// Completion also requires the exact measured controller; standalone verify does not.
func restoreCheckReceiptController(ctx context.Context, op restoreOperation, target string, completion bool) error {
	if err := restoreValidateControllerBinding(op, target); err != nil {
		return err
	}
	if !completion {
		return nil
	}
	controller, err := restoreDigestFile("/proc/self/exe")
	if err != nil {
		return errors.New("restore controller identity unavailable")
	}
	if op.ControllerSHA256 != "" {
		return restoreValidateControllerCompletion(op.ControllerSHA256, controller, "")
	}
	imageController, err := restoreImageExecutableDigest(ctx, target, "/usr/local/bin/houfeng-restore")
	if err != nil {
		return errors.New("restore controller does not match the candidate image")
	}
	return restoreValidateControllerCompletion("", controller, imageController)
}

func restoreValidateControllerCompletion(binding, controller, imageController string) error {
	if binding != "" {
		if controller != binding {
			return errors.New("restore controller differs from the operation")
		}
		return nil
	}
	if controller != imageController {
		return errors.New("restore controller does not match the candidate image")
	}
	return nil
}

func restoreCheckBundle(ctx context.Context, root string, summary recordbackup.ComposeBundleSummary, source *sourceCaptureSnapshotExpectation) (string, error) {
	id := summary.Identity
	deployment := filepath.Join(root, "deployment")
	if err := restoreDeploymentScope(deployment, source); err != nil {
		return "", err
	}
	if err := verifyComposeAssets(ctx, deployment, id.Build); err != nil {
		return "", err
	}
	state, err := recordauthority.LoadComposeState(filepath.Join(deployment, "data", "records-authority"))
	if err != nil || state.MembershipVersion != 2 || string(state.DeploymentID) != id.DeploymentID ||
		recordauthority.VerifyActivationReceipt(filepath.Join(deployment, "data", "records-authority"), state) != nil ||
		recordauthority.VerifyMembershipRotationReceipt(filepath.Join(deployment, "data", "records-authority"), state) != nil {
		return "", errors.New("restore signed Compose authority does not match the bundle")
	}
	published, err := os.ReadFile(filepath.Join(deployment, "data", "center-config", "deployment-id"))
	if err != nil || strings.TrimSpace(string(published)) != id.DeploymentID {
		return "", errors.New("restore deployment identity does not match the published identity")
	}
	out, err := compose(ctx, deployment, "config", "--environment")
	if err != nil {
		return "", errors.New("restore Compose configuration is invalid")
	}
	var image, session, files string
	for _, line := range strings.Split(string(out), "\n") {
		key, value, found := strings.Cut(line, "=")
		if !found {
			continue
		}
		switch key {
		case "HOUFENG_IMAGE":
			if image != "" {
				return "", errors.New("duplicate Compose image")
			}
			image = value
		case "HOUFENG_SESSION_HMAC_KEY":
			if session != "" {
				return "", errors.New("duplicate session key")
			}
			session = value
		case "COMPOSE_FILE":
			files = value
		}
	}
	if composeProxyOverlay(files) == "" {
		return "", errors.New("restore requires the ordinary Compose base and exactly one proxy overlay")
	}
	if image == "" || session == "" {
		return "", errors.New("restore Compose image or session configuration is missing")
	}
	if _, err := restoreWorkerRecipe(ctx, deployment, "", composeProxyOverlay(files), id.Build, false); err != nil {
		return "", err
	}
	dbImage, err := imageID(ctx, "postgres:16.12")
	if err != nil || dbImage != id.DatabaseImage {
		return "", errors.New("ordinary PostgreSQL image tag does not match the bundle")
	}
	f, err := os.Open(filepath.Join(root, "roles.sql"))
	if err != nil {
		return "", err
	}
	_, err = restoreGlobals(f)
	f.Close()
	if err != nil {
		return "", err
	}
	return session, nil
}

// restoreDRSelection canonicalizes the operator's exact session exclusions so
// the operation, participant intent and all retries refer to the same decision.
func restoreDRSelection(o Options) (string, error) {
	if !o.DisasterRecovery {
		if len(o.ExcludedSessions) != 0 {
			return "", errors.New("session exclusions require disaster recovery")
		}
		return "", nil
	}
	ids := append([]string{}, o.ExcludedSessions...)
	sort.Strings(ids)
	for i, id := range ids {
		if !recoverySessionName.MatchString(id) || (i > 0 && ids[i-1] == id) {
			return "", errors.New("invalid or duplicate excluded Agent session")
		}
	}
	body, err := json.Marshal(ids)
	if err != nil || len(body) > 1<<20 {
		return "", errors.New("invalid excluded Agent sessions")
	}
	return string(body), nil
}

// RestorePlan authenticates and checks the bundle without changing the target.
func RestorePlan(ctx context.Context, o Options) (Report, error) {
	if _, err := restoreDRSelection(o); err != nil {
		return Report{}, err
	}
	if err := checkLocalDocker(ctx); err != nil {
		return Report{}, err
	}
	target, project, err := restoreTarget(o)
	if err != nil {
		return Report{}, err
	}
	if err = restoreEmptyTarget(target); err != nil {
		return Report{}, err
	}
	if err = restoreNoProjectResources(ctx, project); err != nil {
		return Report{}, err
	}
	summary, err := recordbackup.OpenComposeBundle(ctx, o.Archive, "", o.IdentityPath)
	if err != nil {
		return Report{}, err
	}
	targetImage := restoreSelectedImage(o.TargetImageID, summary.Identity.Build)
	evidence, controller, err := restoreAdmitController(ctx, summary.Identity, targetImage)
	if err != nil {
		return Report{}, err
	}
	if o.DisasterRecovery && (!evidence || controller != "" || targetImage != summary.Identity.Build) {
		return Report{}, errors.New("disaster recovery requires the current ordinary same-image restore participant")
	}
	return restoreSelectedReport("planned", summary, targetImage), nil
}

// Pin the restored project and image without requiring an extra operator edit.
func restorePinEnvironment(path, project, image string) error {
	body, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	lines := strings.Split(string(body), "\n")
	result := make([]string, 0, len(lines)+2)
	images := 0
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "export ") {
			trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "export "))
		}
		key, _, found := strings.Cut(trimmed, "=")
		if found && (strings.TrimSpace(key) == "HOUFENG_IMAGE" || strings.TrimSpace(key) == "COMPOSE_PROJECT_NAME") {
			if strings.TrimSpace(key) == "HOUFENG_IMAGE" {
				images++
			}
			continue
		}
		result = append(result, line)
	}
	if images != 1 {
		return errors.New("restore requires one ordinary Compose image setting")
	}
	result = append(result, "HOUFENG_IMAGE="+image, "COMPOSE_PROJECT_NAME="+project, "")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	_, err = io.WriteString(f, strings.Join(result, "\n"))
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}

// The asset was authenticated against image before this is called. Recipe
// membership, rather than an operator variable, selects the worker topology.
func restoreWorkerRecipe(ctx context.Context, dir, project, overlay, image string, pinned bool) (bool, error) {
	body, err := composeConfigCommand(ctx, dir, project, overlay, "config", "--format", "json")
	var config captureCompose
	if err != nil || json.Unmarshal(body, &config) != nil {
		return false, errors.New("cannot resolve authenticated restore recipe")
	}
	worker, ok := config.Services["houfeng-record-deletion-worker"]
	if !ok {
		return false, nil
	}
	if pinned && worker.Image != image {
		return false, errors.New("restore worker image differs from candidate")
	}
	if _, err = restoreImageExecutableDigest(ctx, image, "/usr/local/bin/houfeng-record-deletion-worker"); err != nil {
		return false, err
	}
	return true, nil
}

// Reuse the target's credential commitment checks and atomic publisher while
// the isolated restored database is live. The archived groups remain the
// only inputs; the worker-only derivative is sealed with the stopped target.
func restoreStageWorkerSecret(ctx context.Context, op restoreOperation, deployment, image string) error {
	data := filepath.Join(deployment, "data")
	secrets := filepath.Join(data, "secrets")
	_, err := docker(ctx, "run", "--rm", "--pull=never", "--network", op.Network,
		"--user=10002:10002", "--group-add=10001", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges",
		"-e", "HOUFENG_RECORD_DELETION_WORKER_WIRED=true",
		"--mount", restoreDockerMount(secrets, "/state/secrets", false),
		"--mount", restoreDockerMount(filepath.Join(secrets, "db-init"), "/run/secrets", true),
		"--mount", restoreDockerMount(data, "/var/lib/houfeng", true),
		"--mount", restoreDockerMount(filepath.Join(deployment, "maintenance"), "/var/lib/houfeng-maintenance", false),
		"--tmpfs", "/var/lib/houfeng/secrets:mode=000,size=4096",
		"--entrypoint", "/usr/local/bin/houfeng-record-platform-admin", image, "deploy-stage-secrets", "--scope", "compose")
	if err != nil {
		return errors.New("restore worker credential staging failed")
	}
	return nil
}

func restoreValidatePinnedConfig(ctx context.Context, dir, project string, id recordbackup.ComposeBundleIdentity, expectedSession string) (bool, error) {
	var st unix.Stat_t
	if unix.Lstat(filepath.Join(dir, ".env"), &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&0777 != 0600 || st.Uid != 0 || st.Gid != 0 || st.Nlink != 1 {
		return false, errors.New("restored Compose environment is not protected")
	}
	out, err := compose(ctx, dir, "config", "--environment")
	if err != nil {
		return false, errors.New("restored Compose configuration is invalid")
	}
	values := composeEnvironment(out)
	overlay := composeProxyOverlay(values["COMPOSE_FILE"])
	if values["HOUFENG_IMAGE"] != id.Build || values["COMPOSE_PROJECT_NAME"] != project ||
		overlay == "" ||
		(expectedSession != "" && values["HOUFENG_SESSION_HMAC_KEY"] != expectedSession) {
		return false, errors.New("restored Compose environment does not match its operation")
	}
	if _, err := composeConfigCommand(ctx, dir, project, overlay, "config", "--quiet"); err != nil {
		return false, errors.New("restored Compose proxy configuration is invalid")
	}
	pg, err := imageID(ctx, "postgres:16.12")
	if err != nil || pg != id.DatabaseImage {
		return false, errors.New("ordinary PostgreSQL image tag does not match the bundle")
	}
	return restoreWorkerRecipe(ctx, dir, project, overlay, id.Build, true)
}

func restorePrepareDeployment(deployment string) error {
	data := filepath.Join(deployment, "data")
	if err := os.Chown(deployment, 0, 0); err != nil {
		return err
	}
	if err := os.Chmod(deployment, 0755); err != nil {
		return err
	}
	if err := os.Chown(data, 10002, 10002); err != nil {
		return err
	}
	if err := os.Chmod(data, 0750); err != nil {
		return err
	}
	for _, name := range []string{"compose.yaml", "compose.proxy-host.yaml", "compose.proxy-network.yaml"} {
		path := filepath.Join(deployment, name)
		if err := os.Chown(path, 0, 0); err != nil {
			return err
		}
		if err := os.Chmod(path, 0644); err != nil {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		err = f.Sync()
		f.Close()
		if err != nil {
			return err
		}
	}
	if err := restoreSyncDir(data); err != nil {
		return err
	}
	return restoreSyncDir(deployment)
}

func restoreOptionalDirectories(deployment string) error {
	root := filepath.Join(deployment, "optional-secrets")
	for _, path := range []string{root, filepath.Join(root, "comparison-keyring"), filepath.Join(root, "s3")} {
		if err := os.Mkdir(path, 0700); err != nil {
			if !errors.Is(err, os.ErrExist) {
				return err
			}
			continue
		}
		if err := os.Chown(path, 10001, 10001); err != nil {
			return err
		}
		if err := restoreSyncDir(filepath.Dir(path)); err != nil {
			return err
		}
	}
	return nil
}

func restoreInspectIsolation(ctx context.Context, database string, op restoreOperation) error {
	body, err := docker(ctx, "inspect", database)
	if err != nil {
		return err
	}
	var containers []struct {
		ID     string `json:"Id"`
		Image  string `json:"Image"`
		Config struct {
			Labels map[string]string `json:"Labels"`
		} `json:"Config"`
		HostConfig struct {
			PortBindings  map[string]json.RawMessage `json:"PortBindings"`
			RestartPolicy struct {
				Name string `json:"Name"`
			} `json:"RestartPolicy"`
		} `json:"HostConfig"`
		NetworkSettings struct {
			Networks map[string]json.RawMessage `json:"Networks"`
		} `json:"NetworkSettings"`
	}
	if json.Unmarshal(body, &containers) != nil || len(containers) != 1 {
		return errors.New("cannot inspect isolated restore database")
	}
	c := containers[0]
	if c.ID != op.DatabaseID || c.Image != op.Identity.DatabaseImage || c.Config.Labels["houfeng.restore.operation"] != op.OperationID || len(c.HostConfig.PortBindings) != 0 || c.HostConfig.RestartPolicy.Name != "no" || len(c.NetworkSettings.Networks) != 1 || c.NetworkSettings.Networks[op.Network] == nil {
		return errors.New("restore database isolation or image mismatch")
	}
	body, err = docker(ctx, "network", "inspect", op.Network)
	if err != nil {
		return err
	}
	var networks []struct {
		ID       string            `json:"Id"`
		Internal bool              `json:"Internal"`
		Labels   map[string]string `json:"Labels"`
	}
	if json.Unmarshal(body, &networks) != nil || len(networks) != 1 || networks[0].ID != op.NetworkID || !networks[0].Internal || networks[0].Labels["houfeng.restore.operation"] != op.OperationID {
		return errors.New("restore network is not the private operation network")
	}
	return nil
}

// The watchdog owns the start operation: a controller death during Docker
// start cannot race a premature stop. EOF on its private pipe stops the exact
// labeled container even after SIGKILL of the controller.
type restoreWatchdog struct {
	input io.WriteCloser
	cmd   *exec.Cmd
}

func restoreStartWatchdog(database, operation string) (*restoreWatchdog, error) {
	const script = `trap '' PIPE
IFS= read -r command || exit 0
[ "$command" = start ] || exit 1
/usr/bin/docker --host unix:///var/run/docker.sock start "$1" >/dev/null
started=$?
if [ "$started" = 0 ]; then
  printf 'started\n' || :
  IFS= read -r command || :
fi
label=$(/usr/bin/docker --host unix:///var/run/docker.sock inspect --format '{{index .Config.Labels "houfeng.restore.operation"}}' "$1") || exit 1
[ "$label" = "$2" ] || exit 1
/usr/bin/docker --host unix:///var/run/docker.sock stop --time 10 "$1" >/dev/null || exit 1
[ "$started" = 0 ]`
	cmd := exec.Command("/bin/sh", "-c", script, "houfeng-restore-watchdog", database, operation)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stderr = io.Discard
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		input.Close()
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		input.Close()
		return nil, err
	}
	w := &restoreWatchdog{input: input, cmd: cmd}
	if _, err = io.WriteString(input, "start\n"); err != nil {
		w.stop()
		return nil, err
	}
	var ready [8]byte
	if _, err = io.ReadFull(output, ready[:]); err != nil || string(ready[:]) != "started\n" {
		w.stop()
		return nil, errors.New("restore database watchdog could not start")
	}
	return w, nil
}

func (w *restoreWatchdog) stop() error {
	if w == nil || w.cmd == nil {
		return nil
	}
	_ = w.input.Close()
	err := w.cmd.Wait()
	w.cmd = nil
	return err
}

func restoreDockerMount(source, target string, readOnly bool) string {
	value := "type=bind,src=" + source + ",dst=" + target
	if readOnly {
		value += ",readonly"
	}
	return value
}

func restoreParticipantCommand(ctx context.Context, op restoreOperation, dir, command string) ([]byte, error) {
	data := filepath.Join(dir, "data")
	image := op.Identity.Build
	if command != "deploy-restore-local-namespace" && restoreForwardVersion(op.Version) {
		image = op.TargetImageID
	}
	args := []string{"run", "--rm", "--pull=never", "--network", op.Network, "--user", "0:0", "--cap-drop=ALL", "--cap-add=CHOWN", "--cap-add=DAC_OVERRIDE", "--cap-add=FOWNER", "--security-opt=no-new-privileges", "--read-only", "--mount", restoreDockerMount(filepath.Join(data, "attachments"), "/var/lib/houfeng/attachments", false), "--mount", restoreDockerMount(filepath.Join(data, "local-namespace-init"), "/var/lib/houfeng/local-namespace-init", false), "--mount", restoreDockerMount(filepath.Join(data, "records-authority"), "/var/lib/houfeng/records-authority", true), "--mount", restoreDockerMount(filepath.Join(data, "center-config"), "/var/lib/houfeng/center-config", true), "--mount", restoreDockerMount(filepath.Join(data, "secrets", "db-init"), "/run/houfeng-restore/db-init", true), "--mount", restoreDockerMount(filepath.Join(data, "secrets", "processor"), "/run/houfeng-restore/processor", true), "--mount", restoreDockerMount(filepath.Join(data, "secrets", "local-namespace-init"), "/run/houfeng-restore/local-namespace-init", true), "--mount", restoreDockerMount(filepath.Join(data, "secrets", "db-init", "houfeng_migrator_password"), "/run/secrets/houfeng_migrator_password", true), "--mount", restoreDockerMount(filepath.Join(data, "secrets", "local-namespace-init", "houfeng_platform_admin_password"), "/run/secrets/houfeng_platform_admin_password", true), "--mount", restoreDockerMount(filepath.Join(filepath.Dir(dir), "..", "intent.json"), "/run/houfeng-restore/intent.json", true), "--entrypoint", "/usr/local/bin/houfeng-record-platform-admin", image, command}
	if command == "deploy-restore-local-namespace" {
		args = append(args, "--scope", "compose")
	}
	return captureLimitedDocker(ctx, 1024, args...)
}

func restoreNamespaceCommand(ctx context.Context, op restoreOperation, dir string, verify bool) error {
	command := "deploy-restore-local-namespace"
	if verify {
		command = "deploy-verify-restored-local-namespace"
	}
	_, err := restoreParticipantCommand(ctx, op, dir, command)
	return err
}

func restoreWaitDatabase(ctx context.Context, id string) error {
	deadline := time.NewTimer(2 * time.Minute)
	defer deadline.Stop()
	for {
		if _, err := docker(ctx, "exec", id, "pg_isready", "-h", "127.0.0.1", "-U", "postgres", "-d", "postgres"); err == nil {
			return nil
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-deadline.C:
			timer.Stop()
			return errors.New("restore PostgreSQL did not become ready")
		case <-timer.C:
		}
	}
}

func restoreDigestFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// RestoreApply leaves failed attempts in a private durable operation directory;
// the named target is published only after independent namespace readback.
func RestoreApply(ctx context.Context, o Options) (Report, error) {
	excluded, err := restoreDRSelection(o)
	if err != nil {
		return Report{}, err
	}
	if err := checkLocalDocker(ctx); err != nil {
		return Report{}, err
	}
	target, project, err := restoreTarget(o)
	if err != nil {
		return Report{}, err
	}
	// A controller may die after the atomic publication but before its receipt.
	// Verify that exact target and finish its receipt instead of starting over.
	if _, statErr := os.Lstat(target + ".houfeng-restore/operation.json"); statErr == nil {
		if _, targetErr := os.Lstat(target); targetErr == nil {
			report, verifyErr := restoreVerify(ctx, o, true)
			if verifyErr != nil {
				return Report{}, verifyErr
			}
			report.Stage = "applied"
			return report, nil
		}
	}
	if err = restoreEmptyTarget(target); err != nil {
		return Report{}, err
	}
	if err = restoreNoProjectResources(ctx, project); err != nil {
		return Report{}, err
	}
	opdir := target + ".houfeng-restore"
	if err = os.Mkdir(opdir, 0700); err != nil {
		return Report{}, errors.New("restore operation already exists or cannot be created; use a new empty target")
	}
	if err = restoreSyncDir(filepath.Dir(opdir)); err != nil {
		return Report{}, err
	}
	id, err := restoreNewUUID()
	if err != nil {
		return Report{}, err
	}
	op := restoreOperation{Version: 3, Target: target, Project: project, OperationID: id, Stage: "created", Network: "houfeng-restore-" + id, Database: "houfeng-restore-db-" + id, DisasterRecovery: o.DisasterRecovery, ExcludedSessions: excluded}
	if err = restoreWriteJSON(opdir, "operation.json", op, 0600); err != nil {
		return Report{}, err
	}
	bundle := filepath.Join(opdir, "bundle")
	if err = os.Mkdir(bundle, 0700); err != nil {
		return Report{}, err
	}
	summary, err := recordbackup.OpenComposeBundle(ctx, o.Archive, bundle, o.IdentityPath)
	if err != nil {
		return Report{}, err
	}
	deployment := filepath.Join(bundle, "deployment")
	targetImage := restoreSelectedImage(o.TargetImageID, summary.Identity.Build)
	evidence, controller, err := restoreAdmitController(ctx, summary.Identity, targetImage)
	if err != nil {
		return Report{}, err
	}
	if o.DisasterRecovery && (!evidence || controller != "" || targetImage != summary.Identity.Build) {
		return Report{}, errors.New("disaster recovery requires the current ordinary same-image restore participant")
	}
	op.Version = restoreOperationVersion(targetImage != summary.Identity.Build, evidence)
	if controller != "" {
		op.Version, op.ControllerSHA256 = 5, controller
	}
	session, err := restoreCheckBundle(ctx, bundle, summary, nil)
	if err != nil {
		return Report{}, err
	}
	var config restoreConfigSnapshot
	if targetImage != summary.Identity.Build {
		config, err = restoreCaptureConfig(ctx, deployment)
		if err != nil {
			return Report{}, err
		}
	}
	if targetImage != summary.Identity.Build {
		op.TargetImageID = targetImage
		if op.SelectionSHA256, err = restoreWriteForwardSelection(ctx, opdir, op, summary); err != nil {
			return Report{}, err
		}
		if err = restoreInstallComposeAssets(ctx, deployment, targetImage); err != nil {
			return Report{}, err
		}
	}
	if err = os.Chown(filepath.Join(deployment, ".env"), 0, 0); err != nil {
		return Report{}, err
	}
	if err = os.Chmod(filepath.Join(deployment, ".env"), 0600); err != nil {
		return Report{}, err
	}
	if targetImage != summary.Identity.Build {
		err = restoreMaterializeEnvironment(filepath.Join(deployment, ".env"), project, targetImage, config.values)
	} else {
		err = restorePinEnvironment(filepath.Join(deployment, ".env"), project, targetImage)
	}
	if err != nil {
		return Report{}, err
	}
	if targetImage != summary.Identity.Build {
		if err = restoreCompareConfig(ctx, deployment, project, config); err != nil {
			return Report{}, err
		}
	}
	op.Identity, op.ManifestSHA256, op.Files, op.Bytes, op.Stage = summary.Identity, summary.ManifestSHA256, summary.Files, summary.Bytes, "authenticated"
	if err = restoreWriteJSON(opdir, "operation.json", op, 0600); err != nil {
		return Report{}, err
	}
	sealed, err := restoreReadOperation(opdir)
	if err != nil || sealed != op {
		return Report{}, errors.New("restore operation record changed before database startup")
	}
	if _, err = restoreReceiptSelection(opdir, sealed, summary); err != nil {
		return Report{}, err
	}
	intent := restoreIntent{Version: 1, DeploymentID: summary.Identity.DeploymentID, OperationID: id, ManifestSHA256: summary.ManifestSHA256, DisasterRecovery: op.DisasterRecovery, ExcludedSessions: op.ExcludedSessions}
	if err = restoreWriteJSON(opdir, "intent.json", intent, 0400); err != nil {
		return Report{}, err
	}
	pinnedIdentity := summary.Identity
	pinnedIdentity.Build = targetImage
	workerRecipe, err := restoreValidatePinnedConfig(ctx, deployment, project, pinnedIdentity, session)
	if err != nil {
		return Report{}, err
	}
	if err = restoreOptionalDirectories(deployment); err != nil {
		return Report{}, err
	}
	if err = restorePrepareDeployment(deployment); err != nil {
		return Report{}, err
	}
	data := filepath.Join(deployment, "data")
	if err = os.Mkdir(filepath.Join(data, "postgres"), 0700); err != nil {
		return Report{}, errors.New("restore PostgreSQL destination must be absent")
	}
	if err = os.Mkdir(filepath.Join(deployment, "maintenance"), 0755); err != nil {
		return Report{}, errors.New("restore maintenance destination must be absent")
	}
	if err = os.Chmod(filepath.Join(deployment, "maintenance"), 0755); err != nil {
		return Report{}, err
	}
	op.Stage = "starting-isolated-database"
	if err = restoreWriteJSON(opdir, "operation.json", op, 0600); err != nil {
		return Report{}, err
	}
	out, err := docker(ctx, "network", "create", "--internal", "--label", "houfeng.restore.operation="+id, op.Network)
	if err != nil {
		return Report{}, err
	}
	op.NetworkID = strings.TrimSpace(string(out))
	if op.NetworkID == "" {
		return Report{}, errors.New("restore network identity unavailable")
	}
	op.Stage = "network-created"
	if err = restoreWriteJSON(opdir, "operation.json", op, 0600); err != nil {
		return Report{}, err
	}
	out, err = docker(ctx, "create", "--pull=never", "--name", op.Database, "--label", "houfeng.restore.operation="+id, "--restart=no", "--network", op.Network, "--network-alias", "db", "--mount", restoreDockerMount(filepath.Join(data, "postgres"), "/var/lib/postgresql/data", false), "--mount", restoreDockerMount(filepath.Join(data, "secrets", "db-init", "postgres_bootstrap_password"), "/run/secrets/postgres_bootstrap_password", true), "-e", "POSTGRES_USER=postgres", "-e", "POSTGRES_DB=postgres", "-e", "POSTGRES_PASSWORD_FILE=/run/secrets/postgres_bootstrap_password", summary.Identity.DatabaseImage)
	if err != nil {
		return Report{}, err
	}
	dbID := strings.TrimSpace(string(out))
	if dbID == "" {
		return Report{}, errors.New("restore database identity unavailable")
	}
	op.DatabaseID, op.Stage = dbID, "database-created"
	if err = restoreWriteJSON(opdir, "operation.json", op, 0600); err != nil {
		return Report{}, err
	}
	watchdog, err := restoreStartWatchdog(dbID, id)
	if err != nil {
		return Report{}, err
	}
	defer watchdog.stop()
	op.Stage = "database-running"
	if err = restoreWriteJSON(opdir, "operation.json", op, 0600); err != nil {
		return Report{}, err
	}
	if err = restoreInspectIsolation(ctx, dbID, op); err != nil {
		return Report{}, err
	}
	if err = restoreWaitDatabase(ctx, dbID); err != nil {
		return Report{}, err
	}
	roleFile, err := os.Open(filepath.Join(bundle, "roles.sql"))
	if err != nil {
		return Report{}, err
	}
	globals, err := restoreGlobals(roleFile)
	roleFile.Close()
	if err != nil {
		return Report{}, err
	}
	if err = dockerIO(ctx, bytes.NewReader(globals), io.Discard, "exec", "-i", dbID, "psql", "-X", "-U", "postgres", "-d", "postgres", "--set=ON_ERROR_STOP=1"); err != nil {
		return Report{}, err
	}
	dump, err := os.Open(filepath.Join(bundle, "database.dump"))
	if err != nil {
		return Report{}, err
	}
	err = dockerIO(ctx, dump, io.Discard, "exec", "-i", dbID, "pg_restore", "-U", "postgres", "-d", "postgres", "--create", "--exit-on-error")
	dump.Close()
	if err != nil {
		return Report{}, err
	}
	if err = restoreSequences(ctx, dbID, bundle); err != nil {
		return Report{}, err
	}
	op.Stage = "database-restored"
	if err = restoreWriteJSON(opdir, "operation.json", op, 0600); err != nil {
		return Report{}, err
	}
	prepareArgs := []string{"run", "--rm", "--pull=never", "--network=none", "--user=0:0", "--cap-drop=ALL", "--cap-add=CHOWN", "--cap-add=DAC_OVERRIDE", "--cap-add=FOWNER", "--security-opt=no-new-privileges"}
	if workerRecipe {
		prepareArgs = append(prepareArgs, "-e", "HOUFENG_RECORD_DELETION_WORKER_WIRED=true")
		prepareArgs = append(prepareArgs, "--mount", restoreDockerMount(filepath.Join(deployment, "data"), "/state", false))
	}
	prepareArgs = append(prepareArgs, "--mount", restoreDockerMount(filepath.Join(deployment, "maintenance"), "/var/lib/houfeng-maintenance", false), "--entrypoint", "/usr/local/bin/houfeng-record-platform-admin", targetImage, "deploy-prepare-storage", "--scope", "compose")
	_, err = docker(ctx, prepareArgs...)
	if err != nil {
		return Report{}, err
	}
	if err = restoreNamespaceCommand(ctx, op, deployment, false); err != nil {
		return Report{}, err
	}
	op.Stage = "namespace-rebound"
	if err = restoreWriteJSON(opdir, "operation.json", op, 0600); err != nil {
		return Report{}, err
	}
	if restoreForwardVersion(op.Version) {
		if err = restoreAdvanceForward(ctx, op, opdir, deployment); err != nil {
			return Report{}, errors.New("restore forward database migration failed")
		}
	}
	if err = restoreNamespaceCommand(ctx, op, deployment, true); err != nil {
		return Report{}, err
	}
	if workerRecipe {
		if err = restoreStageWorkerSecret(ctx, op, deployment, targetImage); err != nil {
			return Report{}, err
		}
	}
	if err = restoreInspectIsolation(ctx, dbID, op); err != nil {
		return Report{}, err
	}
	out, err = docker(ctx, "exec", dbID, "psql", "-X", "-U", "postgres", "-d", "postgres", "-At", "-c", "select system_identifier::text from pg_control_system()")
	if err != nil || !restoreSystemID.MatchString(strings.TrimSpace(string(out))) {
		return Report{}, errors.New("restore database system identity unavailable")
	}
	op.SystemID = strings.TrimSpace(string(out))
	checkAgentCoverage := func() error {
		agentDir := filepath.Join(bundle, "agents")
		if _, err := os.Lstat(agentDir); errors.Is(err, os.ErrNotExist) {
			agentDir = ""
		} else if err != nil {
			return errors.New("cannot inspect restored Agent state")
		}
		coverage, err := stageAgentState(ctx, dbID, session, agentDir, "", "", true)
		if err != nil {
			return err
		}
		if !slices.Equal(coverage.IncludedSessions, summary.AgentState.IncludedSessions) || !slices.Equal(coverage.OmittedActiveSessions, summary.AgentState.OmittedActiveSessions) {
			return errors.New("restored Agent state does not match authenticated coverage")
		}
		return nil
	}
	// The archive coverage describes the cut before DR revokes any sessions.
	if op.DisasterRecovery {
		if err = checkAgentCoverage(); err != nil {
			return Report{}, err
		}
	}
	if restoreEvidenceVersion(op.Version) {
		out, err = restoreParticipantCommand(ctx, op, deployment, "_ordinary-recover-restored-evidence")
		if err != nil {
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				switch exit.ExitCode() {
				case recordbackup.RestoreInvalidOrphanExit:
					return Report{}, errors.New("restore evidence recovery failed: invalid orphan payload")
				case recordbackup.RestoreInvalidAuditExit:
					return Report{}, errors.New("restore evidence recovery failed: inconsistent survivor notification audit")
				}
			}
			return Report{}, errors.New("restore evidence recovery failed")
		}
		switch string(out) {
		case "verified\n":
			op.EvidenceRecovery = "verified"
		case "legacy-incomplete\n":
			op.EvidenceRecovery = "legacy-incomplete"
		default:
			return Report{}, errors.New("invalid restore evidence recovery outcome")
		}
	}
	if err = restoreInspectIsolation(ctx, dbID, op); err != nil {
		return Report{}, err
	}
	if !op.DisasterRecovery {
		if err = checkAgentCoverage(); err != nil {
			return Report{}, err
		}
	}
	out, err = docker(ctx, "exec", dbID, "psql", "-X", "-U", "postgres", "-d", "postgres", "-At", "-c", "select system_identifier::text from pg_control_system()")
	if err != nil {
		return Report{}, err
	}
	if strings.TrimSpace(string(out)) != op.SystemID || !restoreSystemID.MatchString(op.SystemID) {
		return Report{}, errors.New("restore database system identity unavailable")
	}
	op.MarkerSHA256, err = restoreDigestFile(filepath.Join(data, "attachments", ".houfeng-local-namespace"))
	if err != nil {
		return Report{}, err
	}
	if err = watchdog.stop(); err != nil {
		return Report{}, errors.New("restore database did not stop cleanly")
	}
	if _, err = docker(ctx, "rm", dbID); err != nil {
		return Report{}, err
	}
	dbID = ""
	if _, err = docker(ctx, "network", "rm", op.Network); err != nil {
		return Report{}, err
	}
	if err = restoreSyncDir(data); err != nil {
		return Report{}, err
	}
	if err = restoreSyncDir(deployment); err != nil {
		return Report{}, err
	}
	op.Stage = "sealing-stopped-data"
	if err = restoreWriteJSON(opdir, "operation.json", op, 0600); err != nil {
		return Report{}, err
	}
	op.InventorySHA256, err = restoreSealInventory(ctx, opdir, deployment, restoreInventoryOptions{})
	if err != nil {
		return Report{}, err
	}
	op.Stage = "verified-private"
	if err = restoreWriteJSON(opdir, "operation.json", op, 0600); err != nil {
		return Report{}, err
	}
	if err = restoreEmptyTarget(target); err != nil {
		return Report{}, err
	}
	if _, err = os.Lstat(target); err == nil {
		if err = os.Remove(target); err != nil {
			return Report{}, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return Report{}, err
	}
	if err = unix.Renameat2(unix.AT_FDCWD, deployment, unix.AT_FDCWD, target, unix.RENAME_NOREPLACE); err != nil {
		return Report{}, err
	}
	if err = restoreSyncDir(bundle); err != nil {
		return Report{}, err
	}
	if err = restoreSyncDir(filepath.Dir(target)); err != nil {
		return Report{}, err
	}
	op.Stage = "published"
	if err = restoreWriteJSON(opdir, "operation.json", op, 0600); err != nil {
		return Report{}, err
	}
	report, err := restoreVerify(ctx, o, true)
	if err != nil {
		return Report{}, err
	}
	report.Stage = "applied"
	return report, nil
}

// RestoreVerify reopens the authenticated bundle and compares the durable
// receipt with actual target files and the PostgreSQL control-file identity.
func RestoreVerify(ctx context.Context, o Options) (Report, error) {
	return restoreVerify(ctx, o, false)
}

func restoreVerify(ctx context.Context, o Options, completion bool) (Report, error) {
	excluded, err := restoreDRSelection(o)
	if err != nil {
		return Report{}, err
	}
	if err := checkLocalDocker(ctx); err != nil {
		return Report{}, err
	}
	target, project, err := restoreTarget(o)
	if err != nil {
		return Report{}, err
	}
	opdir := target + ".houfeng-restore"
	op, err := restoreReadOperation(opdir)
	if err != nil || (op.Stage != "published" && op.Stage != "verified-private") || op.Target != target || op.Project != project {
		return Report{}, errors.New("restore operation is not complete")
	}
	if op.DisasterRecovery != o.DisasterRecovery || op.ExcludedSessions != excluded {
		return Report{}, errors.New("disaster recovery selection differs from the operation")
	}
	if op.DisasterRecovery {
		body, readErr := readPrivateRecoveryFile(filepath.Join(opdir, "intent.json"), 2<<20)
		want, marshalErr := json.Marshal(restoreIntent{Version: 1, DeploymentID: op.Identity.DeploymentID, OperationID: op.OperationID, ManifestSHA256: op.ManifestSHA256, DisasterRecovery: op.DisasterRecovery, ExcludedSessions: op.ExcludedSessions})
		if readErr != nil || marshalErr != nil || !bytes.Equal(body, append(want, '\n')) {
			return Report{}, errors.New("disaster recovery intent differs from the operation")
		}
	}
	if err = restoreValidateEvidenceOutcome(op); err != nil {
		return Report{}, err
	}
	summary, err := recordbackup.OpenComposeBundle(ctx, o.Archive, "", o.IdentityPath)
	if err != nil {
		return Report{}, err
	}
	if summary.Identity != op.Identity || summary.ManifestSHA256 != op.ManifestSHA256 || summary.Files != op.Files || summary.Bytes != op.Bytes {
		return Report{}, errors.New("restore operation does not match the authenticated bundle")
	}
	targetImage, err := restoreReceiptSelection(opdir, op, summary)
	if err != nil {
		return Report{}, err
	}
	if (completion || o.TargetImageID != "") && restoreSelectedImage(o.TargetImageID, summary.Identity.Build) != targetImage {
		return Report{}, errors.New("restore target selection differs from the operation")
	}
	if err = restoreCheckImages(ctx, summary.Identity, targetImage); err != nil {
		return Report{}, err
	}
	if err = restoreCheckReceiptController(ctx, op, targetImage, completion); err != nil {
		return Report{}, err
	}
	if err = restoreCheckStopped(ctx, op); err != nil {
		return Report{}, err
	}
	if err = restoreVerifyInventory(ctx, opdir, target, op.InventorySHA256, restoreInventoryOptions{}); err != nil {
		return Report{}, err
	}
	if err = verifyComposeAssets(ctx, target, targetImage); err != nil {
		return Report{}, err
	}
	pinnedIdentity := op.Identity
	pinnedIdentity.Build = targetImage
	if _, err = restoreValidatePinnedConfig(ctx, target, project, pinnedIdentity, ""); err != nil {
		return Report{}, err
	}
	marker, err := restoreDigestFile(filepath.Join(target, "data", "attachments", ".houfeng-local-namespace"))
	if err != nil || marker != op.MarkerSHA256 {
		return Report{}, errors.New("restored namespace marker changed")
	}
	out, err := docker(ctx, "run", "--rm", "--pull=never", "--network=none", "--read-only", "--user=999:999", "--mount", restoreDockerMount(filepath.Join(target, "data", "postgres"), "/var/lib/postgresql/data", true), "--entrypoint", "pg_controldata", op.Identity.DatabaseImage, "/var/lib/postgresql/data")
	if err != nil {
		return Report{}, err
	}
	var systemID string
	for _, line := range strings.Split(string(out), "\n") {
		key, value, found := strings.Cut(line, ":")
		if found && strings.TrimSpace(key) == "Database system identifier" {
			systemID = strings.TrimSpace(value)
		}
	}
	if systemID != op.SystemID || !restoreSystemID.MatchString(systemID) {
		return Report{}, errors.New("restored PostgreSQL identity changed")
	}
	if err = restoreCheckStopped(ctx, op); err != nil {
		return Report{}, err
	}
	if op.Stage == "verified-private" {
		// Ensure the target rename is durable before advancing the receipt.
		if err = restoreSyncDir(filepath.Join(opdir, "bundle")); err != nil {
			return Report{}, err
		}
		if err = restoreSyncDir(filepath.Dir(target)); err != nil {
			return Report{}, err
		}
		op.Stage = "published"
		if err = restoreWriteJSON(opdir, "operation.json", op, 0600); err != nil {
			return Report{}, err
		}
	}
	report := restoreSelectedReport("verified", summary, targetImage)
	report.EvidenceRecovery = op.EvidenceRecovery
	return report, nil
}

func restoreValidateEvidenceOutcome(op restoreOperation) error {
	if restoreEvidenceVersion(op.Version) {
		if op.EvidenceRecovery == "verified" || op.EvidenceRecovery == "legacy-incomplete" {
			return nil
		}
		return errors.New("restore evidence recovery outcome unavailable")
	}
	if (op.Version == 1 || op.Version == 2 || op.Version == 5) && op.EvidenceRecovery == "" {
		return nil
	}
	return errors.New("invalid legacy restore evidence outcome")
}

// The inventory contains no file contents. It is streamed to the private
// operation directory and binds both the stopped deployment and Agent handoff.
type restoreInventoryEntry struct {
	Path   string            `json:"path"`
	Absent bool              `json:"absent,omitempty"`
	Device uint64            `json:"device,omitempty"`
	Inode  uint64            `json:"inode,omitempty"`
	Mode   uint32            `json:"mode,omitempty"`
	UID    uint32            `json:"uid,omitempty"`
	GID    uint32            `json:"gid,omitempty"`
	Mtime  [2]int64          `json:"mtime,omitempty"`
	Ctime  *[2]int64         `json:"ctime,omitempty"`
	Size   int64             `json:"size,omitempty"`
	SHA256 string            `json:"sha256,omitempty"`
	Xattrs map[string][]byte `json:"xattrs,omitempty"`
}

func restoreInventoryXattrs(fd int) (map[string][]byte, error) {
	n, err := unix.Flistxattr(fd, nil)
	if errors.Is(err, unix.ENOTSUP) {
		return nil, nil
	}
	if err != nil || n > 65536 {
		return nil, errors.New("cannot inventory restore extended attributes")
	}
	if n == 0 {
		return nil, nil
	}
	list := make([]byte, n)
	if got, err := unix.Flistxattr(fd, list); err != nil || got != n || list[n-1] != 0 {
		return nil, errors.New("restore extended attributes changed during inventory")
	}
	attrs := make(map[string][]byte)
	for _, name := range strings.Split(string(list[:n-1]), "\x00") {
		if name == "" {
			return nil, errors.New("invalid restore extended attribute")
		}
		size, err := unix.Fgetxattr(fd, name, nil)
		if err != nil || size > 65536 {
			return nil, errors.New("cannot inventory restore extended attribute")
		}
		value := make([]byte, size)
		if got, err := unix.Fgetxattr(fd, name, value); err != nil || got != size {
			return nil, errors.New("restore extended attribute changed during inventory")
		}
		attrs[name] = value
	}
	return attrs, nil
}

type restoreInventoryOptions struct {
	sourceAttachments bool
	skip              func(string) bool
	protected         *sourceRestorePrepared
	liveDevice        uint64
}

func restoreInventoryNode(ctx context.Context, f *os.File, path string, out *json.Encoder, options restoreInventoryOptions, links *sourceRestoreAttachmentLinks) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !utf8.ValidString(path) {
		return errors.New("restore inventory contains a non-UTF-8 path")
	}
	fd := int(f.Fd())
	var before, after unix.Stat_t
	if err := unix.Fstat(fd, &before); err != nil {
		return err
	}
	kind := before.Mode & unix.S_IFMT
	if options.liveDevice != 0 {
		if uint64(before.Dev) != options.liveDevice {
			return errors.New("restore inventory crossed its protected volume")
		}
		// A Btrfs subvolume root has inode 256, including one reached without
		// a mount boundary. Check only these directory candidates.
		if kind == unix.S_IFDIR && before.Ino == 256 && options.protected.Btrfs.Binding.Check(fd, options.protected.Btrfs.Device) != nil {
			return errors.New("restore inventory crossed its protected subvolume")
		}
	}
	if kind != unix.S_IFDIR && kind != unix.S_IFREG {
		return errors.New("restore inventory contains an unsupported file type")
	}
	linked := kind == unix.S_IFREG && before.Nlink != 1
	if linked && (!options.sourceAttachments || before.Nlink != 2) {
		return errors.New("restore inventory contains a hard-linked file")
	}
	attrs, err := restoreInventoryXattrs(fd)
	if err != nil {
		return err
	}
	entry := restoreInventoryEntry{Path: path, Device: uint64(before.Dev), Inode: before.Ino, Mode: before.Mode, UID: before.Uid, GID: before.Gid, Mtime: [2]int64{before.Mtim.Sec, before.Mtim.Nsec}, Xattrs: attrs}
	// The deployment root's ctime changes when it is atomically published.
	if path != "deployment" {
		entry.Ctime = &[2]int64{before.Ctim.Sec, before.Ctim.Nsec}
	}
	if kind == unix.S_IFREG {
		h := sha256.New()
		n, err := io.Copy(h, backupContextReader{ctx: ctx, reader: f})
		if err != nil {
			return err
		}
		if n != before.Size {
			return errors.New("restore file size changed during inventory")
		}
		entry.Size, entry.SHA256 = n, hex.EncodeToString(h.Sum(nil))
		if linked && !links.observe(entry) {
			return errors.New("restore attachment hardlink is not an exact materialization pair")
		}
	}
	if options.liveDevice != 0 {
		entry.Device = options.protected.Btrfs.Device
	}
	if err := out.Encode(entry); err != nil {
		return err
	}
	if kind == unix.S_IFDIR {
		entries, err := f.ReadDir(-1)
		if err != nil {
			return err
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, child := range entries {
			childPath := path + "/" + child.Name()
			if options.skip != nil && options.skip(childPath) {
				continue
			}
			var childStat unix.Stat_t
			if err := unix.Fstatat(fd, child.Name(), &childStat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
				return err
			}
			childKind := childStat.Mode & unix.S_IFMT
			if childKind != unix.S_IFDIR && childKind != unix.S_IFREG {
				return errors.New("restore inventory contains an unsupported file type")
			}
			var childFD int
			if options.liveDevice != 0 {
				childFD, err = unix.Openat2(fd, child.Name(), &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK, Resolve: unix.RESOLVE_NO_XDEV | unix.RESOLVE_NO_SYMLINKS})
			} else {
				childFD, err = unix.Openat(fd, child.Name(), unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
			}
			if err != nil {
				return err
			}
			childFile := os.NewFile(uintptr(childFD), child.Name())
			var opened unix.Stat_t
			if err = unix.Fstat(childFD, &opened); err == nil && backupTreeStat(opened) != backupTreeStat(childStat) {
				err = errors.New("restore entry changed during inventory")
			}
			if err == nil {
				err = restoreInventoryNode(ctx, childFile, childPath, out, options, links)
			}
			closeErr := childFile.Close()
			if err != nil {
				return err
			}
			if closeErr != nil {
				return closeErr
			}
		}
	}
	if err := unix.Fstat(fd, &after); err != nil {
		return err
	}
	if backupTreeStat(before) != backupTreeStat(after) || before.Nlink != after.Nlink {
		return errors.New("restore tree changed during inventory")
	}
	return nil
}

func restoreInventory(ctx context.Context, opdir, deployment string, output io.Writer, options restoreInventoryOptions) error {
	if options.protected != nil {
		p := options.protected
		if opdir != p.directory() || p.checkBtrfsRoots(deployment) != nil {
			return errSourceRestorePublish
		}
		if p.Version == 2 {
			live, err := p.checkBtrfsDirectory(deployment, p.Btrfs.DeploymentInode)
			if err != nil {
				return err
			}
			options.liveDevice = live
		}
	}
	encoder := json.NewEncoder(output)
	var links sourceRestoreAttachmentLinks
	for _, root := range []struct {
		name, path string
		optional   bool
	}{
		{"deployment", deployment, false},
		{"agents", filepath.Join(opdir, "bundle", "agents"), true},
	} {
		var fd int
		var err error
		if options.liveDevice != 0 {
			fd, err = unix.Openat2(unix.AT_FDCWD, root.path, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS})
		} else {
			fd, err = unix.Open(root.path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
		}
		if errors.Is(err, unix.ENOENT) && root.optional {
			if options.liveDevice != 0 && options.protected.Btrfs.AgentInode != 0 {
				return errSourceRestorePublish
			}
			if err := encoder.Encode(restoreInventoryEntry{Path: root.name, Absent: true}); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		f := os.NewFile(uintptr(fd), root.name)
		if options.liveDevice != 0 {
			var st unix.Stat_t
			inode := options.protected.Btrfs.DeploymentInode
			if root.optional {
				inode = options.protected.Btrfs.AgentInode
			}
			if unix.Fstat(fd, &st) != nil || inode == 0 || st.Ino != inode || uint64(st.Dev) != options.liveDevice || options.protected.Btrfs.Binding.Check(fd, options.protected.Btrfs.Device) != nil {
				f.Close()
				return errSourceRestorePublish
			}
		}
		err = restoreInventoryNode(ctx, f, root.name, encoder, options, &links)
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	if !links.complete() {
		return errors.New("restore attachment hardlink pair is incomplete")
	}
	return nil
}

func restoreSealInventory(ctx context.Context, opdir, deployment string, options restoreInventoryOptions) (string, error) {
	f, err := os.CreateTemp(opdir, ".inventory-")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0600); err != nil {
		f.Close()
		return "", err
	}
	h := sha256.New()
	err = restoreInventory(ctx, opdir, deployment, io.MultiWriter(f, h), options)
	if err == nil {
		check := sha256.New()
		err = restoreInventory(ctx, opdir, deployment, check, options)
		if err == nil && !bytes.Equal(h.Sum(nil), check.Sum(nil)) {
			err = errors.New("restore tree changed during inventory")
		}
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", err
	}
	if err = os.Rename(f.Name(), filepath.Join(opdir, "inventory.jsonl")); err != nil {
		return "", err
	}
	if err = restoreSyncDir(opdir); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func restoreVerifyInventory(ctx context.Context, opdir, deployment, expected string, options restoreInventoryOptions) error {
	if options.protected != nil && (opdir != options.protected.directory() || options.protected.checkBtrfsRoots(deployment) != nil) {
		return errSourceRestorePublish
	}
	if len(expected) != 64 {
		return errors.New("restore inventory seal is unavailable")
	}
	f, st, err := backupOpenSource(filepath.Join(opdir, "inventory.jsonl"), unix.O_RDONLY)
	if err != nil {
		return errors.New("restore inventory is unavailable")
	}
	defer f.Close()
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&0777 != 0600 || st.Uid != 0 || st.Gid != 0 || st.Nlink != 1 {
		return errors.New("restore inventory is not private")
	}
	h := sha256.New()
	if _, err = io.Copy(h, backupContextReader{ctx: ctx, reader: f}); err != nil {
		return err
	}
	var after unix.Stat_t
	if unix.Fstat(int(f.Fd()), &after) != nil || backupTreeStat(st) != backupTreeStat(after) || hex.EncodeToString(h.Sum(nil)) != expected {
		return errors.New("restore inventory seal changed")
	}
	h.Reset()
	if err = restoreInventory(ctx, opdir, deployment, h, options); err != nil {
		return err
	}
	check := sha256.New()
	if err = restoreInventory(ctx, opdir, deployment, check, options); err != nil {
		return err
	}
	if !bytes.Equal(h.Sum(nil), check.Sum(nil)) {
		return errors.New("restore tree changed during verification")
	}
	if hex.EncodeToString(h.Sum(nil)) != expected {
		return errors.New("restored deployment or Agent handoff changed")
	}
	return nil
}

func restoreCheckStopped(ctx context.Context, op restoreOperation) error {
	if len(op.DatabaseID) != 64 || strings.Trim(op.DatabaseID, "0123456789abcdef") != "" {
		return errors.New("restore database identity is unavailable")
	}
	for _, filter := range []string{"label=com.docker.compose.project=" + op.Project, "id=" + op.DatabaseID} {
		out, err := docker(ctx, "ps", "-q", "--filter", filter)
		if err != nil {
			return err
		}
		if len(bytes.TrimSpace(out)) != 0 {
			return errors.New("restore verification requires the target database and project to be stopped")
		}
	}
	return nil
}
