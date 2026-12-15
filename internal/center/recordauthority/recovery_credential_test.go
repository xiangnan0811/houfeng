package recordauthority

import (
	"bytes"
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"houfeng/internal/center/recordplatform"
	"houfeng/internal/center/sourceretirement"
)

func TestComposeRecoveryCredentialPreservesMembershipAndRejectsTampering(t *testing.T) {
	root := copyHistoricalComposeFixture(t)
	base, err := PrepareComposeMembershipV2(root)
	if err != nil {
		t.Fatal(err)
	}
	command, err := base.MembershipRotation.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	rotationReceipt := recordplatform.ProjectionCASReceiptDigestV1(command)
	if err := PersistMembershipRotationReceipt(root, base, rotationReceipt[:]); err != nil {
		t.Fatal(err)
	}
	binding := ComposeRecoveryCredentialBinding{
		RecoveryID: "rid-alpha", Generation: 2,
		Application:         sourceretirement.DomainIdentity{ID: "rd-" + strings.Repeat("a", 64), SystemIdentifier: "17", DatabaseOID: 37, DatabaseName: "houfeng", Epoch: 2},
		Witness:             sourceretirement.DomainIdentity{ID: "rd-" + strings.Repeat("b", 64), SystemIdentifier: "21", DatabaseOID: 37, DatabaseName: "witness", Epoch: 1},
		ApplicationManifest: sha256.Sum256([]byte("successor manifest")),
		CredentialManifest:  sha256.Sum256([]byte("credential manifest")),
	}
	if err := PersistComposeRecoveryCredential(root, binding, base.DatabasePassword()); err == nil {
		t.Fatal("accepted reuse of the authority credential")
	}
	rotated := strings.Repeat("c", 64)
	for range 2 {
		if err := PersistComposeRecoveryCredential(root, binding, rotated); err != nil {
			t.Fatal(err)
		}
	}
	state, err := LoadComposeState(root)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := state.RecoveryCredentialBinding()
	if !ok || got != binding || state.DatabasePassword() != rotated || state.ActivationCommand != base.ActivationCommand || *state.MembershipRotation != *base.MembershipRotation {
		t.Fatal("wrong recovery credential or signed membership changed")
	}
	if err := VerifyActivationReceipt(root, state); err != nil {
		t.Fatal(err)
	}
	if err := VerifyMembershipRotationReceipt(root, state); err != nil {
		t.Fatal(err)
	}
	conflicting := binding
	conflicting.RecoveryID = "rid-foreign"
	if err := PersistComposeRecoveryCredential(root, conflicting, rotated); err == nil {
		t.Fatal("replaced a committed credential projection")
	}
	path := filepath.Join(root, "private", composeRecoveryCredentialFilename)
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	body = bytes.Replace(body, []byte(`"rid-alpha"`), []byte(`"rid-other"`), 1)
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadComposeState(root); err == nil {
		t.Fatal("opened a credential projection with a tampered RID")
	}
}
