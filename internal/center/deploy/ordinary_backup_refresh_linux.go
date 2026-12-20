//go:build linux

package deploy

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// ordinaryBackupArchive copies exactly one regular executable from docker cp.
func ordinaryBackupArchive(dst io.Writer, input io.Reader) error {
	limited := &io.LimitedReader{R: input, N: sourceLaunchArchiveLimit + 1}
	archive := tar.NewReader(limited)
	header, err := archive.Next()
	if err != nil || header.Name != "houfeng-backup" || header.Typeflag != tar.TypeReg || header.Linkname != "" || header.Size <= 0 || header.Size > 256<<20 || header.Mode&0o111 == 0 || header.Mode&0o6000 != 0 || len(header.PAXRecords) != 0 {
		return errOrdinaryUpgrade
	}
	if n, err := io.CopyN(dst, archive, header.Size); err != nil || n != header.Size {
		return errOrdinaryUpgrade
	}
	before := limited.N
	if _, err := archive.Next(); err != io.EOF || before-limited.N < (512-header.Size%512)%512+1024 {
		return errOrdinaryUpgrade
	}
	var buf [32 << 10]byte
	for {
		n, err := limited.Read(buf[:])
		for _, b := range buf[:n] {
			if b != 0 {
				return errOrdinaryUpgrade
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil || limited.N <= 0 {
			return errOrdinaryUpgrade
		}
	}
	return nil
}

func ordinaryBackupInstalledFile(parent int, name string, mode uint32) (bool, error) {
	fd, err := unix.Openat2(parent, name, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW, Resolve: maintenanceGuardResolve})
	if errors.Is(err, unix.ENOENT) {
		return false, nil
	}
	if err != nil {
		return false, errOrdinaryUpgrade
	}
	defer unix.Close(fd)
	var st, named unix.Stat_t
	if unix.Fstat(fd, &st) != nil || unix.Fstatat(parent, name, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&0o7777 != mode || st.Uid != 0 || st.Nlink != 1 || !sameSourceFile(st, named) {
		return false, errOrdinaryUpgrade
	}
	return true, nil
}

// Called under the ordinary controller lock after the target runtime is ready.
// A missing installed controller is the normal unconfigured-host case.
func ordinaryRefreshBackupExecutable(ctx context.Context, request ordinaryUpgradeRequest) (installed bool, err error) {
	root := request.WorkingDirectory + ".backups"
	if _, e := os.Lstat(root); errors.Is(e, os.ErrNotExist) {
		return false, nil
	} else if e != nil {
		return false, e
	}
	// Do not impose backup-specific directory rules on unconfigured hosts.
	if _, e := os.Lstat(filepath.Join(root, "houfeng-backup")); errors.Is(e, os.ErrNotExist) {
		return false, nil
	} else if e != nil {
		return false, e
	}
	// The backup directory is private to root (0700), unlike the traversable
	// directories validated for the Compose publisher. Pin it separately.
	dirs, err := ordinaryImageDirectories(filepath.Dir(root))
	if err != nil {
		return false, err
	}
	defer func() {
		for _, dir := range dirs {
			_ = unix.Close(dir.fd)
		}
	}()
	base := dirs[len(dirs)-1].fd
	parent, err := unix.Openat2(base, filepath.Base(root), &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW, Resolve: maintenanceGuardResolve})
	if err != nil {
		return false, errOrdinaryUpgrade
	}
	defer unix.Close(parent)
	unchanged := func() bool {
		var pinned, named unix.Stat_t
		return composeLaunchDirectoriesUnchanged(dirs) && unix.Fstat(parent, &pinned) == nil && unix.Fstatat(base, filepath.Base(root), &named, unix.AT_SYMLINK_NOFOLLOW) == nil && pinned.Dev == named.Dev && pinned.Ino == named.Ino && named.Uid == 0 && named.Mode&0o7777 == 0o700
	}
	if !unchanged() {
		return false, errOrdinaryUpgrade
	}
	present, err := ordinaryBackupInstalledFile(parent, "houfeng-backup", 0o700)
	if err != nil || !present {
		return false, errOrdinaryUpgrade
	}
	present, err = ordinaryBackupInstalledFile(parent, "recipient", 0o600)
	if err != nil || !present {
		return false, errOrdinaryUpgrade
	}
	identity := sha256.Sum256([]byte(request.Project + "\x00" + request.OperationID + "\x00" + request.TargetImageID))
	token := hex.EncodeToString(identity[:16])
	intent := ordinaryImageIntent{Project: request.Project, OperationID: request.OperationID, ImageID: request.TargetImageID, Name: "houfeng-backup-refresh-" + token, Token: token}
	// Reclaim only the exact sealed, unstarted container from an interrupted
	// attempt. Its writable layer is never reused as the source.
	previous, found, e := ordinaryFindImageContainer(ctx, intent)
	if e != nil || (found && ordinaryCleanupImageContainer(ctx, intent, previous.ID) != nil) {
		return false, errOrdinaryUpgrade
	}
	name := ".controller-" + token
	if err := ordinaryRemoveBackupPartial(parent, name); err != nil {
		return false, err
	}
	var id string
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		container, found, e := ordinaryFindImageContainer(cleanupCtx, intent)
		if e != nil || (found && id != "" && id != container.ID) || (found && ordinaryCleanupImageContainer(cleanupCtx, intent, container.ID) != nil) {
			err = fmt.Errorf("backup image container cleanup failed: %w", errOrdinaryUpgrade)
		}
	}()
	created, e := fenceDocker(ctx, "create", "--pull", "never", "--name", intent.Name, "--label", "houfeng.ordinary.target="+token, "--label", "houfeng.ordinary.operation="+intent.Project+"/"+intent.OperationID, "--network", "none", "--read-only", "--no-healthcheck", "--log-driver", "none", "--restart", "no", "--user", "10002:10001", "--entrypoint", "/bin/false", intent.ImageID)
	id = strings.TrimSpace(string(created))
	if e != nil || !fenceID.MatchString(id) {
		id = ""
		return false, errOrdinaryUpgrade
	}
	before, e := sourceLaunchVerifyImageContainer(ctx, id, intent)
	if e != nil {
		return false, e
	}
	fd, e := unix.Openat2(parent, name, &unix.OpenHow{Flags: unix.O_RDWR | unix.O_CREAT | unix.O_EXCL | unix.O_CLOEXEC | unix.O_NOFOLLOW, Mode: 0o600, Resolve: maintenanceGuardResolve})
	if e != nil {
		return false, e
	}
	file := os.NewFile(uintptr(fd), name)
	defer func() { _ = file.Close(); _ = unix.Unlinkat(parent, name, 0) }()
	command := exec.CommandContext(ctx, "/usr/bin/docker", "--host", "unix:///var/run/docker.sock", "cp", id+":/usr/local/bin/houfeng-backup", "-")
	command.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent", "DOCKER_CONFIG=/nonexistent"}
	var stderr fenceLimitedBuffer
	command.Stderr = &stderr
	output, e := command.StdoutPipe()
	if e != nil || command.Start() != nil {
		return false, errOrdinaryUpgrade
	}
	copyErr := ordinaryBackupArchive(file, output)
	_ = output.Close()
	waitErr := command.Wait()
	after, inspectErr := sourceLaunchVerifyImageContainer(ctx, id, intent)
	if copyErr != nil || waitErr != nil || stderr.overflow || inspectErr != nil || !reflect.DeepEqual(before, after) {
		return false, errOrdinaryUpgrade
	}
	st, e := file.Stat()
	if e != nil || ordinaryStaticELF(file, st.Size(), runtime.GOARCH) != nil || file.Chmod(0o700) != nil || file.Sync() != nil || !unchanged() {
		return false, errOrdinaryUpgrade
	}
	if present, e = ordinaryBackupInstalledFile(parent, "houfeng-backup", 0o700); e != nil || !present {
		return false, errOrdinaryUpgrade
	}
	if unix.Renameat(parent, name, parent, "houfeng-backup") != nil || unix.Fsync(parent) != nil || !unchanged() {
		return false, errOrdinaryUpgrade
	}
	return true, nil
}

