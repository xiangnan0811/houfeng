//go:build linux

package composerecovery

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/deploy"
)

// This is the same source reader projection used by the C84 Compose activation.
const sourceRestoreReaderEntrypoint = `set +x
[ -f /run/houfeng-backup/source-runtime/reader.url ] && [ -r /run/houfeng-backup/source-runtime/reader.url ] && [ -s /run/houfeng-backup/source-runtime/reader.url ] || exit 1
[ -f /run/houfeng-backup/source-runtime/witness-identity.json ] && [ -r /run/houfeng-backup/source-runtime/witness-identity.json ] && [ -s /run/houfeng-backup/source-runtime/witness-identity.json ] || exit 1
HOUFENG_DELETION_WITNESS_DATABASE_URL="$(cat /run/houfeng-backup/source-runtime/reader.url)" || exit 1
[ -n "$HOUFENG_DELETION_WITNESS_DATABASE_URL" ] || exit 1
HOUFENG_SOURCE_WITNESS_IDENTITY_FILE=/run/houfeng-backup/source-runtime/witness-identity.json
export HOUFENG_DELETION_WITNESS_DATABASE_URL HOUFENG_SOURCE_WITNESS_IDENTITY_FILE
exec /usr/local/bin/houfeng-docker-entrypoint "$@"`

var sourceRestoreStockServices = []string{"db", "houfeng-record-authority", "clamav", "houfeng-content-processor", "houfeng"}

type sourceRestoreStockCheck uint8

const (
	sourceRestoreStockLive sourceRestoreStockCheck = iota
	sourceRestoreStockOwned
)

type sourceRestoreStock struct {
	p              sourceRestorePrepared
	overlay, proxy string
	config         captureCompose
	digests        [4][32]byte
	workerRecipe   bool
	ids            map[string]string
	processes      map[string]sourceRestoreStockProcess
	executables    map[string]string
	identities     map[string]deploy.SourceRestoreProcessIdentity
}

type sourceRestoreStockProcess struct {
	pid     int
	started string
}

type sourceRestoreStockContainer struct {
	ID, Name, Image string
	Config          struct {
		Image, User          string
		Entrypoint, Cmd, Env []string
		Labels               map[string]string
	}
	State struct {
		Running, Restarting bool
		Pid                 int
		StartedAt, Status   string
	}
	HostConfig struct {
		PortBindings                           map[string]json.RawMessage
		ReadonlyRootfs, Privileged             bool
		PidMode                                string
		CapAdd, CapDrop, SecurityOpt, GroupAdd []string
		RestartPolicy                          struct{ Name string }
	}
	NetworkSettings struct {
		Ports    map[string]json.RawMessage
		Networks map[string]json.RawMessage
	}
	Mounts []sourceRestoreStockMount
}

type sourceRestoreStockMount struct {
	Type, Source, Destination string
	RW                        bool
}

func sourceRestoreStockNew(ctx context.Context, p sourceRestorePrepared) (*sourceRestoreStock, error) {
	if ctx == nil || checkLocalDocker(ctx) != nil || sourceRestorePostgresAnchor(p.Target, p) != nil || verifyComposeAssets(ctx, p.Target, p.TargetImage) != nil {
		return nil, errSourceRestoreOnline
	}
	identity := p.Summary.Bundle.Identity
	identity.Build = p.TargetImage
	workerRecipe, err := restoreValidatePinnedConfig(ctx, p.Target, p.Project, identity, "")
	if err != nil {
		return nil, errSourceRestoreOnline
	}
	digests, err := captureConfigDigests(p.Target)
	if err != nil {
		return nil, errSourceRestoreOnline
	}
	env, err := composeConfigCommand(ctx, p.Target, p.Project, "", "config", "--environment")
	if err != nil {
		return nil, errSourceRestoreOnline
	}
	values := composeEnvironment(env)
	overlay := composeProxyOverlay(values["COMPOSE_FILE"])
	body, err := composeConfigCommand(ctx, p.Target, p.Project, overlay, "config", "--format", "json")
	if err == nil && workerRecipe {
		body, err = sourceComposeConfig(ctx, p.Target, p.Project, overlay, "", digests[1], "config", "--format", "json")
	}
	var config captureCompose
	if err != nil || overlay == "" || json.Unmarshal(body, &config) != nil || config.Name != p.Project || config.Networks["default"].Name != p.Project+"_default" {
		return nil, errSourceRestoreOnline
	}
	return &sourceRestoreStock{p: p, overlay: overlay, proxy: values["HOUFENG_PROXY_NETWORK"], config: config, digests: digests, workerRecipe: workerRecipe, ids: make(map[string]string), processes: make(map[string]sourceRestoreStockProcess), executables: make(map[string]string), identities: make(map[string]deploy.SourceRestoreProcessIdentity)}, nil
}

