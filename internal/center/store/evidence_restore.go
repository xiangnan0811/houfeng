package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/evidence"
	"houfeng/internal/center/evidence/adapters"
	"houfeng/internal/center/recordidentity"
)

var ErrRestoredOrphanPayload = errors.New("invalid restored orphan payload")

// RecoverRestoredEvidence validates the physical restore and repairs provable
// comparison indexes within the caller's private, authorized transaction. The
// caller must roll back on error; the locks remain held until transaction end.
// An incomplete comparison index preserves all payloads and returns false.
func RecoverRestoredEvidence(ctx context.Context, tx pgx.Tx) (bool, error) {
	if ctx == nil || tx == nil {
		return false, ErrInvalidEvidencePersistence
	}
	var isolation string
	if err := tx.QueryRow(ctx, `show transaction_isolation`).Scan(&isolation); err != nil {
		return false, err
	}
	if isolation != "read committed" {
		return false, fmt.Errorf("evidence restore requires read committed: %w", ErrInvalidEvidencePersistence)
	}
	// Include the owner and revision tables: references and FK ownership must not
	// change between inventory and GC, even if a writer bypasses normal routes.
	if _, err := tx.Exec(ctx, `lock table public.records, public.record_revisions,
		public.evidence_payloads, public.evidence_snapshots, public.evidence_capture_intents,
		public.record_revision_evidence, public.evidence_copy_lineage,
		public.comparison_result_dependencies, public.comparison_result_dependency_index_completions,
		public.evidence_payload_gc_receipts in share row exclusive mode nowait`); err != nil {
		return false, fmt.Errorf("lock restored evidence: %w", err)
	}
	if err := validateRestoredEvidenceRelations(ctx, tx); err != nil {
		return false, err
	}
	if err := validateRestoredCaptureIntents(ctx, tx); err != nil {
		return false, err
	}
	if err := validateRestoredGCReceipts(ctx, tx); err != nil {
		return false, err
	}
	orphans, err := inventoryRestoredEvidenceOrphans(ctx, tx)
	if err != nil {
		return false, err
	}
	ids, err := restoredEvidenceSnapshotIDs(ctx, tx)
	if err != nil {
		return false, err
	}
	var comparisons []string
	for _, id := range ids {
		var row persistedEvidenceSnapshotRow
		if err := scanPersistedEvidenceSnapshotRow(tx.QueryRow(ctx, fullEvidenceSnapshotReadSQL, id), &row, true); err != nil {
			return false, fmt.Errorf("read restored snapshot %s: %w", id, err)
		}
		persisted, err := decodePersistedEvidenceSnapshot(row, true)
		if err != nil {
			return false, fmt.Errorf("invalid restored snapshot %s: %w", id, err)
		}
		descriptor, err := adapters.RecoveryDescriptor(persisted.envelope.Key)
		if err != nil {
			return false, fmt.Errorf("unknown restored snapshot kind %s: %w", id, err)
		}
		snapshot, err := evidence.RestoreCanonicalSnapshot(descriptor, persisted.envelope, persisted.canonicalPayload)
		if err != nil {
			return false, fmt.Errorf("invalid canonical restored snapshot %s: %w", id, err)
		}
		if persisted.envelope.Key == evidence.ComparisonResultV1Key() {
			items, err := evidence.ExtractComparisonDependencyItems(snapshot)
			if err != nil {
				return false, fmt.Errorf("invalid restored comparison %s: %w", id, err)
			}
			var claimed, hasDependencies bool
			if err := tx.QueryRow(ctx, `select exists(select 1 from public.comparison_result_dependency_index_completions where result_snapshot_id=$1), exists(select 1 from public.comparison_result_dependencies where result_snapshot_id=$1)`, id).Scan(&claimed, &hasDependencies); err != nil {
				return false, err
			}
			_, complete, err := readCertifiedComparisonDependencies(ctx, tx, id, snapshot.Hash(), items)
			if err != nil {
				return false, err
			}
			if (claimed && !complete) || (!claimed && hasDependencies) {
				return false, fmt.Errorf("invalid comparison certificate %s: %w", id, ErrEvidencePersistenceConflict)
			}
			comparisons = append(comparisons, id)
		}
	}
	if err := validateRestoredComparisonProvenance(ctx, tx, comparisons); err != nil {
		return false, err
	}
	// A later parent can certify a copy encountered in an earlier pass.
	pending := comparisons
	for len(pending) != 0 {
		next := make([]string, 0, len(pending))
		for _, id := range pending {
			complete, err := backfillPersistedComparisonResultWithWriter(ctx, tx, id, writeRestoredComparisonIndex)
			if err != nil {
				return false, fmt.Errorf("backfill restored comparison %s: %w", id, err)
			}
			if !complete {
				next = append(next, id)
			}
		}
		if len(next) == len(pending) {
			break
		}
		pending = next
	}
	if err := validateRestoredComparisonProvenance(ctx, tx, comparisons); err != nil {
		return false, err
	}
	// Independently inspect the actual set after repair, including every result.
	_, err = readComparisonDeletionDecision(ctx, tx, nil)
	if errors.Is(err, evidence.ErrComparisonDependencyIndexIncomplete) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := collectRestoredEvidenceOrphans(ctx, tx, orphans); err != nil {
		return false, err
	}
	return true, nil
}

