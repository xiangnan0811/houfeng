//go:build linux

package composerecovery

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"houfeng/internal/center/recordbackup"
	"houfeng/internal/center/recoveryfs"
)

func TestSourceRestorePreparedBtrfsShapeAndLegacyEncoding(t *testing.T) {
	legacy := sourceRestorePrepared{Version: 1}
	body, err := json.Marshal(legacy)
	if err != nil || bytes.Contains(body, []byte(`"btrfs"`)) || !legacy.validIdentity() {
		t.Fatalf("legacy prepared identity changed: %s (%v)", body, err)
	}
	binding := recoveryfs.Binding{Version: 1, FSUUID: [16]byte{1}, TreeID: 5, BootID: [16]byte{2}}
	proof := sourceRestoreBtrfs{Binding: binding, Device: 10, DeploymentInode: 11, OperationInode: 12, AttachmentsInode: 13}
	p := sourceRestorePrepared{Version: 2, PostgresDevice: 10, PostgresInode: 14, Btrfs: proof}
	if !p.validIdentity() {
		t.Fatal("complete Btrfs identity rejected")
	}
	for _, changed := range []sourceRestorePrepared{
		{Version: 1, Btrfs: proof},
		{Version: 2, PostgresDevice: 10, PostgresInode: 14},
		{Version: 2, PostgresDevice: 11, PostgresInode: 14, Btrfs: proof},
		{Version: 2, PostgresDevice: 10, PostgresInode: 0, Btrfs: proof},
		{Version: 3, PostgresDevice: 10, PostgresInode: 14, Btrfs: proof},
	} {
		if changed.validIdentity() {
			t.Fatalf("accepted mixed or incomplete identity: %+v", changed)
		}
	}
}

func TestSourceRestoreInventoryTargetCarriesPreparedRoot(t *testing.T) {
	p := sourceRestorePrepared{Version: 1, Manifest: [32]byte{3}}
	p.Summary.Source.RecoveryInventorySHA256 = "inventory"
	legacy, err := json.Marshal(sourceRestoreInventoryTarget(p))
	if err != nil {
		t.Fatal(err)
	}
	previous, err := json.Marshal(struct {
		TargetApplication         recordbackup.ComposeSourceDomain `json:"target_application"`
		PredecessorManifestSHA256 string                           `json:"predecessor_manifest_sha256"`
		InventorySHA256           string                           `json:"inventory_sha256"`
	}{p.Application, hex.EncodeToString(p.Manifest[:]), p.Summary.Source.RecoveryInventorySHA256})
	if err != nil || !bytes.Equal(legacy, previous) {
		t.Fatalf("legacy inventory target bytes changed: %s, %v", legacy, err)
	}
	p.Version = 2
	p.Btrfs = sourceRestoreBtrfs{Binding: recoveryfs.Binding{Version: 1, FSUUID: [16]byte{1}, TreeID: 5, BootID: [16]byte{2}}, Device: 41, AttachmentsInode: 83}
	target := sourceRestoreInventoryTarget(p)
	if target.Btrfs != p.Btrfs.Binding || target.Device != 41 || target.RootInode != 83 {
		t.Fatalf("inventory target lost the prepared attachment identity: %+v", target)
	}
	body, err := json.Marshal(target)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Btrfs     recoveryfs.Binding `json:"btrfs"`
		Device    uint64             `json:"device"`
		RootInode uint64             `json:"root_inode"`
	}
	if err := json.Unmarshal(body, &wire); err != nil || wire.Btrfs != p.Btrfs.Binding || wire.Device != 41 || wire.RootInode != 83 {
		t.Fatalf("inventory target wire lost its proof: %s, %v", body, err)
	}
}