func (s *sourceRestoreStock) recipe() error {
	d, err := captureConfigDigests(s.p.Target)
	if err != nil || d != s.digests || sourceRestorePostgresAnchor(s.p.Target, s.p) != nil {
		return errSourceRestoreOnline
	}
	return nil
}

func (s *sourceRestoreStock) override() []byte {
	quote := func(v string) string { b, _ := json.Marshal(strings.ReplaceAll(v, "$", "$$")); return string(b) }
	var b strings.Builder
	b.WriteString("services:\n")
	for _, service := range sourceRestoreStockServices {
		b.WriteString("  " + service + ":\n    labels:\n      houfeng.source.recovery: " + quote(s.p.OperationID) + "\n")
		if service == "houfeng" || service == "houfeng-content-processor" {
			b.WriteString("    entrypoint: [\"/bin/sh\", \"-ec\", " + quote(sourceRestoreReaderEntrypoint) + ", \"houfeng-source\"]\n")
			if service == "houfeng" {
				b.WriteString("    command: [\"/usr/local/bin/houfeng-center\"]\n")
				b.WriteString("    depends_on: !reset {}\n")
			}
		}
	}
	return []byte(b.String())
}

func (s *sourceRestoreStock) withCompose(ctx context.Context, fn func(string) error) error {
	if s.recipe() != nil {
		return errSourceRestoreOnline
	}
	f, err := os.CreateTemp(s.p.directory(), ".stock-compose-*.yaml")
	if err != nil {
		return errSourceRestoreOnline
	}
	name := f.Name()
	defer os.Remove(name)
	if s.workerRecipe {
		if err := sourceComposeWriteBase(s.p.Target, name+".base", s.digests[1]); err != nil {
			f.Close()
			return errSourceRestoreOnline
		}
		defer os.Remove(name + ".base")
	}
	body := s.override()
	n, writeErr := f.Write(body)
	closeErr := f.Close()
	if writeErr != nil || n != len(body) || closeErr != nil || fn(name) != nil || s.recipe() != nil {
		return errSourceRestoreOnline
	}
	return nil
}

func (s *sourceRestoreStock) compose(ctx context.Context, override string, args ...string) ([]byte, error) {
	recipe := filepath.Join(s.p.Target, "compose.yaml")
	if s.workerRecipe {
		recipe = override + ".base"
	}
	base := []string{"compose", "--project-directory", s.p.Target, "--env-file", filepath.Join(s.p.Target, ".env"), "-f", recipe, "-f", filepath.Join(s.p.Target, s.overlay), "-f", override, "--project-name", s.p.Project}
	return docker(ctx, append(base, args...)...)
}

// Prepare the scanner from the pinned stock Compose recipe before activation
// opens APP. Existing local images are reused and no operator preload is needed.
func sourceRestorePrepareScanner(ctx context.Context, p sourceRestorePrepared) error {
	stock, err := sourceRestoreStockNew(ctx, p)
	if err != nil {
		return errSourceRestoreOnline
	}
	image := stock.config.Services["clamav"].Image
	if image == "" {
		return errSourceRestoreOnline
	}
	if _, err := imageID(ctx, image); err == nil {
		return nil
	}
	if stock.withCompose(ctx, func(override string) error {
		_, err := stock.compose(ctx, override, "pull", "--policy", "missing", "clamav")
		return err
	}) != nil {
		return errSourceRestoreOnline
	}
	if _, err := imageID(ctx, image); err != nil {
		return errSourceRestoreOnline
	}
	return nil
}

func (s *sourceRestoreStock) hash(ctx context.Context, override, service string) (string, error) {
	body, err := s.compose(ctx, override, "config", "--hash", service)
	fields := strings.Fields(string(body))
	if err != nil || len(fields) != 2 || fields[0] != service || !sourceCaptureHashPattern.MatchString(fields[1]) {
		return "", errSourceRestoreOnline
	}
	return fields[1], nil
}

