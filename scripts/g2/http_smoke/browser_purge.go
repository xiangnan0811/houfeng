package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recorddeletion"
	"houfeng/internal/center/recordplatform"
)

// retainedBrowserState reads B's complete persisted evidence and current body in
// a deterministic order. The issuer separately authenticates canonical data and
// verifies the dependency index, rather than relying on row counts alone.
func retainedBrowserState(ctx context.Context, pool *pgxpool.Pool, record, retained string) (string, error) {
	var state string
	var snapshots, payloads, lineage, references, dependencies, completions, affected, retainedAffected int
	var validHead bool
	err := pool.QueryRow(ctx, `select
		(select count(*) from public.evidence_snapshots where record_id=$2 and kind='comparison.result'),
		(select count(*) from public.evidence_snapshots s join public.evidence_payloads p on p.payload_digest=s.payload_digest where s.record_id=$2 and s.kind='comparison.result'),
		(select count(*) from public.evidence_copy_lineage l join public.evidence_snapshots s on s.snapshot_id=l.snapshot_id where s.record_id=$2),
		(select count(*) from public.record_revision_evidence where record_id=$2),
		(select count(*) from public.comparison_result_dependencies d join public.evidence_snapshots s on s.snapshot_id=d.result_snapshot_id where s.record_id=$2),
		(select count(*) from public.comparison_result_dependency_index_completions c join public.evidence_snapshots s on s.snapshot_id=c.result_snapshot_id and c.payload_digest=s.payload_digest where s.record_id=$2),
		(select count(distinct s.snapshot_id) from public.evidence_snapshots s join public.records owner on owner.record_id=s.record_id join public.comparison_result_dependencies d on d.result_snapshot_id=s.snapshot_id and d.project_id=owner.project_id where owner.project_id='default' and owner.record_id<>$1 and s.kind='comparison.result' and d.source_record_id=$1),
		(select count(distinct s.snapshot_id) from public.evidence_snapshots s join public.comparison_result_dependencies d on d.result_snapshot_id=s.snapshot_id where s.record_id=$2 and s.kind='comparison.result' and d.project_id='default' and d.source_record_id=$1),
		exists(select 1 from public.records r join public.record_revisions v on v.revision_id=r.current_revision_id and v.record_id=r.record_id where r.project_id='default' and r.record_id=$2 and v.body_markdown<>'' and octet_length(v.canonical_hash)=32),
		jsonb_build_object(
		 'snapshots',(select jsonb_agg(jsonb_build_array(to_jsonb(s),to_jsonb(p)) order by s.snapshot_id collate "C") from public.evidence_snapshots s join public.evidence_payloads p on p.payload_digest=s.payload_digest where s.record_id=$2),
		 'lineage',(select jsonb_agg(to_jsonb(l) order by l.snapshot_id collate "C") from public.evidence_copy_lineage l join public.evidence_snapshots s on s.snapshot_id=l.snapshot_id where s.record_id=$2),
		 'references',(select jsonb_agg(to_jsonb(r) order by r.revision_id collate "C",r.snapshot_id collate "C") from public.record_revision_evidence r where r.record_id=$2),
		 'dependencies',(select jsonb_agg(to_jsonb(d) order by d.result_snapshot_id collate "C",d.source_record_id collate "C",d.source_revision_id collate "C",d.source_snapshot_id collate "C") from public.comparison_result_dependencies d join public.evidence_snapshots s on s.snapshot_id=d.result_snapshot_id where s.record_id=$2),
		 'completions',(select jsonb_agg(to_jsonb(c) order by c.result_snapshot_id collate "C") from public.comparison_result_dependency_index_completions c join public.evidence_snapshots s on s.snapshot_id=c.result_snapshot_id where s.record_id=$2),
		 'head',(select jsonb_build_array(r.current_revision_id,v.body_markdown,encode(v.canonical_hash,'hex')) from public.records r join public.record_revisions v on v.revision_id=r.current_revision_id and v.record_id=r.record_id where r.project_id='default' and r.record_id=$2)
		)::text`, record, retained).Scan(&snapshots, &payloads, &lineage, &references, &dependencies, &completions, &affected, &retainedAffected, &validHead, &state)
	if err != nil {
		return "", err
	}
	if snapshots != 2 || payloads != 2 || lineage < 1 || references < 2 || dependencies < 2 || completions != 2 || affected != 2 || retainedAffected != 2 || !validHead {
		return "", errors.New("retained comparison evidence is incomplete or has an unexpected affected set")
	}
	return state, nil
}

