//go:build linux && (amd64 || arm64)

package recoveryfs

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

func TestBindingValidationAndComparison(t *testing.T) {
	base := Binding{Version: 1, FSUUID: [16]byte{1}, TreeID: 256, SubvolumeUUID: [16]byte{2}, BootID: [16]byte{3}}
	if !base.Valid() || (Binding{}).Valid() {
		t.Fatal("complete and zero bindings were not distinguished")
	}
	for _, mutate := range []func(*Binding){
		func(b *Binding) { b.Version = 0 },
		func(b *Binding) { b.Version = 2 },
		func(b *Binding) { b.FSUUID = [16]byte{} },
		func(b *Binding) { b.TreeID = 0 },
		func(b *Binding) { b.TreeID = 6 },
		func(b *Binding) { b.SubvolumeUUID = [16]byte{} },
		func(b *Binding) { b.BootID = [16]byte{} },
	} {
		bad := base
		mutate(&bad)
		if bad.Valid() {
			t.Fatalf("accepted incomplete binding: %+v", bad)
		}
	}
	top := base
	top.TreeID, top.SubvolumeUUID = 5, [16]byte{}
	if !top.Valid() {
		t.Fatal("top-level Btrfs tree must allow a zero subvolume UUID")
	}
	for _, tc := range []struct {
		name string
		live Binding
		dev  uint64
		ok   bool
	}{
		{"same boot", base, 42, true},
		{"same boot device changed", base, 43, false},
		{"later boot device changed", func() Binding { b := base; b.BootID[0]++; return b }(), 43, true},
		{"reused device different filesystem", func() Binding { b := base; b.FSUUID[0]++; return b }(), 42, false},
		{"reused device different subvolume", func() Binding { b := base; b.TreeID++; return b }(), 42, false},
		{"reused device replaced snapshot", func() Binding { b := base; b.SubvolumeUUID[0]++; return b }(), 42, false},
		{"missing live proof", Binding{}, 42, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := compare(base, tc.live, 42, tc.dev); (got == nil) != tc.ok {
				t.Fatalf("compare returned %v", got)
			}
		})
	}
	data, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	var roundtrip Binding
	if err := json.Unmarshal(data, &roundtrip); err != nil || roundtrip != base {
		t.Fatalf("binding JSON round trip: %v", err)
	}
	for _, malformed := range []string{
		`{}`,
		`null`,
		`{"version":1,"version":1}`,
		`{"version":1,"fs_uuid":[1],"tree_id":256,"subvolume_uuid":[2],"boot_id":[3]}`,
		`{"version":1,"fs_uuid":[1,null,0,0,0,0,0,0,0,0,0,0,0,0,0,0],"tree_id":256,"subvolume_uuid":[2,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0],"boot_id":[3,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]}`,
		`{"version":1,"fs_uuid":[1,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0],"tree_id":256,"subvolume_uuid":[2,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0],"boot_id":[3,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]}`,
	} {
		if err := json.Unmarshal([]byte(malformed), &roundtrip); err == nil {
			t.Fatalf("accepted malformed binding %s", malformed)
		}
	}
}

