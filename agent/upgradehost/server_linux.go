//go:build linux

package upgradehost

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/user"
	"strconv"
	"strings"
	"syscall"
	"time"

	au "houfeng/internal/contracts/agentupgrade"
)

func lockState() (*os.File, error) {
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || st.Uid != 0 || info.Mode().Perm()&0022 != 0 {
		f.Close()
		return nil, errors.New("untrusted lock file")
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("updater already active: %w", err)
	}
	return f, nil
}

// Recover validates durable state before the Agent is started. It does not wait
// for the Agent; Serve resumes any interrupted attempt after systemd proceeds.
func Recover() error {
	if err := requireArch(); err != nil {
		return err
	}
	if err := validateStorageDirs(); err != nil {
		return err
	}
	lock, err := lockState()
	if err != nil {
		return err
	}
	defer lock.Close()
	_, s, err := load()
	if err != nil {
		return err
	}
	actual, err := digestFile(agentPath)
	if err != nil {
		return err
	}
	if s.Pending == nil && actual != s.Installed.SHA256 {
		return errors.New("installed agent differs from durable state")
	}
	if s.Pending != nil {
		action := recoveryAction(*s.Pending, actual)
		if action == "blocked" {
			return errors.New("interrupted upgrade has inconsistent phase or binary")
		}
		if action == "rollback" && actual != s.Pending.Before.SHA256 {
			if err = copyBinary(imagePath(s.Pending.Before.SHA256), agentPath, s.Pending.Before.SHA256); err != nil {
				return fmt.Errorf("restore pending rollback: %w", err)
			}
		}
	}
	return nil
}

// Serve accepts only the configured nonprivileged Agent's Unix peer UID.
func Serve(ctx context.Context) error {
	if err := requireArch(); err != nil {
		return err
	}
	if err := validateStorageDirs(); err != nil {
		return err
	}
	lock, err := lockState()
	if err != nil {
		return err
	}
	defer lock.Close()
	c, s, err := load()
	if err != nil {
		return err
	}
	account, err := user.Lookup("houfeng-agent")
	if err != nil {
		return err
	}
	uid, err := strconv.Atoi(account.Uid)
	if err != nil || uid <= 0 {
		return errors.New("invalid agent UID")
	}
	group, err := user.LookupGroup("houfeng-agent")
	if err != nil {
		return err
	}
	gid, err := strconv.Atoi(group.Gid)
	if err != nil || gid <= 0 {
		return errors.New("invalid agent group")
	}
	if err = ensureRootDir(runDir, 0750); err != nil {
		return err
	}
	if err = os.Chown(runDir, 0, gid); err != nil {
		return err
	}
	if err = os.Chmod(runDir, 0750); err != nil {
		return err
	}
	if info, e := os.Lstat(socketPath); e == nil {
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok || st.Uid != 0 || info.Mode()&os.ModeSocket == 0 {
			return errors.New("untrusted existing control socket")
		}
		if err = os.Remove(socketPath); err != nil {
			return err
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socketPath, Net: "unix"})
	if err != nil {
		return err
	}
	defer listener.Close()
	defer os.Remove(socketPath)
	if err = os.Chown(socketPath, 0, gid); err != nil {
		return err
	}
	if err = os.Chmod(socketPath, 0660); err != nil {
		return err
	}
	h := newHost(c, s)
	h.resume()
	go h.runSetup(ctx)
	go func() { <-ctx.Done(); listener.Close() }()
	sem := make(chan struct{}, 32)
	for {
		conn, err := listener.AcceptUnix()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		select {
		case sem <- struct{}{}:
			go func() { defer func() { <-sem }(); handleConnection(conn, uid, h) }()
		default:
			conn.Close()
		}
	}
}

func handleConnection(conn *net.UnixConn, uid int, h *host) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(4 * time.Second))
	raw, err := conn.SyscallConn()
	if err != nil {
		return
	}
	var cred *syscall.Ucred
	var credErr error
	if err = raw.Control(func(fd uintptr) {
		cred, credErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil || credErr != nil || cred == nil || int(cred.Uid) != uid {
		return
	}
	reader := bufio.NewReader(io.LimitReader(conn, au.MaxHostMessage+1))
	line, err := reader.ReadString('\n')
	if err != nil || len(line) > au.MaxHostMessage {
		return
	}
	var req au.HostRequest
	dec := json.NewDecoder(strings.NewReader(line))
	dec.DisallowUnknownFields()
	if err = dec.Decode(&req); err != nil || req.Challenge == "" || len(req.Challenge) > 1024 {
		return
	}
	var trailing any
	if err = dec.Decode(&trailing); err != io.EOF {
		return
	}
	response := h.response(req)
	_ = json.NewEncoder(conn).Encode(response)
}
