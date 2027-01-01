//go:build linux

package deploy

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/platformmigrate"
	"houfeng/internal/center/recordauthority"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/store/migrate"
)

func ordinaryParticipantTransition(ctx context.Context, intent ordinaryUpgradeIntent, passwords ComposeInitPasswords, address, backendDirectory, targetDirectory string) (result error) {
	phase := ordinaryNativePreview
	defer func() {
		if result != nil {
			result = &ordinaryParticipantPhaseError{status: phase, cause: result}
		}
	}()
	if ctx == nil {
		return errOrdinaryUpgrade
	}
	root := filepath.Join(intent.Request.WorkingDirectory, "data", "records-authority")
	launchDirectory := filepath.Join(intent.Request.WorkingDirectory, "data", "center-config")
	state, predecessor, err := ordinaryCapturePredecessorAuthority(root)
	p := intent.Predecessor
	if err != nil || predecessor.DeploymentID != p.DeploymentID || predecessor.GenesisLedgerSHA256 != p.GenesisLedgerSHA256 || predecessor.AuthorityPublicKeySHA256 != p.AuthorityPublicKeySHA256 || predecessor.ActivationReceiptSHA256 != p.ActivationReceiptSHA256 {
		return errOrdinaryUpgrade
	}
	activation, err1 := state.ActivationCommand.MarshalBinary()
	rotation, err2 := state.MembershipRotation.MarshalBinary()
	if err1 != nil || err2 != nil || !bytes.Equal(activation, intent.Target.ActivationCommand) || !bytes.Equal(rotation, intent.Target.RotationCommand) {
		return errOrdinaryUpgrade
	}
	phase = ordinaryNativeConnect
	endpoint := composePostgresEndpoint{Host: address, Port: composeDatabasePort, Database: composeDatabaseName, Role: composeMigratorRole, Password: passwords.Migrator}
	migrator, err := ordinaryOpenTrackedPool(ctx, endpoint, intent.Physical, intent.Request.OperationID, backendDirectory)
	if err != nil {
		return errOrdinaryUpgrade
	}
	defer migrator.Close()
	connection, err := migrator.pool.Acquire(ctx)
	if err != nil {
		return errOrdinaryUpgrade
	}
	err = ordinaryObserverRequireIntentSourceAbsent(ctx, connection.Conn(), intent)
	connection.Release()
	if err != nil {
		return errOrdinaryUpgrade
	}
	phase = ordinaryNativeRegistry
	// Check the old or exact already-staged target before changing the catalog.
	registry, manifest, head, err := ordinaryParticipantRegistry(ctx, migrator.pool, intent.Predecessor.CatalogClass == ordinaryPredecessorC80)
	if err != nil || !ordinaryParticipantRegistryExpected(registry, manifest, head, intent) {
		return errOrdinaryUpgrade
	}
	if ordinaryPinnedPredecessor(p.CatalogClass) && registry != nil && registry.opened {
		phase = ordinaryNativeLaunchClose
		if err := ordinaryCloseExactLaunch(ctx, migrator.pool, intent); err != nil {
			return errOrdinaryUpgrade
		}
		registry, manifest, head, err = ordinaryParticipantRegistry(ctx, migrator.pool, false)
		if err != nil || registry == nil || registry.opened || !ordinaryParticipantRegistryExpected(registry, manifest, head, intent) {
			return errOrdinaryUpgrade
		}
	}
	phase = ordinaryNativeBootstrap
	config, err := NewComposeInitConfig(passwords)
	if err != nil || !distinctComposePasswords(passwords.Bootstrap, passwords.Runtime, passwords.PlatformAdmin, passwords.DeletionWorker, passwords.Migrator, state.DatabasePassword()) {
		return errOrdinaryUpgrade
	}
	bootstrapEndpoint := composePostgresEndpoint{Host: address, Port: composeDatabasePort, Database: config.DatabaseName, Role: config.BootstrapRole, Password: passwords.Bootstrap}
	bootstrap, err := ordinaryOpenTrackedPool(ctx, bootstrapEndpoint, intent.Physical, intent.Request.OperationID, backendDirectory)
	if err != nil {
		return errOrdinaryUpgrade
	}
	bootstrapConfig := platformmigrate.ComposeBootstrapConfig{
		DatabaseName: config.DatabaseName, BootstrapRole: config.BootstrapRole, AuthorityRole: config.AuthorityRole, Roles: config.Roles,
		Passwords: platformmigrate.ComposeRolePasswords{Runtime: passwords.Runtime, PlatformAdmin: passwords.PlatformAdmin, DeletionWorker: passwords.DeletionWorker, Migrator: passwords.Migrator, Authority: state.DatabasePassword()},
	}
	err = platformmigrate.ProvisionComposeBootstrap(ctx, bootstrap.pool, bootstrapConfig)
	bootstrap.Close()
	if err != nil {
		return err
	}
	phase = ordinaryNativeConverge
	if ordinaryIntentC90(intent) || ordinaryIntentC91(intent) || ordinaryIntentC92(intent) {
		var predecessor [32]byte
		if ordinaryPinnedPredecessor(p.CatalogClass) {
			decoded, decodeErr := hex.DecodeString(p.CatalogManifestSHA256)
			if decodeErr != nil || len(decoded) != len(predecessor) {
				return errOrdinaryUpgrade
			}
			copy(predecessor[:], decoded)
		} else {
			carry := ordinaryC90CarriedPredecessor
			if ordinaryIntentC91(intent) {
				carry = ordinaryC91CarriedPredecessor
			} else if ordinaryIntentC92(intent) {
				carry = ordinaryC92CarriedPredecessor
			}
			carried, carryErr := carry(ctx, migrator.pool)
			if carryErr != nil {
				return errOrdinaryUpgrade
			}
			if carried != nil {
				predecessor = *carried
			}
		}
		converge := migrate.ConvergeOrdinaryComposeC90
		if ordinaryIntentC91(intent) {
			converge = migrate.ConvergeOrdinaryComposeC91
		} else if ordinaryIntentC92(intent) {
			converge = migrate.ConvergeOrdinaryComposeC92
		}
		if _, err := converge(ctx, migrator.pool, composeRuntimeRole, composeAdminRole, composeDeletionWorkerRole, predecessor); err != nil {
			return err
		}
	} else if ordinaryIntentC89(intent) {
		var predecessor [32]byte
		if ordinaryPinnedPredecessor(p.CatalogClass) {
			decoded, decodeErr := hex.DecodeString(p.CatalogManifestSHA256)
			if decodeErr != nil || len(decoded) != len(predecessor) {
				return errOrdinaryUpgrade
			}
			copy(predecessor[:], decoded)
		} else {
			carried, carryErr := ordinaryC89CarriedPredecessor(ctx, migrator.pool)
			if carryErr != nil {
				return errOrdinaryUpgrade
			}
			if carried != nil {
				predecessor = *carried
			}
		}
		if _, err := migrate.ConvergeOrdinaryComposeC89(ctx, migrator.pool, composeRuntimeRole, composeAdminRole, composeDeletionWorkerRole, predecessor); err != nil {
			return err
		}
	} else if ordinaryIntentC88(intent) {
		var predecessor [32]byte
		if ordinaryPinnedPredecessor(p.CatalogClass) {
			decoded, decodeErr := hex.DecodeString(p.CatalogManifestSHA256)
			if decodeErr != nil || len(decoded) != len(predecessor) {
				return errOrdinaryUpgrade
			}
			copy(predecessor[:], decoded)
		} else {
			carried, carryErr := ordinaryC88CarriedPredecessor(ctx, migrator.pool)
			if carryErr != nil {
				return errOrdinaryUpgrade
			}
			if carried != nil {
				predecessor = *carried
			}
		}
		if _, err := migrate.ConvergeOrdinaryComposeC88(ctx, migrator.pool, composeRuntimeRole, composeAdminRole, composeDeletionWorkerRole, predecessor); err != nil {
			return err
		}
	} else if ordinaryIntentC87(intent) {
		var predecessor [32]byte
		if p.CatalogClass == ordinaryPredecessorC84Exact || p.CatalogClass == ordinaryPredecessorC85Exact {
			decoded, decodeErr := hex.DecodeString(p.CatalogManifestSHA256)
			if decodeErr != nil || len(decoded) != len(predecessor) {
				return errOrdinaryUpgrade
			}
			copy(predecessor[:], decoded)
		} else {
			carried, carryErr := ordinaryC87CarriedPredecessor(ctx, migrator.pool)
			if carryErr != nil {
				return errOrdinaryUpgrade
			}
			if carried != nil {
				predecessor = *carried
			}
		}
		if _, err := migrate.ConvergeOrdinaryComposeC87(ctx, migrator.pool, composeRuntimeRole, composeAdminRole, composeDeletionWorkerRole, predecessor); err != nil {
			return err
		}
	} else if ordinaryIntentC85(intent) {
		var predecessor [32]byte
		if p.CatalogClass == ordinaryPredecessorC84Exact {
			decoded, decodeErr := hex.DecodeString(p.CatalogManifestSHA256)
			if decodeErr != nil || len(decoded) != len(predecessor) {
				return errOrdinaryUpgrade
			}
			copy(predecessor[:], decoded)
		}
		if _, err := migrate.ConvergeOrdinaryComposeC85(ctx, migrator.pool, composeRuntimeRole, composeAdminRole, composeDeletionWorkerRole, predecessor); err != nil {
			return err
		}
	} else if _, err := migrate.ConvergeAppACLCurrent(ctx, migrator.pool, composeRuntimeRole, composeAdminRole, composeDeletionWorkerRole); err != nil {
		return err
	}
	connection, err = migrator.pool.Acquire(ctx)
	if err != nil {
		return errOrdinaryUpgrade
	}
	err = ordinaryObserverRequireIntentSourceAbsent(ctx, connection.Conn(), intent)
	connection.Release()
	if err != nil {
		return errOrdinaryUpgrade
	}
	phase = ordinaryNativeRegistry
	registry, manifest, head, err = ordinaryParticipantRegistry(ctx, migrator.pool, false)
	if err != nil || !ordinaryParticipantRegistryExpected(registry, manifest, head, intent) {
		return errOrdinaryUpgrade
	}
	phase = ordinaryNativeLaunchClose
	if registry != nil && registry.opened {
		if _, err := migrator.pool.Exec(ctx, `select record_platform_internal.record_birth_launch_close($1::bigint)`, registry.revision); err != nil {
			return errOrdinaryUpgrade
		}
		registry, manifest, head, err = ordinaryParticipantRegistry(ctx, migrator.pool, false)
		if err != nil || registry == nil || registry.opened || !ordinaryParticipantRegistryExpected(registry, manifest, head, intent) {
			return errOrdinaryUpgrade
		}
	}
	phase = ordinaryNativePrepare
	prepared, err := recordauthority.PrepareComposeMembershipV2(root)
	if err != nil || prepared.MembershipRotation == nil {
		return errOrdinaryUpgrade
	}
	actualActivation, err1 := prepared.ActivationCommand.MarshalBinary()
	actualRotation, err2 := prepared.MembershipRotation.MarshalBinary()
	if err1 != nil || err2 != nil || !bytes.Equal(actualActivation, intent.Target.ActivationCommand) || !bytes.Equal(actualRotation, intent.Target.RotationCommand) {
		return errOrdinaryUpgrade
	}
	roles := platformmigrate.AppRoleSetV2{CenterRuntime: composeRuntimeRole, PlatformAdmin: composeAdminRole, DeletionWorker: composeDeletionWorkerRole, Migrator: composeMigratorRole}
	phase = ordinaryNativeProject
	var receipt []byte
	if ordinaryIntentC90(intent) || ordinaryIntentC91(intent) || ordinaryIntentC92(intent) {
		var predecessor *[32]byte
		if ordinaryPinnedPredecessor(p.CatalogClass) {
			var pinned [32]byte
			decoded, decodeErr := hex.DecodeString(p.CatalogManifestSHA256)
			if decodeErr != nil || len(decoded) != len(pinned) {
				return errOrdinaryUpgrade
			}
			copy(pinned[:], decoded)
			predecessor = &pinned
		} else {
			carry := ordinaryC90CarriedPredecessor
			if ordinaryIntentC91(intent) {
				carry = ordinaryC91CarriedPredecessor
			} else if ordinaryIntentC92(intent) {
				carry = ordinaryC92CarriedPredecessor
			}
			predecessor, err = carry(ctx, migrator.pool)
			if err != nil {
				return errOrdinaryUpgrade
			}
		}
		project := migrate.ProjectOrdinaryComposeC90MembershipV2
		if ordinaryIntentC91(intent) {
			project = migrate.ProjectOrdinaryComposeC91MembershipV2
		} else if ordinaryIntentC92(intent) {
			project = migrate.ProjectOrdinaryComposeC92MembershipV2
		}
		receipt, err = project(ctx, migrator.pool, roles, actualActivation, actualRotation, predecessor)
	} else if ordinaryIntentC89(intent) {
		var predecessor *[32]byte
		if ordinaryPinnedPredecessor(p.CatalogClass) {
			var pinned [32]byte
			decoded, decodeErr := hex.DecodeString(p.CatalogManifestSHA256)
			if decodeErr != nil || len(decoded) != len(pinned) {
				return errOrdinaryUpgrade
			}
			copy(pinned[:], decoded)
			predecessor = &pinned
		} else {
			predecessor, err = ordinaryC89CarriedPredecessor(ctx, migrator.pool)
			if err != nil {
				return errOrdinaryUpgrade
			}
		}
		receipt, err = migrate.ProjectOrdinaryComposeC89MembershipV2(ctx, migrator.pool, roles, actualActivation, actualRotation, predecessor)
	} else if ordinaryIntentC88(intent) {
		var predecessor *[32]byte
		if ordinaryPinnedPredecessor(p.CatalogClass) {
			var pinned [32]byte
			decoded, decodeErr := hex.DecodeString(p.CatalogManifestSHA256)
			if decodeErr != nil || len(decoded) != len(pinned) {
				return errOrdinaryUpgrade
			}
			copy(pinned[:], decoded)
			predecessor = &pinned
		} else {
			predecessor, err = ordinaryC88CarriedPredecessor(ctx, migrator.pool)
			if err != nil {
				return errOrdinaryUpgrade
			}
		}
		receipt, err = migrate.ProjectOrdinaryComposeC88MembershipV2(ctx, migrator.pool, roles, actualActivation, actualRotation, predecessor)
	} else if ordinaryIntentC87(intent) {
		var predecessor *[32]byte
		if p.CatalogClass == ordinaryPredecessorC84Exact || p.CatalogClass == ordinaryPredecessorC85Exact {
			var pinned [32]byte
			decoded, decodeErr := hex.DecodeString(p.CatalogManifestSHA256)
			if decodeErr != nil || len(decoded) != len(pinned) {
				return errOrdinaryUpgrade
			}
			copy(pinned[:], decoded)
			predecessor = &pinned
		} else {
			predecessor, err = ordinaryC87CarriedPredecessor(ctx, migrator.pool)
			if err != nil {
				return errOrdinaryUpgrade
			}
		}
		receipt, err = migrate.ProjectOrdinaryComposeC87MembershipV2(ctx, migrator.pool, roles, actualActivation, actualRotation, predecessor)
	} else if p.CatalogClass == ordinaryPredecessorC84Exact {
		var predecessor [32]byte
		decoded, decodeErr := hex.DecodeString(p.CatalogManifestSHA256)
		if decodeErr != nil || len(decoded) != len(predecessor) {
			return errOrdinaryUpgrade
		}
		copy(predecessor[:], decoded)
		receipt, err = migrate.ProjectOrdinaryComposeC85MembershipV2(ctx, migrator.pool, roles, actualActivation, actualRotation, &predecessor)
	} else if ordinaryIntentC85(intent) {
		predecessor, predecessorErr := ordinaryC85CarriedPredecessor(ctx, migrator.pool)
		if predecessorErr != nil {
			return errOrdinaryUpgrade
		}
		receipt, err = migrate.ProjectOrdinaryComposeC85MembershipV2(ctx, migrator.pool, roles, actualActivation, actualRotation, predecessor)
	} else if p.CatalogClass == ordinaryPredecessorC81Exact || p.CatalogClass == ordinaryPredecessorC82Exact || p.CatalogClass == ordinaryPredecessorC83Exact {
		var predecessor [32]byte
		decoded, decodeErr := hex.DecodeString(p.CatalogManifestSHA256)
		if decodeErr != nil || len(decoded) != len(predecessor) {
			return errOrdinaryUpgrade
		}
		copy(predecessor[:], decoded)
		receipt, err = migrate.ProjectOrdinaryComposeMembershipV2(ctx, migrator.pool, roles, actualActivation, actualRotation, predecessor)
	} else {
		receipt, err = migrate.ProjectComposeMembershipV2(ctx, migrator.pool, roles, actualActivation, actualRotation)
	}
	if err != nil {
		return errOrdinaryUpgrade
	}
	phase = ordinaryNativeReceipt
	if recordauthority.PersistMembershipRotationReceipt(root, prepared, receipt) != nil || recordauthority.VerifyMembershipRotationReceipt(root, prepared) != nil || recordauthority.VerifyActivationReceipt(root, prepared) != nil {
		return errOrdinaryUpgrade
	}
	phase = ordinaryNativeLaunchStage
	paths := ordinaryTargetPaths(targetDirectory)
	target, err := expectedComposeBirthLaunch(ctx, migrator.pool, prepared, nil, paths)
	if err != nil || !bytes.Equal(target.centerBytes, intent.Target.CenterLaunch) || !bytes.Equal(target.processorBytes, intent.Target.ProcessorLaunch) {
		return errOrdinaryUpgrade
	}
	var revision int64
	if err := migrator.pool.QueryRow(ctx, `select record_platform_internal.record_birth_launch_stage($1::bytea,$2::bytea,$3::name,$4::name,$5::bigint)`, target.centerBytes, target.processorBytes, composeRuntimeRole, composeDeletionWorkerRole, p.RegistryRevision).Scan(&revision); err != nil || (revision != p.RegistryRevision && revision != p.RegistryRevision+1) || revision <= 0 {
		return errOrdinaryUpgrade
	}
	registry, manifest, head, err = ordinaryParticipantRegistry(ctx, migrator.pool, false)
	if err != nil || registry == nil || registry.revision != revision || registry.opened || manifest != head || !bytes.Equal(registry.centerBytes, target.centerBytes) || !bytes.Equal(registry.processorBytes, target.processorBytes) {
		return errOrdinaryUpgrade
	}
	phase = ordinaryNativeLaunchPublish
	if p.RegistryRevision == 0 {
		if err := publishComposeBirthLaunchPair(launchDirectory, target); err != nil {
			return errOrdinaryUpgrade
		}
	} else {
		oldCenter, err1 := recordbirth.DecodeLaunchBinding(p.CenterLaunch)
		oldProcessor, err2 := recordbirth.DecodeLaunchBinding(p.ProcessorLaunch)
		old, err3 := encodeComposeBirthLaunchPair(oldCenter, oldProcessor)
		if err1 != nil || err2 != nil || err3 != nil || !bytes.Equal(old.centerBytes, p.CenterLaunch) || !bytes.Equal(old.processorBytes, p.ProcessorLaunch) || replaceOrdinaryComposeBirthLaunchPair(launchDirectory, old, target) != nil {
			return errOrdinaryUpgrade
		}
	}
	phase = ordinaryNativeLaunchVerify
	observed, err := inspectPublishedComposeBirthLaunch(ctx, migrator.pool, prepared, nil, launchDirectory, false, paths)
	if err != nil || observed.revision != revision || !bytes.Equal(observed.centerBytes, target.centerBytes) || !bytes.Equal(observed.processorBytes, target.processorBytes) {
		return errOrdinaryUpgrade
	}
	phase = ordinaryNativeLaunchOpen
	if _, err := migrator.pool.Exec(ctx, `select record_platform_internal.record_birth_launch_open($1::bigint)`, revision); err != nil {
		return errOrdinaryUpgrade
	}
	phase = ordinaryNativeLaunchVerify
	observed, err = inspectPublishedComposeBirthLaunch(ctx, migrator.pool, prepared, nil, launchDirectory, true, paths)
	if err != nil || observed.revision != revision || !bytes.Equal(observed.centerBytes, target.centerBytes) || !bytes.Equal(observed.processorBytes, target.processorBytes) {
		return errOrdinaryUpgrade
	}
	phase = ordinaryNativeHeartbeat
	authorityEndpoint := composePostgresEndpoint{Host: address, Port: composeDatabasePort, Database: composeDatabaseName, Role: composeAuthorityRole, Password: prepared.DatabasePassword()}
	authority, err := ordinaryOpenTrackedPool(ctx, authorityEndpoint, intent.Physical, intent.Request.OperationID, backendDirectory)
	if err != nil {
		return errOrdinaryUpgrade
	}
	defer authority.Close()
	if _, err := heartbeatComposeAuthorityAt(ctx, authority.pool, prepared, time.Now().UTC()); err != nil {
		return errOrdinaryUpgrade
	}
	phase = ordinaryNativeAdmit
	runtimeEndpoint := composePostgresEndpoint{Host: address, Port: composeDatabasePort, Database: composeDatabaseName, Role: composeRuntimeRole, Password: passwords.Runtime, LaunchDigest: target.centerDigest}
	runtimePool, err := ordinaryOpenTrackedPool(ctx, runtimeEndpoint, intent.Physical, intent.Request.OperationID, backendDirectory)
	if err != nil {
		return errOrdinaryUpgrade
	}
	defer runtimePool.Close()
	phase = ordinaryNativeProbe
	if err := probeComposeRuntimeLaunch(ctx, runtimePool.pool, target.center, nil); err != nil {
		return errOrdinaryUpgrade
	}
	return nil
}

