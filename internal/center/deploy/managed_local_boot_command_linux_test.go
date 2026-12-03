//go:build linux

package deploy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"houfeng/internal/center/attachments"
)

func TestManagedLocalBootUsesCommittedStagedSecrets(t *testing.T) {
	work := ordinaryBootstrapFixture(t)
	if err := os.Mkdir(filepath.Join(work, "maintenance"), 0700); err != nil {
		t.Fatal(err)
	}
	request := ordinaryUpgradeRequest{WorkingDirectory: work, OperationID: "boot-staged"}
	values := make([][]byte, len(ordinarySecretNames))
	identities := make([]ordinarySecretIdentity, len(values))
	for i := range values {
		values[i] = []byte(strings.Repeat(string(rune('a'+i)), 40))
		identities[i] = ordinarySecretIdentity{Size: int64(len(values[i])), SHA256: ordinaryDigestHex(values[i])}
	}
	commitment, err := ordinaryEnsureSecretCommitments(request, identities, ordinaryDigestHex([]byte("original environment")), true)
	if err != nil {
		t.Fatal(err)
	}
	intent := ordinaryUpgradeIntent{Request: request, SecretCommitmentSHA256: commitment}
	store := filepath.Join(work, "maintenance", "ordinary-secrets", request.OperationID)
	for _, index := range []int{0, 6} {
		path := filepath.Join(store, ordinarySecretNames[index])
		if err := os.WriteFile(path, values[index], 0444); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0444); err != nil {
			t.Fatal(err)
		}
	}
	password, err := managedLocalBootBootstrapSecret(intent)
	if err != nil || password != string(values[0]) {
		t.Fatalf("staged bootstrap rejected: %v", err)
	}
	for _, index := range []int{0, 6} {
		path := filepath.Join(store, ordinarySecretNames[index])
		if err := os.WriteFile(path, []byte(strings.Repeat("z", len(values[index]))), 0444); err != nil {
			t.Fatal(err)
		}
		if _, err := managedLocalBootBootstrapSecret(intent); err == nil {
			t.Fatalf("accepted changed staged secret %s", ordinarySecretNames[index])
		}
		if err := os.WriteFile(path, values[index], 0444); err != nil {
			t.Fatal(err)
		}
	}
	intent.SecretCommitmentSHA256 = strings.Repeat("0", 64)
	if _, err := managedLocalBootBootstrapSecret(intent); err == nil {
		t.Fatal("accepted a different commitment")
	}
}

func TestManagedLocalBootReadyReplayIsBoundToBootAndOperation(t *testing.T) {
	admission := attachments.ManagedLocalBootAdmission{
		Version: 1, OriginalBootID: "11111111-1111-4111-8111-111111111111",
		CurrentBootID: "22222222-2222-4222-8222-222222222222", MarkerSHA256: strings.Repeat("a", 64),
		NamespaceID: "33333333-3333-4333-8333-333333333333", IncarnationID: "44444444-4444-4444-8444-444444444444", RequestID: "55555555-5555-4555-8555-555555555555",
	}
	body, err := json.Marshal(admission)
	if err != nil {
		t.Fatal(err)
	}
	intent := ordinaryUpgradeIntent{Request: ordinaryUpgradeRequest{OperationID: "op_1"}, ManagedBoot: &ordinaryManagedBootBaseline{BootDirectoryDevice: 1, BootDirectoryInode: 2}}
	intent.Predecessor.DeploymentID = "dp-" + strings.Repeat("b", 64)
	ready := attachments.ManagedLocalBootReady{Version: 1, OperationID: intent.Request.OperationID, DeploymentID: intent.Predecessor.DeploymentID, AdmissionSHA256: ordinaryDigestHex(append(body, '\n')), DirectoryDevice: 1, DirectoryInode: 2}
	if !managedLocalBootAlreadyReady(intent, admission, ready, admission.CurrentBootID) {
		t.Fatal("exact current boot proof did not replay")
	}
	if managedLocalBootAlreadyReady(intent, admission, ready, admission.OriginalBootID) {
		t.Fatal("stale boot proof replayed")
	}
	ready.DirectoryInode++
	if managedLocalBootAlreadyReady(intent, admission, ready, admission.CurrentBootID) {
		t.Fatal("different directory proof replayed")
	}
	ready.DirectoryInode--
	ready.DirectoryDevice++
	if managedLocalBootAlreadyReady(intent, admission, ready, admission.CurrentBootID) {
		t.Fatal("different device proof replayed")
	}
	ready.DirectoryDevice--
	ready.OperationID = "op_2"
	if managedLocalBootAlreadyReady(intent, admission, ready, admission.CurrentBootID) {
		t.Fatal("different operation proof replayed")
	}
}
