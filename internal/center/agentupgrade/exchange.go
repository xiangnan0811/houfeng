package agentupgrade

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"houfeng/internal/center/ids"
	au "houfeng/internal/contracts/agentupgrade"
)

// Exchange is called in the authenticated sync transaction after graph and
// instance/session locks. It never acquires those locks itself.
func (s *Service) Exchange(ctx context.Context, tx pgx.Tx, in SyncInput) (*au.SyncDirective, error) {
	if !s.enabled() || !in.FreshLive || in.LiveSequence <= 0 {
		return nil, nil
	}
	var hostKey string
	err := tx.QueryRow(ctx, `select public_key from agent_upgrade_hosts where instance_id=$1 for update`, in.InstanceID).Scan(&hostKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	key, err := base64.RawURLEncoding.DecodeString(hostKey)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return nil, ErrConflict
	}
	const lookupTarget = `select target_id,batch_id from agent_upgrade_targets where instance_id=$1 and state in ('pending','authorized','issued','installed','uncertain')`
	var targetID, batchID string
	var report *au.HostReport
	var encodedReport []byte
	if in.Report != nil && in.Report.Body.PublicKey == hostKey && in.Report.Body.Challenge == au.LiveChallenge(in.SessionID, in.ProducerID, in.LiveSequence) && au.VerifyHostReport(ed25519.PublicKey(key), *in.Report) {
		r := in.Report.Body
		report = &r
		encodedReport, err = json.Marshal(in.Report)
		if err != nil {
			return nil, err
		}
		const saveReport = `update agent_upgrade_hosts set last_report=$2,last_report_at=$3,last_session_id=$4,last_producer_id=$5,last_live_sequence=$6,updated_at=$3 where instance_id=$1`
		if !in.Eligible {
			_, err = tx.Exec(ctx, saveReport, in.InstanceID, encodedReport, s.now(), in.SessionID, in.ProducerID, in.LiveSequence)
			return nil, err
		}
		var batch pgx.Batch
		batch.Queue(saveReport, in.InstanceID, encodedReport, s.now(), in.SessionID, in.ProducerID, in.LiveSequence)
		batch.Queue(lookupTarget, in.InstanceID)
		results := tx.SendBatch(ctx, &batch)
		if _, err = results.Exec(); err == nil {
			err = results.QueryRow().Scan(&targetID, &batchID)
		}
		// Drain before taking further locks. No target is normal, but must not hide a close failure.
		if closeErr := results.Close(); closeErr != nil && (err == nil || errors.Is(err, pgx.ErrNoRows)) {
			return nil, closeErr
		}
	} else if in.Eligible {
		err = tx.QueryRow(ctx, lookupTarget, in.InstanceID).Scan(&targetID, &batchID)
	} else {
		return nil, nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var batchState string
	var releaseBytes []byte
	err = tx.QueryRow(ctx, `select state,release from agent_upgrade_batches where batch_id=$1 for update`, batchID).Scan(&batchState, &releaseBytes)
	if err != nil {
		return nil, err
	}
	var targetState, attemptID, frozenKey string
	var snapshotJSON []byte
	err = tx.QueryRow(ctx, `select state,attempt_id,host_public_key,snapshot from agent_upgrade_targets where target_id=$1 for update`, targetID).Scan(&targetState, &attemptID, &frozenKey, &snapshotJSON)
	if err != nil {
		return nil, err
	}
	if frozenKey != hostKey {
		return nil, ErrConflict
	}
	var snapshot targetSnapshot
	if err = json.Unmarshal(snapshotJSON, &snapshot); err != nil {
		return nil, err
	}
	var release au.Release
	if err = json.Unmarshal(releaseBytes, &release); err != nil {
		return nil, err
	}
	if attemptID == "" {
		if !in.Eligible || batchState != "running" || targetState != "authorized" || report == nil || snapshot.SessionID != in.SessionID {
			return nil, nil
		}
		if report.State != "idle" && report.State != "committed" && report.State != "rolled_back" && report.State != "not_started" && report.State != "rejected" {
			return nil, nil
		}
		sourceVersion, sourceDigest := snapshot.Target.CurrentVersion, snapshot.SourceDigest
		asset, ok := release.Assets[report.Arch]
		if !ok || report.Arch != snapshot.Target.Arch || report.Version != sourceVersion || report.Digest != sourceDigest || report.UpdaterRevision < release.MinUpdater || (snapshot.ReleaseSource != nil && snapshot.ReleaseSource.Mode != "direct" && report.UpdaterRevision < au.SourceUpdaterRevision) || release.Revision != au.SyncRevision || release.QueueFormat != au.QueueFormat || release.Compatibility != au.Compatibility {
			return nil, nil
		}
		attemptID, err = ids.New("upa")
		if err != nil {
			return nil, err
		}
		offer := au.Offer{AttemptID: attemptID, Release: release, SourceVersion: sourceVersion, SourceDigest: sourceDigest, TargetDigest: asset.SHA256, Rollback: snapshot.IsRollback}
		body, err := json.Marshal(offer)
		if err != nil {
			return nil, err
		}
		now := s.now()
		_, err = tx.Exec(ctx, `insert into agent_upgrade_attempts(attempt_id,target_id,instance_id,session_id,producer_id,state,offer,created_at,updated_at) values($1,$2,$3,$4,$5,'offered',$6,$7,$7)`, attemptID, targetID, in.InstanceID, in.SessionID, in.ProducerID, body, now)
		if err != nil {
			return nil, mapConflict(err)
		}
		_, err = tx.Exec(ctx, `update agent_upgrade_targets set attempt_id=$2,updated_at=$3 where target_id=$1`, targetID, attemptID, now)
		if err != nil {
			return nil, err
		}
		if err = markEvent(ctx, tx, batchID, in.InstanceID, "offer", "", now); err != nil {
			return nil, err
		}
		return &au.SyncDirective{Offer: &offer}, nil
	}
	var attemptState, sessionID, producerID string
	var offerJSON, permitJSON []byte
	var expires *time.Time
	err = tx.QueryRow(ctx, `select state,session_id,producer_id,offer,permit,permit_expires_at from agent_upgrade_attempts where attempt_id=$1 for update`, attemptID).Scan(&attemptState, &sessionID, &producerID, &offerJSON, &permitJSON, &expires)
	if err != nil {
		return nil, err
	}
	var offer au.Offer
	if err = json.Unmarshal(offerJSON, &offer); err != nil {
		return nil, err
	}
	now := s.now()
	if report != nil && report.AttemptID == attemptID {
		if report.Arch != snapshot.Target.Arch {
			report = nil
		} else {
			switch report.State {
			case "committed":
				if (attemptState == "issued" || attemptState == "installed" || attemptState == "uncertain") && report.Version == offer.Release.Version && report.Digest == offer.TargetDigest {
					if attemptState != "installed" {
						if err = updateAttempt(ctx, tx, targetID, attemptID, "installed", "installed", "", encodedReport, now); err != nil {
							return nil, err
						}
						if err = markEvent(ctx, tx, batchID, in.InstanceID, "installed", "", now); err != nil {
							return nil, err
						}
						attemptState = "installed"
					}
				}
			case "rolled_back":
				if (attemptState == "issued" || attemptState == "installed" || attemptState == "uncertain") && report.Version == offer.SourceVersion && report.Digest == offer.SourceDigest {
					if attemptState != "installed" {
						if err = updateAttempt(ctx, tx, targetID, attemptID, "installed", "installed", "awaiting_rollback_sample", encodedReport, now); err != nil {
							return nil, err
						}
						if err = markEvent(ctx, tx, batchID, in.InstanceID, "rollback_installed", "awaiting_rollback_sample", now); err != nil {
							return nil, err
						}
						attemptState = "installed"
					}
				}
			case "not_started", "rejected":
				// A rejection after issuance is conclusive only after expiry; a
				// delayed copy of the permit must no longer be usable.
				terminal := attemptState == "offered" || report.State != "rejected" || (expires != nil && !now.Before(*expires))
				if terminal && report.Version == offer.SourceVersion && report.Digest == offer.SourceDigest {
					if err = updateAttempt(ctx, tx, targetID, attemptID, "failed", "failed", report.State, encodedReport, now); err != nil {
						return nil, err
					}
					if err = recordEvidence(ctx, tx, attemptID, report.State, encodedReport, in, now); err != nil {
						return nil, err
					}
					if batchState != "cancelled" {
						if _, err = tx.Exec(ctx, `update agent_upgrade_batches set state='failed' where batch_id=$1`, batchID); err != nil {
							return nil, err
						}
					}
					if err = markEvent(ctx, tx, batchID, in.InstanceID, "failed", report.State, now); err != nil {
						return nil, err
					}
					return nil, nil
				}
			case "recovery_blocked":
				if attemptState == "issued" || attemptState == "installed" || attemptState == "uncertain" {
					if attemptState != "uncertain" {
						if err = updateAttempt(ctx, tx, targetID, attemptID, "uncertain", "uncertain", report.State, encodedReport, now); err != nil {
							return nil, err
						}
						if batchState != "cancelled" {
							if _, err = tx.Exec(ctx, `update agent_upgrade_batches set state='paused' where batch_id=$1`, batchID); err != nil {
								return nil, err
							}
						}
						if err = markEvent(ctx, tx, batchID, in.InstanceID, "uncertain", report.State, now); err != nil {
							return nil, err
						}
					}
					return nil, nil
				}
			}
		}
	}
	if attemptState == "installed" && report != nil && report.AttemptID == attemptID && in.Eligible && in.RecordedSample && in.BatchSequence > 0 && au.ValidDigest(in.BatchDigest) && sessionID == in.SessionID && producerID == in.ProducerID {
		state, reason, expectedVersion, expectedDigest := "succeeded", "", offer.Release.Version, offer.TargetDigest
		if report.State == "rolled_back" {
			state, reason, expectedVersion, expectedDigest = "failed", "rolled_back", offer.SourceVersion, offer.SourceDigest
		} else if report.State != "committed" {
			return nil, nil
		}
		if report.Version != expectedVersion || report.Digest != expectedDigest || in.SampleVersion != expectedVersion {
			return nil, nil
		}
		if err = updateAttempt(ctx, tx, targetID, attemptID, state, state, reason, encodedReport, now); err != nil {
			return nil, err
		}
		if err = recordEvidence(ctx, tx, attemptID, reasonOrState(reason, state), encodedReport, in, now); err != nil {
			return nil, err
		}
		_, err = tx.Exec(ctx, `update agent_upgrade_targets set live_sequence=$2,batch_sequence=$3,batch_digest=$4,confirmed_at=$5 where target_id=$1`, targetID, in.LiveSequence, in.BatchSequence, in.BatchDigest, now)
		if err != nil {
			return nil, err
		}
		if batchState != "cancelled" {
			if state == "failed" {
				_, err = tx.Exec(ctx, `update agent_upgrade_batches set state='failed' where batch_id=$1`, batchID)
			} else if batchState == "running" || batchState == "paused" {
				_, err = tx.Exec(ctx, `update agent_upgrade_batches set state=case when exists(select 1 from agent_upgrade_targets where batch_id=$1 and state='failed') then 'completed_with_exceptions' else 'succeeded' end where batch_id=$1 and not exists(select 1 from agent_upgrade_targets where batch_id=$1 and (state not in ('succeeded','failed') or (state='failed' and not exception_authorized)))`, batchID)
			}
			if err != nil {
				return nil, err
			}
		}
		if err = markEvent(ctx, tx, batchID, in.InstanceID, state, reason, now); err != nil {
			return nil, err
		}
		return nil, nil
	}
	if attemptState == "installed" && report != nil && report.AttemptID == attemptID && in.Eligible && (sessionID != in.SessionID || producerID != in.ProducerID) {
		reason, version, digest := "reconciled_installed", offer.Release.Version, offer.TargetDigest
		if report.State == "rolled_back" {
			reason, version, digest = "rolled_back", offer.SourceVersion, offer.SourceDigest
			if !in.RecordedSample || in.BatchSequence <= 0 || !au.ValidDigest(in.BatchDigest) || in.SampleVersion != version {
				return nil, nil
			}
		} else if report.State != "committed" {
			return nil, nil
		}
		if report.Version != version || report.Digest != digest {
			return nil, nil
		}
		if err = updateAttempt(ctx, tx, targetID, attemptID, "failed", "failed", reason, encodedReport, now); err != nil {
			return nil, err
		}
		if err = recordEvidence(ctx, tx, attemptID, reason, encodedReport, in, now); err != nil {
			return nil, err
		}
		if batchState != "cancelled" {
			if _, err = tx.Exec(ctx, `update agent_upgrade_batches set state='failed' where batch_id=$1`, batchID); err != nil {
				return nil, err
			}
		}
		if err = markEvent(ctx, tx, batchID, in.InstanceID, "failed", reason, now); err != nil {
			return nil, err
		}
		return nil, nil
	}
	if attemptState == "issued" && expires != nil && !now.Before(*expires) {
		if err = updateAttempt(ctx, tx, targetID, attemptID, "uncertain", "uncertain", "permit_expired", nil, now); err != nil {
			return nil, err
		}
		if batchState != "cancelled" {
			if _, err = tx.Exec(ctx, `update agent_upgrade_batches set state='paused' where batch_id=$1`, batchID); err != nil {
				return nil, err
			}
			batchState = "paused"
		}
		if err = markEvent(ctx, tx, batchID, in.InstanceID, "uncertain", "permit_expired", now); err != nil {
			return nil, err
		}
		attemptState = "uncertain"
	}
	if !in.Eligible {
		return nil, nil
	}
	if (attemptState == "issued" && (batchState != "running" || sessionID != in.SessionID || producerID != in.ProducerID) || attemptState == "uncertain") && len(permitJSON) > 0 && report != nil {
		var original au.SignedPermit
		if err = json.Unmarshal(permitJSON, &original); err != nil {
			return nil, err
		}
		original.Body.ReconcileOnly = true
		reconcile := au.SignPermit(s.key, original.Body)
		return &au.SyncDirective{Offer: &offer, Permit: &reconcile}, nil
	}
	if sessionID != in.SessionID || producerID != in.ProducerID {
		return nil, nil
	}
	if batchState != "running" {
		return nil, nil
	}
	if attemptState == "offered" && report != nil && report.AttemptID == attemptID && report.State == "ready" && report.Version == offer.SourceVersion && report.Digest == offer.SourceDigest {
		if expired, e := expireSiblingPermits(ctx, tx, batchID, now); e != nil {
			return nil, e
		} else if expired {
			return nil, nil
		}
		permit := au.SignPermit(s.key, au.Permit{Offer: offer, InstanceID: in.InstanceID, SessionID: in.SessionID, ProducerID: in.ProducerID, HostKey: hostKey, ExpiresAt: now.Add(90 * time.Second).Unix()})
		permitJSON, err = json.Marshal(permit)
		if err != nil {
			return nil, err
		}
		expiration := time.Unix(permit.Body.ExpiresAt, 0).UTC()
		_, err = tx.Exec(ctx, `update agent_upgrade_attempts set state='issued',permit=$2,permit_expires_at=$3,updated_at=$4 where attempt_id=$1`, attemptID, permitJSON, expiration, now)
		if err != nil {
			return nil, err
		}
		_, err = tx.Exec(ctx, `update agent_upgrade_targets set state='issued',updated_at=$2 where target_id=$1`, targetID, now)
		if err != nil {
			return nil, err
		}
		if err = markEvent(ctx, tx, batchID, in.InstanceID, "permit_issued", "", now); err != nil {
			return nil, err
		}
		switch report.Reason {
		case "source:center", "source:direct", "source:proxy", "source:local":
			details, e := json.Marshal(struct {
				Report   *au.SignedHostReport `json:"report"`
				Session  string               `json:"session"`
				Producer string               `json:"producer"`
				Sequence int64                `json:"sequence"`
			}{in.Report, in.SessionID, in.ProducerID, in.LiveSequence})
			if e != nil {
				return nil, e
			}
			if _, e = tx.Exec(ctx, `insert into agent_upgrade_audit(batch_id,instance_id,target_id,attempt_id,actor,action,details,created_at) values($1,$2,$3,$4,'system','source_observed',$5,$6)`, batchID, in.InstanceID, targetID, attemptID, details, now); e != nil {
				return nil, e
			}
		}
		return &au.SyncDirective{Offer: &offer, Permit: &permit}, nil
	}
	if attemptState == "issued" && len(permitJSON) > 0 {
		var permit au.SignedPermit
		if err = json.Unmarshal(permitJSON, &permit); err != nil {
			return nil, err
		}
		return &au.SyncDirective{Offer: &offer, Permit: &permit}, nil
	}
	if attemptState == "offered" {
		return &au.SyncDirective{Offer: &offer}, nil
	}
	return nil, nil
}

func updateAttempt(ctx context.Context, tx pgx.Tx, targetID, attemptID, attemptState, targetState, reason string, report []byte, now time.Time) error {
	_, err := tx.Exec(ctx, `update agent_upgrade_attempts set state=$2,report=coalesce($3,report),updated_at=$4 where attempt_id=$1`, attemptID, attemptState, report, now)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `update agent_upgrade_targets set state=$2,reason=$3,updated_at=$4 where target_id=$1`, targetID, targetState, reason, now)
	return err
}
func reasonOrState(reason, state string) string {
	if reason != "" {
		return reason
	}
	return state
}

