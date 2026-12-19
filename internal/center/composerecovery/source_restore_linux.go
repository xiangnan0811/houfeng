//go:build linux

package composerecovery

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/recordbackup"
	"houfeng/internal/center/sourceretirement"
)

// RunSourceRestore uses an explicit protected request to recover a never-installed
// C84 source into protected C85. Ordinary restore does not enter this path.
func RunSourceRestore(ctx context.Context, o Options, requestFile, command string, activate bool) (Report, error) {
	if ctx == nil || checkLocalDocker(ctx) != nil || (command != "plan" && command != "apply" && command != "verify") || activate && command != "apply" {
		return Report{}, errSourceRestore
	}
	request, requestDigest, o, err := readSourceRestoreRequest(requestFile, o)
	if err != nil {
		return Report{}, err
	}
	if _, _, err := restoreTargetPath(o, false); err != nil {
		return Report{}, err
	}
	summary, capture, err := sourceRestoreValidateArchive(ctx, o, request)
	if err != nil {
		return Report{}, err
	}
	if err := sourceRestoreImages(ctx, summary, request.ImageID); err != nil {
		return Report{}, err
	}
	if command == "plan" {
		if restoreEmptyTarget(request.Target) != nil || restoreNoProjectResources(ctx, request.Project) != nil {
			return Report{}, errSourceRestore
		}
		return sourceRestoreReport("source_restore_planned", summary, request.ImageID), nil
	}
	return sourceRestoreLock(ctx, request.Target, func() (Report, error) {
		currentRequest, currentDigest, _, err := readSourceRestoreRequest(requestFile, o)
		if err != nil || currentDigest != requestDigest || currentRequest != request {
			return Report{}, errSourceRestore
		}
		intent, err := loadOrCreateSourceRestoreIntent(sourceRestoreIntentPath(requestFile, request), requestDigest, summary.CiphertextSHA256, command == "apply" && !activate)
		if err != nil {
			return Report{}, err
		}
		stage, err := sourceRestoreRunLocked(ctx, o, request, intent, capture, summary, command, activate)
		if err != nil {
			return Report{}, err
		}
		p, err := readSourceRestorePreparedNotice(filepath.Join(request.Target+".houfeng-source-restore", "prepared.json"))
		if err != nil || !sourceRestorePreparedMatches(p, request, intent, summary) {
			return Report{}, errSourceRestore
		}
		endpoint, err := sourceRestoreEndpoint(p, intent)
		if err != nil {
			return Report{}, errSourceRestore
		}
		begin, err := sourceRestoreBeginJSON(p, capture, endpoint)
		if err != nil {
			return Report{}, errSourceRestore
		}
		outcome, err := sourceRestoreEvidenceOutcome(p, begin)
		if err != nil {
			return Report{}, err
		}
		report := sourceRestoreReport(stage, summary, request.ImageID)
		report.EvidenceRecovery = outcome
		return report, nil
	})
}

func sourceRestoreReport(stage string, summary recordbackup.ComposeSourceBundleSummary, image string) Report {
	return Report{Stage: stage, Identity: summary.Bundle.Identity, TargetImageID: image,
		Files: summary.Bundle.Files, Bytes: summary.Bundle.Bytes, AgentState: summary.Bundle.AgentState}
}