func (s *sourceRestoreStock) inspect(ctx context.Context, id, service, hash string, running bool, check sourceRestoreStockCheck) (sourceRestoreStockContainer, error) {
	var c sourceRestoreStockContainer
	body, err := docker(ctx, "inspect", id)
	var list []sourceRestoreStockContainer
	if err != nil || json.Unmarshal(body, &list) != nil || len(list) != 1 {
		return c, errSourceRestoreOnline
	}
	c = list[0]
	image := s.p.TargetImage
	if service == "db" {
		image = s.p.Summary.Bundle.Identity.DatabaseImage
	}
	if service == "clamav" {
		image, err = imageID(ctx, s.config.Services[service].Image)
		if err != nil {
			return c, errSourceRestoreOnline
		}
	}
	l := c.Config.Labels
	if c.ID != id || c.Name != "/"+s.p.Project+"-"+service+"-1" || c.Image != image || l["com.docker.compose.project"] != s.p.Project || l["com.docker.compose.service"] != service || l["com.docker.compose.project.working_dir"] != s.p.Target || l["com.docker.compose.config-hash"] != hash || l["com.docker.compose.oneoff"] == "True" || l["houfeng.source.recovery"] != s.p.OperationID || c.HostConfig.Privileged || c.HostConfig.PidMode != "" || len(c.HostConfig.CapAdd) != 0 || c.HostConfig.RestartPolicy.Name != "unless-stopped" || (running && (!c.State.Running || c.State.Pid <= 0 || c.State.StartedAt == "")) {
		return c, errSourceRestoreOnline
	}
	if service != "clamav" && service != "db" && c.Config.Image != s.p.TargetImage {
		return c, errSourceRestoreOnline
	}
	if service == "db" || service == "clamav" {
		var images []struct {
			Config struct {
				User            string
				Entrypoint, Cmd []string
			}
		}
		imageBody, imageErr := docker(ctx, "image", "inspect", image)
		if imageErr != nil || json.Unmarshal(imageBody, &images) != nil || len(images) != 1 || c.Config.Image != s.config.Services[service].Image || c.Config.User != images[0].Config.User || !reflect.DeepEqual(c.Config.Entrypoint, images[0].Config.Entrypoint) || !reflect.DeepEqual(c.Config.Cmd, images[0].Config.Cmd) {
			return c, errSourceRestoreOnline
		}
	}
	var user string
	var entry, cmd []string
	switch service {
	case "houfeng":
		user = "houfeng:houfeng"
		entry = []string{"/bin/sh", "-ec", sourceRestoreReaderEntrypoint, "houfeng-source"}
		cmd = []string{"/usr/local/bin/houfeng-center"}
	case "houfeng-content-processor":
		user = "houfeng:houfeng"
		entry = []string{"/bin/sh", "-ec", sourceRestoreReaderEntrypoint, "houfeng-source"}
		cmd = []string{"/usr/local/bin/houfeng-content-processor"}
	case "houfeng-record-authority":
		user = "10002:10002"
		entry = []string{"/usr/local/bin/houfeng-record-platform-admin"}
		cmd = []string{"record-authority", "--scope", "compose"}
	}
	if entry != nil && (c.Config.User != user || !reflect.DeepEqual(c.Config.Entrypoint, entry) || !reflect.DeepEqual(c.Config.Cmd, cmd)) {
		return c, errSourceRestoreOnline
	}
	if (service == "houfeng-record-authority" || service == "houfeng-content-processor") && (!c.HostConfig.ReadonlyRootfs || !reflect.DeepEqual(c.HostConfig.CapDrop, []string{"ALL"}) || !reflect.DeepEqual(c.HostConfig.SecurityOpt, []string{"no-new-privileges:true"})) {
		return c, errSourceRestoreOnline
	}
	live := make(map[string]string, len(c.Config.Env))
	for _, item := range c.Config.Env {
		k, v, ok := strings.Cut(item, "=")
		if !ok {
			return c, errSourceRestoreOnline
		}
		live[k] = v
	}
	for k, v := range s.config.Services[service].Environment {
		if v == nil || live[k] != *v {
			return c, errSourceRestoreOnline
		}
	}
	if s.mounts(c, service, check) != nil {
		return c, errSourceRestoreOnline
	}
	if running {
		old, ok := s.processes[service]
		now := sourceRestoreStockProcess{c.State.Pid, c.State.StartedAt}
		if ok && old != now {
			return c, errSourceRestoreOnline
		}
		s.processes[service] = now
	}
	return c, nil
}

