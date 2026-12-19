package sourceretirement

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"math"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// RecoveryCapture is a W2 cutpoint for one verified final-transfer archive.
// Witness is authenticated against the configured physical W2 on every read.
type RecoveryCapture struct {
	CaptureID           string
	Generation          uint64
	DeploymentID        string
	Witness             DomainIdentity
	Application         DomainIdentity
	Purpose             string
	ManifestDigest      [32]byte
	CiphertextDigest    [32]byte
	StoppedWriterDigest [32]byte
	InventoryDigest     [32]byte
	PrepareHighWater    uint64
	PrepareCount        uint64
	PrepareDigest       [32]byte
	TerminalSequence    uint64
	TerminalHash        [32]byte
}

// RecoveryBinding is the durable capture, principal and target for an exact RID.
// Target.ID is empty because the binding row stores only physical facts. The
// logical ID comes from the authenticated capture read by the reader principal.
type RecoveryBinding struct {
	RecoveryID        string
	CaptureID         string
	RecoveryPrincipal string
	Target            DomainIdentity
}

const recoveryCaptureColumns = `capture_id::text, generation, deployment_id,
	application_domain_id, application_system_identifier, application_database_oid,
	application_database_name, application_identity_epoch, purpose, manifest_digest,
	ciphertext_digest, stopped_writer_digest, inventory_digest, prepare_high_water,
	prepare_count, prepare_digest, terminal_sequence, terminal_hash`

// RegisterRecoveryCapture registers an archive whose inputs have already been
// independently verified. The prepare prefix and head are derived from the
// verified inventory, and SQL checks them against the current locked W2 state.
// A commit error is uncertain; read the exact capture ID before retrying.
func (authority *Authority) RegisterRecoveryCapture(ctx context.Context, capture RecoveryCapture, inventory RecoveryInventory) (RecoveryCapture, error) {
	if err := authority.checkContext(ctx); err != nil {
		return RecoveryCapture{}, err
	}
	if inventory.State.Domain != authority.expected || capture.Witness != authority.expected ||
		inventory.State.Generation != capture.Generation || inventory.State.Mode != "active" {
		return RecoveryCapture{}, invalidTerminal("capture inventory identity")
	}
	var err error
	capture.PrepareHighWater, capture.PrepareCount, capture.PrepareDigest, err = capturePreparePrefix(inventory)
	if err != nil {
		return RecoveryCapture{}, err
	}
	capture.TerminalSequence, capture.TerminalHash = inventory.State.HeadSequence, inventory.State.HeadHash
	if err := validateRecoveryCapture(capture); err != nil {
		return RecoveryCapture{}, err
	}
	var stored RecoveryCapture
	err = authority.recoveryMutation(ctx, "register recovery capture", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `select public.source_recovery_register_capture($1::uuid, $2, $3, $4, $5, $6::oid, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18)`,
			capture.CaptureID, int64(capture.Generation), capture.DeploymentID, capture.Application.ID,
			capture.Application.SystemIdentifier, capture.Application.DatabaseOID, capture.Application.DatabaseName,
			int64(capture.Application.Epoch), capture.Purpose, capture.ManifestDigest[:], capture.CiphertextDigest[:],
			capture.StoppedWriterDigest[:], capture.InventoryDigest[:], int64(capture.PrepareHighWater),
			int64(capture.PrepareCount), capture.PrepareDigest[:], int64(capture.TerminalSequence), capture.TerminalHash[:])
		if err != nil {
			return err
		}
		stored, err = authority.readRecoveryCapture(ctx, tx, capture.CaptureID)
		if err == nil && stored != capture {
			return invalidTerminal("recovery capture projection")
		}
		return err
	})
	if err != nil {
		return RecoveryCapture{}, err
	}
	return stored, nil
}

