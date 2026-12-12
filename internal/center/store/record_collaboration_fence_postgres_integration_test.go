package store

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"houfeng/internal/center/attachments"
	"houfeng/internal/center/records"
)

var errCollaborationFenceRead = errors.New("collaboration fence read fault")

type collaborationFenceProbe struct {
	cut           string
	recordID      string
	triggered     bool
	epochInserted bool
	attempts      []*collaborationFenceAttempt
	drift         func()
}

type collaborationFenceAttempt struct {
	discoveries     []int
	rechecks        []int
	priorRolledBack bool
	rolledBack      bool
}

type collaborationFenceTx struct {
	pgx.Tx
	probe          *collaborationFenceProbe
	attempt        *collaborationFenceAttempt
	epochStarted   bool
	epochLocked    bool
	rootLocked     bool
	birthConsumed  bool
	claimStarted   bool
	recheckStarted bool
}

func (tx *collaborationFenceTx) Rollback(ctx context.Context) error {
	err := tx.Tx.Rollback(ctx)
	if err == nil {
		tx.attempt.rolledBack = true
	}
	return err
}

func (tx *collaborationFenceTx) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if strings.Contains(sql, "record_birth_consume(") {
		tx.birthConsumed = true
	}
	if strings.Contains(sql, "insert into public.content_delivery_epochs") && len(args) == 2 && args[1] == tx.probe.recordID {
		tx.epochStarted = true
	}
	tag, err := tx.Tx.Exec(ctx, sql, args...)
	if strings.Contains(sql, "insert into public.content_delivery_epochs") && len(args) == 2 && args[1] == tx.probe.recordID && err == nil {
		tx.probe.epochInserted = true
	}
	if strings.Contains(sql, "from public.records where project_id=$1 and record_id=$2 for update") && len(args) == 2 && args[1] == tx.probe.recordID && err == nil {
		tx.rootLocked = true
	}
	if strings.Contains(sql, "record_mutation_rows_lock") && len(args) == 1 {
		if body, ok := args[0].([]byte); ok && strings.Contains(string(body), tx.probe.recordID) {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "55P03" {
				if tx.probe.cut == "lease_lock" && strings.Contains(string(body), `"family":"deletion_fence"`) && tx.epochLocked {
					tx.probe.triggered = true
				}
				if tx.probe.cut == "reservation_lock" && strings.Contains(string(body), `"family":"reservation"`) && strings.Contains(string(body), `"reservation_id":"drs_fencepreview"`) && !tx.epochStarted && !tx.epochLocked {
					tx.probe.triggered = true
				}
			}
		}
	}
	return tag, err
}

func (tx *collaborationFenceTx) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	rows, err := tx.Tx.Query(ctx, sql, args...)
	if err != nil || !strings.Contains(sql, "from public.deletion_reservations") || len(args) != 2 || args[1] != tx.probe.recordID {
		return rows, err
	}
	phase := "reservation_discovery"
	if tx.rootLocked {
		if tx.recheckStarted || tx.birthConsumed || tx.claimStarted {
			return rows, nil
		}
		tx.recheckStarted = true
		phase = "reservation_recheck"
	}
	return &collaborationFenceRows{Rows: rows, tx: tx, phase: phase}, nil
}

type collaborationFenceRows struct {
	pgx.Rows
	tx        *collaborationFenceTx
	phase     string
	exhausted bool
	recorded  bool
	fault     error
	count     int
}

func (rows *collaborationFenceRows) Next() bool {
	next := rows.Rows.Next()
	if !next {
		rows.exhausted = true
	} else {
		rows.count++
	}
	return next
}

func (rows *collaborationFenceRows) Err() error {
	err := rows.Rows.Err()
	if err != nil || !rows.exhausted {
		return err
	}
	if rows.recorded {
		return rows.fault
	}
	rows.recorded = true
	probe := rows.tx.probe
	if rows.phase == "reservation_discovery" {
		rows.tx.attempt.discoveries = append(rows.tx.attempt.discoveries, rows.count)
	} else {
		rows.tx.attempt.rechecks = append(rows.tx.attempt.rechecks, rows.count)
	}
	if rows.phase == "reservation_discovery" && rows.count == 0 && probe.drift != nil {
		drift := probe.drift
		probe.drift = nil
		drift()
		probe.triggered = true
	}
	if probe.cut == rows.phase && !probe.triggered {
		probe.triggered = true
		rows.fault = errCollaborationFenceRead
		return rows.fault
	}
	return nil
}