// Lock and revalidate the entire launch tuple before closing it. Recovery may
// encounter either the pinned predecessor or the already-staged target.
func ordinaryCloseExactLaunch(ctx context.Context, pool *pgxpool.Pool, intent ordinaryUpgradeIntent) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return errOrdinaryUpgrade
	}
	defer tx.Rollback(context.Background())
	var registry composeBirthLaunchRegistry
	var manifest, head []byte
	err = tx.QueryRow(ctx, `select l.revision,l.opened,l.runtime_principal::text,l.worker_principal::text,l.center_binding,l.processor_binding,l.manifest_digest,h.manifest_digest from record_platform_internal.record_birth_launch_state l join public.app_acl_manifest_head h on h.singleton where l.singleton for update of l for share of h`).Scan(&registry.revision, &registry.opened, &registry.runtimeRole, &registry.workerRole, &registry.centerBytes, &registry.processorBytes, &manifest, &head)
	if err != nil || len(manifest) != 32 || len(head) != 32 || !registry.opened || !ordinaryParticipantRegistryExpected(&registry, hex.EncodeToString(manifest), hex.EncodeToString(head), intent) {
		return errOrdinaryUpgrade
	}
	if _, err := tx.Exec(ctx, `select record_platform_internal.record_birth_launch_close($1::bigint)`, registry.revision); err != nil {
		return errOrdinaryUpgrade
	}
	if err := tx.Commit(ctx); err != nil {
		return errOrdinaryUpgrade
	}
	return nil
}

