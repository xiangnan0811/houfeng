//go:build linux

package deploy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/sys/unix"

	"houfeng/internal/center/attachments"
	"houfeng/internal/center/recoveryfs"
)

const sourceRestoreNamespaceExpectationPath = "/run/houfeng-restore/source-namespace-expectation.json"

var errSourceRestoreNamespace = errors.New("source restore namespace reconciliation failed")

// Legacy expectations omit all three fields. New expectations carry one
// complete prepared attachment root identity, never a mixture of the two.
func sourceRestorePreparedRootValid(binding recoveryfs.Binding, device, inode uint64) bool {
	if binding == (recoveryfs.Binding{}) {
		return device == 0 && inode == 0
	}
	return binding.Valid() && device != 0 && inode != 0
}

// SourceRestoreNamespaceExpectation is the controller's immutable, protected
// request for the isolated participant. RecoveryRequest is the exact C85 begin
// request already committed to the target APP after the W2 generation CAS.
// The two successor IDs are allocated once by the controller before invoking
// this participant and must be reused on every retry.
type SourceRestoreNamespaceExpectation struct {
	Version               int                `json:"version"`
	DeploymentID          string             `json:"deployment_id"`
	RecoveryRequest       json.RawMessage    `json:"recovery_request"`
	NamespaceID           string             `json:"namespace_id"`
	PreviousIncarnationID string             `json:"previous_incarnation_id"`
	PreviousRequestID     string             `json:"previous_request_id"`
	IncarnationID         string             `json:"incarnation_id"`
	RequestID             string             `json:"request_id"`
	Btrfs                 recoveryfs.Binding `json:"btrfs,omitzero"`
	Device                uint64             `json:"device,omitempty"`
	RootInode             uint64             `json:"root_inode,omitempty"`
}

type sourceRestoreNamespaceRequest struct {
	RecoveryID       string `json:"recovery_id"`
	ManifestDigest   string `json:"archive_manifest_digest"`
	CiphertextDigest string `json:"archive_ciphertext_digest"`
	InventoryDigest  string `json:"inventory_digest"`
	Generation       int64  `json:"generation"`
}

func readSourceRestoreNamespaceExpectation() (SourceRestoreNamespaceExpectation, sourceRestoreNamespaceRequest, error) {
	var e SourceRestoreNamespaceExpectation
	var request sourceRestoreNamespaceRequest
	body, err := composeRestoreReadFile(sourceRestoreNamespaceExpectationPath, 0, 0400, 32768)
	if err != nil {
		return e, request, errSourceRestoreNamespace
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&e) != nil || decoder.Decode(new(any)) != io.EOF {
		return e, request, errSourceRestoreNamespace
	}
	canonical, err := json.Marshal(e)
	if err != nil || !bytes.Equal(body, append(canonical, '\n')) || e.Version != 1 ||
		!sourceRestorePreparedRootValid(e.Btrfs, e.Device, e.RootInode) ||
		len(e.DeploymentID) != 67 || !strings.HasPrefix(e.DeploymentID, "dp-") {
		return e, request, errSourceRestoreNamespace
	}
	if _, err := sourceBackupDigest(e.DeploymentID[3:]); err != nil {
		return e, request, errSourceRestoreNamespace
	}
	ids := []string{e.NamespaceID, e.PreviousIncarnationID, e.PreviousRequestID, e.IncarnationID, e.RequestID}
	for i, id := range ids {
		if !validComposeNamespaceUUID(id) {
			return e, request, errSourceRestoreNamespace
		}
		for _, previous := range ids[:i] {
			if id == previous {
				return e, request, errSourceRestoreNamespace
			}
		}
	}
	if json.Unmarshal(e.RecoveryRequest, &request) != nil || request.RecoveryID == "" || request.Generation != 2 {
		return e, request, errSourceRestoreNamespace
	}
	for _, digest := range []string{request.ManifestDigest, request.CiphertextDigest, request.InventoryDigest} {
		value, err := sourceBackupDigest(digest)
		if err != nil || value == ([32]byte{}) {
			return e, request, errSourceRestoreNamespace
		}
	}
	return e, request, nil
}

