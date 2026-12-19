//go:build linux

package composerecovery

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/pbkdf2"
	"houfeng/internal/center/platformmigrate"
	"houfeng/internal/center/recordauthority"
	"houfeng/internal/center/sourceenrollment"
	"houfeng/internal/center/sourceretirement"
)

var errSourceRestoreCredentials = errors.New("source restore credential state is invalid")

type sourceRestoreCredential struct {
	Principal string `json:"principal"`
	Password  string `json:"password"`
}

// The record is private controller state, never a public recovery report.
type sourceRestoreCredentials struct {
	Version   int                     `json:"version"`
	Binding   [32]byte                `json:"binding"`
	Recovery  sourceRestoreCredential `json:"recovery"`
	Producer  sourceRestoreCredential `json:"producer"`
	Runtime   sourceRestoreCredential `json:"runtime"`
	Admin     sourceRestoreCredential `json:"admin"`
	Worker    sourceRestoreCredential `json:"worker"`
	Migrator  sourceRestoreCredential `json:"migrator"`
	Authority sourceRestoreCredential `json:"authority"`
}

type sourceRestoreCredentialEvidence struct {
	Principals   [5]string
	Commitments  [5][32]byte
	Fingerprints [5][32]byte
	Manifest     [32]byte
}

func sourceRestoreCredentialBinding(p sourceRestorePrepared) ([32]byte, error) {
	if !p.validIdentity() || p.RecoveryID == "" || p.Target == "" || p.Summary.Source.CaptureID == "" || p.Application.Epoch <= 0 {
		return [32]byte{}, errSourceRestoreCredentials
	}
	body, err := json.Marshal(p)
	if err != nil {
		return [32]byte{}, errSourceRestoreCredentials
	}
	return sourceRestoreCredentialDigest("HOUFENG-SOURCE-RESTORE-PRIVATE-BINDING-V1", body), nil
}

func sourceRestoreCredentialDigest(domain string, fields ...[]byte) [32]byte {
	h := sha256.New()
	var length [4]byte
	for _, field := range append([][]byte{[]byte(domain)}, fields...) {
		binary.BigEndian.PutUint32(length[:], uint32(len(field)))
		_, _ = h.Write(length[:])
		_, _ = h.Write(field)
	}
	var digest [32]byte
	copy(digest[:], h.Sum(nil))
	return digest
}

func sourceRestoreCredentialNames(p sourceRestorePrepared) (string, string) {
	digest := sourceRestoreCredentialDigest("HOUFENG-SOURCE-RESTORE-PRINCIPAL-V1", []byte(p.RecoveryID))
	suffix := hex.EncodeToString(digest[:16])
	return "hf_rec_" + suffix, "hf_prod_" + suffix
}

func sourceRestoreCredentialsValid(p sourceRestorePrepared, c sourceRestoreCredentials) bool {
	binding, err := sourceRestoreCredentialBinding(p)
	if err != nil || c.Version != 1 || c.Binding != binding {
		return false
	}
	recovery, producer := sourceRestoreCredentialNames(p)
	entries := []sourceRestoreCredential{c.Recovery, c.Producer, c.Runtime, c.Admin, c.Worker, c.Migrator, c.Authority}
	names := []string{recovery, producer, "houfeng_runtime", "houfeng_platform_admin", "houfeng_record_deletion_worker", "houfeng_migrator", "houfeng_records_authority"}
	seen := make(map[string]bool, len(entries))
	for i, entry := range entries {
		decoded, err := hex.DecodeString(entry.Password)
		if entry.Principal != names[i] || err != nil || len(decoded) != 32 || hex.EncodeToString(decoded) != entry.Password || seen[entry.Password] {
			return false
		}
		seen[entry.Password] = true
	}
	return true
}

func sourceRestoreReadCredentials(p sourceRestorePrepared) (sourceRestoreCredentials, bool, error) {
	var credentials sourceRestoreCredentials
	body, err := readPrivateRecoveryFile(filepath.Join(p.directory(), "credentials.json"), 16384)
	if errors.Is(err, os.ErrNotExist) {
		return credentials, false, nil
	}
	if err != nil {
		return credentials, false, errSourceRestoreCredentials
	}
	defer clear(body)
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&credentials) != nil {
		return sourceRestoreCredentials{}, false, errSourceRestoreCredentials
	}
	canonical, err := json.Marshal(credentials)
	if err != nil || !bytes.Equal(append(canonical, '\n'), body) || !sourceRestoreCredentialsValid(p, credentials) {
		return sourceRestoreCredentials{}, false, errSourceRestoreCredentials
	}
	return credentials, true, nil
}

// Load or atomically publish the one credential set before any database effect.
// A competing publisher wins as a whole; none of its secrets are regenerated.
func sourceRestoreCredentialsLoadOrCreate(p sourceRestorePrepared) (sourceRestoreCredentials, error) {
	if privateRecoveryDirectory(p.directory()) != nil {
		return sourceRestoreCredentials{}, errSourceRestoreCredentials
	}
	binding, err := sourceRestoreCredentialBinding(p)
	if err != nil {
		return sourceRestoreCredentials{}, err
	}
	if existing, found, err := sourceRestoreReadCredentials(p); err != nil || found {
		if err == nil && restoreSyncDir(p.directory()) != nil {
			return sourceRestoreCredentials{}, errSourceRestoreCredentials
		}
		return existing, err
	}
	recovery, producer := sourceRestoreCredentialNames(p)
	credentials := sourceRestoreCredentials{Version: 1, Binding: binding,
		Recovery: sourceRestoreCredential{Principal: recovery}, Producer: sourceRestoreCredential{Principal: producer},
		Runtime: sourceRestoreCredential{Principal: "houfeng_runtime"}, Admin: sourceRestoreCredential{Principal: "houfeng_platform_admin"},
		Worker: sourceRestoreCredential{Principal: "houfeng_record_deletion_worker"}, Migrator: sourceRestoreCredential{Principal: "houfeng_migrator"},
		Authority: sourceRestoreCredential{Principal: "houfeng_records_authority"}}
	for _, entry := range []*sourceRestoreCredential{&credentials.Recovery, &credentials.Producer, &credentials.Runtime, &credentials.Admin, &credentials.Worker, &credentials.Migrator, &credentials.Authority} {
		var secret [32]byte
		if _, err := rand.Read(secret[:]); err != nil {
			return sourceRestoreCredentials{}, errSourceRestoreCredentials
		}
		entry.Password = hex.EncodeToString(secret[:])
		clear(secret[:])
	}
	body, err := json.Marshal(credentials)
	if err != nil {
		return sourceRestoreCredentials{}, errSourceRestoreCredentials
	}
	defer clear(body)
	file, err := os.CreateTemp(p.directory(), ".credentials-")
	if err != nil {
		return sourceRestoreCredentials{}, errSourceRestoreCredentials
	}
	tmp := file.Name()
	defer os.Remove(tmp)
	if file.Chmod(0600) != nil {
		file.Close()
		return sourceRestoreCredentials{}, errSourceRestoreCredentials
	}
	_, err = file.Write(append(body, '\n'))
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return sourceRestoreCredentials{}, errSourceRestoreCredentials
	}
	if err := unix.Renameat2(unix.AT_FDCWD, tmp, unix.AT_FDCWD, filepath.Join(p.directory(), "credentials.json"), unix.RENAME_NOREPLACE); err != nil && !errors.Is(err, unix.EEXIST) {
		return sourceRestoreCredentials{}, errSourceRestoreCredentials
	}
	actual, found, err := sourceRestoreReadCredentials(p)
	if err != nil || !found || privateRecoveryDirectory(p.directory()) != nil || restoreSyncDir(p.directory()) != nil {
		return sourceRestoreCredentials{}, errSourceRestoreCredentials
	}
	return actual, nil
}

