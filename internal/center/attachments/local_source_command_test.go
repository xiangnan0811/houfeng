package attachments

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	"houfeng/internal/center/recoveryfs"
)

func TestDecodeSourceRecoveryLocalCommand(t *testing.T) {
	rid := "recovery-1"
	row := LocalNamespace{
		NamespaceID: "namespace", IncarnationID: "incarnation", RequestID: "request",
		RootPath: "/attachments", BootID: "01000000-0000-0000-0000-000000000000",
		Device: 42, RootInode: 10, DigestInode: 11, LocksInode: 12, MarkerInode: 13,
		OwnerUID: 10001, OwnerGID: 10001, MarkerDigest: "digest", MarkerNonce: "nonce",
		SourceRecoveryID: &rid, AdmissionState: "closed",
	}
	proof := recoveryfs.Binding{Version: 1, FSUUID: [16]byte{2}, TreeID: 256, SubvolumeUUID: [16]byte{3}, BootID: [16]byte{1}}
	for _, binding := range []recoveryfs.Binding{{}, proof} {
		commandRow := row
		commandRow.Btrfs = binding
		command, err := json.Marshal(commandRow)
		if err != nil {
			t.Fatal(err)
		}
		got, err := DecodeSourceRecoveryLocalCommand(command, row)
		if err != nil || got.Btrfs != binding {
			t.Fatalf("valid binding %v rejected: %v", binding.Valid(), err)
		}
		changed := row
		changed.Device++
		if _, err := DecodeSourceRecoveryLocalCommand(command, changed); !errors.Is(err, ErrLocalIdentityChanged) {
			t.Fatalf("mismatched registered device accepted: %v", err)
		}
		otherRID := "other-recovery"
		changed = row
		changed.SourceRecoveryID = &otherRID
		if _, err := DecodeSourceRecoveryLocalCommand(command, changed); !errors.Is(err, ErrLocalIdentityChanged) {
			t.Fatalf("mismatched recovery accepted: %v", err)
		}
		unknown := append(append([]byte(nil), command[:len(command)-1]...), []byte(`,"unknown":1}`)...)
		if _, err := DecodeSourceRecoveryLocalCommand(unknown, row); !errors.Is(err, ErrLocalIdentityChanged) {
			t.Fatalf("unknown field accepted: %v", err)
		}
		duplicate := append(append([]byte(nil), command[:len(command)-1]...), []byte(`,"device":42}`)...)
		if _, err := DecodeSourceRecoveryLocalCommand(duplicate, row); !errors.Is(err, ErrLocalIdentityChanged) {
			t.Fatalf("duplicate field accepted: %v", err)
		}
		if _, err := DecodeSourceRecoveryLocalCommand(append(bytes.Clone(command), '\n'), row); !errors.Is(err, ErrLocalIdentityChanged) {
			t.Fatalf("noncanonical command accepted: %v", err)
		}
	}
	for _, binding := range []recoveryfs.Binding{
		{Version: 1, FSUUID: [16]byte{2}},
		{Version: 1, FSUUID: [16]byte{2}, TreeID: 256, SubvolumeUUID: [16]byte{3}, BootID: [16]byte{9}},
	} {
		commandRow := row
		commandRow.Btrfs = binding
		command, err := json.Marshal(commandRow)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := DecodeSourceRecoveryLocalCommand(command, row); !errors.Is(err, ErrLocalIdentityChanged) {
			t.Fatalf("partial or mismatched boot binding accepted: %v", err)
		}
	}
}
