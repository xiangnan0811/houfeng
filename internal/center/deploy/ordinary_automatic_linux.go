//go:build linux

package deploy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"houfeng/internal/center/upgradebackup"
)

// RunAutomaticComposeUpgrade selects a pinned official backup for a compatible
// successor, or returns ErrOrdinaryColdRequired before publishing an intent.
// A request with a durable intent continues its existing recovery path.
func RunAutomaticComposeUpgrade(ctx context.Context, requestFile string) (string, error) {
	return ordinaryRunComposeUpgradeFile(ctx, requestFile, true)
}

type ordinaryAutomaticPin struct {
	state        ordinaryDisposition
	deploymentID string
	backupID     string
	attempted    bool
	err          error
}

// The initial observation is only a hint. Selection rechecks the disposition
// and deployment against the verified live capture while holding both locks.
// Archive verification holds the controller lock, but not the ordinary guard.
func ordinaryPrepareAutomaticPin(ctx context.Context, request ordinaryUpgradeRequest, guardRoot string) ordinaryAutomaticPin {
	var pin ordinaryAutomaticPin
	state, err := ordinaryObserveDisposition(guardRoot)
	if err != nil || state.State != "COMMITTED_READY_FOR_RESTART" || state.OperationID == request.OperationID {
		return pin
	}
	pin.state, pin.attempted = state, true
	_, predecessor, err := ordinaryCapturePredecessorAuthority(filepath.Join(request.WorkingDirectory, "data", "records-authority"))
	if err != nil {
		pin.err = err
		return pin
	}
	pin.deploymentID = predecessor.DeploymentID
	pin.backupID, pin.err = upgradebackup.Pin(ctx, request.WorkingDirectory, request.OperationID, pin.deploymentID)
	return pin
}

func ordinaryAutomaticCompatible(previous *ordinaryReadyPredecessor, captured ordinaryUpgradeIntent) bool {
	if previous == nil || captured.Previous == nil || *captured.Previous != previous.link ||
		!ordinaryIntentC92(previous.intent) || !ordinaryIntentC92(captured) ||
		captured.Predecessor.CatalogClass != ordinaryPredecessorC81 ||
		captured.Target.C81Identity != previous.intent.Target.C81Identity ||
		previous.intent.Request.RecoverLocalBoot || captured.Request.AcceptRecoveredLocalBoot ||
		!reflect.DeepEqual(previous.intent.ManagedBoot, captured.ManagedBoot) ||
		previous.intent.LocalBootContinuity != captured.LocalBootContinuity ||
		previous.intent.ContinuityRoot != captured.ContinuityRoot ||
		previous.intent.ContinuityIdentityDir != captured.ContinuityIdentityDir {
		return false
	}
	old, next := previous.intent.Recipe, captured.Recipe
	// New release assets may have new inodes and .env must name the new image.
	// Capture already checked the live storage bindings and managed topology.
	// Exact replay still binds all metadata and bytes within this operation.
	return old.Compose.SHA256 == next.Compose.SHA256 && old.ProxyName == next.ProxyName && old.Proxy.SHA256 == next.Proxy.SHA256
}

var ordinaryReleaseVersion = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.[0-9]+\.[0-9]+$`)

func ordinarySameReleaseMajor(labels []byte) bool {
	versions := strings.Fields(string(labels))
	if len(versions) != 2 {
		return false
	}
	old, next := ordinaryReleaseVersion.FindStringSubmatch(versions[0]), ordinaryReleaseVersion.FindStringSubmatch(versions[1])
	return old != nil && next != nil && old[1] == next[1]
}

func ordinaryAutomaticSelect(ctx context.Context, previous *ordinaryReadyPredecessor, captured ordinaryUpgradeIntent, pin ordinaryAutomaticPin) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if pin.err != nil && !errors.Is(pin.err, upgradebackup.ErrUnavailable) {
		return pin.err
	}
	// Leave the prepared override and secret commitments in place. The cold
	// capture reuses the same request and recipe after restarting PostgreSQL.
	if !ordinaryAutomaticCompatible(previous, captured) {
		return ErrOrdinaryColdRequired
	}
	checkCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	_, services, err := ordinaryCaptureDatabaseRestart(checkCtx, ordinaryManagedRenderRequest(captured), captured.Recipe, captured.SecretCommitmentSHA256, captured.LocalBootContinuity.Valid(), captured.Target.WorkerSHA256, captured.Target.ContractWire)
	cancel()
	if err != nil {
		return err
	}
	mounts, err := ordinaryNamespaceMountsFromRecipe(services.Namespace)
	if err != nil {
		return err
	}
	if mounts.backend != "local" {
		return ErrOrdinaryColdRequired
	}
	if !pin.attempted || pin.state.OperationID != previous.link.OperationID || pin.state.IntentSHA256 != previous.link.IntentSHA256 {
		return errOrdinaryUpgrade
	}
	if pin.deploymentID != "" && pin.deploymentID != captured.Predecessor.DeploymentID {
		return errOrdinaryUpgrade
	}
	if pin.err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(pin.err, upgradebackup.ErrUnavailable) {
			return ErrOrdinaryColdRequired
		}
		return pin.err
	}
	if pin.deploymentID != captured.Predecessor.DeploymentID || pin.backupID == "" {
		return errOrdinaryUpgrade
	}
	// Contract equality alone cannot classify a breaking release that changes
	// the application protocol without migrating the database.
	labels, err := fenceDocker(ctx, "image", "inspect", "--format", `{{index .Config.Labels "org.opencontainers.image.version"}}`, previous.intent.Request.TargetImageID, captured.Request.TargetImageID)
	if err != nil {
		return err
	}
	if !ordinarySameReleaseMajor(labels) {
		return ErrOrdinaryColdRequired
	}
	_, _ = fmt.Fprintf(os.Stderr, "Ordinary automatic upgrade pinned backup: %s\n", pin.backupID)
	return nil
}

// Called with the controller lock after the guard has been released. Preserve
// any published intent, including one whose publication returned an error.
func ordinaryAutomaticReleaseUnpublished(request ordinaryUpgradeRequest) error {
	path := filepath.Join(request.WorkingDirectory, "maintenance")
	for _, name := range []string{"ordinary-operations", request.OperationID} {
		dirs, err := ordinaryImageDirectories(path)
		if err != nil {
			return err
		}
		var st unix.Stat_t
		err = unix.Fstatat(dirs[len(dirs)-1].fd, name, &st, unix.AT_SYMLINK_NOFOLLOW)
		unchanged := composeLaunchDirectoriesUnchanged(dirs)
		for _, dir := range dirs {
			_ = unix.Close(dir.fd)
		}
		if !unchanged {
			return errOrdinaryUpgrade
		}
		if errors.Is(err, unix.ENOENT) {
			return upgradebackup.Release(request.WorkingDirectory, request.OperationID)
		}
		if err != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR {
			return errOrdinaryUpgrade
		}
		path = filepath.Join(path, name)
	}
	dirs, err := ordinaryImageDirectories(path)
	if err != nil {
		return err
	}
	_, exists, err := ordinaryReadOperationFile(dirs[len(dirs)-1].fd, "intent.json")
	unchanged := composeLaunchDirectoriesUnchanged(dirs)
	for _, dir := range dirs {
		_ = unix.Close(dir.fd)
	}
	if err != nil || !unchanged {
		return errOrdinaryUpgrade
	}
	if exists {
		return nil
	}
	return upgradebackup.Release(request.WorkingDirectory, request.OperationID)
}