func recordEvidence(ctx context.Context, tx pgx.Tx, attemptID, outcome string, report []byte, in SyncInput, now time.Time) error {
	body, err := json.Marshal(map[string]any{"signed_report": json.RawMessage(report), "session_id": in.SessionID, "producer_id": in.ProducerID, "live_sequence": in.LiveSequence, "batch_sequence": in.BatchSequence, "batch_digest": in.BatchDigest, "sample_version": in.SampleVersion, "recorded_sample": in.RecordedSample})
	if err != nil {
		return err
	}
	result, err := tx.Exec(ctx, `update agent_upgrade_attempts set completed_at=$2,outcome=$3,evidence=$4 where attempt_id=$1 and completed_at is null`, attemptID, now, outcome, body)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrConflict
	}
	return nil
}

func expireSiblingPermits(ctx context.Context, tx pgx.Tx, batchID string, now time.Time) (bool, error) {
	rows, err := tx.Query(ctx, `select a.attempt_id,t.target_id,t.instance_id from agent_upgrade_attempts a join agent_upgrade_targets t on t.target_id=a.target_id where t.batch_id=$1 and a.state='issued' and a.permit_expires_at<=$2 order by t.target_id for update of a,t`, batchID, now)
	if err != nil {
		return false, err
	}
	type expired struct{ attempt, target, instance string }
	var items []expired
	for rows.Next() {
		var item expired
		if err = rows.Scan(&item.attempt, &item.target, &item.instance); err != nil {
			rows.Close()
			return false, err
		}
		items = append(items, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return false, err
	}
	if len(items) == 0 {
		return false, nil
	}
	if _, err = tx.Exec(ctx, `update agent_upgrade_batches set state='paused' where batch_id=$1 and state='running'`, batchID); err != nil {
		return false, err
	}
	for _, item := range items {
		if err = updateAttempt(ctx, tx, item.target, item.attempt, "uncertain", "uncertain", "permit_expired", nil, now); err != nil {
			return false, err
		}
		if err = markEvent(ctx, tx, batchID, item.instance, "uncertain", "permit_expired", now); err != nil {
			return false, err
		}
	}
	return true, nil
}
func markEvent(ctx context.Context, tx pgx.Tx, batchID, instanceID, action, reason string, now time.Time) error {
	if _, err := tx.Exec(ctx, `update agent_upgrade_batches set revision=revision+1,updated_at=$2 where batch_id=$1`, batchID, now); err != nil {
		return err
	}
	return addAudit(ctx, tx, batchID, instanceID, "system", action, reason, now)
}
