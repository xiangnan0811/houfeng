package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"houfeng/internal/center/evidence"
	storemigrate "houfeng/internal/center/store/migrate"
)

func TestPostgresIntegrationRestoredEvidenceReceiptContradictions(t *testing.T) {
	ctx := context.Background()
	fixture := newRecordPlatformPostgresBaseFixture(t, ctx)
	owner := fixture.openDirectRolePool(t, ctx, fixture.migrator, "evidence-restore-receipt", 1)
	if _, err := storemigrate.ConvergeAppACLCurrent(ctx, owner, fixture.runtime, fixture.admin, fixture.deletionWorker); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	window := evidence.TimeWindow{Start: now.Add(-time.Hour), End: now}
	subject := evidence.ComparisonSubjectRef{Kind: "monitoring_instance", ID: "mi_0123456789abcdef"}
	payload := comparisonHistoricalSnapshot(t, window, subject, subject)
	comparison := storeComparisonResultSnapshot(t)
	seedEvidencePayloadAt(t, ctx, fixture, payload, now)
	seedEvidencePayloadAt(t, ctx, fixture, comparison, now)
	compressed, err := deterministicEvidenceGzip(payload.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	version := evidencePayloadVersionDigest(payload.Hash(), EvidencePayloadEncodingCanonicalJSONGzipV1, payload.Size(), uint64(len(compressed)), now)
	receipt := evidencePayloadGCReceiptDigest(version, now)
	for _, scenario := range []string{"incomplete comparison", "shared referenced payload"} {
		t.Run(scenario, func(t *testing.T) {
			tx, err := fixture.db.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			if _, err := tx.Exec(ctx, `set local session_replication_role=replica`); err != nil {
				t.Fatal(err)
			}
			const first = "rec2_0123456789abcdef0123456789abcdef"
			const second = "rec2_1123456789abcdef0123456789abcdef"
			if _, err := tx.Exec(ctx, `insert into public.records(record_id) values($1),($2)`, first, second); err != nil {
				t.Fatal(err)
			}
			if scenario == "incomplete comparison" {
				if err := insertEvidenceSnapshotRow(ctx, tx, first, "evs_incomplete", comparison); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := insertEvidenceSnapshotRow(ctx, tx, first, "evs_sharedfirst", payload); err != nil {
					t.Fatal(err)
				}
				if err := insertEvidenceSnapshotRow(ctx, tx, second, "evs_sharedsecond", payload); err != nil {
					t.Fatal(err)
				}
			}
			complete, err := RecoverRestoredEvidence(ctx, tx)
			if err != nil || complete != (scenario == "shared referenced payload") {
				t.Fatalf("baseline recovery = %t, %v", complete, err)
			}
			if _, err := tx.Exec(ctx, `insert into public.evidence_payload_gc_receipts(payload_version_digest,receipt_digest,deleted_at) values($1,$2,$3)`, version[:], receipt[:], now); err != nil {
				t.Fatal(err)
			}
			if _, err := RecoverRestoredEvidence(ctx, tx); err == nil {
				t.Fatal("accepted a live payload with its exact-version deletion receipt")
			}
		})
	}
}

func TestPostgresIntegrationRestoredEvidenceCapturePreviewDigest(t *testing.T) {
	ctx := context.Background()
	fixture := newRecordPlatformPostgresBaseFixture(t, ctx)
	owner := fixture.openDirectRolePool(t, ctx, fixture.migrator, "evidence-restore-preview", 1)
	if _, err := storemigrate.ConvergeAppACLCurrent(ctx, owner, fixture.runtime, fixture.admin, fixture.deletionWorker); err != nil {
		t.Fatal(err)
	}
	intent, preview := storeEvidenceIntentFixture()
	digest, err := evidence.CapturePreviewDigest(preview)
	if err != nil {
		t.Fatal(err)
	}
	selectionJSON, err := json.Marshal(intent.Selection)
	if err != nil {
		t.Fatal(err)
	}
	previewJSON, err := json.Marshal(preview)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := fixture.db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `set local session_replication_role=replica`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `insert into public.evidence_capture_intents(intent_id,record_id,kind,schema_version,preview_digest,source_digest,selection,preview,snapshot_id,estimated_size_bytes,created_at,valid_until) values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, intent.ID, "rec2_0123456789abcdef0123456789abcdef", string(intent.Key.Kind), int64(intent.Key.SchemaVersion), digest[:], preview.SourceDigest[:], selectionJSON, previewJSON, "evs_restoreintent", int64(preview.EstimatedCanonicalBytes), preview.PreviewedAt, preview.ValidUntil); err != nil {
		t.Fatal(err)
	}
	if complete, err := RecoverRestoredEvidence(ctx, tx); err != nil || !complete {
		t.Fatalf("valid capture preview = %t, %v", complete, err)
	}
	bad := digest
	bad[0] ^= 0xff
	if _, err := tx.Exec(ctx, `update public.evidence_capture_intents set preview_digest=$1 where intent_id=$2`, bad[:], intent.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := RecoverRestoredEvidence(ctx, tx); err == nil {
		t.Fatal("accepted a nonzero preview digest that does not match the persisted preview")
	}
}

func TestPostgresIntegrationRestoredEvidenceCopyLineageReason(t *testing.T) {
	ctx := context.Background()
	fixture := newRecordPlatformPostgresBaseFixture(t, ctx)
	owner := fixture.openDirectRolePool(t, ctx, fixture.migrator, "evidence-restore-lineage", 1)
	if _, err := storemigrate.ConvergeAppACLCurrent(ctx, owner, fixture.runtime, fixture.admin, fixture.deletionWorker); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	window := evidence.TimeWindow{Start: now.Add(-time.Hour), End: now}
	subject := evidence.ComparisonSubjectRef{Kind: "monitoring_instance", ID: "mi_0123456789abcdef"}
	ordinary := comparisonHistoricalSnapshot(t, window, subject, subject)
	comparison := storeComparisonResultSnapshot(t)
	orphan := comparisonHistoricalSnapshot(t, evidence.TimeWindow{Start: window.Start.Add(-time.Hour), End: window.End.Add(-time.Hour)}, subject, subject)
	for _, snapshot := range []evidence.CanonicalSnapshot{ordinary, comparison, orphan} {
		seedEvidencePayloadAt(t, ctx, fixture, snapshot, now)
	}
	for _, kind := range []struct {
		name     string
		snapshot evidence.CanonicalSnapshot
		complete bool
	}{{"ordinary", ordinary, true}, {"uncertified comparison", comparison, false}} {
		for _, originPresent := range []bool{false, true} {
			for _, reason := range []string{evidence.ComparisonCopyReason, "", "damaged reason"} {
				t.Run(fmt.Sprintf("%s/origin-present=%t/reason=%q", kind.name, originPresent, reason), func(t *testing.T) {
					tx, err := fixture.db.Begin(ctx)
					if err != nil {
						t.Fatal(err)
					}
					defer tx.Rollback(ctx)
					if _, err := tx.Exec(ctx, `set local session_replication_role=replica`); err != nil {
						t.Fatal(err)
					}
					const copyOwner = "rec2_0123456789abcdef0123456789abcdef"
					const originOwner = "rec2_1123456789abcdef0123456789abcdef"
					if _, err := tx.Exec(ctx, `insert into public.records(record_id) values($1),($2)`, copyOwner, originOwner); err != nil {
						t.Fatal(err)
					}
					if err := insertEvidenceSnapshotRow(ctx, tx, copyOwner, "evs_lineagecopy", kind.snapshot); err != nil {
						t.Fatal(err)
					}
					if originPresent {
						if err := insertEvidenceSnapshotRow(ctx, tx, originOwner, "evs_lineageorigin", kind.snapshot); err != nil {
							t.Fatal(err)
						}
					}
					if _, err := tx.Exec(ctx, `insert into public.evidence_copy_lineage(snapshot_id,copied_from_snapshot_id,copy_reason) values('evs_lineagecopy','evs_lineageorigin',$1)`, reason); err != nil {
						t.Fatal(err)
					}
					complete, err := RecoverRestoredEvidence(ctx, tx)
					if reason != evidence.ComparisonCopyReason {
						if !errors.Is(err, ErrEvidencePersistenceConflict) {
							t.Fatalf("invalid lineage = %t, %v; want persistence conflict", complete, err)
						}
					} else if err != nil || complete != kind.complete {
						t.Fatalf("valid lineage = %t, %v; want complete=%t", complete, err, kind.complete)
					}
					var exists bool
					digest := orphan.Hash()
					if err := tx.QueryRow(ctx, `select exists(select 1 from public.evidence_payloads where payload_digest=$1)`, digest[:]).Scan(&exists); err != nil {
						t.Fatal(err)
					}
					if want := reason != evidence.ComparisonCopyReason || !kind.complete; exists != want {
						t.Fatalf("orphan preserved = %t, want %t", exists, want)
					}
				})
			}
		}
	}
}

func TestPostgresIntegrationRestoredEvidenceInheritedCertificate(t *testing.T) {
	ctx := context.Background()
	fixture := newRecordPlatformPostgresBaseFixture(t, ctx)
	owner := fixture.openDirectRolePool(t, ctx, fixture.migrator, "evidence-restore-inherited", 1)
	if _, err := storemigrate.ConvergeAppACLCurrent(ctx, owner, fixture.runtime, fixture.admin, fixture.deletionWorker); err != nil {
		t.Fatal(err)
	}
	snapshot := storeComparisonResultSnapshot(t)
	seedEvidencePayloadAt(t, ctx, fixture, snapshot, time.Now().UTC().Truncate(time.Second))
	tx, err := fixture.db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `set local session_replication_role=replica`); err != nil {
		t.Fatal(err)
	}
	const originOwner = "rec2_0123456789abcdef0123456789abcdef"
	const copyOwner = "rec2_1123456789abcdef0123456789abcdef"
	const firstOwner = "rec2_2123456789abcdef0123456789abcdef"
	const otherOwner = "rec2_3123456789abcdef0123456789abcdef"
	if _, err := tx.Exec(ctx, `insert into public.records(record_id) values($1),($2),($3),($4)`, originOwner, copyOwner, firstOwner, otherOwner); err != nil {
		t.Fatal(err)
	}
	if err := insertEvidenceSnapshotRow(ctx, tx, originOwner, "evs_originresult", snapshot); err != nil {
		t.Fatal(err)
	}
	if err := insertEvidenceSnapshotRow(ctx, tx, copyOwner, "evs_copyresult", snapshot); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `insert into public.evidence_copy_lineage(snapshot_id,copied_from_snapshot_id,copy_reason) values('evs_copyresult','evs_originresult',$1)`, evidence.ComparisonCopyReason); err != nil {
		t.Fatal(err)
	}
	digest := snapshot.Hash()
	for _, id := range []string{"evs_originresult", "evs_copyresult"} {
		if _, err := tx.Exec(ctx, `insert into public.comparison_result_dependency_index_completions(result_snapshot_id,payload_digest) values($1,$2)`, id, digest[:]); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `insert into public.comparison_result_dependencies(result_snapshot_id,source_record_id,source_snapshot_id) values($1,$2,'evs_comparisonsource'),($1,$3,'evs_comparisonother')`, id, firstOwner, otherOwner); err != nil {
			t.Fatal(err)
		}
	}
	if complete, err := RecoverRestoredEvidence(ctx, tx); err != nil || !complete {
		t.Fatalf("matching certified copy with purged sources = %t, %v", complete, err)
	}
	if _, err := tx.Exec(ctx, `update public.evidence_copy_lineage set copy_reason='' where snapshot_id='evs_copyresult'`); err != nil {
		t.Fatal(err)
	}
	if _, err := RecoverRestoredEvidence(ctx, tx); err == nil {
		t.Fatal("accepted a certified copy with an invalid lineage reason")
	}
	if _, err := tx.Exec(ctx, `update public.evidence_copy_lineage set copy_reason=$1 where snapshot_id='evs_copyresult'`, evidence.ComparisonCopyReason); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `update public.comparison_result_dependencies set source_record_id=$1 where result_snapshot_id='evs_copyresult' and source_snapshot_id='evs_comparisonsource'`, copyOwner); err != nil {
		t.Fatal(err)
	}
	if _, err := RecoverRestoredEvidence(ctx, tx); err == nil {
		t.Fatal("accepted inherited tuples that disagree with their surviving certified origin")
	}
	if _, err := tx.Exec(ctx, `update public.evidence_copy_lineage set copy_reason='' where snapshot_id='evs_copyresult'`); err != nil {
		t.Fatal(err)
	}
	if _, err := RecoverRestoredEvidence(ctx, tx); err == nil {
		t.Fatal("accepted incorrect inherited tuples with an invalid lineage reason")
	}
}
