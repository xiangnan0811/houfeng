//go:build linux

package deploy

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"houfeng/internal/center/recordbirth"
)

// OrdinaryComposeSourceAbsent rejects either stock source enrollment path and
// errors inspecting them. A symlinked source directory is also not absent.
func OrdinaryComposeSourceAbsent(work string) bool {
	maintenance := filepath.Join(work, "maintenance")
	name := filepath.Base(SourceMaintenanceConfigPath)
	if _, err := os.Lstat(filepath.Join(maintenance, name)); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	source := filepath.Join(maintenance, SourceMaintenanceSubdirectory)
	info, err := os.Lstat(source)
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	if err != nil || !info.IsDir() {
		return false
	}
	_, err = os.Lstat(filepath.Join(source, name))
	return errors.Is(err, os.ErrNotExist)
}

// A request with an existing valid intent may finish its established recovery
// path even if a source enrollment file appears later.
func ordinaryHasDurableRequest(request ordinaryUpgradeRequest) bool {
	if !fenceRID.MatchString(request.OperationID) || !filepath.IsAbs(request.WorkingDirectory) || filepath.Clean(request.WorkingDirectory) != request.WorkingDirectory {
		return false
	}
	path := filepath.Join(request.WorkingDirectory, "maintenance", "ordinary-operations", request.OperationID)
	dirs, err := ordinaryImageDirectories(path)
	if err != nil {
		return false
	}
	defer func() {
		for _, dir := range dirs {
			_ = unix.Close(dir.fd)
		}
	}()
	body, exists, err := ordinaryReadOperationFile(dirs[len(dirs)-1].fd, "intent.json")
	var intent ordinaryUpgradeIntent
	return err == nil && exists && fenceDecode(body, &intent) == nil && ordinaryValidateIntent(intent) == nil && intent.Request == request
}

// RunOrdinaryComposeUpgrade runs the host-owned cold controller for one exact
// protected request. The target executable never receives the Docker socket.
// It returns the validated operation ID only after target runtime checks pass.
func RunOrdinaryComposeUpgrade(ctx context.Context, requestFile string) (string, error) {
	return ordinaryRunComposeUpgradeFile(ctx, requestFile, false)
}

func ordinaryRunComposeUpgradeFile(ctx context.Context, requestFile string, automatic bool) (string, error) {
	if ctx == nil || ctx.Err() != nil {
		return "", ordinaryUpgradePhase("request-read", errOrdinaryUpgrade)
	}
	if err := ordinaryControllerExecutablePreflight(); err != nil {
		return "", ordinaryUpgradePhase("executable-preflight", err)
	}
	request, err := ordinaryReadRequestFile(requestFile)
	if err != nil {
		return "", ordinaryUpgradePhase("request-read", err)
	}
	if request.RecoverLocalBoot {
		return "", ordinaryUpgradePhase("request-read", errOrdinaryUpgrade)
	}
	if err := ordinaryRunComposeUpgradeMode(ctx, request, automatic); err != nil {
		if automatic && errors.Is(err, ErrOrdinaryColdRequired) {
			return request.OperationID, err
		}
		return "", err
	}
	return request.OperationID, nil
}

func ordinaryRunComposeUpgrade(ctx context.Context, request ordinaryUpgradeRequest) error {
	return ordinaryRunComposeUpgradeMode(ctx, request, false)
}