func ordinaryParticipantRegistry(ctx context.Context, pool *pgxpool.Pool, allowMissing bool) (*composeBirthLaunchRegistry, string, string, error) {
	var exists bool
	if err := pool.QueryRow(ctx, `select to_regclass('record_platform_internal.record_birth_launch_state') is not null`).Scan(&exists); err != nil {
		return nil, "", "", errOrdinaryUpgrade
	}
	if !exists {
		if !allowMissing {
			return nil, "", "", errOrdinaryUpgrade
		}
		return nil, "", "", nil
	}
	var registry composeBirthLaunchRegistry
	var manifest, head []byte
	err := pool.QueryRow(ctx, `select l.revision,l.opened,l.runtime_principal::text,l.worker_principal::text,l.center_binding,l.processor_binding,l.manifest_digest,h.manifest_digest from record_platform_internal.record_birth_launch_state l join public.app_acl_manifest_head h on h.singleton where l.singleton`).Scan(&registry.revision, &registry.opened, &registry.runtimeRole, &registry.workerRole, &registry.centerBytes, &registry.processorBytes, &manifest, &head)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", "", nil
	}
	if err != nil || len(manifest) != 32 || len(head) != 32 || registry.revision <= 0 {
		return nil, "", "", errOrdinaryUpgrade
	}
	return &registry, hex.EncodeToString(manifest), hex.EncodeToString(head), nil
}

