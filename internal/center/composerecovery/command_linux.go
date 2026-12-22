//go:build linux

package composerecovery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"houfeng/internal/center/recordbackup"
)

// Options are the inputs to the explicit, host-side ordinary Compose operation.
type Options struct {
	ProjectDir             string
	ProjectName            string
	Archive                string
	Recipient              string
	IdentityPath           string
	TargetImageID          string
	AgentStateDir          string
	AllowMissingAgentState bool
	DisasterRecovery       bool
	ExcludedSessions       []string
	FreezeTimeout          time.Duration
}

// Report is safe to print without disclosing deployment credentials or content.
type Report struct {
	Stage            string                             `json:"stage"`
	Identity         recordbackup.ComposeBundleIdentity `json:"identity"`
	TargetImageID    string                             `json:"target_image_id,omitempty"`
	EvidenceRecovery string                             `json:"evidence_recovery,omitempty"`
	Files            int                                `json:"files,omitempty"`
	Bytes            int64                              `json:"bytes,omitempty"`
	AgentState       recordbackup.ComposeAgentCoverage  `json:"agent_state"`
	ScannerRef       string                             `json:"-"`
}

const localDockerSocket = "/var/run/docker.sock"

var immutableImagePattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func requireRoot() error {
	if os.Getuid() != 0 || os.Geteuid() != 0 {
		return errors.New("ordinary Compose recovery requires local host root")
	}
	return nil
}

func checkLocalDocker(ctx context.Context) error {
	if err := requireRoot(); err != nil {
		return err
	}
	info, err := docker(ctx, "info", "--format", "{{json .}}")
	if err != nil {
		return errors.New("local Docker daemon is unavailable")
	}
	var server struct {
		OSType          string
		SecurityOptions []string
	}
	if err := json.Unmarshal(info, &server); err != nil || server.OSType != "linux" {
		return errors.New("ordinary Compose recovery requires Linux Docker")
	}
	for _, option := range server.SecurityOptions {
		name, _, _ := strings.Cut(option, ",")
		if name == "name=rootless" || name == "name=userns" {
			return errors.New("ordinary Compose recovery requires rootful Docker without user namespaces")
		}
	}
	return nil
}

func docker(ctx context.Context, args ...string) ([]byte, error) {
	var output bytes.Buffer
	if err := dockerIO(ctx, nil, &output, args...); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}

func dockerIO(ctx context.Context, stdin io.Reader, stdout io.Writer, args ...string) error {
	return dockerIOWithImage(ctx, stdin, stdout, "", args...)
}

func dockerIOWithImage(ctx context.Context, stdin io.Reader, stdout io.Writer, image string, args ...string) error {
	if len(args) == 0 {
		return errors.New("missing Docker command")
	}
	command := exec.CommandContext(ctx, "/usr/bin/docker", append([]string{"--host", "unix://" + localDockerSocket}, args...)...)
	command.Env = []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C", "LC_ALL=C"}
	if image != "" {
		command.Env = append(command.Env, "HOUFENG_IMAGE="+image)
	}
	command.Stdin = stdin
	command.Stdout = stdout
	command.Stderr = io.Discard
	if err := command.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("Docker %s: %w", args[0], err)
	}
	return nil
}

// compose renders only the base asset, including during isolated restore.
func compose(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return composeConfigCommand(ctx, dir, "", "", args...)
}

// composeConfigCommand never starts a project or connects an external network.
// An overlay, when present, is selected only from the published asset names.
func composeConfigCommand(ctx context.Context, dir, project, overlay string, args ...string) ([]byte, error) {
	return composeConfigImageCommand(ctx, dir, project, overlay, "", args...)
}

// The source controller applies its already pinned image override only to
// this read-only render. The original .env bytes remain the backup input.
func composeConfigImageCommand(ctx context.Context, dir, project, overlay, image string, args ...string) ([]byte, error) {
	return composeConfigBaseCommand(ctx, dir, project, overlay, image, filepath.Join(dir, "compose.yaml"), args...)
}

