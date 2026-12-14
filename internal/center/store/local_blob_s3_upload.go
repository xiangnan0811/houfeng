package store

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"houfeng/internal/center/attachments"
)

// RegisterAndDispatchUpload commits a keyless S3 upload's registration and
// unique dispatch together. The returned boolean denotes an existing, already
// materialized attempt; the speculative registration is rolled back in that
// case. No physical write is authorized by an error or a reused attempt.
func (repository *PostgresLocalBlobRepository) RegisterAndDispatchUpload(ctx context.Context, registration attachments.WriteRegistration, dispatch attachments.WriteDispatch) (attachments.WriteObligation, bool, error) {
	if ctx == nil || repository == nil || repository.pool == nil || registration.Kind != "upload" || registration.BackendKind != attachments.BackendKindS3 || registration.PublicationID == nil || *registration.PublicationID == "" || registration.StorageBinding == nil || registration.ObligationID == "" || registration.WriterInstance == "" || dispatch.ObligationID != registration.ObligationID || dispatch.WriterInstance != registration.WriterInstance || dispatch.DispatchID == "" || dispatch.AnchorInode != nil || dispatch.AnchorNonce != nil {
		return attachments.WriteObligation{}, false, attachments.ErrInvalidBlobRequest
	}
	registerBody, err := json.Marshal(registration)
	if err != nil {
		return attachments.WriteObligation{}, false, err
	}
	dispatchBody, err := json.Marshal(dispatch)
	if err != nil {
		return attachments.WriteObligation{}, false, err
	}
	tx, err := repository.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return attachments.WriteObligation{}, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := prepareManagedWriteMutation(ctx, tx, registration); err != nil {
		return attachments.WriteObligation{}, false, err
	}
	var registered []byte
	if err := tx.QueryRow(ctx, `select to_jsonb(o)||jsonb_build_object('sha256',encode(o.sha256_digest,'hex'),'storage_binding',encode(o.storage_binding,'hex')) from public.record_write_register($1) o`, registerBody).Scan(&registered); err != nil {
		return attachments.WriteObligation{}, false, mapAtomicUploadWriteError(err)
	}
	// Registration holds the strong quota and blob fence. This separate READ
	// COMMITTED statement sees an earlier registrant that committed while this
	// transaction waited for that fence, including attempts of other writers.
	rows, err := tx.Query(ctx, `select to_jsonb(o)||jsonb_build_object('sha256',encode(o.sha256_digest,'hex'),'storage_binding',encode(o.storage_binding,'hex')),
		coalesce(o.writer_principal=session_user and o.project_id=n.project_id and o.origin_kind='upload'
		and o.origin_id=n.origin_id and o.origin_generation=n.origin_generation
		and o.publication_id=n.publication_id and o.backend_kind='s3'
		and o.storage_binding=n.storage_binding and o.canonical_key=n.canonical_key
		and o.sha256_digest=n.sha256_digest and o.size_bytes=n.size_bytes
		and row(o.record_id,o.record_epoch) is not distinct from row(n.record_id,n.record_epoch)
		and o.outcome='materialized' and o.dispatched_at is not null and o.dispatch_id is not null
		and o.returned_at is not null and o.object_version is not null
		and o.handed_off_at is null and o.cleanup_owner_id is null and o.cleanup_completed_at is null
		and o.operation_id is null and o.temporary_key is null, false)
		from public.record_write_obligations o
		join public.record_write_obligations n on n.obligation_id=$1
		where o.obligation_id<>n.obligation_id and
		 ((o.project_id=n.project_id and o.origin_kind='upload' and o.origin_id=n.origin_id)
		  or o.publication_id=n.publication_id)
		order by o.obligation_id limit 2`, registration.ObligationID)
	if err != nil {
		return attachments.WriteObligation{}, false, err
	}
	var previous []byte
	var reusable bool
	count := 0
	for rows.Next() {
		var encoded []byte
		var matches bool
		if err := rows.Scan(&encoded, &matches); err != nil {
			rows.Close()
			return attachments.WriteObligation{}, false, err
		}
		count++
		if count == 1 {
			previous, reusable = encoded, matches
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return attachments.WriteObligation{}, false, err
	}
	if count != 0 {
		if count != 1 || !reusable {
			return attachments.WriteObligation{}, false, attachments.ErrWriteOutcomeUnknown
		}
		var prior attachments.WriteObligation
		if err := json.Unmarshal(previous, &prior); err != nil {
			return attachments.WriteObligation{}, false, err
		}
		if err := tx.Rollback(ctx); err != nil {
			return attachments.WriteObligation{}, false, errors.Join(attachments.ErrWriteOutcomeUnknown, err)
		}
		return prior, true, nil
	}
	var encoded []byte
	if err := tx.QueryRow(ctx, `select to_jsonb(o)||jsonb_build_object('sha256',encode(o.sha256_digest,'hex'),'storage_binding',encode(o.storage_binding,'hex')) from public.record_write_dispatch($1) o`, dispatchBody).Scan(&encoded); err != nil {
		return attachments.WriteObligation{}, false, mapAtomicUploadWriteError(err)
	}
	var result attachments.WriteObligation
	if err := json.Unmarshal(encoded, &result); err != nil {
		return attachments.WriteObligation{}, false, err
	}
	if commitErr := tx.Commit(ctx); commitErr != nil {
		// Only the still-live caller, which has not sent the PUT, may use an
		// exact committed readback to proceed. A restart cannot repeat this.
		if err := ctx.Err(); err != nil {
			return attachments.WriteObligation{}, false, errors.Join(attachments.ErrWriteOutcomeUnknown, commitErr, err)
		}
		identityBody, err := json.Marshal(dispatch.WriteIdentity)
		if err != nil {
			return attachments.WriteObligation{}, false, errors.Join(attachments.ErrWriteOutcomeUnknown, commitErr, err)
		}
		var recovered []byte
		err = repository.pool.QueryRow(ctx, `select to_jsonb(o)||jsonb_build_object('sha256',encode(o.sha256_digest,'hex'),'storage_binding',encode(o.storage_binding,'hex'))
			from public.record_write_resolve($1) o
			where o.registration_command=$2 and o.dispatch_id=$3::uuid and o.dispatched_at is not null
			and o.outcome='registered' and o.returned_at is null and o.object_version is null
			and o.handed_off_at is null and o.cleanup_owner_id is null and o.cleanup_completed_at is null
			and o.operation_id is null and o.published_at is null
			and (to_jsonb(o)||jsonb_build_object('sha256',encode(o.sha256_digest,'hex'),'storage_binding',encode(o.storage_binding,'hex')))=$4::jsonb`,
			identityBody, registerBody, dispatch.DispatchID, string(encoded)).Scan(&recovered)
		if err != nil || ctx.Err() != nil {
			return attachments.WriteObligation{}, false, errors.Join(attachments.ErrWriteOutcomeUnknown, commitErr, err, ctx.Err())
		}
		if err := json.Unmarshal(recovered, &result); err != nil {
			return attachments.WriteObligation{}, false, errors.Join(attachments.ErrWriteOutcomeUnknown, commitErr, err)
		}
	}
	return result, false, nil
}

func mapAtomicUploadWriteError(err error) error {
	var postgresError *pgconn.PgError
	if errors.As(err, &postgresError) && postgresError.Code == "55000" && postgresError.Message == "blob key has active cleanup responsibility" {
		return errors.Join(attachments.ErrBlobGCProtected, err)
	}
	return err
}