func ordinaryParticipantRegistryExpected(registry *composeBirthLaunchRegistry, manifest, head string, intent ordinaryUpgradeIntent) bool {
	p := intent.Predecessor
	if registry == nil {
		return p.RegistryRevision == 0
	}
	if registry.runtimeRole != composeRuntimeRole || registry.workerRole != composeDeletionWorkerRole {
		return false
	}
	old := registry.revision == p.RegistryRevision && manifest == p.RegistryManifestSHA256 && bytes.Equal(registry.centerBytes, p.CenterLaunch) && bytes.Equal(registry.processorBytes, p.ProcessorLaunch)
	target := manifest == head && (registry.revision == p.RegistryRevision || registry.revision == p.RegistryRevision+1) && bytes.Equal(registry.centerBytes, intent.Target.CenterLaunch) && bytes.Equal(registry.processorBytes, intent.Target.ProcessorLaunch)
	return old || target
}

func ordinaryC92CarriedPredecessor(ctx context.Context, pool *pgxpool.Pool) (*[32]byte, error) {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, errOrdinaryUpgrade
	}
	defer tx.Rollback(context.Background())
	snapshot, err := migrate.ReadOrdinaryComposeC92SnapshotInTransaction(ctx, tx)
	if err != nil || snapshot.LegacyC84 || snapshot.LegacyC85 || snapshot.LegacyC87 || snapshot.LegacyC88 || snapshot.LegacyC89 || snapshot.LegacyC90 || snapshot.LegacyC91 || len(snapshot.Manifest.Manifests) == 0 {
		return nil, errOrdinaryUpgrade
	}
	previous := snapshot.Manifest.Manifests[len(snapshot.Manifest.Manifests)-1].PreviousManifestDigest
	if err := tx.Commit(ctx); err != nil {
		return nil, errOrdinaryUpgrade
	}
	if previous == ([32]byte{}) {
		return nil, nil
	}
	return &previous, nil
}

