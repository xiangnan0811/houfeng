//go:build linux

package composerecovery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/attachments"
	"houfeng/internal/center/deploy"
)

var errSourceRestoreOnline = errors.New("source restore activation failed or is uncertain")

type sourceRestoreOpenState struct {
	RID, Coverage, Credentials, Namespace, Manifest string
	Generation, Revision                            int64
	Opened                                          bool
}

func sourceRestoreReadOpenState(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, lock bool) (sourceRestoreOpenState, error) {
	var state sourceRestoreOpenState
	query := `select s.recovery_id,s.generation,encode(s.coverage_seal,'hex'),
		encode(s.credential_manifest_digest,'hex'),encode(s.namespace_handoff_digest,'hex'),
		l.revision,encode(l.manifest_digest,'hex'),l.opened
		from public.source_authority_admission s
		cross join record_platform_internal.record_birth_launch_state l
		where s.singleton and l.singleton and s.mode='active'`
	if lock {
		query += ` for update of s, l`
	}
	err := db.QueryRow(ctx, query).Scan(&state.RID, &state.Generation, &state.Coverage, &state.Credentials, &state.Namespace, &state.Revision, &state.Manifest, &state.Opened)
	if err != nil || state.Generation != 2 || state.Revision <= 0 ||
		!sourceCaptureHashPattern.MatchString(state.Coverage) || !sourceCaptureHashPattern.MatchString(state.Credentials) ||
		!sourceCaptureHashPattern.MatchString(state.Namespace) || !sourceCaptureHashPattern.MatchString(state.Manifest) {
		return sourceRestoreOpenState{}, errSourceRestoreOnline
	}
	return state, nil
}

// sourceRestoreOpenVerified first performs the independent completed-recovery
// verification, then pins its observed APP state under the C85 write locks.
func sourceRestoreOpenVerified(ctx context.Context, conn *pgx.Conn, p sourceRestorePrepared, verify sourceRestoreVerifyCompleted, liveBoot string) (int64, error) {
	if ctx == nil || conn == nil || verify == nil || !sourceCaptureIDPattern.MatchString(p.RecoveryID) || !sourceCaptureIDPattern.MatchString(liveBoot) || liveBoot == "00000000-0000-0000-0000-000000000000" {
		return 0, errSourceRestoreOnline
	}
	before, err := sourceRestoreReadOpenState(ctx, conn, false)
	if err != nil || before.RID != p.RecoveryID {
		return 0, errSourceRestoreOnline
	}
	physical, err := sourceRestorePhysical(ctx, conn, p)
	if err != nil || physical != p.Application || verify(ctx, conn, p, p.Target) != nil {
		return 0, errSourceRestoreOnline
	}
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return 0, errSourceRestoreOnline
	}
	defer tx.Rollback(context.Background())
	current, err := sourceRestoreReadOpenState(ctx, tx, true)
	if err != nil || current != before {
		return 0, errSourceRestoreOnline
	}
	// The exact C85 transition also seeds or refreshes the current boot consent.
	// Completed same-boot replay never reaches this write path.
	if _, err := tx.Exec(ctx, `select record_platform_internal.source_compose_recovery_open($1,$2,$3::uuid)`, p.RecoveryID, current.Revision, liveBoot); err != nil {
		return 0, errSourceRestoreOnline
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, errSourceRestoreOnline
	}
	return current.Revision, nil
}

// sourceRestoreLeaseObservation is measured against APP's clock, not the host
// clock. Both deterministic members must have the same real heartbeat and
// expiry; one observation alone is not proof that the authority is renewing.
type sourceRestoreLeaseObservation struct {
	UpdatedAt time.Time
	Expiry    time.Time
	DBTime    time.Time
}

func sourceRestoreObserveLease(ctx context.Context, conn *pgx.Conn, p sourceRestorePrepared, revision int64) (sourceRestoreLeaseObservation, error) {
	var observed sourceRestoreLeaseObservation
	var valid bool
	err := conn.QueryRow(ctx, `select coalesce(
		s.mode='active' and s.recovery_id=$1 and s.deployment_id=$3 and s.generation=2 and l.opened and l.revision=$2
		and (select count(*) from public.deployment_membership)=2
		and c.deployment_id=s.deployment_id and w.deployment_id=s.deployment_id
		and c.project_id='default' and w.project_id='default'
		and c.instance_kind='api' and w.instance_kind='worker'
		and c.capability='records.runtime' and w.capability='records.runtime'
		and c.deployment_epoch=2 and w.deployment_epoch=2
		and c.fence_contract_version=1 and w.fence_contract_version=1
		and c.load_balancer_admitted and not c.queue_admitted
		and not w.load_balancer_admitted and w.queue_admitted
		and c.heartbeat_expires_at=w.heartbeat_expires_at and c.updated_at=w.updated_at, false),
		c.updated_at,c.heartbeat_expires_at,clock_timestamp()
		from public.source_authority_admission s
		cross join record_platform_internal.record_birth_launch_state l
		join public.deployment_membership c on c.instance_id='compose-center'
		join public.deployment_membership w on w.instance_id='compose-processor'
		where s.singleton and l.singleton`, p.RecoveryID, revision, p.Summary.Bundle.Identity.DeploymentID).Scan(&valid, &observed.UpdatedAt, &observed.Expiry, &observed.DBTime)
	if err != nil || !valid || observed.UpdatedAt.IsZero() || !observed.Expiry.After(observed.DBTime) {
		return sourceRestoreLeaseObservation{}, errSourceRestoreOnline
	}
	return observed, nil
}

