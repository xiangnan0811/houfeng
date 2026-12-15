//go:build linux

package deploy

import (
	"strings"
	"testing"
)

func TestSourceBackupTemporaryDigestBindsCaptureAndSurvivesAddressChange(t *testing.T) {
	request := SourceBackupRequest{Fence: ComposeOfflineFenceRequest{RecoveryID: "first"}, Purpose: "backup"}
	fence := ComposeOfflineFence{RecoveryID: "first", DatabaseContainerID: strings.Repeat("a", 64), MaintenanceNetworkID: strings.Repeat("b", 64), DatabaseAddress: "172.20.0.2"}
	fence.InventoryDigest[0] = 1
	original, err := sourceBackupTemporaryDigest(strings.Repeat("c", 64), fence, request)
	if err != nil {
		t.Fatal(err)
	}
	fence.DatabaseAddress = "172.20.0.3"
	replay, err := sourceBackupTemporaryDigest(strings.Repeat("c", 64), fence, request)
	if err != nil || replay != original {
		t.Fatal("the same fence did not retain its digest")
	}
	request.Fence.RecoveryID = "second"
	changed, err := sourceBackupTemporaryDigest(strings.Repeat("c", 64), fence, request)
	if err != nil || changed == original {
		t.Fatal("a different capture reused the stopped-writer digest")
	}
}
