//go:build linux

package recordreadiness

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
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"houfeng/internal/center/attachments"
	"houfeng/internal/center/deletionworker"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/recordplatform"
)

const ordinaryManifest = "/usr/share/houfeng/ordinary-programs.sha256"
const ordinaryLaunchDirectory = "/run/houfeng/records-authority"

var ordinaryPrograms = [...]string{
	"houfeng-center", "houfeng-content-processor", "houfeng-record-deletion-worker",
	"houfeng-record-platform-admin", "houfeng-backup", "houfeng-restore",
}

var errOrdinaryQualification = errors.New("ordinary local qualification unavailable")

// OrdinaryQualification observes the installed package and the already admitted
// local namespace. Construction performs no I/O and cannot prevent startup.
type OrdinaryQualification struct {
	binding deletionworker.Binding
	local   *attachments.LocalBlobStore
	gate    chan struct{}
	image   *ordinaryImage
}

type ordinaryFile struct {
	path string
	stat unix.Stat_t
}

type ordinaryImage struct {
	files    []ordinaryFile
	running  unix.Stat_t
	digests  [][32]byte
	manifest []byte
	paths    ordinaryImagePaths
}

type ordinaryImagePaths struct {
	root, manifest, bin, running string
	uid, gid                     uint32
}

// NewOrdinaryQualification returns nil when ordinary local wiring is absent.
func NewOrdinaryQualification(binding deletionworker.Binding, local *attachments.LocalBlobStore) *OrdinaryQualification {
	if local == nil || binding.LaunchSHA256 == ([32]byte{}) || recordplatform.ValidateDeploymentID(recordplatform.DeploymentID(binding.DeploymentID)) != nil {
		return nil
	}
	return &OrdinaryQualification{binding: binding, local: local, gate: make(chan struct{}, 1)}
}

// Observe checks live admission and physical identity and returns a stable
// identity suitable for binding an unconsumed deletion preview.
func (q *OrdinaryQualification) Observe(ctx context.Context) ([32]byte, error) {
	if q == nil || ctx == nil {
		return [32]byte{}, errOrdinaryQualification
	}
	select {
	case q.gate <- struct{}{}:
		defer func() { <-q.gate }()
	case <-ctx.Done():
		return [32]byte{}, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return [32]byte{}, err
	}
	if err := q.local.CheckIdentity(ctx); err != nil {
		return [32]byte{}, err
	}
	namespace := q.local.Namespace()
	if namespace.SourceRecoveryID != nil {
		return [32]byte{}, errOrdinaryQualification
	}
	boot, err := attachments.LiveLocalBootID()
	if err != nil {
		return [32]byte{}, err
	}
	var admission attachments.ManagedLocalBootAdmission
	var operation string
	if os.Getenv(attachments.ManagedLocalBootEnv) == "true" {
		operation = os.Getenv(attachments.ManagedLocalBootOperationEnv)
		admission, err = attachments.ReadManagedLocalBootRuntime(q.binding.DeploymentID)
		if err != nil {
			return [32]byte{}, err
		}
	}
	processorDigest, err := q.checkPackage()
	if err != nil {
		return [32]byte{}, err
	}
	physical, err := json.Marshal(struct {
		Namespace attachments.LocalNamespace            `json:"namespace"`
		Boot      string                                `json:"boot"`
		Operation string                                `json:"operation"`
		Admission attachments.ManagedLocalBootAdmission `json:"admission"`
	}{namespace, boot, operation, admission})
	if err != nil {
		return [32]byte{}, err
	}
	hash := sha256.New()
	_, _ = hash.Write([]byte("houfeng-ordinary-qualification/v1\x00"))
	_, _ = hash.Write(q.binding.LaunchSHA256[:])
	_, _ = hash.Write(processorDigest[:])
	_, _ = hash.Write(q.image.manifest)
	_, _ = hash.Write(physical)
	var result [32]byte
	copy(result[:], hash.Sum(nil))
	return result, nil
}

// Installed selects the ordinary local application at bootstrap. Transient
// worker or membership outages must not remove status and bound replay routes.
// New issuance always requires a separate live evaluation.
func (q *OrdinaryQualification) Installed() bool {
	if q == nil || q.local == nil || q.local.Namespace().SourceRecoveryID != nil {
		return false
	}
	q.gate <- struct{}{}
	defer func() { <-q.gate }()
	_, err := q.checkPackage()
	return err == nil
}

// checkPackage runs with the qualification gate held.
func (q *OrdinaryQualification) checkPackage() ([32]byte, error) {
	image := q.image
	if image == nil || !image.unchanged() {
		// Repairs of the same build can recover without restarting Center.
		// Never adopt a different package under a running launch.
		var err error
		image, err = measureOrdinaryImage()
		if err != nil {
			return [32]byte{}, err
		}
		if q.image != nil && !bytes.Equal(image.manifest, q.image.manifest) {
			return [32]byte{}, errOrdinaryQualification
		}
	}
	center, centerDigest, err := recordbirth.ReadPublishedLaunchBinding(filepath.Join(ordinaryLaunchDirectory, "birth-launch.json"), "center")
	if err != nil || centerDigest != q.binding.LaunchSHA256 || center.DeploymentID != q.binding.DeploymentID || center.SourceGeneration != 0 || center.BirthInstalled || center.BinaryDigest != image.digests[0] {
		return [32]byte{}, errOrdinaryQualification
	}
	processor, processorDigest, err := recordbirth.ReadPublishedLaunchBinding(filepath.Join(ordinaryLaunchDirectory, "birth-launch-processor.json"), "content-processor")
	if err != nil || processor.BinaryDigest != image.digests[1] {
		return [32]byte{}, errOrdinaryQualification
	}
	pair := processor
	pair.ProcessKind, pair.BinaryDigest = center.ProcessKind, center.BinaryDigest
	if pair != center {
		return [32]byte{}, errOrdinaryQualification
	}
	if !image.unchanged() {
		return [32]byte{}, errOrdinaryQualification
	}
	q.image = image
	return processorDigest, nil
}

