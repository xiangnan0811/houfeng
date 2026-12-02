//go:build linux

package upgradehost

import (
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
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	au "houfeng/internal/contracts/agentupgrade"
)

func systemctl(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "/usr/bin/systemctl", args...)
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C"}
	return cmd.CombinedOutput()
}

// localCheck has three outcomes: ready, a recognized agent-local failure, or
// indeterminate. Infrastructure failures must never trigger an automatic rollback.
func localCheck(ctx context.Context) (bool, error) {
	cmd := exec.CommandContext(ctx, "/usr/bin/systemd-run", "--quiet", "--wait", "--pipe", "--collect", "--service-type=exec", "--uid=houfeng-agent", "--property=EnvironmentFile=/etc/houfeng-agent/agent.env", "--property=NoNewPrivileges=yes", agentPath, "upgrade-local-check")
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C"}
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	err := cmd.Run()
	marker := strings.TrimSpace(out.String())
	if err == nil && marker == "houfeng-upgrade-local-check: ready" {
		return true, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 && marker == "houfeng-upgrade-local-check: failed" {
		return false, nil
	}
	return false, fmt.Errorf("local check indeterminate: %v", err)
}

type boundedOutput struct {
	bytes.Buffer
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	if b.Len()+len(p) > 8192 {
		return 0, errors.New("local authority output too large")
	}
	return b.Buffer.Write(p)
}

// localAuthority runs only the verified installed source as the unprivileged
// Agent. The signed Center permit must match its durable local identity.
func readLocalAuthority(ctx context.Context, expectedDigest string) (au.LocalAuthority, error) {
	var authority au.LocalAuthority
	if digest, err := digestFile(agentPath); err != nil || digest != expectedDigest {
		return authority, errors.New("installed source digest mismatch")
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/systemd-run", "--quiet", "--wait", "--pipe", "--collect", "--service-type=exec", "--uid=houfeng-agent", "--property=EnvironmentFile=/etc/houfeng-agent/agent.env", "--property=NoNewPrivileges=yes", agentPath, "upgrade-local-authority")
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C"}
	var out boundedOutput
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return authority, errors.New("local authority unavailable")
	}
	dec := json.NewDecoder(&out.Buffer)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&authority); err != nil {
		return authority, errors.New("invalid local authority")
	}
	var extra any
	if dec.Decode(&extra) != io.EOF || authority.InstanceID == "" || authority.SessionID == "" || authority.ProducerID == "" {
		return au.LocalAuthority{}, errors.New("invalid local authority")
	}
	if digest, err := digestFile(agentPath); err != nil || digest != expectedDigest {
		return au.LocalAuthority{}, errors.New("installed source digest changed")
	}
	return authority, nil
}

func localAuthority(ctx context.Context, p au.Permit) error {
	a, err := readLocalAuthority(ctx, p.Offer.SourceDigest)
	if err != nil {
		return err
	}
	if a.InstanceID != p.InstanceID || a.SessionID != p.SessionID || a.ProducerID != p.ProducerID {
		return errors.New("permit does not match local authority")
	}
	return nil
}

func validateAuthority(input io.Reader, p au.Permit) error {
	var authority au.LocalAuthority
	dec := json.NewDecoder(input)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&authority); err != nil {
		return errors.New("invalid local authority")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF || authority.InstanceID == "" || authority.SessionID == "" || authority.ProducerID == "" || authority.InstanceID != p.InstanceID || authority.SessionID != p.SessionID || authority.ProducerID != p.ProducerID {
		return errors.New("permit does not match local authority")
	}
	return nil
}

func mainPIDReady(ctx context.Context, expected string) error {
	out, err := systemctl(ctx, "show", "--property=MainPID", "--value", "houfeng-agent.service")
	if err != nil {
		return fmt.Errorf("read MainPID: %w", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || pid <= 0 {
		return errors.New("agent has no MainPID")
	}
	active, err := systemctl(ctx, "is-active", "houfeng-agent.service")
	if err != nil || strings.TrimSpace(string(active)) != "active" {
		return errors.New("agent service is not active")
	}
	f, err := os.Open(fmt.Sprintf("/proc/%d/exe", pid))
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != expected {
		return errors.New("agent MainPID executable digest mismatch")
	}
	out, err = systemctl(ctx, "show", "--property=MainPID", "--value", "houfeng-agent.service")
	if err != nil || strings.TrimSpace(string(out)) != strconv.Itoa(pid) {
		return errors.New("agent MainPID changed during verification")
	}
	return nil
}

func activationClock() (string, uint64, error) {
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return "", 0, err
	}
	var ts unix.Timespec
	if err = unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts); err != nil {
		return "", 0, err
	}
	return strings.TrimSpace(string(boot)), uint64(ts.Sec)*1000000 + uint64(ts.Nsec)/1000, nil
}

// Status 78 is reserved by the Agent for local configuration failures. Only a
// process started after this switch, in the same boot, can trigger rollback.
func hardStartupFailure(ctx context.Context, p *pending, expected string) bool {
	if p == nil || p.BootID == "" || p.StartAfter == 0 {
		return false
	}
	boot, _, err := activationClock()
	if err != nil || boot != p.BootID {
		return false
	}
	out, err := systemctl(ctx, "show", "--property=MainPID", "--property=ExecMainCode", "--property=ExecMainStatus", "--property=ExecMainStartTimestampMonotonic", "houfeng-agent.service")
	if err != nil {
		return false
	}
	fields := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if ok {
			fields[k] = v
		}
	}
	started, err := strconv.ParseUint(fields["ExecMainStartTimestampMonotonic"], 10, 64)
	if err != nil || started < p.StartAfter || fields["MainPID"] != "0" || (fields["ExecMainCode"] != "1" && fields["ExecMainCode"] != "exited") || fields["ExecMainStatus"] != "78" {
		return false
	}
	actual, err := digestFile(agentPath)
	return err == nil && actual == expected
}

func verifyReady(ctx context.Context, expected string, p *pending) (bool, error) {
	checkCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	ok, err := localCheck(checkCtx)
	if err != nil || !ok {
		return ok, err
	}
	for {
		if err = mainPIDReady(checkCtx, expected); err == nil {
			return true, nil
		}
		if hardStartupFailure(checkCtx, p, expected) {
			return false, nil
		}
		select {
		case <-checkCtx.Done():
			return false, fmt.Errorf("agent readiness indeterminate: %w", err)
		case <-time.After(time.Second):
		}
	}
}
