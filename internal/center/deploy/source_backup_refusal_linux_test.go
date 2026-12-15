//go:build linux

package deploy

import (
	"context"
	"strings"
	"testing"
)

func TestSourceBackupRefusalJournalReplay(t *testing.T) {
	work := ordinaryBootstrapFixture(t)
	err := ordinaryWithControllerLock(context.Background(), work, func() error {
		journal, err := openSourceBackupJournal(work, "refusal-replay")
		if err != nil {
			return err
		}
		defer journal.close()
		request := SourceBackupRequest{Fence: ComposeOfflineFenceRequest{RecoveryID: "refusal-replay", DatabaseContainerID: strings.Repeat("a", 64)}, Purpose: "final_transfer"}
		intent := sourceBackupIntent{Request: request}
		fence := ComposeOfflineFence{RecoveryID: request.Fence.RecoveryID, DatabaseContainerID: request.Fence.DatabaseContainerID, MaintenanceNetworkID: strings.Repeat("b", 64), DatabaseAddress: "172.20.0.2"}
		fence.InventoryDigest[0] = 1
		intentDigest := strings.Repeat("c", 64)
		digest, err := sourceBackupTemporaryDigest(intentDigest, fence, request)
		if err != nil {
			return err
		}
		temporary := sourceBackupFenceRecord{Version: 1, IntentSHA256: intentDigest, Fence: fence, StoppedWriterDigest: digest}
		refusal := temporary
		refusal.Reason = "unsupported_recovery_obligation"
		// A crash between these durable records must replay the same decision.
		if sourceBackupPublishFenceRecord(journal, "temporary.json", temporary) != nil || sourceBackupPublishFenceRecord(journal, "refused.json", refusal) != nil {
			t.Fatal("cannot publish interrupted refusal fixture")
		}
		if got, resuming, resumed, err := sourceBackupRefusalRecords(journal, intent, intentDigest); err != nil || got != temporary || resuming || resumed {
			t.Fatal("refusal without resuming record was not accepted")
		}
		fence.DatabaseAddress = "172.20.0.3"
		got, err := sourceBackupRecordRefusal(intent, intentDigest, journal, fence)
		if err != nil || got != temporary {
			t.Fatal("refusal replay did not retain the exact original record")
		}
		resuming, ok, err := sourceBackupReadFenceRecord(journal, "resuming.json", intentDigest)
		if err != nil || !ok || resuming != temporary {
			t.Fatal("refusal did not durably record exact resumption")
		}
		if got, resuming, resumed, err := sourceBackupRefusalRecords(journal, intent, intentDigest); err != nil || got != temporary || !resuming || resumed {
			t.Fatal("refusal with resuming record was not accepted")
		}
		if _, err := sourceBackupRecordRefusal(intent, intentDigest, journal, fence); err != nil {
			t.Fatal("exact refusal replay failed")
		}
		changed := fence
		changed.DatabaseContainerID = strings.Repeat("d", 64)
		if _, err := sourceBackupRecordRefusal(intent, intentDigest, journal, changed); err == nil {
			t.Fatal("refusal accepted a different predecessor")
		}
		if sourceBackupPublishFenceRecord(journal, "resumed.json", temporary) != nil {
			t.Fatal("cannot publish completed resumption")
		}
		if got, resuming, resumed, err := sourceBackupRefusalRecords(journal, intent, intentDigest); err != nil || got != temporary || !resuming || !resumed {
			t.Fatal("completed refusal record was not accepted")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSourceBackupRefusalBackupReplay(t *testing.T) {
	work := ordinaryBootstrapFixture(t)
	err := ordinaryWithControllerLock(context.Background(), work, func() error {
		j, err := openSourceBackupJournal(work, "backup-refusal")
		if err != nil {
			return err
		}
		defer j.close()
		request := SourceBackupRequest{Fence: ComposeOfflineFenceRequest{RecoveryID: "backup-refusal", DatabaseContainerID: strings.Repeat("a", 64)}, Purpose: "backup"}
		intent := sourceBackupIntent{Request: request}
		fence := ComposeOfflineFence{RecoveryID: request.Fence.RecoveryID, DatabaseContainerID: request.Fence.DatabaseContainerID, MaintenanceNetworkID: strings.Repeat("b", 64)}
		intentDigest := strings.Repeat("c", 64)
		temporary, err := sourceBackupRecordRefusal(intent, intentDigest, j, fence)
		if err != nil {
			t.Fatalf("backup refusal could not be recorded: %v", err)
		}
		got, resuming, resumed, err := sourceBackupRefusalRecords(j, intent, intentDigest)
		if err != nil || got != temporary || !resuming || resumed {
			t.Fatal("backup refusal could not resume its exact recorded fence")
		}
		if err := j.publish("stop-intent.json", []byte(`{"version":1}`)); err != nil {
			return err
		}
		if _, _, _, err := sourceBackupRefusalRecords(j, intent, intentDigest); err == nil {
			t.Fatal("backup refusal replay accepted uncertain final stop")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSourceBackupRefusalRejectsFinalStopIntent(t *testing.T) {
	work := ordinaryBootstrapFixture(t)
	err := ordinaryWithControllerLock(context.Background(), work, func() error {
		journal, err := openSourceBackupJournal(work, "refusal-after-stop")
		if err != nil {
			return err
		}
		defer journal.close()
		request := SourceBackupRequest{Fence: ComposeOfflineFenceRequest{RecoveryID: "refusal-after-stop", DatabaseContainerID: strings.Repeat("a", 64)}, Purpose: "final_transfer"}
		fence := ComposeOfflineFence{RecoveryID: request.Fence.RecoveryID, DatabaseContainerID: request.Fence.DatabaseContainerID}
		intentDigest := strings.Repeat("c", 64)
		if err := journal.publish("stop-intent.json", []byte(`{"version":1}`)); err != nil {
			return err
		}
		if _, err := sourceBackupRecordRefusal(sourceBackupIntent{Request: request}, intentDigest, journal, fence); err == nil {
			t.Fatal("final-stop intent allowed a refusal reopen")
		}
		if _, exists, err := journal.read("refused.json"); err != nil || exists {
			t.Fatal("refusal record was written after final-stop intent")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSourceBackupRefusalReplayRejectsStopMarkers(t *testing.T) {
	for _, marker := range []string{"stop-intent.json", "stopped.json"} {
		t.Run(marker, func(t *testing.T) {
			work := ordinaryBootstrapFixture(t)
			err := ordinaryWithControllerLock(context.Background(), work, func() error {
				j, err := openSourceBackupJournal(work, "refusal-marker")
				if err != nil {
					return err
				}
				defer j.close()
				request := SourceBackupRequest{Fence: ComposeOfflineFenceRequest{RecoveryID: "refusal-marker", DatabaseContainerID: strings.Repeat("a", 64)}, Purpose: "final_transfer"}
				intent := sourceBackupIntent{Request: request}
				intentDigest := strings.Repeat("c", 64)
				fence := ComposeOfflineFence{RecoveryID: request.Fence.RecoveryID, DatabaseContainerID: request.Fence.DatabaseContainerID, MaintenanceNetworkID: strings.Repeat("b", 64)}
				digest, err := sourceBackupTemporaryDigest(intentDigest, fence, request)
				if err != nil {
					return err
				}
				temporary := sourceBackupFenceRecord{Version: 1, IntentSHA256: intentDigest, Fence: fence, StoppedWriterDigest: digest}
				refusal := temporary
				refusal.Reason = "unsupported_recovery_obligation"
				if sourceBackupPublishFenceRecord(j, "temporary.json", temporary) != nil || sourceBackupPublishFenceRecord(j, "refused.json", refusal) != nil || j.publish(marker, []byte(`{"version":1}`)) != nil {
					t.Fatal("cannot publish refusal marker fixture")
				}
				if _, _, _, err := sourceBackupRefusalRecords(j, intent, intentDigest); err == nil {
					t.Fatal("refusal replay accepted final stop evidence")
				}
				if _, exists, err := j.read("resuming.json"); err != nil || exists {
					t.Fatal("stop marker caused a resumption record")
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSourceBackupRefusalTopology(t *testing.T) {
	dbID, writerID := strings.Repeat("a", 64), strings.Repeat("b", 64)
	originalID, bridgeID := strings.Repeat("c", 64), strings.Repeat("d", 64)
	originalNetwork := fenceNetworkAnchor{ID: originalID, Aliases: []string{"db"}}
	db := fenceContainer{ID: dbID, Service: "db", Restart: fenceRestart{Name: "unless-stopped"}, Networks: []fenceNetworkAnchor{originalNetwork}}
	writer := fenceContainer{ID: writerID, Service: "houfeng", Restart: fenceRestart{Name: "unless-stopped"}, Networks: []fenceNetworkAnchor{{ID: originalID, Aliases: []string{"houfeng"}}}}
	intent := sourceBackupIntent{Request: SourceBackupRequest{Fence: ComposeOfflineFenceRequest{DatabaseContainerID: dbID}}, Containers: []sourceBackupOriginalContainer{{Anchor: db, State: "running"}, {Anchor: writer, State: "running"}}}
	bridgeNetwork := fenceNetworkAnchor{ID: bridgeID, Aliases: []string{"db"}}
	tests := []struct {
		name                 string
		bridge               bool
		dbNetworks           []fenceNetworkAnchor
		dbState, writerState string
		wantOK, stopped      bool
	}{
		{"isolated exited db", true, []fenceNetworkAnchor{bridgeNetwork}, "exited", "exited", true, true},
		{"partially restored db", true, []fenceNetworkAnchor{originalNetwork, bridgeNetwork}, "exited", "exited", true, true},
		{"bridge removed with stopped writers", false, []fenceNetworkAnchor{originalNetwork}, "exited", "exited", true, true},
		{"bridge removed with live writer", false, []fenceNetworkAnchor{originalNetwork}, "exited", "running", true, false},
		{"live writer with bridge", true, []fenceNetworkAnchor{bridgeNetwork}, "running", "running", false, false},
		{"unexpected db network", true, []fenceNetworkAnchor{{ID: strings.Repeat("e", 64)}}, "exited", "exited", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dbObserved, writerObserved := db, writer
			dbObserved.Restart, writerObserved.Restart = fenceRestart{Name: "no"}, fenceRestart{Name: "no"}
			dbObserved.Networks = tt.dbNetworks
			project := []fenceObservation{{anchor: dbObserved, state: tt.dbState}, {anchor: writerObserved, state: tt.writerState}}
			for _, n := range tt.dbNetworks {
				if project[0].networks == nil {
					project[0].networks = make(map[string]fenceNetwork)
				}
				project[0].networks[n.ID] = fenceNetwork{ID: n.ID, Aliases: n.Aliases}
			}
			_, stopped, err := sourceBackupRefusalTopology(intent, project, tt.bridge, bridgeID)
			if (err == nil) != tt.wantOK || err == nil && stopped != tt.stopped {
				t.Fatalf("topology result: stopped=%v err=%v", stopped, err)
			}
		})
	}
}
