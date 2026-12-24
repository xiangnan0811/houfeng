//go:build linux

package deploy

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"net"
	"path/filepath"
	"reflect"
	"time"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/attachments"
)

func ordinaryOriginalObserver(ctx context.Context, request ordinaryUpgradeRequest, journal fenceJournal, password string) (*pgx.Conn, ordinaryPhysicalDatabase, error) {
	var database fenceContainer
	for _, container := range journal.Containers {
		if container.ID == request.DatabaseContainerID && container.Service == "db" {
			database = container
			break
		}
	}
	observed, err := fenceInspect(ctx, request.DatabaseContainerID)
	if err != nil || database.ID == "" || observed.state != "running" || !fenceSameAnchors(database, observed.anchor) || !fenceAllowedNetworks(database, observed, "", false) {
		return nil, ordinaryPhysicalDatabase{}, errOrdinaryUpgrade
	}
	for _, network := range database.Networks {
		endpoint, ok := fenceDBNetwork(observed, network.ID)
		if !ok || net.ParseIP(endpoint.IP) == nil {
			continue
		}
		conn, physical, err := ordinaryOpenControlObserver(ctx, endpoint.IP, password, request.OperationID)
		if err == nil {
			return conn, physical, nil
		}
		if ctx.Err() != nil {
			break
		}
	}
	return nil, ordinaryPhysicalDatabase{}, errOrdinaryUpgrade
}