// Two observations must come from one continuously verified authority process.
func sourceRestoreWaitRenewal(ctx context.Context, conn *pgx.Conn, p sourceRestorePrepared, revision int64, checkProcess func(context.Context) error) error {
	if ctx == nil || conn == nil || checkProcess == nil {
		return errSourceRestoreOnline
	}
	waitCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	ctx = waitCtx
	var first sourceRestoreLeaseObservation
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		if checkProcess(ctx) != nil {
			return errSourceRestoreOnline
		}
		observed, err := sourceRestoreObserveLease(ctx, conn, p, revision)
		if err != nil {
			return errSourceRestoreOnline
		}
		if first.UpdatedAt.IsZero() {
			first = observed
		} else if observed.UpdatedAt.After(first.UpdatedAt) && observed.Expiry.After(first.Expiry) {
			if checkProcess(ctx) != nil {
				return errSourceRestoreOnline
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return errSourceRestoreOnline
		case <-ticker.C:
		}
	}
}

// sourceRestoreCloseAndDrain is called after the controller has withheld
// ingress and stopped every known writer. It can run without W2 availability.
// An uncertain close or remaining backend is a failure, never a clean result.
func sourceRestoreCloseAndDrain(ctx context.Context, conn *pgx.Conn, p sourceRestorePrepared, revision int64) error {
	if ctx == nil || conn == nil || revision <= 0 {
		return errSourceRestoreOnline
	}
	physical, err := sourceRestorePhysical(ctx, conn, p)
	if err != nil || physical != p.Application {
		return errSourceRestoreOnline
	}
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return errSourceRestoreOnline
	}
	defer tx.Rollback(context.Background())
	var rid string
	var actualRevision int64
	if tx.QueryRow(ctx, `select s.recovery_id,l.revision from public.source_authority_admission s
		cross join record_platform_internal.record_birth_launch_state l
		where s.singleton and l.singleton for update of s,l`).Scan(&rid, &actualRevision) != nil || rid != p.RecoveryID || actualRevision != revision {
		return errSourceRestoreOnline
	}
	if _, err := tx.Exec(ctx, `select record_platform_internal.record_birth_launch_close($1)`, revision); err != nil || tx.Commit(ctx) != nil {
		return errSourceRestoreOnline
	}
	var prepared, otherDatabases, remaining int64
	var terminated bool
	if conn.QueryRow(ctx, `select count(*) from pg_catalog.pg_prepared_xacts`).Scan(&prepared) != nil || prepared != 0 ||
		conn.QueryRow(ctx, `select count(*) from pg_catalog.pg_database where datname not in ('houfeng','postgres','template0','template1')`).Scan(&otherDatabases) != nil || otherDatabases != 0 ||
		conn.QueryRow(ctx, `select coalesce(bool_and(pg_catalog.pg_terminate_backend(pid,5000)),true) from pg_catalog.pg_stat_activity where backend_type='client backend' and pid<>pg_catalog.pg_backend_pid()`).Scan(&terminated) != nil || !terminated ||
		conn.QueryRow(ctx, `select count(*) from pg_catalog.pg_stat_activity where backend_type='client backend' and pid<>pg_catalog.pg_backend_pid()`).Scan(&remaining) != nil || remaining != 0 ||
		conn.QueryRow(ctx, `select count(*) from pg_catalog.pg_prepared_xacts`).Scan(&prepared) != nil || prepared != 0 {
		return errSourceRestoreOnline
	}
	return nil
}

// An OPEN launch can be refreshed only after a previous boot is closed and
// drained. A missing boot proof is valid only before the first OPEN.
func sourceRestoreStaleBootNeedsDrain(state sourceRestoreOpenState, recoveryID, proofRID, liveBoot string, storedBoot *string) (bool, error) {
	if !sourceCaptureIDPattern.MatchString(recoveryID) || state.RID != recoveryID || proofRID != recoveryID || state.Generation != 2 || state.Revision <= 0 ||
		!sourceCaptureIDPattern.MatchString(liveBoot) || liveBoot == "00000000-0000-0000-0000-000000000000" {
		return false, errSourceRestoreOnline
	}
	if storedBoot == nil {
		if state.Opened {
			return false, errSourceRestoreOnline
		}
		return false, nil
	}
	if !sourceCaptureIDPattern.MatchString(*storedBoot) || *storedBoot == "00000000-0000-0000-0000-000000000000" {
		return false, errSourceRestoreOnline
	}
	return state.Opened && *storedBoot != liveBoot, nil
}