func (tx *collaborationFenceTx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	if strings.Contains(sql, "select request_fingerprint,") && strings.Contains(sql, "from public.record_idempotency_keys") {
		tx.claimStarted = true
	}
	row := tx.Tx.QueryRow(ctx, sql, args...)
	if len(args) != 2 || args[1] != tx.probe.recordID {
		return row
	}
	if strings.Contains(sql, "from public.content_delivery_epochs") && strings.Contains(sql, "for update") {
		return &collaborationFenceRow{Row: row, tx: tx, phase: "epoch_read"}
	}
	if tx.rootLocked && strings.Contains(sql, "select exists(select 1 from public.deletion_fence_leases") {
		return &collaborationFenceRow{Row: row, tx: tx, phase: "lease_live_read"}
	}
	return row
}

type collaborationFenceRow struct {
	pgx.Row
	tx    *collaborationFenceTx
	phase string
}

func (row *collaborationFenceRow) Scan(dest ...any) error {
	if err := row.Row.Scan(dest...); err != nil {
		return err
	}
	if row.phase == "epoch_read" {
		row.tx.epochLocked = true
	}
	if row.tx.probe.cut == row.phase && !row.tx.probe.triggered {
		row.tx.probe.triggered = true
		return errCollaborationFenceRead
	}
	return nil
}

type collaborationFenceSnapshot struct {
	root            bool
	record          postgresCollaborationRecordState
	epoch           int64
	allocation      string
	allocationState string
	idempotency     string
}

func snapshotCollaborationFence(t *testing.T, ctx context.Context, fixture recordPlatformPostgresFixture, command records.RevisionCommitCommand) collaborationFenceSnapshot {
	t.Helper()
	var state collaborationFenceSnapshot
	if err := fixture.db.QueryRow(ctx, `select exists(select 1 from public.records where record_id=$1),
		coalesce((select delivery_epoch from public.content_delivery_epochs where project_id='default' and object_kind='record' and object_id=$1),-1),
		coalesce((select row_to_json(k)::text from public.record_idempotency_keys k where idempotency_key=$2),'')`, command.RecordID, command.Idempotency.Key.Key).Scan(&state.root, &state.epoch, &state.idempotency); err != nil {
		t.Fatalf("read fence snapshot: %v", err)
	}
	if state.root {
		state.record = snapshotPostgresCollaborationRecordState(t, ctx, fixture, command.RecordID)
	} else {
		assertPostgresCollaborationRevisionRolledBack(t, ctx, fixture, command.RecordID, command.Idempotency.Key.Key)
	}
	if command.BirthPermit.AllocationID != "" {
		if err := fixture.db.QueryRow(ctx, `select row_to_json(a)::text, state from record_platform_internal.record_birth_allocations a where allocation_id=$1`, command.BirthPermit.AllocationID).Scan(&state.allocation, &state.allocationState); err != nil {
			t.Fatalf("read prepared birth allocation: %v", err)
		}
	}
	return state
}