func TestDirectoryFDChecks(t *testing.T) {
	dir := t.TempDir()
	fd, err := unix.Open(dir, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		t.Fatal(err)
	}
	proof, err := Capture(fd)
	if err != nil {
		t.Fatal(err)
	}
	if err := proof.Check(fd, uint64(stat.Dev)); err != nil {
		t.Fatal(err)
	}
	if err := proof.Check(fd, uint64(stat.Dev)^1); err == nil {
		t.Fatal("accepted changed device in original boot")
	}
	if err := (Binding{}).Check(fd, uint64(stat.Dev)); err != nil {
		t.Fatal(err)
	}
	if err := (Binding{}).Check(fd, uint64(stat.Dev)^1); err == nil {
		t.Fatal("legacy device mismatch accepted")
	}
	if err := (Binding{Version: 1}).Check(fd, uint64(stat.Dev)); err == nil {
		t.Fatal("partial proof accepted")
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	linkFD, err := unix.Open(link, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(linkFD)
	if _, err := Capture(linkFD); err == nil {
		t.Fatal("symlink descriptor accepted")
	}
	if err := (Binding{}).Check(linkFD, uint64(stat.Dev)); err == nil {
		t.Fatal("symlink descriptor accepted by legacy check")
	}
	if _, err := Capture(-1); err == nil {
		t.Fatal("invalid descriptor accepted")
	}
}

// Snapshot creation is restricted to an explicitly supplied isolated Btrfs
// scratch directory and a process with CAP_SYS_ADMIN to permit cleanup.
func TestBtrfsSnapshotIdentity(t *testing.T) {
	scratch := os.Getenv("HOUFENG_RECOVERYFS_BTRFS_SCRATCH")
	if scratch == "" {
		t.Skip("isolated Btrfs scratch directory not supplied")
	}
	if !filepath.IsAbs(scratch) || filepath.Clean(scratch) != scratch {
		t.Fatal("Btrfs scratch directory must be an absolute clean path")
	}
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var caps [2]unix.CapUserData
	if err := unix.Capget(&header, &caps[0]); err != nil {
		t.Fatal(err)
	}
	if caps[unix.CAP_SYS_ADMIN/32].Effective&(1<<uint(unix.CAP_SYS_ADMIN%32)) == 0 {
		t.Skip("CAP_SYS_ADMIN is required for the isolated snapshot fixture")
	}
	parent, err := unix.Open(scratch, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(parent)
	var fs unix.Statfs_t
	if err := unix.Fstatfs(parent, &fs); err != nil {
		t.Fatal(err)
	}
	if uint64(fs.Type) != uint64(unix.BTRFS_SUPER_MAGIC) {
		t.Fatal("scratch directory is not on Btrfs")
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		t.Fatal(err)
	}
	name := "recoveryfs-test-" + hex.EncodeToString(nonce[:])
	if err := unix.Mkdirat(parent, name, 0700); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := unix.Unlinkat(parent, name, unix.AT_REMOVEDIR); err != nil {
			t.Errorf("remove empty scratch fixture %s: %v", name, err)
		}
	}()
	fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	removeSubvolume := func(name string) {
		if err := unix.Unlinkat(fd, name, unix.AT_REMOVEDIR); err != nil {
			var a [4096]byte
			copy(a[8:], name)
			if ioctlErr := ioctl(fd, 0x5000940f, unsafe.Pointer(&a[0])); ioctlErr != nil {
				t.Errorf("remove %s subvolume: rmdir: %v; ioctl: %v", name, err, ioctlErr)
			}
		}
	}
	var args [4096]byte
	copy(args[8:], "source")
	if err := ioctl(fd, 0x5000940e, unsafe.Pointer(&args[0])); err != nil {
		t.Fatalf("create source subvolume: %v", err)
	}
	defer removeSubvolume("source")
	source, err := unix.Openat(fd, "source", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(source)
	var snapArgs [4096]byte
	binary.NativeEndian.PutUint64(snapArgs[:8], uint64(source))
	copy(snapArgs[8:], "snapshot")
	if err := ioctl(fd, 0x50009401, unsafe.Pointer(&snapArgs[0])); err != nil {
		t.Fatalf("create snapshot: %v", err)
	}
	defer removeSubvolume("snapshot")
	snapshot, err := unix.Openat(fd, "snapshot", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(snapshot)
	original, err := Capture(source)
	if err != nil {
		t.Fatal(err)
	}
	copyProof, err := Capture(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if !original.Valid() || !copyProof.Valid() || original.FSUUID != copyProof.FSUUID || original.TreeID == copyProof.TreeID || original.SubvolumeUUID == copyProof.SubvolumeUUID {
		t.Fatalf("snapshot identities not distinct: %+v %+v", original, copyProof)
	}
	var st unix.Stat_t
	if err := unix.Fstat(snapshot, &st); err != nil {
		t.Fatal(err)
	}
	if err := original.Check(snapshot, uint64(st.Dev)); err == nil {
		t.Fatal("snapshot accepted as original")
	}
}