func (s *sourceRestoreStock) mounts(c sourceRestoreStockContainer, service string, check sourceRestoreStockCheck) error {
	type mount struct {
		source string
		rw     bool
	}
	want := map[string]mount{}
	add := func(target, source string, rw bool) { want[target] = mount{filepath.Join(s.p.Target, source), rw} }
	switch service {
	case "db":
		add("/var/lib/postgresql/data", "data/postgres", true)
	case "clamav":
		add("/var/lib/clamav", "data/clamav", true)
	case "houfeng-record-authority":
		add("/var/lib/houfeng", "data", false)
		add("/var/lib/houfeng-maintenance", "maintenance", true)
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
	default:
		return errSourceRestoreOnline
	}
	shadow := service == "houfeng-record-authority"
	secrets := map[string]bool{}
	if service == "db" {
		secrets["/run/secrets/postgres_bootstrap_password"] = false
	}
	if service == "houfeng" {
		for _, name := range []string{"houfeng_runtime_password", "houfeng_initial_password", "houfeng_session_hmac_key"} {
			secrets["/run/secrets/"+name] = false
		}
	}
	for _, m := range c.Mounts {
		if shadow && m.Type == "tmpfs" && m.Destination == "/var/lib/houfeng/secrets" && m.RW {
			shadow = false
			continue
		}
		if mounted, secret := secrets[m.Destination]; secret {
			if mounted || m.Type != "bind" || m.RW || !filepath.IsAbs(m.Source) || filepath.Clean(m.Source) != m.Source {
				return errSourceRestoreOnline
			}
			secrets[m.Destination] = true
			continue
		}
		w, ok := want[m.Destination]
		if !ok || m.Type != "bind" || m.Source != w.source || m.RW != w.rw {
			return errSourceRestoreOnline
		}
		delete(want, m.Destination)
	}
	if shadow || len(want) != 0 {
		return errSourceRestoreOnline
	}
	if check == sourceRestoreStockOwned {
		return nil
	}
	// The verified stock Compose recipe supplies environment-backed secrets.
	// Compose can project those as files instead of Docker bind mounts.
	if c.State.Running && len(secrets) != 0 {
		root := fmt.Sprintf("/proc/%d/root", c.State.Pid)
		for _, dir := range []string{"run", "run/secrets"} {
			info, err := os.Lstat(filepath.Join(root, dir))
			if err != nil || !info.IsDir() {
				return errSourceRestoreOnline
			}
		}
		for path, mounted := range secrets {
			info, err := os.Lstat(filepath.Join(root, path))
			if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || (!mounted && info.Mode().Perm()&0222 != 0) {
				return errSourceRestoreOnline
			}
		}
	}
	if service == "db" && c.State.Running && !captureSameObject(filepath.Join(s.p.Target, "data/postgres"), fmt.Sprintf("/proc/%d/root/var/lib/postgresql/data", c.State.Pid)) {
		return errSourceRestoreOnline
	}
	return nil
}

// inventory includes stopped containers, so an unknown project object cannot be
// hidden by stopping it. The hashes come from the released assets plus our
// deterministic source-reader projection.
func (s *sourceRestoreStock) inventory(ctx context.Context, override string, required map[string]bool, check sourceRestoreStockCheck) (map[string]sourceRestoreStockContainer, string, error) {
	out, err := docker(ctx, "ps", "-aq", "--no-trunc", "--filter", "label=com.docker.compose.project="+s.p.Project)
	if err != nil {
		return nil, "", errSourceRestoreOnline
	}
	ids := strings.Fields(string(out))
	observed := make(map[string]sourceRestoreStockContainer)
	for _, id := range ids {
		body, inspectErr := docker(ctx, "inspect", id)
		var list []sourceRestoreStockContainer
		if inspectErr != nil || json.Unmarshal(body, &list) != nil || len(list) != 1 {
			return nil, "", errSourceRestoreOnline
		}
		service := list[0].Config.Labels["com.docker.compose.service"]
		allowed := false
		for _, name := range sourceRestoreStockServices {
			if service == name {
				allowed = true
				break
			}
		}
		if !allowed || observed[service].ID != "" {
			return nil, "", errSourceRestoreOnline
		}
		hash, hashErr := s.hash(ctx, override, service)
		if hashErr != nil {
			return nil, "", errSourceRestoreOnline
		}
		c, inspectErr := s.inspect(ctx, id, service, hash, required[service], check)
		if inspectErr != nil {
			return nil, "", errSourceRestoreOnline
		}
		if previous := s.ids[service]; previous != "" && previous != id {
			return nil, "", errSourceRestoreOnline
		}
		s.ids[service] = id
		observed[service] = c
	}
	for service, needed := range required {
		if needed && observed[service].ID == "" {
			return nil, "", errSourceRestoreOnline
		}
	}
	volumes, err := docker(ctx, "volume", "ls", "-q", "--filter", "label=com.docker.compose.project="+s.p.Project)
	if err != nil || len(strings.Fields(string(volumes))) != 0 {
		return nil, "", errSourceRestoreOnline
	}
	nets, err := docker(ctx, "network", "ls", "-q", "--no-trunc", "--filter", "label=com.docker.compose.project="+s.p.Project)
	if err != nil {
		return nil, "", errSourceRestoreOnline
	}
	networks := strings.Fields(string(nets))
	if len(networks) > 1 || (len(observed) > 0 && len(networks) != 1) {
		return nil, "", errSourceRestoreOnline
	}
	if len(networks) == 0 {
		return observed, "", nil
	}
	networkID := networks[0]
	body, err := docker(ctx, "network", "inspect", networkID)
	var details []struct {
		ID, Name, Driver, Scope string
		Internal, Ingress       bool
		Labels                  map[string]string
		Containers              map[string]json.RawMessage
	}
	if err != nil || json.Unmarshal(body, &details) != nil || len(details) != 1 || details[0].ID != networkID || details[0].Name != s.config.Networks["default"].Name || details[0].Driver != "bridge" || details[0].Scope != "local" || details[0].Ingress || details[0].Labels["com.docker.compose.project"] != s.p.Project || details[0].Labels["com.docker.compose.network"] != "default" {
		return nil, "", errSourceRestoreOnline
	}
	for id := range details[0].Containers {
		found := false
		for _, c := range observed {
			if c.ID == id {
				found = true
				break
			}
		}
		if !found {
			return nil, "", errSourceRestoreOnline
		}
	}
	if check == sourceRestoreStockOwned {
		return observed, networkID, nil
	}
	for service, c := range observed {
		if !c.State.Running {
			continue
		}
		config := s.config.Services[service]
		if len(c.NetworkSettings.Networks) != len(config.Networks) {
			return nil, "", errSourceRestoreOnline
		}
		for key, expected := range config.Networks {
			name := s.config.Networks[key].Name
			raw, ok := c.NetworkSettings.Networks[name]
			var endpoint struct {
				NetworkID, IPAddress string
				Aliases              []string
			}
			if !ok || json.Unmarshal(raw, &endpoint) != nil || (key == "default" && endpoint.NetworkID != networkID) || (key != "default" && (service != "houfeng" || key != "houfeng-proxy" || s.overlay != "compose.proxy-network.yaml" || name != s.proxy)) {
				return nil, "", errSourceRestoreOnline
			}
			if key != "default" {
				proxyBody, proxyErr := docker(ctx, "network", "inspect", name)
				var proxy []struct {
					ID, Name, Driver, Scope string
					Ingress                 bool
				}
				if proxyErr != nil || json.Unmarshal(proxyBody, &proxy) != nil || len(proxy) != 1 || proxy[0].ID != endpoint.NetworkID || proxy[0].Name != name || proxy[0].Driver != "bridge" || proxy[0].Scope != "local" || proxy[0].Ingress {
					return nil, "", errSourceRestoreOnline
				}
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
					return nil, "", errSourceRestoreOnline
				}
			}
		}
		if service != "houfeng" {
			if len(c.HostConfig.PortBindings) != 0 {
				return nil, "", errSourceRestoreOnline
			}
			for _, b := range c.NetworkSettings.Ports {
				if string(b) != "null" && string(b) != "[]" {
					return nil, "", errSourceRestoreOnline
				}
			}
		}
	}
	if center, ok := observed["houfeng"]; ok && center.State.Running {
		db, ok := observed["db"]
		if !ok || !db.State.Running {
			return nil, "", errSourceRestoreOnline
		}
		toCapture := func(c sourceRestoreStockContainer) captureContainer {
			var x captureContainer
			x.ID = c.ID
			x.NetworkSettings.Networks = c.NetworkSettings.Networks
			x.NetworkSettings.Ports = c.NetworkSettings.Ports
			x.HostConfig.PortBindings = c.HostConfig.PortBindings
			return x
		}
		if captureIngress(captureSource{config: s.config, proxyOverlay: s.overlay, proxyNetwork: s.proxy, containers: map[string]captureContainer{"houfeng": toCapture(center), "db": toCapture(db)}}) != nil {
			return nil, "", errSourceRestoreOnline
		}
	}
	return observed, networkID, nil
}