func composeConfigBaseCommand(ctx context.Context, dir, project, overlay, image, recipe string, args ...string) ([]byte, error) {
	if image != "" && (!immutableImagePattern.MatchString(image) || len(args) == 0 || args[0] != "config") {
		return nil, errors.New("invalid source Compose recipe render")
	}
	base := []string{"compose", "--project-directory", dir, "--env-file", filepath.Join(dir, ".env"), "-f", recipe}
	if overlay != "" {
		if overlay != "compose.proxy-host.yaml" && overlay != "compose.proxy-network.yaml" {
			return nil, errors.New("invalid Compose proxy overlay")
		}
		base = append(base, "-f", filepath.Join(dir, overlay))
	}
	if project != "" {
		base = append(base, "--project-name", project)
	}
	var output bytes.Buffer
	if err := dockerIOWithImage(ctx, nil, &output, image, append(base, args...)...); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}

func composeEnvironment(body []byte) map[string]string {
	values := make(map[string]string)
	for _, line := range strings.Split(string(body), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if ok {
			values[key] = value
		}
	}
	return values
}

func composeProxyOverlay(files string) string {
	switch files {
	case "compose.yaml:compose.proxy-host.yaml":
		return "compose.proxy-host.yaml"
	case "compose.yaml:compose.proxy-network.yaml":
		return "compose.proxy-network.yaml"
	default:
		return ""
	}
}

func imageID(ctx context.Context, ref string) (string, error) {
	body, err := docker(ctx, "image", "inspect", "--format", "{{.Id}}", "--", ref)
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(body))
	if !immutableImagePattern.MatchString(id) {
		return "", errors.New("invalid Docker image identity")
	}
	return id, nil
}

// composeAssetMatches permits retained stock recipes for an
// image-only upgrade. Derive them only from the selected image's exact bytes.
func composeAssetMatches(name string, trusted, body []byte) bool {
	if bytes.Equal(trusted, body) {
		return true
	}
	if name != "compose.yaml" {
		return false
	}
	const scanner = "    image: clamav/clamav:1.4.7\n"
	const legacyScanner = "    image: clamav/clamav:1.4.3\n"
	if bytes.Contains(body, []byte(legacyScanner)) && bytes.Count(trusted, []byte(scanner)) == 1 {
		trusted = bytes.Replace(trusted, []byte(scanner), []byte(legacyScanner), 1)
		if bytes.Equal(trusted, body) {
			return true
		}
	}
	const prepare = "        install -d -o 10001 -g 10001 -m 0700 /state/agent-release-cache &&\n"
	const mount = "      - ./data/agent-release-cache:/var/lib/houfeng/agent-release-cache\n"
	if bytes.Count(trusted, []byte(prepare)) != 1 || bytes.Count(trusted, []byte(mount)) != 1 {
		return false
	}
	previous := bytes.Replace(trusted, []byte(prepare), nil, 1)
	previous = bytes.Replace(previous, []byte(mount), nil, 1)
	return bytes.Equal(previous, body)
}

// verifyComposeAssets checks assets against the selected locally trusted image
// before Compose is allowed to interpret any file from the recovery point.
func verifyComposeAssets(ctx context.Context, dir, image string) error {
	if !immutableImagePattern.MatchString(image) {
		return errors.New("Compose recovery requires a pinned Houfeng image")
	}
	for _, name := range []string{"compose.yaml", "compose.proxy-host.yaml", "compose.proxy-network.yaml"} {
		path := filepath.Join(dir, name)
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 64<<10 {
			return fmt.Errorf("invalid Compose recovery asset %s", name)
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read Compose recovery asset %s", name)
		}
		trusted, err := docker(ctx, "run", "--rm", "--pull=never", "--network=none", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--entrypoint=/bin/cat", image, "/usr/share/houfeng/compose/"+name)
		if err != nil {
			return fmt.Errorf("read Compose recovery asset %s from the pinned image: %w", name, err)
		}
		if !composeAssetMatches(name, trusted, body) {
			return fmt.Errorf("Compose recovery asset %s differs from the pinned image", name)
		}
	}
	return nil
}

func makeStage(dir string) (string, error) {
	parent := filepath.Dir(dir)
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil || resolved != parent || !filepath.IsAbs(parent) {
		return "", errors.New("recovery staging requires a canonical existing parent directory")
	}
	return os.MkdirTemp(parent, ".houfeng-recovery-")
}