// Evidence includes only commitments, never plaintext or a hash of plaintext
// outside the domain-separated credential commitment and equality witness.
func sourceRestoreCredentialManifest(p sourceRestorePrepared, c sourceRestoreCredentials, status sourceretirement.RecoveryStatus, binding sourceretirement.RecoveryBinding) (sourceRestoreCredentialEvidence, error) {
	var result sourceRestoreCredentialEvidence
	if !sourceRestoreCredentialsCurrent(p, c) || status.ID != p.RecoveryID || status.Generation != uint64(p.Summary.Source.PredecessorGeneration+1) || status.CoverageSeal == nil || *status.CoverageSeal == [32]byte{} || status.NamespaceHandoffDigest == nil || *status.NamespaceHandoffDigest == [32]byte{} || binding.RecoveryID != p.RecoveryID || binding.CaptureID != p.Summary.Source.CaptureID || binding.RecoveryPrincipal != c.Recovery.Principal || binding.Target.ID != "" || binding.Target.SystemIdentifier != p.Application.SystemIdentifier || binding.Target.DatabaseOID != p.Application.DatabaseOID || binding.Target.DatabaseName != p.Application.DatabaseName || binding.Target.Epoch != uint64(p.Application.Epoch) {
		return result, errSourceRestoreCredentials
	}
	switch status.Phase {
	case "coverage_sealed", "credentials_staged", "witness_activated", "app_active_login_closed", "credentials_published", "logins_open", "completed":
	default:
		return result, errSourceRestoreCredentials
	}
	entries := []sourceRestoreCredential{c.Runtime, c.Admin, c.Worker, c.Migrator, c.Producer}
	purposes := []string{"runtime", "admin", "worker", "migrator", "producer"}
	fields := [][]byte{c.Binding[:], []byte(status.ID), []byte(binding.CaptureID), []byte(binding.RecoveryPrincipal), status.EndpointDigest[:], status.CoverageSeal[:], status.NamespaceHandoffDigest[:]}
	var generation [8]byte
	binary.BigEndian.PutUint64(generation[:], status.Generation)
	fields = append(fields, generation[:])
	for i, entry := range entries {
		result.Principals[i] = entry.Principal
		result.Commitments[i] = sourceenrollment.CredentialCommitment(purposes[i], entry.Principal, entry.Password)
		result.Fingerprints[i] = sourceenrollment.CredentialSecretFingerprint(entry.Password)
		fields = append(fields, []byte(purposes[i]), []byte(entry.Principal), result.Commitments[i][:])
	}
	authority := sourceenrollment.CredentialCommitment("authority", c.Authority.Principal, c.Authority.Password)
	recovery := sourceenrollment.CredentialCommitment("recovery", c.Recovery.Principal, c.Recovery.Password)
	fields = append(fields, []byte(c.Authority.Principal), authority[:], []byte(c.Recovery.Principal), recovery[:])
	result.Manifest = sourceRestoreCredentialDigest("HOUFENG-SOURCE-RECOVERY-CREDENTIAL-MANIFEST-V1", fields...)
	if status.CredentialManifestDigest != nil && *status.CredentialManifestDigest != result.Manifest {
		return sourceRestoreCredentialEvidence{}, errSourceRestoreCredentials
	}
	if status.Phase != "coverage_sealed" && status.CredentialManifestDigest == nil {
		return sourceRestoreCredentialEvidence{}, errSourceRestoreCredentials
	}
	return result, nil
}

// The selected credentials are lower-case hexadecimal, so SASLprep is the
// identity. Match the SCRAM-SHA-256 format used by PostgreSQL and the existing
// ledger verifier, while generating the salt locally before issuing DDL.
func sourceRestoreSCRAMVerifier(password string) (string, error) {
	var salt [16]byte
	if _, err := rand.Read(salt[:]); err != nil {
		return "", errSourceRestoreCredentials
	}
	const iterations = 4096
	salted := pbkdf2.Key([]byte(password), salt[:], iterations, sha256.Size, sha256.New)
	defer clear(salted)
	clientMAC := hmac.New(sha256.New, salted)
	_, _ = clientMAC.Write([]byte("Client Key"))
	client := clientMAC.Sum(nil)
	defer clear(client)
	stored := sha256.Sum256(client)
	serverMAC := hmac.New(sha256.New, salted)
	_, _ = serverMAC.Write([]byte("Server Key"))
	server := serverMAC.Sum(nil)
	defer clear(server)
	return fmt.Sprintf("SCRAM-SHA-256$%d:%s$%s:%s", iterations, base64.StdEncoding.EncodeToString(salt[:]), base64.StdEncoding.EncodeToString(stored[:]), base64.StdEncoding.EncodeToString(server)), nil
}