func (s *sourceRestoreStock) start(ctx context.Context, service string) error {
	return s.withCompose(ctx, func(override string) error {
		observed, _, err := s.inventory(ctx, override, nil, sourceRestoreStockLive)
		if err != nil {
			return err
		}
		if observed[service].ID != "" {
			return errSourceRestoreOnline
		}
		if _, err = s.compose(ctx, override, "up", "--no-start", "--no-deps", "--no-build", "--pull", "never", service); err != nil {
			return errSourceRestoreOnline
		}
		observed, _, err = s.inventory(ctx, override, nil, sourceRestoreStockLive)
		if err != nil || observed[service].ID == "" || observed[service].State.Running {
			return errSourceRestoreOnline
		}
		return s.startExisting(ctx, override, service, observed[service].ID)
	})
}

func (s *sourceRestoreStock) startExisting(ctx context.Context, override, service, id string) error {
	// Compose injects environment-backed secrets when starting the DB and Center.
	if service == "db" || service == "houfeng" {
		_, err := s.compose(ctx, override, "start", service)
		return err
	}
	_, err := docker(ctx, "start", id)
	return err
}

func (s *sourceRestoreStock) verify(ctx context.Context, required map[string]bool) (map[string]sourceRestoreStockContainer, string, error) {
	var observed map[string]sourceRestoreStockContainer
	var network string
	err := s.withCompose(ctx, func(override string) error {
		var err error
		observed, network, err = s.inventory(ctx, override, required, sourceRestoreStockLive)
		return err
	})
	if err != nil {
		return nil, "", err
	}
	for _, service := range []string{"houfeng-record-authority", "houfeng-content-processor", "houfeng"} {
		if !required[service] {
			continue
		}
		path := map[string]string{"houfeng-record-authority": "/usr/local/bin/houfeng-record-platform-admin", "houfeng-content-processor": "/usr/local/bin/houfeng-content-processor", "houfeng": "/usr/local/bin/houfeng-center"}[service]
		digest := s.executables[service]
		if digest == "" {
			digest, err = restoreImageExecutableDigest(ctx, s.p.TargetImage, path)
			if err != nil {
				return nil, "", errSourceRestoreOnline
			}
			s.executables[service] = digest
		}
		identity, observeErr := deploy.ObserveSourceRestoreProcess(ctx, observed[service].ID, service, s.p.TargetImage, digest)
		if observeErr != nil {
			return nil, "", errSourceRestoreOnline
		}
		if previous, ok := s.identities[service]; ok && previous != identity {
			return nil, "", errSourceRestoreOnline
		}
		s.identities[service] = identity
	}
	return observed, network, err
}

