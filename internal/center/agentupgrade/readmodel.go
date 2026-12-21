package agentupgrade

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"time"

	au "houfeng/internal/contracts/agentupgrade"
)

func (s *Service) readHydrated(ctx context.Context, q queryer, id string) (Batch, error) {
	b, err := readBatch(ctx, q, id)
	if err != nil {
		return Batch{}, err
	}
	rows := []Batch{b}
	if err = s.hydrateReadModel(ctx, q, rows); err != nil {
		return Batch{}, err
	}
	return rows[0], nil
}

// hydrateReadModel loads verified host state and bounded attempt history.
func (s *Service) hydrateReadModel(ctx context.Context, q queryer, batches []Batch) error {
	if len(batches) == 0 {
		return nil
	}
	ids := make([]string, 0, len(batches))
	var instances []string
	byID := make(map[string]*Batch, len(batches))
	for i := range batches {
		ids = append(ids, batches[i].ID)
		byID[batches[i].ID] = &batches[i]
		for j := range batches[i].Targets {
			batches[i].Targets[j].Attempts = []Attempt{}
			instances = append(instances, batches[i].Targets[j].InstanceID)
		}
	}
	events, err := sourceEvents(ctx, q, instances)
	if err != nil {
		return err
	}
	rows, err := q.Query(ctx, `select t.batch_id,t.instance_id,t.exception_authorized,t.host_public_key,t.snapshot->>'source_digest',coalesce(t.snapshot->>'session_id',''),h.last_report,h.last_report_at,coalesce(h.public_key,''),coalesce(h.last_session_id,''),coalesce(h.last_producer_id,''),coalesce(h.last_live_sequence,0),coalesce(s.session_id,''),coalesce(mi.lifecycle_status,''),coalesce(mi.binding_status,''),coalesce(mi.monitoring_status,''),coalesce(v.lifecycle_status,'') from agent_upgrade_targets t left join agent_upgrade_hosts h on h.instance_id=t.instance_id left join monitoring_instances mi on mi.monitoring_instance_id=t.instance_id left join vps_assets v on v.vps_id=mi.vps_id left join monitoring_agent_sessions s on s.monitoring_instance_id=t.instance_id and s.capability='full' and s.ended_at is null where t.batch_id=any($1)`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var batchID, instanceID, key, sourceDigest, frozenSession, hostKey, reportSession, producer, fullSession, lifecycle, binding, monitoring, vpsState string
		var authorized bool
		var reportJSON []byte
		var at *time.Time
		var sequence int64
		if err = rows.Scan(&batchID, &instanceID, &authorized, &key, &sourceDigest, &frozenSession, &reportJSON, &at, &hostKey, &reportSession, &producer, &sequence, &fullSession, &lifecycle, &binding, &monitoring, &vpsState); err != nil {
			return err
		}
		b := byID[batchID]
		if b == nil {
			continue
		}
		for i := range b.Targets {
			t := &b.Targets[i]
			if t.InstanceID != instanceID {
				continue
			}
			t.ExceptionAuthorized = authorized
			t.authorityCurrent = frozenSession != "" && fullSession == frozenSession && key == hostKey && lifecycle == "已接入" && binding == "已绑定" && monitoring != "暂停" && vpsState == "active"
			var signed au.SignedHostReport
			rawKey, e := base64.RawURLEncoding.DecodeString(key)
			valid := len(reportJSON) > 0 && json.Unmarshal(reportJSON, &signed) == nil && e == nil && len(rawKey) == ed25519.PublicKeySize && key == hostKey && signed.Body.PublicKey == key && fullSession != "" && reportSession == fullSession && producer != "" && sequence > 0 && signed.Body.Challenge == au.LiveChallenge(fullSession, producer, sequence) && au.VerifyHostReport(ed25519.PublicKey(rawKey), signed)
			readinessState := signed.Body.State == "idle" || signed.Body.State == "ready" || signed.Body.State == "committed" || signed.Body.State == "rolled_back" || signed.Body.State == "not_started" || signed.Body.State == "rejected"
			if t.State == "issued" || t.State == "installed" || t.State == "uncertain" {
				readinessState = signed.Body.AttemptID == t.AttemptID && t.AttemptID != "" && (signed.Body.State == "committed" || signed.Body.State == "rolled_back" || signed.Body.State == "not_started" || signed.Body.State == "rejected")
			}
			if valid && readinessState && at != nil && s.now().Sub(*at) <= 5*time.Minute {
				t.ObservedVersion = signed.Body.Version
			}
			t.RollbackReady = valid && at != nil && s.now().Sub(*at) <= 5*time.Minute && lifecycle == "已接入" && binding == "已绑定" && monitoring != "暂停" && vpsState == "active" && signed.Body.Version == b.Version && signed.Body.Digest == t.TargetDigest && signed.Body.PreviousVersion == t.RollbackVersion && signed.Body.PreviousDigest == sourceDigest && (signed.Body.State == "idle" || signed.Body.State == "committed" || signed.Body.State == "rolled_back" || signed.Body.State == "not_started")
			policy := effectiveSource(events, instanceID)
			t.rollbackSourceUnsupported = t.RollbackReady && policy != nil && policy.Mode != "direct" && signed.Body.UpdaterRevision < au.SourceUpdaterRevision
			if t.rollbackSourceUnsupported {
				t.RollbackReady = false
			}
			break
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	rows, err = q.Query(ctx, `select batch_id,instance_id,attempt_id,state,outcome,created_at,completed_at,case when evidence is null then null when outcome='cancelled' then jsonb_build_object('reason',evidence->>'reason') else jsonb_strip_nulls(jsonb_build_object('live_sequence',evidence->'live_sequence','batch_sequence',evidence->'batch_sequence','sample_version',evidence->'sample_version','recorded_sample',evidence->'recorded_sample','report_state',evidence->'signed_report'->'body'->'state','report_version',evidence->'signed_report'->'body'->'version','report_digest',evidence->'signed_report'->'body'->'digest')) end,total from (select t.batch_id,t.instance_id,a.attempt_id,a.state,a.outcome,a.created_at,a.completed_at,a.evidence,count(*) over(partition by a.target_id) total,row_number() over(partition by a.target_id order by a.created_at desc,a.attempt_id desc) position from agent_upgrade_attempts a join agent_upgrade_targets t on t.target_id=a.target_id where t.batch_id=any($1)) h where position<=50 order by batch_id,instance_id,created_at desc,attempt_id desc`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var batchID, instanceID string
		var attempt Attempt
		var total int
		var evidence []byte
		if err = rows.Scan(&batchID, &instanceID, &attempt.ID, &attempt.State, &attempt.Outcome, &attempt.CreatedAt, &attempt.CompletedAt, &evidence, &total); err != nil {
			return err
		}
		if len(evidence) > 0 {
			attempt.Evidence = json.RawMessage(evidence)
		}
		if b := byID[batchID]; b != nil {
			for i := range b.Targets {
				if b.Targets[i].InstanceID == instanceID {
					b.Targets[i].Attempts = append(b.Targets[i].Attempts, attempt)
					b.Targets[i].AttemptsTruncated = total > 50
					break
				}
			}
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for i := range batches {
		setActions(&batches[i])
	}
	return nil
}

func setActions(b *Batch) {
	b.AllowedActions = []string{}
	b.ActionRequiresReason = []string{}
	b.ActionReasons = map[string]string{}
	if b.State == "running" {
		b.AllowedActions = append(b.AllowedActions, "pause")
	} else {
		b.ActionReasons["pause"] = "batch_not_running"
	}
	if b.State == "running" || b.State == "paused" || b.State == "failed" {
		b.AllowedActions = append(b.AllowedActions, "cancel")
		b.ActionRequiresReason = append(b.ActionRequiresReason, "cancel")
	} else {
		b.ActionReasons["cancel"] = "batch_terminal"
	}
	var unresolved, unwaived, blocked, canaryFailed, pending, exception bool
	for i := range b.Targets {
		t := &b.Targets[i]
		t.AllowedActions = []string{}
		t.ActionRequiresReason = []string{}
		t.ActionReasons = map[string]string{}
		if t.State == "issued" || t.State == "installed" || t.State == "uncertain" {
			unresolved = true
		}
		if t.State == "failed" && !t.ExceptionAuthorized {
			unwaived = true
		}
		if t.Wave == b.Wave+1 && t.State == "pending" {
			pending = true
		}
		if t.Wave <= b.Wave && t.State != "succeeded" {
			if t.Wave == 1 && t.State == "failed" {
				canaryFailed = true
			}
			allowedFailure := t.Wave > 1 && t.State == "failed" && (t.ExceptionAuthorized || t.Reason == "not_started" || t.Reason == "rolled_back")
			if !allowedFailure {
				blocked = true
			}
			if allowedFailure && !t.ExceptionAuthorized {
				exception = true
			}
		}
		if (b.State == "paused" || b.State == "failed") && t.State == "failed" && t.AttemptID != "" && (t.Reason == "not_started" || t.Reason == "rejected" || t.Reason == "rolled_back") {
			if t.authorityCurrent {
				t.AllowedActions = append(t.AllowedActions, "retry")
			} else {
				t.ActionReasons["retry"] = "target_authority_changed"
			}
		} else {
			t.ActionReasons["retry"] = "target_not_retryable"
		}
		if (b.State == "succeeded" || b.State == "completed_with_exceptions" || b.State == "cancelled") && t.State == "succeeded" && t.RollbackReady {
			t.AllowedActions = append(t.AllowedActions, "rollback")
			t.ActionRequiresReason = append(t.ActionRequiresReason, "rollback")
		} else if t.State != "succeeded" {
			t.ActionReasons["rollback"] = "target_not_succeeded"
		} else if b.State != "succeeded" && b.State != "completed_with_exceptions" && b.State != "cancelled" {
			t.ActionReasons["rollback"] = "batch_not_finished"
		} else if t.rollbackSourceUnsupported {
			t.ActionReasons["rollback"] = "release_source_unsupported"
		} else {
			t.ActionReasons["rollback"] = "host_evidence_unavailable"
		}
	}
	if b.State != "paused" {
		b.ActionReasons["resume"] = "batch_not_paused"
	} else if unresolved {
		b.ActionReasons["resume"] = "permit_unresolved"
	} else if unwaived {
		b.ActionReasons["resume"] = "target_failed"
	} else {
		b.AllowedActions = append(b.AllowedActions, "resume")
	}
	switch {
	case canaryFailed:
		b.ActionReasons["release_wave"] = "canary_failed"
	case blocked:
		b.ActionReasons["release_wave"] = "wave_not_settled"
	case !pending:
		b.ActionReasons["release_wave"] = "no_pending_wave"
	case b.State != "running" && b.State != "paused" && b.State != "failed":
		b.ActionReasons["release_wave"] = "batch_terminal"
	case b.State != "running" && !exception:
		b.ActionReasons["release_wave"] = "no_exception"
	default:
		b.AllowedActions = append(b.AllowedActions, "release_wave")
		if exception {
			b.ActionRequiresReason = append(b.ActionRequiresReason, "release_wave")
		}
	}
}
