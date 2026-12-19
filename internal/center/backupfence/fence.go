// Package backupfence coordinates a local, temporary cut of Compose writers.
package backupfence

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const RuntimeDir = "/run/houfeng-backup"
const RequiredEnv = "HOUFENG_BACKUP_FENCE_REQUIRED"

var ErrFrozen = errors.New("backup fence is closed")

var anchors = []string{"intent", "effects", "center", "processor"}

// Prepare atomically creates permanent anchors; an established directory is
// validated and is never repaired or replaced.
func Prepare(dir string) error {
	return prepare(dir, nil)
}

func prepare(dir string, recovery *recoveryAnchor) error {
	var renameFlags uint = unix.RENAME_NOREPLACE
	if info, err := os.Lstat(dir); err == nil {
		if establishedErr := validateDirectory(dir); establishedErr != nil {
			// An engine may create the empty short-bind source before the
			// initializer runs. Publish over only that pristine placeholder.
			stat := info.Sys().(*syscall.Stat_t)
			mode := info.Mode().Perm()
			if !info.IsDir() || (mode != 0755 && mode != 0700) || stat.Uid != uint32(os.Geteuid()) || stat.Gid != uint32(os.Getegid()) {
				return establishedErr
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 0 {
				return establishedErr
			}
			renameFlags = 0
		} else {
			if recovery != nil {
				return validateRecoveryDirectory(dir, recovery.Binding, recovery.Device)
			}
			return nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dir), ".backup-fence-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if recovery != nil {
		if err := os.Chown(tmp, 0, 0); err != nil {
			return err
		}
		opened, err := openRecoveryDirectory(tmp, recovery.Binding, recovery.Device)
		if err != nil {
			return err
		}
		opened.Close()
	}
	if err := os.Chmod(tmp, 0755); err != nil {
		return err
	}
	dirInfo, err := os.Stat(tmp)
	if err != nil {
		return err
	}
	dirStat := dirInfo.Sys().(*syscall.Stat_t)
	for _, name := range anchors {
		f, err := os.OpenFile(filepath.Join(tmp, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		info, statErr := f.Stat()
		if statErr == nil {
			if recovery != nil {
				statErr = f.Chown(0, 0)
				if statErr == nil {
					statErr = writeRecoveryAnchor(f, name, dirInfo, recovery.Binding, recovery.Device)
				}
			} else {
				stat := info.Sys().(*syscall.Stat_t)
				_, statErr = fmt.Fprintf(f, "%d %d %d %d\n", dirStat.Dev, dirStat.Ino, stat.Dev, stat.Ino)
			}
		}
		if statErr == nil {
			statErr = f.Chmod(0444)
		}
		if statErr == nil {
			statErr = f.Sync()
		}
		closeErr := f.Close()
		if statErr != nil {
			return statErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	d, err := os.Open(tmp)
	if err != nil {
		return err
	}
	err = d.Sync()
	d.Close()
	if err != nil {
		return err
	}
	if err = unix.Renameat2(unix.AT_FDCWD, tmp, unix.AT_FDCWD, dir, renameFlags); err != nil {
		if _, exists := os.Lstat(dir); exists == nil {
			if recovery != nil {
				return validateRecoveryDirectory(dir, recovery.Binding, recovery.Device)
			}
			return validateDirectory(dir)
		}
		return err
	}
	parent, err := os.Open(filepath.Dir(dir))
	if err != nil {
		return err
	}
	defer parent.Close()
	return parent.Sync()
}

// PrepareDeletionWorker adds the worker identity without replacing any established
// anchor. The existing freeze locks serialize publication with joins and cuts.
func PrepareDeletionWorker(dir string) error {
	if err := validateDirectory(dir); err != nil {
		return err
	}
	f, err := openAnchor(dir, "intent")
	if err != nil {
		return err
	}
	body, err := readAnchorBody(f)
	f.Close()
	if err != nil || bytes.HasPrefix(body, []byte("{")) {
		return errors.New("recovery backup fence does not support deletion worker")
	}
	directory, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	intent, err := openAnchor(dir, "intent")
	if err != nil {
		return err
	}
	defer intent.Close()
	if err := acquire(context.Background(), intent, syscall.LOCK_EX); err != nil {
		return err
	}
	effects, err := openAnchor(dir, "effects")
	if err != nil {
		return err
	}
	defer effects.Close()
	if err := acquire(context.Background(), effects, syscall.LOCK_EX); err != nil {
		return err
	}
	current, err := os.Lstat(dir)
	if err != nil || !os.SameFile(directory, current) {
		return errors.New("backup fence directory replaced")
	}
	for _, held := range []struct {
		name string
		file *os.File
	}{{"intent", intent}, {"effects", effects}} {
		currentAnchor, err := openAnchor(dir, held.name)
		if err != nil {
			return err
		}
		currentInfo, currentErr := currentAnchor.Stat()
		currentAnchor.Close()
		heldInfo, heldErr := held.file.Stat()
		if currentErr != nil || heldErr != nil || !os.SameFile(currentInfo, heldInfo) {
			return errors.New("backup fence anchor replaced")
		}
	}
	if existing, err := openAnchor(dir, "deletion-worker"); err == nil {
		return existing.Close()
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err = os.CreateTemp(dir, ".deletion-worker-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	dirStat := directory.Sys().(*syscall.Stat_t)
	stat := info.Sys().(*syscall.Stat_t)
	if _, err := fmt.Fprintf(f, "%d %d %d %d\n", dirStat.Dev, dirStat.Ino, stat.Dev, stat.Ino); err != nil {
		return err
	}
	if err := f.Chmod(0444); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := unix.Renameat2(unix.AT_FDCWD, f.Name(), unix.AT_FDCWD, filepath.Join(dir, "deletion-worker"), unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func validateDirectory(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0755 {
		return errors.New("invalid backup fence directory")
	}
	var baseline *recoveryAnchor
	legacy := false
	for _, name := range anchors {
		f, err := openAnchor(dir, name)
		if err != nil {
			return err
		}
		body, readErr := readAnchorBody(f)
		f.Close()
		if readErr != nil {
			return readErr
		}
		if !bytes.HasPrefix(body, []byte("{")) {
			legacy = true
			if baseline != nil {
				return errors.New("mixed backup fence anchors")
			}
			continue
		}
		a, err := decodeRecoveryAnchor(body)
		if err != nil || legacy {
			return errors.New("mixed or invalid backup fence anchors")
		}
		if baseline == nil {
			baseline = &a
		} else if a.Binding != baseline.Binding || a.DirectoryDevice != baseline.DirectoryDevice || a.DirectoryInode != baseline.DirectoryInode || a.Device != baseline.Device {
			return errors.New("mixed backup fence anchors")
		}
	}
	return nil
}

func openAnchor(dir, name string) (*os.File, error) {
	dirInfo, err := os.Lstat(dir)
	if err != nil || !dirInfo.IsDir() || dirInfo.Mode().Perm() != 0755 {
		return nil, errors.New("invalid backup fence directory")
	}
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0444 {
		f.Close()
		return nil, fmt.Errorf("invalid backup fence anchor %s", name)
	}
	stat := info.Sys().(*syscall.Stat_t)
	dirStat := dirInfo.Sys().(*syscall.Stat_t)
	var dirDev, dirIno, dev, ino uint64
	if stat.Nlink != 1 {
		f.Close()
		return nil, fmt.Errorf("invalid backup fence anchor %s", name)
	}
	var prefix [1]byte
	if _, err := io.ReadFull(f, prefix[:]); err != nil {
		f.Close()
		return nil, err
	}
	if prefix[0] == '{' {
		body, err := readAnchorBody(f)
		if err != nil {
			f.Close()
			return nil, err
		}
		if _, err := validateRecoveryAnchor(dir, dirInfo, info, name, body); err != nil {
			f.Close()
			return nil, err
		}
	} else {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			f.Close()
			return nil, err
		}
		if _, err = fmt.Fscanf(f, "%d %d %d %d\n", &dirDev, &dirIno, &dev, &ino); err != nil || dirDev != uint64(dirStat.Dev) || dirIno != dirStat.Ino || dev != uint64(stat.Dev) || ino != stat.Ino {
			f.Close()
			return nil, fmt.Errorf("backup fence identity mismatch %s", name)
		}
	}
	return f, nil
}

func lock(f *os.File, op int) error { return syscall.Flock(int(f.Fd()), op) }
func wouldBlock(err error) bool {
	return errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN)
}
func acquire(ctx context.Context, f *os.File, op int) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := lock(f, op|syscall.LOCK_NB)
		if err == nil {
			return nil
		}
		if !wouldBlock(err) {
			return err
		}
		t := time.NewTimer(20 * time.Millisecond)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
	}
}

// Participant remains registered for the lifetime of a writer process.
type Participant struct {
	dir       string
	identity  *os.File
	directory os.FileInfo
	anchors   map[string]os.FileInfo
	bodies    map[string][]byte
	recovery  bool
}

// Join blocks a new process while a cut is in progress. The caller holds the
// returned startup lease across all bootstrap effects, then releases it.
func Join(ctx context.Context, dir, name string) (*Participant, func(), error) {
	if name != "center" && name != "processor" && name != "deletion-worker" {
		return nil, nil, errors.New("invalid backup participant")
	}
	directory, err := os.Lstat(dir)
	if err != nil || !directory.IsDir() || directory.Mode()&os.ModeSymlink != 0 {
		return nil, nil, errors.New("invalid backup fence directory")
	}
	if err := validateDirectory(dir); err != nil {
		return nil, nil, err
	}
	p := &Participant{dir: dir, directory: directory, anchors: make(map[string]os.FileInfo), bodies: make(map[string][]byte)}
	participantAnchors := anchors
	if name == "deletion-worker" {
		participantAnchors = append(append([]string(nil), anchors...), name)
	}
	for _, anchor := range participantAnchors {
		f, err := openAnchor(dir, anchor)
		if err != nil {
			return nil, nil, err
		}
		p.anchors[anchor], err = f.Stat()
		if err == nil {
			p.bodies[anchor], err = readAnchorBody(f)
		}
		f.Close()
		if err != nil {
			return nil, nil, err
		}
		isRecovery := bytes.HasPrefix(p.bodies[anchor], []byte("{"))
		if anchor == "intent" {
			p.recovery = isRecovery
		} else if isRecovery != p.recovery {
			return nil, nil, errors.New("mixed backup fence anchors")
		}
	}
	intent, err := p.open("intent")
	if err != nil {
		return nil, nil, err
	}
	defer intent.Close()
	if err = acquire(ctx, intent, syscall.LOCK_SH); err != nil {
		return nil, nil, err
	}
	defer lock(intent, syscall.LOCK_UN)
	effects, err := p.open("effects")
	if err != nil {
		return nil, nil, err
	}
	if err = acquire(ctx, effects, syscall.LOCK_SH); err != nil {
		effects.Close()
		return nil, nil, err
	}
	identity, err := p.open(name)
	if err != nil {
		effects.Close()
		return nil, nil, err
	}
	if err = lock(identity, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		identity.Close()
		effects.Close()
		return nil, nil, fmt.Errorf("backup participant already running: %w", err)
	}
	p.identity = identity
	return p, func() { effects.Close() }, nil
}

func (p *Participant) Close() error { return p.identity.Close() }
func (p *Participant) open(name string) (*os.File, error) {
	info, err := os.Lstat(p.dir)
	if err != nil || !os.SameFile(p.directory, info) {
		return nil, errors.New("backup fence directory replaced")
	}
	if !p.recovery {
		f, err := openAnchor(p.dir, name)
		if err != nil {
			return nil, err
		}
		info, err = f.Stat()
		if err != nil || !os.SameFile(p.anchors[name], info) {
			f.Close()
			return nil, errors.New("backup fence anchor replaced")
		}
		return f, nil
	}
	f, err := os.OpenFile(filepath.Join(p.dir, name), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	info, err = f.Stat()
	if err != nil || !os.SameFile(p.anchors[name], info) || !info.Mode().IsRegular() || info.Mode().Perm() != 0444 || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		f.Close()
		return nil, errors.New("backup fence anchor replaced")
	}
	body, err := readAnchorBody(f)
	if err != nil || !bytes.Equal(body, p.bodies[name]) {
		f.Close()
		return nil, errors.New("backup fence anchor changed")
	}
	return f, nil
}

// TryEffect holds a shared lease for the entire synchronous effect scope.
func (p *Participant) TryEffect() (func(), error) {
	if p == nil {
		return func() {}, nil
	}
	intent, err := p.open("intent")
	if err != nil {
		return nil, err
	}
	defer intent.Close()
	if err = lock(intent, syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		if wouldBlock(err) {
			return nil, ErrFrozen
		}
		return nil, err
	}
	defer lock(intent, syscall.LOCK_UN)
	effects, err := p.open("effects")
	if err != nil {
		return nil, err
	}
	if err = lock(effects, syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		effects.Close()
		if wouldBlock(err) {
			return nil, ErrFrozen
		}
		return nil, err
	}
	return func() { effects.Close() }, nil
}

// Run restarts the same worker after a cut, canceling and joining it before
// releasing its effect lease. Workers must support cancellation and rerun.
func (p *Participant) Run(ctx context.Context, fn func(context.Context) error) error {
	if p == nil {
		return fn(ctx)
	}
	for {
		intent, err := p.open("intent")
		if err != nil {
			return err
		}
		if err = acquire(ctx, intent, syscall.LOCK_SH); err != nil {
			intent.Close()
			return err
		}
		effects, err := p.open("effects")
		if err != nil {
			intent.Close()
			return err
		}
		if err = acquire(ctx, effects, syscall.LOCK_SH); err != nil {
			intent.Close()
			effects.Close()
			return err
		}
		intent.Close()
		runctx, cancel := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- fn(runctx) }()
		ticker := time.NewTicker(20 * time.Millisecond)
		var result error
		frozen := false
	loop:
		for {
			select {
			case result = <-done:
				break loop
			case <-ctx.Done():
				cancel()
				result = <-done
				break loop
			case <-ticker.C:
				probe, e := p.open("intent")
				if e != nil {
					cancel()
					<-done
					ticker.Stop()
					effects.Close()
					return e
				}
				e = lock(probe, syscall.LOCK_SH|syscall.LOCK_NB)
				probe.Close()
				if wouldBlock(e) {
					frozen = true
					cancel()
					result = <-done
					break loop
				}
				if e != nil {
					cancel()
					<-done
					ticker.Stop()
					effects.Close()
					return e
				}
			}
		}
		ticker.Stop()
		cancel()
		effects.Close()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !frozen {
			return result
		}
	}
}

// WithFreeze holds the exclusive intent and effect locks for the callback.
// Both distinct writer processes must have joined before it begins.
// The callback must honor cancellation; locks remain held until it returns.
// Database backend settlement and management/external writers are coordinated
// separately by the host controller.
func WithFreeze(ctx context.Context, dir string, fn func(context.Context) error) error {
	return withFreeze(ctx, dir, []string{"center", "processor"}, fn)
}

// WithDeletionWorkerFreeze additionally requires the live deletion worker.
func WithDeletionWorkerFreeze(ctx context.Context, dir string, fn func(context.Context) error) error {
	return withFreeze(ctx, dir, []string{"center", "processor", "deletion-worker"}, fn)
}

func withFreeze(ctx context.Context, dir string, participants []string, fn func(context.Context) error) error {
	if ctx == nil || fn == nil {
		return errors.New("invalid backup freeze")
	}
	if err := validateDirectory(dir); err != nil {
		return err
	}
	intent, err := openAnchor(dir, "intent")
	if err != nil {
		return err
	}
	defer intent.Close()
	if err = acquire(ctx, intent, syscall.LOCK_EX); err != nil {
		return err
	}
	effects, err := openAnchor(dir, "effects")
	if err != nil {
		return err
	}
	defer effects.Close()
	if err = acquire(ctx, effects, syscall.LOCK_EX); err != nil {
		return err
	}
	for _, name := range participants {
		f, err := openAnchor(dir, name)
		if err != nil {
			return err
		}
		err = lock(f, syscall.LOCK_SH|syscall.LOCK_NB)
		f.Close()
		if !wouldBlock(err) {
			return fmt.Errorf("backup participant %s is not running", name)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validateDirectory(dir); err != nil {
		return err
	}
	return fn(ctx)
}
