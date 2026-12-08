//go:build linux

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sys/unix"

	"houfeng/internal/center/deploy"
	"houfeng/internal/center/platformmigrate"
	"houfeng/internal/center/sourceenrollment"
	"houfeng/internal/center/sourceretirement"
)

var sourceActivationInputSchema = sourceRequestSchema{"action": nil, "request_file": nil, "request_sha256": nil, "image_id": nil, "address": nil, "intent_sha256": nil, "manifest_sha256": nil}

func sourceActivationPipe(fd int, access int) bool {
	var st unix.Stat_t
	flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
	link, linkErr := os.Readlink("/proc/self/fd/" + strconv.Itoa(fd))
	return err == nil && linkErr == nil && strings.HasPrefix(link, "pipe:[") && strings.HasSuffix(link, "]") && flags&unix.O_ACCMODE == access && unix.Fstat(fd, &st) == nil && st.Mode&unix.S_IFMT == unix.S_IFIFO
}

func sourceActivationTrustedParent() bool {
	if os.Getuid() != 10002 || os.Geteuid() != 10002 || !sourceActivationPipe(0, unix.O_RDONLY) || !sourceActivationPipe(1, unix.O_WRONLY) {
		return false
	}
	parent := os.Getppid()
	body, err := os.ReadFile("/proc/" + strconv.Itoa(parent) + "/status")
	if parent <= 1 || err != nil || !strings.Contains(string(body), "\nUid:\t0\t0\t0\t0\n") || os.Getppid() != parent {
		return false
	}
	for _, item := range os.Environ() {
		name, _, ok := strings.Cut(item, "=")
		if !ok || (name != sourceAppBootstrapDatabaseURLEnv && name != sourceWitnessBootstrapDatabaseURLEnv) {
			return false
		}
	}
	return unix.Access("/var/run/docker.sock", unix.W_OK) != nil
}

func sourceActivationReadInput(decoder *json.Decoder) (deploy.SourceActivationInput, error) {
	var raw json.RawMessage
	var input deploy.SourceActivationInput
	if decoder.Decode(&raw) != nil || decodeSourceEnrollmentRequest(raw, &input, sourceActivationInputSchema) != nil {
		return input, errSourceEnrollmentInput
	}
	return input, nil
}

