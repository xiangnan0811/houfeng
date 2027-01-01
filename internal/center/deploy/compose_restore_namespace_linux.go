//go:build linux

package deploy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sys/unix"

	"houfeng/internal/center/attachments"
	"houfeng/internal/center/recordauthority"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/store/migrate"
)

const composeRestoreIntentPath = "/run/houfeng-restore/intent.json"
const composeRestoreMigratorPassword = "/run/secrets/houfeng_migrator_password"

var composeBackupSnapshotPattern = regexp.MustCompile(`^[0-9A-Fa-f]{8}-[0-9A-Fa-f]{8}-[0-9]+$`)
var composeRestoreSessionPattern = regexp.MustCompile(`^mas_[A-Za-z0-9_-]{1,80}$`)

type composeRestoreIntent struct {
	Version          int    `json:"version"`
	DeploymentID     string `json:"deployment_id"`
	OperationID      string `json:"operation_id"`
	ManifestSHA256   string `json:"manifest_sha256"`
	DisasterRecovery bool   `json:"disaster_recovery,omitempty"`
	ExcludedSessions string `json:"excluded_sessions,omitempty"`
}

type composeRestoreReceipt struct {
	Version             int                  `json:"version"`
	Intent              composeRestoreIntent `json:"intent"`
	NamespaceID         string               `json:"namespace_id"`
	SourceIncarnationID string               `json:"source_incarnation_id"`
	IncarnationID       string               `json:"incarnation_id"`
	RequestID           string               `json:"request_id"`
	MarkerSHA256        string               `json:"marker_sha256"`
}

func composeRestoreReadFile(path string, uid, mode uint32, max int64) ([]byte, error) {
	fd, err := unix.Openat2(unix.AT_FDCWD, path, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), "restore-input")
	defer file.Close()
	var before, after unix.Stat_t
	if unix.Fstat(fd, &before) != nil || before.Mode&unix.S_IFMT != unix.S_IFREG || before.Mode&07777 != mode || before.Uid != uid || before.Nlink != 1 || before.Size <= 0 || before.Size > max {
		return nil, errors.New("invalid restore input metadata")
	}
	body, err := io.ReadAll(io.LimitReader(file, max+1))
	if err != nil || int64(len(body)) != before.Size || unix.Fstat(fd, &after) != nil || !sameComposeNamespaceFile(before, after) {
		return nil, errors.New("restore input changed while reading")
	}
	return body, nil
}

func composeRestoreReadIntent() (composeRestoreIntent, error) {
	var intent composeRestoreIntent
	body, err := composeRestoreReadFile(composeRestoreIntentPath, 0, 0400, 2<<20)
	if err != nil {
		return intent, err
	}
	if json.Unmarshal(body, &intent) != nil {
		return intent, errors.New("invalid restore intent")
	}
	canonical, err := json.Marshal(intent)
	if err != nil || !bytes.Equal(body, append(canonical, '\n')) || intent.Version != 1 || len(intent.DeploymentID) != 67 || !strings.HasPrefix(intent.DeploymentID, "dp-") || !validComposeNamespaceUUID(intent.OperationID) || len(intent.ManifestSHA256) != 64 {
		return intent, errors.New("invalid restore intent")
	}
	if !intent.DisasterRecovery && intent.ExcludedSessions != "" {
		return intent, errors.New("unexpected disaster recovery selection")
	}
	if intent.DisasterRecovery {
		var sessions []string
		if json.Unmarshal([]byte(intent.ExcludedSessions), &sessions) != nil || sessions == nil {
			return intent, errors.New("invalid disaster recovery selection")
		}
		canonicalSessions, err := json.Marshal(sessions)
		if err != nil || string(canonicalSessions) != intent.ExcludedSessions {
			return intent, errors.New("invalid disaster recovery selection")
		}
		for i, id := range sessions {
			if !composeRestoreSessionPattern.MatchString(id) || (i > 0 && sessions[i-1] >= id) {
				return intent, errors.New("invalid disaster recovery selection")
			}
		}
	}
	if _, err := hex.DecodeString(intent.DeploymentID[3:]); err != nil || strings.ToLower(intent.DeploymentID) != intent.DeploymentID {
		return intent, errors.New("invalid restore deployment identity")
	}
	if _, err := hex.DecodeString(intent.ManifestSHA256); err != nil || strings.ToLower(intent.ManifestSHA256) != intent.ManifestSHA256 {
		return intent, errors.New("invalid restore manifest digest")
	}
	return intent, nil
}

// RestoreComposeLocalNamespace runs only inside the isolated restore participant.
func RestoreComposeLocalNamespace(ctx context.Context) error {
	return composeRestoreCommand(ctx, false)
}

// VerifyComposeRestoredLocalNamespace independently reads the completed restore.
func VerifyComposeRestoredLocalNamespace(ctx context.Context) error {
	return composeRestoreCommand(ctx, true)
}

// VerifyComposeBackupLocalNamespace checks the live, fenced ordinary source.
func VerifyComposeBackupLocalNamespace(ctx context.Context) error {
	return composeRestoreParticipant(ctx, false, true)
}