// The isolated database and source EX guard remain held throughout this read,
// close and drain. The namespace proof is tied to the sealed handoff digest.
func sourceRestoreClosePriorBoot(ctx context.Context, conn *pgx.Conn, p sourceRestorePrepared, liveBoot string) error {
	physical, err := sourceRestorePhysical(ctx, conn, p)
	if err != nil || physical != p.Application {
		return errSourceRestoreOnline
	}
	read := func() (sourceRestoreOpenState, string, *string, error) {
		state, err := sourceRestoreReadOpenState(ctx, conn, false)
		if err != nil {
			return state, "", nil, errSourceRestoreOnline
		}
		var proofRID string
		var storedBoot *string
		err = conn.QueryRow(ctx, `select n.recovery_id,b.live_boot::text
			from record_platform_internal.source_compose_recovery_namespace n
			left join record_platform_internal.source_compose_recovery_boot b using(singleton)
			where n.singleton and n.recovery_id=$1 and n.handoff_digest=decode($2,'hex')`, p.RecoveryID, state.Namespace).Scan(&proofRID, &storedBoot)
		if err != nil {
			return state, "", nil, errSourceRestoreOnline
		}
		return state, proofRID, storedBoot, nil
	}
	state, proofRID, storedBoot, err := read()
	if err != nil {
		return errSourceRestoreOnline
	}
	drain, err := sourceRestoreStaleBootNeedsDrain(state, p.RecoveryID, proofRID, liveBoot, storedBoot)
	if err != nil {
		return errSourceRestoreOnline
	}
	if !drain {
		return nil
	}
	if sourceRestoreCloseAndDrain(ctx, conn, p, state.Revision) != nil {
		return errSourceRestoreOnline
	}
	state.Opened = false
	after, afterRID, afterBoot, err := read()
	if err != nil || after != state || afterRID != proofRID || !reflect.DeepEqual(afterBoot, storedBoot) {
		return errSourceRestoreOnline
	}
	return nil
}

// sourceRestoreIsolatedDB owns the watchdog for the published PGDATA until the
// staged authority is stopped and the controller transitions to Compose.
type sourceRestoreIsolatedDB struct {
	p                     sourceRestorePrepared
	network, database     string
	networkID, databaseID string
	conn                  *pgx.Conn
	watchdog              *restoreWatchdog
}

func sourceRestoreStartIsolated(ctx context.Context, p sourceRestorePrepared, verify sourceRestoreVerifyCompleted) (*sourceRestoreIsolatedDB, error) {
	if ctx == nil || verify == nil || checkLocalDocker(ctx) != nil || privateRecoveryDirectory(p.directory()) != nil || restoreNoProjectResources(ctx, p.Project) != nil {
		return nil, errSourceRestoreOnline
	}
	var intent, receipt sourceRestorePublication
	ok, err := sourceRestoreRecord(filepath.Join(p.directory(), "publication-intent.json"), &intent)
	if err != nil || !ok || intent.Version != 1 || !reflect.DeepEqual(intent.Prepared, p) || !sourceCaptureHashPattern.MatchString(intent.Inventory) {
		return nil, errSourceRestoreOnline
	}
	ok, err = sourceRestoreRecord(filepath.Join(p.directory(), "publication-receipt.json"), &receipt)
	if err != nil || !ok || !reflect.DeepEqual(intent, receipt) || sourceRestorePostgresAnchor(p.Target, p) != nil || sourceRestoreActivationInventory(ctx, p) != nil || sourceRestoreRecordOnce(p.directory(), "verify-intent.json", intent) != nil {
		return nil, errSourceRestoreOnline
	}
	db := &sourceRestoreIsolatedDB{p: p, network: "houfeng-source-verify-" + p.OperationID, database: "houfeng-source-verify-db-" + p.OperationID}
	db.networkID, err = sourceRestoreNamedResource(ctx, "network", db.network)
	if err != nil {
		return nil, errSourceRestoreOnline
	}
	if db.networkID == "" {
		out, createErr := docker(ctx, "network", "create", "--internal", "--label", "houfeng.restore.operation="+p.OperationID, db.network)
		if createErr != nil {
			return nil, errSourceRestoreOnline
		}
		db.networkID = strings.TrimSpace(string(out))
	}
	if !sourceCaptureHashPattern.MatchString(db.networkID) {
		return nil, errSourceRestoreOnline
	}
	db.databaseID, err = sourceRestoreNamedResource(ctx, "container", db.database)
	if err != nil {
		return nil, errSourceRestoreOnline
	}
	if db.databaseID == "" {
		out, createErr := docker(ctx, "create", "--pull=never", "--name", db.database, "--label", "houfeng.restore.operation="+p.OperationID, "--restart=no", "--network", db.network, "--network-alias", "db", "--mount", restoreDockerMount(filepath.Join(p.Target, "data", "postgres"), "/var/lib/postgresql/data", false), "--mount", restoreDockerMount(filepath.Join(p.Target, "data", "secrets", "db-init", "postgres_bootstrap_password"), "/run/secrets/postgres_bootstrap_password", true), "-e", "POSTGRES_USER=postgres", "-e", "POSTGRES_DB=postgres", "-e", "POSTGRES_PASSWORD_FILE=/run/secrets/postgres_bootstrap_password", p.Summary.Bundle.Identity.DatabaseImage)
		if createErr != nil {
			return nil, errSourceRestoreOnline
		}
		db.databaseID = strings.TrimSpace(string(out))
	}
	if !sourceCaptureHashPattern.MatchString(db.databaseID) {
		return nil, errSourceRestoreOnline
	}
	if _, err := sourceRestorePublishedDB(ctx, p, p.Target, db.network, db.database, db.networkID, db.databaseID, false); err != nil {
		return nil, errSourceRestoreOnline
	}
	db.watchdog, err = restoreStartWatchdog(db.databaseID, p.OperationID)
	if err != nil {
		return nil, errSourceRestoreOnline
	}
	success := false
	defer func() {
		if !success {
			_ = db.watchdog.stop()
		}
	}()
	if restoreWaitDatabase(ctx, db.databaseID) != nil {
		return nil, errSourceRestoreOnline
	}
	address, err := sourceRestorePublishedDB(ctx, p, p.Target, db.network, db.database, db.networkID, db.databaseID, true)
	if err != nil {
		return nil, errSourceRestoreOnline
	}
	secret, err := os.ReadFile(filepath.Join(p.Target, "data", "secrets", "db-init", "postgres_bootstrap_password"))
	if err != nil || len(secret) == 0 || len(secret) > 4096 {
		clear(secret)
		return nil, errSourceRestoreOnline
	}
	defer clear(secret)
	config, err := pgx.ParseConfig("")
	if err != nil {
		return nil, errSourceRestoreOnline
	}
	config.Host, config.Port, config.Database, config.User, config.Password = address, 5432, p.Application.DatabaseName, "postgres", string(secret)
	config.TLSConfig, config.Fallbacks, config.RuntimeParams = nil, nil, map[string]string{}
	db.conn, err = pgx.ConnectConfig(ctx, config)
	if err != nil {
		return nil, errSourceRestoreOnline
	}
	physical, err := sourceRestorePhysical(ctx, db.conn, p)
	if err != nil || physical != p.Application || verify(ctx, db.conn, p, p.Target) != nil {
		_ = db.conn.Close(context.Background())
		return nil, errSourceRestoreOnline
	}
	success = true
	return db, nil
}

