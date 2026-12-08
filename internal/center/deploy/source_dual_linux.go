//go:build linux

package deploy

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sys/unix"

	"houfeng/internal/center/platformmigrate"
	"houfeng/internal/center/recordauthority"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/store/migrate"
)

// This record is separate from the original source handoff. Its exact bytes
// authorize only this image, signed successor and subsequent closed launch.
type sourceDualTarget struct {
	Version                 int    `json:"version"`
	RecoveryID              string `json:"recovery_id"`
	SourceIntentSHA256      string `json:"source_intent_sha256"`
	SourcePreparationSHA256 string `json:"source_preparation_sha256"`
	EnrollmentSHA256        string `json:"enrollment_sha256"`
	ImageID                 string `json:"image_id"`
	CenterSHA256            string `json:"center_sha256"`
	ProcessorSHA256         string `json:"processor_sha256"`
	AdminSHA256             string `json:"admin_sha256"`
	Rotation                []byte `json:"rotation"`
	Revision                int64  `json:"revision"`
	Center                  []byte `json:"center"`
	Processor               []byte `json:"processor"`
}

func sourceDualReadTarget(dir int, rid string) (sourceDualTarget, []byte, bool, error) {
	var target sourceDualTarget
	if !fenceRID.MatchString(rid) {
		return target, nil, false, errComposeOfflineFence
	}
	var st unix.Stat_t
	statErr := unix.Fstatat(dir, rid+".dual-target", &st, unix.AT_SYMLINK_NOFOLLOW)
	if statErr != nil && statErr != unix.ENOENT {
		return target, nil, false, errComposeOfflineFence
	}
	if statErr == nil && (st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1) {
		return target, nil, false, errComposeOfflineFence
	}
	body, exists, err := fenceReadFile(dir, rid+".dual-target")
	if err != nil || !exists {
		return target, body, exists, err
	}
	if fenceDecode(body, &target) != nil || target.Version != 1 || target.RecoveryID != rid {
		return sourceDualTarget{}, nil, false, errComposeOfflineFence
	}
	canonical, err := json.Marshal(target)
	if err != nil || !bytes.Equal(body, canonical) {
		return sourceDualTarget{}, nil, false, errComposeOfflineFence
	}
	return target, body, true, nil
}

func sourceDualPublishTarget(dir int, config string, target sourceDualTarget, body []byte) error {
	if !fenceJournalDirMatches(config, dir) {
		return errComposeOfflineFence
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return errComposeOfflineFence
	}
	name := ".dual-target-" + hex.EncodeToString(random[:])
	fd, err := unix.Openat(dir, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return errComposeOfflineFence
	}
	f := os.NewFile(uintptr(fd), "dual target")
	defer func() { f.Close(); unix.Unlinkat(dir, name, 0) }()
	if n, err := f.Write(body); err != nil || n != len(body) || f.Sync() != nil {
		return errComposeOfflineFence
	}
	if unix.Renameat2(dir, name, dir, target.RecoveryID+".dual-target", unix.RENAME_NOREPLACE) != nil || unix.Fsync(dir) != nil || !fenceJournalDirMatches(config, dir) {
		return errComposeOfflineFence
	}
	_, actual, ok, err := sourceDualReadTarget(dir, target.RecoveryID)
	if err != nil || !ok || !bytes.Equal(body, actual) {
		return errComposeOfflineFence
	}
	return nil
}

