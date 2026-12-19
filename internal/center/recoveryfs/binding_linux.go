//go:build linux && (amd64 || arm64)

package recoveryfs

import (
	"encoding/binary"
	"fmt"
	"os"
	"strings"
	"unsafe"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"
)

const (
	// These are _IOR(0x94, 31, struct btrfs_ioctl_fs_info_args) and
	// _IOR(0x94, 60, struct btrfs_ioctl_get_subvol_info_args), respectively.
	btrfsIOCFSInfo     = 0x8400941f // 1024 bytes
	btrfsIOCSubvolInfo = 0x81f8943c // 504 bytes
)

// Capture measures an opened directory. Non-Btrfs filesystems return the zero
// binding. fd may be O_PATH; on Btrfs the pinned directory must also be readable
// by the caller so it can be reopened for the kernel's identity ioctls.
func Capture(fd int) (Binding, error) {
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		return Binding{}, fmt.Errorf("stat recovery directory: %w", err)
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFDIR {
		return Binding{}, fmt.Errorf("recovery descriptor is not a directory")
	}
	return captureDirectory(fd, stat)
}

func captureDirectory(fd int, stat unix.Stat_t) (Binding, error) {
	var fs unix.Statfs_t
	if err := unix.Fstatfs(fd, &fs); err != nil {
		return Binding{}, fmt.Errorf("stat recovery filesystem: %w", err)
	}
	if uint64(fs.Type) != uint64(unix.BTRFS_SUPER_MAGIC) {
		return Binding{}, nil
	}

	// ioctl on O_PATH fails with EBADF. Resolve "." relative to the pinned
	// descriptor, never via the caller's pathname, and verify the reopened inode.
	readFD, err := unix.Openat(fd, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return Binding{}, fmt.Errorf("reopen recovery directory: %w", err)
	}
	defer unix.Close(readFD)
	var reopened unix.Stat_t
	if err := unix.Fstat(readFD, &reopened); err != nil {
		return Binding{}, fmt.Errorf("stat reopened recovery directory: %w", err)
	}
	if reopened.Dev != stat.Dev || reopened.Ino != stat.Ino || reopened.Mode&unix.S_IFMT != unix.S_IFDIR {
		return Binding{}, fmt.Errorf("reopened recovery directory changed")
	}

	var fsInfo [1024]byte
	if err := ioctl(readFD, btrfsIOCFSInfo, unsafe.Pointer(&fsInfo[0])); err != nil {
		return Binding{}, fmt.Errorf("read Btrfs filesystem identity: %w", err)
	}
	var subvolInfo [504]byte
	if err := ioctl(readFD, btrfsIOCSubvolInfo, unsafe.Pointer(&subvolInfo[0])); err != nil {
		return Binding{}, fmt.Errorf("read Btrfs subvolume identity: %w", err)
	}
	boot, err := currentBootID()
	if err != nil {
		return Binding{}, err
	}
	b := Binding{Version: 1, TreeID: binary.NativeEndian.Uint64(subvolInfo[:8]), BootID: boot}
	copy(b.FSUUID[:], fsInfo[16:32])
	copy(b.SubvolumeUUID[:], subvolInfo[296:312])
	if !b.Valid() {
		return Binding{}, fmt.Errorf("incomplete Btrfs identity")
	}
	return b, nil
}

func ioctl(fd int, request uintptr, arg unsafe.Pointer) error {
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), request, uintptr(arg))
	if errno != 0 {
		return errno
	}
	return nil
}

func currentBootID() ([16]byte, error) {
	data, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return [16]byte{}, fmt.Errorf("read boot identity: %w", err)
	}
	text := strings.TrimSpace(string(data))
	id, err := uuid.Parse(text)
	if err != nil || id == uuid.Nil || id.String() != text {
		return [16]byte{}, fmt.Errorf("invalid boot identity")
	}
	return [16]byte(id), nil
}

// Check verifies the opened directory against the original binding and device.
// For a legacy zero binding, the device must always match. A Btrfs binding
// requires the same filesystem and subvolume on every boot and also requires
// the original device within the original boot. It never creates a new binding.
func (b Binding) Check(fd int, recordedDev uint64) error {
	if b != (Binding{}) && !b.Valid() {
		return fmt.Errorf("invalid recorded Btrfs identity")
	}
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		return fmt.Errorf("stat recovery directory: %w", err)
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFDIR {
		return fmt.Errorf("recovery descriptor is not a directory")
	}
	if b == (Binding{}) {
		if uint64(stat.Dev) != recordedDev {
			return fmt.Errorf("recovery directory device changed")
		}
		return nil
	}
	live, err := captureDirectory(fd, stat)
	if err != nil {
		return err
	}
	return compare(b, live, recordedDev, uint64(stat.Dev))
}

func compare(recorded, live Binding, recordedDev, liveDev uint64) error {
	if !recorded.Valid() || !live.Valid() || recorded.Version != live.Version || recorded.FSUUID != live.FSUUID ||
		recorded.TreeID != live.TreeID || recorded.SubvolumeUUID != live.SubvolumeUUID {
		return fmt.Errorf("Btrfs recovery identity changed")
	}
	if recorded.BootID == live.BootID && recordedDev != liveDev {
		return fmt.Errorf("recovery directory device changed within original boot")
	}
	return nil
}
