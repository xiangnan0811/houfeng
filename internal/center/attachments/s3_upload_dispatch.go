package attachments

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/minio/minio-go/v7"
)

const (
	s3UploadObligationMetadata = "X-Amz-Meta-Houfeng-Obligation"
	s3UploadDispatchMetadata   = "X-Amz-Meta-Houfeng-Dispatch"
)

// PreflightUpload validates the complete payload and storage destination before
// a durable write obligation is registered.
func (store *S3BlobStore) PreflightUpload(ctx context.Context, request PutRequest, reader io.Reader) (io.Reader, error) {
	if ctx == nil || store == nil || store.client == nil || nilUploadServiceDependency(reader) || request.Validate() != nil || request.TemporaryKey != "" {
		return nil, ErrInvalidBlobRequest
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if prepared, ok := reader.(*preparedS3Upload); ok {
		if prepared.store != store || prepared.request != request || int64(prepared.reader.Len()) != request.ExpectedSizeBytes {
			return nil, ErrInvalidBlobRequest
		}
		return prepared, nil
	}
	payload, err := verifiedS3UploadReader(reader, request)
	if err != nil {
		return nil, err
	}
	if err := store.verifyBucketContract(ctx); err != nil {
		return nil, err
	}
	if err := store.ensureDigestPublicationState(ctx, "sha256/"+hexDigest(request.ExpectedSHA256)); err != nil {
		return nil, err
	}
	return &preparedS3Upload{reader: payload, request: request, store: store}, nil
}

type preparedS3Upload struct {
	reader  *bytes.Reader
	request PutRequest
	store   *S3BlobStore
}

func (prepared *preparedS3Upload) Read(p []byte) (int, error) { return prepared.reader.Read(p) }

// PutUploadDispatch publishes one already-dispatched origin upload without a
// temporary object. Any uncertain result remains available for exact recovery.
func (store *S3BlobStore) PutUploadDispatch(ctx context.Context, obligation WriteObligation, request PutRequest, reader io.Reader) (ObjectVersion, error) {
	if ctx == nil || nilUploadServiceDependency(reader) || request.Validate() != nil || request.TemporaryKey != "" {
		return ObjectVersion{}, ErrInvalidBlobRequest
	}
	digest, err := store.validateUploadDispatch(obligation)
	if err != nil || digest != request.ExpectedSHA256 || obligation.Size != request.ExpectedSizeBytes {
		return ObjectVersion{}, errors.Join(ErrInvalidBlobRequest, err)
	}
	prepared, ok := reader.(*preparedS3Upload)
	if !ok || prepared.store != store || prepared.request != request {
		preflight, err := store.PreflightUpload(ctx, request, reader)
		if err != nil {
			return ObjectVersion{}, err
		}
		prepared = preflight.(*preparedS3Upload)
	}
	if int64(prepared.reader.Len()) != request.ExpectedSizeBytes {
		return ObjectVersion{}, ErrInvalidBlobRequest
	}
	payload := prepared.reader
	options := s3BlobPutOptions(request)
	options.UserMetadata["houfeng-obligation"] = obligation.ID
	options.UserMetadata["houfeng-dispatch"] = *obligation.DispatchID
	options.SetMatchETagExcept("*")
	// minio-go v7.2.1 wraps its input in a seekable hook even when the input
	// is not seekable. Its retry loop seeks before every attempt. Permit its
	// initial seek only, so no second HTTP PUT can be issued.
	upload, putErr := store.client.PutObject(ctx, store.bucket, obligation.Key,
		&singleS3UploadReader{reader: payload}, request.ExpectedSizeBytes, options)
	if putErr != nil {
		recoveryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), managedBlobFinalizationTimeout)
		defer cancel()
		if version, err := store.ResolveUploadDispatch(recoveryCtx, obligation); err == nil {
			return version, nil
		}
		// A definite precondition failure proves that this conditional PUT did
		// not create a version; an independently verified existing digest may
		// be used for normal deduplication.
		if response := minio.ToErrorResponse(putErr); response.StatusCode == http.StatusPreconditionFailed || response.Code == "PreconditionFailed" {
			if version, err := store.existingDigestVersion(recoveryCtx, obligation.Key, request); err == nil {
				return version, nil
			}
		}
		return ObjectVersion{}, fmt.Errorf("conditionally upload S3 Blob: %w", putErr)
	}
	version, err := store.ResolveUploadDispatch(ctx, obligation)
	if err != nil {
		return ObjectVersion{}, err
	}
	if validS3BlobVersionID(upload.VersionID) && version.VersionID != upload.VersionID {
		return ObjectVersion{}, ErrBlobVersionMismatch
	}
	return version, nil
}

