//go:build linux

package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"houfeng/internal/center/attachments"
)

// RunManagedLocalBoot verifies the selected deployment once for this kernel boot.
func RunManagedLocalBoot(ctx context.Context, workingDirectory string) error {
	if ctx == nil || ctx.Err() != nil || workingDirectory == "/" || !filepath.IsAbs(workingDirectory) || filepath.Clean(workingDirectory) != workingDirectory || strings.IndexByte(workingDirectory, 0) >= 0 {
		return errOrdinaryUpgrade
	}
	lockCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	return ordinaryWithControllerLock(lockCtx, workingDirectory, func() error {
		bootCtx, cancel := context.WithTimeout(ctx, 14*time.Minute)
		defer cancel()
		return managedLocalBootPublish(bootCtx, workingDirectory)
	})
}

// managedLocalBootSelect is called under the ordinary exclusive guard.
func managedLocalBootSelect(work string) (ordinaryUpgradeIntent, string, error) {
	var intent ordinaryUpgradeIntent
	state, err := ordinaryObserveDisposition(filepath.Join(work, "maintenance", "ordinary"))
	if err != nil || state.State != "COMMITTED_READY_FOR_RESTART" {
		return intent, "", errOrdinaryUpgrade
	}
	dirs, err := ordinaryOpenOperationDirectories(work, state.OperationID, false)
	if err != nil {
		return intent, "", errOrdinaryUpgrade
	}
	defer dirs.Close()
	dir := dirs.dirs[len(dirs.dirs)-1].fd
	body, present, err := ordinaryReadOperationFile(dir, "intent.json")
	if err != nil || !present || ordinaryDigestHex(body) != state.IntentSHA256 || fenceDecode(body, &intent) != nil || ordinaryValidateIntent(intent) != nil || intent.ManagedBoot == nil || intent.Request.OperationID != state.OperationID || intent.Request.WorkingDirectory != work {
		return ordinaryUpgradeIntent{}, "", errOrdinaryUpgrade
	}
	if _, present, err := ordinaryReadReady(dir, intent, state.IntentSHA256); err != nil || !present || !composeLaunchDirectoriesUnchanged(dirs.dirs) || ordinaryVerifyManagedBootDirectory(intent) != nil || ordinaryManagedOperationUnhanded(intent) != nil {
		return ordinaryUpgradeIntent{}, "", errOrdinaryUpgrade
	}
	return intent, state.IntentSHA256, nil
}

