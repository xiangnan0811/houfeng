//go:build linux

package composerecovery

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"houfeng/internal/center/recoveryfs"
)

// sourceRestoreBtrfs binds all roots used by the protected inventory to the
// same original volume and device domain. AgentInode is zero only when the
// optional Agent root was absent at preparation.
type sourceRestoreBtrfs struct {
	Binding          recoveryfs.Binding `json:"binding"`
	Device           uint64             `json:"device"`
	DeploymentInode  uint64             `json:"deployment_inode"`
	OperationInode   uint64             `json:"operation_inode"`
	AttachmentsInode uint64             `json:"attachments_inode"`
	AgentInode       uint64             `json:"agent_inode,omitempty"`
}

func (p sourceRestorePrepared) validIdentity() bool {
	switch p.Version {
	case 1:
		return p.Btrfs == (sourceRestoreBtrfs{})
	case 2:
		b := p.Btrfs
		return b.Binding.Valid() && b.Device != 0 && b.DeploymentInode != 0 && b.OperationInode != 0 && b.AttachmentsInode != 0 && p.PostgresDevice == b.Device && p.PostgresInode != 0
	default:
		return false
	}
}

func sourceRestoreOpenDirectory(path string) (*os.File, unix.Stat_t, error) {
	var st unix.Stat_t
	fd, err := unix.Openat2(unix.AT_FDCWD, path, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS})
	if err != nil {
		return nil, st, err
	}
	f := os.NewFile(uintptr(fd), path)
	if err = unix.Fstat(fd, &st); err != nil {
		f.Close()
		return nil, st, err
	}
	return f, st, nil
}

func sourceRestoreCaptureIdentity(p *sourceRestorePrepared) error {
	paths := []string{p.deployment(), p.directory(), filepath.Join(p.deployment(), "data", "postgres"), filepath.Join(p.deployment(), "data", "attachments"), filepath.Join(p.directory(), "bundle", "agents")}
	var bindings [5]recoveryfs.Binding
	var devices [5]uint64
	var inodes [5]uint64
	for i, path := range paths {
		f, st, err := sourceRestoreOpenDirectory(path)
		if errors.Is(err, unix.ENOENT) && i == 4 {
			continue
		}
		if err != nil {
			return errSourceRestorePrepare
		}
		observed, err := recoveryfs.Capture(int(f.Fd()))
		f.Close()
		if err != nil {
			return errSourceRestorePrepare
		}
		bindings[i], devices[i], inodes[i] = observed, uint64(st.Dev), st.Ino
	}
	binding, device := bindings[0], devices[0]
	if binding == (recoveryfs.Binding{}) {
		for _, observed := range bindings[1:] {
			if observed != (recoveryfs.Binding{}) {
				return errSourceRestorePrepare
			}
		}
		return nil
	}
	for i := range bindings {
		if inodes[i] != 0 && (bindings[i] != binding || devices[i] != device) {
			return errSourceRestorePrepare
		}
	}
	if !binding.Valid() || device == 0 || inodes[2] != p.PostgresInode || device != p.PostgresDevice {
		return errSourceRestorePrepare
	}
	p.Version = 2
	p.Btrfs = sourceRestoreBtrfs{Binding: binding, Device: device, DeploymentInode: inodes[0], OperationInode: inodes[1], AttachmentsInode: inodes[3], AgentInode: inodes[4]}
	return nil
}

func (p sourceRestorePrepared) checkBtrfsDirectory(path string, inode uint64) (uint64, error) {
	f, st, err := sourceRestoreOpenDirectory(path)
	if err != nil {
		return 0, errSourceRestorePrepare
	}
	defer f.Close()
	if inode == 0 || st.Ino != inode || p.Btrfs.Binding.Check(int(f.Fd()), p.Btrfs.Device) != nil {
		return 0, errSourceRestorePrepare
	}
	return uint64(st.Dev), nil
}