func sourceRestoreRunLocked(ctx context.Context, o Options, r sourceRestoreRequest, intent sourceRestoreIntent, capture sourceretirement.RecoveryCapture, summary recordbackup.ComposeSourceBundleSummary, command string, activate bool) (string, error) {
	reader, err := sourceRestoreOpenW2(ctx, r.ReaderDatabaseURL)
	if err != nil {
		return "", err
	}
	defer reader.Close()
	witness, err := sourceretirement.NewAuthority(reader, capture.Witness)
	if err != nil {
		return "", errSourceRestore
	}
	state, err := witness.Snapshot(ctx)
	if err != nil || (state.Generation != capture.Generation && (state.Generation != capture.Generation+1 || state.RecoveryID != intent.RecoveryID)) {
		return "", errSourceRestore
	}
	operationDirectory := r.Target + ".houfeng-source-restore"
	publishing, err := sourceRestoreFilePresent(filepath.Join(operationDirectory, "publication-intent.json"))
	if err != nil {
		return "", errSourceRestore
	}
	if publishing || activate || command == "verify" {
		if !publishing || state.Generation != capture.Generation+1 || !state.HandoffCompleted {
			return "", errSourceRestore
		}
		p, err := readSourceRestorePreparedNotice(filepath.Join(operationDirectory, "prepared.json"))
		if err != nil || !sourceRestorePreparedMatches(p, r, intent, summary) {
			return "", errSourceRestore
		}
		completed, closeRole, err := sourceRestoreCompletedVerifier(ctx, reader, witness, p, intent, capture)
		if err != nil {
			return "", err
		}
		defer closeRole()
		if activate {
			if err := sourceRestoreActivate(ctx, p, completed); err != nil {
				return "", err
			}
			return "source_restored", nil
		}
		activated, err := sourceRestoreVerifyActivated(ctx, p, completed)
		if err != nil {
			return "", err
		}
		if activated {
			return "source_restored", nil
		}
		if command == "verify" {
			if err := sourceRestoreVerifyPublished(ctx, p, completed); err != nil {
				return "", err
			}
			return "sealed_closed", nil
		}
		if err := sourceRestorePublish(ctx, p, completed); err != nil {
			return "", err
		}
		return "sealed_closed", nil
	}

	var p sourceRestorePrepared
	if state.Generation == capture.Generation {
		p, err = sourceRestorePrepare(ctx, o, summary, intent.RecoveryID, r.EnrollmentRecoveryID)
	} else {
		p, err = sourceRestoreReadTarget(ctx, o, summary, intent.RecoveryID, r.EnrollmentRecoveryID, false)
	}
	if err != nil || !sourceRestorePreparedMatches(p, r, intent, summary) {
		return "", errSourceRestore
	}
	endpoint, err := sourceRestoreEndpoint(p, intent)
	if err != nil {
		return "", err
	}
	credentials, err := sourceRestoreCredentialsLoadOrCreate(p)
	if err != nil {
		return "", err
	}
	bootstrap, err := sourceRestoreOpenW2(ctx, sourceRestoreEnvURL("HOUFENG_SOURCE_WITNESS_BOOTSTRAP_DATABASE_URL"))
	if err != nil {
		return "", err
	}
	defer bootstrap.Close()
	if err := sourceRestoreVerifyW2Bootstrap(ctx, bootstrap, capture.Witness); err != nil {
		return "", err
	}
	provisioner, err := sourceRestoreOpenW2(ctx, sourceRestoreEnvURL("HOUFENG_SOURCE_WITNESS_PROVISIONER_DATABASE_URL"))
	if err != nil {
		return "", err
	}
	defer provisioner.Close()
	if err := sourceRestoreSameW2(ctx, bootstrap, reader, provisioner); err != nil {
		return "", err
	}
	provision, err := sourceretirement.NewAuthority(provisioner, capture.Witness)
	if err != nil {
		return "", errSourceRestore
	}
	inventory, err := witness.Inventory(ctx)
	if err != nil || inventory.State.Generation != state.Generation || capture.ValidateInventoryPrefix(inventory) != nil {
		return "", errSourceRestore
	}
	if state.Generation == capture.Generation {
		if inventory.State.HeadSequence != capture.TerminalSequence || inventory.State.HeadHash != capture.TerminalHash {
			return "", errSourceRestore
		}
	} else if inventory.State.Generation != capture.Generation+1 ||
		(inventory.State.Mode != "recovering" && inventory.State.Mode != "active") ||
		inventory.State.RecoveryID != p.RecoveryID {
		return "", errSourceRestore
	}
	if err := sourceRestoreCheckLegacyInventory(inventory, capture.DeploymentID); err != nil {
		return "", err
	}
	if state.Generation == capture.Generation {
		if inventory.State.Mode != "active" {
			return "", errSourceRestore
		}
		if err := sourceRestoreWithPreparedDB(ctx, p, func(conn *pgx.Conn) error {
			if err := sourceRestoreCheckInventory(ctx, p); err != nil {
				return err
			}
			manifest, err := sourceRestoreVerifyPredecessor(ctx, conn, p)
			if err != nil || manifest != p.Manifest {
				return errSourceRestore
			}
			begin, err := sourceRestoreBeginJSON(p, capture, endpoint)
			if err != nil {
				return errSourceRestore
			}
			return sourceRestoreRecoverEvidence(ctx, conn, p, capture, endpoint, begin)
		}); err != nil {
			return "", err
		}
	}
	begin, err := sourceRestoreBeginJSON(p, capture, endpoint)
	if err != nil || sourceRestoreCheckEvidenceRecord(p, begin) != nil || p.checkInventoryDomain(ctx, p.deployment()) != nil {
		return "", errSourceRestore
	}
	recoveryPool, err := sourceRestoreRecoveryRole(ctx, bootstrap, p, credentials)
	if err != nil {
		return "", err
	}
	defer recoveryPool.Close()
	recovery, err := sourceretirement.NewAuthority(recoveryPool, capture.Witness)
	if err != nil {
		return "", errSourceRestore
	}
	if state.Generation == capture.Generation {
		if err := provision.BindPrincipal(ctx, credentials.Recovery.Principal, "recovery", capture.Generation+1, p.RecoveryID); err != nil {
			return "", errSourceRestore
		}
		if _, err := provision.BeginExactRecovery(ctx, p.RecoveryID, endpoint, credentials.Recovery.Principal, capture, sourceRestoreDomain(p.Application)); err != nil {
			return "", errSourceRestore
		}
	}
	binding, err := recovery.ReadRecoveryBinding(ctx, p.RecoveryID)
	if err != nil || !sourceRestoreBindingMatches(p, credentials, binding) {
		return "", errSourceRestore
	}
	if err := sourceRestoreWithPreparedDB(ctx, p, func(conn *pgx.Conn) error {
		return sourceRestoreSeal(ctx, conn, p, r, capture, endpoint, credentials, binding, bootstrap, reader, provision, witness, recovery)
	}); err != nil {
		return "", err
	}
	completed := sourceRestoreCompletedCheck(p, capture, endpoint, credentials, reader, witness, recovery)
	if err := sourceRestorePublish(ctx, p, completed); err != nil {
		return "", err
	}
	return "sealed_closed", nil
}

