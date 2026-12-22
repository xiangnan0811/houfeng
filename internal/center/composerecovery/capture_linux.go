//go:build linux

package composerecovery

import (
	"bufio"
	"bytes"
	"context"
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
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"houfeng/internal/center/backupfence"
	"houfeng/internal/center/deploy"
	"houfeng/internal/center/recordauthority"
	"houfeng/internal/center/recordbackup"
	"houfeng/internal/center/recordbirth"
)

var captureSnapshotPattern = regexp.MustCompile(`^[0-9A-Fa-f]{8}-[0-9A-Fa-f]{8}-[0-9]+$`)

// captureContainer records the immutable and live anchors used to select the cut.
type captureContainer struct {
	ID, Image string
	State     struct {
		Running   bool
		Pid       int
		StartedAt string
	}
	Config struct {
		Labels map[string]string
		Env    []string
		Image  string
	}
	Mounts []struct {
		Type, Source, Destination string
		RW                        bool
	}
	HostConfig struct {
		PortBindings map[string]json.RawMessage
		NetworkMode  string
	}
	NetworkSettings struct {
		Ports    map[string]json.RawMessage
		Networks map[string]json.RawMessage
	}
}

type captureCompose struct {
	Name     string `json:"name"`
	Services map[string]struct {
		Image       string             `json:"image"`
		Environment map[string]*string `json:"environment"`
		Volumes     []struct {
			Type     string `json:"type"`
			Source   string `json:"source"`
			Target   string `json:"target"`
			ReadOnly bool   `json:"read_only"`
		} `json:"volumes"`
		Networks map[string]struct {
			Aliases []string `json:"aliases"`
		} `json:"networks"`
		Ports []struct {
			Target    int    `json:"target"`
			Published string `json:"published"`
			HostIP    string `json:"host_ip"`
			Protocol  string `json:"protocol"`
		} `json:"ports"`
	} `json:"services"`
	Networks map[string]struct {
		Name string `json:"name"`
	} `json:"networks"`
}

type captureSource struct {
	dir, project, dbID, session string
	proxyOverlay, proxyNetwork  string
	identity                    recordbackup.ComposeBundleIdentity
	containers                  map[string]captureContainer
	config                      captureCompose
	configDigests               [4][32]byte
	workerDigest                string
}

