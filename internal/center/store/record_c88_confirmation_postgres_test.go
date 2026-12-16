package store

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recorddeletion"
	"houfeng/internal/center/recordplatform"
)

// c88IssueCommand obtains the same persisted preview fields used by the real
// issuer, through its admitted runtime transaction. It never prints the command.
func c88IssueCommand(t *testing.T, ctx context.Context, issuer *PostgresRecordDeletionIssuer, actor recordauth.ActorScope, recordID, reservationID, operationID string) map[string]any {
	t.Helper()
	actor, object, err := issuerRequest(ctx, issuer, actor, recordID)
	if err != nil {
		t.Fatal("normalize confirmation actor failed")
	}
	var stored issuerStoredPreview
	err = issuer.repository.platform.runRecordPlatformTransaction(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(ctx context.Context, transaction *RecordPlatformTransaction) error {
		if err := lockIssuerPrefix(ctx, transaction.tx); err != nil {
			return err
		}
		var err error
		stored, err = lockIssuerPreview(ctx, transaction.tx, actor, object, reservationID)
		return err
	})
	if err != nil {
		t.Fatal("read confirmation preview failed")
	}
	return map[string]any{
		"token_commitment": hex.EncodeToString(stored.commitment[:]), "actor_id": actor.UserID,
		"actor_scope_digest": hex.EncodeToString(stored.actorDigest[:]), "record_id": object.ObjectID,
		"binding_digest": hex.EncodeToString(stored.binding[:]), "authorization_evidence": hex.EncodeToString(stored.authorization),
		"request_fingerprint": hex.EncodeToString(stored.fingerprint[:]), "reservation_id": reservationID,
		"operation_id": operationID, "owner_id": issuer.options.OwnerID, "confirmed": true,
	}
}

// The transaction is always rolled back, including the positive control, so
// the subsequent real Execute retains the original unconsumed preview.
func c88CheckIssueCommand(t *testing.T, ctx context.Context, f *ClientCapabilityFixture, statement string, command map[string]any, sqlstate, expectedReason string) {
	t.Helper()
	body, err := json.Marshal(command)
	if err != nil {
		t.Fatal("encode confirmation command failed")
	}
	tx, err := f.Data.Runtime.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		t.Fatal("begin confirmation transaction failed")
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if err := f.Data.Gate.Admit(ctx, tx); err != nil {
		t.Fatal("confirmation runtime admission failed")
	}
	if err := lockIssuerPrefix(ctx, tx); err != nil {
		t.Fatal("confirmation issuer lock failed")
	}
	var reason string
	err = tx.QueryRow(ctx, statement, body).Scan(&reason)
	if sqlstate != "" {
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != sqlstate {
			t.Fatalf("confirmation command did not reject with SQLSTATE %s", sqlstate)
		}
		return
	}
	if err != nil || reason != expectedReason {
		t.Fatal("valid confirmation command did not return the expected reason")
	}
}

func c88ConfirmationSnapshot(t *testing.T, ctx context.Context, f *ClientCapabilityFixture, recordID, reservationID, operationID string) string {
	t.Helper()
	state := capabilityReplaySnapshot(t, ctx, f.Data.platform, recordID, reservationID, operationID)
	var bindings string
	if err := f.Data.platform.db.QueryRow(ctx, `select coalesce(jsonb_agg(to_jsonb(b) order by operation_id),'[]'::jsonb)::text
		from record_platform_internal.record_trash_policy_bindings b where record_id=$1`, recordID).Scan(&bindings); err != nil {
		t.Fatal("read policy binding state failed")
	}
	return state + bindings
}

