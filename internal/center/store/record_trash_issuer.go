package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recorddeletion"
	"houfeng/internal/center/recordplatform"
)

type trashPolicyCandidate struct {
	RecordID  string    `json:"record_id"`
	TrashedAt time.Time `json:"trashed_at"`
	Reason    string    `json:"reason"`
}

type trashPolicySelection struct {
	ActorID    string                 `json:"actor_id"`
	Version    int64                  `json:"version"`
	Candidates []trashPolicyCandidate `json:"candidates"`
}

func trashPolicyCommand(ctx context.Context, tx pgx.Tx, command any, result any) error {
	body, err := json.Marshal(command)
	if err != nil {
		return err
	}
	var response []byte
	if err := tx.QueryRow(ctx, `select public.record_trash_policy($1::jsonb)`, body).Scan(&response); err != nil {
		return err
	}
	if result != nil {
		return json.Unmarshal(response, result)
	}
	return nil
}

func (issuer *PostgresRecordDeletionIssuer) selectTrashPolicy(ctx context.Context, op string) (trashPolicySelection, error) {
	return issuer.selectTrashPolicyWithProof(ctx, op, issuerReadinessProof{})
}

func (issuer *PostgresRecordDeletionIssuer) selectTrashPolicyWithProof(ctx context.Context, op string, proof issuerReadinessProof) (trashPolicySelection, error) {
	var selection trashPolicySelection
	err := issuer.runIssuerTransaction(ctx, proof, func(ctx context.Context, transaction *RecordPlatformTransaction) error {
		return trashPolicyCommand(ctx, transaction.tx, map[string]any{"op": op}, &selection)
	})
	return selection, err
}

// SetTrashEnabled serializes consent with lifecycle and issuance decisions.
func (issuer *PostgresRecordDeletionIssuer) SetTrashEnabled(ctx context.Context, actorID string, version int64, enabled, acknowledged bool) (RecordTrashStatus, error) {
	if ctx == nil || issuer == nil || issuer.repository == nil || issuer.repository.platform == nil || issuer.repository.pool == nil {
		return RecordTrashStatus{}, recorddeletion.ErrDeletionSafetyUnavailable
	}
	var wait issuerContentionWait
	for {
		attemptCtx, cancelAttempt := wait.context(ctx)
		var proof issuerReadinessProof
		var readinessErr error
		if enabled {
			proof, readinessErr = issuer.requireNewDeletion(attemptCtx)
		}
		writeCtx, cancel := proof.transactionContext(attemptCtx)
		var result struct {
			RecordTrashStatus
			Conflict          bool `json:"conflict"`
			ReadinessRequired bool `json:"readiness_required"`
		}
		err := issuer.runIssuerTransaction(writeCtx, proof, func(ctx context.Context, transaction *RecordPlatformTransaction) error {
			if err := proof.lockPrefix(ctx, transaction.tx); err != nil {
				return err
			}
			return trashPolicyCommand(ctx, transaction.tx, map[string]any{"op": "toggle", "actor_id": actorID, "version": version, "enabled": enabled, "acknowledged": acknowledged, "same_state_only": readinessErr != nil}, &result)
		})
		cancel()
		cancelAttempt()
		if waitErr := wait.wait(ctx, issuer, err); waitErr != nil {
			return RecordTrashStatus{}, waitErr
		}
		if isIssuerDecisionContention(err) {
			continue
		}
		if err != nil {
			return RecordTrashStatus{}, issuerError(err)
		}
		if result.Conflict {
			return RecordTrashStatus{}, ErrRecordTrashConflict
		}
		if result.ReadinessRequired {
			if readinessErr != nil {
				return RecordTrashStatus{}, readinessErr
			}
			return RecordTrashStatus{}, recorddeletion.ErrDeletionSafetyUnavailable
		}
		return result.RecordTrashStatus, nil
	}
}

// RunTrashPolicy performs one internally admitted policy sweep. Production must
// only schedule it after the independent automatic-deletion readiness gate opens.
func (issuer *PostgresRecordDeletionIssuer) RunTrashPolicy(ctx context.Context) error {
	if ctx == nil || issuer == nil || issuer.repository == nil || issuer.repository.platform == nil || issuer.repository.pool == nil {
		return recorddeletion.ErrDeletionSafetyUnavailable
	}
	var enabled struct {
		Enabled *bool `json:"enabled"`
	}
	if err := issuer.runIssuerTransaction(ctx, issuerReadinessProof{}, func(ctx context.Context, transaction *RecordPlatformTransaction) error {
		return trashPolicyCommand(ctx, transaction.tx, map[string]any{"op": "enabled"}, &enabled)
	}); err != nil {
		return err
	}
	if enabled.Enabled == nil {
		return recorddeletion.ErrDeletionSafetyUnavailable
	}
	if !*enabled.Enabled {
		return nil
	}
	if _, err := issuer.requireNewDeletion(ctx); err != nil {
		return err
	}
	attempted := make(map[trashPolicyCandidate]bool)
	var failures []error
	for {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(failures, err)...)
		}
		selection, err := issuer.selectTrashPolicy(ctx, "select")
		if err != nil {
			return errors.Join(append(failures, err)...)
		}
		if len(selection.Candidates) == 0 {
			return errors.Join(failures...)
		}
		groups, err := NewPostgresRecordAuthorizationRepository(issuer.repository.pool).ListActorGroupIDs(ctx, recordauth.ProjectIDDefault, selection.ActorID)
		if err != nil {
			return errors.Join(append(failures, err)...)
		}
		actor, err := recordauth.NormalizeActorScope(recordauth.ActorScope{UserID: selection.ActorID, Role: recordauth.RoleProjectAdmin, ProjectID: recordauth.ProjectIDDefault, GroupIDs: groups})
		if err != nil {
			return errors.Join(append(failures, err)...)
		}
		var candidate *trashPolicyCandidate
		for i := range selection.Candidates {
			current := &selection.Candidates[i]
			if current.Reason != "expiry" && current.Reason != "capacity" {
				return errors.Join(append(failures, recorddeletion.ErrDeletionSafetyUnavailable)...)
			}
			if current.Reason == "capacity" && len(failures) != 0 {
				break
			}
			if !attempted[*current] {
				candidate = current
				break
			}
		}
		if candidate == nil {
			return errors.Join(failures...)
		}
		attempted[*candidate] = true
		if err := issuer.issueTrashPolicyCandidate(ctx, actor, selection.Version, *candidate); err != nil {
			failures = append(failures, fmt.Errorf("trash policy %s: %w", candidate.RecordID, err))
			if candidate.Reason == "capacity" {
				return errors.Join(failures...)
			}
		}
	}
}