// The staged authority must already be stopped and detached: the existing
// publication inspector then proves this is the sole remaining DB endpoint.
func (db *sourceRestoreIsolatedDB) stop(ctx context.Context) error {
	if db == nil || db.conn == nil || db.watchdog == nil {
		return errSourceRestoreOnline
	}
	closeErr := db.conn.Close(context.Background())
	stopErr := db.watchdog.stop()
	if closeErr != nil || stopErr != nil {
		return errSourceRestoreOnline
	}
	if _, err := sourceRestorePublishedDB(ctx, db.p, db.p.Target, db.network, db.database, db.networkID, db.databaseID, false); err != nil {
		return errSourceRestoreOnline
	}
	if _, err := docker(ctx, "container", "rm", db.databaseID); err != nil {
		return errSourceRestoreOnline
	}
	if _, err := docker(ctx, "network", "rm", db.networkID); err != nil {
		return errSourceRestoreOnline
	}
	return nil
}

// sourceRestoreNamespaceWorker checks identity before starting or cleaning a
// possibly interrupted read-only participant. It never removes another task.
func sourceRestoreNamespaceWorker(ctx context.Context, p sourceRestorePrepared, networkID, id string) error {
	body, err := docker(ctx, "inspect", id)
	var containers []struct {
		ID, Name, Image string
		Config          struct {
			User            string
			Entrypoint, Cmd []string
			Labels          map[string]string
		}
		HostConfig struct {
			NetworkMode                  string
			ReadonlyRootfs               bool
			Privileged                   bool
			CapDrop, CapAdd, SecurityOpt []string
			RestartPolicy                struct{ Name string }
		}
		Mounts []struct {
			Type, Source, Destination string
			RW                        bool
		}
	}
	if err != nil || json.Unmarshal(body, &containers) != nil || len(containers) != 1 {
		return errSourceRestoreOnline
	}
	c := containers[0]
	if c.ID != id || c.Name != "/houfeng-source-namespace-"+p.OperationID || c.Image != p.TargetImage || c.Config.Labels["houfeng.restore.operation"] != p.OperationID ||
		!reflect.DeepEqual(c.Config.Entrypoint, []string{"/usr/local/bin/houfeng-record-platform-admin"}) ||
		c.HostConfig.NetworkMode != networkID || !c.HostConfig.ReadonlyRootfs || c.HostConfig.Privileged || c.HostConfig.RestartPolicy.Name != "no" ||
		!reflect.DeepEqual(c.HostConfig.CapDrop, []string{"ALL"}) || !reflect.DeepEqual(c.HostConfig.SecurityOpt, []string{"no-new-privileges:true"}) {
		return errSourceRestoreOnline
	}
	want := map[string]string{"/var/lib/houfeng/attachments": filepath.Join(p.Target, "data", "attachments")}
	switch {
	case c.Config.User == "10001:10001" && reflect.DeepEqual(c.Config.Cmd, []string{"deploy-verify-source-recovery-namespace", "--recovery-id", p.RecoveryID}) && len(c.HostConfig.CapAdd) == 0:
		want["/run/secrets"] = filepath.Join(p.Target, "data", "secrets", "local-namespace-init")
	case c.Config.User == "0:0" && reflect.DeepEqual(c.Config.Cmd, []string{"deploy-observe-source-recovery-namespace", "--recovery-id", p.RecoveryID}) && sourceRestoreCapabilitiesMatch(c.HostConfig.CapAdd, "DAC_OVERRIDE"):
		want["/var/lib/houfeng/local-namespace-init"] = filepath.Join(p.Target, "data", "local-namespace-init")
		want["/run/secrets/postgres_bootstrap_password"] = filepath.Join(p.Target, "data", "secrets", "db-init", "postgres_bootstrap_password")
	default:
		return errSourceRestoreOnline
	}
	if len(c.Mounts) != len(want) {
		return errSourceRestoreOnline
	}
	for _, m := range c.Mounts {
		source, ok := want[m.Destination]
		if !ok || m.Type != "bind" || m.Source != source || m.RW {
			return errSourceRestoreOnline
		}
		delete(want, m.Destination)
	}
	return nil
}

