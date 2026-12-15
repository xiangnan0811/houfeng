//go:build linux

package deploy

import "testing"

// Prepare the production query against a real PostgreSQL parser and the
// projection's relevant C84 column types. Multiple left inputs intentionally
// expose manifest_digest, as in the actual C84 schema.
func TestPostgresIntegrationSourceBackupProjectionQuery(t *testing.T) {
	ctx, pool := sourceBackupScratchDatabase(t)
	_, err := pool.Exec(ctx, `
create schema record_platform_internal;
create table public.record_platform_domain_identity (domain_id text, domain_kind text, identity_mode text, postgres_system_identifier text, database_oid oid, database_name text, identity_epoch bigint);
create table public.deployment_contract_state (deployment_id text, active_profile text, active_domain_identity_epoch bigint, project_id text);
create table public.source_authority_admission (deployment_id text, generation bigint, mode text, witness_domain_id text, witness_system_identifier text, witness_database_oid oid, witness_database_name text, witness_identity_epoch bigint, recovery_id text, coverage_seal bytea, credential_manifest_digest bytea, namespace_handoff_digest bytea, singleton boolean);
create table record_platform_internal.compose_source_membership_c84 (rid text, source_admission jsonb, current_manifest bytea, runtime_principal name, worker_principal name, target_revision bigint, center_target bytea, processor_target bytea, singleton boolean);
create table record_platform_internal.compose_membership_transition (activation_command bytea, rotation_command bytea, manifest_digest bytea, migration_set_digest bytea, singleton boolean);
create table record_platform_internal.record_birth_launch_state (opened boolean, revision bigint, manifest_digest bytea, runtime_principal name, worker_principal name, center_binding bytea, processor_binding bytea, singleton boolean);
create table public.app_acl_manifest_head (manifest_revision bigint, manifest_digest bytea, singleton boolean);
create table public.app_acl_manifest_revisions (manifest_revision bigint, manifest_digest bytea, sorted_migration_set_digest bytea);
create table record_platform_internal.record_birth_lineage (singleton boolean);
create table record_platform_internal.record_birth_keys (singleton boolean);
create table record_platform_internal.record_birth_bindings (singleton boolean);
create table record_platform_internal.record_birth_enabled (singleton boolean);
`)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Conn().Prepare(ctx, "source_backup_projection_shape", sourceBackupProjectionQuery); err != nil {
		t.Fatalf("prepare complete source snapshot projection: %v", err)
	}
}
