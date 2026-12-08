//go:build linux

package deploy

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sys/unix"

	"houfeng/internal/center/sourceretirement"
)

const (
	sourceActivationReaderDirectory    = "source-runtime"
	sourceActivationReaderURLFile      = "reader.url"
	sourceActivationReaderIdentityFile = "witness-identity.json"
	sourceActivationReaderMaxBytes     = 65536

	// Compose must escape the dollar signs when embedding this script in YAML.
	// The fourth entrypoint argument supplies sh's $0, preserving service args.
	sourceActivationReaderEntrypoint = `set +x
[ -f /run/houfeng-backup/source-runtime/reader.url ] && [ -r /run/houfeng-backup/source-runtime/reader.url ] && [ -s /run/houfeng-backup/source-runtime/reader.url ] || exit 1
[ -f /run/houfeng-backup/source-runtime/witness-identity.json ] && [ -r /run/houfeng-backup/source-runtime/witness-identity.json ] && [ -s /run/houfeng-backup/source-runtime/witness-identity.json ] || exit 1
HOUFENG_DELETION_WITNESS_DATABASE_URL="$(cat /run/houfeng-backup/source-runtime/reader.url)" || exit 1
[ -n "$HOUFENG_DELETION_WITNESS_DATABASE_URL" ] || exit 1
HOUFENG_SOURCE_WITNESS_IDENTITY_FILE=/run/houfeng-backup/source-runtime/witness-identity.json
export HOUFENG_DELETION_WITNESS_DATABASE_URL HOUFENG_SOURCE_WITNESS_IDENTITY_FILE
exec /usr/local/bin/houfeng-docker-entrypoint "$@"`
)

// The caller binds this evidence to the original control file, sealed intent,
// and target before staging under its exclusive guard. Verification is read-only.
func sourceActivationStageReader(e SourceActivationEvidence) error {
	return sourceActivationReader(e, true)
}

func sourceActivationVerifyReader(e SourceActivationEvidence) error {
	return sourceActivationReader(e, false)
}

func sourceActivationReader(e SourceActivationEvidence, publish bool) error {
	if os.Getuid() != 0 || os.Geteuid() != 0 || !filepath.IsAbs(e.Request.WorkingDirectory) || filepath.Clean(e.Request.WorkingDirectory) != e.Request.WorkingDirectory || e.Request.WorkingDirectory == "/" || strings.ContainsRune(e.Request.WorkingDirectory, '\x00') || e.ReaderURL == "" || len(e.ReaderURL) > sourceActivationReaderMaxBytes || strings.ContainsAny(e.ReaderURL, "\x00\r\n") {
		return errComposeOfflineFence
	}
	if _, err := sourceretirement.NewAuthority(&pgxpool.Pool{}, e.WitnessIdentity); err != nil {
		return errComposeOfflineFence
	}
	identity, err := json.Marshal(e.WitnessIdentity)
	if err != nil || len(identity) == 0 || len(identity) > sourceActivationReaderMaxBytes {
		return errComposeOfflineFence
	}
	path := filepath.Join(e.Request.WorkingDirectory, "maintenance", "backup")
	dirs, err := openComposeLaunchDirectories(path)
	if err != nil {
		return errComposeOfflineFence
	}
	defer func() {
		for _, dir := range dirs {
			_ = unix.Close(dir.fd)
		}
	}()
	parent := dirs[len(dirs)-1].fd
	backup := dirs[len(dirs)-1].before
	if backup.Uid != 0 || backup.Gid != 0 || backup.Mode&0o7777 != 0o755 || !composeLaunchDirectoriesUnchanged(dirs) {
		return errComposeOfflineFence
	}
	dir, err := sourceActivationReaderOpenDirectory(dirs, publish)
	if err != nil {
		return errComposeOfflineFence
	}
	defer unix.Close(dir)
	var initial unix.Stat_t
	if unix.Fstat(dir, &initial) != nil {
		return errComposeOfflineFence
	}
	unchanged := func() bool {
		var opened, named unix.Stat_t
		return unix.Fstat(dir, &opened) == nil && unix.Fstatat(parent, sourceActivationReaderDirectory, &named, unix.AT_SYMLINK_NOFOLLOW) == nil &&
			sameComposeLaunchDirectory(initial, opened) && sameComposeLaunchDirectory(initial, named) && composeLaunchDirectoriesUnchanged(dirs)
	}
	files := []struct {
		name string
		body []byte
	}{{sourceActivationReaderURLFile, []byte(e.ReaderURL)}, {sourceActivationReaderIdentityFile, identity}}
	present := [2]bool{}
	// Inspect both before making any file change; drift is never overwritten.
	for i, item := range files {
		actual, exists, readErr := sourceActivationReaderRead(dir, item.name)
		if readErr != nil || (exists && !bytes.Equal(actual, item.body)) || (!exists && !publish) {
			return errComposeOfflineFence
		}
		present[i] = exists
	}
	if !unchanged() {
		return errComposeOfflineFence
	}
	if publish {
		for i, item := range files {
			if !present[i] && sourceActivationReaderPublish(dir, item.name, item.body) != nil {
				return errComposeOfflineFence
			}
		}
		// Sync on replay as well, including an interrupted rename before fsync.
		if unix.Fsync(dir) != nil || unix.Fsync(parent) != nil {
			return errComposeOfflineFence
		}
	}
	for _, item := range files {
		actual, exists, readErr := sourceActivationReaderRead(dir, item.name)
		if readErr != nil || !exists || !bytes.Equal(actual, item.body) {
			return errComposeOfflineFence
		}
	}
	if !unchanged() {
		return errComposeOfflineFence
	}
	return nil
}