func (s *sourceRestoreStock) wait(ctx context.Context, service string, healthy bool) error {
	deadline, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		body, err := docker(deadline, "inspect", s.ids[service])
		var list []struct {
			State struct {
				Running bool
				Status  string
				Health  struct{ Status string }
			}
		}
		if err != nil || json.Unmarshal(body, &list) != nil || len(list) != 1 {
			return errSourceRestoreOnline
		}
		state := list[0].State
		if state.Running && (!healthy || state.Health.Status == "healthy") {
			return nil
		}
		if state.Status != "created" && state.Status != "running" || state.Health.Status == "unhealthy" {
			return errSourceRestoreOnline
		}
		select {
		case <-deadline.Done():
			return errSourceRestoreOnline
		case <-ticker.C:
		}
	}
}

func (s *sourceRestoreStock) waitProcessor(ctx context.Context) error {
	digest, err := restoreImageExecutableDigest(ctx, s.p.TargetImage, "/usr/local/bin/houfeng-content-processor")
	if err != nil {
		return errSourceRestoreOnline
	}
	s.executables["houfeng-content-processor"] = digest
	deadline, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		identity, err := deploy.ObserveSourceRestoreProcess(deadline, s.ids["houfeng-content-processor"], "houfeng-content-processor", s.p.TargetImage, digest)
		if err == nil {
			s.identities["houfeng-content-processor"] = identity
			return nil
		}
		select {
		case <-deadline.Done():
			return errSourceRestoreOnline
		case <-ticker.C:
		}
	}
}

func (s *sourceRestoreStock) connect(ctx context.Context, observed map[string]sourceRestoreStockContainer) (*pgx.Conn, error) {
	db := observed["db"]
	var endpoint struct{ IPAddress string }
	if json.Unmarshal(db.NetworkSettings.Networks[s.config.Networks["default"].Name], &endpoint) != nil || net.ParseIP(endpoint.IPAddress) == nil {
		return nil, errSourceRestoreOnline
	}
	secret, err := os.ReadFile(filepath.Join(s.p.Target, "data/secrets/db-init/postgres_bootstrap_password"))
	if err != nil || len(secret) == 0 || len(secret) > 4096 {
		clear(secret)
		return nil, errSourceRestoreOnline
	}
	defer clear(secret)
	config, err := pgx.ParseConfig("")
	if err != nil {
		return nil, errSourceRestoreOnline
	}
	config.Host, config.Port, config.Database, config.User, config.Password = endpoint.IPAddress, 5432, s.p.Application.DatabaseName, "postgres", string(secret)
	config.TLSConfig, config.Fallbacks, config.RuntimeParams = nil, nil, map[string]string{}
	conn, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		return nil, errSourceRestoreOnline
	}
	physical, err := sourceRestorePhysical(ctx, conn, s.p)
	if err != nil || physical != s.p.Application {
		_ = conn.Close(context.Background())
		return nil, errSourceRestoreOnline
	}
	return conn, nil
}

func (t *sourceRestoreTopology) startDB(ctx context.Context) (*pgx.Conn, string, error) {
	s, err := sourceRestoreStockNew(ctx, t.p)
	if err != nil || restoreNoProjectResources(ctx, t.p.Project) != nil {
		return nil, "", errSourceRestoreOnline
	}
	t.stock = s
	if s.start(ctx, "db") != nil || s.wait(ctx, "db", true) != nil {
		return nil, "", errSourceRestoreOnline
	}
	observed, network, err := s.verify(ctx, map[string]bool{"db": true})
	if err != nil {
		return nil, "", errSourceRestoreOnline
	}
	conn, err := s.connect(ctx, observed)
	return conn, network, err
}

func (t *sourceRestoreTopology) startAuthority(ctx context.Context) error {
	if t.stock == nil || t.stock.start(ctx, "houfeng-record-authority") != nil || t.stock.wait(ctx, "houfeng-record-authority", true) != nil {
		return errSourceRestoreOnline
	}
	return t.verifyAuthority(ctx)
}

