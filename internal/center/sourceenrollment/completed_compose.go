package sourceenrollment

import (
	"bytes"
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/platformmigrate"
	"houfeng/internal/center/sourceretirement"
)

// VerifyCompletedCompose observes an already completed generation-one enrollment.
// The caller holds the Compose maintenance fence and verifies the signed V1
// projection. This function does not enroll, activate, renew, or repair anything.
func VerifyCompletedCompose(ctx context.Context, appBootstrap, witnessBootstrap, witnessReader *pgxpool.Pool, config Config, expectedAPP sourceretirement.DomainIdentity) ([32]byte, error) {
	return verifyCompletedCompose(ctx, appBootstrap, witnessBootstrap, witnessReader, config, expectedAPP, expiredComposeMembershipGate{deployment: config.DeploymentID})
}

// VerifyCompletedComposeForDualAdmission observes the completed enrollment while
// membership is checked separately by the dual-admission coordinator, including on replay.
func VerifyCompletedComposeForDualAdmission(ctx context.Context, appBootstrap, witnessBootstrap, witnessReader *pgxpool.Pool, config Config, expectedAPP sourceretirement.DomainIdentity) ([32]byte, error) {
	return verifyCompletedCompose(ctx, appBootstrap, witnessBootstrap, witnessReader, config, expectedAPP, nil)
}

func verifyCompletedCompose(ctx context.Context, appBootstrap, witnessBootstrap, witnessReader *pgxpool.Pool, config Config, expectedAPP sourceretirement.DomainIdentity, gate AdmissionGate) ([32]byte, error) {
	var empty [32]byte
	if ctx == nil || appBootstrap == nil || witnessBootstrap == nil || witnessReader == nil ||
		config.Roles.Validate() != nil || !canonicalID(config.DeploymentID, "dp-") ||
		!canonicalID(config.Witness.ID, "rd-") || config.Witness.Epoch != 1 ||
		expectedAPP.Epoch != 1 || expectedAPP.DatabaseName != "houfeng" ||
		expectedAPP.SystemIdentifier == config.Witness.SystemIdentifier {
		return empty, fmt.Errorf("invalid completed Compose enrollment configuration")
	}
	credentials := []platformmigrate.SourceRoleCredential{
		{Principal: config.Roles.CenterRuntime, Password: config.Passwords.Runtime},
		{Principal: config.Roles.PlatformAdmin, Password: config.Passwords.PlatformAdmin},
		{Principal: config.Roles.DeletionWorker, Password: config.Passwords.DeletionWorker},
		{Principal: config.Roles.Migrator, Password: config.Passwords.Migrator},
		{Principal: config.AuthorityRole, Password: config.Passwords.Authority},
		config.Producer,
	}
	purposes := [...]string{"runtime", "admin", "worker", "migrator", "authority", "producer"}
	var commitments [6][32]byte
	seen := make(map[string]bool, len(credentials))
	for i, credential := range credentials {
		if credential.Principal == "" || credential.Password == "" || uint64(len(credential.Password)) > uint64(^uint32(0)) || seen[credential.Principal] {
			return empty, fmt.Errorf("invalid completed Compose role configuration")
		}
		seen[credential.Principal] = true
		commitments[i] = CredentialCommitment(purposes[i], credential.Principal, credential.Password)
	}

	if err := verifyCompletedComposeApp(ctx, appBootstrap, config, expectedAPP, credentials[:5], commitments, gate); err != nil {
		return empty, err
	}
	digest := activationDigest(config.DeploymentID, expectedAPP, config.Witness, commitments)
	if err := verifyCompletedComposeWitness(ctx, witnessBootstrap, witnessReader, config, expectedAPP, credentials, commitments, digest); err != nil {
		return empty, err
	}
	return digest, nil
}

// expiredComposeMembershipGate verifies the signed stock V1 tuple against the
// actual APP clock and contract. It is deliberately separate from runtime gates.
type expiredComposeMembershipGate struct{ deployment string }