func sourceRestoreSCRAMMatches(verifier, password string) bool {
	parts := strings.Split(verifier, "$")
	if len(parts) != 3 || parts[0] != "SCRAM-SHA-256" {
		return false
	}
	parameters := strings.Split(parts[1], ":")
	keys := strings.Split(parts[2], ":")
	if len(parameters) != 2 || len(keys) != 2 {
		return false
	}
	iterations, err := strconv.Atoi(parameters[0])
	if err != nil || iterations < 1 || iterations > 1000000 {
		return false
	}
	salt, err := base64.StdEncoding.DecodeString(parameters[1])
	if err != nil || len(salt) == 0 {
		return false
	}
	stored, err := base64.StdEncoding.DecodeString(keys[0])
	if err != nil || len(stored) != sha256.Size {
		return false
	}
	server, err := base64.StdEncoding.DecodeString(keys[1])
	if err != nil || len(server) != sha256.Size {
		return false
	}
	salted := pbkdf2.Key([]byte(password), salt, iterations, sha256.Size, sha256.New)
	defer clear(salted)
	clientMAC := hmac.New(sha256.New, salted)
	_, _ = clientMAC.Write([]byte("Client Key"))
	client := clientMAC.Sum(nil)
	defer clear(client)
	actual := sha256.Sum256(client)
	serverMAC := hmac.New(sha256.New, salted)
	_, _ = serverMAC.Write([]byte("Server Key"))
	return subtle.ConstantTimeCompare(actual[:], stored) == 1 && subtle.ConstantTimeCompare(serverMAC.Sum(nil), server) == 1
}

func sourceRestoreAPPEntries(c sourceRestoreCredentials) []sourceRestoreCredential {
	return []sourceRestoreCredential{c.Runtime, c.Admin, c.Worker, c.Migrator, c.Authority}
}

