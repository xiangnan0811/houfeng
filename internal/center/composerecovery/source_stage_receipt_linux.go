//go:build linux

package composerecovery

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/sys/unix"
)

type sourceStageObject struct {
	Path      string `json:"path"`
	Mode      uint32 `json:"mode"`
	UID       uint32 `json:"uid"`
	GID       uint32 `json:"gid"`
	Size      int64  `json:"size"`
	Links     uint64 `json:"links"`
	FirstLink string `json:"first_link"`
}

func sourceStageHashField(h hash.Hash, value []byte) {
	var size [8]byte
	binary.BigEndian.PutUint64(size[:], uint64(len(value)))
	h.Write(size[:])
	h.Write(value)
}

// The private staging tree survives a crash after the old DB stops but before
// archive publication. Its receipt binds contents, xattrs, ownership, modes,
// names and hardlink relationships; inode numbers themselves need not survive
// a reboot. The first pass syncs the files and all containing directories.
func sourceCaptureStageDigest(ctx context.Context, root string, durable bool) (string, error) {
	fd, err := unix.Openat2(unix.AT_FDCWD, root, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return "", errSourceCaptureJournal
	}
	var rootStat unix.Stat_t
	err = unix.Fstat(fd, &rootStat)
	unix.Close(fd)
	if err != nil || rootStat.Uid != 0 || rootStat.Mode&07777 != 0700 || rootStat.Nlink == 0 {
		return "", errSourceCaptureJournal
	}
	h := sha256.New()
	sourceStageHashField(h, []byte("houfeng-source-capture-stage-v1"))
	links := make(map[sourceLinkIdentity]string)
	type linkedContent struct {
		stat   unix.Stat_t
		digest [32]byte
	}
	linkContents := make(map[sourceLinkIdentity]linkedContent)
	var directories []string
	err = filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil || ctx.Err() != nil {
			return errSourceCaptureJournal
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return errSourceCaptureJournal
		}
		fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
		if err != nil {
			return errSourceCaptureJournal
		}
		file := os.NewFile(uintptr(fd), "source capture staged object")
		defer file.Close()
		var before, after, named unix.Stat_t
		if unix.Fstat(fd, &before) != nil || before.Size < 0 || before.Nlink == 0 || (before.Mode&unix.S_IFMT != unix.S_IFREG && before.Mode&unix.S_IFMT != unix.S_IFDIR) || entry.IsDir() != (before.Mode&unix.S_IFMT == unix.S_IFDIR) {
			return errSourceCaptureJournal
		}
		item := sourceStageObject{Path: filepath.ToSlash(rel), Mode: before.Mode, UID: before.Uid, GID: before.Gid, Size: before.Size, Links: uint64(before.Nlink)}
		if !entry.IsDir() && before.Nlink > 1 {
			id := sourceLinkIdentity{device: uint64(before.Dev), inode: before.Ino}
			if first, ok := links[id]; ok {
				item.FirstLink = first
			} else {
				links[id] = item.Path
				item.FirstLink = item.Path
			}
		}
		body, err := json.Marshal(item)
		if err != nil {
			return errSourceCaptureJournal
		}
		sourceStageHashField(h, body)
		n, err := unix.Flistxattr(fd, nil)
		if err != nil || n > 65536 {
			return errSourceCaptureJournal
		}
		attrs := make([]byte, n)
		if n > 0 {
			n, err = unix.Flistxattr(fd, attrs)
			if err != nil {
				return errSourceCaptureJournal
			}
		}
		var names []string
		for _, name := range strings.Split(string(attrs[:n]), "\x00") {
			if name != "" {
				names = append(names, name)
			}
		}
		sort.Strings(names)
		var count [8]byte
		binary.BigEndian.PutUint64(count[:], uint64(len(names)))
		h.Write(count[:])
		for _, name := range names {
			size, err := unix.Fgetxattr(fd, name, nil)
			if err != nil || size > 65536 {
				return errSourceCaptureJournal
			}
			value := make([]byte, size)
			if got, err := unix.Fgetxattr(fd, name, value); err != nil || got != size {
				return errSourceCaptureJournal
			}
			sourceStageHashField(h, []byte(name))
			sourceStageHashField(h, value)
		}
		if entry.IsDir() {
			directories = append(directories, path)
		} else {
			id := sourceLinkIdentity{device: uint64(before.Dev), inode: before.Ino}
			prior, found := linkContents[id]
			var digest [32]byte
			if found {
				if !sameSourceCaptureFile(before, prior.stat) {
					return errSourceCaptureJournal
				}
				digest = prior.digest
			} else {
				fileHash := sha256.New()
				if _, err := io.Copy(fileHash, backupContextReader{ctx: ctx, reader: file}); err != nil {
					return errSourceCaptureJournal
				}
				copy(digest[:], fileHash.Sum(nil))
				if before.Nlink > 1 {
					linkContents[id] = linkedContent{stat: before, digest: digest}
				}
			}
			sourceStageHashField(h, digest[:])
			if durable && unix.Fsync(fd) != nil {
				return errSourceCaptureJournal
			}
		}
		if unix.Fstat(fd, &after) != nil || unix.Lstat(path, &named) != nil || !sameSourceCaptureFile(before, after) || !sameSourceCaptureFile(before, named) {
			return errSourceCaptureJournal
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if durable {
		for i := len(directories) - 1; i >= 0; i-- {
			fd, err := unix.Open(directories[i], unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
			if err != nil {
				return "", errSourceCaptureJournal
			}
			err = unix.Fsync(fd)
			unix.Close(fd)
			if err != nil {
				return "", errSourceCaptureJournal
			}
		}
		fd, err := unix.Open(filepath.Dir(root), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
		if err != nil {
			return "", errSourceCaptureJournal
		}
		err = unix.Fsync(fd)
		unix.Close(fd)
		if err != nil {
			return "", errSourceCaptureJournal
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func sourceCaptureStageRecordValid(record sourceCaptureStageRecord, request sourceCaptureRequest, intent sourceCaptureIntent) bool {
	return record.Version == 1 && record.CaptureID == request.CaptureID && record.RequestSHA256 == intent.RequestSHA256 &&
		record.Archive == intent.Archive && filepath.Dir(record.Stage) == filepath.Dir(intent.Archive) &&
		filepath.IsAbs(record.Stage) && filepath.Clean(record.Stage) == record.Stage && strings.HasPrefix(filepath.Base(record.Stage), ".houfeng-recovery-") &&
		sourceCaptureHashPattern.MatchString(record.StageSHA256) && sourceCaptureHashPattern.MatchString(record.Inventory)
}

func sourceCaptureReopenStage(ctx context.Context, record sourceCaptureStageRecord, request sourceCaptureRequest, intent sourceCaptureIntent) (sourceCaptureStage, error) {
	if !sourceCaptureStageRecordValid(record, request, intent) {
		return sourceCaptureStage{}, errSourceCaptureJournal
	}
	digest, err := sourceCaptureStageDigest(ctx, record.Stage, false)
	if err != nil || digest != record.StageSHA256 {
		return sourceCaptureStage{}, errors.New("durable source capture stage differs")
	}
	return sourceCaptureStage{root: record.Stage}, nil
}