func runSourceActivationParticipant(ctx context.Context) error {
	if !sourceActivationTrustedParent() {
		return errSourceComposeEnrollment
	}
	decoder := json.NewDecoder(io.LimitReader(os.Stdin, 64<<10))
	input, err := sourceActivationReadInput(decoder)
	if err != nil || input.RequestFile == "" || !validSourceTargetImageID(input.ImageID) {
		return errSourceComposeEnrollment
	}
	if input.Action != "evidence" && input.Action != "observe" && input.Action != "open" && input.Action != "drain" {
		return errSourceComposeEnrollment
	}
	body, err := readSourceEnrollmentRequest(input.RequestFile)
	if err != nil {
		return errSourceComposeEnrollment
	}
	defer clear(body)
	var request sourceComposeEnrollmentRequest
	if decodeSourceEnrollmentRequest(body, &request, sourceComposeEnrollSchema) != nil {
		return errSourceComposeEnrollment
	}
	requestDigest := sha256.Sum256(body)
	if (input.Action != "evidence" || input.RequestSHA256 != "") && input.RequestSHA256 != hex.EncodeToString(requestDigest[:]) {
		return errSourceComposeEnrollment
	}
	config := request.Config.enrollmentConfig()
	if request.ConfigPath == "" || request.ConfigPath != request.Fence.ControlConfigPath || request.Config.DeploymentID != request.Membership.DeploymentID || request.Membership.InstanceID != "compose-center" || request.Membership.ProjectID != "default" || request.Membership.InstanceKind != "api" || request.Membership.Capability != "records.runtime" || !sourceComposeCredentialsValid(config) || config.Roles.CenterRuntime != "houfeng_runtime" || config.Roles.PlatformAdmin != "houfeng_platform_admin" || config.Roles.DeletionWorker != "houfeng_record_deletion_worker" || config.Roles.Migrator != "houfeng_migrator" || config.AuthorityRole != "houfeng_records_authority" {
		return errSourceComposeEnrollment
	}
	appID := request.Application.domain()
	if appID.DatabaseName != "houfeng" || appID.Epoch != 1 || appID.SystemIdentifier == config.Witness.SystemIdentifier {
		return errSourceComposeEnrollment
	}
	if _, err := sourceretirement.NewAuthority(&pgxpool.Pool{}, appID); err != nil {
		return errSourceComposeEnrollment
	}
	fence := deploy.ComposeOfflineFenceRequest{RecoveryID: request.Fence.RecoveryID, Project: request.Fence.Project, WorkingDirectory: request.Fence.WorkingDirectory, DatabaseContainerID: request.Fence.DatabaseContainerID, ControlConfigPath: request.Fence.ControlConfigPath}
	cfg, err := deploy.LoadSourceMaintenanceConfig(request.ConfigPath)
	if err != nil || cfg.Witness != config.Witness {
		return errSourceComposeEnrollment
	}
	evidence, err := deploy.ReadSourceActivationEvidence(ctx, fence, appID, config.DeploymentID, input.ImageID)
	if err != nil {
		return errSourceComposeEnrollment
	}
	evidence.RequestSHA256 = hex.EncodeToString(requestDigest[:])
	output := json.NewEncoder(os.Stdout)
	if input.Action == "evidence" {
		if input.Address != "" || input.IntentSHA256 != "" || input.ManifestSHA256 != "" || output.Encode(deploy.SourceActivationOutput{Evidence: &evidence}) != nil {
			return errSourceComposeEnrollment
		}
		return nil
	}
	appURL, ok := os.LookupEnv(sourceAppBootstrapDatabaseURLEnv)
	if !ok || strings.TrimSpace(appURL) == "" {
		return errSourceComposeEnrollment
	}
	appConfig, err := platformmigrate.ParseSourceAuthorityPostgresConfig(strings.TrimSpace(appURL))
	if err != nil {
		return errSourceComposeEnrollment
	}
	appConfig, err = sourceComposeAppConfig(appConfig, input.Address)
	if err != nil {
		return errSourceComposeEnrollment
	}
	appConfig.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted, AccessMode: pgx.ReadOnly})
		if err != nil {
			return errSourceComposeEnrollment
		}
		defer tx.Rollback(context.Background())
		if checkSourceComposeIdentity(ctx, tx, appID) != nil || tx.Commit(ctx) != nil {
			return errSourceComposeEnrollment
		}
		return nil
	}
	app, err := pgxpool.NewWithConfig(ctx, appConfig)
	if err != nil {
		return errSourceComposeEnrollment
	}
	defer app.Close()
	if input.Action == "drain" {
		if !validSourceTargetImageID("sha256:"+input.IntentSHA256) || !validSourceTargetImageID("sha256:"+input.ManifestSHA256) {
			return errSourceComposeEnrollment
		}
		err = deploy.WithMaintenanceGuard(ctx, cfg.GuardDirectory, cfg.GuardIdentity, true, func() error {
			if _, err := deploy.ObserveSourceActivation(ctx, input, evidence, app); err != nil {
				return errSourceComposeEnrollment
			}
			conn, err := app.Acquire(ctx)
			if err != nil {
				return errSourceComposeEnrollment
			}
			defer conn.Release()
			return sourceComposeDrain(ctx, conn)
		})
		if err != nil || output.Encode(deploy.SourceActivationOutput{}) != nil {
			return errSourceComposeEnrollment
		}
		return nil
	}
	if input.Action == "observe" {
		observation, err := deploy.ObserveSourceActivation(ctx, input, evidence, app)
		if err != nil || output.Encode(deploy.SourceActivationOutput{Observation: &observation}) != nil {
			return errSourceComposeEnrollment
		}
		return nil
	}
	ownerConfig := appConfig.Copy()
	ownerConfig.ConnConfig.User, ownerConfig.ConnConfig.Password = config.Roles.Migrator, config.Passwords.Migrator
	ownerConfig.AfterConnect = nil
	owner, err := pgxpool.NewWithConfig(ctx, ownerConfig)
	if err != nil {
		return errSourceComposeEnrollment
	}
	defer owner.Close()
	witnessURL, ok := os.LookupEnv(sourceWitnessBootstrapDatabaseURLEnv)
	if !ok || strings.TrimSpace(witnessURL) == "" {
		return errSourceComposeEnrollment
	}
	witnessConfig, err := platformmigrate.ParseSourceAuthorityPostgresConfig(strings.TrimSpace(witnessURL))
	if err != nil {
		return errSourceComposeEnrollment
	}
	witness, err := pgxpool.NewWithConfig(ctx, witnessConfig)
	if err != nil {
		return errSourceComposeEnrollment
	}
	defer witness.Close()
	readerConfig, err := platformmigrate.ParseSourceAuthorityPostgresConfig(cfg.ReaderDatabaseURL)
	if err != nil {
		return errSourceComposeEnrollment
	}
	reader, err := pgxpool.NewWithConfig(ctx, readerConfig)
	if err != nil {
		return errSourceComposeEnrollment
	}
	defer reader.Close()
	checkClients := func(ctx context.Context) error {
		appConn, err := app.Acquire(ctx)
		if err != nil {
			return errSourceComposeEnrollment
		}
		defer appConn.Release()
		ownerConn, err := owner.Acquire(ctx)
		if err != nil {
			return errSourceComposeEnrollment
		}
		defer ownerConn.Release()
		return sourceLaunchClientsExcluded(ctx, appConn, ownerConn.Conn().PgConn().PID())
	}
	verify := func(ctx context.Context) ([32]byte, error) {
		if checkClients(ctx) != nil {
			return [32]byte{}, errSourceComposeEnrollment
		}
		digest, err := sourceenrollment.VerifyCompletedComposeForDualAdmission(ctx, app, witness, reader, config, appID)
		if err != nil || checkClients(ctx) != nil {
			return [32]byte{}, errSourceComposeEnrollment
		}
		return digest, nil
	}
	ready := func() error {
		if output.Encode(deploy.SourceActivationOutput{Ready: true}) != nil {
			return errSourceComposeEnrollment
		}
		ack, err := sourceActivationReadInput(decoder)
		if err != nil || ack != input {
			return errSourceComposeEnrollment
		}
		return nil
	}
	observation, err := deploy.OpenSourceActivation(ctx, input, evidence, app, owner, verify, ready)
	if err != nil || output.Encode(deploy.SourceActivationOutput{Observation: &observation}) != nil {
		return errSourceComposeEnrollment
	}
	return nil
}
