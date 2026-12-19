//go:build linux

package composerecovery

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"golang.org/x/sys/unix"

	"houfeng/internal/center/recordauthority"
	"houfeng/internal/center/recordbackup"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/sourceretirement"
	"houfeng/internal/center/store/migrate"
)

var errSourceRestorePrepare = errors.New("source restore target preparation failed")

// sourceRestorePrepared is private to the coordinator. The container and its
// private network remain allocated but stopped; no Compose services are run.
// The APP row still names the captured physical database until the coordinator
// commits the successor. Application is the independently measured successor.
type sourceRestorePrepared struct {
	Version              int                                     `json:"version"`
	RecoveryID           string                                  `json:"recovery_id"`
	EnrollmentRecoveryID string                                  `json:"enrollment_recovery_id"`
	Target               string                                  `json:"target"`
	Project              string                                  `json:"project"`
	OperationID          string                                  `json:"operation_id"`
	TargetImage          string                                  `json:"target_image"`
	Summary              recordbackup.ComposeSourceBundleSummary `json:"summary"`
	Network              string                                  `json:"network"`
	NetworkID            string                                  `json:"network_id"`
	Database             string                                  `json:"database"`
	DatabaseID           string                                  `json:"database_id"`
	PostgresDevice       uint64                                  `json:"postgres_device"`
	PostgresInode        uint64                                  `json:"postgres_inode"`
	Btrfs                sourceRestoreBtrfs                      `json:"btrfs,omitzero"`
	Application          recordbackup.ComposeSourceDomain        `json:"application"`
	Manifest             [32]byte                                `json:"app_manifest"`
}

func (p sourceRestorePrepared) operation() restoreOperation {
	return restoreOperation{Target: p.Target, Project: p.Project, Identity: p.Summary.Bundle.Identity, OperationID: p.OperationID, Network: p.Network, NetworkID: p.NetworkID, Database: p.Database, DatabaseID: p.DatabaseID}
}

func (p sourceRestorePrepared) directory() string { return p.Target + ".houfeng-source-restore" }
func (p sourceRestorePrepared) deployment() string {
	return filepath.Join(p.directory(), "bundle", "deployment")
}

// sourceRestoreGlobals deliberately uses the fixed C84 APP principal set. W2
// principals are in a different cluster and must never be imported as APP roles.
func sourceRestoreGlobals(r io.Reader) ([]byte, error) { return restoreGlobals(r) }

func sourceRestoreImages(ctx context.Context, summary recordbackup.ComposeSourceBundleSummary, target string) error {
	id := summary.Bundle.Identity
	if !immutableImagePattern.MatchString(id.Build) || !immutableImagePattern.MatchString(id.DatabaseImage) || !immutableImagePattern.MatchString(target) {
		return errSourceRestorePrepare
	}
	for _, image := range []string{id.Build, id.DatabaseImage, target} {
		actual, err := imageID(ctx, image)
		if err != nil || actual != image {
			return errSourceRestorePrepare
		}
		out, err := docker(ctx, "image", "inspect", "--format", "{{.Os}}/{{.Architecture}}", image)
		if err != nil || strings.TrimSpace(string(out)) != id.Platform {
			return errSourceRestorePrepare
		}
	}
	controller, err := restoreDigestFile("/proc/self/exe")
	if err != nil {
		return errSourceRestorePrepare
	}
	candidate, err := restoreImageExecutableDigest(ctx, target, "/usr/local/bin/houfeng-restore")
	if err != nil || candidate != controller {
		return errSourceRestorePrepare
	}
	pg, err := imageID(ctx, "postgres:16.12")
	if err != nil || pg != id.DatabaseImage {
		return errSourceRestorePrepare
	}
	return nil
}

