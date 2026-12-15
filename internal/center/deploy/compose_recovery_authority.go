package deploy

import (
	"bytes"
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/attachments"
	"houfeng/internal/center/recordauthority"
	"houfeng/internal/center/sourceretirement"
)

func verifyRecoveredComposeAuthority(ctx context.Context, app *pgxpool.Pool, state recordauthority.VerifiedComposeState, maintenance *SourceMaintenanceConfig, binding recordauthority.ComposeRecoveryCredentialBinding) error {
	if maintenance.Witness != binding.Witness {
		return ErrComposeAuthorityLoadState
	}
	admission, err := readSourceAdmission(ctx, app)
	if err != nil || admission == nil || admission.DeploymentID != string(state.DeploymentID) || admission.Witness != binding.Witness ||
		admission.Generation != int64(binding.Generation) || admission.RecoveryID != binding.RecoveryID || admission.Mode != "active" {
		return ErrComposeAuthorityLoadState
	}
	var application, witness sourceretirement.DomainIdentity
	var appEpoch, witnessEpoch, generation, launchRevision int64
	var rid string
	boot, err := attachments.LiveLocalBootID()
	if err != nil {
		return ErrComposeAuthorityLoadState
	}
	var manifest, credentials, activation []byte
	err = app.QueryRow(ctx, `select application_domain_id, application_system_identifier, application_database_oid,
		application_database_name, application_identity_epoch, witness_domain_id, witness_system_identifier,
		witness_database_oid, witness_database_name, witness_identity_epoch, recovery_id, generation,
		manifest_digest, credential_manifest_digest, launch_revision, activation_digest
		from public.source_compose_recovery_status($1::uuid)`, boot).Scan(
		&application.ID, &application.SystemIdentifier, &application.DatabaseOID, &application.DatabaseName, &appEpoch,
		&witness.ID, &witness.SystemIdentifier, &witness.DatabaseOID, &witness.DatabaseName, &witnessEpoch,
		&rid, &generation, &manifest, &credentials, &launchRevision, &activation,
	)
	if err != nil || appEpoch <= 0 || witnessEpoch <= 0 || generation != admission.Generation || rid != binding.RecoveryID ||
		launchRevision <= 0 || !bytes.Equal(manifest, binding.ApplicationManifest[:]) || !bytes.Equal(credentials, binding.CredentialManifest[:]) {
		return ErrComposeAuthorityLoadState
	}
	application.Epoch, witness.Epoch = uint64(appEpoch), uint64(witnessEpoch)
	if application != binding.Application || witness != binding.Witness {
		return ErrComposeAuthorityLoadState
	}
	pool, observed, err := sourceWitness(ctx, witness, maintenance.ReaderDatabaseURL)
	if err != nil {
		return ErrComposeAuthorityLoadState
	}
	defer pool.Close()
	if !sourceActive(admission, maintenance, observed) {
		return ErrComposeAuthorityLoadState
	}
	w2, err := sourceretirement.NewAuthority(pool, witness)
	if err != nil {
		return ErrComposeAuthorityLoadState
	}
	enrolled, err := w2.ReadApplicationEnrollment(ctx, string(state.DeploymentID))
	if err != nil || enrolled.Generation != binding.Generation || enrolled.Application != application || enrolled.ActivationDigest == nil ||
		!bytes.Equal(activation, enrolled.ActivationDigest[:]) {
		return ErrComposeAuthorityLoadState
	}
	return nil
}