func sourceRestoreNamespaceRun(ctx context.Context, p sourceRestorePrepared, networkID string, observe bool) ([]byte, error) {
	if ctx == nil || !sourceCaptureHashPattern.MatchString(networkID) || !sourceCaptureIDPattern.MatchString(p.RecoveryID) || !sourceCaptureIDPattern.MatchString(p.OperationID) {
		return nil, errSourceRestoreOnline
	}
	name := "houfeng-source-namespace-" + p.OperationID
	old, err := sourceRestoreNamedResource(ctx, "container", name)
	if err != nil {
		return nil, errSourceRestoreOnline
	}
	if old != "" {
		if sourceRestoreNamespaceWorker(ctx, p, networkID, old) != nil {
			return nil, errSourceRestoreOnline
		}
		if _, err := docker(ctx, "container", "rm", "-f", old); err != nil {
			return nil, errSourceRestoreOnline
		}
	}
	args := []string{"create", "--pull=never", "--name", name, "--label", "houfeng.restore.operation=" + p.OperationID, "--restart=no", "--network", networkID,
		"--cap-drop=ALL", "--security-opt=no-new-privileges:true", "--read-only",
		"--mount", restoreDockerMount(filepath.Join(p.Target, "data", "attachments"), "/var/lib/houfeng/attachments", true)}
	command := "deploy-verify-source-recovery-namespace"
	if observe {
		args = append(args, "--user", "0:0", "--cap-add=DAC_OVERRIDE",
			"--mount", restoreDockerMount(filepath.Join(p.Target, "data", "local-namespace-init"), "/var/lib/houfeng/local-namespace-init", true),
			"--mount", restoreDockerMount(filepath.Join(p.Target, "data", "secrets", "db-init", "postgres_bootstrap_password"), "/run/secrets/postgres_bootstrap_password", true))
		command = "deploy-observe-source-recovery-namespace"
	} else {
		args = append(args, "--user", "10001:10001", "--mount", restoreDockerMount(filepath.Join(p.Target, "data", "secrets", "local-namespace-init"), "/run/secrets", true))
	}
	args = append(args, "--entrypoint", "/usr/local/bin/houfeng-record-platform-admin", p.TargetImage, command, "--recovery-id", p.RecoveryID)
	out, err := docker(ctx, args...)
	id := strings.TrimSpace(string(out))
	if err != nil || !sourceCaptureHashPattern.MatchString(id) || sourceRestoreNamespaceWorker(ctx, p, networkID, id) != nil {
		return nil, errSourceRestoreOnline
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if sourceRestoreNamespaceWorker(cleanup, p, networkID, id) == nil {
			_, _ = docker(cleanup, "container", "rm", "-f", id)
		}
	}()
	output, err := docker(ctx, "start", "--attach", id)
	if err != nil {
		return nil, errSourceRestoreOnline
	}
	status, err := docker(ctx, "inspect", "--format", "{{.State.Status}} {{.State.ExitCode}}", id)
	if err != nil || strings.TrimSpace(string(status)) != "exited 0" || sourceRestoreNamespaceWorker(ctx, p, networkID, id) != nil {
		return nil, errSourceRestoreOnline
	}
	if _, err := docker(ctx, "container", "rm", id); err != nil {
		return nil, errSourceRestoreOnline
	}
	return output, nil
}

func sourceRestoreVerifyNamespace(ctx context.Context, p sourceRestorePrepared, networkID string) error {
	_, err := sourceRestoreNamespaceRun(ctx, p, networkID, false)
	return err
}

func sourceRestoreObserveNamespaceBoot(ctx context.Context, p sourceRestorePrepared, networkID string) (string, error) {
	body, err := sourceRestoreNamespaceRun(ctx, p, networkID, true)
	if err != nil {
		return "", errSourceRestoreOnline
	}
	var observed struct {
		BootID string `json:"boot_id"`
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&observed) != nil {
		return "", errSourceRestoreOnline
	}
	canonical, err := json.Marshal(observed)
	if err != nil || !bytes.Equal(append(canonical, '\n'), body) || !sourceCaptureIDPattern.MatchString(observed.BootID) || observed.BootID == "00000000-0000-0000-0000-000000000000" {
		return "", errSourceRestoreOnline
	}
	return observed.BootID, nil
}

// sourceRestoreActivationRecord binds every phase to the exact private
// publication, including the original target, RID, pinned image and PGDATA.
type sourceRestoreActivationRecord struct {
	Version     int                      `json:"version"`
	Publication sourceRestorePublication `json:"publication"`
}

type sourceRestoreBootCompletion struct {
	Version    int                           `json:"version"`
	Boot       string                        `json:"boot_id"`
	Activation sourceRestoreActivationRecord `json:"activation"`
}

func sourceRestoreCurrentBoot() (string, error) {
	boot, err := attachments.LiveLocalBootID()
	if err != nil || !sourceCaptureIDPattern.MatchString(boot) || boot == "00000000-0000-0000-0000-000000000000" {
		return "", errSourceRestoreOnline
	}
	return boot, nil
}

func sourceRestoreBootCompletionName(boot string) string {
	return "activation-complete-" + boot + ".json"
}

func sourceRestoreHasBootCompletion(p sourceRestorePrepared, identity sourceRestoreActivationRecord, boot string) (bool, error) {
	if !sourceCaptureIDPattern.MatchString(boot) || boot == "00000000-0000-0000-0000-000000000000" {
		return false, errSourceRestoreOnline
	}
	want := sourceRestoreBootCompletion{Version: 1, Boot: boot, Activation: identity}
	var actual sourceRestoreBootCompletion
	ok, err := sourceRestoreRecord(filepath.Join(p.directory(), sourceRestoreBootCompletionName(boot)), &actual)
	if err != nil || ok && !reflect.DeepEqual(actual, want) {
		return false, errSourceRestoreOnline
	}
	return ok, nil
}

