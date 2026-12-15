//go:build linux

package deploy

import (
	"encoding/json"

	"golang.org/x/sys/unix"
)

// fenceOperationJournal separates durable records from Docker access. The
// original enrollment journal remains in its publisher-owned directory;
// backup operations use their own controller-owned directory.
type fenceOperationJournal interface {
	readJournal(ComposeOfflineFenceRequest, *MaintenanceGuardIdentity) (fenceJournal, bool, error)
	publishJournal(fenceJournal) error
	readReceipt(string) (fenceNetworkReceipt, bool, error)
	publishReceipt(fenceNetworkReceipt) error
	sync() error
	databaseAlias() string
	valid() bool
}

type sourceFenceJournal struct {
	dir     int
	request ComposeOfflineFenceRequest
}

func (j sourceFenceJournal) readJournal(r ComposeOfflineFenceRequest, guard *MaintenanceGuardIdentity) (fenceJournal, bool, error) {
	return fenceReadJournal(j.dir, r, guard)
}
func (j sourceFenceJournal) publishJournal(v fenceJournal) error {
	return fencePublish(j.dir, j.request.RecoveryID+".json", v)
}
func (j sourceFenceJournal) readReceipt(rid string) (fenceNetworkReceipt, bool, error) {
	return fenceReadReceipt(j.dir, rid)
}
func (j sourceFenceJournal) publishReceipt(v fenceNetworkReceipt) error {
	return fencePublish(j.dir, j.request.RecoveryID+".network.json", v)
}
func (j sourceFenceJournal) sync() error {
	if unix.Fsync(j.dir) != nil || !j.valid() {
		return errComposeOfflineFence
	}
	return nil
}
func (j sourceFenceJournal) valid() bool {
	return fenceJournalDirMatches(j.request.ControlConfigPath, j.dir)
}
func (j sourceFenceJournal) databaseAlias() string { return "" }

// sourceBackupJournal is root private and keyed by the capture ID. It cannot
// overwrite, repair or restamp the publisher's original enrollment records.
type sourceBackupJournal struct {
	*sourceActivationJournal
}

const sourceBackupJournalName = "source-backup"

func openSourceBackupJournal(work, rid string) (*sourceBackupJournal, error) {
	dirs, err := ordinaryOpenPrivateDirectories(work, sourceBackupJournalName, rid, true)
	if err != nil {
		return nil, errComposeOfflineFence
	}
	return &sourceBackupJournal{&sourceActivationJournal{dirs: dirs, fd: dirs.operationFD}}, nil
}

func (j *sourceBackupJournal) readJournal(r ComposeOfflineFenceRequest, guard *MaintenanceGuardIdentity) (fenceJournal, bool, error) {
	var value fenceJournal
	body, exists, err := j.read("fence.json")
	if err != nil || !exists {
		return value, exists, err
	}
	if fenceDecode(body, &value) != nil || value.Version != 1 || value.Request != r || (value.GuardIdentity == nil) != (guard == nil) || (guard != nil && *value.GuardIdentity != *guard) {
		return fenceJournal{}, false, errComposeOfflineFence
	}
	return value, true, nil
}
func (j *sourceBackupJournal) publishJournal(v fenceJournal) error {
	body, err := json.Marshal(v)
	if err != nil {
		return errComposeOfflineFence
	}
	return j.publish("fence.json", body)
}
func (j *sourceBackupJournal) readReceipt(rid string) (fenceNetworkReceipt, bool, error) {
	var value fenceNetworkReceipt
	body, exists, err := j.read("network.json")
	if err != nil || !exists {
		return value, exists, err
	}
	if fenceDecode(body, &value) != nil || value.Version != 1 || value.RecoveryID != rid || !fenceID.MatchString(value.NetworkID) {
		return fenceNetworkReceipt{}, false, errComposeOfflineFence
	}
	return value, true, nil
}
func (j *sourceBackupJournal) publishReceipt(v fenceNetworkReceipt) error {
	body, err := json.Marshal(v)
	if err != nil {
		return errComposeOfflineFence
	}
	return j.publish("network.json", body)
}
func (j *sourceBackupJournal) valid() bool           { return j.dirs.unchanged() }
func (j *sourceBackupJournal) databaseAlias() string { return "db" }