// sourceRestoreConnection only connects to the address reported for the exact
// private operation container. It never returns a driver error containing a DSN.
func sourceRestoreConnection(ctx context.Context, p sourceRestorePrepared) (*pgx.Conn, error) {
	if restoreInspectIsolation(ctx, p.DatabaseID, p.operation()) != nil || sourceRestoreNetwork(ctx, p, true) != nil || sourceRestoreMounts(ctx, p, true) != nil {
		return nil, errSourceRestorePrepare
	}
	out, err := docker(ctx, "inspect", "--format", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", p.DatabaseID)
	address := strings.TrimSpace(string(out))
	if err != nil || net.ParseIP(address) == nil {
		return nil, errSourceRestorePrepare
	}
	secret, err := os.ReadFile(filepath.Join(p.deployment(), "data", "secrets", "db-init", "postgres_bootstrap_password"))
	if err != nil || len(secret) == 0 || len(secret) > 4096 {
		clear(secret)
		return nil, errSourceRestorePrepare
	}
	defer clear(secret)
	config, err := pgx.ParseConfig("")
	if err != nil {
		return nil, errSourceRestorePrepare
	}
	config.Host, config.Port, config.Database, config.User, config.Password = address, 5432, p.Summary.Source.Application.DatabaseName, "postgres", string(secret)
	config.TLSConfig, config.Fallbacks = nil, nil
	config.RuntimeParams = map[string]string{}
	conn, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		return nil, errSourceRestorePrepare
	}
	return conn, nil
}

func sourceRestoreNetwork(ctx context.Context, p sourceRestorePrepared, running bool) error {
	body, err := docker(ctx, "network", "inspect", p.NetworkID)
	var networks []struct {
		Containers map[string]json.RawMessage `json:"Containers"`
	}
	if err != nil || json.Unmarshal(body, &networks) != nil || len(networks) != 1 {
		return errSourceRestorePrepare
	}
	if running {
		if len(networks[0].Containers) != 1 || networks[0].Containers[p.DatabaseID] == nil {
			return errSourceRestorePrepare
		}
	} else if len(networks[0].Containers) != 0 {
		return errSourceRestorePrepare
	}
	return nil
}

func sourceRestoreMounts(ctx context.Context, p sourceRestorePrepared, running bool) error {
	body, err := docker(ctx, "inspect", p.DatabaseID)
	var result []struct {
		State struct {
			Running bool
			Pid     int
		}
		Mounts []struct {
			Type, Source, Destination string
			RW                        bool
		}
	}
	if err != nil || json.Unmarshal(body, &result) != nil || len(result) != 1 {
		return errSourceRestorePrepare
	}
	var host unix.Stat_t
	path := filepath.Join(p.deployment(), "data", "postgres")
	if sourceRestorePostgresAnchor(p.deployment(), p) != nil || unix.Lstat(path, &host) != nil || host.Mode&unix.S_IFMT != unix.S_IFDIR || host.Ino != p.PostgresInode {
		return errSourceRestorePrepare
	}
	if p.Version == 2 {
		live, err := p.checkBtrfsDirectory(path, p.PostgresInode)
		if err != nil || uint64(host.Dev) != live {
			return errSourceRestorePrepare
		}
	} else if uint64(host.Dev) != p.PostgresDevice {
		return errSourceRestorePrepare
	}
	if running {
		if !result[0].State.Running || result[0].State.Pid <= 0 {
			return errSourceRestorePrepare
		}
		var mounted unix.Stat_t
		inside := fmt.Sprintf("/proc/%d/root/var/lib/postgresql/data", result[0].State.Pid)
		if unix.Stat(inside, &mounted) != nil || mounted.Dev != host.Dev || mounted.Ino != host.Ino {
			return errSourceRestorePrepare
		}
	} else if result[0].State.Running {
		return errSourceRestorePrepare
	}
	want := map[string]struct {
		source string
		rw     bool
	}{
		"/var/lib/postgresql/data":                 {filepath.Join(p.deployment(), "data", "postgres"), true},
		"/run/secrets/postgres_bootstrap_password": {filepath.Join(p.deployment(), "data", "secrets", "db-init", "postgres_bootstrap_password"), false},
	}
	if len(result[0].Mounts) != len(want) {
		return errSourceRestorePrepare
	}
	for _, mount := range result[0].Mounts {
		w, ok := want[mount.Destination]
		if !ok || mount.Type != "bind" || mount.Source != w.source || mount.RW != w.rw {
			return errSourceRestorePrepare
		}
		delete(want, mount.Destination)
	}
	if len(want) != 0 {
		return errSourceRestorePrepare
	}
	return nil
}

