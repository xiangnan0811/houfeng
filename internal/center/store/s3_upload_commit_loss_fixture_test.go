package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"testing"
	"time"

	"houfeng/internal/center/attachments"
)

// ExerciseS3UploadCommitLoss drives the public upload path through a writer
// whose PostgreSQL connection is faulted by the calling integration test.
func ExerciseS3UploadCommitLoss(t *testing.T, ctx context.Context, fixture *ClientCapabilityFixture, writer attachments.BlobWriter, expectSuccess bool, puts func() (uint64, uint64)) {
	t.Helper()
	const draftID, uploadID, attachmentID = "rdf_s3commitloss", "aup_s3commitloss", "att_s3commitloss"
	service, actor, _ := centerS3UploadService(t, fixture, draftID, nil, nil, writer)
	content := []byte("origin upload across lost database commit response")
	_, err := service.CreateUpload(ctx, centerS3UploadRequest(actor, draftID, uploadID, attachmentID, content, time.Now().UTC().Add(time.Hour)))
	if err != nil {
		t.Fatalf("create upload: %v", err)
	}
	canonicalBefore, temporaryBefore := puts()
	result, err := service.PutContent(ctx, attachments.PutUploadContentRequest{Actor: actor, DraftID: draftID, UploadID: uploadID, ExpectedSHA256: sha256.Sum256(content), Content: bytes.NewReader(content)})
	canonicalAfter, temporaryAfter := puts()
	if expectSuccess {
		if err != nil {
			t.Fatalf("upload after exact readback: %v", err)
		}
		if canonicalAfter-canonicalBefore != 1 || temporaryAfter != temporaryBefore {
			t.Fatalf("PUT counts canonical=%d temporary=%d", canonicalAfter-canonicalBefore, temporaryAfter-temporaryBefore)
		}
		assertCenterUploadResponsibility(t, ctx, fixture, uploadID, result.Object)
		return
	}
	if !errors.Is(err, attachments.ErrWriteOutcomeUnknown) {
		t.Fatalf("unavailable readback error = %v", err)
	}
	if canonicalAfter != canonicalBefore || temporaryAfter != temporaryBefore {
		t.Fatalf("unresolved commit sent PUT: canonical=%d temporary=%d", canonicalAfter-canonicalBefore, temporaryAfter-temporaryBefore)
	}
	_, retryErr := service.PutContent(ctx, attachments.PutUploadContentRequest{Actor: actor, DraftID: draftID, UploadID: uploadID, ExpectedSHA256: sha256.Sum256(content), Content: bytes.NewReader(content)})
	if !errors.Is(retryErr, attachments.ErrWriteOutcomeUnknown) {
		t.Fatalf("retry of unresolved dispatch = %v", retryErr)
	}
	canonicalAfter, temporaryAfter = puts()
	if canonicalAfter != canonicalBefore || temporaryAfter != temporaryBefore {
		t.Fatal("retry resent unresolved dispatch")
	}
	var attempts, unresolved int
	if err := fixture.Data.Runtime.QueryRow(ctx, `select count(*), count(*) filter (where dispatched_at is not null and returned_at is null and outcome='registered') from public.record_write_obligations where origin_kind='upload' and origin_id=$1`, uploadID).Scan(&attempts, &unresolved); err != nil || attempts != 1 || unresolved != 1 {
		t.Fatalf("durable attempts=%d unresolved=%d error=%v", attempts, unresolved, err)
	}
}