// Orphaned activation evidence must never be treated as a fresh target.
func sourceRestoreHasHistoricalCompletion(p sourceRestorePrepared) (bool, error) {
	entries, err := os.ReadDir(p.directory())
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, errSourceRestoreOnline
	}
	for _, entry := range entries {
		name := entry.Name()
		if name == "activation-exposed.json" || name == "activation-stage.json" || name == "activation-writers.json" || name == "topology-stage-intent.json" || strings.HasPrefix(name, "activation-complete-") && strings.HasSuffix(name, ".json") {
			return true, nil
		}
	}
	return false, nil
}

func sourceRestoreActivationIdentity(p sourceRestorePrepared) (sourceRestoreActivationRecord, error) {
	var intent, receipt sourceRestorePublication
	if privateRecoveryDirectory(p.directory()) != nil {
		return sourceRestoreActivationRecord{}, errSourceRestoreOnline
	}
	ok, err := sourceRestoreRecord(filepath.Join(p.directory(), "publication-intent.json"), &intent)
	if err != nil || !ok || intent.Version != 1 || !reflect.DeepEqual(intent.Prepared, p) || !sourceCaptureHashPattern.MatchString(intent.Inventory) {
		return sourceRestoreActivationRecord{}, errSourceRestoreOnline
	}
	ok, err = sourceRestoreRecord(filepath.Join(p.directory(), "publication-receipt.json"), &receipt)
	if err != nil || !ok || !reflect.DeepEqual(receipt, intent) || sourceRestorePostgresAnchor(p.Target, p) != nil {
		return sourceRestoreActivationRecord{}, errSourceRestoreOnline
	}
	return sourceRestoreActivationRecord{Version: 1, Publication: intent}, nil
}

func sourceRestoreActivationHas(p sourceRestorePrepared, name string, want sourceRestoreActivationRecord) (bool, error) {
	var actual sourceRestoreActivationRecord
	ok, err := sourceRestoreRecord(filepath.Join(p.directory(), name), &actual)
	if err != nil || ok && !reflect.DeepEqual(actual, want) {
		return false, errSourceRestoreOnline
	}
	return ok, nil
}

// Only an exact, durable writer marker permits mutable attachment and scanner
// contents to differ from the immutable publication inventory on replay.
func sourceRestoreActivationInventory(ctx context.Context, p sourceRestorePrepared) error {
	identity, err := sourceRestoreActivationIdentity(p)
	if err != nil {
		return errSourceRestoreOnline
	}
	writers, err := sourceRestoreActivationHas(p, "activation-writers.json", identity)
	if err != nil {
		return errSourceRestoreOnline
	}
	if writers {
		for _, name := range []string{"activation-intent.json", "activation-exposed.json", "activation-stage.json"} {
			ok, err := sourceRestoreActivationHas(p, name, identity)
			if err != nil || !ok {
				return errSourceRestoreOnline
			}
		}
	}
	if sourceRestoreCheckActivationInventory(ctx, p, p.Target, identity.Publication.Inventory, writers) != nil {
		return errSourceRestoreOnline
	}
	return nil
}

// sourceRestoreVerifyOnline reads the running physical target without starting
// another PostgreSQL process over its data directory. The topology callback
// checks the exact pinned containers, processes and network on both sides of
// independent APP/W2 verification.
func sourceRestoreVerifyOnline(ctx context.Context, p sourceRestorePrepared, conn *pgx.Conn, networkID string, verify sourceRestoreVerifyCompleted, checkTopology func(context.Context) error) error {
	if ctx == nil || conn == nil || !sourceCaptureHashPattern.MatchString(networkID) || verify == nil || checkTopology == nil || checkTopology(ctx) != nil {
		return errSourceRestoreOnline
	}
	boot, err := sourceRestoreCurrentBoot()
	if err != nil {
		return errSourceRestoreOnline
	}
	identity, err := sourceRestoreActivationIdentity(p)
	if err != nil {
		return errSourceRestoreOnline
	}
	writers, err := sourceRestoreActivationHas(p, "activation-writers.json", identity)
	if err != nil || !writers || sourceRestoreActivationInventory(ctx, p) != nil {
		return errSourceRestoreOnline
	}
	before, err := sourceRestoreReadOpenState(ctx, conn, false)
	if err != nil || before.RID != p.RecoveryID || !before.Opened {
		return errSourceRestoreOnline
	}
	physical, err := sourceRestorePhysical(ctx, conn, p)
	if err != nil || physical != p.Application || verify(ctx, conn, p, p.Target) != nil {
		return errSourceRestoreOnline
	}
	after, err := sourceRestoreReadOpenState(ctx, conn, false)
	if err != nil || after != before {
		return errSourceRestoreOnline
	}
	var matches bool
	if conn.QueryRow(ctx, `select record_platform_internal.source_compose_recovery_matches()`).Scan(&matches) != nil || !matches {
		return errSourceRestoreOnline
	}
	checkBoot := func() error {
		var rid, observedBoot string
		if conn.QueryRow(ctx, `select p.recovery_id, b.live_boot::text
			from record_platform_internal.source_compose_recovery_namespace p
			join record_platform_internal.source_compose_recovery_boot b using(singleton)
			where p.singleton`).Scan(&rid, &observedBoot) != nil || rid != p.RecoveryID || observedBoot != boot {
			return errSourceRestoreOnline
		}
		return nil
	}
	if checkBoot() != nil || sourceRestoreVerifyNamespace(ctx, p, networkID) != nil || checkBoot() != nil {
		return errSourceRestoreOnline
	}
	currentBoot, err := sourceRestoreCurrentBoot()
	if err != nil || currentBoot != boot {
		return errSourceRestoreOnline
	}
	if _, err := sourceRestoreObserveLease(ctx, conn, p, before.Revision); err != nil || checkTopology(ctx) != nil || sourceRestorePostgresAnchor(p.Target, p) != nil {
		return errSourceRestoreOnline
	}
	return nil
}

