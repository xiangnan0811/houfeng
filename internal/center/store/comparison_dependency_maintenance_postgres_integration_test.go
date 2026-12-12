package store

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"houfeng/internal/center/attachments"
	"houfeng/internal/center/evidence"
	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/records"
	"houfeng/internal/center/vpsassets"
)

// This exercises admitted maintenance against actual native copy certificates.
// The trigger fails only the completion write, after dependency inserts, so a
// failed attempt must roll back the whole candidate transaction.
func TestPostgresIntegrationComparisonMaintenanceCandidateRetries(t *testing.T) {
	ctx := context.Background()
	fixture := NewImportAttachmentGCBackendFixture(t, ctx, attachments.BackendKindLocal, false)
	owner := fixture.platform.db
	vpsRepository := NewPostgresVPSAssetRepository(fixture.Runtime)
	subjects, err := records.NewSubjectAdapterRegistry([]records.SubjectSourceAdapter{
		NewVPSRecordSubjectAdapter(vpsRepository),
		NewMonitoringInstanceRecordSubjectAdapter(NewPostgresMonitoringInstanceRepository(fixture.Runtime)),
		NewTargetRecordSubjectAdapter(NewPostgresTargetRepository(fixture.Runtime)),
	})
	if err != nil {
		t.Fatal(err)
	}
	tombstones, err := NewWitnessedRecordSubjectTombstoneReader("", recordauth.ProjectIDDefault, nil, fixture.Runtime)
	if err != nil {
		t.Fatal(err)
	}
	resolver := NewRecordSubjectReadResolver(subjects, tombstones)
	current := NewPostgresCurrentRecordAuthorizationSource(fixture.Runtime, resolver, fixture.Gate)
	kind, err := evidence.NewComparisonResultKind()
	if err != nil {
		t.Fatal(err)
	}
	registry, err := evidence.NewRegistry([]evidence.Kind{kind})
	if err != nil {
		t.Fatal(err)
	}
	repository, err := NewPostgresEvidenceRepositoryWithReadSources(fixture.Runtime, fixture.Gate, registry, current, resolver, nil)
	if err != nil {
		t.Fatal(err)
	}
	capacity, err := evidence.NewCapacityEnforcer(evidence.DefaultCapacityPolicy(), repository)
	if err != nil {
		t.Fatal(err)
	}
	application, err := evidence.NewService(registry, repository, repository, capacity)
	if err != nil {
		t.Fatal(err)
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	keyDirectory := t.TempDir()
	if err := os.WriteFile(filepath.Join(keyDirectory, "cmp_g2"), key, 0o400); err != nil {
		t.Fatal(err)
	}
	signer, err := evidence.OpenComparisonIntentKeyring(keyDirectory, "cmp_g2", nil)
	if err != nil {
		t.Fatal(err)
	}
	admission, err := evidence.NewComparisonAdmission(64 << 20)
	if err != nil {
		t.Fatal(err)
	}
	application = application.WithFixedComparison(repository, admission, signer)
	recordRepository, err := NewPostgresRecordRepository(fixture.Runtime, fixture.Gate, []records.RevisionParticipant{
		NewRecordAttachmentRevisionParticipant(),
		NewCollaborationRevisionParticipant(NewPostgresCollaborationMembershipReader()),
		NewComparisonRevisionParticipant(signer),
		NewRecordEvidenceRevisionParticipant(), NewRecordSearchRevisionParticipant(),
	}, current, nil)
	if err != nil {
		t.Fatal(err)
	}
	birth, err := recordbirth.NewCoordinator(NewPostgresRecordBirthRepository(fixture.Runtime, fixture.Gate, nil), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	revisions, err := records.NewRevisionService(subjects, current, recordRepository, birth)
	if err != nil {
		t.Fatal(err)
	}
	vps, err := vpsRepository.CreateVPSAsset(ctx, vpsassets.CreateInput{DisplayName: "comparison maintenance source", LifecycleStatus: vpsassets.LifecycleActive, UsageStatus: vpsassets.UsageInUse})
	if err != nil {
		t.Fatal(err)
	}
	actor, err := recordauth.NormalizeActorScope(recordauth.ActorScope{UserID: "usr_aaaaaaaaaaaaaaaaaaaaaaaa", Role: recordauth.RoleProjectAdmin, ProjectID: recordauth.ProjectIDDefault})
	if err != nil {
		t.Fatal(err)
	}
	visibility, err := recordauth.NormalizeVisibilityScope(recordauth.VisibilityScope{Version: recordauth.VisibilityScopeVersionV1, Kind: recordauth.VisibilityKindProject, ProjectID: recordauth.ProjectIDDefault, PolicyVersion: recordauth.PolicyVersionV1, PolicyRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	allocations := make(map[string]recordbirth.Allocation)
	allocate := func(label string) recordbirth.Allocation {
		t.Helper()
		allocation, err := birth.Reserve(ctx, recordbirth.Request{ProjectID: string(actor.ProjectID), ActorID: actor.UserID, ActorScopeDigest: actor.CanonicalHash(), Purpose: recordbirth.PurposeComparison, IdempotencyKey: label, RequestFingerprint: sha256.Sum256([]byte("comparison maintenance:" + label))})
		if err != nil {
			t.Fatal(err)
		}
		allocations[label] = allocation
		return allocation
	}
	save := func(label string, preparation evidence.RevisionPreparation) records.RevisionCommitResult {
		t.Helper()
		fixture.RefreshHeartbeat()
		allocation := allocations[label]
		result, err := revisions.SaveRevision(ctx, records.RevisionSaveRequest{
			Actor: actor, RecordID: allocation.RecordID, Allocation: &allocation,
			Values:            records.CompleteRevisionValues{Title: label, BodyMarkdown: "# " + label + "\n", MarkdownDialectVersion: records.MarkdownDialectVersionV1, RecordType: records.RecordTypeNote, ImpactLevel: "informational", VisibilityScope: visibility},
			SubjectReferences: []records.SubjectReference{storeRecordReference(records.SubjectKindVPS, vps.VPSID)}, EvidencePreparation: preparation,
			ActivityKind: records.DomainActivityRecordCreated, IdempotencyKey: label, IdempotencyOwnerID: "comparison-maintenance", OwnerLeaseDuration: time.Minute, IdempotencyTTL: time.Hour, OutboxTTL: time.Hour,
		})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	create := func(label string) records.RevisionCommitResult {
		t.Helper()
		allocation := allocate(label)
		preparation, err := evidence.NewRevisionPreparation(allocation.RecordID, evidence.RevisionPreparationValues{})
		if err != nil {
			t.Fatal(err)
		}
		return save(label, preparation)
	}
	a, b := create("maintenance-source-a"), create("maintenance-source-b")
	prepare := func(label string, items []evidence.ComparisonFixedItem) evidence.ComparisonSavePreparation {
		t.Helper()
		fixture.RefreshHeartbeat()
		allocation := allocate(label)
		now := time.Now().UTC()
		result, err := application.EvaluateFixedComparison(ctx, evidence.ComparisonEvaluateRequest{Actor: actor, Items: items, BaselineIndex: 0, Alignment: evidence.CoverageActual, RequestedWindow: evidence.TimeWindow{Start: now.Add(-time.Hour), End: now}, Now: now})
		if err != nil || !result.SaveEligibility.Eligible || result.Intent == nil {
			t.Fatalf("evaluate comparison: eligible=%v intent=%v error=%v", result.SaveEligibility.Eligible, result.Intent != nil, err)
		}
		prepared, err := application.PrepareComparisonSave(ctx, evidence.ComparisonSaveRequest{Actor: actor, AllocationID: allocation.AllocationID, RecordID: allocation.RecordID, Token: result.Intent.Token, Now: time.Now().UTC()})
		if err != nil {
			t.Fatal(err)
		}
		preparation, err := evidence.NewRevisionPreparationFromComparisonSave(allocation.RecordID, prepared)
		if err != nil {
			t.Fatal(err)
		}
		save(label, preparation)
		return prepared
	}
	original := prepare("maintenance-original", []evidence.ComparisonFixedItem{
		{Revision: &evidence.ComparisonFixedRevision{RecordID: a.RecordID, RevisionID: a.RevisionID}},
		{Revision: &evidence.ComparisonFixedRevision{RecordID: b.RecordID, RevisionID: b.RevisionID}},
	})
	originalID := original.Result.SnapshotID()
	var copies []string
	for i := range 3 {
		prepared := prepare(fmt.Sprintf("maintenance-copy-%d", i), []evidence.ComparisonFixedItem{
			{SnapshotID: &originalID}, {Revision: &evidence.ComparisonFixedRevision{RecordID: a.RecordID, RevisionID: a.RevisionID}},
		})
		if len(prepared.Copies) != 1 || prepared.Copies[0].CopiedFromSnapshotID() != originalID {
			t.Fatalf("expected one certified original copy, got %#v", prepared.Copies)
		}
		copies = append(copies, prepared.Copies[0].SnapshotID())
	}
	sort.Strings(copies)
	var allIDs []string
	if err := owner.QueryRow(ctx, `select array_agg(snapshot_id order by snapshot_id collate "C") from public.evidence_snapshots where kind=$1`, string(evidence.ComparisonResultV1Key().Kind)).Scan(&allIDs); err != nil {
		t.Fatal(err)
	}
	first := sort.SearchStrings(allIDs, copies[0])
	last := sort.SearchStrings(allIDs, copies[2])
	if first >= len(allIDs) || last >= len(allIDs) || allIDs[first] != copies[0] || allIDs[last] != copies[2] {
		t.Fatalf("copies %q missing from ordered candidates %q", copies, allIDs)
	}
	after := ""
	if first > 0 {
		after = allIDs[first-1]
	}
	limit := uint64(last - first + 1)
	if limit > evidence.MaxMaintenanceBatchSize {
		t.Fatalf("fixture batch exceeds limit: %d", limit)
	}

	// Include PostgreSQL row versions in rollback and replay comparisons so an
	// otherwise identical rewrite cannot be mistaken for an untouched row.
	// The projection without timestamps compares repaired content to its original.
	state := func(id string, timestamps bool) []byte {
		t.Helper()
		var result []byte
		err := owner.QueryRow(ctx, `select jsonb_build_array(
			(select jsonb_agg(case when $2 then to_jsonb(d) || jsonb_build_object('_test_xmin', d.xmin::text) else to_jsonb(d)-'created_at' end order by d.source_record_id collate "C", coalesce(d.source_revision_id,'') collate "C", coalesce(d.source_snapshot_id,'') collate "C") from public.comparison_result_dependencies d where d.result_snapshot_id=$1),
			(select case when $2 then to_jsonb(c) || jsonb_build_object('_test_xmin', c.xmin::text) else to_jsonb(c)-'indexed_at' end from public.comparison_result_dependency_index_completions c where c.result_snapshot_id=$1))`, id, timestamps).Scan(&result)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	baseline := make(map[string][]byte)
	for _, id := range copies {
		baseline[id] = state(id, false)
		var dependencies int
		var digest []byte
		if err := owner.QueryRow(ctx, `select (select count(*) from public.comparison_result_dependencies where result_snapshot_id=$1), (select payload_digest from public.comparison_result_dependency_index_completions where result_snapshot_id=$1)`, id).Scan(&dependencies, &digest); err != nil {
			t.Fatal(err)
		}
		wantDigest := original.Result.Snapshot().Hash()
		if dependencies != 2 || !bytes.Equal(digest, wantDigest[:]) {
			t.Fatalf("copy %s is not certified with the original payload and two dependencies", id)
		}
	}
	// Sequence values survive aborted candidate transactions. Keep the first
	// two transaction IDs so all three possible attempts can be compared.
	if _, err := owner.Exec(ctx, `create sequence public.comparison_maintenance_test_attempts;
		create sequence public.comparison_maintenance_test_first_xid;
		create sequence public.comparison_maintenance_test_second_xid;
		create function public.comparison_maintenance_test_failure() returns trigger language plpgsql security definer set search_path=pg_catalog as $$
		declare n bigint; current_xid bigint;
		begin
		  if new.result_snapshot_id = tg_argv[0] then
		    n := nextval('public.comparison_maintenance_test_attempts'::regclass);
		    current_xid := pg_current_xact_id()::text::bigint;
		    if (n > 1 and current_xid = (select last_value from public.comparison_maintenance_test_first_xid))
		       or (n > 2 and current_xid = (select last_value from public.comparison_maintenance_test_second_xid)) then
		      raise exception using message = 'comparison maintenance reused a transaction', errcode = 'P0001';
		    end if;
		    if n = 1 then
		      perform setval('public.comparison_maintenance_test_first_xid'::regclass, current_xid, true);
		    elsif n = 2 then
		      perform setval('public.comparison_maintenance_test_second_xid'::regclass, current_xid, true);
		    end if;
		    if n <= tg_argv[1]::bigint then
		      raise exception using message = 'comparison maintenance injected failure', errcode = tg_argv[2];
		    end if;
		  end if;
		  return new;
		end $$`); err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []struct {
		name, code         string
		failures, attempts int
		succeeds           bool
	}{
		{"serialization retry succeeds", "40001", 2, 3, true},
		{"serialization retry exhausted", "40001", 3, 3, false},
		{"hard failure", "23514", 1, 1, false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			for index, id := range copies {
				if _, err := owner.Exec(ctx, `delete from public.comparison_result_dependency_index_completions where result_snapshot_id=$1`, id); err != nil {
					t.Fatal(err)
				}
				// Retain the middle candidate's old dependencies: the failed write
				// deletes and reinserts them before the completion trigger fires.
				if index != 1 {
					if _, err := owner.Exec(ctx, `delete from public.comparison_result_dependencies where result_snapshot_id=$1`, id); err != nil {
						t.Fatal(err)
					}
				}
			}
			damaged := make(map[string][]byte)
			for _, id := range copies {
				damaged[id] = state(id, true)
			}
			if _, err := owner.Exec(ctx, `alter sequence public.comparison_maintenance_test_attempts restart with 1;
				alter sequence public.comparison_maintenance_test_first_xid restart with 1;
				alter sequence public.comparison_maintenance_test_second_xid restart with 1`); err != nil {
				t.Fatal(err)
			}
			quotedID := "'" + strings.ReplaceAll(copies[1], "'", "''") + "'"
			trigger := fmt.Sprintf(`create trigger comparison_maintenance_test_failure before insert on public.comparison_result_dependency_index_completions for each row execute function public.comparison_maintenance_test_failure(%s, '%d', '%s')`, quotedID, scenario.failures, scenario.code)
			if _, err := owner.Exec(ctx, trigger); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if _, err := owner.Exec(context.Background(), `drop trigger if exists comparison_maintenance_test_failure on public.comparison_result_dependency_index_completions`); err != nil {
					t.Error(err)
				}
			})
			fixture.RefreshHeartbeat()
			batch, err := repository.BackfillComparisonDependencyIndex(ctx, after, limit)
			var count int64
			var called bool
			if scanErr := owner.QueryRow(ctx, `select last_value, is_called from public.comparison_maintenance_test_attempts`).Scan(&count, &called); scanErr != nil {
				t.Fatal(scanErr)
			}
			if !called || count != int64(scenario.attempts) {
				t.Fatalf("completion attempts = %d (called=%v), want %d", count, called, scenario.attempts)
			}
			if scenario.succeeds {
				want := evidence.ComparisonDependencyIndexBatchResult{Examined: limit, AfterSnapshotID: copies[2]}
				if err != nil || batch != want {
					t.Fatalf("retry batch = (%#v, %v), want %#v", batch, err, want)
				}
				for _, id := range copies {
					if got := state(id, false); !bytes.Equal(got, baseline[id]) {
						t.Fatalf("successful retry batch did not commit candidate %s: %s, want %s", id, got, baseline[id])
					}
				}
			} else {
				var pgErr *pgconn.PgError
				if !errors.As(err, &pgErr) || pgErr.Code != scenario.code || batch != (evidence.ComparisonDependencyIndexBatchResult{}) {
					t.Fatalf("failed batch = (%#v, %v), want zero result and SQLSTATE %s", batch, err, scenario.code)
				}
				if got := state(copies[0], false); !bytes.Equal(got, baseline[copies[0]]) {
					t.Fatalf("earlier candidate not committed: %s; want %s", got, baseline[copies[0]])
				}
				for _, id := range copies[1:] {
					if got := state(id, true); !bytes.Equal(got, damaged[id]) {
						t.Fatalf("failed or later candidate %s changed: %s, want %s", id, got, damaged[id])
					}
				}
			}
			committed := make(map[string][]byte)
			committed[copies[0]] = state(copies[0], true)
			if scenario.succeeds {
				for _, id := range copies[1:] {
					committed[id] = state(id, true)
				}
			}
			if _, err := owner.Exec(ctx, `drop trigger comparison_maintenance_test_failure on public.comparison_result_dependency_index_completions`); err != nil {
				t.Fatal(err)
			}
			fixture.RefreshHeartbeat()
			batch, err = repository.BackfillComparisonDependencyIndex(ctx, after, limit)
			want := evidence.ComparisonDependencyIndexBatchResult{Examined: limit, AfterSnapshotID: copies[2]}
			if err != nil || batch != want {
				t.Fatalf("same-cursor rescan = (%#v, %v), want %#v", batch, err, want)
			}
			for id, before := range committed {
				if got := state(id, true); !bytes.Equal(got, before) {
					t.Fatalf("rescan rewrote committed candidate %s: %s, want %s", id, got, before)
				}
			}
			for _, id := range copies {
				if got := state(id, false); !bytes.Equal(got, baseline[id]) {
					t.Fatalf("repaired copy %s = %s, want original %s", id, got, baseline[id])
				}
			}
		})
	}
}