func composeRestoreCommand(ctx context.Context, verify bool) error {
	return composeRestoreParticipant(ctx, verify, false)
}

func composeRestoreParticipant(ctx context.Context, verify, backup bool) error {
	if ctx == nil || os.Getuid() != 0 || os.Geteuid() != 0 {
		return errors.New("restore participant requires root")
	}
	var intent composeRestoreIntent
	var err error
	snapshotID := ""
	if backup {
		body, readErr := composeRestoreReadFile("/run/houfeng-restore/snapshot", 0, 0400, 128)
		if readErr != nil || !composeBackupSnapshotPattern.Match(body) {
			return errors.New("backup snapshot identity unavailable")
		}
		snapshotID = string(body)
	}
	if !backup {
		intent, err = composeRestoreReadIntent()
		if err != nil {
			return fmt.Errorf("restore intent: %w", err)
		}
	}
	state, err := recordauthority.LoadComposeState("/var/lib/houfeng/records-authority")
	if err != nil || state.MembershipVersion != 2 || state.MembershipRotation == nil || recordauthority.VerifyActivationReceipt("/var/lib/houfeng/records-authority", state) != nil || recordauthority.VerifyMembershipRotationReceipt("/var/lib/houfeng/records-authority", state) != nil {
		return errors.New("restore authority identity mismatch")
	}
	if backup {
		intent.DeploymentID = string(state.DeploymentID)
	}
	if string(state.DeploymentID) != intent.DeploymentID {
		return errors.New("restore authority identity mismatch")
	}
	published, err := os.ReadFile("/var/lib/houfeng/center-config/deployment-id")
	if err != nil || string(published) != intent.DeploymentID+"\n" {
		return errors.New("restore published deployment identity mismatch")
	}
	password, err := composeRestoreReadFile(composeRestoreMigratorPassword, 10002, 0400, 4096)
	if err != nil || !validComposePassword(string(password)) {
		clear(password)
		return errors.New("restore migrator credential unavailable")
	}
	defer clear(password)
	pool, err := openComposePostgres(ctx, composePostgresEndpoint{Host: composeDatabaseHost, Port: composeDatabasePort, Database: composeDatabaseName, Role: composeMigratorRole, Password: string(password)})
	if err != nil {
		return fmt.Errorf("restore database connection: %w", err)
	}
	defer pool.Close()
	if err := composeRestoreVerifyCurrent(ctx, pool, state, snapshotID); err != nil {
		return err
	}
	if backup {
		return composeBackupInspectNamespace(ctx, pool, intent, snapshotID)
	}
	return restoreComposeLocalNamespace(ctx, pool, composeNamespaceRoot, composeNamespaceIdentityDir, intent, verify)
}

