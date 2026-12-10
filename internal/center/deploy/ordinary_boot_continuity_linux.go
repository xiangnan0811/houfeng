//go:build linux

package deploy

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"houfeng/internal/center/attachments"
)

const ordinaryBootContinuityName = "local-boot-continuity.json"

// Derive pins exclusively from the three retained executables selected by the
// authenticated predecessor. The launcher verifies their digest again at exec.
func ordinaryRetainedBootContinuity(ctx context.Context, prior ordinaryReadyPredecessor) (attachments.LocalBootContinuity, error) {
	var proof attachments.LocalBootContinuity
	if !prior.intent.Request.RecoverLocalBoot || prior.intent.Previous == nil || ordinaryCheckDockerSocketIsolation() != nil {
		return proof, errOrdinaryUpgrade
	}
	directory := filepath.Join(prior.intent.Request.WorkingDirectory, "maintenance", "ordinary-targets", strings.TrimPrefix(prior.intent.Request.TargetImageID, "sha256:"))
	dirs, err := ordinaryImageDirectories(directory)
	if err != nil {
		return proof, errOrdinaryUpgrade
	}
	defer func() {
		for _, dir := range dirs {
			_ = unix.Close(dir.fd)
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	items := []struct{ name, digest string }{
		{"houfeng-record-platform-admin", prior.intent.Target.AdminSHA256},
		{"houfeng-center", prior.intent.Target.CenterSHA256},
		{"houfeng-content-processor", prior.intent.Target.ProcessorSHA256},
	}
	var expected []byte
	for _, item := range items {
		decoded, err := hex.DecodeString(item.digest)
		if err != nil || len(decoded) != 32 {
			return proof, errOrdinaryUpgrade
		}
		var digest [32]byte
		copy(digest[:], decoded)
		actual, exists, err := ordinaryImageReadExecutable(dirs[len(dirs)-1].fd, item.name)
		if err != nil || !exists || actual != digest {
			return proof, errOrdinaryUpgrade
		}
		body, err := ordinaryProbeRecoveryPins(ctx, filepath.Join(directory, item.name), digest)
		if err != nil || (expected != nil && !bytes.Equal(expected, body)) {
			return proof, errOrdinaryUpgrade
		}
		expected = body
	}
	var pins [3]string
	if json.Unmarshal(expected, &pins) != nil {
		return proof, errOrdinaryUpgrade
	}
	canonical, err := json.Marshal(pins)
	if err != nil || !bytes.Equal(append(canonical, '\n'), expected) || !composeLaunchDirectoriesUnchanged(dirs) {
		return proof, errOrdinaryUpgrade
	}
	proof = attachments.LocalBootContinuity{PreviousBootID: pins[0], CurrentBootID: pins[1], MarkerSHA256: pins[2]}
	if !proof.Valid() {
		return attachments.LocalBootContinuity{}, errOrdinaryUpgrade
	}
	return proof, nil
}

// A completed runtime receipt is historical evidence. Its container IDs must
// still be the selected live containers, even if their PIDs have changed.
func ordinaryRequireHistoricalRuntimeReceipt(prior ordinaryReadyPredecessor, live []ordinaryRuntimeProcess) error {
	dirs, err := ordinaryOpenOperationDirectories(prior.intent.Request.WorkingDirectory, prior.link.OperationID, false)
	if err != nil {
		return errOrdinaryUpgrade
	}
	defer dirs.Close()
	dir := dirs.dirs[len(dirs.dirs)-1].fd
	if prior.intent.ManagedBoot == nil && prior.intent.LocalBootContinuity.Valid() && ordinaryStageBootContinuity(dir, prior.intent.LocalBootContinuity, false) != nil {
		return errOrdinaryUpgrade
	}
	fd, err := unix.Openat(dir, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return errOrdinaryUpgrade
	}
	file := os.NewFile(uintptr(fd), "ordinary operation records")
	names, readErr := file.Readdirnames(-1)
	closeErr := file.Close()
	if readErr != nil || closeErr != nil {
		return errOrdinaryUpgrade
	}
	found := false
	for _, name := range names {
		if !strings.HasPrefix(name, "runtime-") || !strings.HasSuffix(name, ".json") {
			continue
		}
		hash := strings.TrimSuffix(strings.TrimPrefix(name, "runtime-"), ".json")
		body, exists, err := ordinaryReadOperationFile(dir, name)
		var record ordinaryRuntimeProofRecord
		if !fenceID.MatchString(hash) || err != nil || !exists || ordinaryDigestHex(body) != hash || fenceDecode(body, &record) != nil {
			return errOrdinaryUpgrade
		}
		if record.Version == 1 && record.OperationID == prior.link.OperationID && record.IntentSHA256 == prior.link.IntentSHA256 && ordinarySamePhysical(record.Physical, prior.intent.Physical) && ordinaryHistoricalProcessesMatch(prior.intent.Target, record.Processes, live) {
			found = true
		}
	}
	if !found || !composeLaunchDirectoriesUnchanged(dirs.dirs) {
		return errOrdinaryUpgrade
	}
	return nil
}

// Retain only the worker identity authenticated by a completed runtime receipt.
func ordinaryRecordedWorkerID(prior ordinaryReadyPredecessor) (string, error) {
	if prior.intent.Target.WorkerSHA256 == "" {
		return "", nil
	}
	dirs, err := ordinaryOpenOperationDirectories(prior.intent.Request.WorkingDirectory, prior.link.OperationID, false)
	if err != nil {
		return "", errOrdinaryUpgrade
	}
	defer dirs.Close()
	dir := dirs.dirs[len(dirs.dirs)-1].fd
	if prior.intent.ManagedBoot != nil {
		ids, err := ordinaryManagedRecordedInventoryIDs(dir, prior.intent, prior.link.IntentSHA256)
		if err != nil || !fenceID.MatchString(ids["houfeng-record-deletion-worker"]) || !composeLaunchDirectoriesUnchanged(dirs.dirs) {
			return "", errOrdinaryUpgrade
		}
		return ids["houfeng-record-deletion-worker"], nil
	}
	fd, err := unix.Openat(dir, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", errOrdinaryUpgrade
	}
	file := os.NewFile(uintptr(fd), "ordinary operation records")
	names, readErr := file.Readdirnames(-1)
	closeErr := file.Close()
	if readErr != nil || closeErr != nil {
		return "", errOrdinaryUpgrade
	}
	workerID := ""
	for _, name := range names {
		if !strings.HasPrefix(name, "runtime-") || !strings.HasSuffix(name, ".json") {
			continue
		}
		hash := strings.TrimSuffix(strings.TrimPrefix(name, "runtime-"), ".json")
		body, exists, err := ordinaryReadOperationFile(dir, name)
		var record ordinaryRuntimeProofRecord
		if !fenceID.MatchString(hash) || err != nil || !exists || ordinaryDigestHex(body) != hash || fenceDecode(body, &record) != nil {
			return "", errOrdinaryUpgrade
		}
		if record.Version != 1 || record.OperationID != prior.link.OperationID || record.IntentSHA256 != prior.link.IntentSHA256 || !ordinarySamePhysical(record.Physical, prior.intent.Physical) || !ordinaryHistoricalProcessesMatch(prior.intent.Target, record.Processes, record.Processes) {
			continue
		}
		for _, process := range record.Processes {
			if process.Service == "houfeng-record-deletion-worker" {
				if workerID != "" && workerID != process.ContainerID {
					return "", errOrdinaryUpgrade
				}
				workerID = process.ContainerID
			}
		}
	}
	if !fenceID.MatchString(workerID) || !composeLaunchDirectoriesUnchanged(dirs.dirs) {
		return "", errOrdinaryUpgrade
	}
	return workerID, nil
}

func ordinaryHistoricalProcessesMatch(target ordinaryTargetIntent, recorded, live []ordinaryRuntimeProcess) bool {
	wanted := map[string]string{"houfeng": target.CenterSHA256, "houfeng-content-processor": target.ProcessorSHA256, "houfeng-record-authority": target.AdminSHA256}
	if target.WorkerSHA256 != "" {
		wanted["houfeng-record-deletion-worker"] = target.WorkerSHA256
	}
	if len(recorded) != len(wanted) || len(live) != len(wanted) {
		return false
	}
	liveIDs := make(map[string]string, len(live))
	for _, process := range live {
		if wanted[process.Service] == "" || liveIDs[process.Service] != "" || !fenceID.MatchString(process.ContainerID) {
			return false
		}
		liveIDs[process.Service] = process.ContainerID
	}
	seen := make(map[string]bool, len(recorded))
	for _, process := range recorded {
		if wanted[process.Service] == "" || seen[process.Service] || process.ExecutableSHA256 != wanted[process.Service] || process.ContainerID != liveIDs[process.Service] || !fenceID.MatchString(process.ContainerID) || process.HostPID <= 0 || process.StartTime == 0 {
			return false
		}
		seen[process.Service] = true
	}
	return true
}

// The bind source is immutable, root owned and checked byte-for-byte on every
// replay. It is created only after the corresponding intent is committed.
func ordinaryStageBootContinuity(dir int, proof attachments.LocalBootContinuity, allowCreate bool) error {
	if !proof.Valid() {
		return errOrdinaryUpgrade
	}
	body, err := json.Marshal(proof)
	if err != nil {
		return errOrdinaryUpgrade
	}
	body = append(body, '\n')
	if allowCreate {
		// The fixed pending name is recoverable after a crash under the controller lock.
		if ordinaryStageOneSecret(dir, ordinaryBootContinuityName, body) != nil {
			return errOrdinaryUpgrade
		}
	}
	file, err := ordinaryOpenBootContinuity(dir, body)
	if err != nil {
		return errOrdinaryUpgrade
	}
	return file.Close()
}

// Return the same descriptor whose canonical content and named inode were checked.
func ordinaryOpenBootContinuity(dir int, body []byte) (*os.File, error) {
	fd, err := unix.Openat2(dir, ordinaryBootContinuityName, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK, Resolve: maintenanceGuardResolve})
	if err != nil {
		return nil, errOrdinaryUpgrade
	}
	file := os.NewFile(uintptr(fd), "continuity proof")
	var before, after, named unix.Stat_t
	if unix.Fstat(fd, &before) != nil || before.Mode&unix.S_IFMT != unix.S_IFREG || before.Mode&07777 != 0444 || before.Uid != 0 || before.Gid != 0 || before.Nlink != 1 || before.Size != int64(len(body)) {
		file.Close()
		return nil, errOrdinaryUpgrade
	}
	got, err := io.ReadAll(io.LimitReader(file, int64(len(body))+1))
	if err != nil || !bytes.Equal(got, body) || unix.Fstat(fd, &after) != nil || unix.Fstatat(dir, ordinaryBootContinuityName, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !sameSourceFile(before, after) || !sameSourceFile(before, named) {
		file.Close()
		return nil, errOrdinaryUpgrade
	}
	return file, nil
}
