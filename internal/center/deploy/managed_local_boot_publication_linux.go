//go:build linux

package deploy

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"houfeng/internal/center/attachments"
)

// The caller holds both the controller lock and the exclusive ordinary guard.
// The selected admission is published atomically in the protected directory.
func ordinaryPublishManagedBootAdmission(path string, admission attachments.ManagedLocalBootAdmission) error {
	if !admission.Valid() || !filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Base(path) != "ordinary-boot" {
		return errOrdinaryUpgrade
	}
	parents, err := ordinaryOpenRootDirectories(filepath.Dir(path))
	if err != nil {
		return errOrdinaryUpgrade
	}
	defer func() {
		for _, d := range parents {
			_ = unix.Close(d.fd)
		}
	}()
	parent := parents[len(parents)-1].fd
	created := false
	if err := unix.Mkdirat(parent, "ordinary-boot", 0755); err == nil {
		created = true
	} else if !errors.Is(err, unix.EEXIST) {
		return errOrdinaryUpgrade
	}
	if !ordinaryRootRefreshDirectory(parents) {
		return errOrdinaryUpgrade
	}
	dir, err := unix.Openat2(parent, "ordinary-boot", &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC, Resolve: maintenanceGuardResolve})
	if err != nil {
		return errOrdinaryUpgrade
	}
	defer unix.Close(dir)
	if created && (unix.Fchown(dir, 0, 0) != nil || unix.Fchmod(dir, 0755) != nil) {
		return errOrdinaryUpgrade
	}
	var before, named unix.Stat_t
	if unix.Fstat(dir, &before) != nil || before.Mode&unix.S_IFMT != unix.S_IFDIR || before.Mode&07777 != 0755 || before.Uid != 0 || before.Gid != 0 || before.Nlink == 0 || unix.Fstatat(parent, "ordinary-boot", &named, unix.AT_SYMLINK_NOFOLLOW) != nil || before.Dev != named.Dev || before.Ino != named.Ino {
		return errOrdinaryUpgrade
	}
	body, err := json.Marshal(admission)
	if err != nil {
		return errOrdinaryUpgrade
	}
	body = append(body, '\n')
	current, exists, err := ordinaryReadManagedBootFile(dir, "admission.json")
	if err != nil {
		return errOrdinaryUpgrade
	}
	if exists && !bytes.Equal(current, body) {
		var prior attachments.ManagedLocalBootAdmission
		if json.Unmarshal(current, &prior) != nil || !prior.Valid() {
			return errOrdinaryUpgrade
		}
		canonical, e := json.Marshal(prior)
		boot, bootErr := attachments.LiveLocalBootID()
		if e != nil || !bytes.Equal(append(canonical, '\n'), current) || bootErr != nil || admission.CurrentBootID != boot || admission.CurrentBootID == prior.CurrentBootID || admission.OriginalBootID != prior.OriginalBootID || admission.MarkerSHA256 != prior.MarkerSHA256 || admission.NamespaceID != prior.NamespaceID || admission.IncarnationID != prior.IncarnationID || admission.RequestID != prior.RequestID {
			return errOrdinaryUpgrade
		}
	}
	if !exists || !bytes.Equal(current, body) {
		if ordinaryWriteManagedBootFile(dir, "admission.json", body, exists) != nil {
			return errOrdinaryUpgrade
		}
	}
	actual, present, err := ordinaryReadManagedBootFile(dir, "admission.json")
	var after unix.Stat_t
	if err != nil || !present || !bytes.Equal(actual, body) || unix.Fsync(dir) != nil || unix.Fsync(parent) != nil || unix.Fstat(dir, &after) != nil || before.Dev != after.Dev || before.Ino != after.Ino || before.Mode != after.Mode || before.Uid != after.Uid || before.Gid != after.Gid || unix.Fstatat(parent, "ordinary-boot", &named, unix.AT_SYMLINK_NOFOLLOW) != nil || named.Dev != before.Dev || named.Ino != before.Ino || !ordinaryRootDirectoriesUnchanged(parents) {
		return errOrdinaryUpgrade
	}
	return nil
}

// A handoff is an immutable choice of successor, durable before the old seal
// is removed. The operation ID in the filename is the predecessor's ID.
type ordinaryManagedHandoff struct {
	Version   int                `json:"version"`
	Previous  ordinaryIntentLink `json:"previous"`
	Successor ordinaryIntentLink `json:"successor"`
}

func ordinaryManagedHandoffName(operationID string) string {
	return "handoff-" + operationID + ".json"
}

func ordinaryReadManagedHandoff(dir int, operationID string) (ordinaryManagedHandoff, bool, error) {
	var handoff ordinaryManagedHandoff
	if !fenceRID.MatchString(operationID) {
		return handoff, false, errOrdinaryUpgrade
	}
	body, present, err := ordinaryReadManagedBootFile(dir, ordinaryManagedHandoffName(operationID))
	if err != nil || !present {
		return handoff, present, err
	}
	canonical, newline := bytes.CutSuffix(body, []byte{'\n'})
	if !newline || fenceDecode(canonical, &handoff) != nil || handoff.Version != 1 || handoff.Previous.OperationID != operationID || !fenceID.MatchString(handoff.Previous.IntentSHA256) || !fenceRID.MatchString(handoff.Successor.OperationID) || handoff.Successor.OperationID == operationID || !fenceID.MatchString(handoff.Successor.IntentSHA256) {
		return ordinaryManagedHandoff{}, false, errOrdinaryUpgrade
	}
	return handoff, true, nil
}