// The verified snapshot reader classifies the exact stock C83 and current C84
// catalogs; ancestry must be the one direct successor of the sealed manifest.
func sourceDualCatalog(ctx context.Context, app *pgxpool.Pool, intent sourceLaunchIntent) (bool, string, error) {
	tx, err := app.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return false, "", errComposeOfflineFence
	}
	defer tx.Rollback(context.Background())
	id := intent.APPIdentity
	if ledgerAppIdentity(ctx, tx, RecordLedgerApplicationIdentity{ID: id.ID, SystemIdentifier: id.SystemIdentifier, DatabaseName: id.DatabaseName, DatabaseOID: id.DatabaseOID, Epoch: id.Epoch}) != nil {
		return false, "", errComposeOfflineFence
	}
	s, err := migrate.ReadOrdinaryComposeAppACLSnapshotInTransaction(ctx, tx)
	if err != nil || s.LegacyC80 || s.LegacyC81 || s.LegacyC82 || s.Manifest.Head == nil || len(s.Manifest.Manifests) == 0 {
		return false, "", errComposeOfflineFence
	}
	last := s.Manifest.Manifests[len(s.Manifest.Manifests)-1]
	head := hex.EncodeToString(s.Manifest.Head.ManifestDigest[:])
	if s.LegacyC83 {
		if head != intent.Predecessor.ManifestSHA256 {
			return false, "", errComposeOfflineFence
		}
	} else if hex.EncodeToString(last.PreviousManifestDigest[:]) != intent.Predecessor.ManifestSHA256 || len(s.Manifest.Manifests) < 2 || hex.EncodeToString(s.Manifest.Manifests[len(s.Manifest.Manifests)-2].ManifestDigest[:]) != intent.Predecessor.ManifestSHA256 {
		return false, "", errComposeOfflineFence
	}
	privileges, err := migrate.ParseCanonicalPrivilegeSetBodyV2(last.CanonicalPrivilegeSet)
	if err != nil || len(privileges.RoleBindings) != 3 || last.MigratorCatalogRole != composeMigratorRole {
		return false, "", errComposeOfflineFence
	}
	roles := map[migrate.AppACLSubject]string{}
	for _, b := range privileges.RoleBindings {
		roles[b.Subject] = b.CatalogRole
	}
	if roles[migrate.AppACLSubjectCenterRuntime] != composeRuntimeRole || roles[migrate.AppACLSubjectPlatformAdmin] != composeAdminRole || roles[migrate.AppACLSubjectRecordDeletionWorker] != composeDeletionWorkerRole || tx.Commit(ctx) != nil {
		return false, "", errComposeOfflineFence
	}
	return s.LegacyC83, head, nil
}

func sourceDualRegistry(ctx context.Context, app *pgxpool.Pool, intent sourceLaunchIntent, prep sourceLaunchPreparation, old, target composeBirthLaunchPair, oldCatalog bool, head string) (bool, error) {
	reg, manifest, actualHead, err := ordinaryParticipantRegistry(ctx, app, false)
	if err != nil || reg == nil || reg.opened || reg.runtimeRole != composeRuntimeRole || reg.workerRole != composeDeletionWorkerRole || head != actualHead {
		return false, errComposeOfflineFence
	}
	co, po, ct, pt, err := sourceLaunchFiles(intent.Target.Directory, old, target)
	if err != nil {
		return false, errComposeOfflineFence
	}
	if reg.revision == prep.Revision && manifest == intent.Predecessor.ManifestSHA256 && bytes.Equal(reg.centerBytes, old.centerBytes) && bytes.Equal(reg.processorBytes, old.processorBytes) && co && po {
		return false, nil
	}
	if !oldCatalog && reg.revision == prep.Revision+1 && manifest == head && bytes.Equal(reg.centerBytes, target.centerBytes) && bytes.Equal(reg.processorBytes, target.processorBytes) && (co || ct) && (po || pt) {
		return true, nil
	}
	return false, errComposeOfflineFence
}

// A prospective V2 state is not durable evidence until its successor is
// published. Authenticate the receipt against the actual durable state first.
func sourceDualPreviewAuthority(root, deploymentID string) (recordauthority.VerifiedComposeState, error) {
	durable, err := recordauthority.LoadComposeState(root)
	if err != nil || string(durable.DeploymentID) != deploymentID ||
		(durable.MembershipVersion != 1 && durable.MembershipVersion != 2) ||
		recordauthority.VerifyActivationReceipt(root, durable) != nil {
		return recordauthority.VerifiedComposeState{}, errComposeOfflineFence
	}
	preview, err := recordauthority.PreviewComposeMembershipV2(root)
	if err != nil || preview.MembershipVersion != 2 || preview.MembershipRotation == nil ||
		preview.DeploymentID != durable.DeploymentID || preview.ActivationCommand != durable.ActivationCommand ||
		preview.DatabasePassword() != durable.DatabasePassword() ||
		(durable.MembershipVersion == 2 && !sameVerifiedComposeAuthorityState(preview, durable)) ||
		recordauthority.VerifyActivationReceipt(root, durable) != nil {
		return recordauthority.VerifiedComposeState{}, errComposeOfflineFence
	}
	return preview, nil
}