func ordinaryRunComposeUpgradeMode(ctx context.Context, request ordinaryUpgradeRequest, automatic bool) error {
	if !OrdinaryComposeSourceAbsent(request.WorkingDirectory) && !ordinaryHasDurableRequest(request) {
		return ordinaryUpgradePhase("source-preflight", errOrdinaryUpgrade)
	}
	guardRoot := filepath.Join(request.WorkingDirectory, "maintenance", "ordinary")
	lockCtx, cancelLockWait := context.WithTimeout(ctx, 2*time.Minute)
	defer cancelLockWait()
	refreshBackup := false
	err := ordinaryWithControllerLock(lockCtx, request.WorkingDirectory, func() (result error) {
		if !OrdinaryComposeSourceAbsent(request.WorkingDirectory) && !ordinaryHasDurableRequest(request) {
			return ordinaryUpgradePhase("source-preflight", errOrdinaryUpgrade)
		}
		if err := ordinaryBootstrapGuard(request.WorkingDirectory); err != nil {
			return ordinaryUpgradePhase("bootstrap", err)
		}
		state, err := ordinaryObserveDisposition(guardRoot)
		if err != nil || (state.State == "ACTIVE" && state.OperationID != request.OperationID) {
			return ordinaryUpgradePhase("disposition", errOrdinaryUpgrade)
		}
		successor := state.State == "COMMITTED_READY_FOR_RESTART" && state.OperationID != request.OperationID
		initializing := state.State == "CLEAN" || successor
		if err := ordinaryPrepareControllerRoots(request, state.State == "CLEAN"); err != nil {
			return ordinaryUpgradePhase("controller-roots", err)
		}
		var automaticPin ordinaryAutomaticPin
		if automatic && !ordinaryHasDurableRequest(request) {
			automaticPin = ordinaryPrepareAutomaticPin(ctx, request, guardRoot)
			defer func() {
				if result != nil {
					if err := ordinaryAutomaticReleaseUnpublished(request); err != nil {
						result = ordinaryUpgradePhase("backup-release", err)
					}
				}
			}()
		}
		if request.ManagedLocalBoot {
			if _, _, err := ordinaryPrepareManagedBootDirectory(request.WorkingDirectory); err != nil {
				return ordinaryUpgradePhase("managed-directory", err)
			}
		}
		var dirs *ordinaryOperationDirectories
		defer func() {
			if dirs != nil {
				dirs.Close()
			}
		}()
		var operationDir int
		if !successor {
			dirs, err = ordinaryOpenOperationDirectories(request.WorkingDirectory, request.OperationID, initializing)
			if err != nil {
				return ordinaryUpgradePhase("operation-directories", err)
			}
			operationDir = dirs.dirs[len(dirs.dirs)-1].fd
		}
		if !initializing {
			joinCtx, cancelJoin := context.WithTimeout(ctx, 30*time.Second)
			err := ordinaryJoinRecordedParticipants(joinCtx, operationDir, request, state.IntentSHA256, guardRoot)
			if err != nil && joinCtx.Err() != nil {
				err = joinCtx.Err()
			}
			cancelJoin()
			if err != nil {
				return ordinaryUpgradePhase("participant-recovery", err)
			}
		}
		var intent ordinaryUpgradeIntent
		var intentDigest, override string
		proofOnly := false
		guardCtx, cancelGuardWait := context.WithTimeout(ctx, 2*time.Minute)
		defer cancelGuardWait()
		err = withOrdinaryComposeGuardFD(guardCtx, guardRoot, true, func(guardFD int) error {
			current, err := ordinaryObserveDisposition(guardRoot)
			if err != nil || current != state {
				return ordinaryUpgradePhase("disposition", errOrdinaryUpgrade)
			}
			var previous *ordinaryReadyPredecessor
			if successor {
				prior, err := ordinaryLoadReadyPredecessor(request, current)
				if err != nil {
					return ordinaryUpgradePhase("ready-predecessor", err)
				}
				previous = &prior
				// READY readers pin the ordinary-operations parent. Creating
				// its next child changes its link count, so do so only under EX.
				dirs, err = ordinaryOpenOperationDirectories(request.WorkingDirectory, request.OperationID, true)
				if err != nil {
					return ordinaryUpgradePhase("operation-directories", err)
				}
				operationDir = dirs.dirs[len(dirs.dirs)-1].fd
			}
			body, exists, err := ordinaryReadOperationFile(operationDir, "intent.json")
			if err != nil {
				return ordinaryUpgradePhase("intent", err)
			}
			if exists && successor {
				var pending ordinaryUpgradeIntent
				if fenceDecode(body, &pending) != nil || pending.Previous == nil || *pending.Previous != previous.link || pending.Request != request {
					return ordinaryUpgradePhase("intent", errOrdinaryUpgrade)
				}
			}
			continuitySelected := request.AcceptRecoveredLocalBoot || (previous != nil && previous.intent.LocalBootContinuity.Valid())
			managed := request.ManagedLocalBoot || (previous != nil && previous.intent.ManagedBoot != nil)
			if previous != nil && previous.intent.ManagedBoot != nil {
				admission, err := ordinaryCurrentManagedAdmission(previous.intent)
				if err != nil {
					return ordinaryUpgradePhase("managed-admission", err)
				}
				continuitySelected = admission.Continuity().Valid()
			}
			if exists {
				var pending ordinaryUpgradeIntent
				if fenceDecode(body, &pending) != nil || ordinaryValidateIntent(pending) != nil || pending.Request != request {
					return ordinaryUpgradePhase("intent", errOrdinaryUpgrade)
				}
				continuitySelected = pending.LocalBootContinuity.Valid()
				managed = pending.ManagedBoot != nil
			}
			renderRequest := request
			renderRequest.ManagedLocalBoot = managed
			passwords, identities, err := ordinaryReadUpgradeCredentials(request)
			if err != nil {
				return ordinaryUpgradePhase("credentials", err)
			}
			initialRecipe, err := ordinaryCaptureComposeRecipe(request.WorkingDirectory)
			if err != nil {
				return ordinaryUpgradePhase("compose-recipe", err)
			}
			commitment, err := ordinaryEnsureSecretCommitments(request, identities, initialRecipe.Environment.SHA256, initializing)
			if errors.Is(err, errOrdinaryEnvironmentCommitment) {
				return ordinaryUpgradePhase("compose-recipe", errOrdinaryUpgrade)
			}
			if err != nil {
				return ordinaryUpgradePhase("credentials", err)
			}
			imageCtx, cancelImage := context.WithTimeout(ctx, 2*time.Minute)
			image, err := ordinaryPrepareImage(imageCtx, request)
			if err != nil && imageCtx.Err() != nil {
				err = imageCtx.Err()
			}
			cancelImage()
			if err != nil {
				return ordinaryUpgradePhase("image-prepare", err)
			}
			workerSelected := image.WorkerSHA256 != nil
			if exists {
				var pending ordinaryUpgradeIntent
				if fenceDecode(body, &pending) != nil {
					return ordinaryUpgradePhase("intent", errOrdinaryUpgrade)
				}
				workerSelected = pending.Target.WorkerSHA256 != ""
			}
			expectedOverride, err := ordinaryComposeOverride(renderRequest, continuitySelected, workerSelected, image.Contract.SchemaVersion == 85, image.Contract.SchemaVersion == 87 || image.Contract.SchemaVersion == 88 || image.Contract.SchemaVersion == 89 || image.Contract.SchemaVersion == 90 || image.Contract.SchemaVersion == 91 || image.Contract.SchemaVersion == 92)
			if err != nil {
				return ordinaryUpgradePhase("compose-recipe", err)
			}
			priorOverride, overrideExists, err := ordinaryReadOperationFile(operationDir, "compose-override.yaml")
			if err != nil || (overrideExists && !bytes.Equal(priorOverride, expectedOverride)) {
				return ordinaryUpgradePhase("compose-recipe", errOrdinaryUpgrade)
			}
			if successor || managed {
				// Bind the selected target to the controller that understands its admission.
				controller, err := recordbirth.DigestExecutable("/proc/self/exe")
				if err != nil || controller != image.AdminSHA256 {
					return ordinaryUpgradePhase("successor-target", errOrdinaryUpgrade)
				}
			}
			resumeRevoked := false
			if initializing && !exists && previous != nil && previous.intent.ManagedBoot != nil {
				if err := ordinaryCheckManagedPendingSelection(*previous, nil, request); err != nil {
					return ordinaryUpgradePhase("pending-recovery", err)
				}
			}
			if initializing && exists && previous != nil && previous.intent.ManagedBoot != nil {
				resumeRevoked, err = ordinaryResumeRevokedManagedPending(ctx, *previous, body, request, passwords.Bootstrap)
				if err != nil {
					return ordinaryUpgradePhase("pending-recovery", err)
				}
			}
			if initializing && !resumeRevoked {
				captured, err := ordinaryCaptureUpgradeIntent(ctx, request, dirs, image, identities, passwords, commitment, previous)
				if err != nil {
					return ordinaryUpgradePhase("predecessor-capture", err)
				}
				if exists {
					expected, err := json.Marshal(captured)
					if err != nil || !bytes.Equal(body, expected) {
						return ordinaryUpgradePhase("intent", errOrdinaryUpgrade)
					}
				} else if automatic {
					if err := ordinaryAutomaticSelect(ctx, previous, captured, automaticPin); err != nil {
						return ordinaryUpgradePhase("automatic-selection", err)
					}
				}
				if _, err := ordinaryPublishIntent(operationDir, captured); err != nil {
					return ordinaryUpgradePhase("intent", err)
				}
			} else if !initializing && !exists {
				return ordinaryUpgradePhase("intent", errOrdinaryUpgrade)
			}
			stored, present, err := ordinaryReadOperationFile(operationDir, "intent.json")
			if err != nil || !present || fenceDecode(stored, &intent) != nil || ordinaryValidateIntent(intent) != nil || intent.Request != request || intent.Request.RecoverLocalBoot || !ordinaryImageMatchesIntent(image, intent) || len(identities) != len(intent.Secrets) {
				return ordinaryUpgradePhase("intent", errOrdinaryUpgrade)
			}
			if intent.ManagedBoot != nil && current.State == "COMMITTED_READY_FOR_RESTART" && current.OperationID == intent.Request.OperationID && ordinaryManagedOperationUnhanded(intent) != nil {
				return ordinaryUpgradePhase("managed-handoff", errOrdinaryUpgrade)
			}
			for i := range identities {
				if !ordinarySecretMetadataMatches(identities[i], intent.Secrets[i]) {
					return ordinaryUpgradePhase("credentials", errOrdinaryUpgrade)
				}
			}
			if commitment != intent.SecretCommitmentSHA256 {
				return ordinaryUpgradePhase("credentials", errOrdinaryUpgrade)
			}
			intentDigest = ordinaryDigestHex(stored)
			if intent.ManagedBoot == nil && intent.LocalBootContinuity.Valid() && ordinaryStageBootContinuity(operationDir, intent.LocalBootContinuity, initializing) != nil {
				return ordinaryUpgradePhase("continuity-proof", errOrdinaryUpgrade)
			}
			if _, err := ordinaryStageSecretFiles(intent); err != nil {
				return ordinaryUpgradePhase("secret-store", err)
			}
			if intent.ManagedBoot != nil && current.State == "COMMITTED_READY_FOR_RESTART" {
				_, present, inventoryErr := ordinaryReadManagedInventory(operationDir, intent, intentDigest)
				admission, admissionErr := ordinaryCurrentManagedAdmission(intent)
				ready := admissionErr == nil && ordinaryManagedReadyMatches(intent, admission)
				if inventoryErr != nil || (ready && !present) {
					return ordinaryUpgradePhase("runtime-inventory", errOrdinaryUpgrade)
				}
				if ready {
					if _, exists, err := ordinaryReadReady(operationDir, intent, intentDigest); err != nil || !exists {
						return ordinaryUpgradePhase("ready", errOrdinaryUpgrade)
					}
					proofOnly = true
					return nil
				}
			}
			composeCtx, cancelCompose := context.WithTimeout(ctx, 30*time.Second)
			override, err = ordinaryPrepareComposeOverride(composeCtx, operationDir, intent)
			if err == nil {
				err = ordinaryCheckScannerImage(composeCtx, intent, override, image.Platform)
				if err != nil {
					cancelCompose()
					return ordinaryUpgradePhase("clamav-image-preflight", err)
				}
			}
			if err != nil && composeCtx.Err() != nil {
				err = composeCtx.Err()
			}
			cancelCompose()
			if err != nil {
				return ordinaryUpgradePhase("compose-preflight", err)
			}
			if initializing && intent.LocalBootContinuity.Valid() {
				checkCtx, cancelCheck := context.WithTimeout(ctx, 30*time.Second)
				observer, physical, checkErr := ordinaryOriginalObserver(checkCtx, request, intent.Fence, passwords.Bootstrap)
				if checkErr == nil {
					checkErr = ordinaryPreflightIntentContinuity(checkCtx, observer, physical, intent)
				}
				ordinaryCloseControlObserver(observer)
				cancelCheck()
				if checkErr != nil {
					return ordinaryUpgradePhase("namespace-recheck", errOrdinaryUpgrade)
				}
			}
			guardDirs, err := openComposeLaunchDirectories(guardRoot)
			if err != nil {
				return ordinaryUpgradePhase("activate", err)
			}
			defer func() {
				for _, dir := range guardDirs {
					_ = unix.Close(dir.fd)
				}
			}()
			activated, phase, err := ordinaryActivateIntent(guardDirs, guardFD, operationDir, request.OperationID, current)
			activatedBody, encodeErr := json.Marshal(activated)
			if err != nil {
				return ordinaryUpgradePhase("activate", err)
			}
			if encodeErr != nil || !bytes.Equal(activatedBody, stored) {
				return ordinaryUpgradePhase("activate", errOrdinaryUpgrade)
			}
			preserveReady := false
			if intent.ManagedBoot != nil && phase == "COMMITTED_READY_FOR_RESTART" {
				admission, admissionErr := ordinaryCurrentManagedAdmission(intent)
				preserveReady = admissionErr == nil && ordinaryManagedReadyMatches(intent, admission)
			}
			if phase == "COMMITTED_READY_FOR_RESTART" && ordinaryManagedBootReadyNeedsInvalidation(intent.ManagedBoot != nil, phase, preserveReady) && ordinaryInvalidateManagedBootReady(intent) != nil {
				return ordinaryUpgradePhase("managed-ready-invalidate", errOrdinaryUpgrade)
			}
			if phase == "COMMITTED_READY_FOR_RESTART" {
				if _, present, err := ordinaryReadReady(operationDir, intent, intentDigest); err != nil || !present {
					return ordinaryUpgradePhase("ready", errOrdinaryUpgrade)
				}
				return nil
			}
			return ordinaryRunFencedTransition(ctx, dirs, guardDirs, guardFD, operationDir, intent, intentDigest, image, passwords)
		})
		if err != nil {
			return ordinaryUpgradePhase("guard", err)
		}
		if proofOnly {
			err = ordinaryManagedReplayProof(ctx, operationDir, intent, intentDigest)
		} else {
			// Selected target managers take their own shared guard, so recreation
			// follows release of ordinary EX while controller serialization remains.
			err = ordinaryRecreateTarget(ctx, operationDir, intent, intentDigest, override)
		}
		if err != nil {
			return err
		}
		refreshBackup, err = ordinaryRefreshBackupExecutable(ctx, request)
		return ordinaryUpgradePhase("backup-refresh", err)
	})
	if err != nil {
		return ordinaryUpgradePhase("controller-lock", err)
	}
	// A running backup may need the controller lock to finish. Restart only
	// after releasing it, while the replacement itself is serialized above.
	if refreshBackup {
		return ordinaryUpgradePhase("backup-restart", ordinaryRestartBackup(ctx, request.WorkingDirectory))
	}
	return nil
}

