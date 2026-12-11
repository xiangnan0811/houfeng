package store

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/db/migrations"
	"houfeng/internal/center/deletionledger"
	"houfeng/internal/center/platformmigrate"
	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recorddeletion"
	"houfeng/internal/center/recordplatform"
	"houfeng/internal/center/records"
	"houfeng/internal/center/sourceretirement"
)

// This is a synthetic local maintenance fence. It checks the real committed
// projection and the fixture's independent W1/W2 heads, but does not exercise
// the native coordinator's external isolation or its handoff files.
type sourceCursorTestFence struct {
	*recordsPostgresRecoveryFence
	app      *pgxpool.Pool
	identity deletionledger.SourceApplicationIdentity
}

func (f *sourceCursorTestFence) SourceRetirementPhase(context.Context) (uint64, error) {
	return 1, nil
}

func (f *sourceCursorTestFence) WithSourceRetirementFence(ctx context.Context, phase uint64, fn func(context.Context) error) error {
	if phase != 1 {
		return errRecordsRecoveryFence
	}
	return f.WithHeldLedgerFence(ctx, fn)
}

func (f *sourceCursorTestFence) VerifySourceRetirementProjection(ctx context.Context, request deletionledger.SourceRetirementRequest) error {
	if !f.isHeld() || request.Origin.Application != f.identity {
		return errRecordsRecoveryFence
	}
	return ReadLegacySourceRetirementProjection(ctx, f.app, request)
}

func (f *sourceCursorTestFence) Trust() (recorddeletion.LedgerVerificationTrust, error) {
	return recorddeletion.LedgerVerificationTrust{Primary: f.primary, Witness: f.witness, Continuity: f}, nil
}