func TestSourceRestoreProtectedInventoryUsesOriginalDevice(t *testing.T) {
	root := t.TempDir()
	original := filepath.Join(root, "original")
	if err := os.WriteFile(original, []byte("content"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(original)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		t.Fatal(err)
	}
	live := uint64(st.Dev)
	if live == 0 {
		t.Skip("filesystem has zero device number")
	}
	p := sourceRestorePrepared{Btrfs: sourceRestoreBtrfs{Device: live + 1}}
	options := restoreInventoryOptions{protected: &p, liveDevice: live}
	var output bytes.Buffer
	var links sourceRestoreAttachmentLinks
	if err := restoreInventoryNode(t.Context(), f, "deployment/item", json.NewEncoder(&output), options, &links); err != nil {
		t.Fatal(err)
	}
	var entry restoreInventoryEntry
	if err := json.Unmarshal(bytes.TrimSpace(output.Bytes()), &entry); err != nil {
		t.Fatal(err)
	}
	if entry.Device != p.Btrfs.Device || entry.Inode != st.Ino {
		t.Fatalf("inventory did not retain original device and live inode: %+v", entry)
	}
	options.liveDevice = live + 1
	if _, err := f.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	if err := restoreInventoryNode(t.Context(), f, "deployment/item", json.NewEncoder(&output), options, &links); err == nil {
		t.Fatal("inventory accepted an entry from another live device")
	}
}

func TestSourceRestoreBtrfsRootsStayBound(t *testing.T) {
	p := sourceRestorePrepared{Version: 1, Target: filepath.Join(t.TempDir(), "target")}
	for _, path := range []string{filepath.Join(p.deployment(), "data", "postgres"), filepath.Join(p.deployment(), "data", "attachments")} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	var st unix.Stat_t
	if err := unix.Stat(filepath.Join(p.deployment(), "data", "postgres"), &st); err != nil {
		t.Fatal(err)
	}
	p.PostgresDevice, p.PostgresInode = uint64(st.Dev), st.Ino
	if err := sourceRestoreCaptureIdentity(&p); err != nil {
		t.Fatal(err)
	}
	if p.Version == 1 {
		t.Skip("test directory is not on Btrfs")
	}
	if err := p.checkBtrfsRoots(p.deployment()); err != nil {
		t.Fatalf("captured roots rejected: %v", err)
	}
	if err := p.checkInventoryDomain(t.Context(), p.deployment()); err != nil {
		t.Fatalf("captured inventory domain rejected: %v", err)
	}
	link := filepath.Join(p.deployment(), "outside")
	if err := os.Symlink("data", link); err != nil {
		t.Fatal(err)
	}
	if p.checkInventoryDomain(t.Context(), p.deployment()) == nil {
		t.Fatal("accepted symlink inside inventory")
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	wrongDevice := p
	wrongDevice.Btrfs.Device++
	wrongDevice.PostgresDevice++
	if wrongDevice.checkBtrfsRoots(p.deployment()) == nil {
		t.Fatal("accepted changed device on original boot")
	}
	wrongVolume := p
	wrongVolume.Btrfs.Binding.FSUUID[0] ^= 1
	if wrongVolume.checkBtrfsRoots(p.deployment()) == nil {
		t.Fatal("accepted different filesystem identity")
	}
	wrongSubvolume := p
	wrongSubvolume.Btrfs.Binding.TreeID++
	if wrongSubvolume.checkBtrfsRoots(p.deployment()) == nil {
		t.Fatal("accepted different subvolume identity")
	}
	attachments := filepath.Join(p.deployment(), "data", "attachments")
	if err := os.Rename(attachments, attachments+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(attachments, 0700); err != nil {
		t.Fatal(err)
	}
	if p.checkBtrfsRoots(p.deployment()) == nil {
		t.Fatal("accepted a replacement attachment root")
	}
}

func TestSourceRestoreOpenDirectoryRejectsSymlinkAncestor(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "real"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	if f, _, err := sourceRestoreOpenDirectory(filepath.Join(root, "alias")); err == nil {
		f.Close()
		t.Fatal("accepted symlink directory")
	}
}
