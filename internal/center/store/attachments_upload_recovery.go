package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/attachments"
)

// FindPendingS3Upload does not join the original upload or publication: those
// roots can already be gone while the dispatch remains a durable obligation.
func (repository *PostgresAttachmentRepository) FindPendingS3Upload(ctx context.Context, after string) (*attachments.WriteObligation, error) {
	if ctx == nil || repository == nil || repository.beginTx == nil {
		return nil, attachments.ErrInvalidBlobPublicationRequest
	}
	tx, err := repository.beginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, fmt.Errorf("begin S3 upload recovery discovery: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var encoded []byte
	err = tx.QueryRow(ctx, `
		select to_jsonb(o) || jsonb_build_object('sha256', encode(o.sha256_digest, 'hex'),
		                                        'storage_binding', encode(o.storage_binding, 'hex'))
		from public.record_write_obligations o
		where o.project_id = 'default' and o.backend_kind = 's3' and o.origin_kind = 'upload'
		  and o.writer_principal = session_user and o.dispatched_at is not null
		  and o.outcome = 'registered' and o.returned_at is null
		order by case when o.obligation_id > $1 then 0 else 1 end, o.obligation_id
		limit 1`, after).Scan(&encoded)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("discover S3 upload dispatch: %w", err)
	}
	var obligation attachments.WriteObligation
	if err := json.Unmarshal(encoded, &obligation); err != nil {
		return nil, fmt.Errorf("decode S3 upload dispatch: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit S3 upload recovery discovery: %w", err)
	}
	return &obligation, nil
}

// RecordRecoveredS3Upload executes the same command as the original writer.
// The database checks the original principal, writer and dispatch identities.
func (repository *PostgresAttachmentRepository) RecordRecoveredS3Upload(ctx context.Context, request attachments.WriteReturn) (attachments.WriteObligation, error) {
	var obligation attachments.WriteObligation
	if ctx == nil || repository == nil || repository.beginTx == nil {
		return obligation, attachments.ErrInvalidBlobPublicationRequest
	}
	body, err := json.Marshal(request)
	if err != nil {
		return obligation, err
	}
	tx, err := repository.beginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return obligation, fmt.Errorf("begin recovered S3 upload return: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var encoded []byte
	err = tx.QueryRow(ctx, `select to_jsonb(o) || jsonb_build_object('sha256', encode(o.sha256_digest, 'hex'),
		'storage_binding', encode(o.storage_binding, 'hex')) from public.record_write_return($1) o`, body).Scan(&encoded)
	if err != nil {
		return obligation, fmt.Errorf("record recovered S3 upload return: %w", err)
	}
	if err := json.Unmarshal(encoded, &obligation); err != nil {
		return obligation, fmt.Errorf("decode recovered S3 upload return: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return obligation, fmt.Errorf("commit recovered S3 upload return: %w", err)
	}
	return obligation, nil
}