// A durable handoff selects the only pending intent that may resume. Inventory,
// database and admission are reauthenticated whether or not the seal survives.
func ordinaryResumeRevokedManagedPending(ctx context.Context, previous ordinaryReadyPredecessor, body []byte, request ordinaryUpgradeRequest, password string) (bool, error) {
	var pending ordinaryUpgradeIntent
	if fenceDecode(body, &pending) != nil || ordinaryValidateIntent(pending) != nil || pending.Request != request || pending.Previous == nil || *pending.Previous != previous.link {
		return false, ordinaryUpgradePhase("pending-intent", errOrdinaryUpgrade)
	}
	canonical, err := json.Marshal(pending)
	if err != nil || !bytes.Equal(body, canonical) || !reflect.DeepEqual(pending.ManagedBoot, previous.intent.ManagedBoot) || ordinaryVerifyManagedBootDirectory(previous.intent) != nil {
		return false, ordinaryUpgradePhase("pending-intent", errOrdinaryUpgrade)
	}
	selected, err := ordinaryManagedPendingSelected(previous, body, request)
	if err != nil {
		return false, ordinaryUpgradePhase("pending-ready", err)
	}
	if !selected {
		return false, nil
	}
	admission, err := ordinaryCurrentManagedAdmission(previous.intent)
	if err != nil || pending.LocalBootContinuity != admission.Continuity() {
		return false, ordinaryUpgradePhase("pending-admission", errOrdinaryUpgrade)
	}
	priorDirs, err := ordinaryOpenOperationDirectories(request.WorkingDirectory, previous.link.OperationID, false)
	if err != nil {
		return false, ordinaryUpgradePhase("pending-inventory", errOrdinaryUpgrade)
	}
	ids, inventoryErr := managedLocalBootInventory(ctx, previous.intent, priorDirs.dirs[len(priorDirs.dirs)-1].fd, previous.link.IntentSHA256)
	unchanged := composeLaunchDirectoriesUnchanged(priorDirs.dirs)
	priorDirs.Close()
	if inventoryErr != nil || !unchanged {
		return false, ordinaryUpgradePhase("pending-inventory", errOrdinaryUpgrade)
	}
	observed, err := ordinaryCaptureFenceIntent(ctx, pending.Fence.Request, ids)
	if err != nil || !reflect.DeepEqual(observed, pending.Fence) {
		return false, ordinaryUpgradePhase("pending-inventory", errOrdinaryUpgrade)
	}
	for _, service := range ordinarySelectedManagedServices(previous.intent) {
		found := false
		for _, container := range pending.Fence.Containers {
			if container.Service == service && container.ID == ids[service] {
				found = true
				break
			}
		}
		if !found {
			return false, ordinaryUpgradePhase("pending-inventory", errOrdinaryUpgrade)
		}
	}
	observer, physical, err := ordinaryOriginalObserver(ctx, request, pending.Fence, password)
	if err != nil || !ordinarySamePhysical(physical, pending.Physical) || physical.SystemIdentifier != previous.intent.Physical.SystemIdentifier || physical.DatabaseOID != previous.intent.Physical.DatabaseOID {
		ordinaryCloseControlObserver(observer)
		return false, ordinaryUpgradePhase("pending-database", errOrdinaryUpgrade)
	}
	err = ordinaryVerifyTargetPostconditions(ctx, observer, previous.intent, false)
	if err == nil {
		err = ordinaryVerifyManagedBootBaseline(ctx, observer, physical, previous.intent.ManagedBoot, admission.Continuity())
	}
	ordinaryCloseControlObserver(observer)
	if err != nil {
		return false, ordinaryUpgradePhase("pending-database", err)
	}
	return true, nil
}

