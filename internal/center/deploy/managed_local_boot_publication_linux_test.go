//go:build linux

package deploy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"houfeng/internal/center/attachments"
)

func TestManagedBootAdmissionPublication(t *testing.T) {
	if os.Getuid() != 0 || os.Geteuid() != 0 {
		t.Skip("requires root-owned protected paths")
	}
	parent, err := os.MkdirTemp("/run", "houfeng-boot-test-")
	if err != nil {
		t.Skipf("protected test root unavailable: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(parent) })
	dir := filepath.Join(parent, "ordinary-boot")
	boot, err := attachments.LiveLocalBootID()
	if err != nil {
		t.Fatal(err)
	}
	oldBoot := "10000000-0000-0000-0000-000000000001"
	if oldBoot == boot {
		oldBoot = "50000000-0000-0000-0000-000000000005"
	}
	first := attachments.ManagedLocalBootAdmission{Version: 1, OriginalBootID: oldBoot, CurrentBootID: oldBoot, MarkerSHA256: strings.Repeat("a", 64), NamespaceID: "20000000-0000-0000-0000-000000000002", IncarnationID: "30000000-0000-0000-0000-000000000003", RequestID: "40000000-0000-0000-0000-000000000004"}
	if err := ordinaryPublishManagedBootAdmission(dir, first); err != nil {
		t.Fatal(err)
	}
	if err := ordinaryPublishManagedBootAdmission(dir, first); err != nil {
		t.Fatalf("exact replay: %v", err)
	}
	second := first
	second.CurrentBootID = boot
	changed := second
	changed.NamespaceID = "60000000-0000-0000-0000-000000000006"
	if err := ordinaryPublishManagedBootAdmission(dir, changed); err == nil {
		t.Fatal("accepted a different namespace lineage")
	}
	if err := ordinaryPublishManagedBootAdmission(dir, second); err != nil {
		t.Fatalf("new boot: %v", err)
	}
	if err := ordinaryPublishManagedBootAdmission(dir, second); err != nil {
		t.Fatalf("new boot replay: %v", err)
	}
	if err := ordinaryPublishManagedBootAdmission(dir, first); err == nil {
		t.Fatal("accepted stale boot rollback")
	}
	got, err := attachments.ReadManagedLocalBootAdmission(filepath.Join(dir, "admission.json"))
	if err != nil || got != second {
		t.Fatalf("selected admission: %+v, %v", got, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "admission.json" {
		t.Fatalf("unexpected publication files: %v, %v", entries, err)
	}
}
