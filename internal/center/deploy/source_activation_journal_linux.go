//go:build linux

package deploy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

const sourceActivationJournalName = "source-activation"

// The intent is private to the host controller. ReaderURL contains a credential
// and is deliberately excluded; the participant revalidates it each time.
type sourceActivationIntent struct {
	Version        int                      `json:"version"`
	Evidence       SourceActivationEvidence `json:"evidence"`
	ReaderSHA256   string                   `json:"reader_sha256"`
	ManifestSHA256 string                   `json:"manifest_sha256"`
	Docker         json.RawMessage          `json:"docker"`
}

type sourceActivationJournal struct {
	dirs *ordinaryPrivateDirectories
	fd   int
}

func (j *sourceActivationJournal) close() {
	j.dirs.Close()
}

// The root-private journal is a named sibling of the mounted data directory.
// Creating it is serialized by the permanent controller lock.
func sourceActivationOpenJournal(work, rid string) (*sourceActivationJournal, error) {
	dirs, err := ordinaryOpenPrivateDirectories(work, sourceActivationJournalName, rid, true)
	if err != nil {
		return nil, errComposeOfflineFence
	}
	return &sourceActivationJournal{dirs: dirs, fd: dirs.operationFD}, nil
}

func (j *sourceActivationJournal) read(name string) ([]byte, bool, error) {
	fd, err := unix.Openat2(j.fd, name, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK, Resolve: maintenanceGuardResolve})
	if errors.Is(err, unix.ENOENT) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, errComposeOfflineFence
	}
	f := os.NewFile(uintptr(fd), "activation journal")
	defer f.Close()
	var before, after, named unix.Stat_t
	if unix.Fstat(fd, &before) != nil || before.Mode&unix.S_IFMT != unix.S_IFREG || before.Mode&0o7777 != 0o600 || before.Uid != 0 || before.Gid != 0 || before.Nlink != 1 || before.Size <= 0 || before.Size > fenceOutputLimit {
		return nil, false, errComposeOfflineFence
	}
	body, err := io.ReadAll(io.LimitReader(f, fenceOutputLimit+1))
	if err != nil || len(body) != int(before.Size) || unix.Fstat(fd, &after) != nil || unix.Fstatat(j.fd, name, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !sameSourceFile(before, after) || !sameSourceFile(before, named) || !j.dirs.unchanged() {
		return nil, false, errComposeOfflineFence
	}
	return body, true, nil
}

// publish uses a synced temporary file and no-replace rename. Existing records
// must match exactly, including after an interrupted publication.
func (j *sourceActivationJournal) publish(name string, body []byte) error {
	if len(body) == 0 || len(body) > fenceOutputLimit {
		return errComposeOfflineFence
	}
	old, present, err := j.read(name)
	if err != nil {
		return errComposeOfflineFence
	}
	if !present {
		temp, err := ordinaryLaunchTempName()
		if err != nil {
			return errComposeOfflineFence
		}
		fd, err := unix.Openat2(j.fd, temp, &unix.OpenHow{Flags: unix.O_WRONLY | unix.O_CREAT | unix.O_EXCL | unix.O_CLOEXEC | unix.O_NOFOLLOW, Mode: 0o600, Resolve: maintenanceGuardResolve})
		if err != nil {
			return errComposeOfflineFence
		}
		f := os.NewFile(uintptr(fd), "activation journal temporary")
		defer func() { _ = f.Close(); _ = unix.Unlinkat(j.fd, temp, 0) }()
		if unix.Fchown(fd, 0, 0) != nil || unix.Fchmod(fd, 0o600) != nil {
			return errComposeOfflineFence
		}
		if n, err := f.Write(body); err != nil || n != len(body) || f.Sync() != nil || unix.Renameat2(j.fd, temp, j.fd, name, unix.RENAME_NOREPLACE) != nil || unix.Fsync(j.fd) != nil {
			return errComposeOfflineFence
		}
		old, present, err = j.read(name)
	}
	if err != nil || !present || !bytes.Equal(old, body) || unix.Fsync(j.fd) != nil || !j.dirs.unchanged() {
		return errComposeOfflineFence
	}
	return nil
}

func sourceActivationIntentBody(e SourceActivationEvidence, manifest string, docker any) ([]byte, string, error) {
	readerDigest := sha256.Sum256([]byte(e.ReaderURL))
	e.ReaderURL = ""
	plan, err := json.Marshal(docker)
	if err != nil || len(plan) == 0 || bytes.Equal(plan, []byte("null")) {
		return nil, "", errComposeOfflineFence
	}
	body, err := json.Marshal(sourceActivationIntent{Version: 1, Evidence: e, ReaderSHA256: hex.EncodeToString(readerDigest[:]), ManifestSHA256: manifest, Docker: plan})
	if err != nil {
		return nil, "", errComposeOfflineFence
	}
	digest := sha256.Sum256(body)
	return body, hex.EncodeToString(digest[:]), nil
}

func (j *sourceActivationJournal) receipt(name, digest string) error {
	body, err := json.Marshal(struct {
		IntentSHA256 string `json:"intent_sha256"`
	}{digest})
	if err != nil {
		return errComposeOfflineFence
	}
	return j.publish(name, body)
}

func (j *sourceActivationJournal) sync() error {
	if unix.Fsync(j.fd) != nil || !j.dirs.unchanged() {
		return errComposeOfflineFence
	}
	return nil
}

func (j *sourceActivationJournal) hasReceipt(name, digest string) (bool, error) {
	body, present, err := j.read(name)
	if err != nil || !present {
		return present, err
	}
	want, _ := json.Marshal(struct {
		IntentSHA256 string `json:"intent_sha256"`
	}{digest})
	if !bytes.Equal(body, want) {
		return false, errComposeOfflineFence
	}
	return true, nil
}