// sourceRestoreAbort first withholds ingress and joins known writers, then
// closes and drains the exact APP before removing its remaining resources.
func sourceRestoreAbort(ctx context.Context, p sourceRestorePrepared, isolated *sourceRestoreIsolatedDB) error {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()
	if isolated != nil && isolated.conn != nil {
		_ = isolated.conn.Close(context.Background())
		isolated.conn = nil
	}
	conn, cleanup, err := sourceRestoreTopologyQuarantine(cleanupCtx, p)
	if err != nil {
		if isolated != nil && isolated.watchdog != nil {
			_ = isolated.watchdog.stop()
		}
		return errSourceRestoreOnline
	}
	var closeErr error
	if conn != nil {
		guardErr := deploy.WithSourceRecoveryActivationGuard(cleanupCtx, filepath.Join(p.Target, "maintenance", "source", "source-authority.json"), func(guardCtx context.Context) error {
			state, stateErr := sourceRestoreReadOpenState(guardCtx, conn, false)
			if stateErr != nil || state.RID != p.RecoveryID {
				return errSourceRestoreOnline
			}
			return sourceRestoreCloseAndDrain(guardCtx, conn, p, state.Revision)
		})
		if guardErr != nil {
			_ = conn.Close(context.Background())
			if isolated != nil && isolated.watchdog != nil {
				_ = isolated.watchdog.stop()
			}
			return errSourceRestoreOnline
		}
		closeErr = conn.Close(context.Background())
	}
	if isolated != nil && isolated.watchdog != nil && isolated.watchdog.stop() != nil {
		return errSourceRestoreOnline
	}
	inventoryErr := sourceRestoreActivationInventory(cleanupCtx, p)
	if cleanup == nil || cleanup(cleanupCtx) != nil || inventoryErr != nil || closeErr != nil {
		return errSourceRestoreOnline
	}
	return nil
}