// ReadRecoveryCapture reads a single immutable capture by UUID, including after
// a successor generation has started. Callers must compare archive declarations
// and hashes with this authenticated W2 projection before using it.
func (authority *Authority) ReadRecoveryCapture(ctx context.Context, captureID string) (RecoveryCapture, error) {
	if err := authority.checkContext(ctx); err != nil {
		return RecoveryCapture{}, err
	}
	if !validCaptureID(captureID) {
		return RecoveryCapture{}, invalidTerminal("capture identity")
	}
	tx, err := authority.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return RecoveryCapture{}, authorityFailure("begin read recovery capture", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := authority.snapshot(ctx, tx); err != nil {
		return RecoveryCapture{}, authorityFailure("read recovery capture identity", err)
	}
	capture, err := authority.readRecoveryCapture(ctx, tx, captureID)
	if err != nil {
		return RecoveryCapture{}, authorityFailure("read recovery capture", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return RecoveryCapture{}, authorityFailure("commit read recovery capture", err)
	}
	return capture, nil
}

func (authority *Authority) readRecoveryCapture(ctx context.Context, tx pgx.Tx, captureID string) (RecoveryCapture, error) {
	var capture RecoveryCapture
	var generation, epoch, high, count, sequence int64
	var manifest, ciphertext, stopped, inventory, prepare, terminal []byte
	err := tx.QueryRow(ctx, `select `+recoveryCaptureColumns+` from public.source_recovery_read_capture($1::uuid)`, captureID).Scan(
		&capture.CaptureID, &generation, &capture.DeploymentID, &capture.Application.ID,
		&capture.Application.SystemIdentifier, &capture.Application.DatabaseOID, &capture.Application.DatabaseName,
		&epoch, &capture.Purpose, &manifest, &ciphertext, &stopped, &inventory, &high, &count, &prepare, &sequence, &terminal)
	if err != nil {
		return RecoveryCapture{}, authorityScanError(err)
	}
	if capture.CaptureID != captureID || generation <= 0 || epoch <= 0 || high < 0 || count < 0 || sequence < 0 ||
		len(manifest) != 32 || len(ciphertext) != 32 || len(stopped) != 32 || len(inventory) != 32 || len(prepare) != 32 || len(terminal) != 32 {
		return RecoveryCapture{}, invalidTerminal("recovery capture projection")
	}
	capture.Generation, capture.Application.Epoch = uint64(generation), uint64(epoch)
	capture.PrepareHighWater, capture.PrepareCount, capture.TerminalSequence = uint64(high), uint64(count), uint64(sequence)
	capture.Witness = authority.expected
	copy(capture.ManifestDigest[:], manifest)
	copy(capture.CiphertextDigest[:], ciphertext)
	copy(capture.StoppedWriterDigest[:], stopped)
	copy(capture.InventoryDigest[:], inventory)
	copy(capture.PrepareDigest[:], prepare)
	copy(capture.TerminalHash[:], terminal)
	if err := validateRecoveryCapture(capture); err != nil {
		return RecoveryCapture{}, err
	}
	return capture, nil
}

// BeginExactRecovery binds the named recovery to a previously read cutpoint and
// a separately measured successor APP. The caller must compare the archive to
// the authenticated reader's capture before calling. It never retries an uncertain commit.
func (authority *Authority) BeginExactRecovery(ctx context.Context, recoveryID string, endpoint [32]byte, principal string, capture RecoveryCapture, target DomainIdentity) (RecoveryStatus, error) {
	if err := authority.checkContext(ctx); err != nil {
		return RecoveryStatus{}, err
	}
	if !validOpaqueID(recoveryID) || principal == "" {
		return RecoveryStatus{}, invalidTerminal("recovery identity")
	}
	if err := validateRecoveryCapture(capture); err != nil {
		return RecoveryStatus{}, err
	}
	if capture.Witness != authority.expected {
		return RecoveryStatus{}, invalidTerminal("capture witness identity")
	}
	if err := validateRecoveryTarget(capture, target); err != nil {
		return RecoveryStatus{}, err
	}
	var status RecoveryStatus
	err := authority.recoveryMutation(ctx, "begin exact recovery", func(tx pgx.Tx) error {
		stored, err := authority.readRecoveryCapture(ctx, tx, capture.CaptureID)
		if err != nil {
			return err
		}
		if stored != capture {
			return invalidTerminal("recovery capture projection")
		}
		status, err = scanRecoveryStatus(tx.QueryRow(ctx, `select `+recoveryColumns+` from public.source_recovery_begin_exact($1, $2, $3::name, $4::uuid, $5, $6, $7, $8::oid, $9, $10)`,
			recoveryID, endpoint[:], principal, capture.CaptureID, capture.ManifestDigest[:], capture.CiphertextDigest[:],
			target.SystemIdentifier, target.DatabaseOID, target.DatabaseName, int64(target.Epoch)), recoveryID)
		if err != nil {
			return err
		}
		if status.Generation != capture.Generation+1 || status.EndpointDigest != endpoint {
			return invalidTerminal("exact recovery status projection")
		}
		binding, err := authority.readRecoveryBinding(ctx, tx, recoveryID)
		if err != nil {
			return err
		}
		physicalTarget := target
		physicalTarget.ID = ""
		if binding != (RecoveryBinding{RecoveryID: recoveryID, CaptureID: capture.CaptureID, RecoveryPrincipal: principal, Target: physicalTarget}) {
			return invalidTerminal("exact recovery binding projection")
		}
		return nil
	})
	if err != nil {
		return RecoveryStatus{}, err
	}
	return status, nil
}

// ReadRecoveryBinding performs a fresh authenticated exact-RID read. It is used
// with ReadRecovery to resolve a transaction whose commit outcome was uncertain.
func (authority *Authority) ReadRecoveryBinding(ctx context.Context, recoveryID string) (RecoveryBinding, error) {
	if err := authority.checkContext(ctx); err != nil {
		return RecoveryBinding{}, err
	}
	if !validOpaqueID(recoveryID) {
		return RecoveryBinding{}, invalidTerminal("recovery identity")
	}
	tx, err := authority.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return RecoveryBinding{}, authorityFailure("begin read recovery binding", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := authority.snapshot(ctx, tx); err != nil {
		return RecoveryBinding{}, authorityFailure("read recovery binding identity", err)
	}
	binding, err := authority.readRecoveryBinding(ctx, tx, recoveryID)
	if err != nil {
		return RecoveryBinding{}, authorityFailure("read recovery binding", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return RecoveryBinding{}, authorityFailure("commit read recovery binding", err)
	}
	return binding, nil
}

func (authority *Authority) readRecoveryBinding(ctx context.Context, tx pgx.Tx, recoveryID string) (RecoveryBinding, error) {
	var binding RecoveryBinding
	var epoch int64
	err := tx.QueryRow(ctx, `select recovery_id, capture_id::text, recovery_principal::text,
		target_system_identifier, target_database_oid, target_database_name, target_identity_epoch
		from public.source_recovery_read_binding($1)`, recoveryID).Scan(&binding.RecoveryID, &binding.CaptureID,
		&binding.RecoveryPrincipal, &binding.Target.SystemIdentifier, &binding.Target.DatabaseOID, &binding.Target.DatabaseName, &epoch)
	if err != nil {
		return RecoveryBinding{}, authorityScanError(err)
	}
	if binding.RecoveryID != recoveryID || !validCaptureID(binding.CaptureID) || binding.RecoveryPrincipal == "" || epoch <= 0 {
		return RecoveryBinding{}, invalidTerminal("recovery binding projection")
	}
	binding.Target.Epoch = uint64(epoch)
	physicalTarget := binding.Target
	physicalTarget.ID = authority.expected.ID
	if err := validateApplicationIdentity(physicalTarget); err != nil {
		return RecoveryBinding{}, err
	}
	if binding.Target.SystemIdentifier == authority.expected.SystemIdentifier {
		return RecoveryBinding{}, invalidTerminal("recovery binding target witness")
	}
	return binding, nil
}

func validCaptureID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id != uuid.Nil && id.String() == value
}

func validateRecoveryCapture(c RecoveryCapture) error {
	if !validCaptureID(c.CaptureID) || c.Generation == 0 || c.Generation >= math.MaxInt64 ||
		!validIdentity(c.DeploymentID, "dp-") || c.Purpose != "final_transfer" {
		return invalidTerminal("recovery capture identity")
	}
	if err := validateAuthorityDomain(c.Witness); err != nil {
		return err
	}
	if err := validateApplicationIdentity(c.Application); err != nil {
		return err
	}
	if c.Application.ID == c.Witness.ID || c.Application.SystemIdentifier == c.Witness.SystemIdentifier {
		return invalidTerminal("capture application and witness domains")
	}
	if c.PrepareHighWater > math.MaxInt64 || c.PrepareCount > c.PrepareHighWater ||
		(c.PrepareCount == 0) != (c.PrepareHighWater == 0) || c.TerminalSequence > math.MaxInt64 ||
		(c.TerminalSequence == 0) != (c.TerminalHash == ([32]byte{})) {
		return invalidTerminal("recovery capture inventory projection")
	}
	return nil
}

func validateRecoveryTarget(c RecoveryCapture, target DomainIdentity) error {
	if err := validateApplicationIdentity(target); err != nil {
		return err
	}
	if target.ID != c.Application.ID || c.Application.Epoch >= math.MaxInt64 || target.Epoch != c.Application.Epoch+1 ||
		target.SystemIdentifier == c.Witness.SystemIdentifier || target.SystemIdentifier == c.Application.SystemIdentifier {
		return invalidTerminal("recovery target identity")
	}
	return nil
}

// ValidateInventoryPrefix checks an authenticated inventory against the immutable
// final-transfer capture. Inventory must come from Authority.Inventory.
func (c RecoveryCapture) ValidateInventoryPrefix(inventory RecoveryInventory) error {
	if inventory.State.Domain != c.Witness ||
		(inventory.State.Generation != c.Generation && inventory.State.Generation != c.Generation+1) {
		return invalidTerminal("capture inventory identity")
	}
	for _, prepare := range inventory.Prepares {
		if prepare.Source.DeploymentID != c.DeploymentID || prepare.OriginGeneration != c.Generation {
			return invalidTerminal("capture prepare identity")
		}
	}
	high, count, digest, err := capturePreparePrefix(inventory)
	if err != nil || high != c.PrepareHighWater || count != c.PrepareCount || digest != c.PrepareDigest ||
		c.TerminalSequence > uint64(len(inventory.Terminals)) {
		return invalidTerminal("capture inventory prefix")
	}
	var hash [32]byte
	if c.TerminalSequence > 0 {
		hash, err = TerminalHash(inventory.Terminals[c.TerminalSequence-1])
		if err != nil {
			return err
		}
	}
	if hash != c.TerminalHash {
		return invalidTerminal("capture terminal prefix")
	}
	return nil
}

// capturePreparePrefix matches source_recovery_seal: int8send(sequence),
// source_bytes(UTF-8 retirement ID), fingerprint, ordered by sequence.
func capturePreparePrefix(inventory RecoveryInventory) (uint64, uint64, [32]byte, error) {
	hash := sha256.New()
	var high uint64
	var scratch [8]byte
	for _, prepare := range inventory.Prepares {
		if prepare.Sequence <= high || prepare.Sequence > math.MaxInt64 || !validOpaqueID(prepare.ID) ||
			prepare.OriginGeneration == 0 || prepare.OriginGeneration > inventory.State.Generation ||
			prepare.Fingerprint == ([32]byte{}) || validateAuthoritySource(prepare.Source) != nil {
			return 0, 0, [32]byte{}, invalidTerminal("capture prepare inventory")
		}
		high = prepare.Sequence
		binary.BigEndian.PutUint64(scratch[:], prepare.Sequence)
		_, _ = hash.Write(scratch[:])
		binary.BigEndian.PutUint32(scratch[:4], uint32(len(prepare.ID)))
		_, _ = hash.Write(scratch[:4])
		_, _ = hash.Write([]byte(prepare.ID))
		_, _ = hash.Write(prepare.Fingerprint[:])
	}
	var digest [32]byte
	copy(digest[:], hash.Sum(nil))
	return high, uint64(len(inventory.Prepares)), digest, nil
}