func restoredEvidenceSnapshotIDs(ctx context.Context, tx pgx.Tx) ([]string, error) {
	rows, err := tx.Query(ctx, `select snapshot_id from public.evidence_snapshots order by snapshot_id collate "C"`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func validateRestoredEvidenceRelations(ctx context.Context, tx pgx.Tx) error {
	var bad bool
	err := tx.QueryRow(ctx, `select
		exists(select 1 from public.evidence_snapshots s left join public.records r on r.record_id=s.record_id left join public.evidence_payloads p on p.payload_digest=s.payload_digest where r.record_id is null or p.payload_digest is null)
		or exists(select 1 from public.record_revision_evidence x left join public.record_revisions r on r.record_id=x.record_id and r.revision_id=x.revision_id left join public.evidence_snapshots s on s.record_id=x.record_id and s.snapshot_id=x.snapshot_id where r.revision_id is null or s.snapshot_id is null or x.ordinal<0 or x.revision_id !~ '^rrv_[a-z0-9]{1,64}$' or octet_length(x.caption)>1024 or x.reference_role not in ('evidence','context','decision_support'))
		or exists(select 1 from (select ordinal, row_number() over (partition by record_id,revision_id order by ordinal)-1 as expected from public.record_revision_evidence) x where ordinal<>expected)
		or exists(select 1 from public.evidence_copy_lineage l left join public.evidence_snapshots s on s.snapshot_id=l.snapshot_id left join public.evidence_snapshots source on source.snapshot_id=l.copied_from_snapshot_id where s.snapshot_id is null or l.copied_from_snapshot_id !~ '^evs_[a-z0-9]{1,64}$' or l.snapshot_id=l.copied_from_snapshot_id or l.copy_reason<>$1 or (source.snapshot_id is not null and (source.payload_digest,source.kind,source.schema_version) is distinct from (s.payload_digest,s.kind,s.schema_version)))
		or exists(select 1 from public.comparison_result_dependencies d left join public.evidence_snapshots s on s.snapshot_id=d.result_snapshot_id where s.snapshot_id is null or s.kind<>'comparison.result' or s.schema_version<>1 or d.project_id<>'default')
		or exists(select 1 from public.comparison_result_dependency_index_completions c left join public.evidence_snapshots s on s.snapshot_id=c.result_snapshot_id where s.snapshot_id is null or s.kind<>'comparison.result' or s.schema_version<>1 or c.project_id<>'default')`, evidence.ComparisonCopyReason).Scan(&bad)
	if err != nil {
		return fmt.Errorf("inventory restored evidence relations: %w", err)
	}
	if bad {
		return fmt.Errorf("invalid restored evidence relations: %w", ErrEvidencePersistenceConflict)
	}
	return nil
}

// A completion preserves provenance when origins have been purged. When an
// origin survives, however, its actual owner and content must agree with the
// certified tuple; surviving certified copy origins must agree tuple for tuple.
func validateRestoredComparisonProvenance(ctx context.Context, tx pgx.Tx, ids []string) error {
	for _, id := range ids {
		snapshot, _, valid, err := loadComparisonCanonicalSnapshot(ctx, tx, id)
		if err != nil {
			return err
		}
		if !valid {
			return ErrEvidencePersistenceConflict
		}
		items, err := evidence.ExtractComparisonDependencyItems(snapshot)
		if err != nil {
			return ErrEvidencePersistenceConflict
		}
		dependencies, complete, err := readCertifiedComparisonDependencies(ctx, tx, id, snapshot.Hash(), items)
		if err != nil {
			return err
		}
		if !complete {
			continue
		}
		for _, item := range items {
			for _, dependency := range dependencies {
				if item.OriginalSnapshotID != dependency.SourceSnapshotID || item.RevisionID != dependency.SourceRevisionID || (item.RecordID != "" && item.RecordID != dependency.SourceRecordID) {
					continue
				}
				if item.OriginalSnapshotID != "" {
					key, err := evidence.ParseKindKey(item.Kind)
					if err != nil {
						return ErrEvidencePersistenceConflict
					}
					var bad bool
					if err := tx.QueryRow(ctx, `select exists(select 1 from public.evidence_snapshots where snapshot_id=$1 and (record_id<>$2 or kind<>$3 or schema_version<>$4 or payload_digest<>decode($5,'hex') or canonical_hash<>decode($5,'hex')))`, item.OriginalSnapshotID, dependency.SourceRecordID, string(key.Kind), int64(key.SchemaVersion), item.Hash).Scan(&bad); err != nil {
						return err
					}
					if bad {
						return ErrEvidencePersistenceConflict
					}
				}
				if dependency.SourceRevisionID != "" {
					var bad bool
					if err := tx.QueryRow(ctx, `select exists(select 1 from public.record_revisions where revision_id=$1 and record_id<>$2)`, dependency.SourceRevisionID, dependency.SourceRecordID).Scan(&bad); err != nil {
						return err
					}
					if bad {
						return ErrEvidencePersistenceConflict
					}
				}
			}
		}
		var origin string
		err = tx.QueryRow(ctx, `select copied_from_snapshot_id from public.evidence_copy_lineage where snapshot_id=$1`, id).Scan(&origin)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		originDependencies, originComplete, err := readCertifiedComparisonDependencies(ctx, tx, origin, snapshot.Hash(), items)
		if err != nil {
			return err
		}
		if originComplete && !reflect.DeepEqual(dependencies, originDependencies) {
			return ErrEvidencePersistenceConflict
		}
	}
	return nil
}

func validateRestoredCaptureIntents(ctx context.Context, tx pgx.Tx) error {
	rows, err := tx.Query(ctx, `select record_id,kind,schema_version,preview_digest,source_digest,selection,preview,snapshot_id,estimated_size_bytes,created_at,valid_until,intent_id,coalesce(birth_allocation_id,'') from public.evidence_capture_intents order by intent_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var recordID, kind, snapshotID, intentID, allocation string
		var version, size int64
		var previewDigest, sourceDigest, selectionJSON, previewJSON []byte
		var created, until time.Time
		if err := rows.Scan(&recordID, &kind, &version, &previewDigest, &sourceDigest, &selectionJSON, &previewJSON, &snapshotID, &size, &created, &until, &intentID, &allocation); err != nil {
			return err
		}
		if !recordidentity.IsValid(recordID) || version < 1 || version > int64(^uint16(0)) || len(previewDigest) != sha256.Size || len(sourceDigest) != sha256.Size || size < 1 || uint64(size) > evidence.MaxCanonicalPayloadBytes || !evidencePostgresTimestampExact(created) || !evidencePostgresTimestampExact(until) {
			return ErrEvidencePersistenceConflict
		}
		key := evidence.KindKey{Kind: evidence.KindName(kind), SchemaVersion: evidence.SchemaVersion(version)}
		if _, err := adapters.RecoveryDescriptor(key); err != nil {
			return fmt.Errorf("unknown restored intent kind: %w", err)
		}
		var selection evidence.Selection
		var preview evidence.Preview
		if json.Unmarshal(selectionJSON, &selection) != nil || json.Unmarshal(previewJSON, &preview) != nil || !equalEvidenceJSON(selectionJSON, selection) || !equalEvidenceJSON(previewJSON, preview) {
			return ErrEvidencePersistenceConflict
		}
		computedDigest, err := evidence.CapturePreviewDigest(preview)
		if err != nil || !bytes.Equal(computedDigest[:], previewDigest) {
			return ErrEvidencePersistenceConflict
		}
		intent := evidence.Intent{ID: intentID, Key: key, Selection: selection, ValidUntil: until.UTC()}
		copy(intent.PreviewDigest[:], previewDigest)
		normalIntent, normalPreview := normalizeEvidenceCaptureIntentTimestamps(intent, preview)
		binding := evidence.CaptureIntentBinding{AllocationID: allocation, RecordID: recordID, SnapshotID: snapshotID, Intent: intent, Preview: preview}
		if !reflect.DeepEqual(intent, normalIntent) || !reflect.DeepEqual(preview, normalPreview) || !evidenceCaptureIntentTimestampsExact(intent, preview) || binding.Validate() != nil || !bytes.Equal(sourceDigest, preview.SourceDigest[:]) || size != int64(preview.EstimatedCanonicalBytes) || !created.Equal(preview.PreviewedAt) || !until.Equal(preview.ValidUntil) {
			return ErrEvidencePersistenceConflict
		}
	}
	return rows.Err()
}

func validateRestoredGCReceipts(ctx context.Context, tx pgx.Tx) error {
	rows, err := tx.Query(ctx, `select payload_version_digest,receipt_digest,deleted_at from public.evidence_payload_gc_receipts`)
	if err != nil {
		return err
	}
	defer rows.Close()
	versions := make(map[[sha256.Size]byte]struct{})
	for rows.Next() {
		var version, receipt []byte
		var deleted time.Time
		if err := rows.Scan(&version, &receipt, &deleted); err != nil {
			return err
		}
		if len(version) != sha256.Size || len(receipt) != sha256.Size || !evidencePostgresTimestampExact(deleted) {
			return ErrEvidencePersistenceConflict
		}
		var digest [sha256.Size]byte
		copy(digest[:], version)
		expected := evidencePayloadGCReceiptDigest(digest, deleted)
		if !bytes.Equal(receipt, expected[:]) {
			return ErrEvidencePersistenceConflict
		}
		versions[digest] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	rows, err = tx.Query(ctx, `select payload_digest,payload_encoding,canonical_size_bytes,compressed_size_bytes,created_at from public.evidence_payloads`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var digest []byte
		var encoding string
		var size, compressedSize int64
		var created time.Time
		if err := rows.Scan(&digest, &encoding, &size, &compressedSize, &created); err != nil {
			return err
		}
		if len(digest) != sha256.Size || size < 1 || compressedSize < 1 || !evidencePostgresTimestampExact(created) {
			return ErrEvidencePersistenceConflict
		}
		var payloadDigest [sha256.Size]byte
		copy(payloadDigest[:], digest)
		version := evidencePayloadVersionDigest(payloadDigest, encoding, uint64(size), uint64(compressedSize), created)
		if _, found := versions[version]; found {
			return ErrEvidencePersistenceConflict
		}
	}
	return rows.Err()
}

// This writer is confined to the already-authorized private restore. The
// shared traversal has checked the certified parent, copy route and contents;
// unlike the live command, it does not require a runtime principal or live
// source records, which can legitimately have been purged before the backup.
func writeRestoredComparisonIndex(ctx context.Context, tx pgx.Tx, recordID, snapshotID string, snapshot evidence.CanonicalSnapshot, dependencies []evidence.ComparisonDependency, inheritedFrom string) error {
	for _, d := range dependencies {
		if _, err := tx.Exec(ctx, `insert into public.comparison_result_dependencies(result_snapshot_id,source_record_id,source_revision_id,source_snapshot_id) values ($1,$2,nullif($3,''),nullif($4,''))`, snapshotID, d.SourceRecordID, d.SourceRevisionID, d.SourceSnapshotID); err != nil {
			return err
		}
	}
	digest := snapshot.Hash()
	_, err := tx.Exec(ctx, `insert into public.comparison_result_dependency_index_completions(result_snapshot_id,payload_digest) values ($1,$2)`, snapshotID, digest[:])
	return err
}

type restoredEvidenceOrphan struct{ digest, version [sha256.Size]byte }

func inventoryRestoredEvidenceOrphans(ctx context.Context, tx pgx.Tx) ([]restoredEvidenceOrphan, error) {
	rows, err := tx.Query(ctx, `select payload_digest,payload_encoding,canonical_size_bytes,compressed_size_bytes,compressed_payload,created_at from public.evidence_payloads p where not exists(select 1 from public.evidence_snapshots s where s.payload_digest=p.payload_digest) order by payload_digest`)
	if err != nil {
		return nil, err
	}
	var candidates []restoredEvidenceOrphan
	for rows.Next() {
		var raw, compressed []byte
		var encoding string
		var size, compressedSize int64
		var created time.Time
		if err := rows.Scan(&raw, &encoding, &size, &compressedSize, &compressed, &created); err != nil {
			rows.Close()
			return nil, err
		}
		if len(raw) != sha256.Size || encoding != EvidencePayloadEncodingCanonicalJSONGzipV1 || !evidencePostgresTimestampExact(created) {
			rows.Close()
			return nil, ErrEvidencePersistenceConflict
		}
		var item restoredEvidenceOrphan
		copy(item.digest[:], raw)
		canonical, err := decodeEvidencePayloadBytes(compressed, size, compressedSize, item.digest)
		if err != nil {
			rows.Close()
			return nil, fmt.Errorf("%w: %w", ErrRestoredOrphanPayload, err)
		}
		var header struct {
			Kind          evidence.KindName      `json:"kind"`
			SchemaVersion evidence.SchemaVersion `json:"schema_version"`
		}
		if json.Unmarshal(canonical, &header) != nil {
			rows.Close()
			return nil, ErrEvidencePersistenceConflict
		}
		descriptor, err := adapters.RecoveryDescriptor(evidence.KindKey{Kind: header.Kind, SchemaVersion: header.SchemaVersion})
		if err != nil {
			rows.Close()
			return nil, err
		}
		if _, err := evidence.DecodeCanonicalPayload(descriptor, canonical); err != nil {
			rows.Close()
			return nil, err
		}
		item.version = evidencePayloadVersionDigest(item.digest, encoding, uint64(size), uint64(compressedSize), created)
		candidates = append(candidates, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	return candidates, nil
}

func collectRestoredEvidenceOrphans(ctx context.Context, tx pgx.Tx, candidates []restoredEvidenceOrphan) error {
	for _, item := range candidates {
		tag, err := tx.Exec(ctx, `delete from public.evidence_payloads where payload_digest=$1`, item.digest[:])
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrEvidencePersistenceConflict
		}
		var deleted time.Time
		if err := tx.QueryRow(ctx, `select transaction_timestamp()`).Scan(&deleted); err != nil {
			return err
		}
		receipt := evidencePayloadGCReceiptDigest(item.version, deleted)
		if _, err := tx.Exec(ctx, `insert into public.evidence_payload_gc_receipts(payload_version_digest,receipt_digest,deleted_at) values($1,$2,$3)`, item.version[:], receipt[:], deleted); err != nil {
			return err
		}
	}
	return nil
}
