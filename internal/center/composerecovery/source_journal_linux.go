//go:build linux

package composerecovery

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
	"houfeng/internal/center/recordbackup"
)

var errSourceCaptureJournal = errors.New("source capture journal is invalid or conflicts with the operation")

// The immutable intent is durable before the source fence takes any effect.
// Secrets are represented by digests; the protected source request remains the
// authority for maintenance and bootstrap inputs.
type sourceCaptureIntent struct {
	Version            int    `json:"version"`
	CaptureID          string `json:"capture_id"`
	RequestSHA256      string `json:"request_sha256"`
	Archive            string `json:"archive"`
	RecipientSHA256    string `json:"recipient_sha256"`
	AgentStateDir      string `json:"agent_state_directory"`
	AllowMissingAgents bool   `json:"allow_missing_agent_state"`
	FreezeTimeoutNanos int64  `json:"freeze_timeout_nanos"`
}

type sourceCaptureBaseline struct {
	Version       int                                `json:"version"`
	CaptureID     string                             `json:"capture_id"`
	RequestSHA256 string                             `json:"request_sha256"`
	Identity      recordbackup.ComposeBundleIdentity `json:"identity"`
	ConfigDigests [4][32]byte                        `json:"config_digests"`
	SessionSHA256 string                             `json:"session_sha256"`
}

type sourceCaptureStageRecord struct {
	Version       int                               `json:"version"`
	CaptureID     string                            `json:"capture_id"`
	RequestSHA256 string                            `json:"request_sha256"`
	Archive       string                            `json:"archive"`
	Stage         string                            `json:"stage"`
	StageSHA256   string                            `json:"stage_sha256"`
	Inventory     string                            `json:"inventory_sha256"`
	Coverage      recordbackup.ComposeAgentCoverage `json:"agent_coverage"`
}

// The seal record is synced before publication, and names the already synced
// temporary ciphertext so a lost publication response can be resumed exactly.
type sourceCaptureSeal struct {
	Version          int                                     `json:"version"`
	CaptureID        string                                  `json:"capture_id"`
	RequestSHA256    string                                  `json:"request_sha256"`
	Archive          string                                  `json:"archive"`
	Pending          string                                  `json:"pending"`
	Summary          recordbackup.ComposeSourceBundleSummary `json:"summary"`
	ManifestSHA256   string                                  `json:"manifest_sha256"`
	CiphertextSHA256 string                                  `json:"ciphertext_sha256"`
}

type sourceCaptureJournal struct {
	dir       *os.File
	directory string
	device    uint64
	inode     uint64
}

// The root-private request parent already exists as part of the protected
// request. The journal is never placed in the captured deployment tree.
func openSourceCaptureJournal(requestPath, projectDir string) (*sourceCaptureJournal, error) {
	directory := filepath.Dir(requestPath)
	if !sourceCapturePath(requestPath) || !sourceCapturePath(projectDir) {
		return nil, errSourceCaptureJournal
	}
	rel, err := filepath.Rel(projectDir, directory)
	if err != nil || rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))) {
		return nil, errSourceCaptureJournal
	}
	fd, err := unix.Openat2(unix.AT_FDCWD, directory, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return nil, errSourceCaptureJournal
	}
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Uid != 0 || st.Mode&07777 != 0700 || st.Nlink == 0 {
		unix.Close(fd)
		return nil, errSourceCaptureJournal
	}
	return &sourceCaptureJournal{dir: os.NewFile(uintptr(fd), "source capture journal"), directory: directory, device: uint64(st.Dev), inode: st.Ino}, nil
}

func (j *sourceCaptureJournal) close() error { return j.dir.Close() }

