//go:build linux

package deploy

import (
	"bytes"
	"encoding/json"
	"testing"

	"houfeng/internal/center/recoveryfs"
)

func TestSourceRestorePreparedRootShape(t *testing.T) {
	proof := recoveryfs.Binding{Version: 1, FSUUID: [16]byte{1}, TreeID: 256, SubvolumeUUID: [16]byte{2}, BootID: [16]byte{3}}
	for _, tc := range []struct {
		name          string
		binding       recoveryfs.Binding
		device, inode uint64
		valid         bool
	}{
		{"legacy", recoveryfs.Binding{}, 0, 0, true},
		{"prepared", proof, 42, 101, true},
		{"missing inode", proof, 42, 0, false},
		{"missing device", proof, 0, 101, false},
		{"missing proof", recoveryfs.Binding{}, 42, 101, false},
		{"partial proof", recoveryfs.Binding{Version: 1}, 42, 101, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := sourceRestorePreparedRootValid(tc.binding, tc.device, tc.inode); got != tc.valid {
				t.Fatalf("valid = %v, want %v", got, tc.valid)
			}
		})
	}
}

func TestSourceRestoreLegacyExpectationEncoding(t *testing.T) {
	restore := SourceRestoreNamespaceExpectation{Version: 1, DeploymentID: "deployment", RecoveryRequest: json.RawMessage(`{"recovery_id":"id"}`), NamespaceID: "namespace", PreviousIncarnationID: "previous", PreviousRequestID: "old-request", IncarnationID: "successor", RequestID: "request"}
	encoded, err := json.Marshal(restore)
	if err != nil {
		t.Fatal(err)
	}
	want := []byte(`{"version":1,"deployment_id":"deployment","recovery_request":{"recovery_id":"id"},"namespace_id":"namespace","previous_incarnation_id":"previous","previous_request_id":"old-request","incarnation_id":"successor","request_id":"request"}`)
	if !bytes.Equal(encoded, want) {
		t.Fatalf("legacy restore encoding changed: %s", encoded)
	}
	target := sourceBackupRestoreTarget{PredecessorManifestSHA256: "manifest", InventorySHA256: "inventory"}
	encoded, err = json.Marshal(target)
	if err != nil {
		t.Fatal(err)
	}
	want = []byte(`{"target_application":{"id":"","system_identifier":"","database_oid":0,"database_name":"","epoch":0},"predecessor_manifest_sha256":"manifest","inventory_sha256":"inventory"}`)
	if !bytes.Equal(encoded, want) {
		t.Fatalf("legacy inspection encoding changed: %s", encoded)
	}
}
