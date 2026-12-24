package store

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"testing"

	"houfeng/internal/center/evidence"
	storemigrate "houfeng/internal/center/store/migrate"
)

// Captured from composeRecoveryOrphanPayload with each toolchain. Never
// regenerate the expected streams using the reader under test.
const restoreCanonical = `{"canonicalization_version":1,"kind":"monitoring.host","schema_version":1,"payload":{"requested_start":"2026-08-12T07:00:00Z"}}`

var restoreGzip = map[string]string{
	"go1.26.2": "H4sIAAAAAAAC/1TKsQ6CQAwG4Hf5ZzCFQU2fw8mFNHcXaYRW76qJEt7d2f3bkMTcNMmiXwl1m96lNnUDDx3uahmM1U3Dq9rtMHsLdGhpLqv82Yd8FpcM3lDL81ValDy1kBpgjDQeezr3w3ihExMx0RX7/gsAAP//vXGmaH8AAAA=",
	"go1.27.5": "H4sIAAAAAAAC/1TKsQ6CQAwG4Hf5ZzCFQU2fw8mFNHcXaYRW76qJEt7d2f3bkMTcNMmiXwl1m96lNnUDDx3uahmM1U3Dq9rtMHsLdGhpLqv82Yd8FpcM3lDL81ValDy1kBpgjDQeezr3w3ihExMx0RX7/hsAvXGmaH8AAAA=",
}

func TestEvidenceGzipCompatibility(t *testing.T) {
	raw := []byte(restoreCanonical)
	digest := evidence.CanonicalPayloadDigest(raw)
	empty, err := deterministicEvidenceGzip(nil)
	if err != nil {
		t.Fatal(err)
	}
	for version, encoded := range restoreGzip {
		t.Run(version, func(t *testing.T) {
			z, err := base64.StdEncoding.DecodeString(encoded)
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := decodeEvidencePayloadBytes(z, int64(len(raw)), int64(len(z)), digest)
			if err != nil || !bytes.Equal(decoded, raw) {
				t.Fatalf("valid historical evidence rejected: %v", err)
			}
			flip := func(i int) []byte { bad := bytes.Clone(z); bad[i] ^= 1; return bad }
			for name, bad := range map[string][]byte{
				"magic": flip(0), "header flags": flip(3), "mtime": flip(4), "level": flip(8), "OS": flip(9),
				"truncated": z[:len(z)-1], "CRC": flip(len(z) - 8), "ISIZE": flip(len(z) - 4), "body": flip(20),
				"suffix": append(bytes.Clone(z), 0), "empty second member": append(bytes.Clone(z), empty...),
				"split members": func() []byte {
					a, e := deterministicEvidenceGzip(raw[:40])
					if e != nil {
						t.Fatal(e)
					}
					b, e := deterministicEvidenceGzip(raw[40:])
					if e != nil {
						t.Fatal(e)
					}
					return append(a, b...)
				}(),
			} {
				if _, err := decodeEvidencePayloadBytes(bad, int64(len(raw)), int64(len(bad)), digest); !errors.Is(err, ErrEvidencePersistenceConflict) {
					t.Errorf("%s accepted: %v", name, err)
				}
			}
			for _, size := range []int64{0, int64(len(raw) - 1), int64(len(raw) + 1), int64(evidence.MaxCanonicalPayloadBytes) + 1} {
				if _, err := decodeEvidencePayloadBytes(z, size, int64(len(z)), digest); !errors.Is(err, ErrEvidencePersistenceConflict) {
					t.Errorf("accepted canonical size %d", size)
				}
			}
			if _, err := decodeEvidencePayloadBytes(z, int64(len(raw)), int64(len(z)-1), digest); !errors.Is(err, ErrEvidencePersistenceConflict) {
				t.Fatal("accepted incorrect stored length")
			}
			if _, err := decodeEvidencePayloadBytes(z, int64(len(raw)), int64(len(z)), evidence.CanonicalPayloadDigest([]byte("other"))); !errors.Is(err, ErrEvidencePersistenceConflict) {
				t.Fatal("accepted incorrect digest")
			}
		})
	}
}

func TestPostgresIntegrationRestoredEvidenceGzipVersions(t *testing.T) {
	ctx := context.Background()
	f := newRecordPlatformPostgresBaseFixture(t, ctx)
	owner := f.openDirectRolePool(t, ctx, f.migrator, "evidence-gzip", 1)
	if _, err := storemigrate.ConvergeAppACLCurrent(ctx, owner, f.runtime, f.admin, f.deletionWorker); err != nil {
		t.Fatal(err)
	}
	raw := []byte(restoreCanonical)
	digest := evidence.CanonicalPayloadDigest(raw)
	for version, encoded := range restoreGzip {
		t.Run(version, func(t *testing.T) {
			z, err := base64.StdEncoding.DecodeString(encoded)
			if err != nil {
				t.Fatal(err)
			}
			tx, err := owner.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			if _, err := tx.Exec(ctx, `insert into public.evidence_payloads(payload_digest,canonical_size_bytes,compressed_size_bytes,compressed_payload) values($1,$2,$3,$4)`, digest[:], len(raw), len(z), z); err != nil {
				t.Fatal(err)
			}
			if complete, err := RecoverRestoredEvidence(ctx, tx); err != nil || !complete {
				t.Fatalf("orphan recovery: %v, %v", complete, err)
			}
			var remain bool
			if err := tx.QueryRow(ctx, `select exists(select 1 from public.evidence_payloads where payload_digest=$1)`, digest[:]).Scan(&remain); err != nil || remain {
				t.Fatalf("valid orphan not swept: %v", err)
			}
		})
	}
}