func captureCanonicalDir(path string) (string, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || path == "/" {
		return "", errors.New("backup requires a canonical absolute project directory")
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || resolved != path {
		return "", errors.New("backup project directory is not canonical")
	}
	return path, nil
}

var captureConfigFiles = [...]string{".env", "compose.yaml", "compose.proxy-host.yaml", "compose.proxy-network.yaml"}

func captureConfigDigests(dir string) ([4][32]byte, error) {
	var sums [4][32]byte
	for i, name := range captureConfigFiles {
		path := filepath.Join(dir, name)
		f, before, err := backupOpenSource(path, unix.O_NONBLOCK)
		if err != nil {
			return sums, errors.New("cannot read Compose configuration")
		}
		if before.Mode&unix.S_IFMT != unix.S_IFREG || before.Nlink != 1 || before.Size < 0 || before.Size > 1<<20 {
			f.Close()
			return sums, errors.New("invalid Compose configuration")
		}
		data, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
		var after, named unix.Stat_t
		statErr := unix.Fstat(int(f.Fd()), &after)
		nameErr := unix.Lstat(path, &named)
		_ = f.Close()
		if err != nil || int64(len(data)) != before.Size || statErr != nil || nameErr != nil || backupTreeStat(before) != backupTreeStat(after) || backupTreeStat(after) != backupTreeStat(named) {
			return sums, errors.New("Compose configuration changed while reading")
		}
		sums[i] = sha256.Sum256(data)
	}
	return sums, nil
}

func captureDockerInspect(ctx context.Context, id string) (captureContainer, error) {
	var c captureContainer
	data, err := docker(ctx, "inspect", "--", id)
	var list []captureContainer
	if err != nil || json.Unmarshal(data, &list) != nil || len(list) != 1 {
		return c, errors.New("cannot inspect backup container")
	}
	c = list[0]
	if c.ID == "" || !c.State.Running || c.State.Pid <= 0 || !immutableImagePattern.MatchString(c.Image) {
		return captureContainer{}, errors.New("backup container is not a live immutable container")
	}
	return c, nil
}

func captureMount(c captureContainer, dest, source string, rw bool) bool {
	count := 0
	for _, m := range c.Mounts {
		if m.Destination == dest {
			if m.Type != "bind" || m.Source != source || m.RW != rw {
				return false
			}
			count++
		}
	}
	return count == 1
}

func captureEnv(c captureContainer) map[string]string {
	values := make(map[string]string, len(c.Config.Env))
	for _, item := range c.Config.Env {
		k, v, ok := strings.Cut(item, "=")
		if ok {
			values[k] = v
		}
	}
	return values
}

func captureSameObject(a, b string) bool {
	x, e1 := os.Stat(a)
	y, e2 := os.Stat(b)
	return e1 == nil && e2 == nil && os.SameFile(x, y)
}

func captureResolve(ctx context.Context, o Options) (captureSource, error) {
	return captureResolveMode(ctx, o, "")
}

func captureResolveMode(ctx context.Context, o Options, sourceImage string) (captureSource, error) {
	source := sourceImage != ""
	var s captureSource
	var err error
	if err = checkLocalDocker(ctx); err != nil {
		return s, err
	}
	if s.dir, err = captureCanonicalDir(o.ProjectDir); err != nil {
		return s, err
	}
	if s.configDigests, err = captureConfigDigests(s.dir); err != nil {
		return captureSource{}, err
	}
	if !source && !deploy.OrdinaryComposeSourceAbsent(s.dir) {
		return s, errors.New("source-enrolled deployments are outside ordinary backup")
	}
	// Select the project from the running Center, not the directory basename.
	centers, err := docker(ctx, "ps", "--no-trunc", "--filter", "label=com.docker.compose.service=houfeng", "--format", "{{.ID}}")
	if err != nil {
		return s, errors.New("cannot discover running Compose project")
	}
	count := 0
	var candidateImage string
	for _, id := range strings.Fields(string(centers)) {
		center, err := captureDockerInspect(ctx, id)
		if err != nil {
			return s, err
		}
		if center.Config.Labels["com.docker.compose.project.working_dir"] == s.dir && center.Config.Labels["com.docker.compose.oneoff"] != "True" {
			s.project = center.Config.Labels["com.docker.compose.project"]
			candidateImage = center.Image
			count++
		}
	}
	if count != 1 || s.project == "" || (o.ProjectName != "" && o.ProjectName != s.project) {
		return s, errors.New("expected one matching live Compose project")
	}
	if source && candidateImage != sourceImage {
		return s, errors.New("running image differs from the protected source request")
	}
	// Verify all published assets before asking Compose to interpret them.
	if err := verifyComposeAssets(ctx, s.dir, candidateImage); err != nil {
		return captureSource{}, err
	}
	env, err := composeConfigImageCommand(ctx, s.dir, s.project, "", sourceImage, "config", "--environment")
	if err != nil {
		return captureSource{}, errors.New("cannot resolve ordinary Compose configuration")
	}
	values := composeEnvironment(env)
	overlay := composeProxyOverlay(values["COMPOSE_FILE"])
	if overlay == "" {
		return captureSource{}, errors.New("cannot resolve ordinary Compose configuration")
	}
	s.proxyOverlay, s.proxyNetwork = overlay, values["HOUFENG_PROXY_NETWORK"]
	body, err := composeConfigImageCommand(ctx, s.dir, s.project, overlay, sourceImage, "config", "--format", "json")
	if err != nil || json.Unmarshal(body, &s.config) != nil || s.config.Name != s.project {
		return s, errors.New("cannot resolve ordinary Compose configuration")
	}
	services := []string{"houfeng", "houfeng-content-processor", "houfeng-record-authority", "db"}
	_, workerRecipe := s.config.Services["houfeng-record-deletion-worker"]
	if source && workerRecipe {
		body, err = sourceComposeConfig(ctx, s.dir, s.project, overlay, sourceImage, s.configDigests[1], "config", "--format", "json")
		s.config = captureCompose{}
		if err != nil || json.Unmarshal(body, &s.config) != nil || s.config.Name != s.project {
			return captureSource{}, errors.New("cannot resolve source Compose configuration")
		}
		workerRecipe = false
	}
	if workerRecipe {
		services = append(services, "houfeng-record-deletion-worker")
	} else {
		data, err := docker(ctx, "ps", "--no-trunc", "--filter", "label=com.docker.compose.project="+s.project, "--filter", "label=com.docker.compose.service=houfeng-record-deletion-worker", "--format", "{{.ID}}")
		if err != nil || len(strings.Fields(string(data))) != 0 {
			return captureSource{}, errors.New("unexpected worker in legacy Compose project")
		}
	}
	s.containers = make(map[string]captureContainer, len(services))
	for _, service := range services {
		data, err := docker(ctx, "ps", "--no-trunc", "--filter", "label=com.docker.compose.project="+s.project, "--filter", "label=com.docker.compose.service="+service, "--format", "{{.ID}}")
		ids := strings.Fields(string(data))
		if err != nil || len(ids) != 1 {
			return captureSource{}, fmt.Errorf("expected one live %s container", service)
		}
		c, err := captureDockerInspect(ctx, ids[0])
		if err != nil {
			return captureSource{}, err
		}
		if c.Config.Labels["com.docker.compose.project"] != s.project || c.Config.Labels["com.docker.compose.service"] != service || c.Config.Labels["com.docker.compose.project.working_dir"] != s.dir || c.Config.Labels["com.docker.compose.oneoff"] == "True" {
			return captureSource{}, errors.New("Compose container identity differs from source")
		}
		config, ok := s.config.Services[service]
		if !ok {
			return captureSource{}, errors.New("missing Compose service")
		}
		image, err := imageID(ctx, config.Image)
		if err != nil || image != c.Image {
			return captureSource{}, errors.New("live image differs from effective Compose configuration")
		}
		live := captureEnv(c)
		for key, value := range config.Environment {
			if value == nil || live[key] != *value {
				return captureSource{}, errors.New("live environment differs from .env; reconcile managed overrides before backup")
			}
		}
		s.containers[service] = c
	}
	center, processor, authority, db := s.containers["houfeng"], s.containers["houfeng-content-processor"], s.containers["houfeng-record-authority"], s.containers["db"]
	if center.Image != processor.Image || center.Image != authority.Image {
		return captureSource{}, errors.New("ordinary services do not run the same candidate")
	}
	if center.Image != candidateImage {
		return captureSource{}, errors.New("container changed during backup")
	}
	if workerRecipe {
		worker := s.containers["houfeng-record-deletion-worker"]
		if worker.Image != center.Image {
			return captureSource{}, errors.New("deletion worker image differs from candidate")
		}
		s.workerDigest, err = restoreImageExecutableDigest(ctx, center.Image, "/usr/local/bin/houfeng-record-deletion-worker")
		if err != nil {
			return captureSource{}, err
		}
	}
	if err := captureIngress(s); err != nil {
		return captureSource{}, err
	}
	pg, err := imageID(ctx, "postgres:16.12")
	if err != nil || pg != db.Image {
		return captureSource{}, errors.New("database is not the pinned PostgreSQL 16.12 image")
	}
	platform, err := docker(ctx, "image", "inspect", "--format", "{{.Os}}/{{.Architecture}}", center.Image)
	if err != nil || strings.TrimSpace(string(platform)) == "" {
		return captureSource{}, errors.New("cannot identify image platform")
	}
	pgplatform, err := docker(ctx, "image", "inspect", "--format", "{{.Os}}/{{.Architecture}}", db.Image)
	if err != nil || !bytes.Equal(bytes.TrimSpace(platform), bytes.TrimSpace(pgplatform)) {
		return captureSource{}, errors.New("candidate and database image platforms differ")
	}
	if len(db.HostConfig.PortBindings) != 0 {
		return captureSource{}, errors.New("database publishes host ports")
	}
	for _, binding := range db.NetworkSettings.Ports {
		if string(binding) != "null" && string(binding) != "[]" {
			return captureSource{}, errors.New("database publishes host ports")
		}
	}
	backupDir := filepath.Join(s.dir, "maintenance", "backup")
	for _, c := range []captureContainer{center, processor} {
		if !captureMount(c, "/run/houfeng-backup", backupDir, false) || !captureSameObject(backupDir, fmt.Sprintf("/proc/%d/root/run/houfeng-backup", c.State.Pid)) || !captureMount(c, "/var/lib/houfeng/attachments", filepath.Join(s.dir, "data", "attachments"), true) || captureEnv(c)["HOUFENG_BACKUP_FENCE_REQUIRED"] != "true" || captureEnv(c)["HOUFENG_ATTACHMENT_BLOB_BACKEND"] != "local" {
			return captureSource{}, errors.New("writer fence or local namespace mount differs from source")
		}
	}
	if err := captureWorkerProof(s); err != nil {
		return captureSource{}, err
	}
	if !captureMount(db, "/var/lib/postgresql/data", filepath.Join(s.dir, "data", "postgres"), true) || !captureMount(authority, "/var/lib/houfeng", filepath.Join(s.dir, "data"), false) {
		return captureSource{}, errors.New("ordinary database or authority mount differs from source")
	}
	if err := captureNetworks(ctx, s); err != nil {
		return captureSource{}, err
	}
	stateRoot := filepath.Join(s.dir, "data", "records-authority")
	state, err := recordauthority.LoadComposeState(stateRoot)
	if err != nil || state.MembershipVersion != 2 || state.MembershipRotation == nil || recordauthority.VerifyActivationReceipt(stateRoot, state) != nil || recordauthority.VerifyMembershipRotationReceipt(stateRoot, state) != nil {
		return captureSource{}, errors.New("ordinary authority state is not verified")
	}
	s.identity = recordbackup.ComposeBundleIdentity{Build: center.Image, Platform: strings.TrimSpace(string(platform)), DatabaseImage: db.Image, DeploymentID: string(state.DeploymentID)}
	if !source {
		controller, err := recordbirth.DigestExecutable("/proc/self/exe")
		imageController, imageErr := docker(ctx, "run", "--rm", "--pull=never", "--network=none", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--entrypoint=sha256sum", center.Image, "/usr/local/bin/houfeng-backup")
		words := strings.Fields(string(imageController))
		if err != nil || imageErr != nil || len(words) != 2 || words[0] != hex.EncodeToString(controller[:]) {
			return captureSource{}, errors.New("backup controller differs from the running candidate")
		}
	}
	secret, err := captureLimitedDocker(ctx, 64<<10, "exec", center.ID, "/bin/cat", "/run/secrets/houfeng_session_hmac_key")
	if err != nil || len(secret) == 0 {
		return captureSource{}, errors.New("cannot inspect live session secret")
	}
	if values["HOUFENG_SESSION_HMAC_KEY"] != string(secret) {
		return captureSource{}, errors.New("session secret differs from effective .env; reconcile configuration before backup")
	}
	for _, item := range []struct{ key, container, path string }{
		{"POSTGRES_BOOTSTRAP_PASSWORD", db.ID, "/run/secrets/postgres_bootstrap_password"},
		{"HOUFENG_RUNTIME_PASSWORD", center.ID, "/run/secrets/houfeng_runtime_password"},
		{"HOUFENG_INITIAL_PASSWORD", center.ID, "/run/secrets/houfeng_initial_password"},
	} {
		live, err := captureLimitedDocker(ctx, 64<<10, "exec", item.container, "/bin/cat", item.path)
		if err != nil || values[item.key] == "" || values[item.key] != string(live) {
			return captureSource{}, errors.New("live secret differs from effective .env; reconcile configuration before backup")
		}
	}
	for _, item := range []struct{ key, name string }{
		{"POSTGRES_BOOTSTRAP_PASSWORD", "postgres_bootstrap_password"}, {"HOUFENG_RUNTIME_PASSWORD", "houfeng_runtime_password"},
		{"HOUFENG_PLATFORM_ADMIN_PASSWORD", "houfeng_platform_admin_password"}, {"HOUFENG_RECORD_DELETION_WORKER_PASSWORD", "houfeng_record_deletion_worker_password"}, {"HOUFENG_MIGRATOR_PASSWORD", "houfeng_migrator_password"},
	} {
		live, err := os.ReadFile(filepath.Join(s.dir, "data", "secrets", "db-init", item.name))
		if err != nil || values[item.key] == "" || values[item.key] != string(live) {
			return captureSource{}, errors.New("staged secret differs from effective .env; reconcile configuration before backup")
		}
	}
	s.session = string(secret)
	if !source {
		if err := captureDatabaseIdentity(ctx, &s); err != nil {
			return captureSource{}, err
		}
	}
	endDigests, err := captureConfigDigests(s.dir)
	if err != nil || endDigests != s.configDigests {
		return captureSource{}, errors.New("Compose configuration changed during inspection")
	}
	return s, nil
}

// captureWorkerProof binds the authenticated recipe's worker and its private
// channels to the live process. Legacy recipes must not expose those channels.
func captureWorkerProof(s captureSource) error {
	center := s.containers["houfeng"]
	worker, wired := s.containers["houfeng-record-deletion-worker"]
	centerDir := filepath.Join(s.dir, "maintenance", "record-deletion", "center")
	workerDir := filepath.Join(s.dir, "maintenance", "record-deletion", "worker")
	if !wired {
		for _, c := range s.containers {
			for _, m := range c.Mounts {
				if m.Destination == "/run/houfeng-deletion/center" || m.Destination == "/run/houfeng-deletion/worker" || m.Source == centerDir || m.Source == workerDir || m.Source == filepath.Join(s.dir, "data", "secrets", "deletion-worker") {
					return errors.New("unexpected deletion worker mount in legacy recipe")
				}
			}
		}
		return nil
	}
	if !captureMount(center, "/run/houfeng-deletion/center", centerDir, true) || !captureMount(center, "/run/houfeng-deletion/worker", workerDir, false) ||
		!captureMount(worker, "/run/houfeng-deletion/center", centerDir, false) || !captureMount(worker, "/run/houfeng-deletion/worker", workerDir, true) ||
		!captureMount(worker, "/run/houfeng-backup", filepath.Join(s.dir, "maintenance", "backup"), false) ||
		!captureMount(worker, "/var/lib/houfeng/attachments", filepath.Join(s.dir, "data", "attachments"), true) ||
		!captureMount(worker, "/run/houfeng/records-authority", filepath.Join(s.dir, "data", "center-config"), false) ||
		!captureMount(worker, "/run/secrets", filepath.Join(s.dir, "data", "secrets", "deletion-worker"), false) ||
		captureEnv(worker)["HOUFENG_BACKUP_FENCE_REQUIRED"] != "true" || captureEnv(worker)["HOUFENG_ATTACHMENT_BLOB_BACKEND"] != "local" ||
		captureEnv(worker)["HOUFENG_RECORD_DELETION_WORKER_WIRED"] != "true" || captureEnv(center)["HOUFENG_RECORD_DELETION_WORKER_WIRED"] != "true" {
		return errors.New("deletion worker mounts or wiring differ from source")
	}
	if len(worker.NetworkSettings.Networks) != 1 || len(worker.HostConfig.PortBindings) != 0 {
		return errors.New("deletion worker network differs from ordinary source")
	}
	for _, binding := range worker.NetworkSettings.Ports {
		if string(binding) != "null" && string(binding) != "[]" {
			return errors.New("deletion worker publishes host ports")
		}
	}
	// Historical worker recipes have no optional-secret bind. New local
	// recipes bind the Docker-created empty directory, never the S3 secrets.
	optionalSource := filepath.Join(s.dir, "optional-secrets", "local")
	optionalMounted := false
	for _, mount := range s.config.Services["houfeng-record-deletion-worker"].Volumes {
		if mount.Target == "/run/houfeng/optional-secrets/s3" {
			if optionalMounted || mount.Type != "bind" || mount.Source != optionalSource || !mount.ReadOnly ||
				!captureMount(worker, mount.Target, optionalSource, false) ||
				!captureSameObject(optionalSource, fmt.Sprintf("/proc/%d/root%s", worker.State.Pid, mount.Target)) ||
				captureEmptyLocalOptional(optionalSource) != nil {
				return errors.New("deletion worker optional secret mount differs from source")
			}
			optionalMounted = true
		}
	}
	for _, m := range worker.Mounts {
		if m.Destination == "/run/houfeng/optional-secrets/s3" && !optionalMounted {
			return errors.New("unexpected deletion worker optional secret mount")
		}
		switch m.Destination {
		case "/var/lib/houfeng/attachments", "/run/houfeng-backup", "/run/houfeng/records-authority", "/run/secrets", "/run/houfeng-deletion/center", "/run/houfeng-deletion/worker", "/run/houfeng-local-boot-continuity.json", "/run/houfeng-managed-local-boot", "/run/houfeng/optional-secrets/s3":
		default:
			return errors.New("unexpected deletion worker mount")
		}
	}
	for _, item := range []struct{ host, path string }{
		{filepath.Join(s.dir, "maintenance", "backup"), "/run/houfeng-backup"},
		{filepath.Join(s.dir, "data", "attachments"), "/var/lib/houfeng/attachments"},
		{filepath.Join(s.dir, "data", "center-config"), "/run/houfeng/records-authority"},
		{centerDir, "/run/houfeng-deletion/center"}, {workerDir, "/run/houfeng-deletion/worker"},
		{filepath.Join(s.dir, "data", "secrets", "deletion-worker"), "/run/secrets"},
	} {
		if !captureSameObject(item.host, fmt.Sprintf("/proc/%d/root%s", worker.State.Pid, item.path)) {
			return errors.New("deletion worker mount identity differs from source")
		}
	}
	if !captureSameObject(centerDir, fmt.Sprintf("/proc/%d/root/run/houfeng-deletion/center", center.State.Pid)) || !captureSameObject(workerDir, fmt.Sprintf("/proc/%d/root/run/houfeng-deletion/worker", center.State.Pid)) {
		return errors.New("Center deletion channel identity differs from source")
	}
	for _, path := range []string{"/run/houfeng-local-boot-continuity.json", "/run/houfeng-managed-local-boot"} {
		for _, m := range center.Mounts {
			if m.Destination == path && (!captureMount(worker, path, m.Source, false) || !captureSameObject(m.Source, fmt.Sprintf("/proc/%d/root%s", worker.State.Pid, path))) {
				return errors.New("deletion worker boot mount differs from Center")
			}
		}
		for _, m := range worker.Mounts {
			if m.Destination == path && !captureMount(center, path, m.Source, false) {
				return errors.New("unexpected deletion worker boot mount")
			}
		}
	}
	secret := filepath.Join(s.dir, "data", "secrets", "deletion-worker", "houfeng_record_deletion_worker_password")
	var st unix.Stat_t
	if unix.Lstat(filepath.Dir(secret), &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Mode&07777 != 0750 || st.Uid != 10002 || st.Gid != 10001 {
		return errors.New("deletion worker credential directory is not protected")
	}
	if unix.Lstat(secret, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&07777 != 0040 || st.Uid != 10002 || st.Gid != 10001 || st.Nlink != 1 || st.Size <= 0 || st.Size > 4096 {
		return errors.New("deletion worker credential is not protected")
	}
	workerSecret, err := os.ReadFile(secret)
	if err != nil {
		return errors.New("deletion worker credential unavailable")
	}
	defer clear(workerSecret)
	stagedSecret, err := os.ReadFile(filepath.Join(s.dir, "data", "secrets", "db-init", "houfeng_record_deletion_worker_password"))
	defer clear(stagedSecret)
	if err != nil || !bytes.Equal(workerSecret, stagedSecret) {
		return errors.New("deletion worker credential differs from staged credential")
	}
	digest, err := recordbirth.DigestExecutable(fmt.Sprintf("/proc/%d/exe", worker.State.Pid))
	if err != nil || hex.EncodeToString(digest[:]) != s.workerDigest {
		return errors.New("deletion worker executable differs from candidate")
	}
	return nil
}

// captureIngress compares both the published recipe and the observed Docker
// bindings and attachments. The database network must be the same default.
func captureIngress(s captureSource) error {
	mismatch := errors.New("live Center ingress differs from effective Compose configuration")
	center, ok := s.config.Services["houfeng"]
	if !ok {
		return mismatch
	}
	live, db := s.containers["houfeng"], s.containers["db"]
	defaultNetwork := s.config.Networks["default"].Name
	if defaultNetwork == "" || len(db.NetworkSettings.Networks) != 1 {
		return mismatch
	}
	if _, ok := db.NetworkSettings.Networks[defaultNetwork]; !ok {
		return mismatch
	}
	if len(live.NetworkSettings.Networks) != len(center.Networks) || len(center.Networks) < 1 {
		return mismatch
	}
	for key, expected := range center.Networks {
		name := s.config.Networks[key].Name
		raw, ok := live.NetworkSettings.Networks[name]
		var endpoint struct{ Aliases []string }
		if name == "" || !ok || json.Unmarshal(raw, &endpoint) != nil {
			return mismatch
		}
		for _, alias := range expected.Aliases {
			found := false
			for _, actual := range endpoint.Aliases {
				if actual == alias {
					found = true
					break
				}
			}
			if !found {
				return mismatch
			}
		}
	}
	if _, ok := center.Networks["default"]; !ok {
		return mismatch
	}
	type binding struct {
		HostIP   string `json:"HostIp"`
		HostPort string `json:"HostPort"`
	}
	want := map[string][]binding{}
	switch s.proxyOverlay {
	case "compose.proxy-host.yaml":
		if len(center.Networks) != 1 || len(center.Ports) != 1 {
			return mismatch
		}
		port := center.Ports[0]
		if port.Target != 16001 || port.Published != "16001" || port.HostIP != "127.0.0.1" || (port.Protocol != "" && port.Protocol != "tcp") {
			return mismatch
		}
		want["16001/tcp"] = []binding{{HostIP: port.HostIP, HostPort: port.Published}}
	case "compose.proxy-network.yaml":
		proxy, ok := center.Networks["houfeng-proxy"]
		if !ok || len(center.Networks) != 2 || len(center.Ports) != 0 || s.proxyNetwork == "" || s.config.Networks["houfeng-proxy"].Name != s.proxyNetwork || s.proxyNetwork == defaultNetwork {
			return mismatch
		}
		found := false
		for _, alias := range proxy.Aliases {
			if alias == "houfeng" {
				found = true
			}
		}
		if !found {
			return mismatch
		}
	default:
		return mismatch
	}
	for _, ports := range []map[string]json.RawMessage{live.HostConfig.PortBindings, live.NetworkSettings.Ports} {
		got := make(map[string][]binding)
		for key, raw := range ports {
			var entries []binding
			if json.Unmarshal(raw, &entries) != nil {
				return mismatch
			}
			if len(entries) != 0 {
				got[key] = entries
			}
		}
		if len(got) != len(want) {
			return mismatch
		}
		for key, expected := range want {
			if len(got[key]) != 1 || got[key][0] != expected[0] {
				return mismatch
			}
		}
	}
	return nil
}

func captureNetworks(ctx context.Context, s captureSource) error {
	db := s.containers["db"]
	if len(db.NetworkSettings.Networks) != 1 {
		return errors.New("database network topology is not ordinary")
	}
	for network := range db.NetworkSettings.Networks {
		body, err := docker(ctx, "network", "inspect", "--", network)
		var observed []struct{ Containers map[string]json.RawMessage }
		if err != nil || json.Unmarshal(body, &observed) != nil || len(observed) != 1 {
			return errors.New("cannot inspect database network")
		}
		allowed := map[string]bool{}
		for _, c := range s.containers {
			allowed[c.ID] = true
		}
		// ClamAV is the only additional continuously running ordinary service.
		data, err := docker(ctx, "ps", "--no-trunc", "--filter", "label=com.docker.compose.project="+s.project, "--filter", "label=com.docker.compose.service=clamav", "--format", "{{.ID}}")
		if err != nil {
			return errors.New("cannot inspect database peers")
		}
		for _, id := range strings.Fields(string(data)) {
			c, err := captureDockerInspect(ctx, id)
			if err != nil || c.Config.Labels["com.docker.compose.project.working_dir"] != s.dir {
				return errors.New("invalid database network peer")
			}
			allowed[c.ID] = true
		}
		for id := range observed[0].Containers {
			if !allowed[id] {
				return errors.New("external database network peer prevents backup")
			}
		}
		addresses := make(map[string]bool)
		for _, c := range s.containers {
			var endpoint struct {
				IPAddress         string
				GlobalIPv6Address string
			}
			if raw, ok := c.NetworkSettings.Networks[network]; !ok || json.Unmarshal(raw, &endpoint) != nil {
				return errors.New("ordinary service is missing the database network")
			}
			if endpoint.IPAddress != "" {
				addresses[endpoint.IPAddress] = true
			}
			if endpoint.GlobalIPv6Address != "" {
				addresses[endpoint.GlobalIPv6Address] = true
			}
		}
		clients, err := captureSQL(ctx, db.ID, `select coalesce(string_agg(distinct host(client_addr),','),'') from pg_catalog.pg_stat_activity where backend_type='client backend' and client_addr is not null`)
		if err != nil {
			return err
		}
		if clients != "" {
			for _, address := range strings.Split(clients, ",") {
				if !addresses[address] {
					return errors.New("external database client prevents backup")
				}
			}
		}
	}
	return nil
}

func captureLimitedDocker(ctx context.Context, max int64, args ...string) ([]byte, error) {
	var b bytes.Buffer
	w := &captureLimitedWriter{w: &b, remaining: max}
	if err := dockerIO(ctx, nil, w, args...); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

type captureLimitedWriter struct {
	w         io.Writer
	remaining int64
}

func (w *captureLimitedWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.remaining {
		return 0, errors.New("command output exceeds limit")
	}
	n, err := w.w.Write(p)
	w.remaining -= int64(n)
	return n, err
}

func captureSQL(ctx context.Context, db, query string) (string, error) {
	b, err := captureLimitedDocker(ctx, 1<<20, "exec", "--user", "postgres", db, "psql", "-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "houfeng", "-c", query)
	if err != nil {
		return "", errors.New("database inspection failed")
	}
	return strings.TrimSpace(string(b)), nil
}

func captureDatabaseIdentity(ctx context.Context, s *captureSource) error {
	query := `select (select system_identifier::text from pg_catalog.pg_control_system()) || '|' || (select oid::text from pg_catalog.pg_database where datname=current_database()) || '|' || pg_postmaster_start_time()::text || '|' || s.deployment_id || '|' || encode(l.center_binding,'hex') || '|' || encode(l.processor_binding,'hex') from public.deployment_contract_state s cross join record_platform_internal.record_birth_launch_state l join public.app_acl_manifest_head h on h.singleton where s.project_id='default' and s.active_profile='postgres_sync' and s.activation_sequence=1 and s.active_domain_identity_epoch=2 and l.singleton and l.opened and l.manifest_digest=h.manifest_digest and l.runtime_principal='houfeng_runtime' and l.worker_principal='houfeng_record_deletion_worker' and not pg_is_in_recovery() and not exists(select 1 from public.record_platform_domain_identity) and not exists(select 1 from public.source_authority_admission) and not exists(select 1 from record_platform_internal.record_birth_lineage)`
	line, err := captureSQL(ctx, s.containers["db"].ID, query)
	fields := strings.Split(line, "|")
	if err != nil || len(fields) != 6 || fields[0] == "" || fields[1] == "" || fields[2] == "" || fields[3] != s.identity.DeploymentID {
		return errors.New("ordinary database identity is not established")
	}
	for i, entry := range []struct{ name, kind, service string }{{"birth-launch.json", "center", "houfeng"}, {"birth-launch-processor.json", "content-processor", "houfeng-content-processor"}} {
		wire, err := hex.DecodeString(fields[4+i])
		if err != nil {
			return errors.New("invalid launch registry")
		}
		expected, err := recordbirth.DecodeLaunchBinding(wire)
		if err != nil || expected.BirthInstalled || expected.DeploymentID != s.identity.DeploymentID {
			return errors.New("source birth is outside ordinary backup")
		}
		actual, digest, err := recordbirth.ReadPublishedLaunchBinding(filepath.Join(s.dir, "data", "center-config", entry.name), entry.kind)
		if err != nil || actual != expected || digest != sha256.Sum256(wire) {
			return errors.New("launch files differ from database registry")
		}
		binary, err := recordbirth.DigestExecutable(fmt.Sprintf("/proc/%d/exe", s.containers[entry.service].State.Pid))
		if err != nil || binary != expected.BinaryDigest {
			return errors.New("running executable differs from registered launch")
		}
	}
	s.dbID = strings.Join(fields[:3], "|")
	return nil
}

func captureRecheck(ctx context.Context, s captureSource) error {
	observed := s
	observed.containers = make(map[string]captureContainer, len(s.containers))
	for service, old := range s.containers {
		now, err := captureDockerInspect(ctx, old.ID)
		if err != nil || now.ID != old.ID || now.Image != old.Image || now.State.Pid != old.State.Pid || now.State.StartedAt != old.State.StartedAt {
			return errors.New("container changed during backup")
		}
		observed.containers[service] = now
		if service == "houfeng" || service == "houfeng-content-processor" {
			dir := filepath.Join(s.dir, "maintenance", "backup")
			if !captureMount(now, "/run/houfeng-backup", dir, false) || !captureSameObject(dir, fmt.Sprintf("/proc/%d/root/run/houfeng-backup", now.State.Pid)) || !captureMount(now, "/var/lib/houfeng/attachments", filepath.Join(s.dir, "data", "attachments"), true) {
				return errors.New("writer mount changed during backup")
			}
		}
	}
	data, err := docker(ctx, "ps", "--no-trunc", "--filter", "label=com.docker.compose.project="+s.project, "--filter", "label=com.docker.compose.service=houfeng-record-deletion-worker", "--format", "{{.ID}}")
	ids := strings.Fields(string(data))
	worker, wired := s.containers["houfeng-record-deletion-worker"]
	if err != nil || (!wired && len(ids) != 0) || (wired && (len(ids) != 1 || ids[0] != worker.ID)) {
		return errors.New("deletion worker project membership changed during backup")
	}
	if err := captureWorkerProof(observed); err != nil {
		return err
	}
	if err := captureIngress(observed); err != nil {
		return err
	}
	if err := captureNetworks(ctx, observed); err != nil {
		return err
	}
	now := s
	if err := captureDatabaseIdentity(ctx, &now); err != nil || now.dbID != s.dbID {
		return errors.New("database identity changed during backup")
	}
	return nil
}

// Inspect the reconciled private copy against the exported database snapshot.
// This runs outside the writer freeze while the snapshot and controller guard
// remain held, so the full content readback does not lengthen the cut.
func captureVerifySnapshot(ctx context.Context, s captureSource, stage, snapshot string) error {
	if !captureSnapshotPattern.MatchString(snapshot) {
		return errors.New("invalid backup snapshot identity")
	}
	path := filepath.Join(stage, "snapshot")
	if err := os.WriteFile(path, []byte(snapshot), 0400); err != nil {
		return err
	}
	network := ""
	for name := range s.containers["db"].NetworkSettings.Networks {
		if network != "" {
			return errors.New("invalid backup database network")
		}
		network = name
	}
	if network == "" {
		return errors.New("missing backup database network")
	}
	data := filepath.Join(stage, "deployment", "data")
	args := []string{"run", "--rm", "--pull=never", "--network", network, "--user", "0:0", "--cap-drop=ALL", "--cap-add=DAC_OVERRIDE", "--security-opt=no-new-privileges", "--read-only",
		"--mount", restoreDockerMount(filepath.Join(data, "attachments"), "/var/lib/houfeng/attachments", true),
		"--mount", restoreDockerMount(filepath.Join(data, "local-namespace-init"), "/var/lib/houfeng/local-namespace-init", true),
		"--mount", restoreDockerMount(filepath.Join(data, "records-authority"), "/var/lib/houfeng/records-authority", true),
		"--mount", restoreDockerMount(filepath.Join(data, "center-config"), "/var/lib/houfeng/center-config", true),
		"--mount", restoreDockerMount(filepath.Join(data, "secrets", "db-init"), "/run/houfeng-restore/db-init", true),
		"--mount", restoreDockerMount(filepath.Join(data, "secrets", "processor"), "/run/houfeng-restore/processor", true),
		"--mount", restoreDockerMount(filepath.Join(data, "secrets", "local-namespace-init"), "/run/houfeng-restore/local-namespace-init", true),
		"--mount", restoreDockerMount(filepath.Join(data, "secrets", "db-init", "houfeng_migrator_password"), "/run/secrets/houfeng_migrator_password", true),
		"--mount", restoreDockerMount(path, "/run/houfeng-restore/snapshot", true),
		"--entrypoint", "/usr/local/bin/houfeng-record-platform-admin", s.identity.Build, "deploy-verify-backup-local-namespace", "--scope", "compose"}
	if _, err := docker(ctx, args...); err != nil {
		return fmt.Errorf("backup snapshot readback: %w", err)
	}
	return os.Remove(path)
}

// BackupPlan validates the current ordinary source without creating an archive.
func BackupPlan(ctx context.Context, o Options) (Report, error) {
	s, err := captureResolve(ctx, o)
	if err != nil {
		return Report{}, err
	}
	coverage, err := stageAgentState(ctx, s.containers["db"].ID, s.session, o.AgentStateDir, "", "", o.AllowMissingAgentState)
	if err != nil {
		return Report{}, err
	}
	return Report{Stage: "backup_planned", Identity: s.identity, AgentState: coverage, ScannerRef: s.config.Services["clamav"].Image}, nil
}

func captureCopy(ctx context.Context, source, target string) error {
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if info.IsDir() {
		versions, err := backupTreeCopy(ctx, source, target)
		if err != nil {
			return err
		}
		return backupTreeReconcile(ctx, source, target, versions)
	}
	if !info.Mode().IsRegular() {
		return errors.New("unsupported backup configuration object")
	}
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return err
	}
	f, st, err := backupOpenSource(source, unix.O_NONBLOCK)
	if err != nil {
		return err
	}
	_ = f.Close()
	return backupCopyFile(ctx, source, target, st)
}

// Docker may create this bind source as root. It is not portable secret data.
func captureEmptyLocalOptional(path string) error {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		return errors.New("invalid local optional secret mount")
	}
	entries, err := os.ReadDir(path)
	if err != nil || len(entries) != 0 {
		return errors.New("local optional secret mount is not empty")
	}
	return nil
}

func captureCopyOptionalSecrets(ctx context.Context, source, target string) error {
	info, err := os.Lstat(source)
	if err != nil || !info.IsDir() {
		return errors.New("invalid optional secret root")
	}
	if err := os.Mkdir(target, 0700); err != nil {
		return err
	}
	entries, err := os.ReadDir(source)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		path := filepath.Join(source, entry.Name())
		if entry.Name() == "local" {
			if err := captureEmptyLocalOptional(path); err != nil {
				return err
			}
			continue
		}
		if err := captureCopy(ctx, path, filepath.Join(target, entry.Name())); err != nil {
			return err
		}
	}
	return backupCopyDirectoryMetadata(source, target)
}

// The worker copy is derived at startup and is never a portable secret group.
func captureCopyPortableSecrets(ctx context.Context, source, target string) error {
	if err := os.Mkdir(target, 0700); err != nil {
		return err
	}
	for _, name := range []string{"db-init", "processor", "local-namespace-init"} {
		if err := captureCopy(ctx, filepath.Join(source, name), filepath.Join(target, name)); err != nil {
			return err
		}
	}
	return backupCopyDirectoryMetadata(source, target)
}

type captureSnapshot struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	id  string
}

func captureStartSnapshot(ctx, lifetime context.Context, db string) (*captureSnapshot, error) {
	args := []string{"--host", "unix://" + localDockerSocket, "exec", "-i", "--user", "postgres", db, "psql", "-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "houfeng"}
	cmd := exec.CommandContext(lifetime, "/usr/bin/docker", args...)
	cmd.Env = []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C", "LC_ALL=C"}
	cmd.Stderr = io.Discard
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		in.Close()
		return nil, err
	}
	s := &captureSnapshot{cmd: cmd, in: in}
	if _, err = io.WriteString(in, "BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY; SELECT pg_export_snapshot();\n"); err != nil {
		s.close()
		return nil, err
	}
	type result struct {
		id  string
		err error
	}
	ready := make(chan result, 1)
	go func() {
		scanner := bufio.NewScanner(out)
		scanner.Buffer(make([]byte, 128), 1024)
		if !scanner.Scan() || !captureSnapshotPattern.MatchString(scanner.Text()) {
			ready <- result{err: errors.New("cannot establish database snapshot")}
			return
		}
		ready <- result{id: scanner.Text()}
	}()
	select {
	case <-ctx.Done():
		s.close()
		return nil, ctx.Err()
	case r := <-ready:
		if r.err != nil {
			s.close()
			return nil, r.err
		}
		s.id = r.id
		return s, nil
	}
}
func (s *captureSnapshot) close() {
	if s == nil {
		return
	}
	_ = s.in.Close()
	if s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
	}
	_ = s.cmd.Wait()
}

func captureDrain(ctx context.Context, db string) error {
	for {
		value, err := captureSQL(ctx, db, `select count(*) from pg_catalog.pg_stat_activity where datname=current_database() and pid<>pg_backend_pid() and backend_type='client backend' and xact_start is not null`)
		if err != nil {
			return err
		}
		n, err := strconv.Atoi(value)
		if err != nil {
			return errors.New("invalid transaction inventory")
		}
		if n == 0 {
			return nil
		}
		t := time.NewTimer(50 * time.Millisecond)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
	}
}

// BackupCreate makes one fenced cut, then streams the exported snapshot to an encrypted archive.
func BackupCreate(ctx context.Context, o Options) (result Report, resultErr error) {
	if !filepath.IsAbs(o.Archive) || filepath.Clean(o.Archive) != o.Archive || o.Recipient == "" || o.FreezeTimeout <= 0 {
		return Report{}, errors.New("backup requires an absolute archive, recipient, and positive freeze timeout")
	}
	s, err := captureResolve(ctx, o)
	if err != nil {
		return Report{}, err
	}
	for _, source := range []string{filepath.Join(s.dir, "data"), filepath.Join(s.dir, "optional-secrets"), o.AgentStateDir} {
		if source == "" {
			continue
		}
		rel, err := filepath.Rel(source, filepath.Dir(o.Archive))
		if err != nil || rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))) {
			return Report{}, errors.New("archive staging cannot be inside captured state")
		}
	}
	stage, err := makeStage(o.Archive)
	if err != nil {
		return Report{}, err
	}
	defer func() {
		if err := os.RemoveAll(stage); err != nil {
			result = Report{}
			resultErr = errors.Join(resultErr, fmt.Errorf("remove private backup staging directory %s: %w", stage, err))
		}
	}()
	deployment := filepath.Join(stage, "deployment")
	if err = os.Mkdir(deployment, 0700); err != nil {
		return Report{}, err
	}
	if err = os.Mkdir(filepath.Join(deployment, "data"), 0700); err != nil {
		return Report{}, err
	}
	attachmentSource := filepath.Join(s.dir, "data", "attachments")
	attachmentTarget := filepath.Join(deployment, "data", "attachments")
	versions, err := backupTreeCopy(ctx, attachmentSource, attachmentTarget)
	if err != nil {
		return Report{}, err
	}
	var snapshot *captureSnapshot
	var coverage recordbackup.ComposeAgentCoverage
	defer func() { snapshot.close() }()
	err = deploy.WithOrdinaryBackupController(ctx, s.dir, func() error {
		guardCtx, guardCancel := context.WithTimeout(ctx, o.FreezeTimeout)
		defer guardCancel()
		source := deploy.OrdinaryComposeBackupSource{
			WorkingDirectory:    s.dir,
			Project:             s.project,
			ImageID:             s.identity.Build,
			DatabaseContainerID: s.containers["db"].ID,
		}
		err := deploy.WithOrdinaryComposeBackupGuard(guardCtx, source, func() error {
			current, err := captureResolve(ctx, o)
			if err != nil {
				return err
			}
			if current.dir != s.dir || current.project != s.project || current.identity != s.identity || current.session != s.session || current.dbID != s.dbID || current.containers["db"].ID != s.containers["db"].ID || current.configDigests != s.configDigests {
				return errors.New("source configuration changed during backup")
			}
			cutCtx, cancel := context.WithTimeout(ctx, o.FreezeTimeout)
			defer cancel()
			freeze := backupfence.WithFreeze
			if s.workerDigest != "" {
				freeze = backupfence.WithDeletionWorkerFreeze
			}
			return freeze(cutCtx, filepath.Join(s.dir, "maintenance", "backup"), func(frozen context.Context) error {
				if err := captureRecheck(frozen, s); err != nil {
					return err
				}
				for _, name := range []string{".env", "compose.yaml", "compose.proxy-host.yaml", "compose.proxy-network.yaml"} {
					if err := captureCopy(frozen, filepath.Join(s.dir, name), filepath.Join(deployment, name)); err != nil {
						return errors.New("cannot stage deployment configuration")
					}
				}
				stagedDigests, err := captureConfigDigests(deployment)
				if err != nil || stagedDigests != s.configDigests {
					return errors.New("Compose configuration changed during backup")
				}
				if _, err := os.Lstat(filepath.Join(s.dir, "optional-secrets")); err == nil {
					if err := captureCopyOptionalSecrets(frozen, filepath.Join(s.dir, "optional-secrets"), filepath.Join(deployment, "optional-secrets")); err != nil {
						return errors.New("cannot stage optional secrets")
					}
				} else if !errors.Is(err, os.ErrNotExist) {
					return errors.New("cannot inspect optional secrets")
				}
				if err := captureDrain(frozen, s.containers["db"].ID); err != nil {
					return err
				}
				if err := backupTreeReconcile(frozen, attachmentSource, attachmentTarget, versions); err != nil {
					return err
				}
				for _, name := range []string{"local-namespace-init", "records-authority", "center-config"} {
					if err := captureCopy(frozen, filepath.Join(s.dir, "data", name), filepath.Join(deployment, "data", name)); err != nil {
						return errors.New("cannot stage ordinary state")
					}
				}
				if err := captureCopyPortableSecrets(frozen, filepath.Join(s.dir, "data", "secrets"), filepath.Join(deployment, "data", "secrets")); err != nil {
					return errors.New("cannot stage ordinary secrets")
				}
				snapshot, err = captureStartSnapshot(frozen, ctx, s.containers["db"].ID)
				if err != nil {
					return err
				}
				coverage, err = stageAgentState(frozen, s.containers["db"].ID, s.session, o.AgentStateDir, filepath.Join(stage, "agents"), snapshot.id, o.AllowMissingAgentState)
				if err != nil {
					return err
				}
				globals, err := captureLimitedDocker(frozen, 1<<20, "exec", "--user", "postgres", s.containers["db"].ID, "pg_dumpall", "--globals-only", "-U", "postgres")
				if err != nil {
					return errors.New("database globals export failed")
				}
				if _, err = restoreGlobals(bytes.NewReader(globals)); err != nil {
					return errors.New("database globals are not ordinary")
				}
				if err = os.WriteFile(filepath.Join(stage, "roles.sql"), globals, 0600); err != nil {
					return err
				}
				if err = captureSequences(frozen, s.containers["db"].ID, stage); err != nil {
					return err
				}
				return frozen.Err()
			})
		})
		if err != nil {
			return err
		}
		if err := captureVerifySnapshot(ctx, s, stage, snapshot.id); err != nil {
			return err
		}
		file, err := os.OpenFile(filepath.Join(stage, "database.dump"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		err = dockerIO(ctx, nil, file, "exec", "--user", "postgres", s.containers["db"].ID, "pg_dump", "--format=custom", "--snapshot="+snapshot.id, "--no-password", "-U", "postgres", "-d", "houfeng")
		closeErr := file.Close()
		if err != nil {
			return errors.New("database snapshot export failed")
		}
		if closeErr != nil {
			return closeErr
		}
		if err := captureRecheck(ctx, s); err != nil {
			return err
		}
		snapshot.close()
		snapshot = nil
		return nil
	})
	if err != nil {
		return Report{}, err
	}
	summary, err := recordbackup.SealComposeBundle(ctx, stage, o.Archive, o.Recipient, s.identity, coverage.OmittedActiveSessions...)
	if err != nil {
		return Report{}, err
	}
	return Report{Stage: "backup_created", Identity: summary.Identity, Files: summary.Files, Bytes: summary.Bytes, AgentState: summary.AgentState, ScannerRef: summary.ScannerRef}, nil
}