// ResolveUploadDispatch proves that the current exact version was created by
// this dispatch. It does not infer success from absence or matching bytes alone.
func (store *S3BlobStore) ResolveUploadDispatch(ctx context.Context, obligation WriteObligation) (ObjectVersion, error) {
	if ctx == nil {
		return ObjectVersion{}, ErrInvalidBlobRequest
	}
	digest, err := store.validateUploadDispatch(obligation)
	if err != nil {
		return ObjectVersion{}, err
	}
	if err := store.verifyBucketContract(ctx); err != nil {
		return ObjectVersion{}, err
	}
	current, err := store.client.StatObject(ctx, store.bucket, obligation.Key, minio.StatObjectOptions{})
	if err != nil {
		return ObjectVersion{}, fmt.Errorf("stat S3 upload dispatch: %w", store.mapS3BlobReadError(ctx, err))
	}
	if current.IsDeleteMarker || !validS3BlobVersionID(current.VersionID) ||
		current.Metadata.Get(s3UploadObligationMetadata) != obligation.ID ||
		current.Metadata.Get(s3UploadDispatchMetadata) != *obligation.DispatchID {
		return ObjectVersion{}, ErrBlobConflict
	}
	version := ObjectVersion{Key: obligation.Key, VersionID: current.VersionID, SHA256: digest, SizeBytes: obligation.Size}
	if err := store.verifyExactVersion(ctx, version, true); err != nil {
		return ObjectVersion{}, fmt.Errorf("verify S3 upload dispatch: %w", err)
	}
	// Verify the marker on the exact version as well as the initial current
	// lookup, so a current-version change cannot substitute another identity.
	exact, err := store.client.StatObject(ctx, store.bucket, obligation.Key, minio.StatObjectOptions{VersionID: version.VersionID})
	if err != nil {
		return ObjectVersion{}, fmt.Errorf("stat exact S3 upload dispatch: %w", store.mapS3BlobReadError(ctx, err))
	}
	if exact.IsDeleteMarker || exact.VersionID != version.VersionID ||
		exact.Metadata.Get(s3UploadObligationMetadata) != obligation.ID ||
		exact.Metadata.Get(s3UploadDispatchMetadata) != *obligation.DispatchID {
		return ObjectVersion{}, ErrBlobConflict
	}
	return version, nil
}

func (store *S3BlobStore) validateUploadDispatch(obligation WriteObligation) ([sha256.Size]byte, error) {
	var digest [sha256.Size]byte
	if store == nil || store.client == nil || obligation.BackendKind != BackendKindS3 ||
		obligation.ID == "" || obligation.DispatchID == nil || *obligation.DispatchID == "" ||
		obligation.DispatchedAt == nil || obligation.StorageBinding == nil || obligation.TemporaryKey != nil ||
		obligation.Size <= 0 {
		return digest, ErrInvalidBlobRequest
	}
	route, err := store.GCStorageIdentity()
	if err != nil || *obligation.StorageBinding != hex.EncodeToString(route[:]) {
		return digest, errors.Join(ErrInvalidBlobStoreConfig, err)
	}
	if len(obligation.SHA256) != sha256.Size*2 {
		return digest, ErrInvalidBlobRequest
	}
	decoded, err := hex.DecodeString(obligation.SHA256)
	if err != nil || len(decoded) != len(digest) {
		return digest, ErrInvalidBlobRequest
	}
	copy(digest[:], decoded)
	if obligation.SHA256 != hexDigest(digest) || obligation.Key != "sha256/"+obligation.SHA256 {
		return digest, ErrInvalidBlobRequest
	}
	return digest, nil
}

func verifiedS3UploadReader(reader io.Reader, request PutRequest) (*bytes.Reader, error) {
	var payload *bytes.Reader
	if existing, ok := reader.(*bytes.Reader); ok {
		// Copy the reader state, not the service-owned verified payload.
		copyReader := *existing
		payload = &copyReader
	} else {
		data, err := io.ReadAll(io.LimitReader(reader, request.ExpectedSizeBytes+1))
		if err != nil {
			return nil, err
		}
		payload = bytes.NewReader(data)
	}
	if int64(payload.Len()) != request.ExpectedSizeBytes {
		return nil, ErrBlobSizeMismatch
	}
	check := *payload
	hash := sha256.New()
	if _, err := io.Copy(hash, &check); err != nil {
		return nil, err
	}
	var actual [sha256.Size]byte
	copy(actual[:], hash.Sum(nil))
	if actual != request.ExpectedSHA256 {
		return nil, ErrBlobHashMismatch
	}
	return payload, nil
}

type singleS3UploadReader struct {
	reader  *bytes.Reader
	started bool
}

func (reader *singleS3UploadReader) Read(p []byte) (int, error) { return reader.reader.Read(p) }

func (reader *singleS3UploadReader) Seek(offset int64, whence int) (int64, error) {
	if reader.started || offset != 0 || whence != io.SeekStart {
		return 0, errors.New("S3 upload dispatch cannot be replayed")
	}
	reader.started = true
	return 0, nil
}
