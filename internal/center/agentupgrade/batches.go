package agentupgrade

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"houfeng/internal/center/ids"
	au "houfeng/internal/contracts/agentupgrade"
)

func addAudit(ctx context.Context, q queryer, batchID, instanceID, actor, action, reason string, at time.Time) error {
	details, err := json.Marshal(map[string]string{"reason": reason})
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `insert into agent_upgrade_audit(batch_id,instance_id,target_id,attempt_id,actor,action,details,created_at) values($1,$2,coalesce((select target_id from agent_upgrade_targets where batch_id=$1 and instance_id=$2),''),coalesce((select attempt_id from agent_upgrade_targets where batch_id=$1 and instance_id=$2),''),$3,$4,$5,$6)`, batchID, instanceID, actor, action, details, at)
	return err
}

func readBatch(ctx context.Context, q queryer, id string) (Batch, error) {
	var b Batch
	var releaseJSON []byte
	err := q.QueryRow(ctx, `select batch_id,release,state,revision,wave,wave_size,created_at,rollback_source_id from agent_upgrade_batches where batch_id=$1`, id).Scan(&b.ID, &releaseJSON, &b.State, &b.Revision, &b.Wave, &b.WaveSize, &b.CreatedAt, &b.RollbackSourceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Batch{}, ErrNotFound
	}
	if err != nil {
		return Batch{}, err
	}
	var release au.Release
	if err = json.Unmarshal(releaseJSON, &release); err != nil {
		return Batch{}, err
	}
	b.Version = release.Version
	b.Targets = []Target{}
	b.Audit = []Audit{}
	rows, err := q.Query(ctx, `select t.snapshot,t.state,t.reason,t.attempt_id,t.live_sequence,t.batch_sequence,t.confirmed_at,coalesce(a.state='issued' and a.permit_expires_at<=clock_timestamp(),false) from agent_upgrade_targets t left join agent_upgrade_attempts a on a.attempt_id=t.attempt_id where t.batch_id=$1 order by t.wave,t.instance_id`, id)
	if err != nil {
		return Batch{}, err
	}
	for rows.Next() {
		var snapshotJSON []byte
		var t Target
		var snapshot targetSnapshot
		var expired bool
		if err = rows.Scan(&snapshotJSON, &t.State, &t.Reason, &t.AttemptID, &t.LiveSequence, &t.BatchSequence, &t.ConfirmedAt, &expired); err != nil {
			rows.Close()
			return Batch{}, err
		}
		if expired {
			t.State = "uncertain"
			t.Reason = "permit_expired"
		}
		if err = json.Unmarshal(snapshotJSON, &snapshot); err != nil {
			rows.Close()
			return Batch{}, err
		}
		snapshot.Target.State = t.State
		snapshot.Target.Reason = t.Reason
		snapshot.Target.AttemptID = t.AttemptID
		snapshot.Target.LiveSequence = t.LiveSequence
		snapshot.Target.BatchSequence = t.BatchSequence
		snapshot.Target.ConfirmedAt = t.ConfirmedAt
		b.Targets = append(b.Targets, snapshot.Target)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return Batch{}, err
	}
	rows, err = q.Query(ctx, `select a.created_at,a.actor,a.action,a.instance_id,a.target_id,a.attempt_id,a.details,coalesce(t.host_public_key,''),coalesce(t.snapshot->>'session_id','') from agent_upgrade_audit a left join agent_upgrade_targets t on t.target_id=a.target_id and t.batch_id=a.batch_id and t.instance_id=a.instance_id where a.batch_id=$1 order by a.id`, id)
	if err != nil {
		return Batch{}, err
	}
	for rows.Next() {
		var a Audit
		var details []byte
		var hostKey, session string
		if err = rows.Scan(&a.At, &a.Actor, &a.Action, &a.InstanceID, &a.TargetID, &a.AttemptID, &details, &hostKey, &session); err != nil {
			rows.Close()
			return Batch{}, err
		}
		var d struct {
			Reason string `json:"reason"`
		}
		if err = json.Unmarshal(details, &d); err != nil {
			rows.Close()
			return Batch{}, err
		}
		a.Reason = d.Reason
		if a.Action == "source_observed" {
			a.Reason = verifiedSourceAudit(details, hostKey, session, a.AttemptID)
		}
		b.Audit = append(b.Audit, a)
	}
	err = rows.Err()
	rows.Close()
	return b, err
}