// The controller retains the isolation guard while this transaction holds the
// APP locks. The request equality includes both archive digests, the previous
// and target physical APP identities, W2 identity and generation.
func sourceRestoreNamespaceGuard(ctx context.Context, tx pgx.Tx, e SourceRestoreNamespaceExpectation, request sourceRestoreNamespaceRequest) error {
	var ok bool
	err := tx.QueryRow(ctx, `select current_user=session_user and current_setting('role')='none'
		and exists(select 1 from pg_roles where rolname=session_user and oid=10 and rolsuper and rolcanlogin)
		and current_database()=$1 and not pg_is_in_recovery()
		and a.anchor->'request'=$2::jsonb and a.stage is null and a.receipt is null
		and s.deployment_id=$3 and s.mode='closed' and s.recovery_id=$4 and s.generation=$5
		and s.coverage_seal is null and s.credential_manifest_digest is null and s.namespace_handoff_digest is null
		and (s.witness_domain_id,s.witness_system_identifier,s.witness_database_oid::text,s.witness_database_name,s.witness_identity_epoch::text)
		  = (a.anchor->'request'->'witness'->>'id',a.anchor->'request'->'witness'->>'system_identifier',
		     a.anchor->'request'->'witness'->>'database_oid',a.anchor->'request'->'witness'->>'database_name',a.anchor->'request'->'witness'->>'epoch')
		and exists(select 1 from public.record_platform_domain_identity d where
		  (d.domain_id,d.postgres_system_identifier,d.database_oid::text,d.database_name,d.identity_epoch::text)
		  = (a.anchor->'request'->'target_application'->>'id',a.anchor->'request'->'target_application'->>'system_identifier',
		     a.anchor->'request'->'target_application'->>'database_oid',a.anchor->'request'->'target_application'->>'database_name',a.anchor->'request'->'target_application'->>'epoch')
		  and d.postgres_system_identifier=(select system_identifier::text from pg_control_system())
		  and d.database_oid=(select oid from pg_database where datname=current_database()))
		and not l.opened and not exists(select 1 from record_platform_internal.record_birth_lineage)
		and not exists(select 1 from record_platform_internal.record_birth_keys)
		and not exists(select 1 from record_platform_internal.record_birth_bindings)
		and not exists(select 1 from record_platform_internal.record_birth_enabled)
		from record_platform_internal.source_compose_recovery_read() a
		cross join public.source_authority_admission s
		cross join record_platform_internal.record_birth_launch_state l
		where s.singleton and l.singleton`, composeDatabaseName, string(e.RecoveryRequest), e.DeploymentID, request.RecoveryID, request.Generation).Scan(&ok)
	if err != nil || !ok {
		return errSourceRestoreNamespace
	}
	return nil
}

// sourceRestoreNamespaceFence serializes the physical handoff against all APP
// responsibilities consumed by the inventory. The controller also holds the
// external guard and keeps all ordinary writers stopped throughout this call.
func sourceRestoreNamespaceFence(ctx context.Context, tx pgx.Tx, e SourceRestoreNamespaceExpectation, request sourceRestoreNamespaceRequest) error {
	if err := sourceRestoreNamespaceGuard(ctx, tx, e, request); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `lock table public.source_authority_admission,
		record_platform_internal.record_birth_launch_state,
		public.local_blob_namespaces, public.local_blob_namespace_incarnations,
		public.local_blob_key_anchors, public.record_write_obligations,
		public.record_write_obligation_targets, public.local_blob_restore_provenance,
		public.local_blob_gc_obligations, public.blob_gc_deletions, public.blob_gc_pins,
		public.blob_objects, public.attachment_uploads, public.attachment_upload_parts,
		public.attachment_quota_accounts, public.record_attachments,
		public.record_revision_attachments, public.blob_publication_intents,
		public.record_import_artifacts, public.record_export_artifacts
		in share row exclusive mode nowait`)
	if err != nil {
		return errSourceRestoreNamespace
	}
	return sourceRestoreNamespaceGuard(ctx, tx, e, request)
}