// protectedOrdinaryFile opens a fixed path without following symlinks and
// requires root-owned, non-writable ancestors and exact file metadata.
func protectedOrdinaryFile(paths ordinaryImagePaths, path string, mode uint32) (ordinaryFile, error) {
	relative, err := filepath.Rel(paths.root, path)
	if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, "../") || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return ordinaryFile{}, errOrdinaryQualification
	}
	parts := strings.Split(relative, "/")
	dir, err := unix.Open(paths.root, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return ordinaryFile{}, errOrdinaryQualification
	}
	defer func() { _ = unix.Close(dir) }()
	for _, part := range append([]string{""}, parts[:len(parts)-1]...) {
		if part != "" {
			next, err := unix.Openat(dir, part, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
			if err != nil {
				return ordinaryFile{}, errOrdinaryQualification
			}
			_ = unix.Close(dir)
			dir = next
		}
		var st unix.Stat_t
		if unix.Fstat(dir, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Uid != paths.uid || st.Mode&0022 != 0 || st.Nlink == 0 {
			return ordinaryFile{}, errOrdinaryQualification
		}
	}
	fd, err := unix.Openat(dir, parts[len(parts)-1], unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return ordinaryFile{}, errOrdinaryQualification
	}
	defer unix.Close(fd)
	var st, named unix.Stat_t
	if unix.Fstat(fd, &st) != nil || unix.Fstatat(dir, parts[len(parts)-1], &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !sameOrdinaryFile(st, named) || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&07777 != mode || st.Uid != paths.uid || st.Gid != paths.gid || st.Nlink != 1 || st.Size <= 0 {
		return ordinaryFile{}, errOrdinaryQualification
	}
	return ordinaryFile{path: path, stat: st}, nil
}

func sameOrdinaryFile(a, b unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Mode == b.Mode && a.Uid == b.Uid && a.Gid == b.Gid && a.Nlink == b.Nlink && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}

func (image *ordinaryImage) unchanged() bool {
	for i, file := range image.files {
		mode := uint32(0755)
		if i == 0 {
			mode = 0444
		}
		current, err := protectedOrdinaryFile(image.paths, file.path, mode)
		if err != nil || !sameOrdinaryFile(file.stat, current.stat) {
			return false
		}
	}
	var running unix.Stat_t
	return unix.Stat(image.paths.running, &running) == nil && sameOrdinaryFile(image.running, running)
}

func measureOrdinaryImage() (*ordinaryImage, error) {
	return measureOrdinaryImageAt(ordinaryImagePaths{root: "/", manifest: ordinaryManifest, bin: "/usr/local/bin", running: "/proc/self/exe"})
}

func measureOrdinaryImageAt(paths ordinaryImagePaths) (*ordinaryImage, error) {
	manifest, err := protectedOrdinaryFile(paths, paths.manifest, 0444)
	if err != nil || manifest.stat.Size > 4096 {
		return nil, errOrdinaryQualification
	}
	file, err := os.Open(paths.manifest)
	if err != nil {
		return nil, errOrdinaryQualification
	}
	data, readErr := io.ReadAll(io.LimitReader(file, 4097))
	closeErr := file.Close()
	if readErr != nil || closeErr != nil || int64(len(data)) != manifest.stat.Size {
		return nil, errOrdinaryQualification
	}
	lines := strings.Split(string(data), "\n")
	if len(lines) != len(ordinaryPrograms)+1 || lines[len(lines)-1] != "" {
		return nil, errOrdinaryQualification
	}
	image := &ordinaryImage{files: []ordinaryFile{manifest}, manifest: data, digests: make([][32]byte, len(ordinaryPrograms)), paths: paths}
	for i, name := range ordinaryPrograms {
		line := lines[i]
		if len(line) != 66+len(name) || line[64:] != "  "+name || strings.ToLower(line[:64]) != line[:64] {
			return nil, errOrdinaryQualification
		}
		if _, err := hex.Decode(image.digests[i][:], []byte(line[:64])); err != nil || image.digests[i] == ([32]byte{}) {
			return nil, errOrdinaryQualification
		}
		path := filepath.Join(paths.bin, name)
		entry, err := protectedOrdinaryFile(paths, path, 0755)
		if err != nil {
			return nil, errOrdinaryQualification
		}
		digest, err := recordbirth.DigestExecutable(path)
		if err != nil || digest != image.digests[i] {
			return nil, fmt.Errorf("%w: program digest", errOrdinaryQualification)
		}
		image.files = append(image.files, entry)
	}
	if unix.Stat(paths.running, &image.running) != nil || image.running.Mode&unix.S_IFMT != unix.S_IFREG {
		return nil, errOrdinaryQualification
	}
	running, err := recordbirth.DigestExecutable(paths.running)
	if err != nil || running != image.digests[0] || !image.unchanged() {
		return nil, errOrdinaryQualification
	}
	return image, nil
}
