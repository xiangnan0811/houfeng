//go:build linux

// Package upgradebackup protects an official recovery point during an upgrade.
package upgradebackup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"houfeng/internal/center/recordbackup"
	"houfeng/internal/center/recoveryimages"
)

// ErrUnavailable means the latest official backup cannot be proven usable.
var ErrUnavailable = errors.New("no usable official upgrade backup")

var operationPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
var archivePattern = regexp.MustCompile(`^houfeng-[0-9]{8}T[0-9]{6}Z-(daily|manual|identity)-[0-9a-f]{16}\.age$`)
var digestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Evidence is private catalog data captured together with an official archive.
type Evidence struct {
	Identity   recordbackup.ComposeBundleIdentity `json:"identity"`
	ScannerRef string                             `json:"scanner_ref"`
}

type archive struct {
	ID      string    `json:"id"`
	Kind    string    `json:"kind"`
	Created time.Time `json:"created_at"`
	Bytes   int64     `json:"bytes"`
	SHA     string    `json:"sha256"`
}

type catalog struct {
	Archives        []archive
	UpgradeEvidence map[string]Evidence
}

type pin struct {
	Archive  archive  `json:"archive"`
	Evidence Evidence `json:"evidence"`
}

func validWork(work string) bool {
	return filepath.IsAbs(work) && filepath.Clean(work) == work && work != "/"
}

func openRegular(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !st.Mode().IsRegular() {
		f.Close()
		return nil, errors.New("expected regular file")
	}
	return f, nil
}

func readFile(path string, max int64) ([]byte, error) {
	f, err := openRegular(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, errors.New("file too large")
	}
	return b, nil
}

// WithLock serializes pin publication and removal with the backup manager's retirement.
// The callback must not perform archive or image verification while holding the lock.
func WithLock(root string, fn func() error) error {
	st, err := os.Lstat(root)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return errors.New("invalid backup directory")
	}
	fd, err := unix.Open(filepath.Join(root, ".upgrade-pin.lock"), unix.O_CREAT|unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), "upgrade-pin-lock")
	defer f.Close()
	st, err = f.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return errors.New("invalid upgrade pin lock")
	}
	if err := unix.Flock(fd, unix.LOCK_EX); err != nil {
		return err
	}
	defer unix.Flock(fd, unix.LOCK_UN)
	return fn()
}

func pinDir(root string) string      { return filepath.Join(root, "upgrade-pins") }
func pinPath(root, op string) string { return filepath.Join(pinDir(root), op+".json") }

func decodePin(b []byte) (pin, error) {
	var p pin
	if err := json.Unmarshal(b, &p); err != nil {
		return p, err
	}
	if !validPin(p) {
		return p, errors.New("invalid upgrade pin")
	}
	return p, nil
}
func validPin(p pin) bool {
	a := p.Archive
	match := archivePattern.FindStringSubmatch(a.ID)
	return len(match) == 2 && match[1] == a.Kind && !a.Created.IsZero() && a.Bytes > 0 && digestPattern.MatchString(a.SHA) && p.Evidence.Identity.DeploymentID != ""
}

// IsPinned must be called while holding WithLock. Invalid records block retirement.
func IsPinned(root, id string) (bool, error) {
	if err := checkPinDir(root); errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	entries, err := os.ReadDir(pinDir(root))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		name := entry.Name()
		if filepath.Ext(name) != ".json" || !operationPattern.MatchString(name[:len(name)-5]) {
			continue
		}
		b, err := readFile(filepath.Join(pinDir(root), name), 16384)
		if err != nil {
			return false, err
		}
		p, err := decodePin(b)
		if err != nil {
			return false, err
		}
		if p.Archive.ID == id {
			return true, nil
		}
	}
	return false, nil
}

func checkPinDir(root string) error {
	st, err := os.Lstat(pinDir(root))
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return errors.New("invalid upgrade pin directory")
	}
	return nil
}