func checkC88ManualConfirmation(t *testing.T, ctx context.Context, f *ClientCapabilityFixture, issuer *PostgresRecordDeletionIssuer, request recorddeletion.ExecuteRequest) {
	t.Helper()
	if !t.Run("manual_confirmation", func(t *testing.T) {
		before := c88ConfirmationSnapshot(t, ctx, f, request.RecordID, request.ReservationID, "")
		var gates, reservations, operations int
		if err := f.Data.platform.db.QueryRow(ctx, `select
			(select count(*) from public.record_deletion_gates where record_id=$1),
			(select count(*) from public.deletion_reservations where object_kind='record' and object_id=$1),
			(select count(*) from public.record_purge_operations where reservation_id=$2)`, request.RecordID, request.ReservationID).Scan(&gates, &reservations, &operations); err != nil || gates != 0 || reservations != 0 || operations != 0 {
			t.Fatal("preview created a deletion gate, reservation, or operation")
		}
		unchanged := func(t *testing.T) {
			t.Helper()
			if c88ConfirmationSnapshot(t, ctx, f, request.RecordID, request.ReservationID, "") != before {
				t.Fatal("rejected or rolled-back confirmation changed durable state")
			}
		}
		for _, tc := range []struct {
			name   string
			change func(*testing.T, *recorddeletion.ExecuteRequest)
		}{
			{"policy_reason", func(_ *testing.T, r *recorddeletion.ExecuteRequest) {
				r.ReasonCode = recorddeletion.DeletionReasonRetentionReplay
			}},
			{"wrong_actor", func(_ *testing.T, r *recorddeletion.ExecuteRequest) { r.Actor.UserID = "usr_bbbbbbbbbbbbbbbbbbbbbbbb" }},
			{"wrong_token", func(t *testing.T, r *recorddeletion.ExecuteRequest) {
				issued, err := recordplatform.NewIssuedDeletionRequestTokenV1()
				if err != nil {
					t.Fatal("create alternate token failed")
				}
				r.Token, err = recordplatform.ParseDeletionRequestTokenTransportV1(issued.Transport())
				if err != nil {
					t.Fatal("parse alternate token failed")
				}
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				wrong := request
				tc.change(t, &wrong)
				if _, err := issuer.Execute(ctx, wrong); err == nil {
					t.Fatal("issuer accepted invalid confirmation")
				}
				unchanged(t)
			})
		}
		operationID, err := issuer.repository.newOperationID()
		if err != nil {
			t.Fatal("create confirmation operation identity failed")
		}
		command := c88IssueCommand(t, ctx, issuer, request.Actor, request.RecordID, request.ReservationID, operationID)
		manualSQL := `select (public.record_deletion_issue($1::bytea)).reason_code`
		policySQL := `select (public.record_deletion_policy_issue($1::bytea)).reason_code`
		for _, tc := range []struct {
			name         string
			statement    string
			confirmation any
			include      bool
			state        string
		}{
			{"missing", manualSQL, nil, false, "22023"},
			{"false", manualSQL, false, true, "22023"},
			{"policy_with_confirmation", policySQL, true, true, "22023"},
			{"policy_without_binding", policySQL, nil, false, "42501"},
			{"valid_rollback", manualSQL, true, true, ""},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if tc.include {
					command["confirmed"] = tc.confirmation
				} else {
					delete(command, "confirmed")
				}
				c88CheckIssueCommand(t, ctx, f, tc.statement, command, tc.state, string(recorddeletion.DeletionReasonUserConfirmed))
				unchanged(t)
			})
		}
	}) {
		t.Fatal("manual confirmation checks failed")
	}
}

// A policy operation has a real database binding. Its original command must
// replay through the policy issuer, but cannot be relabelled as manual.
func checkC88PolicyManualReplay(t *testing.T, ctx context.Context, f *ClientCapabilityFixture, issuer *PostgresRecordDeletionIssuer, actor recordauth.ActorScope, recordID string) {
	t.Helper()
	t.Run("policy_manual_replay", func(t *testing.T) {
		var reservationID, operationID string
		if err := f.Data.platform.db.QueryRow(ctx, `select o.reservation_id,o.operation_id from public.record_purge_operations o
			join record_platform_internal.record_trash_policy_bindings b using(operation_id)
			where b.record_id=$1 and o.reason_code='retention_replay'`, recordID).Scan(&reservationID, &operationID); err != nil {
			t.Fatal("policy operation binding missing")
		}
		before := c88ConfirmationSnapshot(t, ctx, f, recordID, reservationID, operationID)
		command := c88IssueCommand(t, ctx, issuer, actor, recordID, reservationID, operationID)
		delete(command, "confirmed")
		c88CheckIssueCommand(t, ctx, f, `select (public.record_deletion_policy_issue($1::bytea)).reason_code`, command, "", string(recorddeletion.DeletionReasonRetentionReplay))
		command["confirmed"] = true
		c88CheckIssueCommand(t, ctx, f, `select (public.record_deletion_issue($1::bytea)).reason_code`, command, "42501", "")
		if c88ConfirmationSnapshot(t, ctx, f, recordID, reservationID, operationID) != before {
			t.Fatal("policy replay or rejected manual replay changed durable state")
		}
	})
}
