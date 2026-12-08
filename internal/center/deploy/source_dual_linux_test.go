//go:build linux

package deploy

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"houfeng/internal/center/recordauthority"
	"houfeng/internal/center/recordplatform"
)

func TestSourceDualAuthorityPreviewUsesDurableActivation(t *testing.T) {
	root := filepath.Join(t.TempDir(), "authority")
	durable, err := recordauthority.CreateComposeState(root)
	if err != nil {
		t.Fatal(err)
	}
	activation, err := durable.ActivationCommand.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sourceDualPreviewAuthority(root, string(durable.DeploymentID)); err == nil {
		t.Fatal("accepted an absent activation receipt")
	}
	receipt := recordplatform.ProjectionCASReceiptDigestV1(activation)
	if err := recordauthority.PersistActivationReceipt(root, durable, receipt[:]); err != nil {
		t.Fatal(err)
	}
	preview, err := sourceDualPreviewAuthority(root, string(durable.DeploymentID))
	if err != nil || preview.MembershipVersion != 2 || preview.MembershipRotation == nil ||
		preview.ActivationCommand != durable.ActivationCommand || preview.DatabasePassword() != durable.DatabasePassword() {
		t.Fatalf("V1 durable state preview: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(root, "private", "membership-successor.json")); !os.IsNotExist(err) {
		t.Fatalf("preview published a successor: %v", err)
	}
	if _, err := sourceDualPreviewAuthority(root, "another-deployment"); err == nil {
		t.Fatal("accepted a different sealed deployment")
	}
	prepared, err := recordauthority.PrepareComposeMembershipV2(root)
	if err != nil || !sameVerifiedComposeAuthorityState(preview, prepared) {
		t.Fatalf("published successor differs from preview: %v", err)
	}
	replay, err := sourceDualPreviewAuthority(root, string(durable.DeploymentID))
	if err != nil || !sameVerifiedComposeAuthorityState(replay, prepared) {
		t.Fatalf("durable V2 replay differs from signed successor: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "private", "membership-successor.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := sourceDualPreviewAuthority(root, string(durable.DeploymentID)); err == nil {
		t.Fatal("accepted a corrupted durable successor")
	}
}

func TestSourceDualAuthorityPreviewRejectsInvalidReceipt(t *testing.T) {
	root := filepath.Join(t.TempDir(), "authority")
	durable, err := recordauthority.CreateComposeState(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "private", "activation-receipt.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := sourceDualPreviewAuthority(root, string(durable.DeploymentID)); err == nil {
		t.Fatal("accepted an invalid activation receipt")
	}
	if _, err := os.Lstat(filepath.Join(root, "private", "membership-successor.json")); !os.IsNotExist(err) {
		t.Fatalf("rejected preview published a successor: %v", err)
	}
}

func TestSourceDualTargetImmutableAndPrivate(t *testing.T) {
	config, dir := launchIntentTestDirectory(t)
	target := sourceDualTarget{Version: 1, RecoveryID: "rid", ImageID: "sha256:one", Center: []byte("center"), Processor: []byte("processor"), Rotation: []byte("rotation"), Revision: 3}
	body, err := json.Marshal(target)
	if err != nil {
		t.Fatal(err)
	}
	if err := sourceDualPublishTarget(dir, config, target, body); err != nil {
		t.Fatal(err)
	}
	got, actual, exists, err := sourceDualReadTarget(dir, "rid")
	if err != nil || !exists || !bytes.Equal(actual, body) || got.ImageID != target.ImageID {
		t.Fatalf("target read: exists=%v err=%v", exists, err)
	}
	changed := target
	changed.ImageID = "sha256:other"
	changedBody, err := json.Marshal(changed)
	if err != nil {
		t.Fatal(err)
	}
	if err := sourceDualPublishTarget(dir, config, changed, changedBody); err == nil {
		t.Fatal("replaced the approved target")
	}
	_, actual, exists, err = sourceDualReadTarget(dir, "rid")
	if err != nil || !exists || !bytes.Equal(actual, body) {
		t.Fatalf("original target changed: exists=%v err=%v", exists, err)
	}
	_, _, exists, err = sourceDualReadTarget(dir, "other")
	if err != nil || exists {
		t.Fatalf("target leaked to another RID: exists=%v err=%v", exists, err)
	}
	path := filepath.Join(filepath.Dir(config), "fences", "rid.dual-target")
	if err := os.Link(path, filepath.Join(filepath.Dir(path), "other-link")); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := sourceDualReadTarget(dir, "rid"); err == nil {
		t.Fatal("accepted multiply linked target")
	}
}

func TestSourceDualTargetRejectsNoncanonical(t *testing.T) {
	config, dir := launchIntentTestDirectory(t)
	path := filepath.Join(filepath.Dir(config), "fences", "rid.dual-target")
	if err := os.WriteFile(path, []byte("{\"version\":1,\"recovery_id\":\"rid\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := sourceDualReadTarget(dir, "rid"); err == nil {
		t.Fatal("accepted noncanonical target")
	}
}

func TestSourceDualAdminArchiveBindsExecutable(t *testing.T) {
	name := "houfeng-record-platform-admin"
	body := []byte("approved admin bytes")
	archive := sourceLaunchTestArchive(t, []*tar.Header{{Name: name, Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(body))}}, [][]byte{body})
	digest, err := sourceLaunchArchiveDigest(bytes.NewReader(archive), name, true)
	if err != nil || digest != sha256.Sum256(body) {
		t.Fatalf("admin digest = %x, error = %v", digest, err)
	}
	if _, err := sourceLaunchArchiveDigest(bytes.NewReader(archive), "houfeng-center", true); err == nil {
		t.Fatal("accepted admin bytes as center")
	}
}
