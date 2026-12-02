//go:build linux

package upgradehost

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

const (
	updaterBinary      = "/usr/local/bin/houfeng-agent-updater"
	decommissionBinary = "/usr/local/bin/houfeng-agent-updater-decommission"
)

var archiveIDPattern = regexp.MustCompile(`^[a-f0-9]{16}$`)

var managedArchivePaths = []string{
	configDir,
	stateDir,
	"/var/lib/houfeng-agent-retrofit",
	"/etc/systemd/system/houfeng-agent.service.d/online-upgrade.conf",
	"/etc/systemd/system/houfeng-agent-updater.service",
	"/etc/systemd/system/houfeng-agent-updater-recover.service",
}

type decommissionRecord struct {
	FormatVersion int    `json:"format_version"`
	ArchiveID     string `json:"archive_id"`
}

func ownedEntry(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uint32(os.Geteuid()) || info.Mode()&os.ModeSymlink != 0 || (!info.IsDir() && !info.Mode().IsRegular()) || info.Mode().Perm()&0022 != 0 {
		return nil, fmt.Errorf("untrusted managed path %s", path)
	}
	return info, nil
}

func trustedPathParents(path string) error {
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		info, err := ownedEntry(dir)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("not a directory: %s", dir)
		}
		if dir == "/" {
			return nil
		}
	}
}

// archivePath is idempotent across a crash immediately before or after rename.
func archivePath(path, id string, required bool) error {
	dest := path + ".archived-" + id
	_, srcErr := ownedEntry(path)
	_, dstErr := ownedEntry(dest)
	if srcErr != nil && !errors.Is(srcErr, os.ErrNotExist) {
		return srcErr
	}
	if dstErr != nil && !errors.Is(dstErr, os.ErrNotExist) {
		return dstErr
	}
	if srcErr == nil && dstErr == nil {
		return fmt.Errorf("both managed path and archive exist: %s", path)
	}
	if srcErr != nil {
		if dstErr != nil && required {
			return fmt.Errorf("missing managed path and archive: %s", path)
		}
		if dstErr == nil {
			return syncDir(filepath.Dir(path))
		}
		return nil
	}
	if err := os.Rename(path, dest); err != nil {
		return err
	}
	return syncDir(filepath.Dir(path))
}

func makeRecoveryLink() error {
	src, err := ownedEntry(updaterBinary)
	if err != nil {
		return err
	}
	if !src.Mode().IsRegular() {
		return errors.New("invalid updater executable")
	}
	if err = os.Link(updaterBinary, decommissionBinary); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		dst, e := ownedEntry(decommissionBinary)
		if e != nil {
			return e
		}
		if !os.SameFile(src, dst) {
			return errors.New("untrusted decommission recovery executable")
		}
	}
	return syncDir(filepath.Dir(decommissionBinary))
}

func readDecommissionRecord() (decommissionRecord, error) {
	var record decommissionRecord
	b, err := readTrusted(decommissionMarker, 4096)
	if err != nil {
		return record, err
	}
	if err = json.Unmarshal(b, &record); err != nil {
		return record, err
	}
	if record.FormatVersion != 1 || !archiveIDPattern.MatchString(record.ArchiveID) {
		return record, errors.New("invalid decommission marker")
	}
	return record, nil
}