// stageAPP must run only after the caller has applied the C85 catalog edge with
// the imported migrator. All five verifiers and LOGIN flags change atomically.
func sourceRestoreStageAPP(ctx context.Context, app *pgx.Conn, p sourceRestorePrepared, c sourceRestoreCredentials, status sourceretirement.RecoveryStatus, binding sourceretirement.RecoveryBinding) error {
	if app == nil || status.Phase != "coverage_sealed" {
		return errSourceRestoreCredentials
	}
	if _, err := sourceRestoreCredentialManifest(p, c, status, binding); err != nil {
		return err
	}
	tx, err := app.Begin(ctx)
	if err != nil {
		return errSourceRestoreCredentials
	}
	defer tx.Rollback(ctx)
	var bootstrap bool
	if tx.QueryRow(ctx, `select session_user='postgres' and current_user=session_user and exists(select 1 from pg_catalog.pg_roles where rolname=session_user and oid=10 and rolsuper and rolcanlogin)`).Scan(&bootstrap) != nil || !bootstrap {
		return errSourceRestoreCredentials
	}
	entries := sourceRestoreAPPEntries(c)
	matched := 0
	for _, entry := range entries {
		var safe, login bool
		var verifier *string
		err := tx.QueryRow(ctx, `select not r.rolsuper and not r.rolinherit and not r.rolcreatedb and not r.rolcreaterole and not r.rolreplication and not r.rolbypassrls and r.rolvaliduntil is null and not exists(select 1 from pg_catalog.pg_db_role_setting s where s.setrole=r.oid) and not exists(select 1 from pg_catalog.pg_auth_members m where m.member=r.oid or m.roleid=r.oid), r.rolcanlogin, r.rolpassword from pg_catalog.pg_authid r where r.rolname=$1`, entry.Principal).Scan(&safe, &login, &verifier)
		if err != nil || !safe || verifier == nil {
			return errSourceRestoreCredentials
		}
		if sourceRestoreSCRAMMatches(*verifier, entry.Password) {
			matched++
			if login {
				return errSourceRestoreCredentials
			}
		}
	}
	if matched != 0 && matched != len(entries) {
		return errSourceRestoreCredentials
	}
	if matched == 0 {
		for _, entry := range entries {
			verifier, err := sourceRestoreSCRAMVerifier(entry.Password)
			if err != nil {
				return errSourceRestoreCredentials
			}
			// The locally generated verifier consists only of the SCRAM alphabet.
			ddl := "alter role " + pgx.Identifier{entry.Principal}.Sanitize() + " nologin password '" + verifier + "'"
			if _, err := tx.Exec(ctx, ddl); err != nil {
				return errSourceRestoreCredentials
			}
		}
	}
	for _, entry := range entries {
		var login bool
		var verifier *string
		if tx.QueryRow(ctx, `select rolcanlogin,rolpassword from pg_catalog.pg_authid where rolname=$1`, entry.Principal).Scan(&login, &verifier) != nil || login || verifier == nil || !sourceRestoreSCRAMMatches(*verifier, entry.Password) {
			return errSourceRestoreCredentials
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return errSourceRestoreCredentials
	}
	return nil
}

// Open only the exact published set. The controller subsequently authenticates
// each direct role on the isolated database before advancing W2 to logins_open.
func sourceRestoreOpenAPP(ctx context.Context, app *pgx.Conn, p sourceRestorePrepared, c sourceRestoreCredentials, status sourceretirement.RecoveryStatus, binding sourceretirement.RecoveryBinding) error {
	if app == nil || (status.Phase != "credentials_published" && status.Phase != "logins_open" && status.Phase != "completed") {
		return errSourceRestoreCredentials
	}
	if _, err := sourceRestoreCredentialManifest(p, c, status, binding); err != nil {
		return err
	}
	tx, err := app.Begin(ctx)
	if err != nil {
		return errSourceRestoreCredentials
	}
	defer tx.Rollback(ctx)
	for _, entry := range sourceRestoreAPPEntries(c) {
		var safe, login bool
		var verifier *string
		if tx.QueryRow(ctx, `select not r.rolsuper and not r.rolinherit and not r.rolcreatedb and not r.rolcreaterole and not r.rolreplication and not r.rolbypassrls and r.rolvaliduntil is null and not exists(select 1 from pg_catalog.pg_db_role_setting s where s.setrole=r.oid) and not exists(select 1 from pg_catalog.pg_auth_members m where m.member=r.oid or m.roleid=r.oid), r.rolcanlogin, r.rolpassword from pg_catalog.pg_authid r where r.rolname=$1`, entry.Principal).Scan(&safe, &login, &verifier) != nil || !safe || verifier == nil || !sourceRestoreSCRAMMatches(*verifier, entry.Password) {
			return errSourceRestoreCredentials
		}
		if !login {
			if status.Phase != "credentials_published" {
				return errSourceRestoreCredentials
			}
			if _, err := tx.Exec(ctx, "alter role "+pgx.Identifier{entry.Principal}.Sanitize()+" login"); err != nil {
				return errSourceRestoreCredentials
			}
		}
	}
	credentials := make([]platformmigrate.SourceRoleCredential, 0, 5)
	for _, entry := range sourceRestoreAPPEntries(c) {
		credentials = append(credentials, platformmigrate.SourceRoleCredential{Principal: entry.Principal, Password: entry.Password})
	}
	if platformmigrate.VerifySourceRoleCredentials(ctx, tx, credentials) != nil || tx.Commit(ctx) != nil {
		return errSourceRestoreCredentials
	}
	return nil
}

func sourceRestoreAuthenticateAPP(ctx context.Context, app *pgx.Conn, c sourceRestoreCredentials) error {
	if app == nil {
		return errSourceRestoreCredentials
	}
	for _, entry := range sourceRestoreAPPEntries(c) {
		config := app.Config().Copy()
		config.User, config.Password = entry.Principal, entry.Password
		conn, err := pgx.ConnectConfig(ctx, config)
		if err != nil {
			return errSourceRestoreCredentials
		}
		var actual string
		err = conn.QueryRow(ctx, `select session_user::text`).Scan(&actual)
		closeErr := conn.Close(ctx)
		if err != nil || closeErr != nil || actual != entry.Principal {
			return errSourceRestoreCredentials
		}
	}
	return nil
}

func sourceRestoreCredentialsCurrent(p sourceRestorePrepared, c sourceRestoreCredentials) bool {
	stored, found, err := sourceRestoreReadCredentials(p)
	return err == nil && found && stored == c && privateRecoveryDirectory(p.directory()) == nil
}

func sourceRestoreVerifyAuthorityCredential(p sourceRestorePrepared, c sourceRestoreCredentials, binding recordauthority.ComposeRecoveryCredentialBinding, manifest [32]byte, root string) error {
	if !sourceRestoreCredentialsCurrent(p, c) || binding.RecoveryID != p.RecoveryID || binding.Generation != uint64(p.Summary.Source.PredecessorGeneration+1) || binding.CredentialManifest != manifest || binding.Application.ID != p.Application.ID || binding.Application.SystemIdentifier != p.Application.SystemIdentifier || binding.Application.DatabaseOID != p.Application.DatabaseOID || binding.Application.DatabaseName != p.Application.DatabaseName || binding.Application.Epoch != uint64(p.Application.Epoch) || binding.ApplicationManifest == [32]byte{} || binding.Witness.ID != p.Summary.Source.Witness.ID || binding.Witness.SystemIdentifier != p.Summary.Source.Witness.SystemIdentifier || binding.Witness.DatabaseOID != p.Summary.Source.Witness.DatabaseOID || binding.Witness.DatabaseName != p.Summary.Source.Witness.DatabaseName || binding.Witness.Epoch != uint64(p.Summary.Source.Witness.Epoch) {
		return errSourceRestoreCredentials
	}
	if root != filepath.Join(p.deployment(), "data", "records-authority") && root != filepath.Join(p.Target, "data", "records-authority") {
		return errSourceRestoreCredentials
	}
	var dir, file unix.Stat_t
	private := filepath.Join(root, "private")
	if unix.Lstat(private, &dir) != nil || dir.Mode&unix.S_IFMT != unix.S_IFDIR || dir.Mode&07777 != 0700 || dir.Uid != 10002 {
		return errSourceRestoreCredentials
	}
	if unix.Lstat(filepath.Join(private, "source-recovery-credential.json"), &file) != nil || file.Mode&unix.S_IFMT != unix.S_IFREG || file.Mode&07777 != 0600 || file.Uid != dir.Uid || file.Nlink != 1 {
		return errSourceRestoreCredentials
	}
	state, err := recordauthority.LoadComposeState(root)
	if err != nil {
		return errSourceRestoreCredentials
	}
	actual, ok := state.RecoveryCredentialBinding()
	if !ok || actual != binding || state.DatabasePassword() != c.Authority.Password {
		return errSourceRestoreCredentials
	}
	return nil
}

var sourceRestoreRecoveryTables = []string{
	"public.source_retirement_prepares", "public.source_retirement_terminals", "public.source_retirement_unknown",
	"public.deletion_witness_entries", "public.source_authority_recoveries", "public.source_application_enrollments", "public.source_application_activations",
}

var sourceRestoreRecoveryFunctions = []string{
	"public.source_authority_snapshot()", "public.source_recovery_read_binding(text)",
	"public.source_retirement_finalize(text,text,bytea,bytea,bytea)", "public.source_recovery_unknown(text,text)",
	"public.source_recovery_seal(text,bytea)", "public.source_recovery_credentials(text,text[],text[],bytea[],bytea[],bytea)",
	"public.source_recovery_advance(text,text,text,bytea,bytea,bytea)",
}

var sourceRestoreProducerTables = []string{
	"public.source_retirement_prepares", "public.source_retirement_terminals", "public.source_retirement_unknown",
	"public.deletion_witness_entries", "public.source_application_enrollments", "public.source_application_activations",
}

var sourceRestoreProducerFunctions = []string{
	"public.source_authority_snapshot()", "public.source_retirement_legacy_blocked(text,text,text,text)",
	"public.source_retirement_prepare(text,text,text,text,text,bytea)", "public.source_retirement_append(text,bytea,bytea,bytea)",
}

func sourceRestoreW2Objects(recovery bool) ([]string, []string) {
	if recovery {
		return sourceRestoreRecoveryTables, sourceRestoreRecoveryFunctions
	}
	return sourceRestoreProducerTables, sourceRestoreProducerFunctions
}

// Verify direct ACLs across the entire connected W2 catalog, including
// databases, rather than assuming a successful GRANT is the complete ACL.
func sourceRestoreW2VerifyACL(ctx context.Context, tx pgx.Tx, role string, recovery bool) error {
	tables, functions := sourceRestoreW2Objects(recovery)
	expected := make(map[string]bool)
	var database, schema uint32
	if tx.QueryRow(ctx, `select (select oid from pg_catalog.pg_database where datname=current_database()), (select oid from pg_catalog.pg_namespace where nspname='public')`).Scan(&database, &schema) != nil {
		return errSourceRestoreCredentials
	}
	expected[fmt.Sprintf("d:%d:CONNECT", database)] = true
	expected[fmt.Sprintf("n:%d:USAGE", schema)] = true
	for _, name := range tables {
		var oid uint32
		if tx.QueryRow(ctx, `select pg_catalog.to_regclass($1)::oid`, name).Scan(&oid) != nil || oid == 0 {
			return errSourceRestoreCredentials
		}
		expected[fmt.Sprintf("c:%d:SELECT", oid)] = true
	}
	for _, name := range functions {
		var oid uint32
		if tx.QueryRow(ctx, `select pg_catalog.to_regprocedure($1)::oid`, name).Scan(&oid) != nil || oid == 0 {
			return errSourceRestoreCredentials
		}
		expected[fmt.Sprintf("p:%d:EXECUTE", oid)] = true
	}
	rows, err := tx.Query(ctx, `with r as (select oid from pg_catalog.pg_roles where rolname=$1), grants as (
		select 'd'::text kind, d.oid, a.privilege_type, a.is_grantable from pg_catalog.pg_database d cross join lateral pg_catalog.aclexplode(d.datacl) a, r where a.grantee=r.oid
		union all select 'n', n.oid, a.privilege_type, a.is_grantable from pg_catalog.pg_namespace n cross join lateral pg_catalog.aclexplode(n.nspacl) a, r where a.grantee=r.oid
		union all select 'c', c.oid, a.privilege_type, a.is_grantable from pg_catalog.pg_class c cross join lateral pg_catalog.aclexplode(c.relacl) a, r where a.grantee=r.oid
		union all select 'p', p.oid, a.privilege_type, a.is_grantable from pg_catalog.pg_proc p cross join lateral pg_catalog.aclexplode(p.proacl) a, r where a.grantee=r.oid
	) select kind,oid,privilege_type,is_grantable from grants`, role)
	if err != nil {
		return errSourceRestoreCredentials
	}
	defer rows.Close()
	for rows.Next() {
		var kind, privilege string
		var oid uint32
		var grantable bool
		if rows.Scan(&kind, &oid, &privilege, &grantable) != nil || grantable {
			return errSourceRestoreCredentials
		}
		key := fmt.Sprintf("%s:%d:%s", kind, oid, privilege)
		if !expected[key] {
			return errSourceRestoreCredentials
		}
		delete(expected, key)
	}
	if rows.Err() != nil || len(expected) != 0 {
		return errSourceRestoreCredentials
	}
	rows.Close()
	var unexpected bool
	if tx.QueryRow(ctx, `select exists (
		select 1 from pg_catalog.pg_shdepend d join pg_catalog.pg_roles r on r.oid=d.refobjid
		where d.refclassid='pg_catalog.pg_authid'::regclass and d.deptype='a' and r.rolname=$1
		and (d.classid not in ('pg_catalog.pg_class'::regclass,'pg_catalog.pg_proc'::regclass,'pg_catalog.pg_namespace'::regclass,'pg_catalog.pg_database'::regclass)
		or d.objsubid<>0 or (d.dbid<>0 and d.dbid<>(select oid from pg_catalog.pg_database where datname=current_database())))
	) or exists (select 1 from pg_catalog.pg_attribute a cross join lateral pg_catalog.aclexplode(a.attacl) x join pg_catalog.pg_roles r on r.oid=x.grantee where r.rolname=$1)`, role).Scan(&unexpected) != nil || unexpected {
		return errSourceRestoreCredentials
	}
	return nil
}

func sourceRestoreW2Role(ctx context.Context, bootstrap *pgxpool.Pool, p sourceRestorePrepared, c sourceRestoreCredentials, recovery, login bool) error {
	if bootstrap == nil || !sourceRestoreCredentialsCurrent(p, c) {
		return errSourceRestoreCredentials
	}
	credential := c.Producer
	if recovery {
		credential = c.Recovery
	}
	tx, err := bootstrap.Begin(ctx)
	if err != nil {
		return errSourceRestoreCredentials
	}
	defer tx.Rollback(ctx)
	var verified bool
	w := p.Summary.Source.Witness
	if tx.QueryRow(ctx, `select session_user=current_user and exists(select 1 from pg_catalog.pg_roles where rolname=session_user and rolsuper and rolcanlogin) and current_setting('server_version_num')::int/10000=16 and (select system_identifier::text from pg_catalog.pg_control_system())=$1 and (select oid from pg_catalog.pg_database where datname=current_database())=$2 and current_database()=$3`, w.SystemIdentifier, w.DatabaseOID, w.DatabaseName).Scan(&verified) != nil || !verified {
		return errSourceRestoreCredentials
	}
	var exists bool
	if tx.QueryRow(ctx, `select exists(select 1 from pg_catalog.pg_roles where rolname=$1)`, credential.Principal).Scan(&exists) != nil {
		return errSourceRestoreCredentials
	}
	if !exists {
		verifier, err := sourceRestoreSCRAMVerifier(credential.Password)
		if err != nil {
			return errSourceRestoreCredentials
		}
		loginOption := "nologin"
		if login {
			loginOption = "login"
		}
		ddl := "create role " + pgx.Identifier{credential.Principal}.Sanitize() + " with " + loginOption + " noinherit nosuperuser nocreatedb nocreaterole noreplication nobypassrls password '" + verifier + "'"
		if _, err := tx.Exec(ctx, ddl); err != nil {
			return errSourceRestoreCredentials
		}
		role := pgx.Identifier{credential.Principal}.Sanitize()
		if _, err := tx.Exec(ctx, "grant connect on database "+pgx.Identifier{w.DatabaseName}.Sanitize()+" to "+role); err != nil {
			return errSourceRestoreCredentials
		}
		if _, err := tx.Exec(ctx, "grant usage on schema public to "+role); err != nil {
			return errSourceRestoreCredentials
		}
		tables, functions := sourceRestoreW2Objects(recovery)
		for _, table := range tables {
			if _, err := tx.Exec(ctx, "grant select on table "+table+" to "+role); err != nil {
				return errSourceRestoreCredentials
			}
		}
		for _, function := range functions {
			if _, err := tx.Exec(ctx, "grant execute on function "+function+" to "+role); err != nil {
				return errSourceRestoreCredentials
			}
		}
	}
	var safe, actualLogin bool
	var verifier *string
	if tx.QueryRow(ctx, `select not r.rolsuper and not r.rolinherit and not r.rolcreatedb and not r.rolcreaterole and not r.rolreplication and not r.rolbypassrls and r.rolvaliduntil is null and not exists(select 1 from pg_catalog.pg_db_role_setting s where s.setrole=r.oid) and not exists(select 1 from pg_catalog.pg_auth_members m where m.member=r.oid or m.roleid=r.oid) and not exists(select 1 from pg_catalog.pg_shdepend d where d.refclassid='pg_catalog.pg_authid'::regclass and d.refobjid=r.oid and d.deptype='o'), r.rolcanlogin,r.rolpassword from pg_catalog.pg_authid r where r.rolname=$1`, credential.Principal).Scan(&safe, &actualLogin, &verifier) != nil || !safe || verifier == nil || !sourceRestoreSCRAMMatches(*verifier, credential.Password) {
		return errSourceRestoreCredentials
	}
	if actualLogin != login {
		if recovery || !login {
			return errSourceRestoreCredentials
		}
		if _, err := tx.Exec(ctx, "alter role "+pgx.Identifier{credential.Principal}.Sanitize()+" login"); err != nil {
			return errSourceRestoreCredentials
		}
	}
	if sourceRestoreW2VerifyACL(ctx, tx, credential.Principal, recovery) != nil || tx.Commit(ctx) != nil {
		return errSourceRestoreCredentials
	}
	return nil
}

func sourceRestoreRecoveryRole(ctx context.Context, bootstrap *pgxpool.Pool, p sourceRestorePrepared, c sourceRestoreCredentials) (*pgxpool.Pool, error) {
	if sourceRestoreW2Role(ctx, bootstrap, p, c, true, true) != nil {
		return nil, errSourceRestoreCredentials
	}
	config := bootstrap.Config().Copy()
	config.ConnConfig.User, config.ConnConfig.Password = c.Recovery.Principal, c.Recovery.Password
	platformmigrate.PinSourceRecoverySession(config)
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, errSourceRestoreCredentials
	}
	var principal string
	if pool.QueryRow(ctx, `select session_user::text`).Scan(&principal) != nil || principal != c.Recovery.Principal || sourceRestoreSameW2Sessions(ctx, bootstrap, sourceRestoreWitnessParticipant{pool: pool}) != nil {
		pool.Close()
		return nil, errSourceRestoreCredentials
	}
	return pool, nil
}