func ordinaryCheckManagedPendingSelection(previous ordinaryReadyPredecessor, body []byte, request ordinaryUpgradeRequest) error {
	_, err := ordinaryManagedPendingSelected(previous, body, request)
	return err
}

func ordinaryManagedPendingSelected(previous ordinaryReadyPredecessor, body []byte, request ordinaryUpgradeRequest) (bool, error) {
	if ordinaryVerifyManagedBootDirectory(previous.intent) != nil {
		return false, errOrdinaryUpgrade
	}
	dirs, err := ordinaryOpenRootDirectories(ordinaryManagedBootDirectory(request.WorkingDirectory))
	if err != nil {
		return false, errOrdinaryUpgrade
	}
	defer func() {
		for _, dir := range dirs {
			_ = unix.Close(dir.fd)
		}
	}()
	selected, err := ordinaryManagedPendingSelectedAt(dirs[len(dirs)-1].fd, previous.link, body, request.OperationID)
	if err != nil || !ordinaryRootDirectoriesUnchanged(dirs) || ordinaryVerifyManagedBootDirectory(previous.intent) != nil {
		return false, errOrdinaryUpgrade
	}
	return selected, nil
}

func ordinaryManagedPendingSelectedAt(dir int, previous ordinaryIntentLink, body []byte, operationID string) (bool, error) {
	handoff, present, err := ordinaryReadManagedHandoff(dir, previous.OperationID)
	_, ready, readyErr := ordinaryReadManagedBootFile(dir, "ready.json")
	if err != nil || readyErr != nil {
		return false, errOrdinaryUpgrade
	}
	if !present {
		if !ready {
			return false, errOrdinaryUpgrade
		}
		return false, nil
	}
	if len(body) == 0 || handoff.Previous != previous || handoff.Successor != (ordinaryIntentLink{OperationID: operationID, IntentSHA256: ordinaryDigestHex(body)}) {
		return false, errOrdinaryUpgrade
	}
	return true, nil
}