func sourceRestorePhysical(ctx context.Context, conn *pgx.Conn, p sourceRestorePrepared) (recordbackup.ComposeSourceDomain, error) {
	var system, name string
	var oid uint32
	if conn.QueryRow(ctx, `select c.system_identifier::text,d.oid,d.datname from pg_catalog.pg_control_system() c join pg_catalog.pg_database d on d.datname=current_database()`).Scan(&system, &oid, &name) != nil {
		return recordbackup.ComposeSourceDomain{}, errSourceRestorePrepare
	}
	old, witness := p.Summary.Source.Application, p.Summary.Source.Witness
	if !restoreSystemID.MatchString(system) || system == "0" || system == old.SystemIdentifier || system == witness.SystemIdentifier || oid == 0 || name != old.DatabaseName || old.Epoch <= 0 || old.Epoch == int64(^uint64(0)>>1) {
		return recordbackup.ComposeSourceDomain{}, errSourceRestorePrepare
	}
	return recordbackup.ComposeSourceDomain{ID: old.ID, SystemIdentifier: system, DatabaseOID: oid, DatabaseName: name, Epoch: old.Epoch + 1}, nil
}

// sourceRestoreVerifyPredecessor checks the restored catalog, its captured
// logical identity and both CLOSED launch bindings in one read-only snapshot.
func sourceRestoreVerifyPredecessor(ctx context.Context, conn *pgx.Conn, p sourceRestorePrepared) ([32]byte, error) {
	var zero [32]byte
	state, err := recordauthority.LoadComposeState(filepath.Join(p.deployment(), "data", "records-authority"))
	if err != nil || state.MembershipVersion != 2 || state.MembershipRotation == nil || string(state.DeploymentID) != p.Summary.Bundle.Identity.DeploymentID || recordauthority.VerifyActivationReceipt(filepath.Join(p.deployment(), "data", "records-authority"), state) != nil || recordauthority.VerifyMembershipRotationReceipt(filepath.Join(p.deployment(), "data", "records-authority"), state) != nil {
		return zero, errSourceRestorePrepare
	}
	activation, err := state.ActivationCommand.MarshalBinary()
	if err != nil {
		return zero, errSourceRestorePrepare
	}
	rotation, err := state.MembershipRotation.MarshalBinary()
	if err != nil {
		return zero, errSourceRestorePrepare
	}
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return zero, errSourceRestorePrepare
	}
	defer tx.Rollback(context.Background())
	var digest []byte
	if tx.QueryRow(ctx, `select manifest_digest from public.app_acl_manifest_head where singleton`).Scan(&digest) != nil || len(digest) != len(zero) {
		return zero, errSourceRestorePrepare
	}
	var manifest [32]byte
	copy(manifest[:], digest)
	if _, err := migrate.VerifySourceRecoveryOriginInTransaction(ctx, tx, manifest); err != nil {
		return zero, errSourceRestorePrepare
	}
	a, w := p.Summary.Source.Application, p.Summary.Source.Witness
	var valid bool
	var center, processor []byte
	err = tx.QueryRow(ctx, `select d.domain_id=$1 and d.domain_kind='application' and d.identity_mode='postgres_system' and d.postgres_system_identifier=$2 and d.database_oid=$3 and d.database_name=$4 and d.identity_epoch=$5
	 and (select count(*) from public.record_platform_domain_identity)=1
	 and s.deployment_id=$6 and s.active_profile='postgres_sync' and s.active_domain_identity_epoch=2
	 and src.deployment_id=$6 and src.generation=1 and src.mode='closed' and src.witness_domain_id=$7 and src.witness_system_identifier=$8 and src.witness_database_oid=$9 and src.witness_database_name=$10 and src.witness_identity_epoch=$11
	 and src.recovery_id is null and src.coverage_seal is null and src.credential_manifest_digest is null and src.namespace_handoff_digest is null
	 and a.rid=$12 and a.source_admission=(to_jsonb(src)||'{"mode":"active"}'::jsonb) and a.current_manifest=h.manifest_digest and a.runtime_principal='houfeng_runtime' and a.worker_principal='houfeng_record_deletion_worker'
	 and t.activation_command=$13 and t.rotation_command=$14 and t.manifest_digest=h.manifest_digest and t.migration_set_digest=m.sorted_migration_set_digest
	 and not l.opened and l.revision=a.target_revision and l.manifest_digest=h.manifest_digest and l.runtime_principal='houfeng_runtime' and l.worker_principal='houfeng_record_deletion_worker' and l.center_binding=a.center_target and l.processor_binding=a.processor_target
	 and not exists(select 1 from record_platform_internal.record_birth_lineage) and not exists(select 1 from record_platform_internal.record_birth_keys) and not exists(select 1 from record_platform_internal.record_birth_bindings) and not exists(select 1 from record_platform_internal.record_birth_enabled), l.center_binding,l.processor_binding
	 from public.record_platform_domain_identity d
	 cross join public.deployment_contract_state s
	 cross join public.source_authority_admission src
	 cross join record_platform_internal.compose_source_membership_c84 a
	 cross join record_platform_internal.compose_membership_transition t
	 cross join record_platform_internal.record_birth_launch_state l
	 cross join public.app_acl_manifest_head h
	 join public.app_acl_manifest_revisions m on m.manifest_revision=h.manifest_revision and m.manifest_digest=h.manifest_digest
	 where s.project_id='default' and src.singleton and a.singleton and t.singleton and l.singleton and h.singleton`, a.ID, a.SystemIdentifier, a.DatabaseOID, a.DatabaseName, a.Epoch, p.Summary.Bundle.Identity.DeploymentID, w.ID, w.SystemIdentifier, w.DatabaseOID, w.DatabaseName, w.Epoch, p.EnrollmentRecoveryID, activation, rotation).Scan(&valid, &center, &processor)
	if err != nil || !valid {
		return zero, errSourceRestorePrepare
	}
	witness := sourceretirement.DomainIdentity{ID: w.ID, SystemIdentifier: w.SystemIdentifier, DatabaseOID: w.DatabaseOID, DatabaseName: w.DatabaseName, Epoch: uint64(w.Epoch)}
	for _, entry := range []struct {
		wire []byte
		kind string
	}{{center, "center"}, {processor, "content-processor"}} {
		binding, err := recordbirth.DecodeLaunchBinding(entry.wire)
		if err != nil || binding.BirthInstalled || binding.DeploymentID != p.Summary.Bundle.Identity.DeploymentID || binding.SourceGeneration != 1 || binding.Witness != witness || binding.ActivationBundleDigest != state.ActivationCommand.ActivationBundleDigest {
			return zero, errSourceRestorePrepare
		}
		published, hash, err := recordbirth.ReadArchivedLaunchBinding(p.directory(), entry.kind)
		if err != nil || published != binding || hash != sha256.Sum256(entry.wire) {
			return zero, errSourceRestorePrepare
		}
	}
	if tx.Commit(ctx) != nil {
		return zero, errSourceRestorePrepare
	}
	return manifest, nil
}

