//go:build linux

package deploy

import (
	"encoding/hex"
	"path/filepath"

	"golang.org/x/sys/unix"

	"houfeng/internal/center/recordbirth"
)

// READY permits normal shared managers only when the running admin executable
// is the exact selected target recorded in the immutable operation intent.
func ordinaryReadyAllowsShared(root string, state ordinaryDisposition) bool {
	return ordinaryReadyAllows(root, state, func(intent ordinaryUpgradeIntent) bool {
		digest, err := recordbirth.DigestExecutable("/proc/self/exe")
		return err == nil && hex.EncodeToString(digest[:]) == intent.Target.AdminSHA256
	})
}

// A backup authenticates its executable against the live image before entering
// the guard; READY must also describe that same retained source.
func ordinaryReadyAllowsBackup(root string, state ordinaryDisposition, source OrdinaryComposeBackupSource) bool {
	return ordinaryReadyAllows(root, state, func(intent ordinaryUpgradeIntent) bool {
		request := intent.Request
		if request.WorkingDirectory != source.WorkingDirectory || request.Project != source.Project || request.TargetImageID != source.ImageID || request.DatabaseContainerID != source.DatabaseContainerID {
			return false
		}
		if intent.ManagedBoot != nil {
			if ordinaryManagedOperationUnhanded(intent) != nil {
				return false
			}
			admission, err := ordinaryCurrentManagedAdmission(intent)
			if err != nil || !ordinaryManagedReadyMatches(intent, admission) {
				return false
			}
		}
		return true
	})
}

func ordinaryReadyAllows(root string, state ordinaryDisposition, allowed func(ordinaryUpgradeIntent) bool) bool {
	if state.State != "COMMITTED_READY_FOR_RESTART" || !fenceRID.MatchString(state.OperationID) || !fenceID.MatchString(state.IntentSHA256) {
		return false
	}
	path := filepath.Join(filepath.Dir(root), "ordinary-operations", state.OperationID)
	dirs, err := ordinaryImageDirectories(path)
	if err != nil {
		return false
	}
	defer func() {
		for _, dir := range dirs {
			_ = unix.Close(dir.fd)
		}
	}()
	parent := dirs[len(dirs)-1]
	if parent.before.Uid != 0 || parent.before.Gid != composeLaunchRuntimeGID || parent.before.Mode&0o7777 != 0o750 {
		return false
	}
	body, exists, err := ordinaryReadOperationFile(parent.fd, "intent.json")
	var intent ordinaryUpgradeIntent
	if err != nil || !exists || ordinaryDigestHex(body) != state.IntentSHA256 || fenceDecode(body, &intent) != nil || ordinaryValidateIntent(intent) != nil || intent.Request.OperationID != state.OperationID || !composeLaunchDirectoriesUnchanged(dirs) {
		return false
	}
	if _, present, err := ordinaryReadReady(parent.fd, intent, state.IntentSHA256); err != nil || !present {
		return false
	}
	return allowed(intent) && composeLaunchDirectoriesUnchanged(dirs)
}