func ordinaryRunFencedTransition(ctx context.Context, dirs *ordinaryOperationDirectories, guardDirs []composeLaunchDirectory, guardFD, operationDir int, intent ordinaryUpgradeIntent, digest string, image ordinaryImageTarget, passwords ComposeInitPasswords) error {
	_, _, restoring, err := ordinaryReadRestoration(operationDir, intent, digest)
	if err != nil {
		return ordinaryUpgradePhase("restore-check", err)
	}
	var fence ComposeOfflineFence
	var address string
	if !restoring {
		if err := ordinaryPersistFenceIntent(intent.Fence); err != nil {
			return ordinaryUpgradePhase("fence-intent", err)
		}
		if err := ordinaryFenceDockerPerform(ctx, intent, passwords.Bootstrap, operationDir, &fence); err != nil {
			return ordinaryUpgradePhase("fence", err)
		}
		address = fence.DatabaseAddress
	} else {
		address, _, err = ordinaryObservedFenceEndpoint(ctx, intent, true)
		if err != nil {
			return ordinaryUpgradePhase("restore-network", err)
		}
	}
	observer, physical, err := ordinaryOpenControlObserver(ctx, address, passwords.Bootstrap, intent.Request.OperationID)
	if err != nil || !ordinarySamePhysical(physical, intent.Physical) {
		ordinaryCloseControlObserver(observer)
		return ordinaryUpgradePhase("fence-observer", errOrdinaryUpgrade)
	}
	closed := false
	defer func() {
		if !closed {
			ordinaryCloseControlObserver(observer)
		}
	}()
	records, err := ordinaryReadBackendRecords(dirs.backendPath, intent.Request.OperationID)
	if err != nil {
		return ordinaryUpgradePhase("settlement-records", err)
	}
	if err := ordinaryBoundedDrain(ctx, observer, physical, records, operationDir); err != nil {
		return ordinaryUpgradePhase("pre-fence-drain", err)
	}
	if err := ordinaryObserverRequireIntentSourceAbsent(ctx, observer, intent); err != nil {
		return ordinaryUpgradePhase("predecessor-catalog", err)
	}
	if ordinaryPinnedPredecessor(intent.Predecessor.CatalogClass) {
		if err := ordinaryVerifyC81Predecessor(ctx, observer, intent.Request.WorkingDirectory, intent.Predecessor, intent.Target.ActivationCommand, intent.Target.RotationCommand, true, ordinaryIntentC87(intent), ordinaryIntentC88(intent), ordinaryIntentC89(intent), ordinaryIntentC90(intent), ordinaryIntentC91(intent), ordinaryIntentC92(intent)); err != nil {
			return ordinaryUpgradePhase("c81-predecessor-recheck", err)
		}
	}
	if intent.LocalBootContinuity.Valid() {
		if err := ordinaryPreflightIntentContinuity(ctx, observer, physical, intent); err != nil {
			return ordinaryUpgradePhase("namespace-recheck", err)
		}
	}
	if err := ordinaryRecordNamespaceRecheck(ctx, operationDir, intent, digest, observer); err != nil {
		return ordinaryUpgradePhase("namespace-recheck", err)
	}
	if intent.ManagedBoot != nil && ordinaryVerifyManagedBootBaseline(ctx, observer, physical, intent.ManagedBoot, intent.LocalBootContinuity) != nil {
		return ordinaryUpgradePhase("managed-namespace", errOrdinaryUpgrade)
	}
	if !restoring {
		if err := ordinaryRunTargetParticipant(ctx, dirs, guardFD, intent, digest, image, passwords, address); err != nil {
			return ordinaryUpgradePhase("participant-execute", err)
		}
		records, err = ordinaryReadBackendRecords(dirs.backendPath, intent.Request.OperationID)
		if err != nil {
			return ordinaryUpgradePhase("settlement-records", err)
		}
		if err := ordinaryBoundedDrain(ctx, observer, physical, records, operationDir); err != nil {
			return ordinaryUpgradePhase("participant-drain", err)
		}
		if err := ordinaryVerifyTargetPostconditions(ctx, observer, intent, false); err != nil {
			return ordinaryUpgradePhase("postcondition", err)
		}
		if err := ordinaryRecordRestoration(operationDir, intent, digest, fence); err != nil {
			return ordinaryUpgradePhase("restore-intent", err)
		}
	} else if err := ordinaryVerifyTargetPostconditions(ctx, observer, intent, false); err != nil {
		return ordinaryUpgradePhase("postcondition", err)
	}
	if intent.ManagedBoot != nil && (ordinaryVerifyManagedBootDirectory(intent) != nil || ordinaryVerifyManagedBootBaseline(ctx, observer, physical, intent.ManagedBoot, intent.LocalBootContinuity) != nil) {
		return ordinaryUpgradePhase("managed-namespace", errOrdinaryUpgrade)
	}
	if err := ordinaryEnsureManagedAdmission(intent); err != nil {
		return ordinaryUpgradePhase("managed-admission", err)
	}
	if err := observer.Close(ctx); err != nil {
		return ordinaryUpgradePhase("observer-close", err)
	}
	closed = true
	if err := ordinaryRestoreFenceNetworks(ctx, intent.Fence.Request); err != nil {
		return ordinaryUpgradePhase("restore-network", err)
	}
	if err := ordinaryCommitReady(guardDirs, guardFD, operationDir, intent, digest); err != nil {
		return ordinaryUpgradePhase("ready", err)
	}
	return nil
}