func executeBrowser(ctx context.Context, req request, d *dependencies) (map[string]any, error) {
	actor, err := recordauth.NormalizeActorScope(recordauth.ActorScope{UserID: req.ActorID, Role: recordauth.RoleProjectAdmin, ProjectID: recordauth.ProjectIDDefault})
	if err != nil {
		return nil, err
	}
	object := recordplatform.ObjectRef{ProjectID: "default", ObjectKind: "record", ObjectID: req.RecordID}
	if err := object.Validate(); err != nil {
		return nil, err
	}
	if req.RetainedID != "" {
		other := recordplatform.ObjectRef{ProjectID: "default", ObjectKind: "record", ObjectID: req.RetainedID}
		if other.Validate() != nil || req.RetainedID == req.RecordID {
			return nil, errors.New("invalid retained record identity")
		}
	}
	var active bool
	var targets, attachments int
	var owned []string
	if err := d.runtime.QueryRow(ctx, `select r.lifecycle='active',
		(select count(*) from public.browser_record_cleanup_targets t where t.project_id='default' and t.record_id=r.record_id and t.user_id=$2),
		(select count(*) from public.record_attachments a where a.record_id=r.record_id or a.draft_id in (select draft_id from public.record_drafts where record_id=r.record_id)),
		coalesce((select array_agg(s.snapshot_id order by s.snapshot_id collate "C") from public.evidence_snapshots s where s.record_id=r.record_id and s.kind='comparison.result'),'{}'::text[])
		from public.records r where r.project_id='default' and r.record_id=$1`, req.RecordID, actor.UserID).Scan(&active, &targets, &attachments, &owned); err != nil || !active || targets == 0 || attachments != 0 {
		return nil, errors.New("browser target must be active, registered, and attachment-free")
	}
	if req.RetainedID != "" && len(owned) == 0 {
		return nil, errors.New("comparison source has no owned result")
	}
	if req.RetainedID == "" && len(owned) != 0 {
		return nil, errors.New("ordinary browser target owns comparison evidence")
	}
	if err := d.evidence.VerifyComparisonDependencyIndex(ctx); err != nil {
		return nil, fmt.Errorf("comparison index before purge: %w", err)
	}
	var retainedBefore string
	if req.RetainedID != "" {
		retainedBefore, err = retainedBrowserState(ctx, d.runtime, req.RecordID, req.RetainedID)
		if err != nil {
			return nil, err
		}
	}
	issued, err := d.issuer.Preview(ctx, recorddeletion.PreviewRequest{Actor: actor, RecordID: req.RecordID})
	if err != nil {
		return nil, err
	}
	if issued.Summary.Validate() != nil || issued.Summary.BackupInventory.Availability != recorddeletion.BackupInventoryUnavailable {
		return nil, errors.New("invalid browser preview")
	}
	var offline, comparison int
	for _, copy := range issued.Summary.SurvivingCopies {
		switch {
		case copy.Scope == recorddeletion.AdapterNameRecordMarkdownClient && copy.Kind == recorddeletion.SurvivingCopyKindOfflineBrowserBuffer:
			offline++
			if copy.CountStatus != recorddeletion.SurvivingCopyCountUnknown || copy.CopyCount != nil {
				return nil, errors.New("offline buffer disclosure is not unknown/null")
			}
		case copy.Scope == recorddeletion.AdapterNameRecordComparison && copy.Kind == recorddeletion.SurvivingCopyKindOtherRecord:
			comparison++
			if req.RetainedID == "" || copy.CountStatus != recorddeletion.SurvivingCopyCountKnown || copy.CopyCount == nil || *copy.CopyCount != 2 {
				return nil, errors.New("unexpected comparison retained copy count")
			}
		}
	}
	if offline != 1 || (req.RetainedID != "" && comparison != 1) || (req.RetainedID == "" && comparison != 0) {
		return nil, errors.New("browser preview disclosure missing")
	}
	disclosure, err := json.Marshal(issued.Summary)
	if err != nil || strings.Contains(string(disclosure), req.RecordID) || (req.RetainedID != "" && strings.Contains(string(disclosure), req.RetainedID)) || strings.Contains(string(disclosure), actor.UserID) {
		return nil, errors.New("preview disclosed an identity")
	}
	token, err := recordplatform.ParseDeletionRequestTokenTransportV1(issued.Token.Transport())
	if err != nil {
		return nil, err
	}
	executeRequest := recorddeletion.ExecuteRequest{Actor: actor, RecordID: req.RecordID, ReservationID: issued.ReservationID, Token: token, ReasonCode: recorddeletion.DeletionReasonUserConfirmed}
	op, err := d.issuer.Execute(ctx, executeRequest)
	if err != nil || op.Validate() != nil || op.ContractVersion != recorddeletion.DeletionContractV2 || op.State != recorddeletion.DeletionStateOnlinePurging || op.Object.ObjectID != req.RecordID || op.ReservationID != issued.ReservationID {
		return nil, fmt.Errorf("browser issuance failed: %v", err)
	}
	var eventCount, gates int
	if err := d.runtime.QueryRow(ctx, `select (select count(*) from public.browser_record_cleanup_events where project_id='default' and record_id=$1 and operation_id=$2 and cleanup_epoch=$3 and scopes=array['markdown_draft_buffer','markdown_workspace','comparison_workbench','comparison_save_attempt']::text[]), (select count(*) from public.record_deletion_gates where project_id='default' and record_id=$1 and operation_id=$2)`, req.RecordID, op.OperationID, int64(op.FenceEpoch)).Scan(&eventCount, &gates); err != nil || eventCount != 1 || gates != 1 {
		return nil, errors.New("browser operation fence or exact cleanup event missing")
	}
	if _, err := d.runtime.Exec(ctx, `select pg_sleep(greatest(0,extract(epoch from expires_at-clock_timestamp())+0.01)) from public.deletion_fence_leases where project_id='default' and object_kind='record' and object_id=$1`, req.RecordID); err != nil {
		return nil, err
	}
	if err := d.workerService.RunOnce(ctx); err != nil {
		return nil, err
	}
	expected := []string{"record_portability", "record_collaboration", "record_comparison", "record_activity_projection", "record_search", "record_markdown_client", "record_evidence", "record_attachments", "record_core"}
	if !equalStrings(d.order, expected) {
		return nil, errors.New("browser purge order mismatch")
	}
	if err := verifyReceipts(ctx, d.runtime, op.OperationID, req.RecordID); err != nil {
		return nil, err
	}
	checkEffects := func() error {
		var indexesGone bool
		if err := d.runtime.QueryRow(ctx, `select not exists(select 1 from public.evidence_snapshots where record_id=$1) and not exists(select 1 from public.comparison_result_dependencies where result_snapshot_id=any($2::text[])) and not exists(select 1 from public.comparison_result_dependency_index_completions where result_snapshot_id=any($2::text[]))`, req.RecordID, owned).Scan(&indexesGone); err != nil || !indexesGone {
			return errors.New("source evidence or comparison indexes remain")
		}
		if err := d.evidence.VerifyComparisonDependencyIndex(ctx); err != nil {
			return fmt.Errorf("comparison index after purge: %w", err)
		}
		if req.RetainedID != "" {
			after, err := retainedBrowserState(ctx, d.runtime, req.RecordID, req.RetainedID)
			if err != nil || after != retainedBefore {
				return errors.New("retained comparison evidence or revision changed")
			}
		}
		return nil
	}
	if err := checkEffects(); err != nil {
		return nil, err
	}
	quota, generation, receipt, effects, err := snapshot(ctx, d.runtime, op.OperationID)
	if err != nil || !digestRE.MatchString(receipt) {
		return nil, errors.New("browser terminal receipt missing")
	}
	replayed, err := d.issuer.Execute(ctx, executeRequest)
	if err != nil || replayed.OperationID != op.OperationID || replayed.State != recorddeletion.DeletionStateOnlinePurged || hex.EncodeToString(replayed.ReceiptDigest[:]) != receipt {
		return nil, errors.New("browser terminal execute replay failed")
	}
	d.order = nil
	if err := d.workerService.RunOnce(ctx); err != nil || len(d.order) != 0 {
		return nil, errors.New("browser terminal worker replay failed")
	}
	quotaAfter, generationAfter, receiptAfter, effectsAfter, err := snapshot(ctx, d.runtime, op.OperationID)
	if err != nil || quotaAfter != quota || generationAfter != generation || receiptAfter != receipt || effectsAfter != effects {
		return nil, errors.New("browser terminal replay changed persisted effects")
	}
	if err := checkEffects(); err != nil {
		return nil, err
	}
	digest := sha256.Sum256([]byte(retainedBefore))
	return map[string]any{"status": "PASS", "phase": "browser", "operation_id": op.OperationID, "receipt": receipt, "purge_order": expected, "cleanup_events": eventCount, "registered_targets": targets, "retained_comparison_count": comparison * 2, "retained_state_sha256": hex.EncodeToString(digest[:]), "offline_browser_count": nil, "terminal_replay": true}, nil
}
