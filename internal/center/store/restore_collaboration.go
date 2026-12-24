package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

var ErrRestoredNotificationAudit = errors.New("restore collaboration: inconsistent survivor notification audit")

// validateRestoredCollaboration checks durable collaboration facts at the
// archived cut. Retained delivery evidence deliberately outlives its online
// notification and may receive additional provider reports after handoff.
func validateRestoredCollaboration(ctx context.Context, tx pgx.Tx) error {
	// READ COMMITTED needs write-excluding locks across all of the reads below.
	// The order is fixed, and NOWAIT makes an unexpected writer fail recovery.
	_, err := tx.Exec(ctx, `lock table
		public.deletion_reservations,
		public.record_action_events,
		public.record_actions,
		public.record_comment_mentions,
		public.record_comment_replies,
		public.record_comment_revisions,
		public.record_comment_tombstones,
		public.record_comments,
		public.record_followers,
		public.record_notification_audit_summaries,
		public.record_notification_deliveries,
		public.record_notification_delivery_attempts,
		public.record_notification_delivery_completions,
		public.record_notification_delivery_facts,
		public.record_notification_delivery_handoffs,
		public.record_notification_delivery_starts,
		public.record_notification_recipients,
		public.record_notifications,
		public.record_outbox,
		public.record_purge_operations,
		public.records
		in share row exclusive mode nowait`)
	if err != nil {
		return fmt.Errorf("restore collaboration: lock unavailable: %w", err)
	}

	checks := []struct {
		name string
		sql  string
	}{
		{"survivor notification audit", `
			select exists (
			  select 1 from public.record_notification_audit_summaries a
			  left join public.records r on r.record_id=a.record_id and r.project_id=a.project_id
			  where r.record_id is null
			    or not ((a.subject_kind='record' and a.event_kind in ('record_owner_changed','record_participant_changed','record_follow_up_due','security_access_revoked'))
			      or (a.subject_kind='action' and a.event_kind in ('action_assigned','action_completed','action_cancelled'))
			      or (a.subject_kind='comment' and a.event_kind in ('comment_replied','comment_mentioned')))
			    or a.sent_count::numeric+a.unknown_count::numeric+a.permanent_failed_count::numeric > a.delivery_count
			    or exists(select 1 from public.record_notifications n where n.notification_id=a.notification_id)
			)`},
		{"live notification identity", `
			select exists (
			  select 1 from public.record_notifications n
			  left join public.records r on r.record_id=n.record_id and r.project_id=n.project_id
			  where r.record_id is null
			    or not ((n.subject_kind='record' and n.subject_id=n.record_id and n.event_kind in ('record_owner_changed','record_participant_changed','record_follow_up_due','security_access_revoked'))
			      or (n.subject_kind='action' and n.event_kind in ('action_assigned','action_completed','action_cancelled'))
			      or (n.subject_kind='comment' and n.event_kind in ('comment_replied','comment_mentioned')))
			  union all
			  select 1 from public.record_notification_recipients p
			  left join public.record_notifications n on n.notification_id=p.notification_id and n.record_id=p.record_id
			  where n.notification_id is null or p.record_fence_epoch<>n.record_fence_epoch or p.authorization_epoch<>n.authorization_epoch
			  union all
			  select 1 from public.record_notification_deliveries d
			  left join public.record_notifications n on n.notification_id=d.notification_id and n.record_id=d.record_id
			  where n.notification_id is null or d.record_fence_epoch<>n.record_fence_epoch or d.authorization_epoch<>n.authorization_epoch
			)`},
		{"retained delivery evidence", `
			select exists (
			  select 1 from public.record_notification_delivery_starts s
			  where s.correlation_digest is distinct from record_platform_internal.record_external_delivery_correlation(to_jsonb(s),s.attempt_no::bigint,s.started_at)
			    or s.attempt_id is distinct from 'rna_'||encode(sha256(
			      record_platform_internal.source_retirement_field(convert_to('houfeng.record-collaboration.notification-delivery-attempt.v1','UTF8'))||
			      record_platform_internal.source_retirement_field(convert_to(s.delivery_id,'UTF8'))||int8send(s.attempt_no::bigint)),'hex')
			    or exists(select 1 from public.record_notification_deliveries d where d.delivery_id=s.delivery_id
			      and (row(d.record_id,d.notification_id,d.recipient_user_id,d.channel,d.binding_id,d.authorization_epoch,d.record_fence_epoch)
			        is distinct from row(s.record_id,s.notification_id,s.recipient_user_id,s.channel,s.binding_id,s.authorization_epoch,s.record_fence_epoch)
			        or d.attempt_count<s.attempt_no))
			    or exists(select 1 from public.record_notifications n where n.notification_id=s.notification_id
			      and row(n.project_id,n.record_id,n.source_version,n.record_fence_epoch)
			        is distinct from row(s.project_id,s.record_id,s.source_version,s.record_fence_epoch))
			  union all
			  select 1 from public.record_notification_delivery_facts f
			  left join public.record_notification_delivery_starts s on s.attempt_id=f.attempt_id
			  where s.attempt_id is null or row(f.project_id,f.record_id) is distinct from row(s.project_id,s.record_id)
			    or f.evidence_digest is distinct from record_platform_internal.record_external_delivery_fact_digest(s.correlation_digest,f.fact_kind,f.outcome,f.reason_code)
			  union all
			  select 1 from public.record_notification_delivery_completions c
			  left join public.record_notification_delivery_starts s on s.attempt_id=c.attempt_id
			  left join public.record_notification_delivery_facts f on f.attempt_id=c.attempt_id and f.fact_kind=c.fact_kind and f.evidence_digest=c.evidence_digest
			  where c.attempt_id is not null and (s.attempt_id is null or f.attempt_id is null
			    or row(c.delivery_id,c.attempt_no,c.project_id,c.record_id,c.notification_id,c.recipient_user_id,c.channel,c.binding_id,
			      c.source_version,c.authorization_epoch,c.record_fence_epoch,c.started_at,c.outbox_row_id,c.event_expires_at)
			      is distinct from row(s.delivery_id,s.attempt_no,s.project_id,s.record_id,s.notification_id,s.recipient_user_id,s.channel,s.binding_id,
			      s.source_version,s.authorization_epoch,s.record_fence_epoch,s.started_at,s.outbox_row_id,s.event_expires_at)
			    or (c.request_evidence_digest is not null and not exists(select 1 from public.record_notification_delivery_facts request
			      where request.attempt_id=c.attempt_id and request.fact_kind='provider_report' and request.evidence_digest=c.request_evidence_digest)))
			)`},
		{"delivery handoff", `
			with terminal as (
			  select o.operation_id,r.project_id,r.object_id as record_id
			  from public.record_purge_operations o join public.deletion_reservations r on r.reservation_id=o.reservation_id
			  where o.deletion_contract_version=2 and o.operation_state='online_purged' and r.object_kind='record'
			)
			select exists (
			  select 1 from public.record_notification_delivery_handoffs h
			  left join public.record_purge_operations o on o.operation_id=h.operation_id
			  left join public.deletion_reservations r on r.reservation_id=o.reservation_id
			  left join public.record_notification_delivery_starts s on s.attempt_id=h.attempt_id
			  cross join lateral (select case when convert_from(h.legacy_observation,'UTF8') is json array
			    then convert_from(h.legacy_observation,'UTF8')::jsonb end as observation) x
			  where r.reservation_id is null or r.object_kind<>'record' or row(h.project_id,h.record_id) is distinct from row(r.project_id,r.object_id)
			    or (h.attempt_id is not null and (s.attempt_id is null or
			      row(h.delivery_id,h.attempt_no,h.project_id,h.record_id,h.notification_id,h.record_fence_epoch,h.start_correlation_digest)
			      is distinct from row(s.delivery_id,s.attempt_no,s.project_id,s.record_id,s.notification_id,s.record_fence_epoch,s.correlation_digest)))
			    or (h.attempt_id is null and (h.legacy_observation_digest is distinct from sha256(h.legacy_observation)
			      or x.observation is null
			      or case h.legacy_observation_kind
			        when 'predecessor' then
			          jsonb_array_length(x.observation)<>13
			          or row(x.observation->0,x.observation->1,x.observation->2,x.observation->3,x.observation->4,x.observation->5,x.observation->6)
			            is distinct from row(to_jsonb('houfeng.external-delivery.legacy-handoff.v1'::text),to_jsonb(h.project_id),to_jsonb(h.record_id),to_jsonb(h.delivery_id),to_jsonb(h.attempt_no),to_jsonb(h.notification_id),to_jsonb(h.record_fence_epoch))
			          or coalesce(nullif(x.observation#>'{11,0}','null'::jsonb),nullif(x.observation#>'{12,0}','null'::jsonb)) is distinct from to_jsonb(h.legacy_outbox_row_id)
			          or case x.observation->>8
			            when 'sent' then h.observed_status<>'sent'
			            when 'temporary_failure' then h.observed_status<>'not_sent'
			            when 'permanent_failure' then h.observed_status<>'not_sent'
			            when 'cancelled' then h.observed_status<>'not_sent'
			            when 'unknown_outcome' then h.observed_status<>'possible_external'
			            else true end
			        when 'not_started' then
			          jsonb_array_length(x.observation)<>24 or h.attempt_no<>1 or h.observed_status<>'not_sent'
			          or row(x.observation->0,x.observation->1,x.observation->2,x.observation->3,x.observation->4,x.observation->9,x.observation->10,x.observation->11,x.observation->12,x.observation->13,x.observation->14,x.observation->15,x.observation->18)
			            is distinct from row(to_jsonb('houfeng.external-delivery.not-started.v1'::text),to_jsonb(h.project_id),to_jsonb(h.record_id),to_jsonb(h.delivery_id),to_jsonb(h.notification_id),to_jsonb(h.record_fence_epoch),to_jsonb('pending'::text),to_jsonb(0),to_jsonb(h.legacy_outbox_row_id),to_jsonb('record_notification_delivery'::text),to_jsonb('delivery'::text),to_jsonb(h.delivery_id),to_jsonb(h.record_fence_epoch))
			          or x.observation->8 is distinct from x.observation->17
			        else true end))
			  union all
			  select 1 from terminal t join public.record_notification_delivery_starts s on s.project_id=t.project_id and s.record_id=t.record_id
			  where not exists(select 1 from public.record_notification_delivery_handoffs h where h.operation_id=t.operation_id
			    and h.delivery_id=s.delivery_id and h.attempt_no=s.attempt_no and h.attempt_id=s.attempt_id
			    and h.project_id=s.project_id and h.record_id=s.record_id and h.notification_id=s.notification_id
			    and h.record_fence_epoch=s.record_fence_epoch and h.start_correlation_digest=s.correlation_digest)
			  union all
			  select 1 from terminal t join public.record_notification_delivery_completions c on c.project_id=t.project_id and c.record_id=t.record_id
			  where c.attempt_id is null and not exists(select 1 from public.record_notification_delivery_handoffs h
			    where h.operation_id=t.operation_id and h.delivery_id=c.delivery_id and h.attempt_no=c.attempt_no and h.attempt_id is null
			      and h.project_id=c.project_id and h.record_id=c.record_id and h.notification_id=c.notification_id and h.record_fence_epoch=c.record_fence_epoch)
			  union all
			  select 1 from terminal t join public.record_outbox q on q.project_id=t.project_id and q.record_id=t.record_id and q.subject_kind='delivery'
			  where not exists(select 1 from public.record_notification_delivery_starts s
			    where s.project_id=t.project_id and s.record_id=t.record_id and s.delivery_id=q.subject_id and s.outbox_row_id=q.outbox_row_id
			      and q.event_kind='record_notification_delivery'
			      and s.source_version=q.source_version and s.authorization_epoch=q.authorization_epoch
			      and s.record_fence_epoch=q.record_fence_epoch and s.event_expires_at=q.expires_at)
			    and not exists(select 1 from public.record_notification_delivery_handoffs h
			      cross join lateral (select convert_from(h.legacy_observation,'UTF8')::jsonb as observation) x
			      where h.operation_id=t.operation_id and h.project_id=t.project_id and h.record_id=t.record_id
			        and h.delivery_id=q.subject_id and h.legacy_outbox_row_id=q.outbox_row_id
			        and case h.legacy_observation_kind
			          when 'not_started' then
			            row(x.observation->13,x.observation->14,x.observation->15,x.observation->16,x.observation->17,x.observation->18,x.observation->23)
			              is not distinct from row(to_jsonb(q.event_kind),to_jsonb(q.subject_kind),to_jsonb(q.subject_id),to_jsonb(q.source_version),to_jsonb(q.authorization_epoch),to_jsonb(q.record_fence_epoch),to_jsonb(extract(epoch from q.expires_at)))
			          when 'predecessor' then
			            row(x.observation#>'{11,1}',x.observation#>'{11,2}',x.observation#>'{11,3}',x.observation#>'{11,4}',x.observation#>'{11,5}',x.observation#>'{11,6}',x.observation#>'{11,11}')
			              is not distinct from row(to_jsonb(q.event_kind),to_jsonb(q.subject_kind),to_jsonb(q.subject_id),to_jsonb(q.source_version),to_jsonb(q.authorization_epoch),to_jsonb(q.record_fence_epoch),to_jsonb(extract(epoch from q.expires_at)))
			          else false end)
			)`},
		{"purged collaboration residue", `
			with terminal as (
			  select r.project_id,r.object_id as record_id
			  from public.record_purge_operations o join public.deletion_reservations r on r.reservation_id=o.reservation_id
			  where o.deletion_contract_version=2 and o.operation_state='online_purged' and r.object_kind='record'
			), owned as (
			  select record_id from public.record_action_events union all select record_id from public.record_actions
			  union all select record_id from public.record_comment_mentions union all select record_id from public.record_comment_replies
			  union all select record_id from public.record_comment_revisions union all select record_id from public.record_comment_tombstones
			  union all select record_id from public.record_comments union all select record_id from public.record_followers
			  union all select record_id from public.record_notification_audit_summaries union all select record_id from public.record_notification_deliveries
			  union all select record_id from public.record_notification_delivery_attempts union all select record_id from public.record_notification_recipients
			  union all select record_id from public.record_notifications
			)
			select exists (
			  select 1 from terminal t join owned x on x.record_id=t.record_id
			  union all
			  select 1 from terminal t join public.record_outbox q on q.project_id=t.project_id and q.status in ('pending','processing')
			    and (q.record_id=t.record_id or (q.subject_kind='record' and q.subject_id=t.record_id)
			      or (q.subject_kind='delivery' and exists(select 1 from public.record_notification_delivery_starts s
			        where s.project_id=t.project_id and s.record_id=t.record_id and s.delivery_id=q.subject_id and s.outbox_row_id=q.outbox_row_id)))
			)`},
	}
	for _, check := range checks {
		var invalid bool
		if err := tx.QueryRow(ctx, check.sql).Scan(&invalid); err != nil {
			return fmt.Errorf("restore collaboration: %s check failed (%T)", check.name, err)
		}
		if invalid {
			if check.name == "survivor notification audit" {
				return ErrRestoredNotificationAudit
			}
			return errors.New("restore collaboration: inconsistent " + check.name)
		}
	}
	return nil
}