// Only the operation's own root-owned temporary may be removed on retry.
func ordinaryRemoveBackupPartial(parent int, name string) error {
	fd, err := unix.Openat2(parent, name, &unix.OpenHow{Flags: unix.O_PATH | unix.O_CLOEXEC | unix.O_NOFOLLOW, Resolve: maintenanceGuardResolve})
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return errOrdinaryUpgrade
	}
	defer unix.Close(fd)
	var st, named unix.Stat_t
	if unix.Fstat(fd, &st) != nil || unix.Fstatat(parent, name, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Uid != 0 || st.Nlink != 1 || (st.Mode&0o7777 != 0o600 && st.Mode&0o7777 != 0o700) || !sameSourceFile(st, named) {
		return errOrdinaryUpgrade
	}
	if unix.Unlinkat(parent, name, 0) != nil || unix.Fsync(parent) != nil {
		return errOrdinaryUpgrade
	}
	return nil
}

func ordinaryRestartBackup(ctx context.Context, project string) error {
	command := exec.CommandContext(ctx, "/usr/bin/systemd-escape", "--path", "--template=houfeng-backup@.service", "--", project)
	command.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent"}
	output, err := command.Output()
	name := strings.TrimSpace(string(output))
	if err != nil || !strings.HasPrefix(name, "houfeng-backup@") || !strings.HasSuffix(name, ".service") || strings.ContainsAny(name, " \t\r\n/") {
		return errOrdinaryUpgrade
	}
	command = exec.CommandContext(ctx, "/usr/bin/systemctl", "restart", name)
	command.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent"}
	if err = command.Run(); err != nil {
		return fmt.Errorf("restart %s: %w", name, err)
	}
	return nil
}
