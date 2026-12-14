package attachments

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"strings"
	"testing"
)

type managedDirectUploadTestBlob struct {
	*routeTestBlob
	failure          error
	preflightFailure error
}

func (blob *managedDirectUploadTestBlob) PreflightUpload(_ context.Context, _ PutRequest, reader io.Reader) (io.Reader, error) {
	if blob.preflightFailure != nil {
		return nil, blob.preflightFailure
	}
	return reader, nil
}

type managedDirectUploadTestRepository struct{ *routeTestRepository }

func (repository *managedDirectUploadTestRepository) RegisterAndDispatchUpload(ctx context.Context, registration WriteRegistration, dispatch WriteDispatch) (WriteObligation, bool, error) {
	obligation, err := repository.RegisterWrite(ctx, registration)
	if err != nil {
		return WriteObligation{}, false, err
	}
	obligation.TemporaryKey = nil
	repository.writes[obligation.ID] = obligation
	obligation, err = repository.DispatchWrite(ctx, dispatch)
	return obligation, false, err
}

func (blob *managedDirectUploadTestBlob) PutUploadDispatch(ctx context.Context, obligation WriteObligation, request PutRequest, reader io.Reader) (ObjectVersion, error) {
	if obligation.DispatchID == nil || obligation.DispatchedAt == nil {
		return ObjectVersion{}, errors.New("missing dispatch")
	}
	if blob.failure != nil {
		return ObjectVersion{}, blob.failure
	}
	return blob.routeTestBlob.Put(ctx, request, reader)
}

func TestManagedS3UploadPreflightFailureDoesNotRegister(t *testing.T) {
	preflightErr := errors.New("storage unavailable")
	blob := &managedDirectUploadTestBlob{routeTestBlob: &routeTestBlob{route: sha256.Sum256([]byte("route"))}, preflightFailure: preflightErr}
	repository := &managedDirectUploadTestRepository{routeTestRepository: &routeTestRepository{localBlobTestRepository: &localBlobTestRepository{writes: make(map[string]WriteObligation)}}}
	writer, err := NewManagedBlobWriter(blob, BackendKindS3, repository)
	if err != nil {
		t.Fatal(err)
	}
	content := "content"
	publicationID := "bpi_test"
	request := WriteRequest{ProjectID: "default", Origin: WriteOrigin{Kind: "upload", ID: "upload", Generation: 1, PublicationID: &publicationID}, Content: PutRequest{ExpectedSHA256: sha256.Sum256([]byte(content)), ExpectedSizeBytes: int64(len(content))}}
	if _, err := writer.Put(context.Background(), request, strings.NewReader(content)); !errors.Is(err, preflightErr) {
		t.Fatalf("preflight error = %v", err)
	}
	if len(repository.writes) != 0 || blob.writes != 0 {
		t.Fatalf("preflight created writes: %#v / %d", repository.writes, blob.writes)
	}
	blob.preflightFailure = nil
	written, err := writer.Put(context.Background(), request, strings.NewReader(content))
	if err != nil || written.ObligationID == "" || blob.writes != 1 {
		t.Fatalf("retry = %+v, %v; writes %d", written, err, blob.writes)
	}
}

func TestManagedS3UploadLeavesAmbiguousDispatchUnreturned(t *testing.T) {
	blob := &managedDirectUploadTestBlob{routeTestBlob: &routeTestBlob{route: sha256.Sum256([]byte("route"))}, failure: errors.New("lost response")}
	repository := &managedDirectUploadTestRepository{routeTestRepository: &routeTestRepository{localBlobTestRepository: &localBlobTestRepository{writes: make(map[string]WriteObligation)}}}
	writer, err := NewManagedBlobWriter(blob, BackendKindS3, repository)
	if err != nil {
		t.Fatal(err)
	}
	content := "content"
	publicationID := "bpi_test"
	request := WriteRequest{ProjectID: "default", Origin: WriteOrigin{Kind: "upload", ID: "upload", Generation: 1, PublicationID: &publicationID}, Content: PutRequest{ExpectedSHA256: sha256.Sum256([]byte(content)), ExpectedSizeBytes: int64(len(content))}}
	if _, err := writer.Put(context.Background(), request, strings.NewReader(content)); !errors.Is(err, ErrWriteOutcomeUnknown) {
		t.Fatalf("Put error = %v", err)
	}
	obligation := repository.writes[repository.lastID]
	if obligation.DispatchedAt == nil || obligation.DispatchID == nil || obligation.ReturnedAt != nil || obligation.Outcome != "registered" {
		t.Fatalf("ambiguous dispatch = %+v", obligation)
	}
	version := "eventual-version"
	returned, err := repository.RecordWriteReturn(context.Background(), WriteReturn{WriteIdentity: WriteIdentity{ObligationID: obligation.ID, WriterInstance: obligation.WriterInstance}, DispatchID: *obligation.DispatchID, Outcome: "materialized", Key: obligation.Key, SHA256: obligation.SHA256, Size: obligation.Size, Version: &version})
	if err != nil || returned.Outcome != "materialized" || returned.Version == nil || *returned.Version != version {
		t.Fatalf("eventual return = %+v, %v", returned, err)
	}
}