func managedLocalBootPublish(ctx context.Context, work string) error {
	root := filepath.Join(work, "maintenance", "ordinary")
	var intent ordinaryUpgradeIntent
	var digest string
	var admission attachments.ManagedLocalBootAdmission
	var initializer string
	var ready bool
	err := withOrdinaryComposeGuardFD(ctx, root, true, func(_ int) error {
		var err error
		intent, digest, err = managedLocalBootSelect(work)
		if err != nil {
			return ordinaryUpgradePhase("boot-selection", err)
		}
		boot, err := attachments.LiveLocalBootID()
		if err != nil {
			return ordinaryUpgradePhase("boot-id", errOrdinaryUpgrade)
		}
		admission, err = attachments.ReadManagedLocalBootAdmission(ordinaryManagedAdmissionPath(work))
		if err != nil || !ordinaryManagedAdmissionMatches(intent.ManagedBoot, admission) {
			return ordinaryUpgradePhase("boot-admission", errOrdinaryUpgrade)
		}
		if admission.CurrentBootID == boot {
			current, err := attachments.ReadManagedLocalBootReady(filepath.Join(ordinaryManagedBootDirectory(work), "ready.json"))
			ready = err == nil && managedLocalBootAlreadyReady(intent, admission, current, boot)
		}
		dirs, err := ordinaryOpenOperationDirectories(work, intent.Request.OperationID, false)
		if err != nil {
			return ordinaryUpgradePhase("boot-inventory", err)
		}
		dir := dirs.dirs[len(dirs.dirs)-1].fd
		recorded, present, err := ordinaryReadManagedInventory(dir, intent, digest)
		if err != nil || !present {
			dirs.Close()
			return ordinaryUpgradePhase("boot-inventory", ordinaryUpgradePhase("boot-inventory-receipt", errOrdinaryUpgrade))
		}
		var ids map[string]string
		if !ready {
			ids, err = managedLocalBootDurableInventory(ctx, intent, dir, recorded)
		}
		unchanged := composeLaunchDirectoriesUnchanged(dirs.dirs)
		dirs.Close()
		if err != nil {
			return ordinaryUpgradePhase("boot-inventory", err)
		}
		if !unchanged {
			return ordinaryUpgradePhase("boot-inventory", errOrdinaryUpgrade)
		}
		if ready {
			return nil
		}
		initializer = ids["houfeng-local-namespace-init"]
		if err := managedLocalBootWaitDatabase(ctx, intent, ids["db"]); err != nil {
			return ordinaryUpgradePhase("boot-dependencies", err)
		}
		password, err := managedLocalBootBootstrapSecret(intent)
		if err != nil {
			return ordinaryUpgradePhase("boot-credentials", err)
		}
		observer, physical, err := ordinaryOriginalObserver(ctx, intent.Request, intent.Fence, password)
		if err != nil {
			ordinaryCloseControlObserver(observer)
			return ordinaryUpgradePhase("boot-database", errOrdinaryUpgrade)
		}
		defer ordinaryCloseControlObserver(observer)
		admission.CurrentBootID = boot
		if !ordinaryManagedAdmissionMatches(intent.ManagedBoot, admission) || physical.SystemIdentifier != intent.Physical.SystemIdentifier || physical.DatabaseOID != intent.Physical.DatabaseOID || ordinaryVerifyTargetPostconditions(ctx, observer, intent, false) != nil || ordinaryVerifyManagedBootBaseline(ctx, observer, physical, intent.ManagedBoot, admission.Continuity()) != nil {
			return ordinaryUpgradePhase("boot-namespace", errOrdinaryUpgrade)
		}
		if err := ordinaryPublishManagedBootAdmission(ordinaryManagedBootDirectory(work), admission); err != nil {
			return ordinaryUpgradePhase("boot-admission", err)
		}
		return nil
	})
	if err != nil || ready {
		return err
	}
	// The initializer takes the shared ordinary guard itself.
	started, anchor, err := managedLocalBootRunInitializer(ctx, initializer)
	if err != nil {
		return ordinaryUpgradePhase("boot-namespace-init", err)
	}
	return withOrdinaryComposeGuardFD(ctx, root, true, func(_ int) error {
		selected, selectedDigest, err := managedLocalBootSelect(work)
		current, admissionErr := attachments.ReadManagedLocalBootAdmission(ordinaryManagedAdmissionPath(work))
		boot, bootErr := attachments.LiveLocalBootID()
		initState, inspectErr := fenceInspect(ctx, initializer)
		initStarted, restarts, exit, stateErr := ordinaryOneShotState(ctx, initializer)
		if err != nil || selectedDigest != digest || selected.Request.OperationID != intent.Request.OperationID || admissionErr != nil || current != admission || bootErr != nil || boot != admission.CurrentBootID || inspectErr != nil || stateErr != nil || initState.state != "exited" || !fenceSameAnchors(anchor, initState.anchor) || !initStarted.Equal(started) || restarts != 0 || exit != 0 {
			return ordinaryUpgradePhase("boot-revalidate", errOrdinaryUpgrade)
		}
		if err := ordinaryPublishManagedBootReady(selected, admission); err != nil {
			return ordinaryUpgradePhase("boot-ready", err)
		}
		return nil
	})
}

func managedLocalBootAlreadyReady(intent ordinaryUpgradeIntent, admission attachments.ManagedLocalBootAdmission, ready attachments.ManagedLocalBootReady, boot string) bool {
	return intent.ManagedBoot != nil && ready.DirectoryDevice == intent.ManagedBoot.BootDirectoryDevice && ready.DirectoryInode == intent.ManagedBoot.BootDirectoryInode && admission.CurrentBootID == boot && ready.Matches(admission, intent.Request.OperationID, intent.Predecessor.DeploymentID)
}

// The staged bytes and their root-private commitment survive removal of the
// original operator inputs. Never consult those inputs during boot.
func managedLocalBootBootstrapSecret(intent ordinaryUpgradeIntent) (string, error) {
	store, err := ordinaryOpenPrivateDirectories(filepath.Join(intent.Request.WorkingDirectory, "maintenance"), "ordinary-secrets", intent.Request.OperationID, false)
	if err != nil {
		return "", errOrdinaryUpgrade
	}
	defer store.Close()
	path := filepath.Join(intent.Request.WorkingDirectory, "maintenance", "ordinary-secrets", intent.Request.OperationID, "secret-commitments.json")
	body, _, err := readOrdinaryPrivateIdentity(path, 16<<10)
	if err != nil {
		return "", errOrdinaryUpgrade
	}
	defer clear(body)
	var record ordinarySecretCommitments
	canonicalErr := fenceDecode(body, &record)
	canonical, marshalErr := json.Marshal(record)
	if canonicalErr != nil || marshalErr != nil || !bytes.Equal(body, canonical) || ordinaryDigestHex(body) != intent.SecretCommitmentSHA256 || record.Version != 2 || !fenceID.MatchString(record.Nonce) || !fenceID.MatchString(record.EnvironmentSHA256) || len(record.Secrets) != len(ordinarySecretNames) {
		return "", errOrdinaryUpgrade
	}
	var password string
	for _, index := range []int{0, 6} {
		secret, err := managedLocalBootReadStagedSecret(store.operationFD, ordinarySecretNames[index], record.Secrets[index])
		if err != nil {
			return "", errOrdinaryUpgrade
		}
		if index == 0 {
			password = string(secret)
		} else if len(bytes.TrimSpace(secret)) < 32 {
			clear(secret)
			return "", errOrdinaryUpgrade
		}
		clear(secret)
	}
	if !validComposePassword(password) || !store.unchanged() {
		return "", errOrdinaryUpgrade
	}
	return password, nil
}