// The activated managed successor's immutable fence contains only the exact
// predecessor identities authenticated before its handoff.
func ordinaryManagedFenceRestarters(intent ordinaryUpgradeIntent) map[string]string {
	if intent.Previous == nil {
		if (ordinaryIntentC87(intent) || ordinaryIntentC88(intent) || ordinaryIntentC89(intent) || ordinaryIntentC90(intent) || ordinaryIntentC91(intent) || ordinaryIntentC92(intent)) && (intent.Predecessor.CatalogClass == ordinaryPredecessorC81 || intent.Predecessor.CatalogClass == ordinaryPredecessorC84Exact || intent.Predecessor.CatalogClass == ordinaryPredecessorC85Exact || intent.Predecessor.CatalogClass == ordinaryPredecessorC87Exact || intent.Predecessor.CatalogClass == ordinaryPredecessorC88Exact || intent.Predecessor.CatalogClass == ordinaryPredecessorC89Exact || intent.Predecessor.CatalogClass == ordinaryPredecessorC90Exact || intent.Predecessor.CatalogClass == ordinaryPredecessorC91Exact) {
			for _, container := range intent.Fence.Containers {
				if container.Service == "houfeng-record-deletion-worker" {
					return map[string]string{container.Service: container.ID}
				}
			}
		}
		return nil
	}
	managedPrevious, err := ordinaryLinkedPredecessor(intent)
	if err != nil || managedPrevious == nil {
		return nil
	}
	if managedPrevious.ManagedBoot == nil {
		workerID, err := ordinaryRecordedWorkerID(ordinaryReadyPredecessor{link: *intent.Previous, intent: *managedPrevious})
		if err != nil || workerID == "" {
			return nil
		}
		return map[string]string{"houfeng-record-deletion-worker": workerID}
	}
	dirs, err := ordinaryOpenOperationDirectories(intent.Request.WorkingDirectory, intent.Previous.OperationID, false)
	if err != nil {
		return nil
	}
	defer dirs.Close()
	ids, err := ordinaryManagedRecordedInventoryIDs(dirs.dirs[len(dirs.dirs)-1].fd, *managedPrevious, intent.Previous.IntentSHA256)
	if err != nil || !composeLaunchDirectoriesUnchanged(dirs.dirs) {
		return nil
	}
	return ids
}

func ordinaryFenceDockerPerform(ctx context.Context, intent ordinaryUpgradeIntent, password string, operationDir int, result *ComposeOfflineFence) error {
	if err := fenceDockerBinary(); err != nil {
		return err
	}
	swarm, err := fenceDocker(ctx, "info", "--format", "{{.Swarm.LocalNodeState}}")
	if err != nil || strings.TrimSpace(string(swarm)) != "inactive" {
		return errComposeOfflineFence
	}
	return fencePerformWithDrain(ctx, intent.Fence.Request, result, func() error {
		observed, err := fenceInspect(ctx, intent.Request.DatabaseContainerID)
		if err != nil {
			return ordinaryUpgradePhase("pre-fence-drain", err)
		}
		var original fenceContainer
		for _, container := range intent.Fence.Containers {
			if container.ID == intent.Request.DatabaseContainerID {
				original = container
				break
			}
		}
		for _, current := range observed.anchor.Networks {
			for _, old := range original.Networks {
				if current.ID != old.ID {
					continue
				}
				endpoint, ok := fenceDBNetwork(observed, current.ID)
				if !ok {
					return ordinaryUpgradePhase("pre-fence-drain", errOrdinaryUpgrade)
				}
				observer, physical, err := ordinaryOpenControlObserver(ctx, endpoint.IP, password, intent.Request.OperationID)
				if err != nil || !ordinarySamePhysical(physical, intent.Physical) {
					ordinaryCloseControlObserver(observer)
					return ordinaryUpgradePhase("pre-fence-drain", errOrdinaryUpgrade)
				}
				defer ordinaryCloseControlObserver(observer)
				if err := ordinaryBoundedDrain(ctx, observer, physical, nil, operationDir); err != nil {
					return ordinaryUpgradePhase("pre-fence-drain", err)
				}
				if err := observer.Close(ctx); err != nil {
					return ordinaryUpgradePhase("pre-fence-drain", errOrdinaryUpgrade)
				}
				return nil
			}
		}
		// An exact replay can already have disconnected all original networks;
		// the isolated-network drain below still checks every client backend.
		return nil
	}, ordinaryManagedFenceRestarters(intent))
}

func ordinaryRunTargetParticipant(ctx context.Context, dirs *ordinaryOperationDirectories, guardFD int, intent ordinaryUpgradeIntent, digest string, image ordinaryImageTarget, passwords ComposeInitPasswords, address string) error {
	decoded, err := hex.DecodeString(digest)
	if err != nil || len(decoded) != 32 {
		return ordinaryUpgradePhase("participant-intent", errOrdinaryUpgrade)
	}
	var hash [32]byte
	copy(hash[:], decoded)
	binding := ordinaryNativeBinding{OperationID: intent.Request.OperationID, IntentSHA256: hash, AdminPath: filepath.Join(image.Directory, "houfeng-record-platform-admin"), AdminSHA256: image.AdminSHA256, GuardFD: guardFD}
	child, identity, err := ordinarySpawnNative(ctx, binding)
	if err != nil {
		return ordinaryUpgradePhase("participant-spawn", err)
	}
	joined := false
	defer func() {
		if !joined {
			cancelled, cancel := context.WithCancel(context.Background())
			cancel()
			_, _ = child.Join(cancelled)
		}
	}()
	if err := ordinaryRecordParticipant(dirs.dirs[len(dirs.dirs)-1].fd, intent.Request.OperationID, hash, identity); err != nil {
		return ordinaryUpgradePhase("participant-record", err)
	}
	input := ordinaryParticipantInput{Version: 1, OperationDirectory: dirs.path, DatabaseAddress: address, Passwords: ordinaryParticipantPasswords{Bootstrap: passwords.Bootstrap, Runtime: passwords.Runtime, PlatformAdmin: passwords.PlatformAdmin, DeletionWorker: passwords.DeletionWorker, Migrator: passwords.Migrator}}
	payload, err := json.Marshal(input)
	if err != nil {
		return ordinaryUpgradePhase("participant-execute", errOrdinaryUpgrade)
	}
	defer clear(payload)
	if err := child.Execute(payload); err != nil {
		return ordinaryUpgradePhase("participant-execute", err)
	}
	status, err := child.Join(ctx)
	joined = true
	if err != nil {
		return ordinaryUpgradePhase("participant-execute", err)
	}
	if status != ordinaryNativeSucceeded {
		return ordinaryUpgradePhase("participant-execute/"+string(status), errOrdinaryUpgrade)
	}
	return nil
}