// The old incarnation is immutable even after the namespace pointer is switched.
// Only the original pointer or this RID's preassigned closed successor is valid.
func sourceRestoreNamespacePrevious(ctx context.Context, tx pgx.Tx, e SourceRestoreNamespaceExpectation, request sourceRestoreNamespaceRequest) (attachments.LocalNamespace, bool, error) {
	var n attachments.LocalNamespace
	var currentID, currentRequest, state string
	var recoveryID *string
	err := tx.QueryRow(ctx, `select n.namespace_id::text,i.incarnation_id::text,n.root_path,
		i.boot_id::text,i.filesystem_device,i.root_inode,i.digest_inode,i.locks_inode,
		i.marker_inode,i.owner_uid,i.owner_gid,encode(i.marker_digest,'hex'),i.marker_nonce::text,
		n.current_incarnation_id::text,n.provision_request_id::text,n.admission_state,n.source_recovery_id
		from public.local_blob_namespaces n join public.local_blob_namespace_incarnations i on i.namespace_id=n.namespace_id
		where n.namespace_id=$1 and i.incarnation_id=$2 and n.root_path=$3
		and (select count(*) from public.local_blob_namespaces)=1 for update of n`, e.NamespaceID, e.PreviousIncarnationID, composeNamespaceRoot).Scan(
		&n.NamespaceID, &n.IncarnationID, &n.RootPath, &n.BootID, &n.Device, &n.RootInode,
		&n.DigestInode, &n.LocksInode, &n.MarkerInode, &n.OwnerUID, &n.OwnerGID,
		&n.MarkerDigest, &n.MarkerNonce, &currentID, &currentRequest, &state, &recoveryID)
	if err != nil || n.OwnerUID != composeNamespaceUID || n.OwnerGID != composeNamespaceGID {
		return n, false, errSourceRestoreNamespace
	}
	before := currentID == e.PreviousIncarnationID && currentRequest == e.PreviousRequestID && state == "active" && recoveryID == nil
	after := currentID == e.IncarnationID && currentRequest == e.RequestID && state == "closed" && recoveryID != nil && *recoveryID == request.RecoveryID
	if !before && !after {
		return n, false, errSourceRestoreNamespace
	}
	n.RequestID = e.PreviousRequestID
	n.AdmissionState = "active"
	return n, after, nil
}

func sourceRestoreNamespaceInventory(ctx context.Context, tx pgx.Tx, previous attachments.LocalNamespace, replay bool) ([]attachments.LocalAnchor, []attachments.ObjectVersion, []attachments.ObjectVersion, []attachments.LocalPendingObject, error) {
	anchors, err := composeRestoreAnchors(ctx, tx, previous)
	if err != nil {
		return nil, nil, nil, nil, errSourceRestoreNamespace
	}
	objects, optional, err := sourceBackupObjects(ctx, tx, previous, replay)
	if err != nil {
		return nil, nil, nil, nil, errSourceRestoreNamespace
	}
	for _, group := range [][]attachments.ObjectVersion{objects, optional} {
		for _, object := range group {
			if composeRestoreValidateObject(ctx, tx, previous, object) != nil {
				return nil, nil, nil, nil, errSourceRestoreNamespace
			}
		}
	}
	pending, err := sourceBackupPending(ctx, tx, previous)
	if err != nil {
		return nil, nil, nil, nil, errSourceRestoreNamespace
	}
	return anchors, objects, optional, pending, nil
}

// The journal may still contain the predecessor after a lost DB commit reply;
// either allowed value must be reconciled with the independently read marker.
func sourceRestoreNamespaceJournal(e SourceRestoreNamespaceExpectation) (int, composeNamespaceIdentity, error) {
	var identity composeNamespaceIdentity
	dir, err := unix.Openat2(unix.AT_FDCWD, composeNamespaceIdentityDir, &unix.OpenHow{
		Flags:   unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW,
		Resolve: unix.RESOLVE_NO_SYMLINKS,
	})
	if err != nil {
		return -1, identity, errSourceRestoreNamespace
	}
	if !composeNamespaceStat(dir, unix.S_IFDIR, composeNamespaceUID, composeNamespaceGID, 0700, false) {
		unix.Close(dir)
		return -1, identity, errSourceRestoreNamespace
	}
	identity, absent, err := readComposeNamespaceIdentity(dir, composeNamespaceUID, composeNamespaceGID)
	previous := composeNamespaceIdentity{Version: 1, NamespaceID: e.NamespaceID, IncarnationID: e.PreviousIncarnationID, RequestID: e.PreviousRequestID}
	successor := composeNamespaceIdentity{Version: 1, NamespaceID: e.NamespaceID, IncarnationID: e.IncarnationID, RequestID: e.RequestID}
	if err != nil || absent || (identity != previous && identity != successor) {
		unix.Close(dir)
		return -1, identity, errSourceRestoreNamespace
	}
	return dir, identity, nil
}

