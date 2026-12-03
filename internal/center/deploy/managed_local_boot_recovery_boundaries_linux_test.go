//go:build linux

package deploy

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"houfeng/internal/center/attachments"
)

func TestManagedBootReadyInvalidationBoundary(t *testing.T) {
	for _, tc := range []struct {
		name       string
		managed    bool
		phase      string
		exact      bool
		invalidate bool
	}{
		{"active successor", true, "ACTIVE", false, true},
		{"active even if old seal matches", true, "ACTIVE", true, true},
		{"ready with stale seal", true, "COMMITTED_READY_FOR_RESTART", false, true},
		{"ready exact replay", true, "COMMITTED_READY_FOR_RESTART", true, false},
		{"unmanaged operation", false, "ACTIVE", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ordinaryManagedBootReadyNeedsInvalidation(tc.managed, tc.phase, tc.exact); got != tc.invalidate {
				t.Fatalf("invalidate = %t, want %t", got, tc.invalidate)
			}
		})
	}

	if os.Getuid() != 0 || os.Geteuid() != 0 {
		t.Skip("requires root-owned protected paths")
	}
	dir, err := os.MkdirTemp("/run", "houfeng-ready-boundary-")
	if err != nil {
		t.Skipf("protected test root unavailable: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	ready := managedTestReadyBytes(t, fd)
	if err := ordinaryWriteManagedBootFile(fd, "ready.json", ready, false); err != nil {
		t.Fatal(err)
	}
	if err := ordinaryWriteManagedBootFile(fd, "admission.json", []byte("retained admission\n"), false); err != nil {
		t.Fatal(err)
	}
	if _, err := attachments.ReadManagedLocalBootReady(filepath.Join(dir, "ready.json")); err != nil {
		t.Fatalf("predecessor seal should be readable before activation: %v", err)
	}
	if err := ordinaryRemoveManagedBootReady(fd); err != nil {
		t.Fatalf("invalidate predecessor seal: %v", err)
	}
	if _, err := attachments.ReadManagedLocalBootReady(filepath.Join(dir, "ready.json")); err == nil {
		t.Fatal("predecessor seal remains readable after activation")
	}
	if err := ordinaryRemoveManagedBootReady(fd); err != nil {
		t.Fatalf("absent seal replay: %v", err)
	}
	body, present, err := ordinaryReadManagedBootFile(fd, "admission.json")
	if err != nil || !present || string(body) != "retained admission\n" {
		t.Fatal("invalidation changed the selected admission")
	}
}

func TestManagedHandoffCrashAndBootBoundary(t *testing.T) {
	if os.Getuid() != 0 || os.Geteuid() != 0 {
		t.Skip("requires root-owned protected paths")
	}
	dir, err := os.MkdirTemp("/run", "houfeng-handoff-")
	if err != nil {
		t.Skipf("protected test root unavailable: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	previous := ordinaryIntentLink{OperationID: "old", IntentSHA256: strings.Repeat("a", 64)}
	pending := []byte(`{"pending":"one"}`)
	handoff := ordinaryManagedHandoff{Version: 1, Previous: previous, Successor: ordinaryIntentLink{OperationID: "new", IntentSHA256: ordinaryDigestHex(pending)}}
	if _, err := ordinaryManagedPendingSelectedAt(fd, previous, pending, "new"); err == nil {
		t.Fatal("missing seal and handoff selected a pending operation")
	}
	ready := managedTestReadyBytes(t, fd)
	if err := ordinaryWriteManagedReady(fd, "old", ready); err != nil {
		t.Fatal(err)
	}
	if selected, err := ordinaryManagedPendingSelectedAt(fd, previous, pending, "new"); err != nil || selected {
		t.Fatalf("unselected pending operation: selected=%t err=%v", selected, err)
	}
	if selected, err := ordinarySelectManagedHandoff(fd, handoff, true); err != nil || !selected {
		t.Fatalf("publish handoff: selected=%t err=%v", selected, err)
	}
	body, present, err := ordinaryReadManagedBootFile(fd, "handoff-old.json")
	expected := `{"version":1,"previous":{"operation_id":"old","intent_sha256":"` + previous.IntentSHA256 + `"},"successor":{"operation_id":"new","intent_sha256":"` + handoff.Successor.IntentSHA256 + `"}}` + "\n"
	if err != nil || !present || string(body) != expected {
		t.Fatalf("handoff bytes: %q, present=%t err=%v", body, present, err)
	}
	if selected, err := ordinaryManagedPendingSelectedAt(fd, previous, pending, "new"); err != nil || !selected {
		t.Fatalf("exact recovery with surviving seal: selected=%t err=%v", selected, err)
	}
	if err := ordinaryWriteManagedReady(fd, "old", ready); err == nil {
		t.Fatal("predecessor reused its existing ready seal after handoff")
	}
	if err := ordinaryRequireNoManagedHandoff(fd, "old"); err == nil {
		t.Fatal("predecessor boot accepted its handoff")
	}
	other := handoff
	other.Successor.OperationID = "other"
	if _, err := ordinarySelectManagedHandoff(fd, other, true); err == nil {
		t.Fatal("different successor overwrote the handoff")
	}
	if _, err := ordinaryManagedPendingSelectedAt(fd, previous, []byte(`{"pending":"different"}`), "new"); err == nil {
		t.Fatal("different pending bytes were accepted")
	}
	if _, err := ordinaryManagedPendingSelectedAt(fd, previous, pending, "other"); err == nil {
		t.Fatal("different pending operation was accepted")
	}
	if selected, err := ordinarySelectManagedHandoff(fd, handoff, true); err != nil || !selected {
		t.Fatalf("exact handoff replay: selected=%t err=%v", selected, err)
	}
	if err := ordinaryRemoveManagedBootReady(fd); err != nil {
		t.Fatal(err)
	}
	if _, err := attachments.ReadManagedLocalBootReady(filepath.Join(dir, "ready.json")); err == nil {
		t.Fatal("predecessor retained its ready proof after revocation")
	}
	if selected, err := ordinaryManagedPendingSelectedAt(fd, previous, pending, "new"); err != nil || !selected {
		t.Fatalf("exact recovery after unlink: selected=%t err=%v", selected, err)
	}
	if err := ordinaryWriteManagedReady(fd, "old", ready); err == nil {
		t.Fatal("predecessor reissued its ready seal")
	}
	newReady := []byte(strings.Replace(string(ready), `"operation_id":"old"`, `"operation_id":"new"`, 1))
	if err := ordinaryWriteManagedReady(fd, "new", newReady); err != nil {
		t.Fatalf("selected successor could not publish ready: %v", err)
	}
	if err := ordinaryRequireNoManagedHandoff(fd, "new"); err != nil {
		t.Fatalf("predecessor handoff blocked successor boot: %v", err)
	}
	next := ordinaryManagedHandoff{Version: 1, Previous: handoff.Successor, Successor: ordinaryIntentLink{OperationID: "next", IntentSHA256: strings.Repeat("c", 64)}}
	if _, err := ordinarySelectManagedHandoff(fd, next, true); err != nil {
		t.Fatal(err)
	}
	if err := ordinaryRequireNoManagedHandoff(fd, "new"); err == nil {
		t.Fatal("successor boot remained open after its own handoff")
	}
	if err := ordinaryWriteManagedReady(fd, "new", newReady); err == nil {
		t.Fatal("successor reused ready after its own handoff")
	}
}

func managedTestReadyBytes(t *testing.T, fd int) []byte {
	t.Helper()
	var directory unix.Stat_t
	if err := unix.Fstat(fd, &directory); err != nil {
		t.Fatal(err)
	}
	return fmt.Appendf(nil, `{"version":1,"operation_id":"old","deployment_id":"dp-%s","admission_sha256":"%s","directory_device":%d,"directory_inode":%d}`+"\n", strings.Repeat("a", 64), strings.Repeat("b", 64), uint64(directory.Dev), directory.Ino)
}
