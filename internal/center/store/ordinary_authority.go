package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recordplatform"
)

// ObserveOrdinaryAuthority observes the signed ordinary Compose membership and
// the absence of source and birth authority using the admitted Center login.
// The identity contains only stable APP and launch facts, never heartbeat times.
func ObserveOrdinaryAuthority(ctx context.Context, pool *pgxpool.Pool, gate AdmissionGate, witness WitnessedRecordSubjectTombstoneSource, deployment string, launch [32]byte) (identity [32]byte, membershipOK, witnessOK bool) {
	if ctx == nil || pool == nil || launch == ([32]byte{}) || recordplatform.ValidateDeploymentID(recordplatform.DeploymentID(deployment)) != nil {
		return
	}
	center, ok := gate.(*DeploymentMembershipAdmissionGate)
	if !ok || center == nil || center.identity != (DeploymentMembershipIdentity{
		InstanceID: "compose-center", DeploymentID: recordplatform.DeploymentID(deployment), ProjectID: recordplatform.ProjectIDDefault,
		InstanceKind: "api", Capability: "records.runtime",
	}) {
		return
	}
	reader, ok := witness.(*WitnessedRecordSubjectTombstoneReader)
	if !ok || reader == nil || reader.deploymentID != recordplatform.DeploymentID(deployment) || reader.projectID != recordauth.ProjectIDDefault || reader.witness != nil || reader.local != pool {
		return
	}
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted, AccessMode: pgx.ReadOnly})
	if err != nil {
		return
	}
	defer tx.Rollback(ctx)

	var session, current, database, role, setting string
	var databaseOID uint32
	var activation, manifest, birth []byte
	var pairOK, sourceAbsent, historyAbsent bool
	err = tx.QueryRow(ctx, `
		select session_user::text, current_user::text, current_database()::text,
		       current_setting('role'), coalesce(current_setting('houfeng.birth_launch_digest',true),''),
		       (select oid from pg_catalog.pg_database where datname=current_database()),
		       c.activation_bundle_digest, h.manifest_digest,
		       public.record_birth_continuity_binding(),
		       not exists (select 1 from public.source_authority_admission),
		       not exists(select 1 from public.source_retirement_barriers)
		         and not exists(select 1 from public.source_retirement_pins)
		         and not exists(select 1 from public.source_retirement_coverage_unknown)
		         and not exists(select 1 from public.source_deletion_tombstones),
		       (select count(*)=2 and coalesce(bool_and(
		           project_id='default' and deployment_epoch=2 and fence_contract_version=1 and
		           capability='records.runtime' and heartbeat_expires_at>clock_timestamp() and
		           ((instance_id='compose-center' and instance_kind='api' and load_balancer_admitted and not queue_admitted) or
		            (instance_id='compose-processor' and instance_kind='worker' and not load_balancer_admitted and queue_admitted))),false)
		        from public.deployment_membership where deployment_id=$1 and project_id='default')
		from public.deployment_contract_state c
		join public.app_acl_manifest_head h on h.singleton
		join public.app_acl_manifest_revisions r using (manifest_revision,manifest_digest)
		where c.project_id='default' and c.deployment_id=$1`, deployment).Scan(
		&session, &current, &database, &role, &setting, &databaseOID, &activation, &manifest, &birth, &sourceAbsent, &historyAbsent, &pairOK)
	config := pool.Config().ConnConfig
	if err != nil || session == "" || session != current || session != config.User || database == "" || database != config.Database || databaseOID == 0 || role != "none" || setting != hex.EncodeToString(launch[:]) || len(activation) != sha256.Size || len(manifest) != sha256.Size {
		return
	}

	// The statement above observes all history, including pins for older
	// generations, together with the birth and membership facts.
	witnessOK = sourceAbsent && historyAbsent && birth == nil
	if witnessOK {
		_, err = tx.Exec(ctx, `select public.record_birth_continuity_assert($1::bytea)`, []byte{})
		witnessOK = err == nil
		if err != nil {
			return
		}
	}
	if !pairOK || center.Admit(ctx, tx) != nil {
		return
	}
	processor := &DeploymentMembershipAdmissionGate{identity: DeploymentMembershipIdentity{
		InstanceID: "compose-processor", DeploymentID: recordplatform.DeploymentID(deployment), ProjectID: recordplatform.ProjectIDDefault,
		InstanceKind: "worker", Capability: "records.runtime",
	}}
	if processor.Admit(ctx, tx) != nil {
		return
	}

	// Successful admission alone also permits the legacy absent-registry path.
	// Catch only the exact stale-registration refusal inside PostgreSQL. The
	// exception subtransaction rolls back the temporary wrong digest, leaving
	// the original launch setting in place for the rest of this transaction.
	if _, err = tx.Exec(ctx, `do $probe$
		declare refusal text; claimed text := current_setting('houfeng.birth_launch_digest');
		begin
		  begin
		    perform set_config('houfeng.birth_launch_digest',
		      (case when left(claimed,1)='0' then '1' else '0' end) || substring(claimed from 2), true);
		    perform public.source_application_admit();
		  exception when sqlstate '42501' then
		    get stacked diagnostics refusal = message_text;
		    if refusal <> 'runtime launch admission is stale' then
		      raise;
		    end if;
		    return;
		  end;
		  raise exception using errcode='55000', message='runtime launch registration not proved';
		end $probe$`); err != nil {
		return
	}
	membershipOK = true
	encoded, err := json.Marshal(struct {
		Deployment  string
		Launch      [32]byte
		Database    string
		DatabaseOID uint32
		Role        string
		Activation  []byte
		Manifest    []byte
	}{deployment, launch, database, databaseOID, session, activation, manifest})
	if err != nil {
		membershipOK = false
		return
	}
	identity = sha256.Sum256(encoded)
	return
}