// The commitment includes the complete current APP inventory as well as the
// observed successor and every physical pending name. It says nothing about
// missing names having been deleted or about old cleanup having completed.
func sourceRestoreNamespaceDigest(ctx context.Context, tx pgx.Tx, e SourceRestoreNamespaceExpectation, successor attachments.LocalNamespace, inventory attachments.LocalCopiedInventory) ([32]byte, error) {
	var zero [32]byte
	request, err := json.Marshal(e)
	if err != nil {
		return zero, errSourceRestoreNamespace
	}
	sort.Slice(inventory.Anchors, func(i, j int) bool { return inventory.Anchors[i].Key < inventory.Anchors[j].Key })
	sort.Slice(inventory.Pending, func(i, j int) bool {
		if inventory.Pending[i].ObligationID != inventory.Pending[j].ObligationID {
			return inventory.Pending[i].ObligationID < inventory.Pending[j].ObligationID
		}
		return inventory.Pending[i].Temporary && !inventory.Pending[j].Temporary
	})
	commitment, err := SourceBackupInventoryDigestWithFinals(ctx, tx, request, inventory.Pending, inventory.Final)
	if err != nil {
		return zero, errSourceRestoreNamespace
	}
	physical, err := json.Marshal(struct {
		Namespace attachments.LocalNamespace       `json:"namespace"`
		Anchors   []attachments.LocalAnchor        `json:"anchors"`
		Pending   []attachments.LocalCopiedPending `json:"pending"`
		Final     []attachments.LocalCopiedFinal   `json:"final"`
	}{successor, inventory.Anchors, inventory.Pending, inventory.Final})
	if err != nil {
		return zero, errSourceRestoreNamespace
	}
	h := sha256.New()
	sourceBackupHashField(h, []byte("houfeng-source-namespace-handoff-v1"))
	sourceBackupHashField(h, request)
	sourceBackupHashField(h, commitment[:])
	sourceBackupHashField(h, physical)
	for _, table := range []string{"record_platform_internal.source_compose_recovery_obligation_map", "record_platform_internal.source_compose_recovery_gc_handoff"} {
		sourceBackupHashField(h, []byte(table))
		rows, err := tx.Query(ctx, "select to_jsonb(t)::text from "+table+" t order by to_jsonb(t)::text collate \"C\"")
		if err != nil {
			return zero, errSourceRestoreNamespace
		}
		for rows.Next() {
			var row string
			if err := rows.Scan(&row); err != nil {
				rows.Close()
				return zero, errSourceRestoreNamespace
			}
			sourceBackupHashField(h, []byte(row))
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return zero, errSourceRestoreNamespace
		}
	}
	copy(zero[:], h.Sum(nil))
	return zero, nil
}

