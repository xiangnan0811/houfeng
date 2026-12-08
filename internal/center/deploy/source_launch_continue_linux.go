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

	"houfeng/internal/center/recordauthority"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/sourceretirement"
	"houfeng/internal/center/store/migrate"
)

// The preparation identifies a single forward transition; it is not evidence
// of enrollment or permission to use an otherwise changed source.
type sourceLaunchPreparation struct {
	Version          int    `json:"version"`
	RecoveryID       string `json:"recovery_id"`
	IntentSHA256     string `json:"intent_sha256"`
	EnrollmentSHA256 string `json:"enrollment_sha256"`
	Revision         int64  `json:"revision"`
	Center           []byte `json:"center"`
	Processor        []byte `json:"processor"`
}

type sourceLaunchPhase int

const (
	sourceLaunchInvalid sourceLaunchPhase = iota
	sourceLaunchOldOpen
	sourceLaunchOldClosed
	sourceLaunchTargetClosed
)

func sourceLaunchClassify(reg *composeBirthLaunchRegistry, p sourceLaunchPredecessor, target composeBirthLaunchPair, prepared bool, centerOld, processorOld, centerTarget, processorTarget bool) sourceLaunchPhase {
	if reg == nil || reg.runtimeRole != p.RuntimeRole || reg.workerRole != p.WorkerRole || p.Revision <= 0 || p.Revision == math.MaxInt64 {
		return sourceLaunchInvalid
	}
	if reg.revision == p.Revision && bytes.Equal(reg.centerBytes, p.CenterBinding) && bytes.Equal(reg.processorBytes, p.ProcessorBinding) && centerOld && processorOld {
		if reg.opened {
			return sourceLaunchOldOpen
		}
		return sourceLaunchOldClosed
	}
	if prepared && !reg.opened && reg.revision == p.Revision+1 && bytes.Equal(reg.centerBytes, target.centerBytes) && bytes.Equal(reg.processorBytes, target.processorBytes) && (centerOld || centerTarget) && (processorOld || processorTarget) {
		return sourceLaunchTargetClosed
	}
	return sourceLaunchInvalid
}

func sourceLaunchOpenExistingJournal(config string) (int, error) {
	parent, err := sourceConfigParent(config)
	if err != nil {
		return -1, errComposeOfflineFence
	}
	defer unix.Close(parent)
	if !privateSourceConfigParent(parent) {
		return -1, errComposeOfflineFence
	}
	fd, err := unix.Openat2(parent, "fences", &unix.OpenHow{Flags: uint64(unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW), Resolve: maintenanceGuardResolve})
	if err != nil {
		return -1, errComposeOfflineFence
	}
	if !fenceJournalDirMatches(config, fd) {
		unix.Close(fd)
		return -1, errComposeOfflineFence
	}
	return fd, nil
}