// A crash after the marker was archived may leave only the recovery hardlink.
// Remove it only after confirming all managed paths are gone and an archived
// marker proves the cutover reached its final step.
func finishCompletedDecommission() (string, error) {
	for _, path := range append(append([]string{}, managedArchivePaths...), updaterBinary) {
		if _, err := os.Lstat(path); err == nil {
			return "", errors.New("managed updater paths remain")
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	matches, err := filepath.Glob(decommissionMarker + ".archived-*")
	if err != nil {
		return "", err
	}
	for _, path := range matches {
		b, e := readTrusted(path, 4096)
		if e != nil {
			continue
		}
		var r decommissionRecord
		if json.Unmarshal(b, &r) != nil || r.FormatVersion != 1 || !archiveIDPattern.MatchString(r.ArchiveID) || path != decommissionMarker+".archived-"+r.ArchiveID {
			continue
		}
		if _, e = ownedEntry(decommissionBinary); e != nil && !errors.Is(e, os.ErrNotExist) {
			return "", e
		}
		if e = os.Remove(decommissionBinary); e != nil && !errors.Is(e, os.ErrNotExist) {
			return "", e
		}
		if e = syncDir(filepath.Dir(decommissionBinary)); e != nil {
			return "", e
		}
		return r.ArchiveID, nil
	}
	return "", errors.New("no completed decommission archive found")
}

// Decommission retires the updater identity without deleting its durable state.
// The service must already be stopped. A persistent marker and recovery hardlink
// make every archival step restartable, including after the executable is moved.
func Decommission() (string, error) {
	if err := requireRoot(); err != nil {
		return "", err
	}
	if err := trustedParents(); err != nil {
		return "", err
	}
	lock, err := lockState()
	if err != nil {
		return "", err
	}
	defer lock.Close()
	record, err := readDecommissionRecord()
	if errors.Is(err, os.ErrNotExist) {
		_, s, e := load()
		if e != nil {
			if errors.Is(e, os.ErrNotExist) {
				return finishCompletedDecommission()
			}
			return "", e
		}
		if s.Pending != nil {
			return "", errors.New("cannot decommission an interrupted or in-flight attempt")
		}
		actual, e := digestFile(agentPath)
		if e != nil {
			return "", e
		}
		if actual != s.Installed.SHA256 {
			return "", errors.New("installed agent differs from durable state")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		status, e := systemctl(ctx, "show", "--property=ActiveState", "--value", "houfeng-agent-updater.service")
		cancel()
		if e != nil || (strings.TrimSpace(string(status)) != "inactive" && strings.TrimSpace(string(status)) != "failed") {
			return "", errors.New("stop houfeng-agent-updater.service before decommission")
		}
		for _, path := range append(append([]string{}, managedArchivePaths...), updaterBinary) {
			if _, e = os.Lstat(path); e == nil {
				if e = trustedPathParents(path); e != nil {
					return "", e
				}
				if _, e = ownedEntry(path); e != nil {
					return "", e
				}
			} else if !errors.Is(e, os.ErrNotExist) {
				return "", e
			}
		}
		for _, path := range []string{configDir, stateDir, "/var/lib/houfeng-agent-retrofit"} {
			if info, e := os.Lstat(path); e == nil {
				if !info.IsDir() {
					return "", fmt.Errorf("invalid state directory: %s", path)
				}
				if e = os.Chmod(path, 0700); e != nil {
					return "", e
				}
				if e = syncDir(path); e != nil {
					return "", e
				}
			} else if !errors.Is(e, os.ErrNotExist) {
				return "", e
			}
		}
		ctx, cancel = context.WithTimeout(context.Background(), 30*time.Second)
		_, e = systemctl(ctx, "disable", "houfeng-agent-updater.service")
		cancel()
		if e != nil {
			return "", fmt.Errorf("disable updater service: %w", e)
		}
		if e = makeRecoveryLink(); e != nil {
			return "", e
		}
		var id [8]byte
		if _, e = rand.Read(id[:]); e != nil {
			return "", e
		}
		record = decommissionRecord{FormatVersion: 1, ArchiveID: hex.EncodeToString(id[:])}
		if e = writeJSON(decommissionMarker, record); e != nil {
			return "", fmt.Errorf("persist decommission marker: %w", e)
		}
	} else if err != nil {
		return "", err
	}
	for i, path := range managedArchivePaths {
		if _, e := os.Lstat(path); e == nil {
			if e = trustedPathParents(path); e != nil {
				return "", e
			}
		} else if !errors.Is(e, os.ErrNotExist) {
			return "", e
		} else if _, e = os.Lstat(path + ".archived-" + record.ArchiveID); e == nil {
			if e = trustedPathParents(path); e != nil {
				return "", e
			}
		} else if !errors.Is(e, os.ErrNotExist) {
			return "", e
		}
		if e := archivePath(path, record.ArchiveID, i < 2); e != nil {
			return "", e
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	_, err = systemctl(ctx, "daemon-reload")
	cancel()
	if err != nil {
		return "", fmt.Errorf("reload systemd: %w", err)
	}
	if err = trustedPathParents(updaterBinary); err != nil {
		return "", err
	}
	if err = archivePath(updaterBinary, record.ArchiveID, true); err != nil {
		return "", err
	}
	if err = archivePath(decommissionMarker, record.ArchiveID, true); err != nil {
		return "", err
	}
	if err = os.Remove(decommissionBinary); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err = syncDir(filepath.Dir(decommissionBinary)); err != nil {
		return "", err
	}
	return record.ArchiveID, nil
}