func (t *sourceRestoreTopology) verifyAuthority(ctx context.Context) error {
	if t.stock == nil {
		return errSourceRestoreOnline
	}
	_, _, err := t.stock.verify(ctx, map[string]bool{"db": true, "houfeng-record-authority": true})
	return err
}

func (t *sourceRestoreTopology) startProcessor(ctx context.Context) error {
	if t.stock == nil || t.verifyAuthority(ctx) != nil || t.stock.start(ctx, "clamav") != nil || t.stock.wait(ctx, "clamav", true) != nil || t.stock.start(ctx, "houfeng-content-processor") != nil || t.stock.wait(ctx, "houfeng-content-processor", false) != nil || t.stock.waitProcessor(ctx) != nil {
		return errSourceRestoreOnline
	}
	_, _, err := t.stock.verify(ctx, map[string]bool{"db": true, "houfeng-record-authority": true, "clamav": true, "houfeng-content-processor": true})
	return err
}

func (t *sourceRestoreTopology) startCenter(ctx context.Context) error {
	if t.stock == nil {
		return errSourceRestoreOnline
	}
	_, _, err := t.stock.verify(ctx, map[string]bool{"db": true, "houfeng-record-authority": true, "clamav": true, "houfeng-content-processor": true})
	if err != nil || t.stock.start(ctx, "houfeng") != nil || t.stock.wait(ctx, "houfeng", true) != nil {
		return errSourceRestoreOnline
	}
	return t.verifyComplete(ctx)
}

func (t *sourceRestoreTopology) verifyComplete(ctx context.Context) error {
	if t.stock == nil {
		return errSourceRestoreOnline
	}
	_, _, err := t.stock.verify(ctx, map[string]bool{"db": true, "houfeng-record-authority": true, "clamav": true, "houfeng-content-processor": true, "houfeng": true})
	return err
}

func sourceRestoreTopologyReplay(ctx context.Context, p sourceRestorePrepared) (*sourceRestoreTopology, *pgx.Conn, string, error) {
	s, err := sourceRestoreStockNew(ctx, p)
	if err != nil {
		return nil, nil, "", errSourceRestoreOnline
	}
	t := &sourceRestoreTopology{p: p, stock: s}
	observed, network, err := s.verify(ctx, map[string]bool{"db": true, "houfeng-record-authority": true, "clamav": true, "houfeng-content-processor": true, "houfeng": true})
	if err != nil {
		return nil, nil, "", errSourceRestoreOnline
	}
	conn, err := s.connect(ctx, observed)
	if err != nil {
		return nil, nil, "", errSourceRestoreOnline
	}
	return t, conn, network, nil
}