func ordinaryRequireNoManagedHandoff(dir int, operationID string) error {
	_, present, err := ordinaryReadManagedHandoff(dir, operationID)
	if err != nil || present {
		return errOrdinaryUpgrade
	}
	return nil
}

func ordinarySelectManagedHandoff(dir int, expected ordinaryManagedHandoff, publish bool) (bool, error) {
	current, present, err := ordinaryReadManagedHandoff(dir, expected.Previous.OperationID)
	if err != nil || present && current != expected {
		return false, errOrdinaryUpgrade
	}
	if present {
		if publish && unix.Fsync(dir) != nil {
			return false, errOrdinaryUpgrade
		}
		return true, nil
	}
	if !publish {
		return false, nil
	}
	body, err := json.Marshal(expected)
	if err != nil || expected.Version != 1 || !fenceRID.MatchString(expected.Previous.OperationID) || !fenceID.MatchString(expected.Previous.IntentSHA256) || !fenceRID.MatchString(expected.Successor.OperationID) || expected.Previous.OperationID == expected.Successor.OperationID || !fenceID.MatchString(expected.Successor.IntentSHA256) || ordinaryWriteManagedBootFile(dir, ordinaryManagedHandoffName(expected.Previous.OperationID), append(body, '\n'), false) != nil {
		return false, errOrdinaryUpgrade
	}
	return true, nil
}

// The caller holds the controller lock and ordinary EX.
func ordinaryManagedHandoffForIntent(intent ordinaryUpgradeIntent, digest string, publish bool) error {
	if intent.Previous == nil || ordinaryVerifyManagedBootDirectory(intent) != nil {
		return errOrdinaryUpgrade
	}
	dirs, err := ordinaryOpenRootDirectories(ordinaryManagedBootDirectory(intent.Request.WorkingDirectory))
	if err != nil {
		return errOrdinaryUpgrade
	}
	defer func() {
		for _, dir := range dirs {
			_ = unix.Close(dir.fd)
		}
	}()
	expected := ordinaryManagedHandoff{Version: 1, Previous: *intent.Previous, Successor: ordinaryIntentLink{OperationID: intent.Request.OperationID, IntentSHA256: digest}}
	_, err = ordinarySelectManagedHandoff(dirs[len(dirs)-1].fd, expected, publish)
	if err != nil || !ordinaryRootDirectoriesUnchanged(dirs) || ordinaryVerifyManagedBootDirectory(intent) != nil {
		return errOrdinaryUpgrade
	}
	return nil
}

func ordinaryManagedOperationUnhanded(intent ordinaryUpgradeIntent) error {
	if ordinaryVerifyManagedBootDirectory(intent) != nil {
		return errOrdinaryUpgrade
	}
	dirs, err := ordinaryOpenRootDirectories(ordinaryManagedBootDirectory(intent.Request.WorkingDirectory))
	if err != nil {
		return errOrdinaryUpgrade
	}
	defer func() {
		for _, dir := range dirs {
			_ = unix.Close(dir.fd)
		}
	}()
	if ordinaryRequireNoManagedHandoff(dirs[len(dirs)-1].fd, intent.Request.OperationID) != nil || !ordinaryRootDirectoriesUnchanged(dirs) || ordinaryVerifyManagedBootDirectory(intent) != nil {
		return errOrdinaryUpgrade
	}
	return nil
}

func ordinaryWriteManagedReady(dir int, operationID string, body []byte) error {
	if ordinaryRequireNoManagedHandoff(dir, operationID) != nil {
		return errOrdinaryUpgrade
	}
	existing, present, err := ordinaryReadManagedBootFile(dir, "ready.json")
	if err != nil || (!present || !bytes.Equal(existing, body)) && ordinaryWriteManagedBootFile(dir, "ready.json", body, present) != nil {
		return errOrdinaryUpgrade
	}
	return nil
}