// sourceRestorePrepare is called only after the caller has compared summary
// with the trusted W2 capture and durably selected recoveryID. It authenticates
// the actual extraction again before creating any database resources.
func sourceRestorePrepare(ctx context.Context, o Options, summary recordbackup.ComposeSourceBundleSummary, recoveryID, enrollmentRecoveryID string) (sourceRestorePrepared, error) {
	var none sourceRestorePrepared
	if checkLocalDocker(ctx) != nil || recoveryID == "" || enrollmentRecoveryID == "" || summary.Source.Purpose != "final_transfer" || summary.Source.PredecessorGeneration != 1 || summary.Source.Application.DatabaseName != "houfeng" || o.TargetImageID == "" {
		return none, errSourceRestorePrepare
	}
	target, project, err := restoreTargetPath(o, false)
	if err != nil {
		return none, errSourceRestorePrepare
	}
	p := sourceRestorePrepared{Version: 1, RecoveryID: recoveryID, EnrollmentRecoveryID: enrollmentRecoveryID, Target: target, Project: project, TargetImage: o.TargetImageID, Summary: summary}
	if _, err := os.Lstat(filepath.Join(p.directory(), "prepared.json")); err == nil {
		return sourceRestoreReadTarget(ctx, o, summary, recoveryID, enrollmentRecoveryID, true)
	}
	if _, err := os.Lstat(p.directory()); err == nil {
		// An incomplete tree is retained; before W2 begins a fresh target can be used.
		if privateRecoveryDirectory(p.directory()) == nil {
			body, readErr := readPrivateRecoveryFile(filepath.Join(p.directory(), "intent.json"), 1<<20)
			var intent sourceRestorePrepared
			if readErr == nil && json.Unmarshal(body, &intent) == nil {
				canonical, marshalErr := json.Marshal(intent)
				if marshalErr == nil && bytes.Equal(append(canonical, '\n'), body) && intent.Version == 1 && intent.validIdentity() && intent.Target == target && intent.Project == project && intent.RecoveryID == recoveryID && intent.EnrollmentRecoveryID == enrollmentRecoveryID && intent.TargetImage == o.TargetImageID && reflect.DeepEqual(intent.Summary, summary) && sourceCaptureIDPattern.MatchString(intent.OperationID) && intent.Network == "houfeng-source-restore-"+intent.OperationID && intent.Database == "houfeng-source-restore-db-"+intent.OperationID {
					sourceRestoreDiscardResources(intent)
				}
			}
		}
		return none, errSourceRestorePrepare
	}
	if restoreEmptyTarget(target) != nil || restoreNoProjectResources(ctx, project) != nil || sourceRestoreMkdir(p.directory(), 0700) != nil {
		return none, errSourceRestorePrepare
	}
	if restoreSyncDir(filepath.Dir(p.directory())) != nil {
		return none, errSourceRestorePrepare
	}
	p.OperationID, err = restoreNewUUID()
	if err != nil {
		return none, errSourceRestorePrepare
	}
	p.Network, p.Database = "houfeng-source-restore-"+p.OperationID, "houfeng-source-restore-db-"+p.OperationID
	if restoreWriteJSON(p.directory(), "intent.json", p, 0600) != nil {
		return none, errSourceRestorePrepare
	}
	bundle := filepath.Join(p.directory(), "bundle")
	if sourceRestoreMkdir(bundle, 0700) != nil {
		return none, errSourceRestorePrepare
	}
	opened, err := recordbackup.OpenComposeSourceBundle(ctx, o.Archive, bundle, o.IdentityPath)
	if err != nil || !reflect.DeepEqual(opened, summary) || sourceRestoreImages(ctx, summary, p.TargetImage) != nil {
		return none, errSourceRestorePrepare
	}
	expectation := sourceCaptureSnapshotExpectation{
		Version: 1, DeploymentID: summary.Bundle.Identity.DeploymentID,
		Application:          sourceRestoreCaptureDomain(summary.Source.Application),
		Witness:              sourceRestoreCaptureDomain(summary.Source.Witness),
		EnrollmentRecoveryID: p.EnrollmentRecoveryID, BirthExpectation: "never-installed",
		Purpose: summary.Source.Purpose,
	}
	session, err := restoreCheckBundle(ctx, bundle, summary.Bundle, &expectation)
	if err != nil {
		return none, errSourceRestorePrepare
	}
	roles, err := os.Open(filepath.Join(bundle, "roles.sql"))
	if err != nil {
		return none, errSourceRestorePrepare
	}
	globals, err := sourceRestoreGlobals(roles)
	roles.Close()
	if err != nil {
		return none, errSourceRestorePrepare
	}
	defer clear(globals)
	deployment := p.deployment()
	if p.TargetImage != summary.Bundle.Identity.Build {
		config, e := restoreCaptureConfig(ctx, deployment)
		if e != nil || restoreInstallComposeAssets(ctx, deployment, p.TargetImage) != nil || os.Chown(filepath.Join(deployment, ".env"), 0, 0) != nil || os.Chmod(filepath.Join(deployment, ".env"), 0600) != nil || restoreMaterializeEnvironment(filepath.Join(deployment, ".env"), project, p.TargetImage, config.values) != nil || restoreCompareConfig(ctx, deployment, project, config) != nil {
			return none, errSourceRestorePrepare
		}
	} else if os.Chown(filepath.Join(deployment, ".env"), 0, 0) != nil || os.Chmod(filepath.Join(deployment, ".env"), 0600) != nil || restorePinEnvironment(filepath.Join(deployment, ".env"), project, p.TargetImage) != nil {
		return none, errSourceRestorePrepare
	}
	pinned := summary.Bundle.Identity
	pinned.Build = p.TargetImage
	if _, err = restoreValidatePinnedConfig(ctx, deployment, project, pinned, session); err != nil || restoreOptionalDirectories(deployment) != nil || restorePrepareDeployment(deployment) != nil {
		return none, errSourceRestorePrepare
	}
	data := filepath.Join(deployment, "data")
	if os.Mkdir(filepath.Join(data, "postgres"), 0700) != nil || sourceRestoreMkdir(filepath.Join(deployment, "maintenance"), 0755) != nil {
		return none, errSourceRestorePrepare
	}
	var postgres unix.Stat_t
	if unix.Lstat(filepath.Join(data, "postgres"), &postgres) != nil || postgres.Mode&unix.S_IFMT != unix.S_IFDIR {
		return none, errSourceRestorePrepare
	}
	p.PostgresDevice, p.PostgresInode = uint64(postgres.Dev), postgres.Ino
	if sourceRestoreCaptureIdentity(&p) != nil || p.checkBtrfsRoots(deployment) != nil {
		return none, errSourceRestorePrepare
	}
	created := false
	defer func() {
		if !created {
			sourceRestoreDiscardResources(p)
		}
	}()
	out, err := docker(ctx, "network", "create", "--internal", "--label", "houfeng.restore.operation="+p.OperationID, p.Network)
	if err != nil {
		return none, errSourceRestorePrepare
	}
	p.NetworkID = strings.TrimSpace(string(out))
	if !sourceCaptureHashPattern.MatchString(p.NetworkID) {
		return none, errSourceRestorePrepare
	}
	out, err = docker(ctx, "create", "--pull=never", "--name", p.Database, "--label", "houfeng.restore.operation="+p.OperationID, "--restart=no", "--network", p.Network, "--network-alias", "db", "--mount", restoreDockerMount(filepath.Join(data, "postgres"), "/var/lib/postgresql/data", false), "--mount", restoreDockerMount(filepath.Join(data, "secrets", "db-init", "postgres_bootstrap_password"), "/run/secrets/postgres_bootstrap_password", true), "-e", "POSTGRES_USER=postgres", "-e", "POSTGRES_DB=postgres", "-e", "POSTGRES_PASSWORD_FILE=/run/secrets/postgres_bootstrap_password", summary.Bundle.Identity.DatabaseImage)
	if err != nil {
		return none, errSourceRestorePrepare
	}
	p.DatabaseID = strings.TrimSpace(string(out))
	if !sourceCaptureHashPattern.MatchString(p.DatabaseID) {
		return none, errSourceRestorePrepare
	}
	watchdog, err := restoreStartWatchdog(p.DatabaseID, p.OperationID)
	if err != nil {
		return none, errSourceRestorePrepare
	}
	defer watchdog.stop()
	if restoreInspectIsolation(ctx, p.DatabaseID, p.operation()) != nil || sourceRestoreNetwork(ctx, p, true) != nil || sourceRestoreMounts(ctx, p, true) != nil || restoreWaitDatabase(ctx, p.DatabaseID) != nil {
		return none, errSourceRestorePrepare
	}
	if dockerIO(ctx, bytes.NewReader(globals), io.Discard, "exec", "-i", "--user", "postgres", p.DatabaseID, "psql", "-X", "-U", "postgres", "-d", "postgres", "--set=ON_ERROR_STOP=1") != nil {
		return none, errSourceRestorePrepare
	}
	dump, err := os.Open(filepath.Join(bundle, "database.dump"))
	if err != nil {
		return none, errSourceRestorePrepare
	}
	err = dockerIO(ctx, dump, io.Discard, "exec", "-i", "--user", "postgres", p.DatabaseID, "pg_restore", "-U", "postgres", "-d", "postgres", "--create", "--exit-on-error")
	dump.Close()
	if err != nil || restoreSequences(ctx, p.DatabaseID, bundle) != nil {
		return none, errSourceRestorePrepare
	}
	agents := filepath.Join(bundle, "agents")
	if _, err := os.Lstat(agents); errors.Is(err, os.ErrNotExist) {
		agents = ""
	} else if err != nil {
		return none, errSourceRestorePrepare
	}
	coverage, err := stageAgentState(ctx, p.DatabaseID, session, agents, "", "", true)
	if err != nil || !slices.Equal(coverage.IncludedSessions, summary.Bundle.AgentState.IncludedSessions) || !slices.Equal(coverage.OmittedActiveSessions, summary.Bundle.AgentState.OmittedActiveSessions) {
		return none, errSourceRestorePrepare
	}
	conn, err := sourceRestoreConnection(ctx, p)
	if err != nil {
		return none, errSourceRestorePrepare
	}
	p.Application, err = sourceRestorePhysical(ctx, conn, p)
	if err == nil {
		p.Manifest, err = sourceRestoreVerifyPredecessor(ctx, conn, p)
	}
	conn.Close(context.Background())
	if err != nil || watchdog.stop() != nil {
		return none, errSourceRestorePrepare
	}
	if restoreSyncDir(data) != nil || restoreSyncDir(deployment) != nil || restoreWriteJSON(p.directory(), "prepared.json", p, 0600) != nil {
		return none, errSourceRestorePrepare
	}
	created = true
	return sourceRestoreReadTarget(ctx, o, summary, recoveryID, enrollmentRecoveryID, true)
}