func (issuer *PostgresRecordDeletionIssuer) issueTrashPolicyCandidate(ctx context.Context, actor recordauth.ActorScope, version int64, candidate trashPolicyCandidate) error {
	preview, err := issuer.Preview(ctx, recorddeletion.PreviewRequest{Actor: actor, RecordID: candidate.RecordID})
	if err != nil {
		return err
	}
	token, err := recordplatform.ParseDeletionRequestTokenTransportV1(preview.Token.Transport())
	if err != nil {
		return err
	}
	request := recorddeletion.ExecuteRequest{Actor: actor, RecordID: candidate.RecordID, ReservationID: preview.ReservationID, Token: token}
	return issuer.issueTrashPolicyPreview(ctx, actor, version, candidate, request)
}

func (issuer *PostgresRecordDeletionIssuer) issueTrashPolicyPreview(ctx context.Context, actor recordauth.ActorScope, version int64, candidate trashPolicyCandidate, request recorddeletion.ExecuteRequest) error {
	var wait issuerContentionWait
	for {
		attemptCtx, cancel := wait.context(ctx)
		err := issuer.issueTrashPolicyPreviewAttempt(attemptCtx, actor, version, candidate, request)
		cancel()
		if waitErr := wait.wait(ctx, issuer, err); waitErr != nil {
			return waitErr
		}
		if !isIssuerDecisionContention(err) {
			return err
		}
	}
}

func (issuer *PostgresRecordDeletionIssuer) issueTrashPolicyPreviewAttempt(ctx context.Context, actor recordauth.ActorScope, version int64, candidate trashPolicyCandidate, request recorddeletion.ExecuteRequest) error {
	actor, object, err := issuerRequest(ctx, issuer, actor, candidate.RecordID)
	if err != nil {
		return err
	}
	prepared, err := issuer.prepare(ctx, object)
	if err != nil {
		return err
	}
	operationID, err := issuer.repository.newOperationID()
	if err != nil {
		return err
	}
	issued := false
	writeCtx, cancel := prepared.readiness.transactionContext(ctx)
	defer cancel()
	err = issuer.runIssuerTransaction(writeCtx, prepared.readiness, func(ctx context.Context, transaction *RecordPlatformTransaction) error {
		tx := transaction.tx
		if err := prepared.readiness.lockPrefix(ctx, tx); err != nil {
			return err
		}
		stored, err := lockIssuerPreview(ctx, tx, actor, object, request.ReservationID)
		if err != nil {
			return err
		}
		if err := validateIssuerStoredPreview(issuer, actor, object, request, stored); err != nil {
			return err
		}
		if stored.operationID != "" {
			return recorddeletion.ErrDeletionSafetyUnavailable
		}
		snapshot, err := readIssuerSnapshot(ctx, tx, actor, object, prepared)
		if err != nil {
			return err
		}
		if err := prepared.readiness.checkBinding(stored.binding, snapshot.binding); err != nil {
			return err
		}
		if string(snapshot.authorizationEvidence) != string(stored.authorization) {
			return recorddeletion.ErrDeletionPreviewStale
		}
		if err := trashPolicyCommand(ctx, tx, map[string]any{"op": "bind", "actor_id": actor.UserID, "version": version,
			"record_id": candidate.RecordID, "trashed_at": candidate.TrashedAt, "reason": candidate.Reason, "operation_id": operationID}, nil); err != nil {
			return err
		}
		_, err = issuer.issueWithPolicyLocked(ctx, tx, actor, object, request.ReservationID, operationID, stored, true)
		issued = err == nil
		return err
	})
	if err == nil || !issued {
		return issuerError(err)
	}
	// A lost commit response is resolved through the durable preview and policy
	// evidence; the original bind and issue either both committed or both rolled back.
	resolveErr := issuer.repository.platform.runRecordPlatformTransaction(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(ctx context.Context, transaction *RecordPlatformTransaction) error {
		tx := transaction.tx
		if err := lockIssuerPrefix(ctx, tx); err != nil {
			return err
		}
		stored, err := lockIssuerPreview(ctx, tx, actor, object, request.ReservationID)
		if err != nil {
			return err
		}
		if stored.operationID != operationID {
			return recorddeletion.ErrDeletionSafetyUnavailable
		}
		if err := validateIssuerStoredPreview(issuer, actor, object, request, stored); err != nil {
			return err
		}
		if err := lockIssuerActorSources(ctx, tx, actor, nil, object.ObjectID); err != nil {
			return err
		}
		_, err = issuer.issueWithPolicyLocked(ctx, tx, actor, object, request.ReservationID, operationID, stored, true)
		return err
	})
	if resolveErr == nil {
		return nil
	}
	return errors.Join(issuerError(err), resolveErr)
}