// Bind the measured successor under the same locked transaction as the exact
// C85 guard. Existing rows and receipts are retained; no cleanup is performed.
func sourceRestoreNamespaceBind(ctx context.Context, tx pgx.Tx, e SourceRestoreNamespaceExpectation, request sourceRestoreNamespaceRequest, previous, successor attachments.LocalNamespace, inventory attachments.LocalCopiedInventory, objects []attachments.ObjectVersion, replay bool) error {
	if successor.NamespaceID != e.NamespaceID || successor.IncarnationID != e.IncarnationID || successor.RequestID != e.RequestID || successor.RootPath != composeNamespaceRoot {
		return errSourceRestoreNamespace
	}
	sort.Slice(inventory.Anchors, func(i, j int) bool { return inventory.Anchors[i].Key < inventory.Anchors[j].Key })
	sort.Slice(inventory.Pending, func(i, j int) bool {
		if inventory.Pending[i].ObligationID != inventory.Pending[j].ObligationID {
			return inventory.Pending[i].ObligationID < inventory.Pending[j].ObligationID
		}
		return inventory.Pending[i].Temporary && !inventory.Pending[j].Temporary
	})
	successor.SourceRecoveryID = &request.RecoveryID
	successor.AdmissionState = "closed"
	command, err := json.Marshal(successor)
	if err != nil {
		return errSourceRestoreNamespace
	}
	if !replay {
		_, err = tx.Exec(ctx, `insert into public.local_blob_namespace_incarnations(namespace_id,incarnation_id,boot_id,filesystem_device,root_inode,digest_inode,locks_inode,marker_inode,owner_uid,owner_gid,marker_digest,marker_nonce)
			values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,decode($11,'hex'),$12)`, successor.NamespaceID, successor.IncarnationID, successor.BootID, successor.Device, successor.RootInode, successor.DigestInode, successor.LocksInode, successor.MarkerInode, successor.OwnerUID, successor.OwnerGID, successor.MarkerDigest, successor.MarkerNonce)
		if err != nil {
			return errSourceRestoreNamespace
		}
		for _, anchor := range inventory.Anchors {
			if anchor.NamespaceID != e.NamespaceID || anchor.IncarnationID != e.IncarnationID {
				return errSourceRestoreNamespace
			}
			_, err = tx.Exec(ctx, `insert into public.local_blob_key_anchors(namespace_id,incarnation_id,canonical_key,filesystem_device,lock_inode,lock_nonce) values($1,$2,$3,$4,$5,$6)`, anchor.NamespaceID, anchor.IncarnationID, anchor.Key, anchor.Device, anchor.Inode, anchor.Nonce)
			if err != nil {
				return errSourceRestoreNamespace
			}
		}
	}
	for _, object := range objects {
		if !replay {
			_, err = tx.Exec(ctx, `insert into public.local_blob_restore_provenance(namespace_id,incarnation_id,obligation_id,source_incarnation_id,canonical_key,object_version,deployment_id,operation_id,manifest_sha256)
				select w.namespace_id,$2,w.obligation_id,w.incarnation_id,w.canonical_key,w.object_version,$7,$8,decode($9,'hex') from public.record_write_obligations w
				where w.namespace_id=$1 and w.canonical_key=$3 and w.object_version=$4 and w.sha256_digest=$5 and w.size_bytes=$6 and w.dispatched_at is not null and w.returned_at is not null and w.operation_id is null
				and (w.incarnation_id=$10 or exists(select 1 from public.local_blob_restore_provenance p where p.namespace_id=w.namespace_id and p.incarnation_id=$10 and p.obligation_id=w.obligation_id and p.source_incarnation_id=w.incarnation_id and p.canonical_key=w.canonical_key and p.object_version=w.object_version))
				on conflict do nothing`, e.NamespaceID, e.IncarnationID, object.Key, object.VersionID, object.SHA256[:], object.SizeBytes, e.DeploymentID, request.RecoveryID, request.ManifestDigest, previous.IncarnationID)
			if err != nil {
				return errSourceRestoreNamespace
			}
		}
		var valid bool
		err = tx.QueryRow(ctx, `select exists(select 1 from public.local_blob_restore_provenance p join public.record_write_obligations w using(obligation_id)
			where p.namespace_id=$1 and p.incarnation_id=$2 and p.canonical_key=$3 and p.object_version=$4
			and w.sha256_digest=$5 and w.size_bytes=$6 and p.deployment_id=$7 and p.operation_id=$8 and p.manifest_sha256=decode($9,'hex')
			and p.source_incarnation_id=w.incarnation_id and w.namespace_id=p.namespace_id and w.canonical_key=p.canonical_key and w.object_version=p.object_version)`, e.NamespaceID, e.IncarnationID, object.Key, object.VersionID, object.SHA256[:], object.SizeBytes, e.DeploymentID, request.RecoveryID, request.ManifestDigest).Scan(&valid)
		if err != nil || !valid {
			return errSourceRestoreNamespace
		}
	}
	if !replay {
		result, err := tx.Exec(ctx, `update public.local_blob_namespaces set current_incarnation_id=$2,provision_request_id=$3,provision_command=$4,admission_state='closed',admitted_at=null,source_recovery_id=$5 where namespace_id=$1 and current_incarnation_id=$6 and provision_request_id=$7 and admission_state='active' and source_recovery_id is null`, e.NamespaceID, e.IncarnationID, e.RequestID, command, request.RecoveryID, e.PreviousIncarnationID, e.PreviousRequestID)
		if err != nil || result.RowsAffected() != 1 {
			return errSourceRestoreNamespace
		}
	}
	observed := inventory.Pending
	if observed == nil {
		observed = []attachments.LocalCopiedPending{}
	}
	body, err := json.Marshal(observed)
	if err != nil {
		return errSourceRestoreNamespace
	}
	if _, err = tx.Exec(ctx, `select record_platform_internal.source_compose_recovery_map_obligations($1::text,$2::uuid,$3::uuid,$4::uuid,$5::jsonb)`, request.RecoveryID, e.NamespaceID, e.PreviousIncarnationID, e.IncarnationID, string(body)); err != nil {
		return errSourceRestoreNamespace
	}
	finals := inventory.Final
	if finals == nil {
		finals = []attachments.LocalCopiedFinal{}
	}
	sort.Slice(finals, func(i, j int) bool { return finals[i].Key < finals[j].Key })
	finalBody, err := json.Marshal(finals)
	if err != nil {
		return errSourceRestoreNamespace
	}
	if _, err = tx.Exec(ctx, `select record_platform_internal.source_compose_recovery_rebind_gc($1::text,$2::uuid,$3::uuid,$4::uuid,$5::jsonb)`, request.RecoveryID, e.NamespaceID, e.PreviousIncarnationID, e.IncarnationID, string(finalBody)); err != nil {
		return errSourceRestoreNamespace
	}
	var matches bool
	err = tx.QueryRow(ctx, `select n.current_incarnation_id=$2 and n.provision_request_id=$3 and n.provision_command=$4 and n.admission_state='closed' and n.admitted_at is null and n.source_recovery_id=$5
		and (i.boot_id::text,i.filesystem_device,i.root_inode,i.digest_inode,i.locks_inode,i.marker_inode,i.owner_uid,i.owner_gid,encode(i.marker_digest,'hex'),i.marker_nonce::text)
		= ($6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
		from public.local_blob_namespaces n join public.local_blob_namespace_incarnations i on (i.namespace_id,i.incarnation_id)=(n.namespace_id,n.current_incarnation_id) where n.namespace_id=$1`, e.NamespaceID, e.IncarnationID, e.RequestID, command, request.RecoveryID, successor.BootID, successor.Device, successor.RootInode, successor.DigestInode, successor.LocksInode, successor.MarkerInode, successor.OwnerUID, successor.OwnerGID, successor.MarkerDigest, successor.MarkerNonce).Scan(&matches)
	if err != nil || !matches {
		return errSourceRestoreNamespace
	}
	anchors, err := composeRestoreAnchors(ctx, tx, successor)
	if err != nil || len(anchors) != len(inventory.Anchors) {
		return errSourceRestoreNamespace
	}
	sort.Slice(inventory.Anchors, func(i, j int) bool { return inventory.Anchors[i].Key < inventory.Anchors[j].Key })
	for i := range anchors {
		if anchors[i] != inventory.Anchors[i] {
			return errSourceRestoreNamespace
		}
	}
	return nil
}

