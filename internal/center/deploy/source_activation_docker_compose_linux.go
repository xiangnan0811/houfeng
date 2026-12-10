//go:build linux

package deploy

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func (p sourceActivationDockerPlan) composeOverride() []byte {
	quote := func(s string) string {
		b, _ := json.Marshal(strings.ReplaceAll(s, "$", "$$"))
		return string(b)
	}
	var b strings.Builder
	b.WriteString("services:\n")
	for _, service := range []string{"houfeng-secrets-init", "houfeng-local-namespace-init", "houfeng-record-authority", "houfeng-content-processor", "houfeng"} {
		b.WriteString("  " + service + ":\n    image: " + quote(p.ImageID) + "\n    restart: \"no\"\n    labels:\n      houfeng.source.activation: " + quote(p.TargetSHA256) + "\n")
		if service == "houfeng" || service == "houfeng-content-processor" {
			b.WriteString("    entrypoint: [\"/bin/sh\", \"-ec\", " + quote(sourceActivationReaderEntrypoint) + ", \"houfeng-source\"]\n")
			if service == "houfeng" {
				b.WriteString("    command: [\"/usr/local/bin/houfeng-center\"]\n")
			}
		}
	}
	return []byte(b.String())
}

// Every invocation uses the same sealed inputs and an ephemeral root-private
// override. Compose output can contain secrets and is never logged or persisted.
func (p sourceActivationDockerPlan) withCompose(ctx context.Context, fn func(string) error) error {
	if ctx == nil || p.verifyRecipe() != nil {
		return errComposeOfflineFence
	}
	f, err := os.CreateTemp("/tmp", "houfeng-source-compose-*.yaml")
	if err != nil {
		return errComposeOfflineFence
	}
	name := f.Name()
	defer f.Close()
	defer os.Remove(name)
	if p.WorkerRecipe {
		body, err := os.ReadFile(filepath.Join(p.Request.WorkingDirectory, "compose.yaml"))
		if err != nil || len(body) > 2<<20 || ordinaryDigestHex(body) != p.Recipe.Compose.SHA256 {
			return errComposeOfflineFence
		}
		derived, err := sourceActivationWorkerBase(body)
		if err != nil || p.verifyRecipe() != nil {
			return errComposeOfflineFence
		}
		base, err := os.OpenFile(name+".base", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return errComposeOfflineFence
		}
		defer os.Remove(base.Name())
		n, writeErr := base.Write(derived)
		closeErr := base.Close()
		if writeErr != nil || n != len(derived) || closeErr != nil {
			return errComposeOfflineFence
		}
	}
	body := p.composeOverride()
	n, writeErr := f.Write(body)
	closeErr := f.Close()
	if writeErr != nil || n != len(body) || closeErr != nil {
		return errComposeOfflineFence
	}
	runErr := fn(name)
	if verifyErr := p.verifyRecipe(); runErr != nil || verifyErr != nil {
		return errComposeOfflineFence
	}
	return nil
}

func (p sourceActivationDockerPlan) compose(ctx context.Context, override string, args ...string) ([]byte, error) {
	if p.verifyRecipe() != nil {
		return nil, errComposeOfflineFence
	}
	base := filepath.Join(p.Request.WorkingDirectory, "compose.yaml")
	if p.WorkerRecipe {
		base = override + ".base"
	}
	argv := []string{"--host", "unix:///var/run/docker.sock", "compose", "--project-name", p.Request.Project, "--project-directory", p.Request.WorkingDirectory, "--file", base, "--file", filepath.Join(p.Request.WorkingDirectory, p.Recipe.ProxyName), "--file", override}
	cmd := exec.CommandContext(ctx, "/usr/bin/docker", append(argv, args...)...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent", "DOCKER_CONFIG=/nonexistent", "HOUFENG_IMAGE=" + p.ImageID}
	cmd.WaitDelay = 3 * time.Second
	var out, stderr fenceLimitedBuffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	runErr := cmd.Run()
	if verifyErr := p.verifyRecipe(); runErr != nil || out.overflow || stderr.overflow || verifyErr != nil {
		return nil, errComposeOfflineFence
	}
	return out.Bytes(), nil
}

func sourceActivationServiceAllowed(service string) bool {
	switch service {
	case "houfeng-secrets-init", "houfeng-local-namespace-init", "houfeng-record-authority", "houfeng-content-processor", "houfeng", "clamav":
		return true
	}
	return false
}

func (p sourceActivationDockerPlan) serviceHash(ctx context.Context, override, service string) (string, error) {
	body, err := p.compose(ctx, override, "config", "--hash", service)
	fields := strings.Fields(string(body))
	if err != nil || len(fields) != 2 || fields[0] != service || !fenceID.MatchString(fields[1]) {
		return "", errComposeOfflineFence
	}
	return fields[1], nil
}

func (p sourceActivationDockerPlan) start(ctx context.Context, e SourceActivationEvidence, service string) (string, error) {
	if !p.valid(e) || !sourceActivationServiceAllowed(service) {
		return "", errComposeOfflineFence
	}
	state, err := p.observe(ctx, e)
	if err != nil || !state.Restored || state.StageAuthority != "" {
		return "", errComposeOfflineFence
	}
	if service == "clamav" {
		return p.startClamAV(ctx, e)
	}
	var result string
	err = p.withCompose(ctx, func(override string) error {
		hash, err := p.serviceHash(ctx, override, service)
		if err != nil {
			return err
		}
		id, err := p.findTargetService(ctx, service, hash)
		if err != nil {
			return err
		}
		if id == "" {
			if _, err := p.compose(ctx, override, "up", "--no-start", "--no-deps", "--no-build", "--pull", "never", "--force-recreate", service); err != nil {
				return err
			}
			id, err = p.findTargetService(ctx, service, hash)
			if err != nil || id == "" {
				return errComposeOfflineFence
			}
		}
		o, err := fenceInspect(ctx, id)
		if err != nil {
			return err
		}
		oneShot := service == "houfeng-secrets-init" || service == "houfeng-local-namespace-init"
		retry := false
		if oneShot && o.state == "exited" {
			started, restarts, code, err := ordinaryOneShotState(ctx, id)
			if err != nil || started.IsZero() || restarts != 0 || o.anchor.Restart != (fenceRestart{Name: "no"}) {
				return errComposeOfflineFence
			}
			retry = code != 0
		}
		if o.state == "created" || (o.state == "exited" && (!oneShot || retry)) {
			if _, err := p.compose(ctx, override, "up", "-d", "--no-deps", "--no-recreate", "--no-build", "--pull", "never", service); err != nil {
				return err
			}
			observed, err := p.findTargetService(ctx, service, hash)
			if err != nil || observed != id {
				return errComposeOfflineFence
			}
		} else if o.state != "running" && o.state != "exited" {
			return errComposeOfflineFence
		}
		result = id
		return nil
	})
	if err != nil || result == "" {
		return "", errComposeOfflineFence
	}
	if service == "houfeng-secrets-init" || service == "houfeng-local-namespace-init" || service == "houfeng-content-processor" {
		if sourceActivationWaitStart(ctx, result, service, e) != nil {
			return "", errComposeOfflineFence
		}
	}
	return result, nil
}