// Check the entire stopped tree before W2 can advance. A directory with the
// Btrfs subvolume-root inode requires a binding check even without a mount.
func sourceRestoreCheckDomainNode(ctx context.Context, f *os.File, p sourceRestorePrepared, live uint64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	fd := int(f.Fd())
	var before, after unix.Stat_t
	if unix.Fstat(fd, &before) != nil || before.Mode&unix.S_IFMT != unix.S_IFDIR || uint64(before.Dev) != live {
		return errSourceRestorePrepare
	}
	if before.Ino == 256 && p.Btrfs.Binding.Check(fd, p.Btrfs.Device) != nil {
		return errSourceRestorePrepare
	}
	entries, err := f.ReadDir(-1)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		var st unix.Stat_t
		if unix.Fstatat(fd, entry.Name(), &st, unix.AT_SYMLINK_NOFOLLOW) != nil || uint64(st.Dev) != live {
			return errSourceRestorePrepare
		}
		switch st.Mode & unix.S_IFMT {
		case unix.S_IFREG:
			child, err := unix.Openat2(fd, entry.Name(), &unix.OpenHow{Flags: unix.O_PATH | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_XDEV | unix.RESOLVE_NO_SYMLINKS})
			if err != nil {
				return errSourceRestorePrepare
			}
			var opened unix.Stat_t
			err = unix.Fstat(child, &opened)
			closeErr := unix.Close(child)
			if err != nil || closeErr != nil || backupTreeStat(opened) != backupTreeStat(st) {
				return errSourceRestorePrepare
			}
		case unix.S_IFDIR:
			child, err := unix.Openat2(fd, entry.Name(), &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_XDEV | unix.RESOLVE_NO_SYMLINKS})
			if err != nil {
				return errSourceRestorePrepare
			}
			childFile := os.NewFile(uintptr(child), entry.Name())
			var opened unix.Stat_t
			if unix.Fstat(child, &opened) != nil || backupTreeStat(opened) != backupTreeStat(st) {
				childFile.Close()
				return errSourceRestorePrepare
			}
			err = sourceRestoreCheckDomainNode(ctx, childFile, p, live)
			closeErr := childFile.Close()
			if err != nil {
				return err
			}
			if closeErr != nil {
				return closeErr
			}
		default:
			return errSourceRestorePrepare
		}
	}
	if unix.Fstat(fd, &after) != nil || backupTreeStat(before) != backupTreeStat(after) {
		return errSourceRestorePrepare
	}
	return nil
}

func (p sourceRestorePrepared) checkInventoryDomain(ctx context.Context, deployment string) error {
	if p.checkBtrfsRoots(deployment) != nil {
		return errSourceRestorePrepare
	}
	if p.Version == 1 {
		return nil
	}
	roots := []struct {
		path  string
		inode uint64
	}{
		{deployment, p.Btrfs.DeploymentInode},
		{filepath.Join(p.directory(), "bundle", "agents"), p.Btrfs.AgentInode},
	}
	live, err := p.checkBtrfsDirectory(deployment, p.Btrfs.DeploymentInode)
	if err != nil {
		return err
	}
	for _, root := range roots {
		if root.inode == 0 {
			continue
		}
		f, st, err := sourceRestoreOpenDirectory(root.path)
		if err != nil {
			return errSourceRestorePrepare
		}
		if st.Ino != root.inode || uint64(st.Dev) != live || p.Btrfs.Binding.Check(int(f.Fd()), p.Btrfs.Device) != nil {
			f.Close()
			return errSourceRestorePrepare
		}
		err = sourceRestoreCheckDomainNode(ctx, f, p, live)
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return p.checkBtrfsRoots(deployment)
}

// The operation root and all inventoried roots must still be the same live
// domain. The deployment argument accounts for its atomic publication rename.
func (p sourceRestorePrepared) checkBtrfsRoots(deployment string) error {
	if !p.validIdentity() {
		return errSourceRestorePrepare
	}
	if p.Version == 1 {
		return nil
	}
	paths := []struct {
		path  string
		inode uint64
	}{
		{p.directory(), p.Btrfs.OperationInode},
		{deployment, p.Btrfs.DeploymentInode},
		{filepath.Join(deployment, "data", "postgres"), p.PostgresInode},
		{filepath.Join(deployment, "data", "attachments"), p.Btrfs.AttachmentsInode},
	}
	var live uint64
	for _, root := range paths {
		dev, err := p.checkBtrfsDirectory(root.path, root.inode)
		if err != nil || (live != 0 && live != dev) {
			return errSourceRestorePrepare
		}
		live = dev
	}
	agent := filepath.Join(p.directory(), "bundle", "agents")
	if p.Btrfs.AgentInode == 0 {
		if _, err := os.Lstat(agent); !errors.Is(err, os.ErrNotExist) {
			return errSourceRestorePrepare
		}
	} else if dev, err := p.checkBtrfsDirectory(agent, p.Btrfs.AgentInode); err != nil || dev != live {
		return errSourceRestorePrepare
	}
	return nil
}
