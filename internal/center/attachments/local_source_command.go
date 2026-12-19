package attachments

import (
	"bytes"
	"encoding/json"
	"reflect"

	"github.com/google/uuid"

	"houfeng/internal/center/recoveryfs"
)

// DecodeSourceRecoveryLocalCommand authenticates the immutable source recovery
// command against its current namespace and incarnation rows. Admission is
// mutable and is deliberately not part of the command.
func DecodeSourceRecoveryLocalCommand(command []byte, row LocalNamespace) (LocalNamespace, error) {
	var recorded LocalNamespace
	if row.SourceRecoveryID == nil || *row.SourceRecoveryID == "" || json.Unmarshal(command, &recorded) != nil {
		return LocalNamespace{}, ErrLocalIdentityChanged
	}
	canonical, err := json.Marshal(recorded)
	if err != nil || !bytes.Equal(command, canonical) || (recorded.Btrfs != (recoveryfs.Binding{}) && !recorded.Btrfs.Valid()) {
		return LocalNamespace{}, ErrLocalIdentityChanged
	}
	if recorded.Btrfs.Valid() {
		boot, err := uuid.Parse(recorded.BootID)
		if err != nil || [16]byte(boot) != recorded.Btrfs.BootID {
			return LocalNamespace{}, ErrLocalIdentityChanged
		}
	}
	row.AdmissionState = ""
	row.Btrfs = recorded.Btrfs
	if !reflect.DeepEqual(recorded, row) {
		return LocalNamespace{}, ErrLocalIdentityChanged
	}
	return recorded, nil
}