// Publish only after the selected initializer and namespace have been verified.
func ordinaryPublishManagedBootReady(intent ordinaryUpgradeIntent, admission attachments.ManagedLocalBootAdmission) error {
	if ordinaryValidateIntent(intent) != nil || intent.ManagedBoot == nil || !ordinaryManagedAdmissionMatches(intent.ManagedBoot, admission) || ordinaryVerifyManagedBootDirectory(intent) != nil {
		return errOrdinaryUpgrade
	}
	dirs, err := ordinaryOpenRootDirectories(ordinaryManagedBootDirectory(intent.Request.WorkingDirectory))
	if err != nil {
		return errOrdinaryUpgrade
	}
	defer func() {
		for _, d := range dirs {
			_ = unix.Close(d.fd)
		}
	}()
	dir := dirs[len(dirs)-1].fd
	admissionBody, err := json.Marshal(admission)
	if err != nil {
		return errOrdinaryUpgrade
	}
	admissionBody = append(admissionBody, '\n')
	selected, present, err := ordinaryReadManagedBootFile(dir, "admission.json")
	if err != nil || !present || !bytes.Equal(selected, admissionBody) {
		return errOrdinaryUpgrade
	}
	ready := attachments.ManagedLocalBootReady{Version: 1, OperationID: intent.Request.OperationID, DeploymentID: intent.Predecessor.DeploymentID, AdmissionSHA256: ordinaryDigestHex(admissionBody), DirectoryDevice: intent.ManagedBoot.BootDirectoryDevice, DirectoryInode: intent.ManagedBoot.BootDirectoryInode}
	body, err := json.Marshal(ready)
	if err != nil {
		return errOrdinaryUpgrade
	}
	body = append(body, '\n')
	if ordinaryWriteManagedReady(dir, intent.Request.OperationID, body) != nil || !ordinaryRootDirectoriesUnchanged(dirs) || ordinaryVerifyManagedBootDirectory(intent) != nil {
		return errOrdinaryUpgrade
	}
	return nil
}

func ordinaryManagedBootReadyNeedsInvalidation(managed bool, phase string, exactReady bool) bool {
	return managed && (phase != "COMMITTED_READY_FOR_RESTART" || !exactReady)
}

// Called with the controller lock and ordinary EX held before activation, or
// during replay. The selected admission is untouched.
func ordinaryInvalidateManagedBootReady(intent ordinaryUpgradeIntent) error {
	if ordinaryVerifyManagedBootDirectory(intent) != nil {
		return errOrdinaryUpgrade
	}
	dirs, err := ordinaryOpenRootDirectories(ordinaryManagedBootDirectory(intent.Request.WorkingDirectory))
	if err != nil {
		return errOrdinaryUpgrade
	}
	defer func() {
		for _, d := range dirs {
			_ = unix.Close(d.fd)
		}
	}()
	if ordinaryRemoveManagedBootReady(dirs[len(dirs)-1].fd) != nil || !ordinaryRootDirectoriesUnchanged(dirs) || ordinaryVerifyManagedBootDirectory(intent) != nil {
		return errOrdinaryUpgrade
	}
	return nil
}

func ordinaryRemoveManagedBootReady(dir int) error {
	err := unix.Unlinkat(dir, "ready.json", 0)
	if err != nil && !errors.Is(err, unix.ENOENT) {
		return errOrdinaryUpgrade
	}
	// Sync even on an absent-file replay: a prior process may have died after
	// unlinking the entry but before the directory update became durable.
	if unix.Fsync(dir) != nil {
		return errOrdinaryUpgrade
	}
	return nil
}

func ordinaryReadManagedBootFile(dir int, name string) ([]byte, bool, error) {
	fd, err := unix.Openat2(dir, name, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK, Resolve: maintenanceGuardResolve})
	if errors.Is(err, unix.ENOENT) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, errOrdinaryUpgrade
	}
	file := os.NewFile(uintptr(fd), "managed boot admission")
	defer file.Close()
	var before, after, named unix.Stat_t
	if unix.Fstat(fd, &before) != nil || before.Mode&unix.S_IFMT != unix.S_IFREG || before.Mode&07777 != 0444 || before.Uid != 0 || before.Gid != 0 || before.Nlink != 1 || before.Size <= 0 || before.Size > 4096 {
		return nil, false, errOrdinaryUpgrade
	}
	body, err := io.ReadAll(io.LimitReader(file, 4097))
	if err != nil || len(body) != int(before.Size) || unix.Fstat(fd, &after) != nil || unix.Fstatat(dir, name, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !sameSourceFile(before, after) || !sameSourceFile(before, named) {
		return nil, false, errOrdinaryUpgrade
	}
	return body, true, nil
}

func ordinaryWriteManagedBootFile(dir int, name string, body []byte, replace bool) error {
	temp, err := ordinaryLaunchTempName()
	if err != nil {
		return errOrdinaryUpgrade
	}
	fd, err := unix.Openat2(dir, temp, &unix.OpenHow{Flags: unix.O_WRONLY | unix.O_CREAT | unix.O_EXCL | unix.O_CLOEXEC | unix.O_NOFOLLOW, Mode: 0600, Resolve: maintenanceGuardResolve})
	if err != nil {
		return errOrdinaryUpgrade
	}
	file := os.NewFile(uintptr(fd), "managed boot publication")
	defer func() { _ = file.Close(); _ = unix.Unlinkat(dir, temp, 0) }()
	if unix.Fchown(fd, 0, 0) != nil || unix.Fchmod(fd, 0444) != nil {
		return errOrdinaryUpgrade
	}
	if n, err := file.Write(body); err != nil || n != len(body) || file.Sync() != nil {
		return errOrdinaryUpgrade
	}
	flags := uint(0)
	if !replace {
		flags = unix.RENAME_NOREPLACE
	}
	if unix.Renameat2(dir, temp, dir, name, flags) != nil || unix.Fsync(dir) != nil {
		return errOrdinaryUpgrade
	}
	return nil
}
