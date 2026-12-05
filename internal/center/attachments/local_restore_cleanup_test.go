package attachments

import (
	"errors"
	"strings"
	"testing"
)

func TestLocalCleanupInventoryRequiresRestoreProvenance(t *testing.T) {
	namespace, oldIncarnation, newIncarnation := "namespace", "old", "new"
	id, temporary := "rwo_"+strings.Repeat("a", 32), "sha256/.blob-tmp-rwo_"+strings.Repeat("a", 32)
	key := "sha256/" + strings.Repeat("1", 64)
	snapshot := LocalCleanupSnapshot{
		Task:        LocalCleanupTask{NamespaceID: namespace, IncarnationID: newIncarnation, Key: key},
		Obligations: []WriteObligation{{ID: id, NamespaceID: &namespace, IncarnationID: &oldIncarnation, Key: key, TemporaryKey: &temporary}},
	}
	if _, err := localCleanupInventoryDigest(snapshot); !errors.Is(err, ErrLocalIdentityChanged) {
		t.Fatalf("old incarnation accepted without provenance: %v", err)
	}
	snapshot.Obligations[0].RestoreID = &newIncarnation
	if _, err := localCleanupInventoryDigest(snapshot); err != nil {
		t.Fatalf("matching restore provenance rejected: %v", err)
	}
	operation := "purge"
	snapshot.Task.OperationID = &operation
	if _, err := localCleanupInventoryDigest(snapshot); !errors.Is(err, ErrLocalIdentityChanged) {
		t.Fatalf("ordinary restore provenance authorized purge: %v", err)
	}
}
