//go:build linux

package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"

	"github.com/jackc/pgx/v5"
	"golang.org/x/sys/unix"

	"houfeng/internal/center/attachments"
)

// sourceRestoreCommittedNamespace reads the immutable handoff and the actual
// namespace incarnation in one transaction. The command is byte-for-byte the
// original canonical publication, including its original boot identifier.
func sourceRestoreCommittedNamespace(ctx context.Context, tx pgx.Tx, rid string) (attachments.LocalNamespace, [32]byte, error) {
	var n attachments.LocalNamespace
	var digest [32]byte
	var rawDigest, command []byte
	err := tx.QueryRow(ctx, `select n.namespace_id::text,n.current_incarnation_id::text,n.provision_request_id::text,n.root_path,n.admission_state,n.source_recovery_id,
		i.boot_id::text,i.filesystem_device,i.root_inode,i.digest_inode,i.locks_inode,i.marker_inode,i.owner_uid,i.owner_gid,encode(i.marker_digest,'hex'),i.marker_nonce::text,
		p.handoff_digest,p.provision_command
		from record_platform_internal.source_compose_recovery_namespace p
		join public.local_blob_namespaces n on n.namespace_id=p.namespace_id
		join public.local_blob_namespace_incarnations i on (i.namespace_id,i.incarnation_id)=(n.namespace_id,n.current_incarnation_id)
		where p.singleton and p.recovery_id=$1 and n.source_recovery_id=p.recovery_id
		and n.current_incarnation_id=p.incarnation_id and n.provision_request_id=p.request_id
		and n.root_path=p.root_path and n.provision_command=p.provision_command
		and ((n.admission_state='closed' and n.admitted_at is null) or (n.admission_state='active' and n.admitted_at is not null))
		and (select count(*) from public.local_blob_namespaces)=1`, rid).Scan(
		&n.NamespaceID, &n.IncarnationID, &n.RequestID, &n.RootPath, &n.AdmissionState, &n.SourceRecoveryID,
		&n.BootID, &n.Device, &n.RootInode, &n.DigestInode, &n.LocksInode, &n.MarkerInode, &n.OwnerUID, &n.OwnerGID, &n.MarkerDigest, &n.MarkerNonce,
		&rawDigest, &command)
	if err != nil || n.SourceRecoveryID == nil || *n.SourceRecoveryID != rid || n.RootPath != composeNamespaceRoot || n.OwnerUID != composeNamespaceUID || n.OwnerGID != composeNamespaceGID || len(rawDigest) != len(digest) {
		return attachments.LocalNamespace{}, digest, errSourceRestoreNamespace
	}
	copy(digest[:], rawDigest)
	if digest == ([32]byte{}) {
		return attachments.LocalNamespace{}, digest, errSourceRestoreNamespace
	}
	var recorded attachments.LocalNamespace
	if json.Unmarshal(command, &recorded) != nil {
		return attachments.LocalNamespace{}, digest, errSourceRestoreNamespace
	}
	canonical, err := json.Marshal(recorded)
	measured := n
	measured.AdmissionState = ""
	if err != nil || !bytes.Equal(command, canonical) || !reflect.DeepEqual(recorded, measured) {
		return attachments.LocalNamespace{}, digest, errSourceRestoreNamespace
	}
	return n, digest, nil
}

func sourceRestoreCheckSuccessorJournal(n attachments.LocalNamespace) error {
	dir, err := unix.Openat2(unix.AT_FDCWD, composeNamespaceIdentityDir, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return errSourceRestoreNamespace
	}
	defer unix.Close(dir)
	if !composeNamespaceStat(dir, unix.S_IFDIR, composeNamespaceUID, composeNamespaceGID, 0700, false) {
		return errSourceRestoreNamespace
	}
	identity, absent, err := readComposeNamespaceIdentity(dir, composeNamespaceUID, composeNamespaceGID)
	wanted := composeNamespaceIdentity{Version: 1, NamespaceID: n.NamespaceID, IncarnationID: n.IncarnationID, RequestID: n.RequestID}
	if err != nil || absent || identity != wanted {
		return errSourceRestoreNamespace
	}
	return nil
}