func (gate expiredComposeMembershipGate) Admit(ctx context.Context, tx pgx.Tx) error {
	var matches bool
	err := tx.QueryRow(ctx, `select exists (
		select 1 from public.deployment_membership m
		join public.deployment_contract_state c on c.project_id=m.project_id and c.deployment_id=m.deployment_id
		where m.instance_id='compose-center' and m.deployment_id=$1 and m.project_id='default'
		  and m.instance_kind='api' and m.capability='records.runtime'
		  and m.deployment_epoch=1 and m.fence_contract_version=1
		  and m.load_balancer_admitted and not m.queue_admitted
		  and m.heartbeat_expires_at <= clock_timestamp()
		  and c.activation_sequence=1 and c.active_profile in ('postgres_sync','s3_worm')
		  and c.minimum_fence_contract_version > 0 and m.fence_contract_version >= c.minimum_fence_contract_version
	)`, gate.deployment).Scan(&matches)
	if err != nil || !matches {
		return fmt.Errorf("expired Compose membership or deployment contract mismatch")
	}
	return nil
}

func verifyCompletedComposeApp(ctx context.Context, pool *pgxpool.Pool, config Config, expected sourceretirement.DomainIdentity, credentials []platformmigrate.SourceRoleCredential, commitments [6][32]byte, gate AdmissionGate) error {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return fmt.Errorf("begin completed application observation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	actual, err := checkApplication(ctx, tx, gate, config, credentials)
	if err != nil {
		return err
	}
	if actual != expected {
		return fmt.Errorf("completed application physical identity mismatch")
	}
	var exact bool
	err = tx.QueryRow(ctx, `select (select count(*)=1 from public.source_authority_admission)
		and exists(select 1 from public.source_authority_admission where singleton and deployment_id=$1
		 and witness_domain_id=$2 and witness_system_identifier=$3 and witness_database_oid=$4::oid
		 and witness_database_name=$5 and witness_identity_epoch=$6 and generation=1 and mode='active'
		 and recovery_id is null and coverage_seal is null and credential_manifest_digest is null and namespace_handoff_digest is null)`,
		config.DeploymentID, config.Witness.ID, config.Witness.SystemIdentifier, config.Witness.DatabaseOID, config.Witness.DatabaseName, int64(config.Witness.Epoch)).Scan(&exact)
	if err != nil || !exact {
		return fmt.Errorf("completed application source admission mismatch")
	}
	rows, err := tx.Query(ctx, `select principal::text,generation,purpose,credential_commitment from public.source_application_principals`)
	if err != nil {
		return fmt.Errorf("read completed application principals: %w", err)
	}
	purposes := map[string]int{"runtime": 0, "admin": 1, "worker": 2, "migrator": 3, "authority": 4}
	count := 0
	for rows.Next() {
		var principal, purpose string
		var generation int64
		var commitment []byte
		if err := rows.Scan(&principal, &generation, &purpose, &commitment); err != nil {
			rows.Close()
			return fmt.Errorf("scan completed application principal: %w", err)
		}
		i, ok := purposes[purpose]
		if !ok || generation != 1 || principal != credentials[i].Principal || !bytes.Equal(commitment, commitments[i][:]) {
			rows.Close()
			return fmt.Errorf("completed application principal mismatch")
		}
		count++
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return fmt.Errorf("iterate completed application principals: %w", err)
	}
	if count != 5 {
		return fmt.Errorf("incomplete completed application principals")
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit completed application observation: %w", err)
	}
	return nil
}

func verifyCompletedComposeWitness(ctx context.Context, bootstrap, pool *pgxpool.Pool, config Config, app sourceretirement.DomainIdentity, credentials []platformmigrate.SourceRoleCredential, commitments [6][32]byte, digest [32]byte) error {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return fmt.Errorf("begin completed witness observation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	bootstrapTx, err := bootstrap.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted, AccessMode: pgx.ReadOnly})
	if err != nil {
		return fmt.Errorf("begin completed witness bootstrap observation: %w", err)
	}
	defer func() { _ = bootstrapTx.Rollback(ctx) }()
	config.BeforeWrite = nil
	if _, err := checkWitnessInTx(ctx, bootstrapTx, config); err != nil {
		return err
	}

	// A copied cluster preserves its system identifier, database OID and all
	// immutable rows. Bind these live transactions using a fresh local marker.
	// Generate it inside PostgreSQL and compare query results locally so the
	// marker never appears in SQL text or bound parameters that may be logged.
	var marker, role, database string
	var pid int32
	if err := tx.QueryRow(ctx, `select pg_catalog.set_config('application_name', pg_catalog.gen_random_uuid()::text, true),
		pg_catalog.pg_backend_pid(), session_user::text, current_database()`).Scan(&marker, &pid, &role, &database); err != nil {
		return fmt.Errorf("read witness reader session identity: %w", err)
	}
	var observedMarker, observedRole, observedDatabase string
	if err := bootstrapTx.QueryRow(ctx, `select application_name, usename, datname from pg_catalog.pg_stat_activity where pid=$1`, pid).
		Scan(&observedMarker, &observedRole, &observedDatabase); err != nil || observedMarker != marker || observedRole != role || observedDatabase != database {
		return fmt.Errorf("witness reader and bootstrap session mismatch")
	}
	var domain sourceretirement.DomainIdentity
	var epoch, generation, sequence int64
	var mode string
	var recovery *string
	var handoff, reader bool
	var head []byte
	err = tx.QueryRow(ctx, `select domain_id,system_identifier,database_oid,database_name,identity_epoch,
		generation,mode,recovery_id,handoff_completed,head_sequence,head_hash from public.source_authority_snapshot()`).Scan(
		&domain.ID, &domain.SystemIdentifier, &domain.DatabaseOID, &domain.DatabaseName, &epoch,
		&generation, &mode, &recovery, &handoff, &sequence, &head)
	if err != nil {
		return fmt.Errorf("read completed witness snapshot: %w", err)
	}
	var zeroHead [32]byte
	if epoch != 1 || generation != 1 || mode != "active" || recovery != nil || !handoff || sequence < 0 || len(head) != 32 || (sequence == 0) != bytes.Equal(head, zeroHead[:]) {
		return fmt.Errorf("completed witness state mismatch")
	}
	domain.Epoch = uint64(epoch)
	if domain != config.Witness {
		return fmt.Errorf("completed witness identity mismatch")
	}
	err = tx.QueryRow(ctx, `select session_user=current_user and exists(select 1 from public.source_authority_principals
		where principal=session_user and purpose='reader' and generation=1 and recovery_id is null)`).Scan(&reader)
	if err != nil || !reader {
		return fmt.Errorf("completed witness reader identity mismatch")
	}
	var exact bool
	err = tx.QueryRow(ctx, `select (select count(*)=1 from public.source_application_enrollments)
		and (select count(*)=1 from public.source_application_activations)
		and exists(select 1 from public.source_application_enrollments e join public.source_application_activations a using(generation)
		 where e.generation=1 and e.deployment_id=$1 and e.application_domain_id=$2
		 and e.application_system_identifier=$3 and e.application_database_oid=$4::oid
		 and e.application_database_name=$5 and e.application_identity_epoch=$6 and a.activation_digest=$7)`,
		config.DeploymentID, app.ID, app.SystemIdentifier, app.DatabaseOID, app.DatabaseName, int64(app.Epoch), digest[:]).Scan(&exact)
	if err != nil || !exact {
		return fmt.Errorf("completed witness application activation mismatch")
	}
	rows, err := tx.Query(ctx, `select generation,purpose,principal::text,commitment,secret_fingerprint from public.source_authority_credentials`)
	if err != nil {
		return fmt.Errorf("read completed witness credentials: %w", err)
	}
	purposes := map[string]int{"runtime": 0, "admin": 1, "worker": 2, "migrator": 3, "producer": 5}
	count := 0
	for rows.Next() {
		var rowGeneration int64
		var purpose, principal string
		var commitment, fingerprint []byte
		if err := rows.Scan(&rowGeneration, &purpose, &principal, &commitment, &fingerprint); err != nil {
			rows.Close()
			return fmt.Errorf("scan completed witness credential: %w", err)
		}
		i, ok := purposes[purpose]
		if !ok || rowGeneration != 1 || principal != credentials[i].Principal || !bytes.Equal(commitment, commitments[i][:]) {
			rows.Close()
			return fmt.Errorf("completed witness credential mismatch")
		}
		expectedFingerprint := CredentialSecretFingerprint(credentials[i].Password)
		if !bytes.Equal(fingerprint, expectedFingerprint[:]) {
			rows.Close()
			return fmt.Errorf("completed witness credential fingerprint mismatch")
		}
		count++
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return fmt.Errorf("iterate completed witness credentials: %w", err)
	}
	if count != 5 {
		return fmt.Errorf("incomplete completed witness credentials")
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit completed witness observation: %w", err)
	}
	if err := bootstrapTx.Commit(ctx); err != nil {
		return fmt.Errorf("commit completed witness bootstrap observation: %w", err)
	}
	return nil
}