// Existing fence readers repair a two-link publication cut. Continuation is
// observation-only until its preparation is published, so reject such files.
func sourceLaunchNoJournalRepair(dir int, rid string) error {
	fd, err := unix.Openat(dir, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return errComposeOfflineFence
	}
	f := os.NewFile(uintptr(fd), "fence directory")
	names, err := f.Readdirnames(-1)
	f.Close()
	if err != nil {
		return errComposeOfflineFence
	}
	for _, name := range names {
		if !strings.HasSuffix(name, ".json") && name != rid+".launch-intent" && name != rid+".launch-preparation" {
			continue
		}
		var st unix.Stat_t
		if unix.Fstatat(dir, name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 {
			return errComposeOfflineFence
		}
	}
	return nil
}

func sourceLaunchReadPreparation(dir int, rid string) (sourceLaunchPreparation, []byte, bool, error) {
	var p sourceLaunchPreparation
	body, ok, err := fenceReadFile(dir, rid+".launch-preparation")
	if err != nil || !ok {
		return p, body, ok, err
	}
	if fenceDecode(body, &p) != nil || p.Version != 1 || p.RecoveryID != rid || !fenceID.MatchString(p.IntentSHA256) || !fenceID.MatchString(p.EnrollmentSHA256) || p.Revision <= 1 || len(p.Center) == 0 || len(p.Processor) == 0 {
		return sourceLaunchPreparation{}, nil, false, errComposeOfflineFence
	}
	return p, body, true, nil
}

// Atomic no-replace publication has a single link even after a crash.
func sourceLaunchPublishPreparation(dir int, config string, p sourceLaunchPreparation) error {
	body, err := json.Marshal(p)
	if err != nil || !fenceJournalDirMatches(config, dir) {
		return errComposeOfflineFence
	}
	var random [16]byte
	if _, err = rand.Read(random[:]); err != nil {
		return errComposeOfflineFence
	}
	name := ".launch-preparation-" + hex.EncodeToString(random[:])
	fd, err := unix.Openat(dir, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return errComposeOfflineFence
	}
	f := os.NewFile(uintptr(fd), "launch preparation")
	defer func() { f.Close(); unix.Unlinkat(dir, name, 0) }()
	if n, e := f.Write(body); e != nil || n != len(body) || f.Sync() != nil {
		return errComposeOfflineFence
	}
	if unix.Renameat2(dir, name, dir, p.RecoveryID+".launch-preparation", unix.RENAME_NOREPLACE) != nil || unix.Fsync(dir) != nil || !fenceJournalDirMatches(config, dir) {
		return errComposeOfflineFence
	}
	_, actual, ok, err := sourceLaunchReadPreparation(dir, p.RecoveryID)
	if err != nil || !ok || !bytes.Equal(body, actual) {
		return errComposeOfflineFence
	}
	return nil
}

func sourceLaunchPairs(intent sourceLaunchIntent, centerDigest, processorDigest [32]byte) (composeBirthLaunchPair, composeBirthLaunchPair, error) {
	center, e1 := recordbirth.DecodeLaunchBinding(intent.Predecessor.CenterBinding)
	processor, e2 := recordbirth.DecodeLaunchBinding(intent.Predecessor.ProcessorBinding)
	other := processor
	other.ProcessKind, other.BinaryDigest = center.ProcessKind, center.BinaryDigest
	if e1 != nil || e2 != nil || center.ProcessKind != "center" || processor.ProcessKind != "content-processor" || other != center || center.DeploymentID != intent.DeploymentID || center.SourceGeneration != 0 || center.BirthInstalled || center.Witness != (sourceretirement.DomainIdentity{}) || center.BinaryDigest != centerDigest || processor.BinaryDigest != processorDigest {
		return composeBirthLaunchPair{}, composeBirthLaunchPair{}, errComposeOfflineFence
	}
	old, err := encodeComposeBirthLaunchPair(center, processor)
	if err != nil || !bytes.Equal(old.centerBytes, intent.Predecessor.CenterBinding) || !bytes.Equal(old.processorBytes, intent.Predecessor.ProcessorBinding) {
		return composeBirthLaunchPair{}, composeBirthLaunchPair{}, errComposeOfflineFence
	}
	center.SourceGeneration, center.Witness = 1, intent.WitnessIdentity
	processor.SourceGeneration, processor.Witness = 1, intent.WitnessIdentity
	target, err := encodeComposeBirthLaunchPair(center, processor)
	return old, target, err
}

// Replacement requires write and search access to the protected directory.
func sourceLaunchCheckPublisher(directory string) error {
	directories, err := openComposeLaunchDirectories(directory)
	if err != nil {
		return errComposeOfflineFence
	}
	defer func() {
		for _, d := range directories {
			unix.Close(d.fd)
		}
	}()
	if unix.Faccessat(directories[len(directories)-1].fd, ".", unix.W_OK|unix.X_OK, unix.AT_EACCESS) != nil || !composeLaunchDirectoriesUnchanged(directories) {
		return errComposeOfflineFence
	}
	return nil
}

func sourceLaunchFiles(directory string, old, target composeBirthLaunchPair) (bool, bool, bool, bool, error) {
	center, cd, err := recordbirth.ReadPublishedLaunchBinding(filepath.Join(directory, composeCenterBirthLaunchFile), "center")
	if err != nil {
		return false, false, false, false, errComposeOfflineFence
	}
	processor, pd, err := recordbirth.ReadPublishedLaunchBinding(filepath.Join(directory, composeProcessorBirthLaunchFile), "content-processor")
	if err != nil {
		return false, false, false, false, errComposeOfflineFence
	}
	return center == old.center && cd == old.centerDigest, processor == old.processor && pd == old.processorDigest, center == target.center && cd == target.centerDigest, processor == target.processor && pd == target.processorDigest, nil
}

func sourceLaunchVerifySnapshot(ctx context.Context, app *pgxpool.Pool, intent sourceLaunchIntent, reg *composeBirthLaunchRegistry) error {
	root := filepath.Join(intent.Request.WorkingDirectory, "data", "records-authority")
	state, err := recordauthority.LoadComposeState(root)
	if err != nil || string(state.DeploymentID) != intent.DeploymentID || state.MembershipVersion != 1 || state.MembershipRotation != nil || len(state.Memberships) != 1 || state.Memberships[0] != (recordauthority.ComposeMembership{InstanceID: "compose-center", InstanceKind: "api", Capability: "records.runtime", DeploymentEpoch: 1, FenceContractVersion: 1, LoadBalancerAdmitted: true}) || recordauthority.VerifyActivationReceipt(root, state) != nil {
		return errComposeOfflineFence
	}
	activation, err := state.ActivationCommand.MarshalBinary()
	receipt, readErr := ordinaryReadAuthorityComponent(root, "activation-receipt.json", 16<<10)
	if err != nil || readErr != nil || !bytes.Equal(activation, intent.Predecessor.Activation) || ordinaryDigestHex(receipt) != intent.Predecessor.ActivationReceiptSHA256 {
		return errComposeOfflineFence
	}
	oldCenter, err := recordbirth.DecodeLaunchBinding(intent.Predecessor.CenterBinding)
	if err != nil || oldCenter.ActivationBundleDigest != state.ActivationCommand.ActivationBundleDigest {
		return errComposeOfflineFence
	}
	tx, err := app.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return errComposeOfflineFence
	}
	defer tx.Rollback(context.Background())
	id := intent.APPIdentity
	if ledgerAppIdentity(ctx, tx, RecordLedgerApplicationIdentity{ID: id.ID, SystemIdentifier: id.SystemIdentifier, DatabaseName: id.DatabaseName, DatabaseOID: id.DatabaseOID, Epoch: id.Epoch}) != nil {
		return errComposeOfflineFence
	}
	var version int
	if tx.QueryRow(ctx, `select current_setting('server_version_num')::int`).Scan(&version) != nil || version < 160000 || version >= 170000 {
		return errComposeOfflineFence
	}
	s, err := migrate.ReadOrdinaryComposeAppACLSnapshotInTransaction(ctx, tx)
	if err != nil || s.Manifest.Head == nil || len(s.Manifest.Manifests) == 0 || s.LegacyC80 || s.LegacyC81 || s.LegacyC82 || hex.EncodeToString(s.Manifest.Head.ManifestDigest[:]) != intent.Predecessor.ManifestSHA256 {
		return errComposeOfflineFence
	}
	latest := s.Manifest.Manifests[len(s.Manifest.Manifests)-1]
	privileges, err := migrate.ParseCanonicalPrivilegeSetBodyV2(latest.CanonicalPrivilegeSet)
	if err != nil || len(privileges.RoleBindings) != 3 || latest.MigratorCatalogRole != composeMigratorRole {
		return errComposeOfflineFence
	}
	roles := map[migrate.AppACLSubject]string{}
	for _, b := range privileges.RoleBindings {
		roles[b.Subject] = b.CatalogRole
	}
	if roles[migrate.AppACLSubjectCenterRuntime] != composeRuntimeRole || roles[migrate.AppACLSubjectPlatformAdmin] != composeAdminRole || roles[migrate.AppACLSubjectRecordDeletionWorker] != composeDeletionWorkerRole {
		return errComposeOfflineFence
	}
	if reg == nil {
		return errComposeOfflineFence
	}
	p := ordinaryPredecessorIntent{RegistryRevision: reg.revision, RegistryOpened: reg.opened, CenterLaunch: reg.centerBytes, ProcessorLaunch: reg.processorBytes}
	if sourceLaunchVerifyV1Projection(ctx, tx, p, state.ActivationCommand, false, true) != nil {
		return errComposeOfflineFence
	}
	var leaseExpired bool
	if tx.QueryRow(ctx, `select count(*)=1 and coalesce(bool_and(deployment_id=$1 and project_id='default' and instance_id='compose-center' and heartbeat_expires_at <= clock_timestamp()),false) from public.deployment_membership`, intent.DeploymentID).Scan(&leaseExpired) != nil || !leaseExpired {
		return errComposeOfflineFence
	}
	if tx.Commit(ctx) != nil || recordauthority.VerifyActivationReceipt(root, state) != nil {
		return errComposeOfflineFence
	}
	again, err := ordinaryReadAuthorityComponent(root, "activation-receipt.json", 16<<10)
	if err != nil || !bytes.Equal(receipt, again) {
		return errComposeOfflineFence
	}
	return nil
}