func sourceActivationReaderOpenDirectory(dirs []composeLaunchDirectory, publish bool) (int, error) {
	parent := dirs[len(dirs)-1].fd
	open := func() (int, error) {
		return unix.Openat2(parent, sourceActivationReaderDirectory, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW, Resolve: maintenanceGuardResolve})
	}
	dir, err := open()
	if errors.Is(err, unix.ENOENT) && publish {
		// Construct privately before the no-replace rename, so interruption cannot
		// leave the public directory with only partially applied permissions.
		temp, nameErr := ordinaryLaunchTempName()
		if nameErr != nil || unix.Mkdirat(parent, temp, 0o700) != nil {
			return -1, errComposeOfflineFence
		}
		defer unix.Unlinkat(parent, temp, unix.AT_REMOVEDIR)
		if !ordinaryImageRefreshDirectory(dirs) {
			return -1, errComposeOfflineFence
		}
		tmp, tmpErr := unix.Openat2(parent, temp, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW, Resolve: maintenanceGuardResolve})
		if tmpErr != nil {
			return -1, errComposeOfflineFence
		}
		ok := unix.Fchown(tmp, 0, composeLaunchRuntimeGID) == nil && unix.Fchmod(tmp, 0o750) == nil && unix.Fsync(tmp) == nil
		_ = unix.Close(tmp)
		if !ok || unix.Renameat2(parent, temp, parent, sourceActivationReaderDirectory, unix.RENAME_NOREPLACE) != nil || unix.Fsync(parent) != nil || !composeLaunchDirectoriesUnchanged(dirs) {
			return -1, errComposeOfflineFence
		}
		dir, err = open()
	}
	if err != nil {
		return -1, errComposeOfflineFence
	}
	var opened, named unix.Stat_t
	if unix.Fstat(dir, &opened) != nil || unix.Fstatat(parent, sourceActivationReaderDirectory, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || opened.Mode&unix.S_IFMT != unix.S_IFDIR || opened.Mode&0o7777 != 0o750 || opened.Uid != 0 || opened.Gid != composeLaunchRuntimeGID || opened.Nlink == 0 || !sameComposeLaunchDirectory(opened, named) || !composeLaunchDirectoriesUnchanged(dirs) {
		_ = unix.Close(dir)
		return -1, errComposeOfflineFence
	}
	return dir, nil
}

func sourceActivationReaderRead(dir int, name string) ([]byte, bool, error) {
	fd, err := unix.Openat2(dir, name, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK, Resolve: maintenanceGuardResolve})
	if errors.Is(err, unix.ENOENT) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, errComposeOfflineFence
	}
	file := os.NewFile(uintptr(fd), "source runtime input")
	defer file.Close()
	var before, after, named unix.Stat_t
	if unix.Fstat(fd, &before) != nil || before.Mode&unix.S_IFMT != unix.S_IFREG || before.Mode&0o7777 != 0o440 || before.Uid != 0 || before.Gid != composeLaunchRuntimeGID || before.Nlink != 1 || before.Size <= 0 || before.Size > sourceActivationReaderMaxBytes {
		return nil, false, errComposeOfflineFence
	}
	body, err := io.ReadAll(io.LimitReader(file, sourceActivationReaderMaxBytes+1))
	if err != nil || int64(len(body)) != before.Size || unix.Fstat(fd, &after) != nil || unix.Fstatat(dir, name, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !sameSourceFile(before, after) || !sameSourceFile(before, named) {
		return nil, false, errComposeOfflineFence
	}
	return body, true, nil
}

func sourceActivationReaderPublish(dir int, name string, body []byte) error {
	temp, err := ordinaryLaunchTempName()
	if err != nil {
		return errComposeOfflineFence
	}
	fd, err := unix.Openat2(dir, temp, &unix.OpenHow{Flags: unix.O_WRONLY | unix.O_CREAT | unix.O_EXCL | unix.O_CLOEXEC | unix.O_NOFOLLOW, Mode: 0o600, Resolve: maintenanceGuardResolve})
	if err != nil {
		return errComposeOfflineFence
	}
	file := os.NewFile(uintptr(fd), "source runtime publication")
	defer func() { _ = file.Close(); _ = unix.Unlinkat(dir, temp, 0) }()
	if n, writeErr := file.Write(body); writeErr != nil || n != len(body) || unix.Fchown(fd, 0, composeLaunchRuntimeGID) != nil || unix.Fchmod(fd, 0o440) != nil || file.Sync() != nil {
		return errComposeOfflineFence
	}
	if unix.Renameat2(dir, temp, dir, name, unix.RENAME_NOREPLACE) != nil || unix.Fsync(dir) != nil {
		return errComposeOfflineFence
	}
	return nil
}