// PrepareComposeSourceDualAdmission advances only the sealed, stopped source;
// it never opens the launch gate or starts either workload.
func PrepareComposeSourceDualAdmission(ctx context.Context, r ComposeOfflineFenceRequest, targetImageID string, open func(context.Context, ComposeOfflineFence, SourceMaintenanceConfig) (SourceLaunchContinuationAccess, error)) (SourceLaunchContinuation, error) {
	var result SourceLaunchContinuation
	if ctx == nil || open == nil || !fenceRequestValid(r) || os.Getuid() != composeLaunchPublisherUID || os.Geteuid() != composeLaunchPublisherUID || !strings.HasPrefix(targetImageID, "sha256:") || !fenceID.MatchString(strings.TrimPrefix(targetImageID, "sha256:")) {
		return result, errComposeOfflineFence
	}
	cfg, err := LoadSourceMaintenanceConfig(r.ControlConfigPath)
	if err != nil {
		return result, errComposeOfflineFence
	}
	err = withMaintenanceGuardFD(ctx, cfg.GuardDirectory, cfg.GuardIdentity, true, func(guard int) error {
		dir, err := sourceLaunchOpenExistingJournal(r.ControlConfigPath)
		if err != nil {
			return errComposeOfflineFence
		}
		defer unix.Close(dir)
		if sourceLaunchNoJournalRepair(dir, r.RecoveryID) != nil || fenceValidateDocker(ctx) != nil {
			return errComposeOfflineFence
		}
		intent, intentBytes, ok, err := readSourceLaunchIntent(dir, r.RecoveryID)
		if err != nil || !ok || intent.Predecessor.Revision >= math.MaxInt64-1 {
			return errComposeOfflineFence
		}
		prep, prepBytes, ok, err := sourceLaunchReadPreparation(dir, r.RecoveryID)
		if err != nil || !ok {
			return errComposeOfflineFence
		}
		project, fence, err := sourceLaunchObserveFence(ctx, r, cfg, guard, dir)
		if err != nil || !sourceLaunchIntentHeaderValid(intent, r, cfg, fence) {
			return errComposeOfflineFence
		}
		observed, err := observeSourceLaunchTarget(r, project)
		if err != nil || observed != intent.Target || observed.revalidateDirectory() != nil || sourceLaunchCheckPublisher(intent.Target.Directory) != nil {
			return errComposeOfflineFence
		}
		checkFence := func() error {
			project, err := sourceLaunchFenceObservation(ctx, r, cfg, guard, dir, fence)
			if err != nil {
				return errComposeOfflineFence
			}
			t, err := observeSourceLaunchTarget(r, project)
			if err != nil || t != intent.Target || t.revalidateDirectory() != nil {
				return errComposeOfflineFence
			}
			_, current, ok, err := readSourceLaunchIntent(dir, r.RecoveryID)
			if err != nil || !ok || !bytes.Equal(current, intentBytes) {
				return errComposeOfflineFence
			}
			_, current, ok, err = sourceLaunchReadPreparation(dir, r.RecoveryID)
			if err != nil || !ok || !bytes.Equal(current, prepBytes) {
				return errComposeOfflineFence
			}
			return nil
		}
		access, err := open(ctx, fence, cfg)
		if err != nil {
			return err
		}
		if access.Close != nil {
			defer access.Close()
		}
		if access.App == nil || access.Owner == nil || access.Close == nil || access.VerifyCompletedEnrollment == nil || sourceLaunchCheckOwner(ctx, access.App, access.Owner) != nil {
			return errComposeOfflineFence
		}
		enrollment, err := access.VerifyCompletedEnrollment(ctx, intent.APPIdentity, intent.DeploymentID)
		if err != nil || enrollment == [32]byte{} {
			return errComposeOfflineFence
		}
		id := sha256.Sum256(intentBytes)
		sealedCenter, e1 := recordbirth.DecodeLaunchBinding(intent.Predecessor.CenterBinding)
		sealedProcessor, e2 := recordbirth.DecodeLaunchBinding(intent.Predecessor.ProcessorBinding)
		if e1 != nil || e2 != nil {
			return errComposeOfflineFence
		}
		_, old, err := sourceLaunchPairs(intent, sealedCenter.BinaryDigest, sealedProcessor.BinaryDigest)
		if err != nil {
			return errComposeOfflineFence
		}
		expectedPrep := sourceLaunchPreparation{Version: 1, RecoveryID: r.RecoveryID, IntentSHA256: hex.EncodeToString(id[:]), EnrollmentSHA256: hex.EncodeToString(enrollment[:]), Revision: intent.Predecessor.Revision + 1, Center: old.centerBytes, Processor: old.processorBytes}
		expectedPrepBytes, err := json.Marshal(expectedPrep)
		if err != nil || !bytes.Equal(expectedPrepBytes, prepBytes) {
			return errComposeOfflineFence
		}
		var predecessor [32]byte
		decoded, err := hex.DecodeString(intent.Predecessor.ManifestSHA256)
		if err != nil || len(decoded) != len(predecessor) {
			return errComposeOfflineFence
		}
		copy(predecessor[:], decoded)
		root := filepath.Join(r.WorkingDirectory, "data", "records-authority")
		receipt, err := ordinaryReadAuthorityComponent(root, "activation-receipt.json", 16<<10)
		if err != nil || ordinaryDigestHex(receipt) != intent.Predecessor.ActivationReceiptSHA256 {
			return errComposeOfflineFence
		}
		state, err := sourceDualPreviewAuthority(root, intent.DeploymentID)
		if err != nil {
			return errComposeOfflineFence
		}
		activation, e1 := state.ActivationCommand.MarshalBinary()
		rotation, e2 := state.MembershipRotation.MarshalBinary()
		if e1 != nil || e2 != nil || !bytes.Equal(activation, intent.Predecessor.Activation) {
			return errComposeOfflineFence
		}
		centerDigest, processorDigest, adminDigest, err := measureSourceLaunchImage(ctx, targetImageID, hex.EncodeToString(id[:]), true)
		selfDigest, selfErr := recordbirth.DigestExecutable("/proc/self/exe")
		if err != nil || selfErr != nil || selfDigest != adminDigest {
			return errComposeOfflineFence
		}
		center, processor := old.center, old.processor
		center.BinaryDigest, processor.BinaryDigest = centerDigest, processorDigest
		target, err := encodeComposeBirthLaunchPair(center, processor)
		if err != nil {
			return errComposeOfflineFence
		}
		prepDigest := sha256.Sum256(prepBytes)
		wanted := sourceDualTarget{Version: 1, RecoveryID: r.RecoveryID, SourceIntentSHA256: hex.EncodeToString(id[:]), SourcePreparationSHA256: hex.EncodeToString(prepDigest[:]), EnrollmentSHA256: hex.EncodeToString(enrollment[:]), ImageID: targetImageID, CenterSHA256: hex.EncodeToString(centerDigest[:]), ProcessorSHA256: hex.EncodeToString(processorDigest[:]), AdminSHA256: hex.EncodeToString(adminDigest[:]), Rotation: rotation, Revision: prep.Revision + 1, Center: target.centerBytes, Processor: target.processorBytes}
		body, err := json.Marshal(wanted)
		if err != nil {
			return errComposeOfflineFence
		}
		_, existing, prepared, err := sourceDualReadTarget(dir, r.RecoveryID)
		if err != nil || prepared && !bytes.Equal(body, existing) {
			return errComposeOfflineFence
		}
		check := func() (bool, bool, error) {
			if checkFence() != nil {
				return false, false, errComposeOfflineFence
			}
			if prepared {
				_, actual, ok, err := sourceDualReadTarget(dir, r.RecoveryID)
				if err != nil || !ok || !bytes.Equal(actual, body) {
					return false, false, errComposeOfflineFence
				}
			}
			actualReceipt, err := ordinaryReadAuthorityComponent(root, "activation-receipt.json", 16<<10)
			if err != nil || !bytes.Equal(actualReceipt, receipt) {
				return false, false, errComposeOfflineFence
			}
			again, err := access.VerifyCompletedEnrollment(ctx, intent.APPIdentity, intent.DeploymentID)
			if err != nil || again != enrollment {
				return false, false, errComposeOfflineFence
			}
			source, err := readSourceAdmission(ctx, access.App)
			if err != nil || source == nil || source.Mode != "active" || source.Generation != 1 || source.DeploymentID != intent.DeploymentID || source.Witness != intent.WitnessIdentity {
				return false, false, errComposeOfflineFence
			}
			legacy, head, err := sourceDualCatalog(ctx, access.App, intent)
			if err != nil {
				return false, false, errComposeOfflineFence
			}
			staged, err := sourceDualRegistry(ctx, access.App, intent, prep, old, target, legacy, head)
			return legacy, staged, err
		}
		legacy, staged, err := check()
		if err != nil {
			return errComposeOfflineFence
		}
		if !prepared {
			current, err := recordauthority.LoadComposeState(root)
			reg, _, _, regErr := ordinaryParticipantRegistry(ctx, access.App, false)
			if !legacy || staged || err != nil || current.MembershipVersion != 1 || current.MembershipRotation != nil || regErr != nil || sourceLaunchVerifySnapshot(ctx, access.App, intent, reg) != nil {
				return errComposeOfflineFence
			}
			if sourceDualPublishTarget(dir, r.ControlConfigPath, wanted, body) != nil {
				return errComposeOfflineFence
			}
			prepared = true
		}
		_, currentBody, ok, err := sourceDualReadTarget(dir, r.RecoveryID)
		if err != nil || !ok || !bytes.Equal(currentBody, body) || unix.Fsync(dir) != nil || !fenceJournalDirMatches(r.ControlConfigPath, dir) {
			return errComposeOfflineFence
		}
		legacy, staged, err = check()
		if err != nil {
			return errComposeOfflineFence
		}
		if legacy {
			current, stateErr := recordauthority.LoadComposeState(root)
			reg, _, _, regErr := ordinaryParticipantRegistry(ctx, access.App, false)
			if staged || stateErr != nil || current.MembershipVersion != 1 || current.MembershipRotation != nil || regErr != nil || sourceLaunchVerifySnapshot(ctx, access.App, intent, reg) != nil {
				return errComposeOfflineFence
			}
			if _, err := migrate.ConvergeSourceComposeAppACLCurrentC84(ctx, access.Owner, composeRuntimeRole, composeAdminRole, composeDeletionWorkerRole, predecessor); err != nil {
				return err
			}
		}
		legacy, staged, err = check()
		if err != nil || legacy {
			return errComposeOfflineFence
		}
		preparedState, err := recordauthority.PrepareComposeMembershipV2(root)
		if err != nil || preparedState.MembershipRotation == nil || recordauthority.VerifyActivationReceipt(root, preparedState) != nil {
			return errComposeOfflineFence
		}
		actualActivation, e1 := preparedState.ActivationCommand.MarshalBinary()
		actualRotation, e2 := preparedState.MembershipRotation.MarshalBinary()
		if e1 != nil || e2 != nil || !bytes.Equal(actualActivation, activation) || !bytes.Equal(actualRotation, rotation) {
			return errComposeOfflineFence
		}
		targetDigest := sha256.Sum256(body)
		w := intent.WitnessIdentity
		if w.Epoch > math.MaxInt64 {
			return errComposeOfflineFence
		}
		roles := platformmigrate.AppRoleSetV2{CenterRuntime: composeRuntimeRole, PlatformAdmin: composeAdminRole, DeletionWorker: composeDeletionWorkerRole, Migrator: composeMigratorRole}
		projection := migrate.SourceComposeMembershipC84{Activation: activation, Rotation: rotation, RID: r.RecoveryID, IntentDigest: targetDigest, PredecessorManifest: predecessor, PreparedRevision: prep.Revision, CenterPredecessor: old.centerBytes, ProcessorPredecessor: old.processorBytes, CenterTarget: target.centerBytes, ProcessorTarget: target.processorBytes, WitnessID: w.ID, WitnessSystemIdentifier: w.SystemIdentifier, WitnessOID: w.DatabaseOID, WitnessDatabase: w.DatabaseName, WitnessEpoch: int64(w.Epoch), EnrollmentActivation: enrollment}
		rotationReceipt, err := migrate.ProjectSourceComposeMembershipC84(ctx, access.Owner, roles, projection)
		if err != nil {
			return err
		}
		if recordauthority.PersistMembershipRotationReceipt(root, preparedState, rotationReceipt) != nil || recordauthority.VerifyMembershipRotationReceipt(root, preparedState) != nil || recordauthority.VerifyActivationReceipt(root, preparedState) != nil {
			return errComposeOfflineFence
		}
		legacy, staged, err = check()
		if err != nil || legacy {
			return errComposeOfflineFence
		}
		if !staged {
			tx, err := access.Owner.Begin(ctx)
			if err != nil {
				return errComposeOfflineFence
			}
			defer tx.Rollback(context.Background())
			var revision int64
			if _, err = tx.Exec(ctx, `set local synchronous_commit = 'local'`); err != nil {
				return errComposeOfflineFence
			}
			var current composeBirthLaunchRegistry
			var manifest, head []byte
			if err = tx.QueryRow(ctx, `select l.revision,l.opened,l.runtime_principal::text,l.worker_principal::text,l.center_binding,l.processor_binding,l.manifest_digest,h.manifest_digest from record_platform_internal.record_birth_launch_state l join public.app_acl_manifest_head h on h.singleton where l.singleton for update of l for share of h`).Scan(&current.revision, &current.opened, &current.runtimeRole, &current.workerRole, &current.centerBytes, &current.processorBytes, &manifest, &head); err != nil || current.opened || current.revision != prep.Revision || current.runtimeRole != composeRuntimeRole || current.workerRole != composeDeletionWorkerRole || !bytes.Equal(current.centerBytes, old.centerBytes) || !bytes.Equal(current.processorBytes, old.processorBytes) || hex.EncodeToString(manifest) != intent.Predecessor.ManifestSHA256 || bytes.Equal(manifest, head) {
				return errComposeOfflineFence
			}
			if err = tx.QueryRow(ctx, `select record_platform_internal.record_birth_launch_stage($1::bytea,$2::bytea,$3::name,$4::name,$5::bigint)`, target.centerBytes, target.processorBytes, composeRuntimeRole, composeDeletionWorkerRole, prep.Revision).Scan(&revision); err != nil || revision != prep.Revision+1 || tx.Commit(ctx) != nil {
				return errComposeOfflineFence
			}
		}
		legacy, staged, err = check()
		if err != nil || legacy || !staged || replaceOrdinaryComposeBirthLaunchPair(intent.Target.Directory, old, target) != nil {
			return errComposeOfflineFence
		}
		legacy, staged, err = check()
		_, _, ct, pt, fileErr := sourceLaunchFiles(intent.Target.Directory, old, target)
		if err != nil || legacy || !staged || fileErr != nil || !ct || !pt || recordauthority.VerifyMembershipRotationReceipt(root, preparedState) != nil || recordauthority.VerifyActivationReceipt(root, preparedState) != nil {
			return errComposeOfflineFence
		}
		result = SourceLaunchContinuation{RecoveryID: r.RecoveryID, Revision: prep.Revision + 1, Status: "dual_prepared_closed"}
		return nil
	})
	if err != nil {
		return SourceLaunchContinuation{}, err
	}
	return result, nil
}