func ordinaryC91CarriedPredecessor(ctx context.Context, pool *pgxpool.Pool) (*[32]byte, error) {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, errOrdinaryUpgrade
	}
	defer tx.Rollback(context.Background())
	snapshot, err := migrate.ReadOrdinaryComposeC91SnapshotInTransaction(ctx, tx)
	if err != nil || snapshot.LegacyC84 || snapshot.LegacyC85 || snapshot.LegacyC87 || snapshot.LegacyC88 || snapshot.LegacyC89 || snapshot.LegacyC90 || len(snapshot.Manifest.Manifests) == 0 {
		return nil, errOrdinaryUpgrade
	}
	previous := snapshot.Manifest.Manifests[len(snapshot.Manifest.Manifests)-1].PreviousManifestDigest
	if err := tx.Commit(ctx); err != nil {
		return nil, errOrdinaryUpgrade
	}
	if previous == ([32]byte{}) {
		return nil, nil
	}
	return &previous, nil
}
func ordinaryC90CarriedPredecessor(ctx context.Context, pool *pgxpool.Pool) (*[32]byte, error) {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, errOrdinaryUpgrade
	}
	defer tx.Rollback(context.Background())
	snapshot, err := migrate.ReadOrdinaryComposeC90SnapshotInTransaction(ctx, tx)
	if err != nil || snapshot.LegacyC84 || snapshot.LegacyC85 || snapshot.LegacyC87 || snapshot.LegacyC88 || snapshot.LegacyC89 || len(snapshot.Manifest.Manifests) == 0 {
		return nil, errOrdinaryUpgrade
	}
	previous := snapshot.Manifest.Manifests[len(snapshot.Manifest.Manifests)-1].PreviousManifestDigest
	if err := tx.Commit(ctx); err != nil {
		return nil, errOrdinaryUpgrade
	}
	if previous == ([32]byte{}) {
		return nil, nil
	}
	return &previous, nil
}