func syncDir(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func writePin(root, op string, p pin) error {
	dir := pinDir(root)
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if err := checkPinDir(root); err != nil {
		return err
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".pending-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), pinPath(root, op)); err != nil {
		return err
	}
	if err = syncDir(dir); err == nil {
		err = syncDir(root)
	}
	if err != nil {
		if cleanupErr := os.Remove(pinPath(root, op)); cleanupErr != nil && !errors.Is(cleanupErr, os.ErrNotExist) {
			return errors.Join(err, cleanupErr)
		}
		return err
	}
	return nil
}

func unavailable(err error) error {
	if err == nil {
		return ErrUnavailable
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var errno syscall.Errno
	if errors.As(err, &errno) && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ELOOP) && !errors.Is(err, syscall.ENOTDIR) {
		return err
	}
	return fmt.Errorf("%w: %v", ErrUnavailable, err)
}

type contextReader struct {
	context.Context
	io.Reader
}

func (r contextReader) Read(b []byte) (int, error) {
	if err := r.Context.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(b)
}

func verify(ctx context.Context, root string, p pin) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	dir := filepath.Join(root, "export")
	a := p.Archive
	b, err := readFile(filepath.Join(dir, a.ID+".sha256"), 256)
	if err != nil {
		return unavailable(err)
	}
	if string(b) != a.SHA+"  "+a.ID+"\n" {
		return unavailable(errors.New("backup checksum metadata mismatch"))
	}
	f, err := openRegular(filepath.Join(dir, a.ID))
	if err != nil {
		return unavailable(err)
	}
	h := sha256.New()
	n, err := io.Copy(h, contextReader{ctx, f})
	closeErr := f.Close()
	if err != nil {
		return unavailable(err)
	}
	if closeErr != nil {
		return closeErr
	}
	if n != a.Bytes || hex.EncodeToString(h.Sum(nil)) != a.SHA {
		return unavailable(errors.New("backup checksum mismatch"))
	}
	summary := recordbackup.ComposeBundleSummary{Identity: p.Evidence.Identity, ScannerRef: p.Evidence.ScannerRef}
	if err := recoveryimages.CheckReference(dir, a.ID, &summary); err != nil {
		return unavailable(err)
	}
	return ctx.Err()
}

// Pin selects the latest committed official archive and keeps it through rotation.
// Its private catalog evidence is trusted as capture output; no recovery key is needed.
func Pin(ctx context.Context, work, operationID, deploymentID string) (string, error) {
	if !validWork(work) || !operationPattern.MatchString(operationID) || deploymentID == "" {
		return "", errors.New("invalid upgrade pin request")
	}
	root := work + ".backups"
	var p pin
	created := false
	err := WithLock(root, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := checkPinDir(root); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		b, err := readFile(pinPath(root, operationID), 16384)
		if err == nil {
			p, err = decodePin(b)
			if err != nil {
				return err
			}
			if p.Evidence.Identity.DeploymentID != deploymentID {
				return errors.New("upgrade pin belongs to another deployment")
			}
			return nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		b, err = readFile(filepath.Join(root, "schedule.json"), 4<<20)
		if err != nil {
			return unavailable(err)
		}
		var c catalog
		if err = json.Unmarshal(b, &c); err != nil || len(c.Archives) == 0 {
			return unavailable(err)
		}
		// Archives are committed in newest-first order. An unprovable newer
		// archive could belong to this deployment, so it blocks older points.
		for _, a := range c.Archives {
			evidence, ok := c.UpgradeEvidence[a.ID]
			if !ok || evidence.Identity.DeploymentID == "" {
				return ErrUnavailable
			}
			if evidence.Identity.DeploymentID != deploymentID {
				continue
			}
			p = pin{Archive: a, Evidence: evidence}
			if !validPin(p) {
				return ErrUnavailable
			}
			if err := writePin(root, operationID, p); err != nil {
				return err
			}
			created = true
			return nil
		}
		return ErrUnavailable
	})
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", ErrUnavailable
		}
		return "", err
	}
	if err = verify(ctx, root, p); err != nil {
		// An existing pin may belong to an already activated operation. Only
		// a fresh, unverified selection can be released automatically.
		if created {
			if cleanupErr := Release(work, operationID); cleanupErr != nil {
				return "", fmt.Errorf("release failed upgrade pin after verification error %v: %w", err, cleanupErr)
			}
		}
		return "", err
	}
	return p.Archive.ID, nil
}

// Release removes only this operation's pin; the official archive is untouched.
func Release(work, operationID string) error {
	if !validWork(work) || !operationPattern.MatchString(operationID) {
		return errors.New("invalid upgrade pin request")
	}
	root := work + ".backups"
	err := WithLock(root, func() error {
		if err := checkPinDir(root); errors.Is(err, os.ErrNotExist) {
			return nil
		} else if err != nil {
			return err
		}
		path := pinPath(root, operationID)
		st, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !st.Mode().IsRegular() {
			return errors.New("invalid upgrade pin")
		}
		if err = os.Remove(path); err != nil {
			return err
		}
		return syncDir(pinDir(root))
	})
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
