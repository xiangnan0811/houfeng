package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/attachments"
)

var _ attachments.AttachmentRecoveryRepository = (*PostgresAttachmentRepository)(nil)

func (repository *PostgresAttachmentRepository) EnumerateAttachmentInventory(
	ctx context.Context,
) (attachments.AttachmentRecoveryInventory, error) {
	if ctx == nil || repository == nil || repository.beginTx == nil {
		return attachments.AttachmentRecoveryInventory{}, attachments.ErrInvalidRecoveryRequest
	}
	tx, err := repository.beginTx(ctx, pgx.TxOptions{
		IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return attachments.AttachmentRecoveryInventory{}, fmt.Errorf("begin attachment recovery inventory: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	inventory, err := readAttachmentRecoveryInventory(ctx, tx)
	if err != nil {
		return attachments.AttachmentRecoveryInventory{}, err
	}
	if err := inventory.Validate(); err != nil {
		return attachments.AttachmentRecoveryInventory{}, fmt.Errorf(
			"%w: persisted inventory", attachments.ErrRecoveryContractFailure,
		)
	}
	if err := tx.Commit(ctx); err != nil {
		return attachments.AttachmentRecoveryInventory{}, fmt.Errorf("commit attachment recovery inventory: %w", err)
	}
	return inventory, nil
}

func (repository *PostgresAttachmentRepository) CreateAttachmentRecoveryPin(
	ctx context.Context,
	command attachments.CreateBlobGCPinCommand,
) (attachments.BlobProtection, error) {
	return repository.CreateBlobGCPin(ctx, command)
}

func (repository *PostgresAttachmentRepository) ReleaseAttachmentRecoveryPin(
	ctx context.Context,
	command attachments.ReleaseBlobGCPinCommand,
) (attachments.BlobProtection, error) {
	return repository.ReleaseBlobGCPin(ctx, command)
}

func (repository *PostgresAttachmentRepository) VerifyRestoredAttachmentBlob(
	ctx context.Context,
	object attachments.BlobObject,
) error {
	if ctx == nil || repository == nil || repository.beginTx == nil || object.Validate() != nil {
		return attachments.ErrInvalidRecoveryRequest
	}
	tx, err := repository.beginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return fmt.Errorf("begin restored attachment Blob verification: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var digest []byte
	var version string
	var sizeBytes int64
	var backendKind attachments.BackendKind
	var namespaceID string
	err = tx.QueryRow(ctx, `
		select sha256_digest, object_version, size_bytes, backend_kind, coalesce(namespace_id::text, '')
		from public.blob_objects
		where blob_key = $1`, object.Key,
	).Scan(&digest, &version, &sizeBytes, &backendKind, &namespaceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return attachments.ErrRestoredBlobMismatch
	}
	if err != nil {
		return fmt.Errorf("read restored attachment Blob metadata: %w", err)
	}
	if len(digest) != sha256.Size || version != object.ObjectVersion || sizeBytes != object.SizeBytes ||
		backendKind != object.BackendKind || namespaceID != object.NamespaceID || !bytes.Equal(digest, object.SHA256[:]) {
		return attachments.ErrRestoredBlobMismatch
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit restored attachment Blob verification: %w", err)
	}
	return nil
}

func readAttachmentRecoveryInventory(
	ctx context.Context,
	tx attachmentTx,
) (attachments.AttachmentRecoveryInventory, error) {
	var blobKeys, blobVersions, blobBackends, blobNamespaces []string
	var blobDigests [][]byte
	var blobSizes []int64
	if err := tx.QueryRow(ctx, `
		select coalesce(array_agg(blob_key order by blob_key collate "C", object_version collate "C"), array[]::text[]),
		       coalesce(array_agg(object_version order by blob_key collate "C", object_version collate "C"), array[]::text[]),
		       coalesce(array_agg(sha256_digest order by blob_key collate "C", object_version collate "C"), array[]::bytea[]),
		       coalesce(array_agg(size_bytes order by blob_key collate "C", object_version collate "C"), array[]::bigint[]),
		       coalesce(array_agg(backend_kind order by blob_key collate "C", object_version collate "C"), array[]::text[]),
		       coalesce(array_agg(coalesce(namespace_id::text, '') order by blob_key collate "C", object_version collate "C"), array[]::text[])
		from public.blob_objects`,
	).Scan(&blobKeys, &blobVersions, &blobDigests, &blobSizes, &blobBackends, &blobNamespaces); err != nil {
		return attachments.AttachmentRecoveryInventory{}, fmt.Errorf("enumerate attachment recovery Blobs: %w", err)
	}
	if len(blobKeys) != len(blobVersions) || len(blobKeys) != len(blobDigests) ||
		len(blobKeys) != len(blobSizes) || len(blobKeys) != len(blobBackends) || len(blobKeys) != len(blobNamespaces) {
		return attachments.AttachmentRecoveryInventory{}, fmt.Errorf(
			"%w: inconsistent Blob inventory", attachments.ErrRecoveryContractFailure,
		)
	}

	inventory := attachments.AttachmentRecoveryInventory{
		Blobs:           make([]attachments.BlobObject, len(blobKeys)),
		UploadIDs:       make([]string, 0),
		ProcessorJobIDs: make([]string, 0),
		WorkspaceIDs:    make([]string, 0),
	}
	for index := range blobKeys {
		if len(blobDigests[index]) != sha256.Size {
			return attachments.AttachmentRecoveryInventory{}, fmt.Errorf(
				"%w: invalid Blob digest", attachments.ErrRecoveryContractFailure,
			)
		}
		inventory.Blobs[index] = attachments.BlobObject{
			Key:           blobKeys[index],
			ObjectVersion: blobVersions[index],
			SizeBytes:     blobSizes[index],
			BackendKind:   attachments.BackendKind(blobBackends[index]),
			NamespaceID:   blobNamespaces[index],
		}
		copy(inventory.Blobs[index].SHA256[:], blobDigests[index])
	}

	if err := tx.QueryRow(ctx, `
		select coalesce((select array_agg(upload_id order by upload_id collate "C")
		                 from public.attachment_uploads), array[]::text[]),
		       coalesce((select array_agg(processor_job_id order by processor_job_id collate "C")
		                 from public.attachment_processor_jobs), array[]::text[]),
		       coalesce((select array_agg(workspace_id order by workspace_id collate "C")
		                 from public.content_processor_workspaces), array[]::text[])`,
	).Scan(&inventory.UploadIDs, &inventory.ProcessorJobIDs, &inventory.WorkspaceIDs); err != nil {
		return attachments.AttachmentRecoveryInventory{}, fmt.Errorf("enumerate attachment recovery partials: %w", err)
	}
	var localRows []byte
	if err := tx.QueryRow(ctx, `select public.local_blob_recovery_inventory()`).Scan(&localRows); err != nil {
		return attachments.AttachmentRecoveryInventory{}, fmt.Errorf("enumerate local recovery responsibilities: %w", err)
	}
	if err := json.Unmarshal(localRows, &inventory.LocalDB); err != nil {
		return attachments.AttachmentRecoveryInventory{}, fmt.Errorf("decode local recovery responsibilities: %w", err)
	}
	if inventory.LocalDB != nil {
		// The published SQL uses the database collation for table names; the
		// recovery contract requires bytewise ordering on every database.
		slices.SortFunc(inventory.LocalDB.Tables, func(left, right attachments.LocalRecoveryTableSnapshot) int {
			return strings.Compare(left.Name, right.Name)
		})
	}
	return inventory, nil
}