// sourceCursorWitnessAndInstall follows the source codec, W1 append, full W2
// confirmation and independent verification before invoking the existing
// platform-admin handoff. Only the native external fence and handoff files are
// substituted by this test fixture.
func sourceCursorWitnessAndInstall(t *testing.T, ctx context.Context, legacy ImportAttachmentGCFixture, ledger *recordsPostgresRecoveryLedger, app deletionledger.SourceApplicationIdentity, deployment recordplatform.DeploymentID, sourceID string, install bool) deletionledger.SourceRetirementEntry {
	t.Helper()
	key := sourceretirement.SourceKey{DeploymentID: string(deployment), ProjectID: recordauth.ProjectIDDefault, Kind: recordauth.SourceKindVPS, ID: sourceID}
	tx, err := legacy.platform.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	observation, err := ObserveLegacySourceRetirement(ctx, tx, legacyRetirementAdmin, key)
	if err != nil {
		t.Fatalf("observe source: %v", err)
	}
	token, err := deletionledger.SourceTokenCommitment(key, [32]byte{1})
	if err != nil {
		t.Fatal(err)
	}
	request := legacyRetirementFingerprint(t, deletionledger.SourceRetirementRequest{
		OperationID: "source_cursor_" + sourceID, ActorUserID: legacyRetirementAdmin,
		Origin:     deletionledger.SourceOrigin{Application: app, Source: key, Revision: observation.Revision, LastLive: observation.LastLive, TombstoneRecordedAt: observation.RecordedAt},
		FinalFloor: mustStoreRestrictedVisibility(t, []recordauth.Role{recordauth.RoleProjectAdmin}, nil, 1), TokenCommitment: token,
	})
	if err := InsertLegacySourceRetirement(ctx, tx, request); err != nil {
		t.Fatalf("insert source projection: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	fence := &sourceCursorTestFence{recordsPostgresRecoveryFence: ledger.fence, app: legacy.platform.db, identity: app}
	maker, err := deletionledger.NewSourceRetirementCommitVerifier(fence)
	if err != nil {
		t.Fatal(err)
	}
	commit, err := maker.Verify(ctx, request)
	if err != nil {
		t.Fatalf("verify source projection: %v", err)
	}
	entry, err := ledger.primary.AppendSourceRetirement(ctx, commit)
	if err != nil {
		t.Fatalf("append source: %v", err)
	}
	if _, err := ledger.witness.ConfirmSourceRetirement(ctx, commit, entry); err != nil {
		t.Fatalf("witness source: %v", err)
	}
	trust, err := fence.Trust()
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := deletionledger.NewSourceRetirementVerifier(ledger.primary, ledger.witness, trust)
	if err != nil {
		t.Fatal(err)
	}
	var verified deletionledger.VerifiedSourceRetirement
	err = fence.WithHeldLedgerFence(ctx, func(ctx context.Context) error {
		var verifyErr error
		verified, verifyErr = verifier.Verify(ctx, recorddeletion.LedgerLocator{LedgerDomain: entry.LedgerDomain, Sequence: entry.Sequence, EntryHash: entry.EntryHash})
		return verifyErr
	})
	if err != nil || !verified.Valid() {
		t.Fatalf("verify witnessed source: %v", err)
	}
	if !install {
		return entry
	}
	primaryHead, witnessHead, proof := verified.PrimaryHead(), verified.WitnessHead(), verified.ProofDigest()
	hex32 := func(value [32]byte) string { return hex.EncodeToString(value[:]) }
	body, err := json.Marshal(map[string]any{
		"deployment_id": key.DeploymentID, "project_id": string(key.ProjectID), "source_kind": string(key.Kind), "source_id": key.ID,
		"operation_id": request.OperationID, "actor_id": request.ActorUserID,
		"app_domain_id": app.ID, "app_system_identifier": app.SystemIdentifier, "app_database_oid": app.DatabaseOID, "app_database_name": app.DatabaseName, "app_epoch": app.Epoch,
		"source_revision": hex32(request.Origin.Revision), "last_live_scope": hex.EncodeToString(request.Origin.LastLive.CanonicalBytes()), "final_floor_scope": hex.EncodeToString(request.FinalFloor.CanonicalBytes()),
		"tombstone_unix_microseconds": uint64(request.Origin.TombstoneRecordedAt.UnixMicro()),
		"ledger_domain":               hex32(entry.LedgerDomain), "ledger_sequence": entry.Sequence, "ledger_entry_hash": hex32(entry.EntryHash), "previous_hash": hex32(entry.PreviousHash), "canonical_entry": hex.EncodeToString(entry.Canonical),
		"token_commitment": hex32(request.TokenCommitment), "request_fingerprint": hex32(request.RequestFingerprint), "confirmed_at_unix_microseconds": uint64(entry.ConfirmedAt.UnixMicro()),
		"witness_domain_id": ledger.fence.witness.ID, "witness_proof_digest": hex32(proof), "primary_head_sequence": primaryHead.Sequence, "primary_head_hash": hex32(primaryHead.Hash),
		"witness_head_sequence": witnessHead.Sequence, "witness_head_hash": hex32(witnessHead.Hash), "maintenance_rid": ledger.fence.rid, "maintenance_generation": 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	var installed, checked []byte
	err = fence.WithHeldLedgerFence(ctx, func(ctx context.Context) error {
		if err := fence.VerifySourceRetirementProjection(ctx, request); err != nil {
			return err
		}
		if err := ledger.admin.QueryRow(ctx, `select public.source_legacy_retirement_install($1::bytea)`, body).Scan(&installed); err != nil {
			return err
		}
		return ledger.admin.QueryRow(ctx, `select public.source_legacy_retirement_verify($1::bytea)`, body).Scan(&checked)
	})
	if err != nil || !bytes.Equal(installed, checked) {
		t.Fatalf("install and verify source handoff: %v", err)
	}
	return entry
}

func TestPostgresIntegrationRecordDeletionRecoveryWitnessedSourceCursor(t *testing.T) {
	for _, tc := range []struct {
		name         string
		sources      int
		install      bool
		priorRecord  bool
		receiptFault bool
	}{
		{name: "one_source", sources: 1, install: true},
		{name: "two_sources", sources: 2, install: true},
		{name: "uninstalled_source", sources: 1},
		{name: "earlier_unprocessed_record", sources: 1, install: true, priorRecord: true},
		{name: "receipt_fault", sources: 1, install: true, receiptFault: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			legacy, created := newRecordsPostgresLegacyDeletionFixture(t, ctx, "rec_sourcecursor", "Synthetic source cursor", "source-cursor-create",
				func(ctx context.Context, conn *pgx.Conn, _ records.RevisionCommitResult, _ recordplatform.DeploymentID) error {
					if _, err := conn.Exec(ctx, `insert into public.users(user_id,username,password_hash,display_name,role) values ('usr_000000000000000000000001','cursor-admin','hash','Admin','admin')`); err != nil {
						return err
					}
					_, err := conn.Exec(ctx, `insert into public.vps_assets(vps_id,display_name,lifecycle_status) values ('vps_0000000000000001','Synthetic source one','active'),('vps_0000000000000002','Synthetic source two','active')`)
					return err
				})
			// The ordinary C84 fixture is upgraded by the test owner; the guarded
			// native migration route is covered independently.
			sql, err := migrations.SourceRecoveryFS.ReadFile("source_recovery/0086_record_deletion_source_cursor.sql")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := legacy.platform.db.Exec(ctx, string(sql)); err != nil {
				t.Fatalf("apply focused source cursor migration: %v", err)
			}
			physical, err := platformmigrate.ProvisionPostgresDomainIdentity(ctx, legacy.platform.db, platformmigrate.DomainKindApplication)
			if err != nil {
				t.Fatal(err)
			}
			app := deletionledger.SourceApplicationIdentity{ID: physical.ID, SystemIdentifier: physical.PostgresSystemIdentifier, DatabaseOID: physical.DatabaseOID, DatabaseName: physical.DatabaseName, Epoch: uint64(physical.IdentityEpoch)}
			deployment := recordsPostgresActiveDeletionDeployment(t, ctx, legacy.platform)
			ledger := newRecordsPostgresRecoveryLedger(t, ctx, legacy)
			if tc.priorRecord {
				ledger.prior(t, ctx, deployment)
			}
			var source deletionledger.SourceRetirementEntry
			for n := 1; n <= tc.sources; n++ {
				source = sourceCursorWitnessAndInstall(t, ctx, legacy, ledger, app, deployment, fmt.Sprintf("vps_%016x", n), tc.install)
			}
			entry, _ := ledger.record(t, ctx, recordsPostgresRecoveryRequest(t, created, "rpo_sourcecursor", deployment, recorddeletion.LedgerEntryDeleteCommit, 0))
			cursor := recorddeletion.RecoveryReplayCursor{Sequence: source.Sequence, EntryHash: source.EntryHash}
			request := ledger.replayRequest(cursor, entry)
			var initialCursorCount int
			if err := legacy.platform.db.QueryRow(ctx, `select count(*) from public.deletion_replay_state where project_id='default'`).Scan(&initialCursorCount); err != nil || initialCursorCount != 0 {
				t.Fatalf("initial APP cursor rows=%d error=%v", initialCursorCount, err)
			}
			if tc.receiptFault {
				if _, err := legacy.platform.db.Exec(ctx, `alter table public.record_core_purge_receipts add constraint source_cursor_receipt_failure check (false) not valid`); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					_, _ = legacy.platform.db.Exec(context.Background(), `alter table public.record_core_purge_receipts drop constraint if exists source_cursor_receipt_failure`)
				})
			}
			if tc.install && !tc.priorRecord && !tc.receiptFault {
				wrong := request
				wrong.Cursor.EntryHash[0] ^= 1
				if _, err := ledger.adapter.Replay(ctx, wrong); err == nil {
					t.Fatal("wrong exact predecessor accepted")
				}
				first, err := ledger.adapter.Replay(ctx, request)
				if err != nil {
					t.Fatalf("replay following source: %v", err)
				}
				second, err := ledger.adapter.Replay(ctx, request)
				if err != nil || first != second || first.Sequence != entry.Sequence || first.EntryHash != entry.EntryHash || !first.ContentPurged {
					t.Fatalf("exact replay first=%+v second=%+v error=%v", first, second, err)
				}
				var roots, operations, audits, receipts int
				var sequence int64
				var hash []byte
				if err := legacy.platform.db.QueryRow(ctx, `select (select count(*) from public.records where record_id=$1), (select count(*) from public.record_purge_operations where operation_id=$2), (select count(*) from public.record_deletion_audits where operation_id=$2 and event_kind='committed'), (select count(*) from public.record_core_purge_receipts where operation_id=$2), applied_ledger_sequence, applied_ledger_hash from public.deletion_replay_state where project_id='default'`, created.RecordID, entry.Request.OperationID).Scan(&roots, &operations, &audits, &receipts, &sequence, &hash); err != nil {
					t.Fatal(err)
				}
				if roots != 0 || operations != 1 || audits != 1 || receipts != 1 || sequence != int64(entry.Sequence) || !bytes.Equal(hash, entry.EntryHash[:]) {
					t.Fatalf("terminal roots/operations/audits/receipts/cursor=%d/%d/%d/%d/%d", roots, operations, audits, receipts, sequence)
				}
				return
			}
			_, err = ledger.adapter.Replay(ctx, request)
			if tc.receiptFault {
				var pgErr *pgconn.PgError
				if !errors.As(err, &pgErr) || pgErr.Code != "23514" || pgErr.ConstraintName != "source_cursor_receipt_failure" {
					t.Fatalf("receipt fault error=%v", err)
				}
			} else {
				var pgErr *pgconn.PgError
				if !errors.As(err, &pgErr) || pgErr.Code != "40001" || pgErr.Message != "record recovery predecessor changed" {
					t.Fatalf("unproven cursor gap error = %v, want predecessor change", err)
				}
			}
			var roots, revisions, epochs, reservations, operations, audits, receipts, cursors int
			if err := legacy.platform.db.QueryRow(ctx, `select (select count(*) from public.records where record_id=$1), (select count(*) from public.record_revisions where record_id=$1), (select count(*) from public.content_delivery_epochs where project_id='default' and object_kind='record' and object_id=$1), (select count(*) from public.deletion_reservations where project_id='default' and object_kind='record' and object_id=$1), (select count(*) from public.record_purge_operations where operation_id=$2), (select count(*) from public.record_deletion_audits where operation_id=$2), (select count(*) from public.record_core_purge_receipts where operation_id=$2), (select count(*) from public.deletion_replay_state where project_id='default')`, created.RecordID, entry.Request.OperationID).Scan(&roots, &revisions, &epochs, &reservations, &operations, &audits, &receipts, &cursors); err != nil {
				t.Fatal(err)
			}
			if roots != 1 || revisions != 1 || epochs != 1 || reservations != 0 || operations != 0 || audits != 0 || receipts != 0 || cursors != 0 {
				t.Fatalf("rollback roots/revisions/epochs/reservations/operations/audits/receipts/cursors=%d/%d/%d/%d/%d/%d/%d/%d", roots, revisions, epochs, reservations, operations, audits, receipts, cursors)
			}
		})
	}
}
