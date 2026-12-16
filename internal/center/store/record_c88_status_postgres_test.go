package store

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recorddeletion"
	"houfeng/internal/center/recordplatform"
)

// checkC88OperationStatus uses the admitted runtime repository at each
// checkpoint. The fixture's independent read also verifies the expected
// issuer/worker result, including the terminal receipt after restore.
func checkC88OperationStatus(t *testing.T, ctx context.Context, f *ClientCapabilityFixture, actor recordauth.ActorScope, expected recorddeletion.DeletionOperation) {
	t.Helper()

	var observed recorddeletion.DeletionOperation
	var version, reservationVersion, fence, ledgerSequence, releaseEpoch int64
	var initiator, reason, state string
	var ledgerHash, receipt []byte
	err := f.Data.platform.db.QueryRow(ctx, `
		select o.deletion_contract_version, r.deletion_contract_version,
		       o.operation_id, o.reservation_id, o.project_id, r.object_kind, r.object_id,
		       o.actor_id, o.reason_code, o.operation_state, r.fence_epoch,
		       coalesce(o.ledger_sequence, 0), coalesce(o.ledger_entry_hash, ''::bytea),
		       coalesce(o.release_epoch, 0), coalesce(o.receipt_digest, ''::bytea)
		from public.record_purge_operations o
		join public.deletion_reservations r on r.reservation_id=o.reservation_id and r.project_id=o.project_id
		where o.operation_id=$1 and o.project_id=$2`, expected.OperationID, expected.Object.ProjectID).Scan(
		&version, &reservationVersion, &observed.OperationID, &observed.ReservationID,
		&observed.Object.ProjectID, &observed.Object.ObjectKind, &observed.Object.ObjectID,
		&initiator, &reason, &state, &fence, &ledgerSequence, &ledgerHash, &releaseEpoch, &receipt,
	)
	if err != nil {
		t.Errorf("independent C88 status projection read failed (error type %T)", err)
	} else {
		observed.ContractVersion = recorddeletion.DeletionContractV2
		observed.ReasonCode = recorddeletion.DeletionReasonCode(reason)
		observed.State = recorddeletion.DeletionState(state)
		observed.FenceEpoch = recordplatform.ContentEpoch(fence)
		if len(receipt) == len(observed.ReceiptDigest) {
			copy(observed.ReceiptDigest[:], receipt)
		}
		receiptValid := len(receipt) == 0 && expected.State == recorddeletion.DeletionStateOnlinePurging ||
			len(receipt) == len(expected.ReceiptDigest) && bytes.Equal(receipt, expected.ReceiptDigest[:]) && expected.State == recorddeletion.DeletionStateOnlinePurged
		if version != int64(recorddeletion.DeletionContractV2) || reservationVersion != version || fence <= 0 ||
			ledgerSequence != 0 || len(ledgerHash) != 0 || releaseEpoch != 0 || !receiptValid ||
			initiator != actor.UserID || observed != expected || observed.Validate() != nil {
			t.Error("independent C88 operation, initiator, or receipt did not match the expected V2 projection")
		}
	}

	repository := NewPostgresRecordDeletionRepository(f.Data.Runtime, f.Data.Gate)
	status, err := repository.ResolveOperationStatus(ctx, recordplatform.ProjectID(expected.Object.ProjectID), expected.OperationID)
	if err != nil {
		t.Errorf("runtime C88 operation status failed (error type %T, status unavailable=%t)", err, errors.Is(err, recorddeletion.ErrDeletionStatusUnavailable))
	} else if status.Validate() != nil || status.Operation != expected || status.InitiatorActorID != actor.UserID {
		t.Error("runtime C88 operation status did not match the expected operation and initiator")
	}

	// A syntactically valid but absent operation must fail closed, rather than
	// returning an empty or fabricated status projection.
	const missingOperationID = "rpo_c88statusmissing01"
	var exists bool
	if err := f.Data.platform.db.QueryRow(ctx, `select exists(select 1 from public.record_purge_operations where operation_id=$1)`, missingOperationID).Scan(&exists); err != nil {
		t.Errorf("independent missing status check failed (error type %T)", err)
	} else if exists {
		t.Error("missing status fixture unexpectedly exists")
	} else {
		missing, err := repository.ResolveOperationStatus(ctx, recordplatform.ProjectID(expected.Object.ProjectID), missingOperationID)
		if !errors.Is(err, recorddeletion.ErrDeletionStatusUnavailable) || missing != (recorddeletion.DeletionOperationStatus{}) {
			t.Errorf("runtime missing operation status did not fail closed (error type %T, status unavailable=%t)", err, errors.Is(err, recorddeletion.ErrDeletionStatusUnavailable))
		}
	}
}