func ordinaryC89CarriedPredecessor(ctx context.Context, pool *pgxpool.Pool) (*[32]byte, error) {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, errOrdinaryUpgrade
	}
	defer tx.Rollback(context.Background())
	snapshot, err := migrate.ReadOrdinaryComposeC89SnapshotInTransaction(ctx, tx)
	if err != nil || snapshot.LegacyC84 || snapshot.LegacyC85 || snapshot.LegacyC87 || snapshot.LegacyC88 || len(snapshot.Manifest.Manifests) == 0 {
		return nil, errOrdinaryUpgrade
	}
	previous := snapshot.Manifest.Manifests[len(snapshot.Manifest.Manifests)-1].PreviousManifestDigest
	if err := tx.Commit(ctx); err != nil {
		return nil, errOrdinaryUpgrade
	}
	if previous == ([32]byte{}) {
		return nil, nil
	}
	return &previous, nil
}

func ordinaryC88CarriedPredecessor(ctx context.Context, pool *pgxpool.Pool) (*[32]byte, error) {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, errOrdinaryUpgrade
	}
	defer tx.Rollback(context.Background())
	snapshot, err := migrate.ReadOrdinaryComposeC88SnapshotInTransaction(ctx, tx)
	if err != nil || snapshot.LegacyC84 || snapshot.LegacyC85 || snapshot.LegacyC87 || len(snapshot.Manifest.Manifests) == 0 {
		return nil, errOrdinaryUpgrade
	}
	previous := snapshot.Manifest.Manifests[len(snapshot.Manifest.Manifests)-1].PreviousManifestDigest
	if err := tx.Commit(ctx); err != nil {
		return nil, errOrdinaryUpgrade
	}
	if previous == ([32]byte{}) {
		return nil, nil
	}
	return &previous, nil
}