func ordinaryRecreateTarget(ctx context.Context, operationDir int, intent ordinaryUpgradeIntent, digest, override string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	passwords, identities, err := ordinaryReadUpgradeCredentials(intent.Request)
	if err != nil || len(identities) != len(intent.Secrets) {
		return ordinaryUpgradePhase("credentials", errOrdinaryUpgrade)
	}
	for i := range identities {
		if !ordinarySecretMetadataMatches(identities[i], intent.Secrets[i]) {
			return ordinaryUpgradePhase("credentials", errOrdinaryUpgrade)
		}
	}
	recipe, err := ordinaryCaptureComposeRecipe(intent.Request.WorkingDirectory)
	if err != nil || !ordinaryEnvironmentMetadataMatches(recipe.Environment, intent.Recipe.Environment) {
		return ordinaryUpgradePhase("compose-recipe", errOrdinaryUpgrade)
	}
	commitment, err := ordinaryEnsureSecretCommitments(intent.Request, identities, recipe.Environment.SHA256, false)
	if errors.Is(err, errOrdinaryEnvironmentCommitment) {
		return ordinaryUpgradePhase("compose-recipe", errOrdinaryUpgrade)
	}
	if err != nil || commitment != intent.SecretCommitmentSHA256 {
		return ordinaryUpgradePhase("credentials", errOrdinaryUpgrade)
	}
	if _, err := ordinaryStageSecretFiles(intent); err != nil {
		return ordinaryUpgradePhase("secret-store", err)
	}
	if intent.ManagedBoot == nil && intent.LocalBootContinuity.Valid() && ordinaryStageBootContinuity(operationDir, intent.LocalBootContinuity, false) != nil {
		return ordinaryUpgradePhase("continuity-proof", errOrdinaryUpgrade)
	}
	dbCtx, cancelDB := context.WithTimeout(ctx, 30*time.Second)
	err = ordinaryRestoreDatabaseRestart(dbCtx, intent, digest, passwords.Bootstrap, operationDir)
	cancelDB()
	if err != nil {
		return ordinaryUpgradePhase("database-restart", err)
	}
	_, databaseHealth, err := ordinaryRuntimePIDAndHealth(ctx, intent.Request.DatabaseContainerID)
	if err != nil || databaseHealth != "healthy" {
		return ordinaryUpgradePhase("database-health", errOrdinaryUpgrade)
	}
	observer, physical, err := ordinaryOriginalObserver(ctx, intent.Request, intent.Fence, passwords.Bootstrap)
	if err != nil || !ordinarySamePhysical(physical, intent.Physical) {
		ordinaryCloseControlObserver(observer)
		return ordinaryUpgradePhase("database-recheck", errOrdinaryUpgrade)
	}
	if intent.LocalBootContinuity.Valid() {
		checkErr := ordinaryPreflightIntentContinuity(ctx, observer, physical, intent)
		if checkErr != nil {
			ordinaryCloseControlObserver(observer)
			return ordinaryUpgradePhase("namespace-recheck", checkErr)
		}
	}
	if intent.ManagedBoot == nil && ordinarySamePhysical(physical, intent.Physical) {
		proofCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		proofErr := ordinaryRecordRuntimeProof(proofCtx, observer, operationDir, intent, digest)
		cancel()
		if proofErr == nil {
			ordinaryCloseControlObserver(observer)
			return nil
		}
	}
	if intent.ManagedBoot == nil && intent.LocalBootContinuity.Valid() {
		if ordinaryStageBootContinuity(operationDir, intent.LocalBootContinuity, false) != nil || ordinaryPreflightIntentContinuity(ctx, observer, physical, intent) != nil {
			ordinaryCloseControlObserver(observer)
			return ordinaryUpgradePhase("namespace-recheck", errOrdinaryUpgrade)
		}
	}
	ordinaryCloseControlObserver(observer)
	var managedIDs map[string]string
	if intent.ManagedBoot != nil {
		recorded, present, err := ordinaryReadManagedInventory(operationDir, intent, digest)
		if err != nil {
			return ordinaryUpgradePhase("runtime-inventory", err)
		}
		if present {
			managedIDs, err = managedLocalBootDurableInventory(ctx, intent, operationDir, recorded)
			if err != nil {
				return ordinaryUpgradePhase("runtime-inventory", err)
			}
		}
	}
	if managedIDs == nil {
		for _, service := range ordinaryOneShotServices {
			step, cancel := context.WithTimeout(ctx, 2*time.Minute)
			_, err := ordinaryComposeCommand(step, intent, override, "up", "--detach", "--force-recreate", "--no-deps", "--no-build", "--pull", "never", service)
			if err != nil {
				if step.Err() != nil {
					err = step.Err()
				}
				cancel()
				return ordinaryUpgradePhase("recreate-start:"+service, err)
			}
			err = ordinaryWaitOneShot(step, intent, service)
			if err != nil {
				if step.Err() != nil {
					err = step.Err()
				}
				cancel()
				return ordinaryUpgradePhase("recreate-wait:"+service, err)
			}
			cancel()
		}
		for _, service := range ordinarySelectedLongRunningServices(intent) {
			step, cancel := context.WithTimeout(ctx, 2*time.Minute)
			args := []string{"up", "--detach", "--wait", "--wait-timeout", "110", "--force-recreate", "--no-deps", "--no-build", "--pull", "never", service}
			if intent.ManagedBoot != nil && service != "clamav" {
				args = []string{"up", "--detach", "--force-recreate", "--no-deps", "--no-build", "--pull", "never", service}
			}
			_, err := ordinaryComposeCommand(step, intent, override, args...)
			if err != nil {
				if step.Err() != nil {
					err = step.Err()
				}
				cancel()
				return ordinaryUpgradePhase("recreate-wait:"+service, err)
			}
			cancel()
		}
		if intent.ManagedBoot != nil {
			managedIDs, err = ordinarySealManagedInventory(ctx, intent, operationDir, digest)
			if err != nil {
				return ordinaryUpgradePhase("runtime-inventory", err)
			}
		}
	}
	if intent.ManagedBoot != nil {
		if err := ordinarySealManagedInitializer(ctx, intent, passwords.Bootstrap, managedIDs["houfeng-local-namespace-init"]); err != nil {
			return ordinaryUpgradePhase("managed-initializer", err)
		}
	}
	deadline, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	lastProofErr := error(errOrdinaryUpgrade)
	for {
		observer, physical, err := ordinaryOriginalObserver(deadline, intent.Request, intent.Fence, passwords.Bootstrap)
		if err == nil && ordinarySamePhysical(physical, intent.Physical) {
			proofErr := ordinaryRecordRuntimeProof(deadline, observer, operationDir, intent, digest)
			ordinaryCloseControlObserver(observer)
			if proofErr == nil {
				return nil
			}
			lastProofErr = proofErr
		} else {
			ordinaryCloseControlObserver(observer)
		}
		timer := time.NewTimer(500 * time.Millisecond)
		select {
		case <-deadline.Done():
			timer.Stop()
			return ordinaryUpgradePhase("runtime-proof", lastProofErr)
		case <-timer.C:
		}
	}
}

