package backupfence

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
	"houfeng/internal/center/recoveryfs"
)

// The same real Btrfs ioctl is used by the recovery controller and runtime.
func recoveryFenceFixture(t *testing.T) (string, recoveryfs.Binding, uint64) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("recovery fence creation requires root")
	}
	parent := t.TempDir()
	fd, err := unix.Open(parent, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	binding, err := recoveryfs.Capture(fd)
	var stat unix.Stat_t
	statErr := unix.Fstat(fd, &stat)
	unix.Close(fd)
	if err != nil {
		t.Fatal(err)
	}
	if !binding.Valid() {
		t.Skip("test directory is not Btrfs")
	}
	if statErr != nil {
		t.Fatal(statErr)
	}
	dir := filepath.Join(parent, "backup")
	if err := PrepareRecovery(dir, binding, uint64(stat.Dev)); err != nil {
		t.Fatal(err)
	}
	return dir, binding, uint64(stat.Dev)
}

func rewriteRecoveryAnchor(t *testing.T, dir, name string, edit func(*recoveryAnchor)) {
	t.Helper()
	path := filepath.Join(dir, name)
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	a, err := decodeRecoveryAnchor(body)
	if err != nil {
		t.Fatal(err)
	}
	edit(&a)
	body, err = encodeRecoveryAnchor(a)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0444); err != nil {
		t.Fatal(err)
	}
}

func TestRecoveryFenceReplayAndDeviceDrift(t *testing.T) {
	dir, binding, device := recoveryFenceFixture(t)
	if err := Prepare(dir); err != nil {
		t.Fatal(err)
	}
	if err := PrepareRecovery(dir, binding, device); err != nil {
		t.Fatal(err)
	}
	// Simulate a reboot between target preparation and the first fence
	// publication. The current boot must still reject an unexpected device.
	dir = filepath.Join(filepath.Dir(dir), "after-reboot")
	if err := PrepareRecovery(dir, binding, device+1); err == nil {
		t.Fatal("accepted an unverified device change during the same boot")
	}
	old := binding
	old.BootID[0] ^= 0x80
	if err := PrepareRecovery(dir, old, device+1); err != nil {
		t.Fatal(err)
	}
	for _, name := range anchors {
		body, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		a, err := decodeRecoveryAnchor(body)
		if err != nil || a.Binding != old || a.DirectoryDevice != device+1 || a.Device != device+1 {
			t.Fatalf("%s lost the prepared identity", name)
		}
	}
	if err := Prepare(dir); err != nil {
		t.Fatal(err)
	}
	if err := PrepareRecovery(dir, old, device+1); err != nil {
		t.Fatal(err)
	}
	center, release, err := Join(context.Background(), dir, "center")
	if err != nil {
		t.Fatal(err)
	}
	release()
	defer center.Close()
	processor, release, err := Join(context.Background(), dir, "processor")
	if err != nil {
		t.Fatal(err)
	}
	release()
	defer processor.Close()
	if err := WithFreeze(context.Background(), dir, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := PrepareDeletionWorker(dir); err == nil {
		t.Fatal("recovery fence admitted deletion worker")
	}
}

func TestRecoveryFenceRejectsIdentityDrift(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*recoveryAnchor, recoveryfs.Binding, uint64)
		all    bool
	}{
		{"same boot device", func(a *recoveryAnchor, b recoveryfs.Binding, d uint64) { a.Device, a.DirectoryDevice = d+1, d+1 }, true},
		{"foreign volume", func(a *recoveryAnchor, b recoveryfs.Binding, d uint64) { a.Binding.FSUUID[0] ^= 1 }, true},
		{"foreign subvolume", func(a *recoveryAnchor, b recoveryfs.Binding, d uint64) { a.Binding.TreeID++ }, true},
		{"wrong anchor name", func(a *recoveryAnchor, b recoveryfs.Binding, d uint64) { a.Name = "effects" }, false},
		{"copied anchor inode", func(a *recoveryAnchor, b recoveryfs.Binding, d uint64) { a.Inode++ }, false},
		{"mixed boot", func(a *recoveryAnchor, b recoveryfs.Binding, d uint64) { a.Binding.BootID[0] ^= 0x80 }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, binding, device := recoveryFenceFixture(t)
			names := []string{"intent"}
			if tc.all {
				names = anchors
			}
			for _, name := range names {
				rewriteRecoveryAnchor(t, dir, name, func(a *recoveryAnchor) { tc.change(a, binding, device) })
			}
			if _, _, err := Join(context.Background(), dir, "processor"); err == nil {
				t.Fatal("accepted changed recovery anchor")
			}
			if err := WithFreeze(context.Background(), dir, func(context.Context) error { return nil }); err == nil {
				t.Fatal("froze changed recovery fence")
			}
		})
	}
}

func TestRecoveryAnchorRejectsMalformedRecords(t *testing.T) {
	binding := recoveryfs.Binding{Version: 1, TreeID: 5, FSUUID: [16]byte{1}, BootID: [16]byte{2}}
	record := recoveryAnchor{Version: 1, Name: "intent", DirectoryDevice: 3, DirectoryInode: 4, Device: 3, Inode: 5, Binding: binding}
	body, err := encodeRecoveryAnchor(record)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decodeRecoveryAnchor(body); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range [][]byte{body[:len(body)-2], append(append([]byte(nil), body...), ' '), []byte(`{"version":1,"version":1}`)} {
		if _, err := decodeRecoveryAnchor(invalid); err == nil {
			t.Fatal("accepted malformed recovery anchor")
		}
	}
}

func TestLegacyFenceRefusesDeviceDrift(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "backup")
	if err := Prepare(dir); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "intent")
	info, err := os.Lstat(dir)
	if err != nil {
		t.Fatal(err)
	}
	stat := info.Sys().(*syscall.Stat_t)
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var dirDevice, dirInode, device, inode uint64
	if _, err := fmt.Sscanf(string(body), "%d %d %d %d\n", &dirDevice, &dirInode, &device, &inode); err != nil {
		t.Fatal(err)
	}
	if dirDevice != uint64(stat.Dev) {
		t.Fatal("unexpected legacy device")
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(fmt.Sprintf("%d %d %d %d\n", dirDevice+1, dirInode, device+1, inode)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0444); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Join(context.Background(), dir, "processor"); err == nil {
		t.Fatal("legacy device drift accepted")
	}
}
