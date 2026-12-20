package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"filippo.io/age"
	"golang.org/x/sys/unix"
	"houfeng/internal/center/composerecovery"
)

const backupUnit = `[Unit]
Description=Houfeng local backup manager (%f)
Requires=docker.service
After=docker.service houfeng-local-boot@%i.service
RequiresMountsFor=%f %f.backups

[Service]
Type=simple
ExecStart=%f.backups/houfeng-backup manage --project-directory %f
Restart=on-failure
RestartSec=30
UMask=0077
TimeoutStopSec=5min

[Install]
WantedBy=multi-user.target
`

func trustedDir(path string, private bool) error {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || resolved != path || !filepath.IsAbs(path) || path == "/" {
		return errors.New("expected canonical absolute backup path")
	}
	for dir := path; dir != "/"; dir = filepath.Dir(dir) {
		st, err := os.Lstat(dir)
		if err != nil || !st.IsDir() || st.Sys().(*syscall.Stat_t).Uid != 0 || st.Mode().Perm()&0022 != 0 || (private && dir == path && st.Mode().Perm() != 0700) {
			return fmt.Errorf("insecure backup directory %s", dir)
		}
	}
	return nil
}
func manage(ctx context.Context, action string, args []string) error {
	flags := flag.NewFlagSet(action, flag.ContinueOnError)
	m := &manager{wake: make(chan struct{}, 1)}
	flags.StringVar(&m.project, "project-directory", "", "absolute ordinary Compose directory")
	if action == "install" {
		flags.StringVar(&m.recipient, "recipient", "", "public recovery age recipient")
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || os.Geteuid() != 0 || os.Getuid() != 0 {
		return errors.New("expected host root and named options only")
	}
	if err := trustedDir(filepath.Join(m.project, "maintenance/backup"), false); err != nil {
		return err
	}
	if filepath.Clean(m.project) != m.project || !filepath.IsAbs(m.project) || m.project == "/" {
		return errors.New("invalid project directory")
	}
	m.root = m.project + ".backups"
	m.export = filepath.Join(m.root, "export")
	key := filepath.Join(m.root, "recipient")
	if action == "install" {
		if _, err := age.ParseX25519Recipient(m.recipient); err != nil {
			return errors.New("expected public age recipient")
		}
		if _, err := composerecovery.BackupPlan(ctx, composerecovery.Options{ProjectDir: m.project, AllowMissingAgentState: true, FreezeTimeout: 20 * time.Second}); err != nil {
			return err
		}
		for _, dir := range []string{m.root, m.export} {
			if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
				return err
			}
			if err := trustedDir(dir, true); err != nil {
				return err
			}
		}
		if b, err := os.ReadFile(key); err == nil {
			if strings.TrimSpace(string(b)) != m.recipient {
				return errors.New("refusing to replace a different recovery recipient")
			}
		} else if !os.IsNotExist(err) {
			return err
		} else if err = atomicFile(key, []byte(m.recipient+"\n")); err != nil {
			return err
		}
		return m.install(ctx)
	}
	for _, dir := range []string{m.root, m.export} {
		if err := trustedDir(dir, true); err != nil {
			return err
		}
	}
	data, err := os.ReadFile(key)
	if err != nil {
		return err
	}
	m.recipient = strings.TrimSpace(string(data))
	if _, err = age.ParseX25519Recipient(m.recipient); err != nil {
		return errors.New("invalid recovery recipient")
	}
	lock, err := os.Open(m.root)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return errors.New("backup manager already running")
	}
	if err = m.load(); err != nil {
		return err
	}
	if err = m.markEnabled(m.state.Policy.Enabled); err != nil {
		return err
	}
	return m.serve(ctx)
}

// This presence-only marker remains visible through the existing read-only
// mount even when the controller fails to come back after a host reboot.
func (m *manager) markEnabled(enabled bool) error {
	path := filepath.Join(m.project, "maintenance/backup/automatic.enabled")
	if enabled {
		if _, err := os.Lstat(path); err == nil {
			return nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return atomicFile(path, nil)
	}
	if err := os.Remove(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return syncFolder(filepath.Dir(path))
}

func (m *manager) install(ctx context.Context) error {
	instance, err := exec.CommandContext(ctx, "/usr/bin/systemd-escape", "--path", "--template=houfeng-backup@.service", m.project).Output()
	if err != nil {
		return err
	}
	name := strings.TrimSpace(string(instance))
	source, err := os.Open("/proc/self/exe")
	if err != nil {
		return err
	}
	defer source.Close()
	dst, err := os.CreateTemp(m.root, ".controller-")
	if err != nil {
		return err
	}
	defer os.Remove(dst.Name())
	if _, err = io.Copy(dst, source); err == nil {
		err = dst.Chmod(0700)
	}
	if err == nil {
		err = dst.Sync()
	}
	if e := dst.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err = os.Rename(dst.Name(), filepath.Join(m.root, "houfeng-backup")); err != nil {
		return err
	}
	if err = syncFolder(m.root); err != nil {
		return err
	}
	const unit = "/etc/systemd/system/houfeng-backup@.service"
	if data, e := os.ReadFile(unit); e == nil && string(data) != backupUnit {
		return errors.New("different backup unit already installed")
	} else if os.IsNotExist(e) {
		if err = atomicFile(unit, []byte(backupUnit)); err != nil {
			return err
		}
		if err = os.Chmod(unit, 0644); err != nil {
			return err
		}
	} else if e != nil {
		return e
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", name}, {"restart", name}} {
		if err = exec.CommandContext(ctx, "/usr/bin/systemctl", args...).Run(); err != nil {
			return fmt.Errorf("systemctl %s: %w", args[0], err)
		}
	}
	fmt.Fprintln(os.Stdout, m.export)
	return nil
}