// Set the requested mode after mkdir applies the umask and inherits setgid.
func sourceRestoreMkdir(path string, mode os.FileMode) error {
	if err := os.Mkdir(path, mode); err != nil {
		return err
	}
	return os.Chmod(path, mode)
}

// sourceRestoreReadTarget reopens the exact protected receipt and archive,
// starts only its isolated database, and independently remeasures its identity.
// predecessor is used before W2's first write; after that the caller verifies
// its own exact phase without requiring the old C84 projection to remain.
func sourceRestoreReadTarget(ctx context.Context, o Options, summary recordbackup.ComposeSourceBundleSummary, recoveryID, enrollmentRecoveryID string, predecessor bool) (sourceRestorePrepared, error) {
	var p sourceRestorePrepared
	target, project, err := restoreTargetPath(o, false)
	if err != nil {
		return p, errSourceRestorePrepare
	}
	dir := target + ".houfeng-source-restore"
	if privateRecoveryDirectory(dir) != nil {
		return p, errSourceRestorePrepare
	}
	body, err := readPrivateRecoveryFile(filepath.Join(dir, "prepared.json"), 1<<20)
	if err != nil {
		return p, errSourceRestorePrepare
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&p) != nil {
		return sourceRestorePrepared{}, errSourceRestorePrepare
	}
	canonical, err := json.Marshal(p)
	if err != nil || !bytes.Equal(append(canonical, '\n'), body) || !p.validIdentity() || p.Target != target || p.Project != project || p.RecoveryID != recoveryID || p.EnrollmentRecoveryID != enrollmentRecoveryID || p.TargetImage != o.TargetImageID || !reflect.DeepEqual(p.Summary, summary) || !sourceCaptureIDPattern.MatchString(p.OperationID) || p.Network != "houfeng-source-restore-"+p.OperationID || p.Database != "houfeng-source-restore-db-"+p.OperationID || !sourceCaptureHashPattern.MatchString(p.NetworkID) || !sourceCaptureHashPattern.MatchString(p.DatabaseID) {
		return sourceRestorePrepared{}, errSourceRestorePrepare
	}
	opened, err := recordbackup.OpenComposeSourceBundle(ctx, o.Archive, "", o.IdentityPath)
	if err != nil || !reflect.DeepEqual(opened, summary) || sourceRestoreImages(ctx, summary, p.TargetImage) != nil {
		return sourceRestorePrepared{}, errSourceRestorePrepare
	}
	if err := sourceRestoreJoinNamespaceWorker(ctx, p); err != nil {
		return sourceRestorePrepared{}, err
	}
	if restoreEmptyTarget(target) != nil || restoreNoProjectResources(ctx, project) != nil || restoreCheckStopped(ctx, p.operation()) != nil || restoreInspectIsolation(ctx, p.DatabaseID, p.operation()) != nil || sourceRestoreNetwork(ctx, p, false) != nil || sourceRestoreMounts(ctx, p, false) != nil {
		return sourceRestorePrepared{}, errSourceRestorePrepare
	}
	watchdog, err := restoreStartWatchdog(p.DatabaseID, p.OperationID)
	if err != nil {
		return sourceRestorePrepared{}, errSourceRestorePrepare
	}
	defer watchdog.stop()
	if restoreWaitDatabase(ctx, p.DatabaseID) != nil {
		return sourceRestorePrepared{}, errSourceRestorePrepare
	}
	conn, err := sourceRestoreConnection(ctx, p)
	if err != nil {
		return sourceRestorePrepared{}, errSourceRestorePrepare
	}
	physical, err := sourceRestorePhysical(ctx, conn, p)
	if err == nil && physical != p.Application {
		err = errSourceRestorePrepare
	}
	if err == nil && predecessor {
		var manifest [32]byte
		manifest, err = sourceRestoreVerifyPredecessor(ctx, conn, p)
		if manifest != p.Manifest {
			err = errSourceRestorePrepare
		}
	}
	conn.Close(context.Background())
	if err != nil || watchdog.stop() != nil {
		return sourceRestorePrepared{}, errSourceRestorePrepare
	}
	return p, nil
}

func sourceRestoreDiscardResources(p sourceRestorePrepared) {
	ctx := context.Background()
	for _, item := range []struct{ kind, name string }{{"container", p.Database}, {"network", p.Network}} {
		format := "{{index .Config.Labels \"houfeng.restore.operation\"}}"
		if item.kind == "network" {
			format = "{{index .Labels \"houfeng.restore.operation\"}}"
		}
		out, err := docker(ctx, item.kind, "inspect", "--format", format, item.name)
		if err == nil && strings.TrimSpace(string(out)) == p.OperationID {
			_, _ = docker(ctx, item.kind, "rm", item.name)
		}
	}
}