func sourceRestoreCheckLegacyInventory(inventory sourceretirement.RecoveryInventory, deployment string) error {
	if _, exists := inventory.LegacyDeployments[deployment]; exists {
		return errors.New("source restore cannot reconcile legacy witness history for this deployment")
	}
	for _, blocker := range inventory.LegacyBlockers {
		if blocker.Unlocatable {
			return errors.New("source restore cannot reconcile an unlocatable legacy obligation")
		}
	}
	return nil
}

func sourceRestorePreparedMatches(p sourceRestorePrepared, r sourceRestoreRequest, intent sourceRestoreIntent, summary recordbackup.ComposeSourceBundleSummary) bool {
	return p.validIdentity() && p.Target == r.Target && p.Project == r.Project && p.TargetImage == r.ImageID &&
		p.RecoveryID == intent.RecoveryID && p.EnrollmentRecoveryID == r.EnrollmentRecoveryID && reflect.DeepEqual(p.Summary, summary)
}

func sourceRestoreEndpoint(p sourceRestorePrepared, intent sourceRestoreIntent) ([32]byte, error) {
	if !p.validIdentity() {
		return [32]byte{}, errSourceRestore
	}
	body, err := json.Marshal(p)
	if err != nil {
		return [32]byte{}, errSourceRestore
	}
	return sourceRestoreCredentialDigest("HOUFENG-SOURCE-RECOVERY-ENDPOINT-V1", []byte(intent.RequestDigest), body), nil
}

func sourceRestoreBindingMatches(p sourceRestorePrepared, c sourceRestoreCredentials, observed sourceretirement.RecoveryBinding) bool {
	target := sourceRestoreDomain(p.Application)
	target.ID = ""
	return observed == (sourceretirement.RecoveryBinding{RecoveryID: p.RecoveryID, CaptureID: p.Summary.Source.CaptureID, RecoveryPrincipal: c.Recovery.Principal, Target: target})
}

func sourceRestoreVerifyW2Bootstrap(ctx context.Context, bootstrap *pgxpool.Pool, domain sourceretirement.DomainIdentity) error {
	var ok bool
	err := bootstrap.QueryRow(ctx, `select session_user=current_user and current_setting('role')='none'
		and exists(select 1 from pg_roles where rolname=current_user and oid=10 and rolsuper)
		and exists(select 1 from public.record_platform_domain_identity
		where domain_kind='deletion_witness' and identity_mode='postgres_system' and domain_id=$1
		and postgres_system_identifier=$2 and database_oid=$3 and database_name=$4 and identity_epoch=$5
		and postgres_system_identifier=(select system_identifier::text from pg_control_system())
		and database_oid=(select oid from pg_database where datname=current_database()) and database_name=current_database())
		and exists(select 1 from public.schema_migrations where name='0004_source_recovery_cutpoint.sql')`,
		domain.ID, domain.SystemIdentifier, domain.DatabaseOID, domain.DatabaseName, int64(domain.Epoch)).Scan(&ok)
	if err != nil || !ok {
		return errSourceRestore
	}
	return nil
}

func sourceRestorePhaseProof(status sourceretirement.RecoveryStatus, phase string, value []byte) [32]byte {
	return sourceRestoreCredentialDigest("HOUFENG-SOURCE-RECOVERY-PHASE-V1", status.EndpointDigest[:], []byte(phase), value)
}