func installCollaborationFenceEpochTrigger(t *testing.T, ctx context.Context, fixture recordPlatformPostgresFixture, recordID string) func() {
	t.Helper()
	pool := fixture.openDirectRolePool(t, ctx, fixture.migrator, "collaboration-fence-epoch-trigger", 1)
	for _, sql := range []string{
		`create function public.test_collaboration_fence_epoch_failure() returns trigger language plpgsql as $$ begin raise exception using errcode='55000', message='collaboration epoch initialization fault'; end $$`,
		`create trigger aaa_collaboration_fence_epoch_failure before insert on public.content_delivery_epochs for each row when (new.object_kind='record' and new.object_id=` + "'" + recordID + "'" + `) execute function public.test_collaboration_fence_epoch_failure()`,
		`grant execute on function public.test_collaboration_fence_epoch_failure() to ` + pgx.Identifier{fixture.runtime}.Sanitize(),
	} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatalf("install epoch failure trigger: %v", err)
		}
	}
	return func() {
		if _, err := pool.Exec(ctx, `drop trigger aaa_collaboration_fence_epoch_failure on public.content_delivery_epochs`); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `drop function public.test_collaboration_fence_epoch_failure()`); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPostgresIntegrationCollaborationRevisionFenceAcquisitionRollbackRetryReplay(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	signed := NewImportAttachmentGCBackendFixture(t, ctx, attachments.BackendKindLocal, false)
	seedRevisionMutationDiscoveryUsers(t, ctx, signed)
	fixture := signed.platform
	seedCollaborationRevisionUsers(t, ctx, fixture)
	tests := []struct {
		name string
		flow collaborationCutPointFlow
	}{
		{"reservation_discovery", collaborationCutPointCreate},
		{"reservation_lock", collaborationCutPointRevise},
		{"epoch_initialize", collaborationCutPointCreate},
		{"epoch_read", collaborationCutPointRevise},
		{"lease_lock", collaborationCutPointRestore},
		{"lease_live_read", collaborationCutPointRestore},
		{"reservation_recheck", collaborationCutPointCreate},
		{"reservation_changed_since_discovery", collaborationCutPointRevise},
	}
	for index, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			key := fmt.Sprintf("collaboration-fence-cut-%02d", index)
			_, command := preparePostgresCollaborationCutPointFlow(t, ctx, signed, fmt.Sprintf("rec_pgcollabfence%02d", index), key, tc.flow)
			probe := &collaborationFenceProbe{cut: tc.name, recordID: command.RecordID}
			cleanup := func() {}
			if tc.name == "epoch_initialize" {
				remove := installCollaborationFenceEpochTrigger(t, ctx, fixture, command.RecordID)
				cleanup = func() {
					if remove != nil {
						remove()
						remove = nil
					}
				}
			}
			defer func() { cleanup() }()
			var holder pgx.Tx
			if tc.name == "reservation_lock" {
				if _, err := fixture.db.Exec(ctx, `insert into public.deletion_reservations (
					reservation_id, project_id, object_kind, object_id, deletion_token_commitment, request_fingerprint,
					actor_scope_digest, preview_binding_digest, preview_current_revision_id, preview_lock_version,
					preview_authorization_epoch, preview_content_delivery_epoch, preview_dependency_graph_digest,
					preview_backup_inventory_digest, preview_processor_inventory_digest, adapter_readiness_digest,
					adapter_preview_digest, preview_witness_sequence, preview_witness_entry_hash, state, expires_at
				) values ('drs_fencepreview','default','record',$1,decode(repeat('31',32),'hex'),decode(repeat('32',32),'hex'),
					decode(repeat('33',32),'hex'),decode(repeat('34',32),'hex'),$2,$3,$4,0,decode(repeat('35',32),'hex'),
					decode(repeat('36',32),'hex'),decode(repeat('37',32),'hex'),decode(repeat('38',32),'hex'),
					decode(repeat('39',32),'hex'),1,decode(repeat('3a',32),'hex'),'previewed',transaction_timestamp()+interval '5 minutes')`, command.RecordID, command.BaseRevisionID, int64(command.LockVersion), int64(command.AuthorizationEpoch)); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					_, _ = fixture.db.Exec(context.Background(), `delete from public.deletion_reservations where reservation_id='drs_fencepreview'`)
				})
				var err error
				holder, err = fixture.db.Begin(ctx)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = holder.Rollback(context.Background()) }()
				if _, err := holder.Exec(ctx, `select 1 from public.deletion_reservations where reservation_id='drs_fencepreview' for update`); err != nil {
					t.Fatal(err)
				}
			}
			if tc.name == "lease_lock" {
				if _, err := fixture.db.Exec(ctx, `insert into public.deletion_fence_leases(project_id,object_kind,object_id,owner_id,owner_generation,created_at,expires_at) values ('default','record',$1,'expired_collaboration_owner',1,clock_timestamp()-interval '2 minutes',clock_timestamp()-interval '1 minute')`, command.RecordID); err != nil {
					t.Fatal(err)
				}
				var err error
				holder, err = fixture.db.Begin(ctx)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = holder.Rollback(context.Background()) }()
				if _, err := holder.Exec(ctx, `select 1 from public.deletion_fence_leases where project_id='default' and object_kind='record' and object_id=$1 for update`, command.RecordID); err != nil {
					t.Fatal(err)
				}
			}
			before := snapshotCollaborationFence(t, ctx, fixture, command)
			if tc.flow == collaborationCutPointCreate && (before.root || before.epoch != -1 || before.allocationState != "prepared") {
				t.Fatalf("unexpected initial birth state: %#v", before)
			}
			if tc.name == "reservation_changed_since_discovery" {
				probe.drift = func() {
					signed.SeedCommittedRecordDeletionFence(t, ctx, command.RecordID, before.record.CurrentRevisionID, before.record.LockVersion, before.record.AuthorizationEpoch)
				}
				t.Cleanup(func() {
					_, _ = fixture.db.Exec(context.Background(), `delete from public.deletion_reservations where reservation_id='drs_lossfenced'`)
				})
			}
			faulty := newRevisionMutationAdmittedRepository(t, signed, NewCollaborationRevisionParticipant(NewPostgresCollaborationMembershipReader()))
			begin := faulty.platform.beginTx
			faulty.platform.beginTx = func(ctx context.Context, options pgx.TxOptions) (pgx.Tx, error) {
				tx, err := begin(ctx, options)
				if err != nil {
					return nil, err
				}
				if options.AccessMode == pgx.ReadOnly {
					return tx, nil
				}
				if tc.name == "lease_lock" || tc.name == "reservation_lock" {
					if _, err := tx.Exec(ctx, `set local lock_timeout='250ms'`); err != nil {
						_ = tx.Rollback(ctx)
						return nil, err
					}
				}
				attempt := &collaborationFenceAttempt{}
				if len(probe.attempts) != 0 {
					attempt.priorRolledBack = probe.attempts[len(probe.attempts)-1].rolledBack
				}
				probe.attempts = append(probe.attempts, attempt)
				return &collaborationFenceTx{Tx: tx, probe: probe, attempt: attempt}, nil
			}
			result, err := faulty.CommitRevision(ctx, command)
			if result != (records.RevisionCommitResult{}) {
				t.Fatalf("failed commit returned result: %#v", result)
			}
			switch tc.name {
			case "epoch_initialize":
				var pgErr *pgconn.PgError
				if !errors.As(err, &pgErr) || pgErr.Code != "55000" || pgErr.Message != "collaboration epoch initialization fault" {
					t.Fatalf("epoch initialize error = %v", err)
				}
			case "lease_lock", "reservation_lock":
				var pgErr *pgconn.PgError
				if !errors.As(err, &pgErr) || pgErr.Code != "55P03" || !probe.triggered {
					t.Fatalf("%s error = %v, reached=%t", tc.name, err, probe.triggered)
				}
				if tc.name == "reservation_lock" && (len(probe.attempts) != 1 || !reflect.DeepEqual(probe.attempts[0].discoveries, []int{1}) || !probe.attempts[0].rolledBack) {
					t.Fatalf("reservation lock attempts = %+v", probe.attempts)
				}
			case "reservation_changed_since_discovery":
				if !errors.Is(err, records.ErrRecordDeletionReserved) || !probe.triggered || len(probe.attempts) != 2 {
					t.Fatalf("reservation drift error = %v, attempts=%+v", err, probe.attempts)
				}
				first, second := probe.attempts[0], probe.attempts[1]
				if !reflect.DeepEqual(first.discoveries, []int{0}) || !reflect.DeepEqual(first.rechecks, []int{1}) || !first.rolledBack ||
					!second.priorRolledBack || !reflect.DeepEqual(second.discoveries, []int{1}) || !reflect.DeepEqual(second.rechecks, []int{1}) || !second.rolledBack {
					t.Fatalf("reservation drift attempts = first=%+v second=%+v", first, second)
				}
			default:
				if !errors.Is(err, errCollaborationFenceRead) || !probe.triggered {
					t.Fatalf("%s error = %v, probe=%+v", tc.name, err, probe)
				}
			}
			if tc.name == "reservation_recheck" && (!probe.epochInserted || len(probe.attempts) != 1 || !reflect.DeepEqual(probe.attempts[0].rechecks, []int{0}) || !probe.attempts[0].rolledBack) {
				t.Fatalf("ranked recheck fault did not follow epoch initialization and root lock: attempts=%+v", probe.attempts)
			}
			if after := snapshotCollaborationFence(t, ctx, fixture, command); !reflect.DeepEqual(after, before) {
				t.Fatalf("failed commit changed state: before=%#v after=%#v", before, after)
			}
			assertPostgresCollaborationIdempotencyAbsent(t, ctx, fixture, key)
			cleanup()
			if holder != nil {
				if err := holder.Rollback(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if tc.name == "reservation_changed_since_discovery" || tc.name == "reservation_lock" {
				reservationID := "drs_lossfenced"
				if tc.name == "reservation_lock" {
					reservationID = "drs_fencepreview"
				}
				if _, err := fixture.db.Exec(ctx, `delete from public.deletion_reservations where reservation_id=$1`, reservationID); err != nil {
					t.Fatal(err)
				}
			}
			good := newRevisionMutationAdmittedRepository(t, signed, NewCollaborationRevisionParticipant(NewPostgresCollaborationMembershipReader()))
			first, err := good.CommitRevision(ctx, command)
			if err != nil || !first.Created || first.Replayed {
				t.Fatalf("retry = (%#v, %v)", first, err)
			}
			committed := snapshotCollaborationFence(t, ctx, fixture, command)
			if !committed.root || committed.record.CurrentRevisionID != first.RevisionID || committed.record.RevisionCount != before.record.RevisionCount+1 || committed.epoch < 0 || committed.idempotency == "" {
				t.Fatalf("retry did not commit one revision: before=%#v committed=%#v result=%#v", before, committed, first)
			}
			want := []string{"record_follow_up_changed", "record_owner_changed", "record_participant_changed"}
			switch tc.flow {
			case collaborationCutPointCreate:
				want = append(want, "record_created")
			case collaborationCutPointRevise:
				want = append(want, "record_revised")
			case collaborationCutPointRestore:
				want = append(want, "record_restored")
			}
			assertPostgresCollaborationRevisionFacts(t, ctx, fixture, first, want)
			followers := map[string][3]bool{
				"usr_aaaaaaaaaaaaaaaaaaaaaaaa": {true, false, false},
				"usr_bbbbbbbbbbbbbbbbbbbbbbbb": {false, false, true},
				"usr_cccccccccccccccccccccccc": {false, false, true},
				"usr_dddddddddddddddddddddddd": {false, true, false},
			}
			if tc.flow == collaborationCutPointRestore {
				followers["usr_bbbbbbbbbbbbbbbbbbbbbbbb"] = [3]bool{false, true, false}
				delete(followers, "usr_dddddddddddddddddddddddd")
			}
			if tc.flow != collaborationCutPointCreate {
				followers["usr_eeeeeeeeeeeeeeeeeeeeeeee"] = [3]bool{}
			}
			assertPostgresCollaborationFollowers(t, ctx, fixture, command.RecordID, followers)
			if len(committed.record.Outbox) != len(before.record.Outbox)+3 {
				t.Fatalf("retry did not create three outbox events: before=%#v after=%#v", before.record.Outbox, committed.record.Outbox)
			}
			replay, err := good.CommitRevision(ctx, command)
			if err != nil || !replay.Replayed || !replay.CommittedAt.Equal(first.CommittedAt) {
				t.Fatalf("replay = (%#v, %v), want %#v", replay, err, first)
			}
			replay.Replayed = false
			replay.CommittedAt = first.CommittedAt
			if replay != first {
				t.Fatalf("replay = %#v, want %#v", replay, first)
			}
			if after := snapshotCollaborationFence(t, ctx, fixture, command); !reflect.DeepEqual(after, committed) {
				t.Fatalf("replay changed state: committed=%#v after=%#v", committed, after)
			}
		})
	}
}