func ordinaryC87CarriedPredecessor(ctx context.Context, pool *pgxpool.Pool) (*[32]byte, error) {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, errOrdinaryUpgrade
	}
	defer tx.Rollback(context.Background())
	snapshot, err := migrate.ReadOrdinaryComposeC87SnapshotInTransaction(ctx, tx)
	if err != nil || snapshot.LegacyC84 || snapshot.LegacyC85 || len(snapshot.Manifest.Manifests) == 0 {
		return nil, errOrdinaryUpgrade
	}
	previous := snapshot.Manifest.Manifests[len(snapshot.Manifest.Manifests)-1].PreviousManifestDigest
	if err := tx.Commit(ctx); err != nil {
		return nil, errOrdinaryUpgrade
	}
	if previous == ([32]byte{}) {
		return nil, nil
	}
	return &previous, nil
}

// A same-build successor preserves an existing C84 carry; genesis has none.
func ordinaryC85CarriedPredecessor(ctx context.Context, pool *pgxpool.Pool) (*[32]byte, error) {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, errOrdinaryUpgrade
	}
	defer tx.Rollback(context.Background())
	snapshot, err := migrate.ReadOrdinaryComposeC85SnapshotInTransaction(ctx, tx)
	if err != nil || snapshot.LegacyC84 || len(snapshot.Manifest.Manifests) == 0 {
		return nil, errOrdinaryUpgrade
	}
	previous := snapshot.Manifest.Manifests[len(snapshot.Manifest.Manifests)-1].PreviousManifestDigest
	if err := tx.Commit(ctx); err != nil {
		return nil, errOrdinaryUpgrade
	}
	if previous == ([32]byte{}) {
		return nil, nil
	}
	return &previous, nil
}