func verifiedSourceAudit(details []byte, hostKey, session, attempt string) string {
	var observed struct {
		Report   au.SignedHostReport `json:"report"`
		Session  string              `json:"session"`
		Producer string              `json:"producer"`
		Sequence int64               `json:"sequence"`
	}
	key, err := base64.RawURLEncoding.DecodeString(hostKey)
	if err != nil || len(key) != ed25519.PublicKeySize || session == "" || attempt == "" || json.Unmarshal(details, &observed) != nil || observed.Session != session || observed.Producer == "" || observed.Sequence <= 0 || observed.Report.Body.PublicKey != hostKey || observed.Report.Body.AttemptID != attempt || observed.Report.Body.State != "ready" || observed.Report.Body.Challenge != au.LiveChallenge(session, observed.Producer, observed.Sequence) || !au.VerifyHostReport(ed25519.PublicKey(key), observed.Report) {
		return ""
	}
	switch observed.Report.Body.Reason {
	case "source:direct", "source:center", "source:proxy", "source:local":
		return observed.Report.Body.Reason
	default:
		return ""
	}
}

func (s *Service) Get(ctx context.Context, id string) (Batch, error) {
	if !s.enabled() {
		return Batch{}, ErrUnavailable
	}
	return s.readHydrated(ctx, s.db, id)
}
func (s *Service) List(ctx context.Context, instanceID string) ([]Batch, error) {
	if !s.enabled() {
		return nil, ErrUnavailable
	}
	rows, err := s.db.Query(ctx, `with selected as (select b.batch_id,b.release,b.state,b.revision,b.wave,b.wave_size,b.created_at,b.rollback_source_id from agent_upgrade_batches b where ($1='' or exists(select 1 from agent_upgrade_targets t where t.batch_id=b.batch_id and t.instance_id=$1)) order by b.created_at desc,b.batch_id desc limit 200) select b.batch_id,b.release,b.state,b.revision,b.wave,b.wave_size,b.created_at,b.rollback_source_id,coalesce((select jsonb_agg((t.snapshot->'target') || jsonb_build_object('state',case when a.state='issued' and a.permit_expires_at<=clock_timestamp() then 'uncertain' else t.state end,'reason',case when a.state='issued' and a.permit_expires_at<=clock_timestamp() then 'permit_expired' else t.reason end,'attempt_id',t.attempt_id,'live_sequence',t.live_sequence,'batch_sequence',t.batch_sequence,'confirmed_at',t.confirmed_at) order by t.wave,t.instance_id) from agent_upgrade_targets t left join agent_upgrade_attempts a on a.attempt_id=t.attempt_id where t.batch_id=b.batch_id),'[]'::jsonb) from selected b order by b.created_at desc,b.batch_id desc`, instanceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Batch, 0)
	for rows.Next() {
		var b Batch
		var releaseJSON, targetsJSON []byte
		if err = rows.Scan(&b.ID, &releaseJSON, &b.State, &b.Revision, &b.Wave, &b.WaveSize, &b.CreatedAt, &b.RollbackSourceID, &targetsJSON); err != nil {
			return nil, err
		}
		var release au.Release
		if err = json.Unmarshal(releaseJSON, &release); err != nil {
			return nil, err
		}
		b.Version = release.Version
		if err = json.Unmarshal(targetsJSON, &b.Targets); err != nil {
			return nil, err
		}
		b.Audit = []Audit{}
		out = append(out, b)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if err = s.hydrateReadModel(ctx, s.db, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Service) Act(ctx context.Context, id string, input Action, key, actor string) (Batch, error) {
	if !s.enabled() {
		return Batch{}, ErrUnavailable
	}
	if id == "" || actor == "" || strings.TrimSpace(key) != key || key == "" || len(key) > 200 || input.Revision < 1 || len(input.Reason) > 2000 {
		return Batch{}, ErrInvalid
	}
	if (input.Action == "cancel" || input.Action == "rollback") && strings.TrimSpace(input.Reason) == "" {
		return Batch{}, ErrInvalid
	}
	requestDigest, err := hashJSON(input)
	if err != nil {
		return Batch{}, err
	}
	// Replay previously accepted operations before checking current authority.
	if input.Action == "rollback" || input.Action == "retry" {
		var oldDigest string
		var oldResult []byte
		e := s.db.QueryRow(ctx, `select request_digest,result from agent_upgrade_action_receipts where batch_id=$1 and idempotency_key=$2`, id, key).Scan(&oldDigest, &oldResult)
		if e == nil {
			if oldDigest != requestDigest {
				return Batch{}, ErrConflict
			}
			var b Batch
			if e = json.Unmarshal(oldResult, &b); e != nil {
				return Batch{}, e
			}
			return s.Get(ctx, b.ID)
		}
		if !errors.Is(e, pgx.ErrNoRows) {
			return Batch{}, e
		}
	}
	var rollback *au.Release
	if input.Action == "rollback" {
		var raw []byte
		err = s.db.QueryRow(ctx, `select snapshot from agent_upgrade_targets where batch_id=$1 and instance_id=$2`, id, input.InstanceID).Scan(&raw)
		if errors.Is(err, pgx.ErrNoRows) {
			return Batch{}, ErrNotFound
		}
		if err != nil {
			return Batch{}, err
		}
		var snapshot targetSnapshot
		if err = json.Unmarshal(raw, &snapshot); err != nil {
			return Batch{}, err
		}
		r, e := s.Release(ctx, snapshot.Target.RollbackVersion)
		if e != nil {
			return Batch{}, e
		}
		if asset, ok := r.Assets[snapshot.Target.Arch]; !ok || asset.SHA256 != snapshot.SourceDigest {
			return Batch{}, ErrConflict
		}
		rollback = &r
	}
	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Batch{}, err
	}
	defer tx.Rollback(ctx)
	var rollbackHostKey, rollbackSessionID, rollbackReportSession, rollbackProducer string
	var rollbackReport []byte
	var rollbackReportAt *time.Time
	var rollbackSequence int64
	if input.Action == "rollback" || input.Action == "retry" {
		if input.InstanceID == "" {
			return Batch{}, ErrInvalid
		}
		if err = graphLock(ctx, tx); err != nil {
			return Batch{}, err
		}
		if input.Action == "rollback" {
			if err = sourcePolicyLock(ctx, tx); err != nil {
				return Batch{}, err
			}
		}
		var locked string
		if err = tx.QueryRow(ctx, `select mi.monitoring_instance_id from monitoring_instances mi join vps_assets v on v.vps_id=mi.vps_id where mi.monitoring_instance_id=$1 and mi.lifecycle_status='已接入' and mi.binding_status='已绑定' and mi.monitoring_status<>'暂停' and v.lifecycle_status='active' for no key update of mi`, input.InstanceID).Scan(&locked); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return Batch{}, ErrConflict
			}
			return Batch{}, err
		}
		if err = tx.QueryRow(ctx, `select session_id from monitoring_agent_sessions where monitoring_instance_id=$1 and capability='full' and ended_at is null for no key update`, input.InstanceID).Scan(&rollbackSessionID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return Batch{}, ErrConflict
			}
			return Batch{}, err
		}
		if err = tx.QueryRow(ctx, `select public_key,last_report,last_report_at,last_session_id,last_producer_id,last_live_sequence from agent_upgrade_hosts where instance_id=$1 for update`, input.InstanceID).Scan(&rollbackHostKey, &rollbackReport, &rollbackReportAt, &rollbackReportSession, &rollbackProducer, &rollbackSequence); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return Batch{}, ErrConflict
			}
			return Batch{}, err
		}
	}
	var state string
	var revision int64
	var wave int
	var originalReleaseJSON []byte
	err = tx.QueryRow(ctx, `select state,revision,wave,release from agent_upgrade_batches where batch_id=$1 for update`, id).Scan(&state, &revision, &wave, &originalReleaseJSON)
	if errors.Is(err, pgx.ErrNoRows) {
		return Batch{}, ErrNotFound
	}
	if err != nil {
		return Batch{}, err
	}
	var oldDigest string
	var oldResult []byte
	err = tx.QueryRow(ctx, `select request_digest,result from agent_upgrade_action_receipts where batch_id=$1 and idempotency_key=$2`, id, key).Scan(&oldDigest, &oldResult)
	if err == nil {
		if oldDigest != requestDigest {
			return Batch{}, ErrConflict
		}
		var b Batch
		if err = json.Unmarshal(oldResult, &b); err != nil {
			return Batch{}, err
		}
		b, err = s.readHydrated(ctx, tx, b.ID)
		if err != nil {
			return Batch{}, err
		}
		if err = tx.Commit(ctx); err != nil {
			return Batch{}, err
		}
		return b, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Batch{}, err
	}
	if revision != input.Revision {
		return Batch{}, ErrConflict
	}
	now := s.now()
	resultID := id
	var retryTargetID, retryAttemptID string
	switch input.Action {
	case "pause":
		if state != "running" {
			return Batch{}, ErrConflict
		}
		state = "paused"
	case "resume":
		if state != "paused" {
			return Batch{}, ErrConflict
		}
		var blocked bool
		if err = tx.QueryRow(ctx, `select exists(select 1 from agent_upgrade_targets where batch_id=$1 and (state in ('issued','installed','uncertain') or (state='failed' and not exception_authorized)))`, id).Scan(&blocked); err != nil {
			return Batch{}, err
		}
		if blocked {
			return Batch{}, ErrConflict
		}
		state = "running"
	case "cancel":
		if state != "running" && state != "paused" && state != "failed" {
			return Batch{}, ErrConflict
		}
		state = "cancelled"
		if _, err = tx.Exec(ctx, `update agent_upgrade_attempts set state='cancelled',completed_at=$2,outcome='cancelled',evidence=jsonb_build_object('reason','cancelled_before_permit'),updated_at=$2 where target_id in (select target_id from agent_upgrade_targets where batch_id=$1) and state='offered'`, id, now); err != nil {
			return Batch{}, err
		}
		if _, err = tx.Exec(ctx, `insert into agent_upgrade_audit(batch_id,target_id,attempt_id,instance_id,actor,action,details,created_at) select $1,t.target_id,a.attempt_id,t.instance_id,$3,'attempt_cancelled',jsonb_build_object('reason','cancelled_before_permit'),$2 from agent_upgrade_targets t join agent_upgrade_attempts a on a.attempt_id=t.attempt_id where t.batch_id=$1 and a.state='cancelled' and a.completed_at=$2`, id, now, actor); err != nil {
			return Batch{}, err
		}
		if _, err = tx.Exec(ctx, `update agent_upgrade_targets set state='cancelled',updated_at=$2 where batch_id=$1 and state in ('pending','authorized')`, id, now); err != nil {
			return Batch{}, err
		}
	case "release_wave":
		if state != "running" && state != "paused" && state != "failed" {
			return Batch{}, ErrConflict
		}
		var blocked, pending, exceptions bool
		if err = tx.QueryRow(ctx, `select exists(select 1 from agent_upgrade_targets where batch_id=$1 and wave<=$2 and state<>'succeeded' and not (wave>1 and state='failed' and (exception_authorized or reason in ('not_started','rolled_back')))),exists(select 1 from agent_upgrade_targets where batch_id=$1 and wave=$2+1 and state='pending'),exists(select 1 from agent_upgrade_targets where batch_id=$1 and wave>1 and wave<=$2 and state='failed' and not exception_authorized and reason in ('not_started','rolled_back'))`, id, wave).Scan(&blocked, &pending, &exceptions); err != nil {
			return Batch{}, err
		}
		if blocked || !pending || (exceptions && strings.TrimSpace(input.Reason) == "") || (state != "running" && !exceptions) {
			return Batch{}, ErrConflict
		}
		if exceptions {
			if _, err = tx.Exec(ctx, `update agent_upgrade_targets set exception_authorized=true,updated_at=$3 where batch_id=$1 and wave>1 and wave<=$2 and state='failed' and reason in ('not_started','rolled_back')`, id, wave, now); err != nil {
				return Batch{}, err
			}
		}
		wave++
		state = "running"
		if _, err = tx.Exec(ctx, `update agent_upgrade_targets set state='authorized',updated_at=$3 where batch_id=$1 and wave=$2 and state='pending'`, id, wave, now); err != nil {
			return Batch{}, err
		}
	case "retry":
		if state != "failed" && state != "paused" {
			return Batch{}, ErrConflict
		}
		if input.InstanceID == "" {
			return Batch{}, ErrInvalid
		}
		var retrySnapshotJSON []byte
		if err = tx.QueryRow(ctx, `select target_id,attempt_id,snapshot from agent_upgrade_targets where batch_id=$1 and instance_id=$2 for update`, id, input.InstanceID).Scan(&retryTargetID, &retryAttemptID, &retrySnapshotJSON); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return Batch{}, ErrConflict
			}
			return Batch{}, err
		}
		var retrySnapshot targetSnapshot
		if err = json.Unmarshal(retrySnapshotJSON, &retrySnapshot); err != nil {
			return Batch{}, err
		}
		if retrySnapshot.SessionID != rollbackSessionID || retrySnapshot.HostPublicKey != rollbackHostKey {
			return Batch{}, ErrConflict
		}
		ct, e := tx.Exec(ctx, `update agent_upgrade_targets set state='authorized',reason='',attempt_id='',live_sequence=0,batch_sequence=0,batch_digest='',confirmed_at=null,exception_authorized=false,updated_at=$3 where batch_id=$1 and instance_id=$2 and state='failed' and reason in ('not_started','rejected','rolled_back') and exists(select 1 from agent_upgrade_attempts a where a.attempt_id=agent_upgrade_targets.attempt_id and a.state='failed' and a.completed_at is not null and a.evidence is not null)`, id, input.InstanceID, now)
		if e != nil {
			return Batch{}, mapConflict(e)
		}
		if ct.RowsAffected() != 1 {
			return Batch{}, ErrConflict
		}
		state = "paused"
	case "rollback":
		if rollback == nil || input.InstanceID == "" || (state != "succeeded" && state != "completed_with_exceptions" && state != "cancelled") {
			return Batch{}, ErrConflict
		}
		var raw []byte
		var targetState string
		if err = tx.QueryRow(ctx, `select snapshot,state from agent_upgrade_targets where batch_id=$1 and instance_id=$2 for update`, id, input.InstanceID).Scan(&raw, &targetState); err != nil {
			return Batch{}, err
		}
		if targetState != "succeeded" {
			return Batch{}, ErrConflict
		}
		var snapshot targetSnapshot
		if err = json.Unmarshal(raw, &snapshot); err != nil {
			return Batch{}, err
		}
		asset, ok := rollback.Assets[snapshot.Target.Arch]
		if !ok || asset.SHA256 != snapshot.SourceDigest || snapshot.HostPublicKey != rollbackHostKey {
			return Batch{}, ErrConflict
		}
		var original au.Release
		if err = json.Unmarshal(originalReleaseJSON, &original); err != nil {
			return Batch{}, err
		}
		var proof au.SignedHostReport
		hostKey, keyErr := base64.RawURLEncoding.DecodeString(rollbackHostKey)
		if len(rollbackReport) == 0 || json.Unmarshal(rollbackReport, &proof) != nil || keyErr != nil || len(hostKey) != ed25519.PublicKeySize || !au.VerifyHostReport(ed25519.PublicKey(hostKey), proof) || rollbackReportAt == nil || now.Sub(*rollbackReportAt) > 5*time.Minute || rollbackSessionID != rollbackReportSession || rollbackProducer == "" || rollbackSequence <= 0 || proof.Body.Challenge != au.LiveChallenge(rollbackSessionID, rollbackProducer, rollbackSequence) || proof.Body.PublicKey != rollbackHostKey || proof.Body.Version != original.Version || proof.Body.Digest != snapshot.Target.TargetDigest || proof.Body.PreviousVersion != snapshot.Target.RollbackVersion || proof.Body.PreviousDigest != snapshot.SourceDigest || (proof.Body.State != "idle" && proof.Body.State != "committed" && proof.Body.State != "rolled_back" && proof.Body.State != "not_started") {
			return Batch{}, ErrConflict
		}
		newID, e := ids.New("upb")
		if e != nil {
			return Batch{}, e
		}
		newTargetID, e := ids.New("upt")
		if e != nil {
			return Batch{}, e
		}
		events, e := sourceEvents(ctx, tx, []string{input.InstanceID})
		if e != nil {
			return Batch{}, e
		}
		snapshot.ReleaseSource = effectiveSource(events, input.InstanceID)
		if snapshot.ReleaseSource != nil && snapshot.ReleaseSource.Mode != "direct" && proof.Body.UpdaterRevision < au.SourceUpdaterRevision {
			return Batch{}, ErrConflict
		}
		snapshot.IsRollback = true
		snapshot.SessionID = rollbackSessionID
		snapshot.SourceDigest = snapshot.Target.TargetDigest
		snapshot.Target.CurrentVersion = original.Version
		snapshot.Target.RollbackVersion = original.Version
		snapshot.Target.TargetDigest = asset.SHA256
		snapshot.Target.Wave = 1
		raw, err = json.Marshal(snapshot)
		if err != nil {
			return Batch{}, err
		}
		releaseJSON, e := json.Marshal(rollback)
		if e != nil {
			return Batch{}, e
		}
		_, err = tx.Exec(ctx, `insert into agent_upgrade_batches(batch_id,idempotency_key,request_digest,preview_digest,release,state,created_by,created_at,updated_at,canary_count,wave_size,revision,wave,rollback_source_id) values($1,$2,$3,$3,$4,'running',$5,$6,$6,1,1,1,1,$7)`, newID, "rollback:"+id+":"+key, requestDigest, releaseJSON, actor, now, id)
		if err != nil {
			return Batch{}, mapConflict(err)
		}
		_, err = tx.Exec(ctx, `insert into agent_upgrade_targets(target_id,batch_id,instance_id,vps_id,host_public_key,wave,state,created_at,updated_at,snapshot) values($1,$2,$3,$4,$5,1,'authorized',$6,$6,$7)`, newTargetID, newID, input.InstanceID, snapshot.VPSID, snapshot.HostPublicKey, now, raw)
		if err != nil {
			return Batch{}, mapConflict(err)
		}
		if err = addAudit(ctx, tx, newID, input.InstanceID, actor, "rollback_created", id, now); err != nil {
			return Batch{}, err
		}
		resultID = newID
	default:
		return Batch{}, ErrInvalid
	}
	if _, err = tx.Exec(ctx, `update agent_upgrade_batches set state=$2,wave=$3,revision=revision+1,updated_at=$4 where batch_id=$1`, id, state, wave, now); err != nil {
		return Batch{}, err
	}
	if input.Action == "retry" {
		details, e := json.Marshal(map[string]string{"reason": input.Reason})
		if e != nil {
			return Batch{}, e
		}
		if _, err = tx.Exec(ctx, `insert into agent_upgrade_audit(batch_id,target_id,attempt_id,instance_id,actor,action,details,created_at) values($1,$2,$3,$4,$5,'retry',$6,$7)`, id, retryTargetID, retryAttemptID, input.InstanceID, actor, details, now); err != nil {
			return Batch{}, err
		}
	} else if err = addAudit(ctx, tx, id, input.InstanceID, actor, input.Action, input.Reason, now); err != nil {
		return Batch{}, err
	}
	b, err := s.readHydrated(ctx, tx, resultID)
	if err != nil {
		return Batch{}, err
	}
	encoded, err := json.Marshal(b)
	if err != nil {
		return Batch{}, err
	}
	if _, err = tx.Exec(ctx, `insert into agent_upgrade_action_receipts(batch_id,idempotency_key,request_digest,result) values($1,$2,$3,$4)`, id, key, requestDigest, encoded); err != nil {
		return Batch{}, fmt.Errorf("save upgrade action receipt: %w", err)
	}
	if err = tx.Commit(ctx); err != nil {
		return Batch{}, err
	}
	return b, nil
}
func mapConflict(err error) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return ErrConflict
	}
	return err
}