func sourceRestoreProducerRole(ctx context.Context, bootstrap *pgxpool.Pool, p sourceRestorePrepared, c sourceRestoreCredentials, status sourceretirement.RecoveryStatus, binding sourceretirement.RecoveryBinding) error {
	if status.ID != p.RecoveryID || status.Generation != uint64(p.Summary.Source.PredecessorGeneration+1) || binding.RecoveryID != p.RecoveryID || binding.CaptureID != p.Summary.Source.CaptureID || binding.RecoveryPrincipal != c.Recovery.Principal || binding.Target.SystemIdentifier != p.Application.SystemIdentifier || binding.Target.DatabaseOID != p.Application.DatabaseOID || binding.Target.DatabaseName != p.Application.DatabaseName || binding.Target.Epoch != uint64(p.Application.Epoch) {
		return errSourceRestoreCredentials
	}
	switch status.Phase {
	case "recovering", "coverage_sealed", "credentials_staged", "witness_activated", "app_active_login_closed", "credentials_published", "logins_open", "completed":
	default:
		return errSourceRestoreCredentials
	}
	if sourceRestoreW2Role(ctx, bootstrap, p, c, false, status.Phase == "completed") != nil {
		return errSourceRestoreCredentials
	}
	if status.Phase == "completed" {
		config := bootstrap.Config().Copy()
		config.ConnConfig.User, config.ConnConfig.Password = c.Producer.Principal, c.Producer.Password
		platformmigrate.PinSourceRecoverySession(config)
		pool, err := pgxpool.NewWithConfig(ctx, config)
		if err != nil {
			return errSourceRestoreCredentials
		}
		defer pool.Close()
		var principal string
		if pool.QueryRow(ctx, `select session_user::text`).Scan(&principal) != nil || principal != c.Producer.Principal || sourceRestoreSameW2Sessions(ctx, bootstrap, sourceRestoreWitnessParticipant{pool: pool}) != nil {
			return errSourceRestoreCredentials
		}
	}
	return nil
}