// RestoreComposeSourceLocalNamespace is the fixed-root one-shot participant.
// Its caller has verified the extracted source snapshot and continues to hold
// the source guard while this transaction and filesystem handoff run.
func RestoreComposeSourceLocalNamespace(ctx context.Context) error {
	if ctx == nil || os.Getuid() != 0 || os.Geteuid() != 0 {
		return errSourceRestoreNamespace
	}
	e, request, err := readSourceRestoreNamespaceExpectation()
	if err != nil {
		return err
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
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return errSourceRestoreNamespace
	}
	defer tx.Rollback(context.Background())
	if err = sourceRestoreNamespaceFence(ctx, tx, e, request); err != nil {
		return err
	}
	previous, replay, err := sourceRestoreNamespacePrevious(ctx, tx, e, request)
	if err != nil {
		return err
	}
	if err = sourceRestoreNamespaceGCCheck(ctx, tx, e, replay); err != nil {
		return err
	}
	dir, identity, err := sourceRestoreNamespaceJournal(e)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	root, err := unix.Openat2(unix.AT_FDCWD, composeNamespaceRoot, &unix.OpenHow{
		Flags:   unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW,
		Resolve: unix.RESOLVE_NO_SYMLINKS,
	})
	if err != nil {
		return errSourceRestoreNamespace
	}
	defer unix.Close(root)
	if e.Device != 0 {
		var stat unix.Stat_t
		if unix.Fstat(root, &stat) != nil || stat.Ino != e.RootInode || e.Btrfs.Check(root, e.Device) != nil {
			return errSourceRestoreNamespace
		}
	}
	prepared := attachments.LocalSourcePreparedRoot{Btrfs: e.Btrfs, Device: e.Device, RootInode: e.RootInode}
	anchors, objects, optional, pending, err := sourceRestoreNamespaceInventory(ctx, tx, previous, replay)
	if err != nil {
		return err
	}
	var successor attachments.LocalNamespace
	var inventory attachments.LocalCopiedInventory
	if replay {
		// The committed command and handoff retain their original boot. Prove
		// every physical identity first, then reuse that immutable observation.
		successor, _, err = sourceRestoreCommittedNamespace(ctx, tx, request.RecoveryID)
		wanted := composeNamespaceIdentity{Version: 1, NamespaceID: e.NamespaceID, IncarnationID: e.IncarnationID, RequestID: e.RequestID}
		if err != nil || successor.NamespaceID != e.NamespaceID || successor.IncarnationID != e.IncarnationID || successor.RequestID != e.RequestID || successor.AdmissionState != "closed" || identity != wanted {
			return errSourceRestoreNamespace
		}
		mapped := make([]attachments.LocalAnchor, len(anchors))
		copy(mapped, anchors)
		for i := range mapped {
			mapped[i].IncarnationID = successor.IncarnationID
		}
		inventory, err = attachments.InspectSourceRecoveryLocalNamespaceWithPending(ctx, previous, successor, prepared, mapped, objects, optional, pending)
	} else {
		successor, inventory, err = attachments.RebindSourcePreparedLocalNamespaceWithPending(ctx, previous, prepared, e.IncarnationID, e.RequestID, anchors, objects, optional, pending)
	}
	if err != nil {
		return errSourceRestoreNamespace
	}
	var rootStat unix.Stat_t
	if unix.Fstat(root, &rootStat) != nil || rootStat.Ino != successor.RootInode {
		return errSourceRestoreNamespace
	}
	if e.Device == 0 {
		// Historical commands never acquire a newly observed proof.
		if replay && successor.Btrfs != (recoveryfs.Binding{}) {
			return errSourceRestoreNamespace
		}
		successor.Btrfs = recoveryfs.Binding{}
		if uint64(rootStat.Dev) != successor.Device {
			return errSourceRestoreNamespace
		}
	} else {
		if !replay {
			// Capture only after the prepared proof has authenticated this root.
			if uint64(rootStat.Dev) != successor.Device {
				return errSourceRestoreNamespace
			}
			successor.Btrfs, err = recoveryfs.Capture(root)
			boot, bootErr := uuid.Parse(successor.BootID)
			if err != nil || bootErr != nil || [16]byte(boot) != successor.Btrfs.BootID {
				return errSourceRestoreNamespace
			}
		}
		if e.Btrfs.Check(root, e.Device) != nil || !successor.Btrfs.Valid() || successor.Btrfs.Check(root, successor.Device) != nil {
			return errSourceRestoreNamespace
		}
	}
	// Only observed objects receive C83 physical provenance. An optional missing
	// final retains its old facts and is settled later by the new guarded worker.
	seen := make(map[string]string, len(inventory.Final))
	for _, final := range inventory.Final {
		seen[final.Key] = final.Version
	}
	verified := make([]attachments.ObjectVersion, 0, len(objects)+len(optional))
	for _, group := range [][]attachments.ObjectVersion{objects, optional} {
		for _, object := range group {
			if seen[object.Key] == object.VersionID {
				verified = append(verified, object)
			}
		}
	}
	if err = sourceRestoreNamespaceBind(ctx, tx, e, request, previous, successor, inventory, verified, replay); err != nil {
		return err
	}
	if err = sourceRestoreNamespaceGCCheck(ctx, tx, e, true); err != nil {
		return err
	}
	wanted := composeNamespaceIdentity{Version: 1, NamespaceID: e.NamespaceID, IncarnationID: e.IncarnationID, RequestID: e.RequestID}
	if identity != wanted {
		body, marshalErr := json.Marshal(wanted)
		if marshalErr != nil || composeRestorePublish(dir, "identity.json", append(body, '\n')) != nil {
			return errSourceRestoreNamespace
		}
	}
	readback, absent, err := readComposeNamespaceIdentity(dir, composeNamespaceUID, composeNamespaceGID)
	if err != nil || absent || readback != wanted {
		return errSourceRestoreNamespace
	}
	successor.SourceRecoveryID = &request.RecoveryID
	successor.AdmissionState = "closed"
	digest, err := sourceRestoreNamespaceDigest(ctx, tx, e, successor, inventory)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `insert into record_platform_internal.source_compose_recovery_namespace(recovery_id,namespace_id,incarnation_id,request_id,root_path,provision_command,handoff_digest)
		select $1,n.namespace_id,n.current_incarnation_id,n.provision_request_id,n.root_path,n.provision_command,$5 from public.local_blob_namespaces n
		where n.namespace_id=$2 and n.current_incarnation_id=$3 and n.provision_request_id=$4 and n.source_recovery_id=$1 and n.admission_state='closed'
		on conflict do nothing`, request.RecoveryID, e.NamespaceID, e.IncarnationID, e.RequestID, digest[:])
	if err != nil {
		return errSourceRestoreNamespace
	}
	var proofValid bool
	err = tx.QueryRow(ctx, `select exists(select 1 from record_platform_internal.source_compose_recovery_namespace p join public.local_blob_namespaces n on n.namespace_id=p.namespace_id
		where p.singleton and p.recovery_id=$1 and p.namespace_id=$2 and p.incarnation_id=$3 and p.request_id=$4 and p.handoff_digest=$5
		and p.root_path=n.root_path and p.provision_command=n.provision_command and n.current_incarnation_id=p.incarnation_id and n.provision_request_id=p.request_id and n.source_recovery_id=p.recovery_id and n.admission_state='closed')`, request.RecoveryID, e.NamespaceID, e.IncarnationID, e.RequestID, digest[:]).Scan(&proofValid)
	if err != nil || !proofValid {
		return errSourceRestoreNamespace
	}
	if tx.Commit(ctx) != nil {
		return errSourceRestoreNamespace
	}
	_, err = fmt.Fprintf(os.Stdout, "{\"namespace_handoff_sha256\":\"%x\"}\n", digest)
	return err
}

// Only exact ordinary local GC tasks belong to this source handoff. The
// bootstrap mapping retains their original tasks, dispatches, and links.
func sourceRestoreNamespaceGCCheck(ctx context.Context, tx pgx.Tx, e SourceRestoreNamespaceExpectation, rebound bool) error {
	incarnation := e.PreviousIncarnationID
	if rebound {
		incarnation = e.IncarnationID
	}
	var invalid int64
	err := tx.QueryRow(ctx, `select count(*) from public.blob_gc_deletions g where g.namespace_id=$1 and g.deletion_state<>'completed'
		and (g.incarnation_id=$2 and g.backend_kind='local' and g.local_contract_version=2 and g.purge_mode='ordinary' and g.operation_id is null) is not true`, e.NamespaceID, incarnation).Scan(&invalid)
	if err != nil || invalid != 0 {
		return errSourceRestoreNamespace
	}
	return nil
}
