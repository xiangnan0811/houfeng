//go:build linux

package deploy

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"houfeng/internal/center/sourceretirement"
)

func launchIntentTestDirectory(t *testing.T) (string, int) {
	t.Helper()
	root := t.TempDir()
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(root, "source-authority.json")
	dir, err := fenceJournalDir(config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { unix.Close(dir) })
	return config, dir
}

func TestSourceLaunchIntentDurableExactReplay(t *testing.T) {
	config, dir := launchIntentTestDirectory(t)
	intent := sourceLaunchIntent{Version: 1, Request: ComposeOfflineFenceRequest{RecoveryID: "rid_1", Project: "project", ControlConfigPath: config}, InventorySHA256: strings.Repeat("a", 64), MaintenanceNetworkID: strings.Repeat("b", 64), DeploymentID: "deployment"}
	if err := sourceLaunchPersist(dir, config, intent, nil, false); err != nil {
		t.Fatal(err)
	}
	got, body, exists, err := readSourceLaunchIntent(dir, "rid_1")
	if err != nil || !exists || got.DeploymentID != intent.DeploymentID {
		t.Fatalf("read intent: exists=%v err=%v", exists, err)
	}
	if err := sourceLaunchPersist(dir, config, intent, body, true); err != nil {
		t.Fatalf("exact replay: %v", err)
	}
	changed := intent
	changed.DeploymentID = "other"
	if err := sourceLaunchPersist(dir, config, changed, body, true); err == nil {
		t.Fatal("accepted a different deployment")
	}
	changed = intent
	changed.MaintenanceNetworkID = strings.Repeat("c", 64)
	if err := sourceLaunchPersist(dir, config, changed, body, true); err == nil {
		t.Fatal("accepted a different network")
	}
	changed = intent
	changed.APPIdentity = sourceretirement.DomainIdentity{ID: "another-app"}
	if err := sourceLaunchPersist(dir, config, changed, body, true); err == nil {
		t.Fatal("accepted a different APP identity")
	}
	changed = intent
	changed.Predecessor.CenterBinding = []byte("another binding")
	if err := sourceLaunchPersist(dir, config, changed, body, true); err == nil {
		t.Fatal("accepted a different predecessor")
	}
	changed = intent
	changed.Target.ImageID = "another-image"
	if err := sourceLaunchPersist(dir, config, changed, body, true); err == nil {
		t.Fatal("accepted a different image")
	}
	changed = intent
	changed.Target.Inode++
	if err := sourceLaunchPersist(dir, config, changed, body, true); err == nil {
		t.Fatal("accepted a different publication directory")
	}
	if err := sourceLaunchPersist(dir, config, intent, nil, false); err == nil {
		t.Fatal("replaced an existing intent")
	}
	_, _, exists, err = readSourceLaunchIntent(dir, "rid_2")
	if err != nil || exists {
		t.Fatalf("different RID inherited intent: exists=%v err=%v", exists, err)
	}
	info, err := os.Stat(filepath.Join(filepath.Dir(config), "fences", "rid_1.launch-intent"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("intent protection: %v, %v", info, err)
	}
}

func TestSourceLaunchIntentRejectsUnsafeAndNoncanonicalFiles(t *testing.T) {
	config, dir := launchIntentTestDirectory(t)
	path := filepath.Join(filepath.Dir(config), "fences", "rid.launch-intent")
	if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := readSourceLaunchIntent(dir, "rid"); err == nil {
		t.Fatal("accepted noncanonical intent")
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := readSourceLaunchIntent(dir, "rid"); err == nil {
		t.Fatal("accepted unprotected intent")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(config, path); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := readSourceLaunchIntent(dir, "rid"); err == nil {
		t.Fatal("accepted a symlink")
	}
}

func TestSourceLaunchIntentDoesNotBackfillOldEnrollment(t *testing.T) {
	config, dir := launchIntentTestDirectory(t)
	r := ComposeOfflineFenceRequest{RecoveryID: "old", ControlConfigPath: config}
	if err := captureSourceLaunchIntent(context.Background(), r, SourceMaintenanceConfig{}, -1, ComposeOfflineFence{}, nil, sourceretirement.DomainIdentity{}, "", false); err != nil {
		t.Fatal(err)
	}
	if _, _, exists, err := readSourceLaunchIntent(dir, "old"); err != nil || exists {
		t.Fatalf("old enrollment gained intent: exists=%v err=%v", exists, err)
	}
	intent := sourceLaunchIntent{Version: 1, Request: r}
	if err := sourceLaunchPersist(dir, config, intent, nil, false); err != nil {
		t.Fatal(err)
	}
	if err := captureSourceLaunchIntent(context.Background(), r, SourceMaintenanceConfig{}, -1, ComposeOfflineFence{}, nil, sourceretirement.DomainIdentity{}, "", false); err == nil {
		t.Fatal("existing intent fell back to old enrollment-only behavior")
	}
}

func TestSourceLaunchIntentHeaderRejectsChangedBindings(t *testing.T) {
	work := "/srv/houfeng"
	r := ComposeOfflineFenceRequest{RecoveryID: "rid", Project: "project", WorkingDirectory: work, DatabaseContainerID: strings.Repeat("a", 64), ControlConfigPath: filepath.Join(work, "maintenance", "source", "source-authority.json")}
	cfg := SourceMaintenanceConfig{portableGuard: true, Witness: sourceretirement.DomainIdentity{ID: "witness"}}
	result := ComposeOfflineFence{RecoveryID: r.RecoveryID, DatabaseContainerID: r.DatabaseContainerID, MaintenanceNetworkID: strings.Repeat("b", 64)}
	intent := sourceLaunchIntent{
		Version: 1, Request: r, GuardIdentity: cfg.GuardIdentity, WitnessIdentity: cfg.Witness,
		InventorySHA256: strings.Repeat("0", 64), MaintenanceNetworkID: result.MaintenanceNetworkID,
		APPIdentity: sourceretirement.DomainIdentity{ID: "app", SystemIdentifier: "1", DatabaseOID: 1, DatabaseName: "app", Epoch: 1}, DeploymentID: "deployment",
		Predecessor: sourceLaunchPredecessor{Revision: 1, ManifestSHA256: strings.Repeat("c", 64), ActivationReceiptSHA256: strings.Repeat("d", 64), RuntimeRole: composeRuntimeRole, WorkerRole: composeDeletionWorkerRole, Activation: []byte("activation"), CenterBinding: []byte("center"), ProcessorBinding: []byte("processor")},
		Target:      sourceLaunchTarget{ImageID: "sha256:" + strings.Repeat("e", 64), CenterContainerID: strings.Repeat("f", 64), ProcessorContainerID: strings.Repeat("0", 64), Directory: filepath.Join(work, "data", "center-config"), Destination: sourceLaunchDestination, Inode: 1},
	}
	if !sourceLaunchIntentHeaderValid(intent, r, cfg, result) {
		t.Fatal("valid sealed header rejected")
	}
	tests := []struct {
		name string
		edit func(*sourceLaunchIntent)
	}{
		{"request", func(i *sourceLaunchIntent) { i.Request.Project = "other" }},
		{"guard", func(i *sourceLaunchIntent) { i.GuardIdentity.FileInode++ }},
		{"witness", func(i *sourceLaunchIntent) { i.WitnessIdentity.ID = "other" }},
		{"inventory", func(i *sourceLaunchIntent) { i.InventorySHA256 = strings.Repeat("1", 64) }},
		{"network", func(i *sourceLaunchIntent) { i.MaintenanceNetworkID = strings.Repeat("1", 64) }},
		{"missing app identity", func(i *sourceLaunchIntent) { i.APPIdentity = sourceretirement.DomainIdentity{} }},
		{"missing predecessor", func(i *sourceLaunchIntent) { i.Predecessor.CenterBinding = nil }},
		{"missing target", func(i *sourceLaunchIntent) { i.Target.Inode = 0 }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			changed := intent
			tc.edit(&changed)
			if sourceLaunchIntentHeaderValid(changed, r, cfg, result) {
				t.Fatal("accepted changed or incomplete sealed header")
			}
		})
	}
}