// ObserveComposeSourceRecoveryBoot is the fixed-path, root-only observation
// participant. Its caller holds the source exclusive guard and has independently
// qualified the isolated PostgreSQL instance and completed W2 recovery.
// It does not change consent, database rows, namespace files, or the journal.
func ObserveComposeSourceRecoveryBoot(ctx context.Context, rid string) error {
	if ctx == nil || !validComposeNamespaceUUID(rid) || rid == "00000000-0000-0000-0000-000000000000" || os.Getuid() != 0 || os.Geteuid() != 0 {
		return errSourceRestoreNamespace
	}
	password, err := composeRestoreReadFile("/run/secrets/postgres_bootstrap_password", 10002, 0400, 4096)
	if err != nil || !validComposePassword(string(password)) {
		clear(password)
		return errSourceRestoreNamespace
	}
	defer clear(password)
	pool, err := openComposePostgres(ctx, composePostgresEndpoint{Host: composeDatabaseHost, Port: composeDatabasePort, Database: composeDatabaseName, Role: composeBootstrapRole, Password: string(password)})
	if err != nil {
		return errSourceRestoreNamespace
	}
	defer pool.Close()
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return errSourceRestoreNamespace
	}
	defer tx.Rollback(context.Background())
	var qualified bool
	err = tx.QueryRow(ctx, `select current_user=session_user and current_setting('role')='none'
		and exists(select 1 from pg_roles where rolname=session_user and oid=10 and rolsuper and rolcanlogin)
		and current_database()=$2 and not pg_is_in_recovery()
		and a.request->>'recovery_id'=$1 and s.recovery_id=$1 and s.mode='active'
		and s.generation=(a.request->>'generation')::bigint and r.admission=to_jsonb(s)
		and p.recovery_id=$1 and p.handoff_digest=s.namespace_handoff_digest
		and p.handoff_digest=decode(st.request->>'namespace_handoff_digest','hex')
		and (d.domain_id,d.postgres_system_identifier,d.database_oid::text,d.database_name,d.identity_epoch::text)
		 = (a.request->'target_application'->>'id',a.request->'target_application'->>'system_identifier',a.request->'target_application'->>'database_oid',a.request->'target_application'->>'database_name',a.request->'target_application'->>'epoch')
		and d.postgres_system_identifier=(select system_identifier::text from pg_control_system())
		and d.database_oid=(select oid from pg_database where datname=current_database())
		from record_platform_internal.source_compose_recovery_anchor a
		join record_platform_internal.source_compose_recovery_stage st using(singleton)
		join record_platform_internal.source_compose_recovery_receipt r using(singleton)
		join record_platform_internal.source_compose_recovery_namespace p using(singleton)
		join public.source_authority_admission s using(singleton)
		join public.record_platform_domain_identity d on d.domain_id=a.request->'target_application'->>'id'
		where a.singleton`, rid, composeDatabaseName).Scan(&qualified)
	if err != nil || !qualified {
		return errSourceRestoreNamespace
	}
	n, _, err := sourceRestoreCommittedNamespace(ctx, tx, rid)
	if err != nil || sourceRestoreCheckSuccessorJournal(n) != nil {
		return errSourceRestoreNamespace
	}
	boot, err := attachments.ObserveSourceRecoveryLocalNamespace(ctx, n)
	if err != nil || !validComposeNamespaceUUID(boot) || boot == "00000000-0000-0000-0000-000000000000" || tx.Commit(ctx) != nil {
		return errSourceRestoreNamespace
	}
	_, err = fmt.Fprintf(os.Stdout, "{\"boot_id\":\"%s\"}\n", boot)
	return err
}