// sourceRestoreActivate runs under the caller's exclusive target restore lock.
// Complete replays inspect the live deployment without restarting any client.
func sourceRestoreActivate(ctx context.Context, p sourceRestorePrepared, verify sourceRestoreVerifyCompleted) (result error) {
	if ctx == nil || ctx.Err() != nil || verify == nil {
		return errSourceRestoreOnline
	}
	boot, err := sourceRestoreCurrentBoot()
	if err != nil {
		return errSourceRestoreOnline
	}
	identity, err := sourceRestoreActivationIdentity(p)
	if err != nil {
		return errSourceRestoreOnline
	}
	intent, err := sourceRestoreActivationHas(p, "activation-intent.json", identity)
	if err != nil {
		return errSourceRestoreOnline
	}
	exposed, err := sourceRestoreActivationHas(p, "activation-exposed.json", identity)
	if err != nil || exposed && !intent {
		return errSourceRestoreOnline
	}
	if !intent {
		historical, err := sourceRestoreHasHistoricalCompletion(p)
		if err != nil || historical {
			return errSourceRestoreOnline
		}
	}
	complete, err := sourceRestoreHasBootCompletion(p, identity, boot)
	if err != nil || complete && (!intent || !exposed) {
		return errSourceRestoreOnline
	}
	if complete {
		topology, conn, networkID, err := sourceRestoreTopologyReplay(ctx, p)
		if err != nil || topology == nil || conn == nil {
			return errSourceRestoreOnline
		}
		defer conn.Close(context.Background())
		if sourceRestoreVerifyOnline(ctx, p, conn, networkID, verify, topology.verifyComplete) != nil {
			return errSourceRestoreOnline
		}
		return nil
	}
	if intent {
		if sourceRestoreAbort(ctx, p, nil) != nil {
			return errSourceRestoreOnline
		}
	}
	if sourceRestorePrepareScanner(ctx, p) != nil {
		return errSourceRestoreOnline
	}
	if !intent && sourceRestoreRecordOnce(p.directory(), "activation-intent.json", identity) != nil {
		return errSourceRestoreOnline
	}
	var isolated *sourceRestoreIsolatedDB
	succeeded := false
	defer func() {
		if !succeeded && sourceRestoreAbort(ctx, p, isolated) != nil {
			result = errSourceRestoreOnline
		}
	}()
	isolated, err = sourceRestoreStartIsolated(ctx, p, verify)
	if err != nil {
		return errSourceRestoreOnline
	}
	if sourceRestoreRecordOnce(p.directory(), "activation-exposed.json", identity) != nil {
		return errSourceRestoreOnline
	}
	var revision int64
	err = deploy.WithSourceRecoveryActivationGuard(ctx, filepath.Join(p.Target, "maintenance", "source", "source-authority.json"), func(guardCtx context.Context) error {
		if _, err := sourceRestorePublishedDB(guardCtx, p, p.Target, isolated.network, isolated.database, isolated.networkID, isolated.databaseID, true); err != nil {
			return errSourceRestoreOnline
		}
		currentBoot, bootErr := sourceRestoreCurrentBoot()
		if bootErr != nil || currentBoot != boot || sourceRestoreClosePriorBoot(guardCtx, isolated.conn, p, currentBoot) != nil {
			return errSourceRestoreOnline
		}
		observedBoot, observeErr := sourceRestoreObserveNamespaceBoot(guardCtx, p, isolated.networkID)
		currentBoot, bootErr = sourceRestoreCurrentBoot()
		if observeErr != nil || bootErr != nil || observedBoot != boot || currentBoot != boot {
			return errSourceRestoreOnline
		}
		if _, err := sourceRestorePublishedDB(guardCtx, p, p.Target, isolated.network, isolated.database, isolated.networkID, isolated.databaseID, true); err != nil {
			return errSourceRestoreOnline
		}
		var openErr error
		revision, openErr = sourceRestoreOpenVerified(guardCtx, isolated.conn, p, verify, observedBoot)
		return openErr
	})
	if err != nil || verify(ctx, isolated.conn, p, p.Target) != nil || sourceRestoreVerifyNamespace(ctx, p, isolated.networkID) != nil {
		return errSourceRestoreOnline
	}
	topology, err := sourceRestoreTopologyStage(ctx, p, isolated)
	if err != nil || topology == nil || topology.verifyStage(ctx) != nil || sourceRestoreWaitRenewal(ctx, isolated.conn, p, revision, topology.verifyStage) != nil {
		return errSourceRestoreOnline
	}
	if sourceRestoreRecordOnce(p.directory(), "activation-stage.json", identity) != nil || topology.stopStage(ctx) != nil || isolated.stop(ctx) != nil {
		return errSourceRestoreOnline
	}
	isolated = nil
	conn, networkID, err := topology.startDB(ctx)
	if err != nil || conn == nil {
		return errSourceRestoreOnline
	}
	defer conn.Close(context.Background())
	physical, err := sourceRestorePhysical(ctx, conn, p)
	if err != nil || physical != p.Application || verify(ctx, conn, p, p.Target) != nil || sourceRestoreVerifyNamespace(ctx, p, networkID) != nil {
		return errSourceRestoreOnline
	}
	state, err := sourceRestoreReadOpenState(ctx, conn, false)
	if err != nil || !state.Opened || state.RID != p.RecoveryID || state.Revision != revision {
		return errSourceRestoreOnline
	}
	if topology.startAuthority(ctx) != nil || sourceRestoreWaitRenewal(ctx, conn, p, revision, topology.verifyAuthority) != nil {
		return errSourceRestoreOnline
	}
	if sourceRestoreRecordOnce(p.directory(), "activation-writers.json", identity) != nil {
		return errSourceRestoreOnline
	}
	if topology.startProcessor(ctx) != nil || topology.startCenter(ctx) != nil || sourceRestoreVerifyOnline(ctx, p, conn, networkID, verify, topology.verifyComplete) != nil {
		return errSourceRestoreOnline
	}
	currentBoot, err := sourceRestoreCurrentBoot()
	if err != nil || currentBoot != boot || sourceRestoreRecordOnce(p.directory(), sourceRestoreBootCompletionName(boot), sourceRestoreBootCompletion{Version: 1, Boot: boot, Activation: identity}) != nil {
		return errSourceRestoreOnline
	}
	succeeded = true
	return nil
}

// sourceRestoreVerifyActivated distinguishes a never-attempted activation
// from an incomplete one without starting a second PostgreSQL instance.
func sourceRestoreVerifyActivated(ctx context.Context, p sourceRestorePrepared, completed sourceRestoreVerifyCompleted) (bool, error) {
	if ctx == nil || completed == nil {
		return false, errSourceRestoreOnline
	}
	var stored sourceRestoreActivationRecord
	exists, err := sourceRestoreRecord(filepath.Join(p.directory(), "activation-intent.json"), &stored)
	if err != nil {
		return false, errSourceRestoreOnline
	}
	if !exists {
		historical, historyErr := sourceRestoreHasHistoricalCompletion(p)
		if historyErr != nil || historical {
			return false, errSourceRestoreOnline
		}
		return false, nil
	}
	identity, err := sourceRestoreActivationIdentity(p)
	if err != nil || !reflect.DeepEqual(stored, identity) {
		return false, errSourceRestoreOnline
	}
	exposed, err := sourceRestoreActivationHas(p, "activation-exposed.json", identity)
	if err != nil || !exposed {
		return false, errSourceRestoreOnline
	}
	boot, err := sourceRestoreCurrentBoot()
	if err != nil {
		return false, errSourceRestoreOnline
	}
	finished, err := sourceRestoreHasBootCompletion(p, identity, boot)
	if err != nil || !finished {
		return false, errSourceRestoreOnline
	}
	topology, conn, networkID, err := sourceRestoreTopologyReplay(ctx, p)
	if err != nil || topology == nil || conn == nil {
		return false, errSourceRestoreOnline
	}
	defer conn.Close(context.Background())
	if sourceRestoreVerifyOnline(ctx, p, conn, networkID, completed, topology.verifyComplete) != nil {
		return false, errSourceRestoreOnline
	}
	currentBoot, err := sourceRestoreCurrentBoot()
	if err != nil || currentBoot != boot {
		return false, errSourceRestoreOnline
	}
	return true, nil
}