// Confirm the owner connection reaches the same running APP database and is the
// existing direct stock migrator, before exercising its launch functions.
func sourceLaunchCheckOwner(ctx context.Context, app, owner *pgxpool.Pool) error {
	var appPhysical, ownerPhysical string
	const physical = `select (select oid::text from pg_database where datname=current_database()) || '|' || pg_postmaster_start_time()::text || '|' || coalesce(host(inet_server_addr()),'') || '|' || coalesce(inet_server_port()::text,'')`
	if app.QueryRow(ctx, physical).Scan(&appPhysical) != nil || owner.QueryRow(ctx, physical).Scan(&ownerPhysical) != nil || appPhysical != ownerPhysical {
		return errComposeOfflineFence
	}
	var direct bool
	if owner.QueryRow(ctx, `select session_user=$1 and current_user=session_user and current_setting('role')='none'`, composeMigratorRole).Scan(&direct) != nil || !direct {
		return errComposeOfflineFence
	}
	return nil
}

func sourceLaunchRegistry(ctx context.Context, pool *pgxpool.Pool, intent sourceLaunchIntent) (*composeBirthLaunchRegistry, error) {
	reg, manifest, head, err := ordinaryParticipantRegistry(ctx, pool, false)
	if err != nil || reg == nil || manifest != intent.Predecessor.ManifestSHA256 || head != manifest {
		return nil, errComposeOfflineFence
	}
	return reg, nil
}