// A valid gate and inventory identify the existing deployment. Allow native
// restart backoff to finish without invoking Compose or replacing containers.
func ordinaryManagedReplayProof(ctx context.Context, operationDir int, intent ordinaryUpgradeIntent, digest string) error {
	passwords, _, err := ordinaryReadUpgradeCredentials(intent.Request)
	if err != nil {
		return ordinaryUpgradePhase("credentials", err)
	}
	deadline, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	ids, inventoryErr := managedLocalBootInventory(deadline, intent, operationDir, digest)
	admission, admissionErr := ordinaryCurrentManagedAdmission(intent)
	if inventoryErr != nil || admissionErr != nil || !ordinaryManagedReadyMatches(intent, admission) {
		return ordinaryUpgradePhase("runtime-inventory", errOrdinaryUpgrade)
	}
	observer, physical, observerErr := ordinaryOriginalObserver(deadline, intent.Request, intent.Fence, passwords.Bootstrap)
	defer ordinaryCloseControlObserver(observer)
	if observerErr != nil || physical.SystemIdentifier != intent.Physical.SystemIdentifier || physical.DatabaseOID != intent.Physical.DatabaseOID || ordinaryVerifyManagedBootBaseline(deadline, observer, physical, intent.ManagedBoot, admission.Continuity()) != nil {
		return ordinaryUpgradePhase("managed-namespace", errOrdinaryUpgrade)
	}
	for {
		processes, err := ordinaryVerifySelectedProcesses(deadline, intent)
		if err == nil {
			for _, process := range processes {
				if ids[process.Service] != process.ContainerID {
					return ordinaryUpgradePhase("runtime-inventory", errOrdinaryUpgrade)
				}
			}
			if ordinaryVerifyTargetPostconditions(deadline, observer, intent, true) == nil {
				return nil
			}
		}
		timer := time.NewTimer(500 * time.Millisecond)
		select {
		case <-deadline.Done():
			timer.Stop()
			return ordinaryUpgradePhase("runtime-proof", errOrdinaryUpgrade)
		case <-timer.C:
		}
	}
}

func ordinaryWaitOneShot(ctx context.Context, intent ordinaryUpgradeIntent, service string) error {
	var ids []string
	var err error
	if intent.ManagedBoot != nil {
		ids, err = fenceListProjectContainers(ctx, intent.Request.Project)
	} else {
		ids, err = fenceListContainers(ctx)
	}
	if err != nil {
		return errOrdinaryUpgrade
	}
	var found fenceObservation
	for _, id := range ids {
		observation, err := fenceInspect(ctx, id)
		if err != nil {
			return errOrdinaryUpgrade
		}
		if observation.anchor.Project != intent.Request.Project || observation.anchor.Service != service {
			continue
		}
		if found.anchor.ID != "" || observation.anchor.WorkingDirectory != intent.Request.WorkingDirectory || observation.anchor.Image != intent.Request.TargetImageID || observation.scheduler || observation.anchor.Restart != (fenceRestart{Name: "no"}) || (observation.state != "running" && observation.state != "exited") {
			return errOrdinaryUpgrade
		}
		found = observation
	}
	if found.anchor.ID == "" {
		return errOrdinaryUpgrade
	}
	started, restarts, _, err := ordinaryOneShotState(ctx, found.anchor.ID)
	if err != nil || restarts != 0 || started.IsZero() {
		return errOrdinaryUpgrade
	}
	status, err := fenceDocker(ctx, "wait", found.anchor.ID)
	if err != nil || string(bytes.TrimSpace(status)) != "0" {
		return errOrdinaryUpgrade
	}
	after, err := fenceInspect(ctx, found.anchor.ID)
	if err != nil || after.state != "exited" || after.anchor.Restart != (fenceRestart{Name: "no"}) || !fenceSameAnchors(found.anchor, after.anchor) {
		return errOrdinaryUpgrade
	}
	afterStarted, afterRestarts, exitCode, err := ordinaryOneShotState(ctx, found.anchor.ID)
	if err != nil || !afterStarted.Equal(started) || afterRestarts != 0 || exitCode != 0 {
		return errOrdinaryUpgrade
	}
	return nil
}

func ordinaryOneShotState(ctx context.Context, id string) (time.Time, int, int, error) {
	var started time.Time
	var restarts, exitCode int
	if !fenceID.MatchString(id) {
		return started, 0, 0, errOrdinaryUpgrade
	}
	body, err := fenceDocker(ctx, "inspect", "--format", "{{json .State.StartedAt}}\t{{json .RestartCount}}\t{{json .State.ExitCode}}", id)
	if err != nil {
		return started, 0, 0, errOrdinaryUpgrade
	}
	fields := bytes.Split(bytes.TrimSpace(body), []byte{'\t'})
	if len(fields) != 3 || json.Unmarshal(fields[0], &started) != nil || json.Unmarshal(fields[1], &restarts) != nil || json.Unmarshal(fields[2], &exitCode) != nil || restarts < 0 {
		return time.Time{}, 0, 0, errOrdinaryUpgrade
	}
	return started, restarts, exitCode, nil
}