type sourceRestoreProjection struct {
	Version           int         `json:"version"`
	Binding           [32]byte    `json:"binding"`
	Manifest          [32]byte    `json:"manifest"`
	EnvironmentBefore [32]byte    `json:"environment_before"`
	EnvironmentAfter  [32]byte    `json:"environment_after"`
	FilesBefore       [6][32]byte `json:"files_before"`
}

type sourceRestoreProjectedFile struct {
	path     string
	password string
	uid      int
	gid      int
	mode     os.FileMode
}

func sourceRestoreProjectedFiles(root string, c sourceRestoreCredentials) []sourceRestoreProjectedFile {
	return []sourceRestoreProjectedFile{
		{filepath.Join(root, "data/secrets/db-init/houfeng_runtime_password"), c.Runtime.Password, 10002, 10002, 0400},
		{filepath.Join(root, "data/secrets/db-init/houfeng_platform_admin_password"), c.Admin.Password, 10002, 10002, 0400},
		{filepath.Join(root, "data/secrets/db-init/houfeng_record_deletion_worker_password"), c.Worker.Password, 10002, 10002, 0400},
		{filepath.Join(root, "data/secrets/db-init/houfeng_migrator_password"), c.Migrator.Password, 10002, 10002, 0400},
		{filepath.Join(root, "data/secrets/processor/houfeng_runtime_password"), c.Runtime.Password, 10002, 10001, 0040},
		{filepath.Join(root, "data/secrets/local-namespace-init/houfeng_platform_admin_password"), c.Admin.Password, 10002, 10001, 0440},
	}
}