func sourceLaunchChangeRegistry(ctx context.Context, owner *pgxpool.Pool, intent sourceLaunchIntent, target composeBirthLaunchPair, stage bool) error {
	tx, err := owner.Begin(ctx)
	if err != nil {
		return errComposeOfflineFence
	}
	defer tx.Rollback(context.Background())
	// The launch files can outlive a PostgreSQL crash, so both registry
	// transitions must reach local WAL before their commits are acknowledged.
	if _, err := tx.Exec(ctx, `set local synchronous_commit = 'local'`); err != nil {
		return errComposeOfflineFence
	}
	var reg composeBirthLaunchRegistry
	var manifest, head []byte
	if tx.QueryRow(ctx, `select l.revision,l.opened,l.runtime_principal::text,l.worker_principal::text,l.center_binding,l.processor_binding,l.manifest_digest,h.manifest_digest from record_platform_internal.record_birth_launch_state l join public.app_acl_manifest_head h on h.singleton where l.singleton for update of l for share of h`).Scan(&reg.revision, &reg.opened, &reg.runtimeRole, &reg.workerRole, &reg.centerBytes, &reg.processorBytes, &manifest, &head) != nil || hex.EncodeToString(manifest) != intent.Predecessor.ManifestSHA256 || !bytes.Equal(manifest, head) {
		return errComposeOfflineFence
	}
	phase := sourceLaunchClassify(&reg, intent.Predecessor, target, false, true, true, false, false)
	if (!stage && phase != sourceLaunchOldOpen) || (stage && phase != sourceLaunchOldClosed) {
		return errComposeOfflineFence
	}
	if stage {
		var revision int64
		if tx.QueryRow(ctx, `select record_platform_internal.record_birth_launch_stage($1::bytea,$2::bytea,$3::name,$4::name,$5::bigint)`, target.centerBytes, target.processorBytes, composeRuntimeRole, composeDeletionWorkerRole, intent.Predecessor.Revision).Scan(&revision) != nil || revision != intent.Predecessor.Revision+1 {
			return errComposeOfflineFence
		}
	} else if _, err := tx.Exec(ctx, `select record_platform_internal.record_birth_launch_close($1::bigint)`, intent.Predecessor.Revision); err != nil {
		return errComposeOfflineFence
	}
	return tx.Commit(ctx)
}

