//go:build linux

package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

var errSourceRecoveryActivationGuard = errors.New("source recovery activation guard rejected or uncertain")

type sourceRecoveryGuardRequest struct {
	ControlPath string `json:"control_path"`
}

type sourceRecoveryGuardReady struct {
	Ready bool `json:"ready"`
}

// WithSourceRecoveryActivationGuard runs the callback while the existing source
// guard is held exclusively by the unprivileged publisher participant. The
// callback must use its supplied context for all guarded work.
func WithSourceRecoveryActivationGuard(ctx context.Context, controlPath string, run func(context.Context) error) error {
	if ctx == nil || ctx.Err() != nil || run == nil || !filepath.IsAbs(controlPath) || filepath.Clean(controlPath) != controlPath || ordinaryControllerExecutablePreflight() != nil {
		return errSourceRecoveryActivationGuard
	}
	cmd := exec.CommandContext(ctx, "/proc/self/exe", "__source-recovery-guard")
	cmd.Env = []string{}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 10002, Gid: 10001, Groups: []uint32{}}, Pdeathsig: syscall.SIGKILL}
	cmd.WaitDelay = 3 * time.Second
	input, err := cmd.StdinPipe()
	if err != nil {
		return errSourceRecoveryActivationGuard
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		_ = input.Close()
		return errSourceRecoveryActivationGuard
	}
	if cmd.Start() != nil {
		_ = input.Close()
		_ = output.Close()
		return errSourceRecoveryActivationGuard
	}
	abort := func() {
		_ = input.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = output.Close()
	}
	if json.NewEncoder(input).Encode(sourceRecoveryGuardRequest{ControlPath: controlPath}) != nil {
		abort()
		return errSourceRecoveryActivationGuard
	}
	decoder := json.NewDecoder(io.LimitReader(output, 4096))
	decoder.DisallowUnknownFields()
	var ready sourceRecoveryGuardReady
	if decoder.Decode(&ready) != nil || !ready.Ready {
		abort()
		return errSourceRecoveryActivationGuard
	}
	guardCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		var extra json.RawMessage
		readErr := decoder.Decode(&extra)
		if !errors.Is(readErr, io.EOF) {
			_ = cmd.Process.Kill()
		}
		waitErr := cmd.Wait()
		_ = output.Close()
		cancel()
		if !errors.Is(readErr, io.EOF) || waitErr != nil {
			done <- errSourceRecoveryActivationGuard
			return
		}
		done <- nil
	}()
	joined := false
	defer func() {
		if !joined {
			_ = input.Close()
			_ = cmd.Process.Kill()
			<-done
		}
	}()
	runErr := run(guardCtx)
	guardErr := guardCtx.Err()
	closeErr := input.Close()
	participantErr := <-done
	joined = true
	if guardErr != nil || closeErr != nil || participantErr != nil || ctx.Err() != nil {
		return errSourceRecoveryActivationGuard
	}
	return runErr
}

// RunSourceRecoveryActivationGuard is the private UID-10002 endpoint. It
// accepts no environment or Docker access, validates the protected source
// configuration, and holds its physical exclusive guard until controller EOF.
func RunSourceRecoveryActivationGuard(ctx context.Context, in io.Reader, out io.Writer) error {
	if ctx == nil || ctx.Err() != nil || len(os.Environ()) != 0 || !sourceBackupTrustedParent(in, out) {
		return errSourceRecoveryActivationGuard
	}
	decoder := json.NewDecoder(io.LimitReader(in, 65536))
	var raw json.RawMessage
	var request sourceRecoveryGuardRequest
	if decoder.Decode(&raw) != nil || fenceDecode(raw, &request) != nil || !filepath.IsAbs(request.ControlPath) || filepath.Clean(request.ControlPath) != request.ControlPath {
		return errSourceRecoveryActivationGuard
	}
	config, err := LoadSourceMaintenanceConfig(request.ControlPath)
	if err != nil {
		return errSourceRecoveryActivationGuard
	}
	err = withMaintenanceGuardFD(ctx, config.GuardDirectory, config.GuardIdentity, true, func(guardFD int) error {
		current, err := LoadSourceMaintenanceConfig(request.ControlPath)
		if err != nil || current != config || ctx.Err() != nil {
			return errSourceRecoveryActivationGuard
		}
		if json.NewEncoder(out).Encode(sourceRecoveryGuardReady{Ready: true}) != nil {
			return errSourceRecoveryActivationGuard
		}
		// Read until actual controller EOF. More than whitespace means the
		// private protocol was violated; a size limit cannot masquerade as EOF.
		tail, err := io.ReadAll(io.LimitReader(io.MultiReader(decoder.Buffered(), in), 1025))
		if err != nil || len(tail) > 1024 || len(bytes.TrimSpace(tail)) != 0 || ctx.Err() != nil {
			return errSourceRecoveryActivationGuard
		}
		current, err = LoadSourceMaintenanceConfig(request.ControlPath)
		if err != nil || current != config {
			return errSourceRecoveryActivationGuard
		}
		path, directoryFD, err := openMaintenanceGuardDirectory(config.GuardDirectory, false)
		if err != nil {
			return errSourceRecoveryActivationGuard
		}
		defer unix.Close(directoryFD)
		if validateMaintenanceGuardPath(path, directoryFD, guardFD, config.GuardIdentity) != nil || ctx.Err() != nil {
			return errSourceRecoveryActivationGuard
		}
		return nil
	})
	if err != nil {
		return errSourceRecoveryActivationGuard
	}
	return nil
}