func sourceRestoreProjectionReadFile(path string, uid, gid int, mode os.FileMode) ([]byte, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || resolved != path {
		return nil, errSourceRestoreCredentials
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, errSourceRestoreCredentials
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	var before, after unix.Stat_t
	if unix.Fstat(fd, &before) != nil || before.Mode&unix.S_IFMT != unix.S_IFREG || before.Mode&07777 != uint32(mode) || before.Uid != uint32(uid) || before.Gid != uint32(gid) || before.Nlink != 1 || before.Size <= 0 || before.Size > 1<<20 {
		return nil, errSourceRestoreCredentials
	}
	body, err := io.ReadAll(io.LimitReader(f, before.Size+1))
	if err != nil || int64(len(body)) != before.Size || unix.Fstat(fd, &after) != nil || backupTreeStat(before) != backupTreeStat(after) {
		return nil, errSourceRestoreCredentials
	}
	return body, nil
}

// Preserve every unrelated Compose assignment, including multiline quoted
// values, and replace exactly one assignment per rotated service credential.
func sourceRestoreProjectEnvironment(body []byte, c sourceRestoreCredentials) ([]byte, error) {
	values := map[string]string{"HOUFENG_RUNTIME_PASSWORD": c.Runtime.Password, "HOUFENG_PLATFORM_ADMIN_PASSWORD": c.Admin.Password, "HOUFENG_RECORD_DELETION_WORKER_PASSWORD": c.Worker.Password, "HOUFENG_MIGRATOR_PASSWORD": c.Migrator.Password}
	seen := make(map[string]bool)
	lines := strings.Split(string(body), "\n")
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		start := i
		line := strings.TrimSpace(lines[i])
		if strings.HasPrefix(line, "export ") || strings.HasPrefix(line, "export\t") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "export"))
		}
		end := strings.IndexAny(line, "=:")
		if end < 0 || strings.HasPrefix(line, "#") {
			out = append(out, lines[i])
			continue
		}
		key, value := strings.TrimSpace(line[:end]), strings.TrimSpace(line[end+1:])
		if len(value) > 0 && (value[0] == '\'' || value[0] == '"') {
			quote, quoted := value[0], value[1:]
			escaped := false
			for {
				closed := false
				for j := range len(quoted) {
					if escaped {
						escaped = false
					} else if quoted[j] == '\\' {
						escaped = true
					} else if quoted[j] == quote {
						closed = true
						break
					}
				}
				if closed {
					break
				}
				if i+1 == len(lines) {
					return nil, errSourceRestoreCredentials
				}
				i++
				escaped = false
				quoted = lines[i]
			}
		}
		if password, ok := values[key]; ok {
			if seen[key] {
				return nil, errSourceRestoreCredentials
			}
			seen[key] = true
			out = append(out, key+"="+password)
		} else {
			out = append(out, lines[start:i+1]...)
		}
	}
	result := strings.Join(out, "\n")
	for _, key := range []string{"HOUFENG_RUNTIME_PASSWORD", "HOUFENG_PLATFORM_ADMIN_PASSWORD", "HOUFENG_RECORD_DELETION_WORKER_PASSWORD", "HOUFENG_MIGRATOR_PASSWORD"} {
		if !seen[key] {
			if result != "" && !strings.HasSuffix(result, "\n") {
				result += "\n"
			}
			result += key + "=" + values[key] + "\n"
		}
	}
	return []byte(result), nil
}

func sourceRestoreProjectionPublishRecord(p sourceRestorePrepared, projection sourceRestoreProjection) error {
	body, err := json.Marshal(projection)
	if err != nil {
		return errSourceRestoreCredentials
	}
	file, err := os.CreateTemp(p.directory(), ".projection-")
	if err != nil {
		return errSourceRestoreCredentials
	}
	tmp := file.Name()
	defer os.Remove(tmp)
	_, err = file.Write(append(body, '\n'))
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return errSourceRestoreCredentials
	}
	if err = unix.Renameat2(unix.AT_FDCWD, tmp, unix.AT_FDCWD, filepath.Join(p.directory(), "credential-projection.json"), unix.RENAME_NOREPLACE); err != nil && !errors.Is(err, unix.EEXIST) {
		return errSourceRestoreCredentials
	}
	stored, err := readPrivateRecoveryFile(filepath.Join(p.directory(), "credential-projection.json"), 16384)
	if err != nil || !bytes.Equal(stored, append(body, '\n')) || restoreSyncDir(p.directory()) != nil {
		return errSourceRestoreCredentials
	}
	return nil
}

