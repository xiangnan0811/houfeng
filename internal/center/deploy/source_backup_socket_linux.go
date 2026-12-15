//go:build linux

package deploy

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
)

// sourceBackupSocketStopPreflight is used only after the exact stop intent is
// durable. It lets an already socket-only stock DB be cleanly stopped again
// after reboot without opening its old network listener or restamping a capture.
func sourceBackupSocketStopPreflight(ctx context.Context, intent sourceBackupIntent) error {
	facts := struct {
		Application   any    `json:"application"`
		Deployment    string `json:"deployment"`
		EnrollmentRID string `json:"enrollment_rid"`
		Revision      int64  `json:"revision"`
		Center        []byte `json:"center"`
		Processor     []byte `json:"processor"`
	}{intent.Request.Application, intent.Request.DeploymentID, intent.Evidence.Request.RecoveryID, intent.Evidence.Revision, intent.Evidence.Center, intent.Evidence.Processor}
	body, err := json.Marshal(facts)
	if err != nil {
		return errComposeOfflineFence
	}
	encoded := base64.StdEncoding.EncodeToString(body)
	query := `with expected as (select convert_from(decode('` + encoded + `','base64'),'UTF8')::jsonb j)
select coalesce((select
  d.domain_id=e.j->'application'->>'ID' and d.identity_epoch=(e.j->'application'->>'Epoch')::bigint
  and d.database_name=e.j->'application'->>'DatabaseName' and d.database_oid=(e.j->'application'->>'DatabaseOID')::oid
  and d.postgres_system_identifier=e.j->'application'->>'SystemIdentifier'
  and d.postgres_system_identifier=(select system_identifier::text from pg_catalog.pg_control_system())
  and d.database_oid=(select oid from pg_catalog.pg_database where datname=current_database())
  and d.database_name=current_database() and d.domain_kind='application' and d.identity_mode='postgres_system'
  and s.deployment_id=e.j->>'deployment' and s.generation=1 and s.mode='closed' and s.recovery_id is null
  and a.rid=e.j->>'enrollment_rid' and a.source_admission=jsonb_set(to_jsonb(s),'{mode}','"active"'::jsonb)
  and l.revision=(e.j->>'revision')::bigint and not l.opened and l.revision=a.target_revision
  and l.center_binding=decode(e.j->>'center','base64') and l.center_binding=a.center_target
  and l.processor_binding=decode(e.j->>'processor','base64') and l.processor_binding=a.processor_target
  and not exists(select 1 from record_platform_internal.record_birth_lineage)
  and not exists(select 1 from record_platform_internal.record_birth_keys)
  and not exists(select 1 from record_platform_internal.record_birth_bindings)
  and not exists(select 1 from record_platform_internal.record_birth_enabled)
  and not exists(select 1 from pg_catalog.pg_database where datname not in ('houfeng','postgres','template0','template1'))
  and not exists(select 1 from pg_catalog.pg_prepared_xacts)
  from expected e cross join public.record_platform_domain_identity d
  cross join public.source_authority_admission s
  cross join record_platform_internal.compose_source_membership_c84 a
  cross join record_platform_internal.record_birth_launch_state l
  where s.singleton and a.singleton and l.singleton),false)`
	result, err := sourceBackupSocketSQL(ctx, intent.Request.Fence.DatabaseContainerID, query)
	if err != nil || result != "t" {
		return errComposeOfflineFence
	}
	result, err = sourceBackupSocketSQL(ctx, intent.Request.Fence.DatabaseContainerID, `select coalesce(bool_and(pg_catalog.pg_terminate_backend(pid,5000)),true) from pg_catalog.pg_stat_activity where backend_type='client backend' and pid<>pg_catalog.pg_backend_pid()`)
	if err != nil || result != "t" {
		return errComposeOfflineFence
	}
	result, err = sourceBackupSocketSQL(ctx, intent.Request.Fence.DatabaseContainerID, `select not exists(select 1 from pg_catalog.pg_prepared_xacts) and not exists(select 1 from pg_catalog.pg_stat_activity where backend_type='client backend' and pid<>pg_catalog.pg_backend_pid())`)
	if err != nil || result != "t" {
		return errComposeOfflineFence
	}
	return nil
}

func sourceBackupSocketSQL(ctx context.Context, id, query string) (string, error) {
	body, err := fenceDocker(ctx, "exec", "--user", "postgres", id, "psql", "-X", "-qAt", "-w", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "houfeng", "-c", query)
	if err != nil {
		return "", errComposeOfflineFence
	}
	return strings.TrimSpace(string(body)), nil
}
