package platformmigrate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Exercises the 0004 functions through the actual direct-login principals. The
// held producer transaction establishes its snapshot before the final cutpoint.
func TestPostgresIntegrationSourceRecoveryCutpoint(t *testing.T) {
	ctx := context.Background()
	f := newSourceAuthorityFixture(t)
	f.provision(t)
	witness, err := ConvergeSourceRecoveryAuthority(ctx, f.db, f.roles)
	if err != nil {
		t.Fatal(err)
	}
	app := f.applicationIdentity(t, "cutpoint")
	provisioner := f.login(t, f.roles.Provisioner)
	reader := f.login(t, f.roles.Reader)
	producer := f.login(t, f.roles.Producer)
	deployment := "dp-" + strings.Repeat("a", 64)
	initialPrincipals := []string{"app_runtime", "app_admin", "app_worker", "app_migrator", f.roles.Producer}
	purposes := []string{"runtime", "admin", "worker", "migrator", "producer"}
	initialCommitments := make([][]byte, 5)
	initialFingerprints := make([][]byte, 5)
	for i := range initialCommitments {
		initialCommitments[i] = bytes.Repeat([]byte{byte(i + 1)}, 32)
		initialFingerprints[i] = bytes.Repeat([]byte{byte(i + 11)}, 32)
	}
	if _, err := provisioner.Exec(ctx, `select public.source_application_enroll($1,$2,$3,$4::oid,$5,$6)`, deployment, app.ID, app.PostgresSystemIdentifier, app.DatabaseOID, app.DatabaseName, app.IdentityEpoch); err != nil {
		t.Fatalf("enroll initial APP: %v", err)
	}
	if _, err := provisioner.Exec(ctx, `select public.source_enrollment_credentials($1,$2,$3,$4)`, purposes, initialPrincipals, initialCommitments, initialFingerprints); err != nil {
		t.Fatalf("enroll credentials: %v", err)
	}
	if _, err := provisioner.Exec(ctx, `select public.source_application_activate($1)`, bytes.Repeat([]byte{7}, 32)); err != nil {
		t.Fatalf("activate initial APP: %v", err)
	}

	prepare := `select public.source_retirement_prepare($1,$2,'default','vps',$3,$4)`
	retirementID := "cutpoint_retirement"
	sourceID := "vps_" + strings.Repeat("b", 16)
	fingerprint := bytes.Repeat([]byte{8}, 32)
	if _, err := producer.Exec(ctx, prepare, retirementID, deployment, sourceID, fingerprint); err != nil {
		t.Fatalf("producer prepare: %v", err)
	}
	if _, err := producer.Exec(ctx, `select public.source_retirement_append($1,$2,$3,$4)`, retirementID, bytes.Repeat([]byte{9}, 32), []byte{10}, []byte{11}); err != nil {
		t.Fatalf("producer terminal: %v", err)
	}
	var sequence int64
	var head []byte
	var open bool
	if err := reader.QueryRow(ctx, `select handoff_completed, head_sequence, head_hash from public.source_authority_snapshot()`).Scan(&open, &sequence, &head); err != nil || !open || sequence != 1 || len(head) != 32 {
		t.Fatalf("pre-capture reader snapshot open=%v sequence=%d head=%x error=%v", open, sequence, head, err)
	}
	var framed bytes.Buffer
	_ = binary.Write(&framed, binary.BigEndian, int64(1))
	_ = binary.Write(&framed, binary.BigEndian, int32(len(retirementID)))
	framed.WriteString(retirementID)
	framed.Write(fingerprint)
	prepareDigest := sha256.Sum256(framed.Bytes())

	// Snapshot only; no row lock is held that could prevent registration.
	held, err := producer.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Rollback(ctx) }()
	var heldGeneration int64
	if err := held.QueryRow(ctx, `select generation from public.source_authority_snapshot()`).Scan(&heldGeneration); err != nil || heldGeneration != 1 {
		t.Fatalf("establish old producer snapshot generation=%d error=%v", heldGeneration, err)
	}

	captureID := "12345678-1234-4234-8234-123456789abc"
	manifest := bytes.Repeat([]byte{21}, 32)
	ciphertext := bytes.Repeat([]byte{22}, 32)
	stopped := bytes.Repeat([]byte{23}, 32)
	inventory := bytes.Repeat([]byte{24}, 32)
	register := `select capture_id::text from public.source_recovery_register_capture($1::uuid,$2,$3,$4,$5,$6::oid,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)`
	args := []any{captureID, int64(1), deployment, app.ID, app.PostgresSystemIdentifier, app.DatabaseOID, app.DatabaseName, app.IdentityEpoch,
		"final_transfer", manifest, ciphertext, stopped, inventory, int64(1), int64(1), prepareDigest[:], sequence, head}
	assertSourceAuthorityDenied(t, reader, register, args...)
	assertSourceAuthorityDenied(t, producer, register, args...)
	for _, index := range []int{13, 14, 15, 16, 17} {
		changed := append([]any(nil), args...)
		switch index {
		case 13, 14, 16:
			changed[index] = int64(0)
		case 15, 17:
			changed[index] = bytes.Repeat([]byte{99}, 32)
		}
		assertSourceAuthorityError(t, provisioner, "55000", register, changed...)
	}
	var registered string
	if err := provisioner.QueryRow(ctx, register, args...).Scan(&registered); err != nil || registered != captureID {
		t.Fatalf("register final capture=%s error=%v", registered, err)
	}
	if err := provisioner.QueryRow(ctx, register, args...).Scan(&registered); err != nil || registered != captureID {
		t.Fatalf("repeat final capture=%s error=%v", registered, err)
	}
	for _, index := range []int{9, 10, 11, 12, 15, 17} {
		changed := append([]any(nil), args...)
		changed[index] = bytes.Repeat([]byte{98}, 32)
		assertSourceAuthorityError(t, provisioner, "23505", register, changed...)
	}
	otherCapture := append([]any(nil), args...)
	otherCapture[0] = "22345678-1234-4234-8234-123456789abc"
	assertSourceAuthorityError(t, provisioner, "55000", register, otherCapture...)
	var readManifest, readCiphertext, readPrepare, readHead []byte
	if err := reader.QueryRow(ctx, `select manifest_digest,ciphertext_digest,prepare_digest,terminal_hash from public.source_recovery_read_capture($1::uuid)`, captureID).Scan(&readManifest, &readCiphertext, &readPrepare, &readHead); err != nil || !bytes.Equal(readManifest, manifest) || !bytes.Equal(readCiphertext, ciphertext) || !bytes.Equal(readPrepare, prepareDigest[:]) || !bytes.Equal(readHead, head) {
		t.Fatalf("reader capture projection mismatch: error=%v", err)
	}
	if err := reader.QueryRow(ctx, `select handoff_completed from public.source_authority_snapshot()`).Scan(&open); err != nil || open {
		t.Fatalf("final capture reader snapshot open=%v error=%v", open, err)
	}
	_, err = held.Exec(ctx, prepare, "late_held", deployment, "vps_"+strings.Repeat("c", 16), fingerprint)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || (pgErr.Code != "40001" && pgErr.Code != "42501") {
		t.Fatalf("held old producer write error=%v, want serialization or authorization rejection", err)
	}
	_ = held.Rollback(ctx)
	assertSourceAuthorityDenied(t, producer, prepare, "late_new", deployment, "vps_"+strings.Repeat("d", 16), fingerprint)

	recoveryRole := f.roles.Producer + "_r"
	otherRole := f.roles.Producer + "_other"
	newProducer := f.roles.Producer + "_new"
	f.createRole(t, recoveryRole, true)
	f.createRole(t, otherRole, true)
	f.createRole(t, newProducer, false)
	for _, role := range []string{recoveryRole, otherRole} {
		quoted := pgx.Identifier{role}.Sanitize()
		f.exec(t, "grant usage on schema public to "+quoted)
		f.exec(t, "grant execute on function public.source_authority_snapshot(), public.source_recovery_read_binding(text), public.source_recovery_seal(text,bytea), public.source_recovery_credentials(text,text[],text[],bytea[],bytea[],bytea), public.source_recovery_advance(text,text,text,bytea,bytea,bytea) to "+quoted)
	}
	for _, binding := range []struct{ role, rid string }{{recoveryRole, "cutpoint_recovery"}, {otherRole, "competing_recovery"}} {
		if _, err := provisioner.Exec(ctx, `select public.source_authority_bind($1::name,'recovery',2,$2)`, binding.role, binding.rid); err != nil {
			t.Fatalf("bind recovery role: %v", err)
		}
	}
	assertSourceAuthorityDenied(t, provisioner, `select public.source_recovery_begin('cutpoint_recovery',$1,$2::name)`, bytes.Repeat([]byte{30}, 32), recoveryRole)
	targetSystem := "1"
	if targetSystem == app.PostgresSystemIdentifier || targetSystem == witness.PostgresSystemIdentifier {
		targetSystem = "2"
	}
	endpoint := bytes.Repeat([]byte{30}, 32)
	begin := `select recovery_id,generation,phase from public.source_recovery_begin_exact($1,$2,$3::name,$4::uuid,$5,$6,$7,$8::oid,$9,$10)`
	beginArgs := []any{"cutpoint_recovery", endpoint, recoveryRole, captureID, manifest, ciphertext, targetSystem, uint32(12345), "restored_app", app.IdentityEpoch + 1}
	var rid, phase string
	var generation int64
	if err := provisioner.QueryRow(ctx, begin, beginArgs...).Scan(&rid, &generation, &phase); err != nil || rid != "cutpoint_recovery" || generation != 2 || phase != "recovering" {
		t.Fatalf("begin exact rid=%s generation=%d phase=%s error=%v", rid, generation, phase, err)
	}
	if err := provisioner.QueryRow(ctx, begin, beginArgs...).Scan(&rid, &generation, &phase); err != nil || generation != 2 || phase != "recovering" {
		t.Fatalf("begin exact replay generation=%d phase=%s error=%v", generation, phase, err)
	}
	for _, index := range []int{1, 4, 5, 6, 7, 8, 9} {
		changed := append([]any(nil), beginArgs...)
		switch index {
		case 1, 4, 5:
			changed[index] = bytes.Repeat([]byte{97}, 32)
		case 6:
			changed[index] = "3"
		case 7:
			changed[index] = uint32(12346)
		case 8:
			changed[index] = "other_target"
		case 9:
			changed[index] = app.IdentityEpoch + 2
		}
		assertSourceAuthorityError(t, provisioner, "23505", begin, changed...)
	}
	competing := append([]any(nil), beginArgs...)
	competing[0], competing[2] = "competing_recovery", otherRole
	assertSourceAuthorityError(t, provisioner, "55000", begin, competing...)
	var bindingRole, bindingTarget string
	var bindingOID uint32
	if err := reader.QueryRow(ctx, `select recovery_principal::text,target_system_identifier,target_database_oid from public.source_recovery_read_binding($1)`, rid).Scan(&bindingRole, &bindingTarget, &bindingOID); err != nil || bindingRole != recoveryRole || bindingTarget != targetSystem || bindingOID != 12345 {
		t.Fatalf("reader binding role=%s target=%s oid=%d error=%v", bindingRole, bindingTarget, bindingOID, err)
	}
	recovery := f.login(t, recoveryRole)
	other := f.login(t, otherRole)
	if err := recovery.QueryRow(ctx, `select recovery_principal::text from public.source_recovery_read_binding($1)`, rid).Scan(&bindingRole); err != nil || bindingRole != recoveryRole {
		t.Fatalf("bound recovery readback role=%s error=%v", bindingRole, err)
	}
	assertSourceAuthorityDenied(t, other, `select * from public.source_recovery_read_binding($1)`, rid)
	assertSourceAuthorityDenied(t, reader, `select public.source_recovery_advance($1,'credentials_staged','witness_activated',$2,$2,$2)`, rid, manifest)
	if err := reader.QueryRow(ctx, `select handoff_completed from public.source_authority_snapshot()`).Scan(&open); err != nil || open {
		t.Fatalf("recovering reader snapshot open=%v error=%v", open, err)
	}

	if _, err := provisioner.Exec(ctx, `select public.source_authority_bind($1::name,'producer',2,null)`, newProducer); err != nil {
		t.Fatalf("bind new producer: %v", err)
	}
	var seal []byte
	if err := recovery.QueryRow(ctx, `select coverage_seal from public.source_recovery_seal($1,$2)`, rid, bytes.Repeat([]byte{31}, 32)).Scan(&seal); err != nil {
		t.Fatalf("seal coverage: %v", err)
	}
	newPrincipals := []string{"next_runtime", "next_admin", "next_worker", "next_migrator", newProducer}
	newCommitments := make([][]byte, 5)
	newFingerprints := make([][]byte, 5)
	for i := range newCommitments {
		newCommitments[i] = bytes.Repeat([]byte{byte(i + 40)}, 32)
		newFingerprints[i] = bytes.Repeat([]byte{byte(i + 50)}, 32)
	}
	credentialManifest := bytes.Repeat([]byte{60}, 32)
	if _, err := recovery.Exec(ctx, `select public.source_recovery_credentials($1,$2,$3,$4,$5,$6)`, rid, purposes, newPrincipals, newCommitments, newFingerprints, credentialManifest); err != nil {
		t.Fatalf("stage recovery credentials: %v", err)
	}
	advance := `select phase from public.source_recovery_advance($1,$2,$3,$4,$5,$6)`
	witnessEvidence := bytes.Repeat([]byte{61}, 32)
	if err := recovery.QueryRow(ctx, advance, rid, "credentials_staged", "witness_activated", seal, credentialManifest, witnessEvidence).Scan(&phase); err != nil || phase != "witness_activated" {
		t.Fatalf("activate witness phase=%s error=%v", phase, err)
	}
	var domain, target, dbname string
	var oid uint32
	var epoch int64
	if err := reader.QueryRow(ctx, `select application_domain_id,application_system_identifier,application_database_oid,application_database_name,application_identity_epoch from public.source_application_enrollments where generation=2`).Scan(&domain, &target, &oid, &dbname, &epoch); err != nil || domain != app.ID || target != targetSystem || oid != 12345 || dbname != "restored_app" || epoch != app.IdentityEpoch+1 {
		t.Fatalf("successor enrollment domain=%s target=%s oid=%d db=%s epoch=%d error=%v", domain, target, oid, dbname, epoch, err)
	}
	activation := bytes.Repeat([]byte{62}, 32)
	if err := recovery.QueryRow(ctx, advance, rid, "witness_activated", "app_active_login_closed", seal, credentialManifest, activation).Scan(&phase); err != nil || phase != "app_active_login_closed" {
		t.Fatalf("activate APP phase=%s error=%v", phase, err)
	}
	if err := recovery.QueryRow(ctx, advance, rid, "witness_activated", "app_active_login_closed", seal, credentialManifest, activation).Scan(&phase); err != nil || phase != "app_active_login_closed" {
		t.Fatalf("activate APP replay phase=%s error=%v", phase, err)
	}
	assertSourceAuthorityError(t, recovery, "23505", advance, rid, "witness_activated", "app_active_login_closed", seal, credentialManifest, bytes.Repeat([]byte{63}, 32))
	var activationRead []byte
	if err := reader.QueryRow(ctx, `select activation_digest from public.source_application_activations where generation=2`).Scan(&activationRead); err != nil || !bytes.Equal(activationRead, activation) {
		t.Fatalf("successor activation=%x error=%v", activationRead, err)
	}
}