func sourceRestoreProjectionReplace(file sourceRestoreProjectedFile, expected [32]byte, value []byte) error {
	current, err := sourceRestoreProjectionReadFile(file.path, file.uid, file.gid, file.mode)
	if err != nil {
		return err
	}
	if bytes.Equal(current, value) {
		return restoreSyncDir(filepath.Dir(file.path))
	}
	if sha256.Sum256(current) != expected {
		return errSourceRestoreCredentials
	}
	dir := filepath.Dir(file.path)
	tmp, err := os.CreateTemp(dir, ".recovery-secret-")
	if err != nil {
		return errSourceRestoreCredentials
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err = tmp.Chown(file.uid, file.gid); err == nil {
		err = tmp.Chmod(file.mode)
	}
	if err == nil {
		_, err = tmp.Write(value)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil || os.Rename(name, file.path) != nil || restoreSyncDir(dir) != nil {
		return errSourceRestoreCredentials
	}
	return nil
}

func sourceRestoreProjectCredentials(p sourceRestorePrepared, c sourceRestoreCredentials, status sourceretirement.RecoveryStatus, binding sourceretirement.RecoveryBinding, root string) error {
	if root != p.deployment() && root != p.Target {
		return errSourceRestoreCredentials
	}
	if status.Phase != "app_active_login_closed" && status.Phase != "credentials_published" && status.Phase != "logins_open" && status.Phase != "completed" {
		return errSourceRestoreCredentials
	}
	evidence, err := sourceRestoreCredentialManifest(p, c, status, binding)
	if err != nil || privateRecoveryDirectory(p.directory()) != nil {
		return errSourceRestoreCredentials
	}
	files := sourceRestoreProjectedFiles(root, c)
	envPath := filepath.Join(root, ".env")
	env, err := sourceRestoreProjectionReadFile(envPath, 0, 0, 0600)
	if err != nil {
		return err
	}
	nextEnv, err := sourceRestoreProjectEnvironment(env, c)
	if err != nil {
		return err
	}
	var projection sourceRestoreProjection
	stored, err := readPrivateRecoveryFile(filepath.Join(p.directory(), "credential-projection.json"), 16384)
	if errors.Is(err, os.ErrNotExist) {
		projection = sourceRestoreProjection{Version: 1, Binding: c.Binding, Manifest: evidence.Manifest, EnvironmentBefore: sha256.Sum256(env), EnvironmentAfter: sha256.Sum256(nextEnv)}
		for i, file := range files {
			body, err := sourceRestoreProjectionReadFile(file.path, file.uid, file.gid, file.mode)
			if err != nil {
				return err
			}
			projection.FilesBefore[i] = sha256.Sum256(body)
		}
		if sourceRestoreProjectionPublishRecord(p, projection) != nil {
			return errSourceRestoreCredentials
		}
	} else {
		if err != nil || json.Unmarshal(stored, &projection) != nil {
			return errSourceRestoreCredentials
		}
		canonical, err := json.Marshal(projection)
		if err != nil || !bytes.Equal(append(canonical, '\n'), stored) || projection.Version != 1 || projection.Binding != c.Binding || projection.Manifest != evidence.Manifest || sha256.Sum256(nextEnv) != projection.EnvironmentAfter {
			return errSourceRestoreCredentials
		}
		if restoreSyncDir(p.directory()) != nil {
			return errSourceRestoreCredentials
		}
	}
	for i, file := range files {
		if sourceRestoreProjectionReplace(file, projection.FilesBefore[i], []byte(file.password)) != nil {
			return errSourceRestoreCredentials
		}
	}
	if sourceRestoreProjectionReplace(sourceRestoreProjectedFile{path: envPath, uid: 0, gid: 0, mode: 0600}, projection.EnvironmentBefore, nextEnv) != nil {
		return errSourceRestoreCredentials
	}
	return nil
}

// Readback is intentionally separate from projection: activation must not
// repair a drifted secret or change the previously sealed environment.
func sourceRestoreVerifyProjectedCredentials(p sourceRestorePrepared, c sourceRestoreCredentials, status sourceretirement.RecoveryStatus, binding sourceretirement.RecoveryBinding, root string) error {
	if root != p.deployment() && root != p.Target {
		return errSourceRestoreCredentials
	}
	if status.Phase != "app_active_login_closed" && status.Phase != "credentials_published" && status.Phase != "logins_open" && status.Phase != "completed" {
		return errSourceRestoreCredentials
	}
	evidence, err := sourceRestoreCredentialManifest(p, c, status, binding)
	if err != nil {
		return errSourceRestoreCredentials
	}
	stored, err := readPrivateRecoveryFile(filepath.Join(p.directory(), "credential-projection.json"), 16384)
	if err != nil {
		return errSourceRestoreCredentials
	}
	var projection sourceRestoreProjection
	if json.Unmarshal(stored, &projection) != nil {
		return errSourceRestoreCredentials
	}
	canonical, err := json.Marshal(projection)
	if err != nil || !bytes.Equal(append(canonical, '\n'), stored) || projection.Version != 1 || projection.Binding != c.Binding || projection.Manifest != evidence.Manifest {
		return errSourceRestoreCredentials
	}
	env, err := sourceRestoreProjectionReadFile(filepath.Join(root, ".env"), 0, 0, 0600)
	if err != nil || sha256.Sum256(env) != projection.EnvironmentAfter {
		return errSourceRestoreCredentials
	}
	for _, file := range sourceRestoreProjectedFiles(root, c) {
		body, err := sourceRestoreProjectionReadFile(file.path, file.uid, file.gid, file.mode)
		if err != nil || !bytes.Equal(body, []byte(file.password)) {
			return errSourceRestoreCredentials
		}
	}
	return nil
}

// Verify actual role restrictions and SCRAM verifiers without changing them.
// When login is open, also authenticate every role against the isolated APP.
func sourceRestoreVerifyAPP(ctx context.Context, app *pgx.Conn, p sourceRestorePrepared, c sourceRestoreCredentials, login bool) error {
	if app == nil || !sourceRestoreCredentialsCurrent(p, c) {
		return errSourceRestoreCredentials
	}
	tx, err := app.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return errSourceRestoreCredentials
	}
	defer tx.Rollback(ctx)
	var bootstrap bool
	if tx.QueryRow(ctx, `select session_user='postgres' and current_user=session_user and exists(select 1 from pg_catalog.pg_roles where rolname=session_user and oid=10 and rolsuper and rolcanlogin)`).Scan(&bootstrap) != nil || !bootstrap {
		return errSourceRestoreCredentials
	}
	for _, entry := range sourceRestoreAPPEntries(c) {
		var safe, actual bool
		var verifier *string
		if tx.QueryRow(ctx, `select not r.rolsuper and not r.rolinherit and not r.rolcreatedb and not r.rolcreaterole and not r.rolreplication and not r.rolbypassrls and r.rolvaliduntil is null and not exists(select 1 from pg_catalog.pg_db_role_setting s where s.setrole=r.oid) and not exists(select 1 from pg_catalog.pg_auth_members m where m.member=r.oid or m.roleid=r.oid),r.rolcanlogin,r.rolpassword from pg_catalog.pg_authid r where r.rolname=$1`, entry.Principal).Scan(&safe, &actual, &verifier) != nil || !safe || actual != login || verifier == nil || !sourceRestoreSCRAMMatches(*verifier, entry.Password) {
			return errSourceRestoreCredentials
		}
	}
	if tx.Commit(ctx) != nil {
		return errSourceRestoreCredentials
	}
	if login {
		return sourceRestoreAuthenticateAPP(ctx, app, c)
	}
	return nil
}