// Read the current catalog and signed projection with the existing ordinary
// verifiers. The private participant holds no runtime credential beyond this call.
func composeRestoreVerifyCurrent(ctx context.Context, pool *pgxpool.Pool, state recordauthority.VerifiedComposeState, snapshotID string) error {
	pair, err := inspectPublishedComposeBirthLaunch(ctx, pool, state, nil, "/var/lib/houfeng/center-config", true, composeExecutablePaths{center: composeCenterExecutable, processor: composeProcessorExecutable})
	if err != nil {
		return fmt.Errorf("restore launch readback: %w", err)
	}
	activation, err := state.ActivationCommand.MarshalBinary()
	if err != nil {
		return errors.New("restore activation command invalid")
	}
	rotation, err := state.MembershipRotation.MarshalBinary()
	if err != nil {
		return errors.New("restore rotation command invalid")
	}
	contract, err := ordinaryCurrentTargetContract()
	if err != nil {
		return err
	}
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	if err := composeBackupImportSnapshot(ctx, tx, snapshotID); err != nil {
		return err
	}
	snapshot, err := migrate.ReadOrdinaryComposeC92SnapshotInTransaction(ctx, tx)
	if err != nil || snapshot.LegacyC84 || snapshot.LegacyC85 || snapshot.LegacyC87 || snapshot.LegacyC88 || snapshot.LegacyC89 || snapshot.LegacyC90 || snapshot.LegacyC91 {
		return errors.New("restore APP catalog differs from current build")
	}
	var proof ordinaryUpgradeIntent
	proof.Predecessor.RegistryRevision = pair.revision
	proof.Target.ActivationCommand, proof.Target.RotationCommand = activation, rotation
	proof.Target.CenterLaunch, proof.Target.ProcessorLaunch = pair.centerBytes, pair.processorBytes
	if err := ordinaryVerifyAppliedProjection(ctx, tx, proof, contract, false, false); err != nil {
		return fmt.Errorf("restore signed projection: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	return composeRestoreVerifyCredentials(ctx, state)
}

func composeRestoreVerifyCredentials(ctx context.Context, state recordauthority.VerifiedComposeState) error {
	names := []string{"postgres_bootstrap_password", "houfeng_runtime_password", "houfeng_platform_admin_password", "houfeng_record_deletion_worker_password", "houfeng_migrator_password"}
	values := make([]string, len(names))
	for i, name := range names {
		body, err := composeRestoreReadFile(filepath.Join("/run/houfeng-restore/db-init", name), 10002, 0400, 4096)
		if err != nil || !validComposePassword(string(body)) {
			clear(body)
			return errors.New("restore staged credential unavailable")
		}
		values[i] = string(body)
		clear(body)
	}
	passwords := ComposeInitPasswords{Bootstrap: values[0], Runtime: values[1], PlatformAdmin: values[2], DeletionWorker: values[3], Migrator: values[4]}
	if _, err := NewComposeInitConfig(passwords); err != nil || !distinctComposePasswords(values[0], values[1], values[2], values[3], values[4], state.DatabasePassword()) {
		return errors.New("restore staged credentials invalid")
	}
	for _, item := range []struct {
		path  string
		mode  uint32
		value string
	}{
		{"/run/houfeng-restore/processor/houfeng_runtime_password", 0040, values[1]},
		{"/run/houfeng-restore/local-namespace-init/houfeng_platform_admin_password", 0440, values[2]},
	} {
		body, err := composeRestoreReadFile(item.path, 10002, item.mode, 4096)
		matches := err == nil && string(body) == item.value
		clear(body)
		if !matches {
			return errors.New("restore staged credential copies differ")
		}
	}
	roles := []string{composeBootstrapRole, composeRuntimeRole, composeAdminRole, composeDeletionWorkerRole, composeMigratorRole, composeAuthorityRole}
	values = append(values, state.DatabasePassword())
	for i, role := range roles {
		p, err := openComposePostgres(ctx, composePostgresEndpoint{Host: composeDatabaseHost, Port: composeDatabasePort, Database: composeDatabaseName, Role: role, Password: values[i]})
		if err != nil {
			return fmt.Errorf("restore credential authentication failed for %s", role)
		}
		p.Close()
	}
	return nil
}

func composeBackupInspectNamespace(ctx context.Context, pool *pgxpool.Pool, intent composeRestoreIntent, snapshotID string) error {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	if err := composeBackupImportSnapshot(ctx, tx, snapshotID); err != nil {
		return err
	}
	if err = composeRestoreQualify(ctx, tx, intent); err != nil {
		return err
	}
	n, err := composeRestoreLoadNamespace(ctx, tx, composeNamespaceRoot)
	if err != nil {
		return err
	}
	dir, err := unix.Openat2(unix.AT_FDCWD, composeNamespaceIdentityDir, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	if !composeNamespaceStat(dir, unix.S_IFDIR, composeNamespaceUID, composeNamespaceGID, 0700, false) {
		return errors.New("invalid backup namespace journal directory")
	}
	identity, absent, err := readComposeNamespaceIdentity(dir, composeNamespaceUID, composeNamespaceGID)
	if err != nil || absent || identity.NamespaceID != n.NamespaceID || identity.IncarnationID != n.IncarnationID || identity.RequestID != n.RequestID {
		return errors.New("backup namespace journal mismatch")
	}
	if err = composeRestoreClassify(ctx, tx, n); err != nil {
		return err
	}
	if err = composeRestoreMappedResponsibilities(ctx, tx, n); err != nil {
		return err
	}
	anchors, err := composeRestoreAnchors(ctx, tx, n)
	if err != nil {
		return err
	}
	objects, err := composeRestoreObjects(ctx, tx, n)
	if err != nil {
		return err
	}
	for _, object := range objects {
		if err = composeRestoreValidateObject(ctx, tx, n, object); err != nil {
			return err
		}
	}
	if _, err = attachments.InspectCopiedLocalNamespace(ctx, n, anchors, objects); err != nil {
		return fmt.Errorf("backup physical inventory: %w", err)
	}
	return tx.Commit(ctx)
}

func composeBackupImportSnapshot(ctx context.Context, tx pgx.Tx, snapshot string) error {
	if snapshot == "" {
		return nil
	}
	if !composeBackupSnapshotPattern.MatchString(snapshot) {
		return errors.New("invalid backup snapshot")
	}
	_, err := tx.Exec(ctx, "set transaction snapshot '"+snapshot+"'")
	return err
}

func composeRestoreQualify(ctx context.Context, tx pgx.Tx, intent composeRestoreIntent) error {
	var ok bool
	var center, processor []byte
	err := tx.QueryRow(ctx, `select current_user=session_user and current_setting('role')='none' and current_database()=$1
		and r.rolname=$2 and r.rolcanlogin and not r.rolsuper and not r.rolcreaterole and not r.rolcreatedb
		and not r.rolreplication and not r.rolbypassrls and not r.rolinherit
		and not exists(select 1 from pg_auth_members m where m.member=r.oid or m.roleid=r.oid)
		and s.deployment_id=$3 and s.active_profile='postgres_sync' and s.active_domain_identity_epoch=2
		and l.opened and l.manifest_digest=h.manifest_digest and l.runtime_principal='houfeng_runtime' and l.worker_principal='houfeng_record_deletion_worker'
		and not exists(select 1 from public.source_authority_admission)
		and not exists(select 1 from record_platform_internal.record_birth_lineage)
		and not exists(select 1 from public.record_platform_domain_identity), l.center_binding,l.processor_binding
		from pg_roles r cross join public.deployment_contract_state s cross join record_platform_internal.record_birth_launch_state l cross join public.app_acl_manifest_head h
		where r.rolname=session_user and s.project_id='default' and l.singleton and h.singleton`, composeDatabaseName, composeMigratorRole, intent.DeploymentID).Scan(&ok, &center, &processor)
	if err != nil || !ok {
		return errors.New("restore database is outside ordinary Compose scope")
	}
	for _, entry := range []struct {
		wire       []byte
		name, kind string
	}{{center, "birth-launch.json", "center"}, {processor, "birth-launch-processor.json", "content-processor"}} {
		expected, err := recordbirth.DecodeLaunchBinding(entry.wire)
		if err != nil || expected.BirthInstalled || expected.DeploymentID != intent.DeploymentID {
			return errors.New("restore launch binding is outside ordinary scope")
		}
		actual, digest, err := recordbirth.ReadPublishedLaunchBinding(filepath.Join("/var/lib/houfeng/center-config", entry.name), entry.kind)
		if err != nil || actual != expected || digest != sha256.Sum256(entry.wire) {
			return errors.New("restore launch binding mismatch")
		}
	}
	return nil
}

func composeRestoreLoadNamespace(ctx context.Context, tx pgx.Tx, root string) (attachments.LocalNamespace, error) {
	var n attachments.LocalNamespace
	err := tx.QueryRow(ctx, `select n.namespace_id::text,n.current_incarnation_id::text,n.provision_request_id::text,n.root_path,n.admission_state,n.source_recovery_id,
		i.boot_id::text,i.filesystem_device,i.root_inode,i.digest_inode,i.locks_inode,i.marker_inode,i.owner_uid,i.owner_gid,encode(i.marker_digest,'hex'),i.marker_nonce::text
		from public.local_blob_namespaces n join public.local_blob_namespace_incarnations i on (i.namespace_id,i.incarnation_id)=(n.namespace_id,n.current_incarnation_id)
		where n.root_path=$1 and (select count(*) from public.local_blob_namespaces)=1`, root).Scan(&n.NamespaceID, &n.IncarnationID, &n.RequestID, &n.RootPath, &n.AdmissionState, &n.SourceRecoveryID, &n.BootID, &n.Device, &n.RootInode, &n.DigestInode, &n.LocksInode, &n.MarkerInode, &n.OwnerUID, &n.OwnerGID, &n.MarkerDigest, &n.MarkerNonce)
	if err != nil || n.SourceRecoveryID != nil || n.AdmissionState != "active" || n.OwnerUID != composeNamespaceUID || n.OwnerGID != composeNamespaceGID {
		return n, errors.New("restore namespace admission mismatch")
	}
	return n, nil
}

func composeRestoreAnchors(ctx context.Context, tx pgx.Tx, n attachments.LocalNamespace) ([]attachments.LocalAnchor, error) {
	rows, err := tx.Query(ctx, `select namespace_id::text,incarnation_id::text,canonical_key,filesystem_device,lock_inode,lock_nonce::text from public.local_blob_key_anchors where namespace_id=$1 and incarnation_id=$2 order by canonical_key`, n.NamespaceID, n.IncarnationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []attachments.LocalAnchor
	for rows.Next() {
		var a attachments.LocalAnchor
		if err := rows.Scan(&a.NamespaceID, &a.IncarnationID, &a.Key, &a.Device, &a.Inode, &a.Nonce); err != nil {
			return nil, err
		}
		result = append(result, a)
	}
	return result, rows.Err()
}

// Historical artifact rows survive collection. Keep their bytes in the closed
// inventory until exact cleanup evidence establishes that they were removed.
func composeRestoreObjects(ctx context.Context, tx pgx.Tx, n attachments.LocalNamespace) ([]attachments.ObjectVersion, error) {
	rows, err := tx.Query(ctx, `select blob_key,object_version,sha256_digest,size_bytes from public.blob_objects where backend_kind='local' and namespace_id=$1
	 union all select 'sha256/'||encode(sha256_digest,'hex'),object_version,sha256_digest,size_bytes from public.attachment_upload_parts where namespace_id=$1
	 union all select a.blob_key,a.object_version_id,a.sha256,a.byte_size from public.record_import_artifacts a where a.backend_kind='local' and a.namespace_id=$1 and
	   (a.expires_at>statement_timestamp() or (not exists(select 1 from public.record_write_obligations w where w.namespace_id=a.namespace_id and w.canonical_key=a.blob_key and w.object_version=a.object_version_id and w.cleanup_completed_at>=a.created_at and w.cleanup_outcome in ('deleted','already_absent')) and not exists(select 1 from public.blob_gc_deletions g where g.namespace_id=a.namespace_id and g.blob_key=a.blob_key and g.object_version=a.object_version_id and g.deletion_state='completed' and g.completed_at>=a.created_at and g.physical_delete_result in ('deleted','already_absent'))))
	 union all select a.blob_key,a.object_version_id,a.sha256,a.byte_size from public.record_export_artifacts a where a.backend_kind='local' and a.namespace_id=$1 and
	   ((a.revoked_at is null and a.expires_at>statement_timestamp()) or (not exists(select 1 from public.record_write_obligations w where w.namespace_id=a.namespace_id and w.canonical_key=a.blob_key and w.object_version=a.object_version_id and w.cleanup_completed_at>=a.created_at and w.cleanup_outcome in ('deleted','already_absent')) and not exists(select 1 from public.blob_gc_deletions g where g.namespace_id=a.namespace_id and g.blob_key=a.blob_key and g.object_version=a.object_version_id and g.deletion_state='completed' and g.completed_at>=a.created_at and g.physical_delete_result in ('deleted','already_absent'))))
	 union all select canonical_key,object_version,sha256_digest,size_bytes from public.record_write_obligations where namespace_id=$1 and backend_kind='local' and object_version is not null and returned_at is not null and cleanup_completed_at is null`, n.NamespaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	objects := make(map[string]attachments.ObjectVersion)
	for rows.Next() {
		var o attachments.ObjectVersion
		var digest []byte
		var version *string
		if err = rows.Scan(&o.Key, &version, &digest, &o.SizeBytes); err != nil {
			return nil, err
		}
		if version == nil || len(digest) != 32 {
			return nil, errors.New("restore object lacks exact version")
		}
		o.VersionID = *version
		copy(o.SHA256[:], digest)
		if o.Validate() != nil {
			return nil, errors.New("restore object geometry mismatch")
		}
		if old, ok := objects[o.Key]; ok && old != o {
			return nil, errors.New("restore object identity conflict")
		}
		objects[o.Key] = o
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	result := make([]attachments.ObjectVersion, 0, len(objects))
	for _, o := range objects {
		result = append(result, o)
	}
	return result, nil
}

func composeRestoreClassify(ctx context.Context, tx pgx.Tx, n attachments.LocalNamespace) error {
	var writes, publications, deletions int64
	var unfinishedPurge bool
	err := tx.QueryRow(ctx, `select
	 (select count(*) from public.record_write_obligations o where o.namespace_id=$1 and o.cleanup_completed_at is null and
	  (o.cleanup_owner_id is not null or o.operation_id is not null or o.dispatched_at is null or o.returned_at is null or o.object_version is null or
	   (not (o.published_at is not null and (exists(select 1 from public.attachment_upload_parts p where p.namespace_id=o.namespace_id and 'sha256/'||encode(p.sha256_digest,'hex')=o.canonical_key and p.object_version=o.object_version) or exists(select 1 from public.blob_objects b where b.namespace_id=o.namespace_id and b.blob_key=o.canonical_key and b.object_version=o.object_version) or exists(select 1 from public.record_import_artifacts a where a.namespace_id=o.namespace_id and a.obligation_id=o.obligation_id and a.blob_key=o.canonical_key and a.object_version_id=o.object_version) or exists(select 1 from public.record_export_artifacts a where a.namespace_id=o.namespace_id and a.obligation_id=o.obligation_id and a.blob_key=o.canonical_key and a.object_version_id=o.object_version)))
	    and not exists(select 1 from public.local_blob_gc_obligations l join public.blob_gc_deletions g on g.deletion_id=l.deletion_id where l.obligation_id=o.obligation_id and l.seal_obligation and g.namespace_id=o.namespace_id and g.blob_key=o.canonical_key and g.local_contract_version=2 and g.purge_mode='ordinary' and g.deletion_state='pending' and g.owner_id is null and g.cleanup_dispatch_id is null and not g.final_identity_bound and g.operation_id is null and coalesce(record_platform_internal.local_blob_origin_closed(o.obligation_id),false))))) ,
	 (select count(*) from public.blob_publication_intents where namespace_id=$1 and publication_state<>'completed'),
	 (select exists(select 1 from public.record_purge_operations where deletion_contract_version=2 and operation_state='online_purging')),
	 (select count(*) from public.blob_gc_deletions g where g.namespace_id=$1 and g.deletion_state<>'completed' and not (g.incarnation_id=$2 and g.local_contract_version=2 and g.purge_mode='ordinary' and g.deletion_state='pending' and g.owner_id is null and g.owner_generation is null and g.lease_expires_at is null and g.cleanup_dispatch_id is null and g.inventory_digest is null and not g.final_identity_bound and g.operation_id is null and exists(select 1 from public.local_blob_gc_obligations l join public.record_write_obligations o on o.obligation_id=l.obligation_id where l.deletion_id=g.deletion_id and l.seal_obligation and o.namespace_id=g.namespace_id and o.canonical_key=g.blob_key and o.cleanup_completed_at is null and o.operation_id is null and o.cleanup_owner_id is null and o.dispatched_at is not null and o.returned_at is not null and o.object_version is not null and coalesce(record_platform_internal.local_blob_origin_closed(o.obligation_id),false)) and not exists(select 1 from public.local_blob_gc_obligations l join public.record_write_obligations o on o.obligation_id=l.obligation_id where l.deletion_id=g.deletion_id and (not l.seal_obligation or o.namespace_id<>g.namespace_id or o.canonical_key<>g.blob_key or o.cleanup_completed_at is not null or o.operation_id is not null or o.cleanup_owner_id is not null or o.dispatched_at is null or o.returned_at is null or o.object_version is null or not coalesce(record_platform_internal.local_blob_origin_closed(o.obligation_id),false)))))`, n.NamespaceID, n.IncarnationID).Scan(&writes, &publications, &unfinishedPurge, &deletions)
	if err != nil {
		return err
	}
	if writes+publications+deletions != 0 {
		return fmt.Errorf("restore has unsupported responsibilities: writes=%d publications=%d deletions=%d", writes, publications, deletions)
	}
	if unfinishedPurge {
		return errors.New("restore has unfinished V2 purge operations")
	}
	return nil
}

func composeRestoreValidateObject(ctx context.Context, tx pgx.Tx, n attachments.LocalNamespace, o attachments.ObjectVersion) error {
	if !strings.HasPrefix(o.VersionID, "local-v2-rwo_") {
		return errors.New("restore object version is not local v2")
	}
	owner := strings.TrimPrefix(o.VersionID, "local-v2-")
	var valid bool
	err := tx.QueryRow(ctx, `select exists(select 1 from public.record_write_obligations w where w.obligation_id=$1 and w.namespace_id=$2 and w.canonical_key=$3 and w.object_version=$4 and w.sha256_digest=$5 and w.size_bytes=$6 and w.dispatched_at is not null and w.returned_at is not null and (w.operation_id is null or (w.cleanup_outcome='retained_referenced' and record_platform_internal.record_deletion_completed_obligation_v2(w.obligation_id))) and (w.incarnation_id=$7 or exists(select 1 from public.local_blob_restore_provenance p where p.namespace_id=w.namespace_id and p.incarnation_id=$7 and p.obligation_id=w.obligation_id and p.source_incarnation_id=w.incarnation_id and p.canonical_key=w.canonical_key and p.object_version=w.object_version)))`, owner, n.NamespaceID, o.Key, o.VersionID, o.SHA256[:], o.SizeBytes, n.IncarnationID).Scan(&valid)
	if err != nil {
		return err
	}
	if !valid {
		return errors.New("restore object owning write is unavailable")
	}
	return nil
}

// Unfinished writes and pending cleanup links must remain actionable from the
// current incarnation through their original write or exact restore mapping.
func composeRestoreMappedResponsibilities(ctx context.Context, tx pgx.Tx, n attachments.LocalNamespace) error {
	var missing int64
	err := tx.QueryRow(ctx, `select count(*) from public.record_write_obligations o
		where o.namespace_id=$1 and (o.cleanup_completed_at is null or exists(
		  select 1 from public.local_blob_gc_obligations l join public.blob_gc_deletions g using(deletion_id)
		  where l.obligation_id=o.obligation_id and g.deletion_state='pending'))
		and not (o.incarnation_id=$2 or exists(select 1 from public.local_blob_restore_provenance p
		  where p.namespace_id=o.namespace_id and p.incarnation_id=$2 and p.obligation_id=o.obligation_id
		  and p.source_incarnation_id=o.incarnation_id and p.canonical_key=o.canonical_key and p.object_version=o.object_version))`, n.NamespaceID, n.IncarnationID).Scan(&missing)
	if err != nil {
		return err
	}
	if missing != 0 {
		return fmt.Errorf("restore has %d unmapped write responsibilities", missing)
	}
	return nil
}

func composeRestorePublish(dir int, name string, body []byte) error {
	id, err := composeNamespaceUUID()
	if err != nil {
		return err
	}
	temp := ".restore-" + id
	fd, err := unix.Openat2(dir, temp, &unix.OpenHow{Flags: unix.O_WRONLY | unix.O_CREAT | unix.O_EXCL | unix.O_CLOEXEC | unix.O_NOFOLLOW, Mode: 0600, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV})
	if err != nil {
		return err
	}
	defer unix.Unlinkat(dir, temp, 0)
	f := os.NewFile(uintptr(fd), "restore-journal")
	if err = unix.Fchown(fd, composeNamespaceUID, composeNamespaceGID); err == nil {
		_, err = f.Write(body)
	}
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}
	if err = unix.Renameat(dir, temp, dir, name); err != nil {
		return err
	}
	return unix.Fsync(dir)
}

func composeRestoreReadReceipt(dir string) (composeRestoreReceipt, error) {
	var receipt composeRestoreReceipt
	body, err := composeRestoreReadFile(filepath.Join(dir, "restore.json"), composeNamespaceUID, 0600, 2<<20)
	if err != nil {
		return receipt, err
	}
	if json.Unmarshal(body, &receipt) != nil {
		return receipt, errors.New("invalid restore receipt")
	}
	canonical, err := json.Marshal(receipt)
	if err != nil || !bytes.Equal(body, append(canonical, '\n')) || receipt.Version != 1 {
		return receipt, errors.New("invalid restore receipt")
	}
	return receipt, nil
}

func restoreComposeLocalNamespace(ctx context.Context, pool *pgxpool.Pool, root, identityDir string, intent composeRestoreIntent, verify bool) error {
	if ctx == nil || pool == nil {
		return errors.New("invalid restore transaction")
	}
	options := pgx.TxOptions{}
	if verify {
		options.AccessMode = pgx.ReadOnly
		options.IsoLevel = pgx.RepeatableRead
	}
	tx, err := pool.BeginTx(ctx, options)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	if err = composeRestoreQualify(ctx, tx, intent); err != nil {
		return err
	}
	// composeRestoreVerifyCurrent already checked the signed current catalog in
	// its read-only snapshot. Recheck the deployment under the rebind locks.
	if !verify {
		if _, err = tx.Exec(ctx, `lock table public.local_blob_namespaces,public.local_blob_namespace_incarnations,public.local_blob_key_anchors,public.record_write_obligations,public.local_blob_restore_provenance,public.local_blob_gc_obligations,public.blob_gc_deletions,public.blob_objects,public.attachment_upload_parts,public.blob_publication_intents,public.record_import_artifacts,public.record_export_artifacts,public.record_purge_operations,public.source_authority_admission,record_platform_internal.record_birth_lineage in share row exclusive mode nowait`); err != nil {
			return fmt.Errorf("restore fence: %w", err)
		}
		if err = composeRestoreQualify(ctx, tx, intent); err != nil {
			return err
		}
	}
	n, err := composeRestoreLoadNamespace(ctx, tx, root)
	if err != nil {
		return err
	}
	dir, err := unix.Openat2(unix.AT_FDCWD, identityDir, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	if !composeNamespaceStat(dir, unix.S_IFDIR, composeNamespaceUID, composeNamespaceGID, 0700, false) {
		return errors.New("invalid restore namespace journal directory")
	}
	identity, absent, err := readComposeNamespaceIdentity(dir, composeNamespaceUID, composeNamespaceGID)
	if err != nil || absent || identity.NamespaceID != n.NamespaceID || identity.IncarnationID != n.IncarnationID || identity.RequestID != n.RequestID {
		return errors.New("restore namespace journal mismatch")
	}
	if err = composeRestoreClassify(ctx, tx, n); err != nil {
		return err
	}
	if err = composeRestoreMappedResponsibilities(ctx, tx, n); err != nil {
		return err
	}
	anchors, err := composeRestoreAnchors(ctx, tx, n)
	if err != nil {
		return err
	}
	objects, err := composeRestoreObjects(ctx, tx, n)
	if err != nil {
		return err
	}
	for _, object := range objects {
		if err = composeRestoreValidateObject(ctx, tx, n, object); err != nil {
			return err
		}
	}
	if verify {
		var disabled bool
		if err := tx.QueryRow(ctx, `select not enabled from record_platform_internal.record_trash_automation where singleton`).Scan(&disabled); err != nil || !disabled {
			return errors.New("restore trash automation must be disabled")
		}
		receipt, err := composeRestoreReadReceipt(identityDir)
		if err != nil {
			return err
		}
		if receipt.Intent != intent || receipt.NamespaceID != n.NamespaceID || receipt.IncarnationID != n.IncarnationID || receipt.RequestID != n.RequestID || receipt.MarkerSHA256 != n.MarkerDigest || receipt.SourceIncarnationID == n.IncarnationID {
			return errors.New("restore receipt mismatch")
		}
		if err = attachments.InspectRestoredLocalNamespace(ctx, n, anchors, objects); err != nil {
			return fmt.Errorf("restore physical readback: %w", err)
		}
		var valid bool
		err = tx.QueryRow(ctx, `select exists(select 1 from public.local_blob_namespace_incarnations where namespace_id=$1 and incarnation_id=$6) and not exists(select 1 from public.local_blob_restore_provenance where namespace_id=$1 and incarnation_id=$2 and (deployment_id<>$3 or operation_id<>$4 or manifest_sha256<>decode($5,'hex'))) and not exists(select 1 from public.blob_gc_deletions where namespace_id=$1 and deletion_state='pending' and incarnation_id<>$2)`, n.NamespaceID, n.IncarnationID, intent.DeploymentID, intent.OperationID, intent.ManifestSHA256, receipt.SourceIncarnationID).Scan(&valid)
		if err != nil || !valid {
			return errors.New("restore database readback mismatch")
		}
		return tx.Commit(ctx)
	}
	copied, err := attachments.InspectCopiedLocalNamespace(ctx, n, anchors, objects)
	if err != nil {
		return fmt.Errorf("restore physical inventory: %w", err)
	}
	newID, err := composeNamespaceUUID()
	if err != nil {
		return err
	}
	request, err := composeNamespaceUUID()
	if err != nil {
		return err
	}
	newNamespace, err := attachments.RebindCopiedLocalNamespace(ctx, n, newID, request)
	if err != nil {
		return fmt.Errorf("restore marker rebind: %w", err)
	}
	_, err = tx.Exec(ctx, `insert into public.local_blob_namespace_incarnations(namespace_id,incarnation_id,boot_id,filesystem_device,root_inode,digest_inode,locks_inode,marker_inode,owner_uid,owner_gid,marker_digest,marker_nonce) values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,decode($11,'hex'),$12)`, n.NamespaceID, newID, newNamespace.BootID, newNamespace.Device, newNamespace.RootInode, newNamespace.DigestInode, newNamespace.LocksInode, newNamespace.MarkerInode, newNamespace.OwnerUID, newNamespace.OwnerGID, newNamespace.MarkerDigest, newNamespace.MarkerNonce)
	if err != nil {
		return err
	}
	for _, a := range copied {
		if _, err = tx.Exec(ctx, `insert into public.local_blob_key_anchors(namespace_id,incarnation_id,canonical_key,filesystem_device,lock_inode,lock_nonce) values($1,$2,$3,$4,$5,$6)`, n.NamespaceID, newID, a.Key, a.Device, a.Inode, a.Nonce); err != nil {
			return err
		}
	}
	for _, o := range objects {
		_, err = tx.Exec(ctx, `insert into public.local_blob_restore_provenance(namespace_id,incarnation_id,obligation_id,source_incarnation_id,canonical_key,object_version,deployment_id,operation_id,manifest_sha256)
		 select w.namespace_id,$2,w.obligation_id,w.incarnation_id,w.canonical_key,w.object_version,$7,$8,decode($9,'hex') from public.record_write_obligations w
		 where w.namespace_id=$1 and w.canonical_key=$3 and w.object_version=$4 and w.sha256_digest=$5 and w.size_bytes=$6 and w.dispatched_at is not null and w.returned_at is not null and (w.operation_id is null or (w.cleanup_outcome='retained_referenced' and record_platform_internal.record_deletion_completed_obligation_v2(w.obligation_id)))
		 and (w.incarnation_id=$10 or exists(select 1 from public.local_blob_restore_provenance p where p.namespace_id=w.namespace_id and p.incarnation_id=$10 and p.obligation_id=w.obligation_id and p.source_incarnation_id=w.incarnation_id and p.canonical_key=w.canonical_key and p.object_version=w.object_version))`, n.NamespaceID, newID, o.Key, o.VersionID, o.SHA256[:], o.SizeBytes, intent.DeploymentID, intent.OperationID, intent.ManifestSHA256, n.IncarnationID)
		if err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `update public.blob_gc_deletions set incarnation_id=$2 where namespace_id=$1 and incarnation_id=$3 and deletion_state='pending'`, n.NamespaceID, newID, n.IncarnationID)
	if err != nil {
		return err
	}
	command, err := json.Marshal(newNamespace)
	if err != nil {
		return err
	}
	// The restored database is private and qualified; preserve frozen grace and
	// invalidate stale settings versions when disabling an enabled policy.
	var wasEnabled bool
	if err = tx.QueryRow(ctx, `select enabled from record_platform_internal.record_trash_automation where singleton for update`).Scan(&wasEnabled); err != nil {
		return errors.New("restore trash automation update failed")
	}
	if wasEnabled {
		if _, err = tx.Exec(ctx, `update record_platform_internal.record_trash_automation set enabled=false where singleton`); err != nil {
			return errors.New("restore trash automation update failed")
		}
		if _, err = tx.Exec(ctx, `update record_platform_internal.record_trash_policy_settings set version=version+1 where singleton`); err != nil {
			return errors.New("restore trash policy update failed")
		}
	}
	_, err = tx.Exec(ctx, `update public.local_blob_namespaces set current_incarnation_id=$2,provision_request_id=$3,provision_command=$4,admission_state='active',admitted_at=clock_timestamp() where namespace_id=$1 and current_incarnation_id=$5`, n.NamespaceID, newID, request, command, n.IncarnationID)
	if err != nil {
		return err
	}
	identity = composeNamespaceIdentity{Version: 1, NamespaceID: n.NamespaceID, IncarnationID: newID, RequestID: request}
	body, err := json.Marshal(identity)
	if err != nil {
		return err
	}
	if err = composeRestorePublish(dir, "identity.json", append(body, '\n')); err != nil {
		return err
	}
	receipt := composeRestoreReceipt{Version: 1, Intent: intent, NamespaceID: n.NamespaceID, SourceIncarnationID: n.IncarnationID, IncarnationID: newID, RequestID: request, MarkerSHA256: newNamespace.MarkerDigest}
	body, err = json.Marshal(receipt)
	if err != nil {
		return err
	}
	if err = composeRestorePublish(dir, "restore.json", append(body, '\n')); err != nil {
		return err
	}
	newNamespace.AdmissionState = "active"
	for i := range copied {
		copied[i].IncarnationID = newID
	}
	readNamespace, err := composeRestoreLoadNamespace(ctx, tx, root)
	if err != nil || readNamespace != newNamespace {
		return errors.New("restore database namespace readback mismatch")
	}
	readAnchors, err := composeRestoreAnchors(ctx, tx, readNamespace)
	if err != nil {
		return err
	}
	if err = attachments.InspectRestoredLocalNamespace(ctx, readNamespace, readAnchors, objects); err != nil {
		return fmt.Errorf("restore marker readback: %w", err)
	}
	readIdentity, absent, err := readComposeNamespaceIdentity(dir, composeNamespaceUID, composeNamespaceGID)
	if err != nil || absent || readIdentity != identity {
		return errors.New("restore journal readback mismatch")
	}
	readReceipt, err := composeRestoreReadReceipt(identityDir)
	if err != nil || readReceipt != receipt {
		return errors.New("restore receipt readback mismatch")
	}
	if err = composeRestoreClassify(ctx, tx, newNamespace); err != nil {
		return err
	}
	if err = composeRestoreMappedResponsibilities(ctx, tx, newNamespace); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