// Quarantine never stops PostgreSQL until the controller closes and drains its
// recovered admission. Namespace workers are removed only after their exact
// operation and installed network have been checked.
func sourceRestoreTopologyQuarantine(ctx context.Context, p sourceRestorePrepared) (*pgx.Conn, func(context.Context) error, error) {
	s, err := sourceRestoreStockNew(ctx, p)
	if err != nil {
		return nil, nil, errSourceRestoreOnline
	}
	project, err := docker(ctx, "ps", "-aq", "--no-trunc", "--filter", "label=com.docker.compose.project="+p.Project)
	if err != nil {
		return nil, nil, errSourceRestoreOnline
	}
	networks, err := docker(ctx, "network", "ls", "-q", "--no-trunc", "--filter", "label=com.docker.compose.project="+p.Project)
	if err != nil {
		return nil, nil, errSourceRestoreOnline
	}
	isolationDB, err := sourceRestoreNamedResource(ctx, "container", "houfeng-source-verify-db-"+p.OperationID)
	if err != nil {
		return nil, nil, errSourceRestoreOnline
	}
	isolationNetwork, err := sourceRestoreNamedResource(ctx, "network", "houfeng-source-verify-"+p.OperationID)
	if err != nil {
		return nil, nil, errSourceRestoreOnline
	}
	stockPresent := len(strings.Fields(string(project))) != 0 || len(strings.Fields(string(networks))) != 0
	if stockPresent && (isolationDB != "" || isolationNetwork != "") {
		return nil, nil, errSourceRestoreOnline
	}
	if !stockPresent {
		return sourceRestoreStageQuarantine(ctx, p)
	}
	netIDs := strings.Fields(string(networks))
	worker, err := sourceRestoreNamedResource(ctx, "container", "houfeng-source-namespace-"+p.OperationID)
	if err != nil {
		return nil, nil, errSourceRestoreOnline
	}
	if worker != "" {
		if len(netIDs) != 1 || sourceRestoreNamespaceWorker(ctx, p, netIDs[0], worker) != nil {
			return nil, nil, errSourceRestoreOnline
		}
		if _, err = docker(ctx, "rm", "-f", worker); err != nil {
			return nil, nil, errSourceRestoreOnline
		}
	}
	// A restarting writer can have no live PID or endpoints. Prove stock
	// ownership before stopping it, then verify the remaining live topology.
	writers := []string{"houfeng", "houfeng-content-processor", "clamav", "houfeng-record-authority"}
	var network string
	err = s.withCompose(ctx, func(override string) error {
		observed, networkID, err := s.inventory(ctx, override, nil, sourceRestoreStockOwned)
		if err != nil {
			return err
		}
		network = networkID
		for _, service := range writers {
			if c := observed[service]; c.State.Running || c.State.Restarting {
				if _, err = docker(ctx, "stop", c.ID); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, errSourceRestoreOnline
	}
	observed, verifiedNetwork, err := s.verify(ctx, nil)
	if err != nil || verifiedNetwork != network {
		return nil, nil, errSourceRestoreOnline
	}
	for _, service := range writers {
		if c := observed[service]; c.State.Running || c.State.Restarting {
			return nil, nil, errSourceRestoreOnline
		}
	}
	if db := observed["db"]; db.ID != "" && !db.State.Running {
		startErr := s.withCompose(ctx, func(override string) error {
			return s.startExisting(ctx, override, "db", db.ID)
		})
		if startErr != nil || s.wait(ctx, "db", true) != nil {
			return nil, nil, errSourceRestoreOnline
		}
		observed, network, err = s.verify(ctx, map[string]bool{"db": true})
		if err != nil {
			return nil, nil, errSourceRestoreOnline
		}
	}
	var conn *pgx.Conn
	if db := observed["db"]; db.ID != "" && db.State.Running {
		conn, err = s.connect(ctx, observed)
		if err != nil {
			return nil, nil, errSourceRestoreOnline
		}
	}
	cleanup := func(cleanupCtx context.Context) error {
		current, currentNetwork, verifyErr := s.verify(cleanupCtx, nil)
		if verifyErr != nil || currentNetwork != network {
			return errSourceRestoreOnline
		}
		for service, c := range current {
			if c.ID != observed[service].ID || (service != "db" && c.State.Running) {
				return errSourceRestoreOnline
			}
		}
		for _, service := range []string{"houfeng", "houfeng-content-processor", "clamav", "houfeng-record-authority", "db"} {
			c := current[service]
			if c.ID == "" {
				continue
			}
			if c.State.Running {
				if _, err := docker(cleanupCtx, "stop", c.ID); err != nil {
					return errSourceRestoreOnline
				}
			}
			if _, err := docker(cleanupCtx, "rm", c.ID); err != nil {
				return errSourceRestoreOnline
			}
		}
		if network != "" {
			if _, err := docker(cleanupCtx, "network", "rm", network); err != nil {
				return errSourceRestoreOnline
			}
		}
		if restoreNoProjectResources(cleanupCtx, p.Project) != nil {
			return errSourceRestoreOnline
		}
		return nil
	}
	return conn, cleanup, nil
}

// sourceRestoreStockIdentity is sealed by the controller before completion.
// Process identities are checked separately so an ordinary container restart
// is accepted only after a fresh health and renewal observation.
type sourceRestoreStockIdentity struct {
	DB           string `json:"db"`
	Authority    string `json:"authority"`
	ClamAV       string `json:"clamav"`
	Processor    string `json:"processor"`
	Center       string `json:"center"`
	Network      string `json:"network"`
	ProxyNetwork string `json:"proxy_network"`
}

func (t *sourceRestoreTopology) stockIdentity(ctx context.Context) (sourceRestoreStockIdentity, error) {
	var identity sourceRestoreStockIdentity
	if t.stock == nil {
		return identity, errSourceRestoreOnline
	}
	required := map[string]bool{"db": true, "houfeng-record-authority": true, "clamav": true, "houfeng-content-processor": true, "houfeng": true}
	observed, network, err := t.stock.verify(ctx, required)
	if err != nil || !sourceCaptureHashPattern.MatchString(network) {
		return identity, errSourceRestoreOnline
	}
	identity = sourceRestoreStockIdentity{DB: observed["db"].ID, Authority: observed["houfeng-record-authority"].ID, ClamAV: observed["clamav"].ID, Processor: observed["houfeng-content-processor"].ID, Center: observed["houfeng"].ID, Network: network}
	for _, id := range []string{identity.DB, identity.Authority, identity.ClamAV, identity.Processor, identity.Center} {
		if !sourceCaptureHashPattern.MatchString(id) {
			return sourceRestoreStockIdentity{}, errSourceRestoreOnline
		}
	}
	if t.stock.overlay == "compose.proxy-network.yaml" {
		var endpoint struct{ NetworkID string }
		if json.Unmarshal(observed["houfeng"].NetworkSettings.Networks[t.stock.proxy], &endpoint) != nil || !sourceCaptureHashPattern.MatchString(endpoint.NetworkID) {
			return sourceRestoreStockIdentity{}, errSourceRestoreOnline
		}
		identity.ProxyNetwork = endpoint.NetworkID
	}
	return identity, nil
}