func (j *sourceCaptureJournal) checkDirectory() error {
	fd, err := unix.Openat2(unix.AT_FDCWD, j.directory, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return errSourceCaptureJournal
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || uint64(st.Dev) != j.device || st.Ino != j.inode || st.Uid != 0 || st.Mode&07777 != 0700 || st.Nlink == 0 {
		return errSourceCaptureJournal
	}
	return nil
}

func sourceCaptureJournalName(id, kind string) (string, error) {
	if !sourceCaptureIDPattern.MatchString(id) || id == "00000000-0000-0000-0000-000000000000" || (kind != "intent" && kind != "baseline" && kind != "stage" && kind != "seal") {
		return "", errSourceCaptureJournal
	}
	return "source-capture-" + id + "." + kind + ".json", nil
}

func (j *sourceCaptureJournal) read(id, kind string, destination any) (bool, error) {
	name, err := sourceCaptureJournalName(id, kind)
	if err != nil || j.checkDirectory() != nil {
		return false, errSourceCaptureJournal
	}
	fd, err := unix.Openat(int(j.dir.Fd()), name, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if errors.Is(err, unix.ENOENT) {
		return false, nil
	}
	if err != nil {
		return false, errSourceCaptureJournal
	}
	file := os.NewFile(uintptr(fd), "source capture journal record")
	defer file.Close()
	var before, after, named unix.Stat_t
	if unix.Fstat(fd, &before) != nil || before.Mode&unix.S_IFMT != unix.S_IFREG || before.Uid != 0 || before.Mode&07777 != 0600 || before.Nlink != 1 || before.Size <= 0 || before.Size > 16384 {
		return false, errSourceCaptureJournal
	}
	body, err := io.ReadAll(io.LimitReader(file, 16385))
	if err != nil || int64(len(body)) != before.Size || unix.Fstat(fd, &after) != nil || unix.Fstatat(int(j.dir.Fd()), name, &named, unix.AT_SYMLINK_NOFOLLOW) != nil ||
		!sameSourceCaptureFile(before, after) || !sameSourceCaptureFile(before, named) || j.checkDirectory() != nil {
		return false, errSourceCaptureJournal
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if decoder.Decode(destination) != nil {
		return false, errSourceCaptureJournal
	}
	canonical, err := json.Marshal(destination)
	if err != nil || !bytes.Equal(append(canonical, '\n'), body) {
		return false, errSourceCaptureJournal
	}
	return true, nil
}

// publish only accepts an exact existing record or an atomic new record. A
// replay re-syncs the directory to settle a previously ambiguous link result.
func (j *sourceCaptureJournal) publish(id, kind string, value any) error {
	name, err := sourceCaptureJournalName(id, kind)
	if err != nil || j.checkDirectory() != nil {
		return errSourceCaptureJournal
	}
	body, err := json.Marshal(value)
	if err != nil || len(body) >= 16384 {
		return errSourceCaptureJournal
	}
	body = append(body, '\n')
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return errSourceCaptureJournal
	}
	temp := ".source-capture-" + hex.EncodeToString(nonce[:])
	fd, err := unix.Openat(int(j.dir.Fd()), temp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return errSourceCaptureJournal
	}
	defer unix.Unlinkat(int(j.dir.Fd()), temp, 0)
	file := os.NewFile(uintptr(fd), "source capture journal temporary")
	if _, err := file.Write(body); err != nil || file.Sync() != nil || file.Close() != nil {
		file.Close()
		return errSourceCaptureJournal
	}
	if err := unix.Renameat2(int(j.dir.Fd()), temp, int(j.dir.Fd()), name, unix.RENAME_NOREPLACE); err != nil && !errors.Is(err, unix.EEXIST) {
		return errSourceCaptureJournal
	}
	// Compare exact bytes under the same protections as reads. The record may
	// have been published by a prior invocation or a competing request.
	var actual json.RawMessage
	ok, err := j.read(id, kind, &actual)
	if err != nil || !ok || !bytes.Equal(actual, bytes.TrimSuffix(body, []byte{'\n'})) || unix.Fsync(int(j.dir.Fd())) != nil || j.checkDirectory() != nil {
		return errSourceCaptureJournal
	}
	return nil
}
