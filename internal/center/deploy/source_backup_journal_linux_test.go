//go:build linux

package deploy

import (
	"context"
	"strings"
	"testing"
)

func TestSourceBackupJournalExactReplay(t *testing.T) {
	work := ordinaryBootstrapFixture(t)
	err := ordinaryWithControllerLock(context.Background(), work, func() error {
		journal, err := openSourceBackupJournal(work, "capture-1")
		if err != nil {
			return err
		}
		defer journal.close()
		request := ComposeOfflineFenceRequest{RecoveryID: "capture-1", Project: "project", WorkingDirectory: work, DatabaseContainerID: strings.Repeat("a", 64), ControlConfigPath: work + "/maintenance/source/source-authority.json"}
		guard := MaintenanceGuardIdentity{DirectoryInode: 7, FileInode: 8}
		guard.Nonce[0] = 1
		original := fenceJournal{Version: 1, Request: request, GuardIdentity: &guard, Containers: []fenceContainer{{ID: request.DatabaseContainerID}}}
		if err := journal.publishJournal(original); err != nil {
			return err
		}
		if err := journal.publishJournal(original); err != nil {
			return err
		}
		got, exists, err := journal.readJournal(request, &guard)
		if err != nil || !exists || got.Request != request {
			t.Fatal("exact capture journal did not replay")
		}
		changed := request
		changed.DatabaseContainerID = strings.Repeat("b", 64)
		if _, _, err := journal.readJournal(changed, &guard); err == nil {
			t.Fatal("capture journal accepted a different database")
		}
		receipt := fenceNetworkReceipt{Version: 1, RecoveryID: request.RecoveryID, NetworkID: strings.Repeat("c", 64)}
		if err := journal.publishReceipt(receipt); err != nil {
			return err
		}
		if _, _, err := journal.readReceipt("other-capture"); err == nil {
			t.Fatal("capture journal accepted another capture's network")
		}
		return journal.sync()
	})
	if err != nil {
		t.Fatal(err)
	}
}