func managedLocalBootReadStagedSecret(parent int, name string, commitment ordinarySecretCommitment) ([]byte, error) {
	if commitment.Size <= 0 || commitment.Size > 64<<10 || !fenceID.MatchString(commitment.SHA256) {
		return nil, errOrdinaryUpgrade
	}
	fd, err := unix.Openat2(parent, name, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK, Resolve: maintenanceGuardResolve})
	if err != nil {
		return nil, errOrdinaryUpgrade
	}
	file := os.NewFile(uintptr(fd), "ordinary staged secret")
	defer file.Close()
	var before, after, named unix.Stat_t
	if unix.Fstat(fd, &before) != nil || before.Mode&unix.S_IFMT != unix.S_IFREG || before.Mode&0o7777 != 0o444 || before.Uid != 0 || before.Gid != 0 || before.Nlink != 1 || before.Size != commitment.Size {
		return nil, errOrdinaryUpgrade
	}
	body, err := io.ReadAll(io.LimitReader(file, commitment.Size+1))
	if err != nil || int64(len(body)) != commitment.Size || ordinaryDigestHex(body) != commitment.SHA256 || unix.Fstat(fd, &after) != nil || unix.Fstatat(parent, name, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !sameSourceFile(before, after) || !sameSourceFile(before, named) {
		clear(body)
		return nil, errOrdinaryUpgrade
	}
	return body, nil
}

func managedLocalBootWaitDatabase(ctx context.Context, intent ordinaryUpgradeIntent, id string) error {
	deadline, cancel := context.WithTimeout(ctx, 9*time.Minute)
	defer cancel()
	for {
		item, err := fenceInspect(deadline, id)
		if err != nil || item.anchor.ID != id || id != intent.Request.DatabaseContainerID || item.anchor.Service != "db" || item.anchor.Project != intent.Request.Project || item.anchor.WorkingDirectory != intent.Request.WorkingDirectory || item.scheduler {
			return errOrdinaryUpgrade
		}
		if item.state == "running" {
			pid, health, err := ordinaryRuntimePIDAndHealth(deadline, id)
			if err != nil || (health != "healthy" && health != "starting" && health != "unhealthy") {
				return errOrdinaryUpgrade
			}
			if pid > 0 && health == "healthy" {
				return nil
			}
		} else if (item.state != "restarting" && item.state != "exited") || item.anchor.Restart.Name == "no" || item.anchor.Restart.Name == "" {
			return errOrdinaryUpgrade
		}
		timer := time.NewTimer(500 * time.Millisecond)
		select {
		case <-deadline.Done():
			timer.Stop()
			return errOrdinaryUpgrade
		case <-timer.C:
		}
	}
}

func managedLocalBootRunInitializer(ctx context.Context, id string) (time.Time, fenceContainer, error) {
	item, err := fenceInspect(ctx, id)
	if err != nil || item.anchor.ID != id || item.anchor.Restart != (fenceRestart{Name: "no"}) {
		return time.Time{}, fenceContainer{}, errOrdinaryUpgrade
	}
	if item.state == "created" || item.state == "exited" {
		if _, err := fenceDocker(ctx, "start", id); err != nil {
			return time.Time{}, fenceContainer{}, errOrdinaryUpgrade
		}
	} else if item.state != "running" {
		return time.Time{}, fenceContainer{}, errOrdinaryUpgrade
	}
	started, restarts, _, err := ordinaryOneShotState(ctx, id)
	if err != nil || started.IsZero() || restarts != 0 {
		return time.Time{}, fenceContainer{}, errOrdinaryUpgrade
	}
	status, err := fenceDocker(ctx, "wait", id)
	if err != nil || string(bytes.TrimSpace(status)) != "0" {
		return time.Time{}, fenceContainer{}, errOrdinaryUpgrade
	}
	after, err := fenceInspect(ctx, id)
	afterStarted, afterRestarts, exit, stateErr := ordinaryOneShotState(ctx, id)
	if err != nil || stateErr != nil || after.state != "exited" || !fenceSameAnchors(item.anchor, after.anchor) || !afterStarted.Equal(started) || afterRestarts != 0 || exit != 0 {
		return time.Time{}, fenceContainer{}, errOrdinaryUpgrade
	}
	return started, item.anchor, nil
}
