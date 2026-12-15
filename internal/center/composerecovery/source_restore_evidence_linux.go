//go:build linux

package composerecovery

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/sourceretirement"
	"houfeng/internal/center/store"
)

const sourceRestoreEvidenceRecordName = "restored-evidence.json"

type sourceRestoreEvidenceRecord struct {
	Version       int             `json:"version"`
	RecoveryID    string          `json:"recovery_id"`
	TargetImage   string          `json:"target_image"`
	APPManifest   [32]byte        `json:"app_manifest"`
	RecoveryBegin json.RawMessage `json:"recovery_begin"`
	Outcome       string          `json:"outcome"`
}

func sourceRestoreEvidenceRecordFor(p sourceRestorePrepared, begin []byte, outcome string) sourceRestoreEvidenceRecord {
	return sourceRestoreEvidenceRecord{Version: 1, RecoveryID: p.RecoveryID, TargetImage: p.TargetImage, APPManifest: p.Manifest, RecoveryBegin: begin, Outcome: outcome}
}

func sourceRestoreEvidenceOutcome(p sourceRestorePrepared, begin []byte) (string, error) {
	var record sourceRestoreEvidenceRecord
	found, err := sourceRestoreRecord(filepath.Join(p.directory(), sourceRestoreEvidenceRecordName), &record)
	if err != nil || !found || (record.Outcome != "complete" && record.Outcome != "incomplete") || !reflect.DeepEqual(record, sourceRestoreEvidenceRecordFor(p, begin, record.Outcome)) {
		return "", errSourceRestore
	}
	if record.Outcome == "complete" {
		return "verified", nil
	}
	return "legacy-incomplete", nil
}

func sourceRestoreCheckEvidenceRecord(p sourceRestorePrepared, begin []byte) error {
	_, err := sourceRestoreEvidenceOutcome(p, begin)
	return err
}

// The independently verified predecessor remains isolated and source-closed.
// Commit the evidence pass and protected record before any W2 transition. If
// the controller stops after commit, the same pass is safe to replay.
func sourceRestoreRecoverEvidence(ctx context.Context, app *pgx.Conn, p sourceRestorePrepared, capture sourceretirement.RecoveryCapture, endpoint [32]byte, begin []byte) error {
	expected, err := sourceRestoreBeginJSON(p, capture, endpoint)
	if err != nil || app == nil || capture.Generation != uint64(p.Summary.Source.PredecessorGeneration) || capture.CaptureID != p.Summary.Source.CaptureID || capture.DeploymentID != p.Summary.Bundle.Identity.DeploymentID || endpoint == [32]byte{} || !bytes.Equal(begin, expected) {
		return errSourceRestore
	}
	tx, err := app.Begin(ctx)
	if err != nil {
		return errSourceRestore
	}
	defer tx.Rollback(context.Background())
	if _, err := tx.Exec(ctx, `lock table public.source_authority_admission, record_platform_internal.record_birth_launch_state in share row exclusive mode`); err != nil {
		return errSourceRestore
	}
	var exact bool
	previous, witness := p.Summary.Source.Application, p.Summary.Source.Witness
	err = tx.QueryRow(ctx, `select current_user=session_user and current_setting('role')='none'
		and exists(select 1 from pg_catalog.pg_roles where rolname=session_user and oid=10 and rolsuper and rolcanlogin)
		and not pg_is_in_recovery()
		and (select system_identifier::text from pg_catalog.pg_control_system())=$1
		and (select oid from pg_catalog.pg_database where datname=current_database())=$2 and current_database()=$3
		and d.domain_id=$4 and d.postgres_system_identifier=$5 and d.database_oid=$6 and d.database_name=$7 and d.identity_epoch=$8
		and (select count(*) from public.record_platform_domain_identity)=1
		and s.deployment_id=$9 and s.mode='closed' and s.generation=$10 and s.recovery_id is null
		and s.coverage_seal is null and s.credential_manifest_digest is null and s.namespace_handoff_digest is null
		and (s.witness_domain_id,s.witness_system_identifier,s.witness_database_oid,s.witness_database_name,s.witness_identity_epoch)=($11,$12,$13,$14,$15)
		and not l.opened and h.manifest_digest=$16 and l.manifest_digest=h.manifest_digest
		from public.record_platform_domain_identity d cross join public.source_authority_admission s
		cross join record_platform_internal.record_birth_launch_state l cross join public.app_acl_manifest_head h
		where s.singleton and l.singleton and h.singleton`,
		p.Application.SystemIdentifier, p.Application.DatabaseOID, p.Application.DatabaseName,
		previous.ID, previous.SystemIdentifier, previous.DatabaseOID, previous.DatabaseName, previous.Epoch,
		capture.DeploymentID, int64(capture.Generation), witness.ID, witness.SystemIdentifier, witness.DatabaseOID, witness.DatabaseName, witness.Epoch, p.Manifest[:]).Scan(&exact)
	if err != nil || !exact {
		return errSourceRestore
	}
	complete, err := store.RecoverRestoredEvidence(ctx, tx)
	if err != nil {
		return errSourceRestore
	}
	if err := tx.Commit(ctx); err != nil {
		return errSourceRestore
	}
	outcome := "incomplete"
	if complete {
		outcome = "complete"
	}
	return sourceRestoreRecordOnce(p.directory(), sourceRestoreEvidenceRecordName, sourceRestoreEvidenceRecordFor(p, begin, outcome))
}