// ContinueComposeSourceLaunch prepares the sealed, already-enrolled source for
// a later normal startup. The original exclusive source guard stays held.
func ContinueComposeSourceLaunch(ctx context.Context, r ComposeOfflineFenceRequest, open func(context.Context, ComposeOfflineFence, SourceMaintenanceConfig) (SourceLaunchContinuationAccess, error)) (SourceLaunchContinuation, error) {
	var result SourceLaunchContinuation
	if ctx == nil || open == nil || !fenceRequestValid(r) || os.Getuid() != composeLaunchPublisherUID || os.Geteuid() != composeLaunchPublisherUID {
		return result, errComposeOfflineFence
	}
	cfg, err := LoadSourceMaintenanceConfig(r.ControlConfigPath)
	if err != nil {
		return result, errComposeOfflineFence
	}
	err = withMaintenanceGuardFD(ctx, cfg.GuardDirectory, cfg.GuardIdentity, true, func(guard int) error {
		dir, err := sourceLaunchOpenExistingJournal(r.ControlConfigPath)
		if err != nil {
			return err
		}
		defer unix.Close(dir)
		if sourceLaunchNoJournalRepair(dir, r.RecoveryID) != nil {
			return errComposeOfflineFence
		}
		intent, intentBytes, exists, err := readSourceLaunchIntent(dir, r.RecoveryID)
		if err != nil || !exists || fenceValidateDocker(ctx) != nil {
			return errComposeOfflineFence
		}
		project, fence, err := sourceLaunchObserveFence(ctx, r, cfg, guard, dir)
		if err != nil || !sourceLaunchIntentHeaderValid(intent, r, cfg, fence) {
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
			return nil
		}
		t, err := observeSourceLaunchTarget(r, project)
		if err != nil || t != intent.Target || t.revalidateDirectory() != nil || sourceLaunchCheckPublisher(intent.Target.Directory) != nil {
			return errComposeOfflineFence
		}
		access, err := open(ctx, fence, cfg)
		if err != nil {
			return err
		}
		if access.Close != nil {
			defer access.Close()
		}
		if access.App == nil || access.Owner == nil || access.VerifyEnrollment == nil || access.Close == nil || sourceLaunchCheckOwner(ctx, access.App, access.Owner) != nil {
			return errComposeOfflineFence
		}
		enrollment, err := access.VerifyEnrollment(ctx, intent.APPIdentity, intent.DeploymentID)
		if err != nil || enrollment == [32]byte{} {
			return errComposeOfflineFence
		}
		sealedCenter, e1 := recordbirth.DecodeLaunchBinding(intent.Predecessor.CenterBinding)
		sealedProcessor, e2 := recordbirth.DecodeLaunchBinding(intent.Predecessor.ProcessorBinding)
		if e1 != nil || e2 != nil {
			return errComposeOfflineFence
		}
		old, target, err := sourceLaunchPairs(intent, sealedCenter.BinaryDigest, sealedProcessor.BinaryDigest)
		if err != nil {
			return errComposeOfflineFence
		}
		prep, raw, prepared, err := sourceLaunchReadPreparation(dir, r.RecoveryID)
		if err != nil || intent.Predecessor.Revision == math.MaxInt64 {
			return errComposeOfflineFence
		}
		intentDigest := sha256.Sum256(intentBytes)
		expected := sourceLaunchPreparation{Version: 1, RecoveryID: r.RecoveryID, IntentSHA256: hex.EncodeToString(intentDigest[:]), EnrollmentSHA256: hex.EncodeToString(enrollment[:]), Revision: intent.Predecessor.Revision + 1, Center: target.centerBytes, Processor: target.processorBytes}
		encoded, err := json.Marshal(expected)
		if err != nil || prepared && (!bytes.Equal(raw, encoded) || prep.Version != 1) {
			return errComposeOfflineFence
		}
		classify := func() (sourceLaunchPhase, error) {
			if prepared {
				_, current, ok, err := sourceLaunchReadPreparation(dir, r.RecoveryID)
				if err != nil || !ok || !bytes.Equal(current, encoded) {
					return sourceLaunchInvalid, errComposeOfflineFence
				}
			}
			co, po, ct, pt, err := sourceLaunchFiles(intent.Target.Directory, old, target)
			if err != nil {
				return sourceLaunchInvalid, err
			}
			reg, err := sourceLaunchRegistry(ctx, access.App, intent)
			if err != nil {
				return sourceLaunchInvalid, err
			}
			phase := sourceLaunchClassify(reg, intent.Predecessor, target, prepared, co, po, ct, pt)
			if phase == sourceLaunchInvalid || sourceLaunchVerifySnapshot(ctx, access.App, intent, reg) != nil {
				return sourceLaunchInvalid, errComposeOfflineFence
			}
			return phase, nil
		}
		phase, err := classify()
		if err != nil || checkFence() != nil {
			return errComposeOfflineFence
		}
		centerDigest, processorDigest, err := measureSourceLaunchExecutables(ctx, intent.Target.ImageID, hex.EncodeToString(intentDigest[:]))
		if err != nil || centerDigest != sealedCenter.BinaryDigest || processorDigest != sealedProcessor.BinaryDigest {
			return errComposeOfflineFence
		}
		again, err := access.VerifyEnrollment(ctx, intent.APPIdentity, intent.DeploymentID)
		if err != nil || again != enrollment || checkFence() != nil {
			return errComposeOfflineFence
		}
		phase, err = classify()
		if err != nil {
			return errComposeOfflineFence
		}
		if !prepared {
			if phase != sourceLaunchOldOpen && phase != sourceLaunchOldClosed {
				return errComposeOfflineFence
			}
			if sourceLaunchPublishPreparation(dir, r.ControlConfigPath, expected) != nil {
				return errComposeOfflineFence
			}
			prepared = true
		}
		// A prior publisher may have died after rename and before syncing the
		// directory; establish durability again before any APP or file change.
		if unix.Fsync(dir) != nil || !fenceJournalDirMatches(r.ControlConfigPath, dir) {
			return errComposeOfflineFence
		}
		phase, err = classify()
		if err != nil || checkFence() != nil {
			return errComposeOfflineFence
		}
		if phase == sourceLaunchOldOpen {
			if sourceLaunchChangeRegistry(ctx, access.Owner, intent, target, false) != nil {
				return errComposeOfflineFence
			}
			phase, err = classify()
			if err != nil || phase != sourceLaunchOldClosed {
				return errComposeOfflineFence
			}
		}
		if phase == sourceLaunchOldClosed {
			if checkFence() != nil {
				return errComposeOfflineFence
			}
			if sourceLaunchChangeRegistry(ctx, access.Owner, intent, target, true) != nil {
				return errComposeOfflineFence
			}
			phase, err = classify()
			if err != nil || phase != sourceLaunchTargetClosed {
				return errComposeOfflineFence
			}
		}
		if phase != sourceLaunchTargetClosed || checkFence() != nil {
			return errComposeOfflineFence
		}
		if replaceOrdinaryComposeBirthLaunchPair(intent.Target.Directory, old, target) != nil {
			return errComposeOfflineFence
		}
		phase, err = classify()
		if err != nil || phase != sourceLaunchTargetClosed {
			return errComposeOfflineFence
		}
		_, _, ct, pt, err := sourceLaunchFiles(intent.Target.Directory, old, target)
		if err != nil || !ct || !pt || checkFence() != nil {
			return errComposeOfflineFence
		}
		again, err = access.VerifyEnrollment(ctx, intent.APPIdentity, intent.DeploymentID)
		if err != nil || again != enrollment || checkFence() != nil {
			return errComposeOfflineFence
		}
		phase, err = classify()
		if err != nil || phase != sourceLaunchTargetClosed {
			return errComposeOfflineFence
		}
		_, _, ct, pt, err = sourceLaunchFiles(intent.Target.Directory, old, target)
		if err != nil || !ct || !pt {
			return errComposeOfflineFence
		}
		result = SourceLaunchContinuation{RecoveryID: r.RecoveryID, Revision: intent.Predecessor.Revision + 1, Status: "prepared_closed"}
		return nil
	})
	if err != nil {
		return SourceLaunchContinuation{}, err
	}
	return result, nil
}