// Capture a complete predecessor and target while holding the exclusive guard.
// No raw credential or private authority material is put into the intent.
func ordinaryCaptureUpgradeIntent(ctx context.Context, request ordinaryUpgradeRequest, dirs *ordinaryOperationDirectories, image ordinaryImageTarget, identities []ordinarySecretIdentity, passwords ComposeInitPasswords, commitment string, previous *ordinaryReadyPredecessor) (ordinaryUpgradeIntent, error) {
	var intent ordinaryUpgradeIntent
	var currentManaged attachments.ManagedLocalBootAdmission
	if previous != nil && previous.intent.ManagedBoot != nil {
		var err error
		currentManaged, err = ordinaryCurrentManagedAdmission(previous.intent)
		if err != nil {
			return intent, ordinaryUpgradePhase("managed-admission", errOrdinaryUpgrade)
		}
	}
	continuitySelected := previous != nil && (previous.intent.LocalBootContinuity.Valid() || (request.AcceptRecoveredLocalBoot && previous.intent.Request.RecoverLocalBoot))
	if previous != nil && previous.intent.ManagedBoot != nil {
		continuitySelected = currentManaged.Continuity().Valid()
	}
	if request.AcceptRecoveredLocalBoot && !continuitySelected {
		return intent, ordinaryUpgradePhase("ready-predecessor", errOrdinaryUpgrade)
	}
	if previous != nil && previous.intent.Request.RecoverLocalBoot && !request.AcceptRecoveredLocalBoot {
		return intent, ordinaryUpgradePhase("ready-predecessor", errOrdinaryUpgrade)
	}
	requestBody, err := json.Marshal(request)
	if err != nil || dirs == nil || len(identities) != len(ordinarySecretNames) {
		return intent, ordinaryUpgradePhase("predecessor-capture", errOrdinaryUpgrade)
	}
	renderRequest := request
	renderRequest.ManagedLocalBoot = request.ManagedLocalBoot || (previous != nil && previous.intent.ManagedBoot != nil)
	fenceRequest := ComposeOfflineFenceRequest{RecoveryID: request.OperationID, Project: request.Project, WorkingDirectory: request.WorkingDirectory, DatabaseContainerID: request.DatabaseContainerID, ControlConfigPath: dirs.fenceConfigPath}
	var allowed map[string]string
	if previous != nil && previous.intent.Target.WorkerSHA256 != "" {
		workerID, err := ordinaryRecordedWorkerID(*previous)
		if err != nil {
			return intent, ordinaryUpgradePhase("ready-predecessor", err)
		}
		allowed = map[string]string{"houfeng-record-deletion-worker": workerID}
	} else if previous == nil && (image.Contract.SchemaVersion == 87 || image.Contract.SchemaVersion == 88 || image.Contract.SchemaVersion == 89 || image.Contract.SchemaVersion == 90 || image.Contract.SchemaVersion == 91) {
		workerID, err := ordinaryDirectWorkerID(ctx, fenceRequest)
		if err != nil {
			return intent, ordinaryUpgradePhase("fence-inventory", err)
		}
		if workerID != "" {
			allowed = map[string]string{"houfeng-record-deletion-worker": workerID}
		}
	}
	journal, err := ordinaryCaptureFenceIntent(ctx, fenceRequest, allowed)
	if err != nil {
		return intent, ordinaryUpgradePhase("fence-inventory", err)
	}
	centerID, _, err := ordinaryCaptureSessionHMAC(ctx, request, journal)
	if err != nil {
		return intent, ordinaryUpgradePhase("session-witness", err)
	}
	observer, physical, err := ordinaryOriginalObserver(ctx, request, journal, passwords.Bootstrap)
	if err != nil {
		return intent, ordinaryUpgradePhase("predecessor-observer", err)
	}
	defer ordinaryCloseControlObserver(observer)
	catalog, err := ordinaryObservePredecessorCatalog(ctx, observer)
	if err != nil {
		return intent, ordinaryUpgradePhase("predecessor-catalog", err)
	}
	class := catalog.class
	if image.Contract.SchemaVersion == 85 || image.Contract.SchemaVersion == 87 || image.Contract.SchemaVersion == 88 || image.Contract.SchemaVersion == 89 || image.Contract.SchemaVersion == 90 || image.Contract.SchemaVersion == 91 {
		if catalog.legacyC84 {
			class = ordinaryPredecessorC84Exact
		} else if (image.Contract.SchemaVersion == 87 || image.Contract.SchemaVersion == 88 || image.Contract.SchemaVersion == 89 || image.Contract.SchemaVersion == 90 || image.Contract.SchemaVersion == 91) && catalog.legacyC85 {
			class = ordinaryPredecessorC85Exact
		} else if (image.Contract.SchemaVersion == 88 || image.Contract.SchemaVersion == 89 || image.Contract.SchemaVersion == 90 || image.Contract.SchemaVersion == 91) && catalog.legacyC87 {
			class = ordinaryPredecessorC87Exact
		} else if (image.Contract.SchemaVersion == 89 || image.Contract.SchemaVersion == 90 || image.Contract.SchemaVersion == 91) && catalog.legacyC88 {
			class = ordinaryPredecessorC88Exact
		} else if (image.Contract.SchemaVersion == 90 || image.Contract.SchemaVersion == 91) && catalog.legacyC89 {
			class = ordinaryPredecessorC89Exact
		} else if image.Contract.SchemaVersion == 91 && catalog.legacyC90 {
			class = ordinaryPredecessorC90Exact
		} else if (image.Contract.SchemaVersion == 85 && !catalog.currentC85) || (image.Contract.SchemaVersion == 87 && !catalog.currentC87) || (image.Contract.SchemaVersion == 88 && !catalog.currentC88) || (image.Contract.SchemaVersion == 89 && !catalog.currentC89) || (image.Contract.SchemaVersion == 90 && !catalog.currentC90) || (image.Contract.SchemaVersion == 91 && !catalog.currentC91) {
			return intent, ordinaryUpgradePhase("predecessor-catalog", errOrdinaryUpgrade)
		}
	}
	if (class == ordinaryPredecessorC81Exact && image.Contract.SchemaVersion != 82) || (class == ordinaryPredecessorC82Exact && image.Contract.SchemaVersion != 83) || (class == ordinaryPredecessorC83Exact && image.Contract.SchemaVersion != 84) || (class == ordinaryPredecessorC84Exact && image.Contract.SchemaVersion != 85 && image.Contract.SchemaVersion != 87 && image.Contract.SchemaVersion != 88 && image.Contract.SchemaVersion != 89 && image.Contract.SchemaVersion != 90 && image.Contract.SchemaVersion != 91) || (class == ordinaryPredecessorC85Exact && image.Contract.SchemaVersion != 87 && image.Contract.SchemaVersion != 88 && image.Contract.SchemaVersion != 89 && image.Contract.SchemaVersion != 90 && image.Contract.SchemaVersion != 91) || (class == ordinaryPredecessorC87Exact && image.Contract.SchemaVersion != 88 && image.Contract.SchemaVersion != 89 && image.Contract.SchemaVersion != 90 && image.Contract.SchemaVersion != 91) || (class == ordinaryPredecessorC88Exact && image.Contract.SchemaVersion != 89 && image.Contract.SchemaVersion != 90 && image.Contract.SchemaVersion != 91) || (class == ordinaryPredecessorC89Exact && image.Contract.SchemaVersion != 90 && image.Contract.SchemaVersion != 91) || (class == ordinaryPredecessorC90Exact && image.Contract.SchemaVersion != 91) {
		return intent, ordinaryUpgradePhase("predecessor-catalog", errOrdinaryUpgrade)
	}
	if previous == nil && (image.Contract.SchemaVersion == 87 || image.Contract.SchemaVersion == 88 || image.Contract.SchemaVersion == 89 || image.Contract.SchemaVersion == 90 || image.Contract.SchemaVersion == 91) {
		var worker, center fenceContainer
		for _, container := range journal.Containers {
			switch container.Service {
			case "houfeng":
				if center.ID != "" {
					return intent, ordinaryUpgradePhase("fence-inventory", errOrdinaryUpgrade)
				}
				center = container
			case "houfeng-record-deletion-worker":
				if worker.ID != "" {
					return intent, ordinaryUpgradePhase("fence-inventory", errOrdinaryUpgrade)
				}
				worker = container
			}
		}
		if center.ID == "" || (worker.ID != "" && (allowed[worker.Service] != worker.ID || worker.Image != center.Image)) || ((class == ordinaryPredecessorC85Exact || class == ordinaryPredecessorC87Exact || class == ordinaryPredecessorC88Exact || class == ordinaryPredecessorC89Exact || class == ordinaryPredecessorC90Exact || catalog.currentC87 || catalog.currentC88 || catalog.currentC89 || catalog.currentC90 || catalog.currentC91) && worker.ID == "") {
			return intent, ordinaryUpgradePhase("fence-inventory", errOrdinaryUpgrade)
		}
	}
	state, predecessor, err := ordinaryCapturePredecessorAuthority(filepath.Join(request.WorkingDirectory, "data", "records-authority"))
	if err != nil {
		return intent, ordinaryUpgradePhase("predecessor-authority", err)
	}
	predecessor.CatalogClass = class
	if ordinaryPinnedPredecessor(class) {
		predecessor.CatalogManifestSHA256 = hex.EncodeToString(catalog.head[:])
	}
	if err := ordinaryCaptureLaunchPredecessor(ctx, observer, request.WorkingDirectory, &predecessor); err != nil {
		return intent, ordinaryUpgradePhase("launch-predecessor", err)
	}
	if ordinaryPinnedPredecessor(class) && predecessor.RegistryRevision > 0 && predecessor.RegistryManifestSHA256 != predecessor.CatalogManifestSHA256 {
		return intent, ordinaryUpgradePhase("launch-predecessor", errOrdinaryUpgrade)
	}
	activation, err1 := state.ActivationCommand.MarshalBinary()
	rotation, err2 := state.MembershipRotation.MarshalBinary()
	if err1 != nil || err2 != nil {
		return intent, ordinaryUpgradePhase("predecessor-authority", errOrdinaryUpgrade)
	}
	if ordinaryPinnedPredecessor(class) {
		if err := ordinaryVerifyC81Predecessor(ctx, observer, request.WorkingDirectory, predecessor, activation, rotation, false, image.Contract.SchemaVersion == 87, image.Contract.SchemaVersion == 88, image.Contract.SchemaVersion == 89, image.Contract.SchemaVersion == 90, image.Contract.SchemaVersion == 91); err != nil {
			return intent, ordinaryUpgradePhase("c81-predecessor", err)
		}
	}
	if (catalog.currentC87 && image.Contract.SchemaVersion == 87 || catalog.currentC88 && image.Contract.SchemaVersion == 88 || catalog.currentC89 && image.Contract.SchemaVersion == 89 || catalog.currentC90 && image.Contract.SchemaVersion == 90 || catalog.currentC91 && image.Contract.SchemaVersion == 91) && ordinaryVerifyCurrentC87Predecessor(ctx, observer, request.WorkingDirectory, predecessor, image.Contract, activation, rotation) != nil {
		return intent, ordinaryUpgradePhase("c87-predecessor", errOrdinaryUpgrade)
	}
	if previous != nil {
		priorContract, err := ordinaryDecodeTargetContract(previous.intent.Target.ContractWire)
		if err != nil || !predecessor.RegistryOpened ||
			!((class == ordinaryPredecessorC81 && image.Contract.SourceIdentitySHA256 == previous.intent.Target.C81Identity) || (class == ordinaryPredecessorC81Exact && priorContract.SchemaVersion == 81 && image.Contract.SchemaVersion == 82) || (class == ordinaryPredecessorC82Exact && priorContract.SchemaVersion == 82 && image.Contract.SchemaVersion == 83) || (class == ordinaryPredecessorC83Exact && priorContract.SchemaVersion == 83 && image.Contract.SchemaVersion == 84) || (class == ordinaryPredecessorC84Exact && priorContract.SchemaVersion == 84 && (image.Contract.SchemaVersion == 85 || image.Contract.SchemaVersion == 87 || image.Contract.SchemaVersion == 88 || image.Contract.SchemaVersion == 89 || image.Contract.SchemaVersion == 90 || image.Contract.SchemaVersion == 91)) || (class == ordinaryPredecessorC85Exact && priorContract.SchemaVersion == 85 && (image.Contract.SchemaVersion == 87 || image.Contract.SchemaVersion == 88 || image.Contract.SchemaVersion == 89 || image.Contract.SchemaVersion == 90 || image.Contract.SchemaVersion == 91)) || (class == ordinaryPredecessorC87Exact && priorContract.SchemaVersion == 87 && (image.Contract.SchemaVersion == 88 || image.Contract.SchemaVersion == 89 || image.Contract.SchemaVersion == 90 || image.Contract.SchemaVersion == 91)) || (class == ordinaryPredecessorC88Exact && priorContract.SchemaVersion == 88 && (image.Contract.SchemaVersion == 89 || image.Contract.SchemaVersion == 90 || image.Contract.SchemaVersion == 91)) || (class == ordinaryPredecessorC89Exact && priorContract.SchemaVersion == 89 && (image.Contract.SchemaVersion == 90 || image.Contract.SchemaVersion == 91)) || (class == ordinaryPredecessorC90Exact && priorContract.SchemaVersion == 90 && image.Contract.SchemaVersion == 91)) ||
			!bytes.Equal(predecessor.CenterLaunch, previous.intent.Target.CenterLaunch) || !bytes.Equal(predecessor.ProcessorLaunch, previous.intent.Target.ProcessorLaunch) {
			return intent, ordinaryUpgradePhase("ready-predecessor-launch", errOrdinaryUpgrade)
		}
		processes, err := ordinaryVerifyReadyPredecessor(ctx, observer, physical, journal, previous.intent)
		if err != nil {
			return intent, ordinaryUpgradePhase("ready-predecessor", err)
		}
		if continuitySelected && previous.intent.ManagedBoot == nil && ordinaryRequireHistoricalRuntimeReceipt(*previous, processes) != nil {
			return intent, ordinaryUpgradePhase("ready-predecessor", errOrdinaryUpgrade)
		}
	}
	if err := observer.Close(ctx); err != nil {
		return intent, ordinaryUpgradePhase("predecessor-observer-close", errOrdinaryUpgrade)
	}
	pair, err := ordinaryBuildTargetLaunch(state, image)
	if err != nil || state.MembershipRotation == nil {
		return intent, ordinaryUpgradePhase("target-launch", errOrdinaryUpgrade)
	}
	contract, err3 := json.Marshal(image.Contract)
	recipe, err4 := ordinaryCaptureComposeRecipe(request.WorkingDirectory)
	workerSelected := image.WorkerSHA256 != nil
	override, err5 := ordinaryComposeOverride(renderRequest, continuitySelected, workerSelected, image.Contract.SchemaVersion == 85, image.Contract.SchemaVersion == 87 || image.Contract.SchemaVersion == 88 || image.Contract.SchemaVersion == 89 || image.Contract.SchemaVersion == 90 || image.Contract.SchemaVersion == 91)
	if err3 != nil {
		return intent, ordinaryUpgradePhase("target-manifest", errOrdinaryUpgrade)
	}
	if err4 != nil || err5 != nil {
		return intent, ordinaryUpgradePhase("compose-recipe", errOrdinaryUpgrade)
	}
	contract = append(contract, '\n')
	recipe.OverrideSHA256 = ordinaryDigestHex(override)
	intent = ordinaryUpgradeIntent{
		Version: 3, Request: request, RequestSHA256: ordinaryDigestHex(append(requestBody, '\n')), Secrets: identities,
		OldCenterContainerID: centerID, SecretCommitmentSHA256: commitment, Recipe: recipe, Physical: physical,
		Predecessor: predecessor, Fence: journal,
		Target: ordinaryTargetIntent{AdminSHA256: hex.EncodeToString(image.AdminSHA256[:]), CenterSHA256: hex.EncodeToString(image.CenterSHA256[:]), ProcessorSHA256: hex.EncodeToString(image.ProcessorSHA256[:]), ContractSHA256: ordinaryDigestHex(contract), ContractWire: contract, C81Identity: image.Contract.SourceIdentitySHA256, ActivationCommand: activation, RotationCommand: rotation, CenterLaunch: pair.centerBytes, ProcessorLaunch: pair.processorBytes},
	}
	if workerSelected {
		intent.Target.WorkerSHA256 = hex.EncodeToString(image.WorkerSHA256[:])
	}
	if previous != nil {
		intent.Version = 4
		intent.Previous = &previous.link
	}
	if err := ordinaryStageIntentComposeOverride(dirs.dirs[len(dirs.dirs)-1].fd, renderRequest, intent, continuitySelected); err != nil {
		return ordinaryUpgradeIntent{}, ordinaryUpgradePhase("compose-recipe", err)
	}
	policyCtx, cancelPolicy := context.WithTimeout(ctx, 30*time.Second)
	policy, services, err := ordinaryCaptureDatabaseRestart(policyCtx, renderRequest, recipe, commitment, continuitySelected, intent.Target.WorkerSHA256, intent.Target.ContractWire)
	currentWorker := ordinaryIntentC87(intent) || ordinaryIntentC88(intent) || ordinaryIntentC89(intent) || ordinaryIntentC90(intent) || ordinaryIntentC91(intent)
	if err == nil && (previous != nil || renderRequest.ManagedLocalBoot || currentWorker) {
		if err := ordinaryVerifySuccessorStorage(policyCtx, journal, services, currentWorker, class == ordinaryPredecessorC84Exact); err != nil {
			cancelPolicy()
			return ordinaryUpgradeIntent{}, ordinaryUpgradePhase("predecessor-storage", err)
		}
	}
	if err == nil && (image.Contract.SchemaVersion == 90 || image.Contract.SchemaVersion == 91) && (class == ordinaryPredecessorC84Exact || class == ordinaryPredecessorC85Exact || class == ordinaryPredecessorC87Exact || class == ordinaryPredecessorC88Exact || class == ordinaryPredecessorC89Exact) {
		storage, storageErr := ordinaryAttachmentStorageFromRecipe(services.Center)
		if storageErr != nil || (storage.backend == "local" && ordinaryLegacyCenterPrivateTemp(policyCtx, journal, services.Center) != nil) {
			cancelPolicy()
			return ordinaryUpgradeIntent{}, ordinaryUpgradePhase("predecessor-private-temp", errOrdinaryUpgrade)
		}
	}
	cancelPolicy()
	database, found := ordinaryIntentDatabase(intent)
	if err != nil || !found || database.Restart != policy {
		return ordinaryUpgradeIntent{}, ordinaryUpgradePhase("database-restart-recipe", errOrdinaryUpgrade)
	}
	if continuitySelected {
		mounts, mountErr := ordinaryNamespaceMountsFromRecipe(services.Namespace)
		if mountErr != nil || mounts.backend != "local" {
			return ordinaryUpgradeIntent{}, ordinaryUpgradePhase("namespace-preflight", errOrdinaryUpgrade)
		}
		if previous.intent.ManagedBoot != nil {
			intent.LocalBootContinuity = currentManaged.Continuity()
		} else if previous.intent.Request.RecoverLocalBoot {
			intent.LocalBootContinuity, err = ordinaryRetainedBootContinuity(ctx, *previous)
		} else {
			intent.LocalBootContinuity = previous.intent.LocalBootContinuity
		}
		if err != nil || !intent.LocalBootContinuity.Valid() {
			return ordinaryUpgradeIntent{}, ordinaryUpgradePhase("namespace-preflight", errOrdinaryUpgrade)
		}
		intent.ContinuityRoot, intent.ContinuityIdentityDir = mounts.blobRoot, mounts.identityDir
	}
	namespaceRecipe := services.Namespace
	baseline, err := ordinaryCaptureNamespaceBaseline(namespaceRecipe)
	if err != nil {
		return ordinaryUpgradeIntent{}, ordinaryUpgradePhase("namespace-preflight", err)
	}
	if image.Contract.SchemaVersion == 85 {
		mounts, mountErr := ordinaryNamespaceMountsFromRecipe(namespaceRecipe)
		if mountErr != nil || mounts.backend != "local" {
			return ordinaryUpgradeIntent{}, ordinaryUpgradePhase("namespace-preflight", errOrdinaryUpgrade)
		}
	}
	namespaceCtx, cancelNamespace := context.WithTimeout(ctx, 30*time.Second)
	namespaceObserver, namespacePhysical, err := ordinaryOriginalObserver(namespaceCtx, request, journal, passwords.Bootstrap)
	if err == nil && ordinarySamePhysical(namespacePhysical, physical) {
		err = ordinaryNamespacePreflight(namespaceCtx, namespaceRecipe, namespaceObserver, physical, class, intent.LocalBootContinuity)
		if err == nil && currentWorker {
			mounts, mountErr := ordinaryNamespaceMountsFromRecipe(namespaceRecipe)
			if mountErr != nil {
				err = errOrdinaryUpgrade
			} else if mounts.backend == "s3" {
				err = ordinaryS3NoLocalResponsibility(namespaceCtx, namespaceObserver)
			}
		}
	} else {
		err = errOrdinaryUpgrade
	}
	if err == nil && renderRequest.ManagedLocalBoot {
		device, inode, dirErr := ordinaryPrepareManagedBootDirectory(request.WorkingDirectory)
		if dirErr != nil {
			err = dirErr
		} else {
			intent.ManagedBoot, err = ordinaryCaptureManagedBootBaseline(namespaceCtx, namespaceObserver, namespaceRecipe, physical, class, intent.LocalBootContinuity, device, inode)
			if err == nil {
				intent.ManagedBoot.DependencyRoots, err = ordinaryCaptureManagedDependencyRoots(namespaceCtx, request)
			}
		}
		if err == nil && previous != nil && previous.intent.ManagedBoot != nil && !reflect.DeepEqual(intent.ManagedBoot, previous.intent.ManagedBoot) {
			err = errOrdinaryUpgrade
		}
	}
	if namespaceObserver != nil {
		closeCtx, cancelClose := context.WithTimeout(context.Background(), 2*time.Second)
		closeErr := namespaceObserver.Close(closeCtx)
		cancelClose()
		if err == nil && closeErr != nil {
			err = closeErr
		}
	}
	cancelNamespace()
	if err != nil {
		return ordinaryUpgradeIntent{}, ordinaryUpgradePhase("namespace-preflight", err)
	}
	intent.Namespace, err = ordinaryCaptureNamespaceBaseline(namespaceRecipe)
	if err != nil || intent.Namespace != baseline {
		return ordinaryUpgradeIntent{}, ordinaryUpgradePhase("namespace-preflight", errOrdinaryUpgrade)
	}
	if ordinaryValidateIntent(intent) != nil {
		return ordinaryUpgradeIntent{}, ordinaryUpgradePhase("intent", errOrdinaryUpgrade)
	}
	return intent, nil
}

func ordinaryImageMatchesIntent(image ordinaryImageTarget, intent ordinaryUpgradeIntent) bool {
	contract, err := json.Marshal(image.Contract)
	if err != nil {
		return false
	}
	contract = append(contract, '\n')
	worker := ""
	if image.WorkerSHA256 != nil {
		worker = hex.EncodeToString(image.WorkerSHA256[:])
	}
	return image.ImageID == intent.Request.TargetImageID && hex.EncodeToString(image.AdminSHA256[:]) == intent.Target.AdminSHA256 && hex.EncodeToString(image.CenterSHA256[:]) == intent.Target.CenterSHA256 && hex.EncodeToString(image.ProcessorSHA256[:]) == intent.Target.ProcessorSHA256 && worker == intent.Target.WorkerSHA256 && bytes.Equal(contract, intent.Target.ContractWire)
}

func ordinarySamePhysical(a, b ordinaryPhysicalDatabase) bool {
	return a.SystemIdentifier == b.SystemIdentifier && a.DatabaseOID == b.DatabaseOID && a.PostmasterStarted.Equal(b.PostmasterStarted)
}
