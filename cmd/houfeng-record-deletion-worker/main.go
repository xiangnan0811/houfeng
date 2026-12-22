package main

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/activity"
	"houfeng/internal/center/attachments"
	"houfeng/internal/center/backupfence"
	"houfeng/internal/center/deletionworker"
	"houfeng/internal/center/evidence"
	"houfeng/internal/center/portability"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/recordcollaboration"
	"houfeng/internal/center/recorddeletion"
	"houfeng/internal/center/recordplatform"
	"houfeng/internal/center/recordsearch"
	"houfeng/internal/center/store"
	storemigrate "houfeng/internal/center/store/migrate"
)

const (
	workerRole         = "houfeng_record_deletion_worker"
	workerPasswordFile = "/run/secrets/houfeng_record_deletion_worker_password"
	launchFile         = "/run/houfeng/records-authority/birth-launch.json"
	deploymentFile     = "/run/houfeng/records-authority/deployment-id"
	blobRoot           = "/var/lib/houfeng/attachments"
)

var errUnavailable = errors.New("record deletion worker unavailable")
var errS3BucketUnavailable = errors.New("record deletion worker unavailable")
var errInitialMembershipExpired = errors.New("initial processor membership expired")

func main() {
	if len(os.Args) != 1 {
		slog.Error("record deletion worker stopped", "class", "unavailable")
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		// Errors can contain connection details; do not log them.
		slog.Error("record deletion worker stopped", "class", "unavailable")
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	return runWorker(ctx, workerDatabase{role: workerRole, host: "db:5432", name: "houfeng"})
}

type workerDatabase struct {
	role string
	host string
	name string
}

func runWorker(ctx context.Context, database workerDatabase) error {
	backend := os.Getenv("HOUFENG_ATTACHMENT_BLOB_BACKEND")
	if os.Getenv("HOUFENG_RECORD_DELETION_WORKER_WIRED") != "true" || (backend != "local" && backend != "s3") || os.Getenv(backupfence.RequiredEnv) != "true" {
		return errUnavailable
	}
	if backend == "local" && requireEmptyLocalSecretMount(s3SecretsDir) != nil {
		return errUnavailable
	}
	managed := os.Getenv(attachments.ManagedLocalBootEnv) == "true"
	if managed {
		if backend != "local" {
			return errUnavailable
		}
		deployment, err := os.ReadFile(deploymentFile)
		if err != nil || len(deployment) == 0 || deployment[len(deployment)-1] != '\n' || recordplatform.ValidateDeploymentID(recordplatform.DeploymentID(string(deployment[:len(deployment)-1]))) != nil {
			return errUnavailable
		}
		if err := attachments.WaitManagedLocalBootStartup(ctx, string(deployment[:len(deployment)-1])); err != nil {
			return err
		}
	}
	attemptCtx := ctx
	var cancelLease context.CancelFunc
	for {
		fence, releaseStartup, err := backupfence.Join(attemptCtx, backupfence.RuntimeDir, "deletion-worker")
		if err != nil {
			return err
		}
		service, closeService, err := bootstrap(attemptCtx, database)
		releaseStartup()
		if err != nil {
			_ = fence.Close()
			if !managed || !errors.Is(err, errInitialMembershipExpired) {
				return err
			}
			if cancelLease == nil {
				attemptCtx, cancelLease = context.WithTimeout(ctx, 30*time.Second)
				defer cancelLease()
			}
			if err := waitForInitialMembership(attemptCtx); err != nil {
				return err
			}
			continue
		}
		defer fence.Close()
		defer closeService()
		return fence.Run(ctx, service.run)
	}
}

type workerService struct {
	pool       *pgxpool.Pool
	database   workerDatabase
	gate       *store.DeploymentMembershipAdmissionGate
	binding    deletionworker.Binding
	markdown   *recorddeletion.MarkdownClientAdapter
	comparison *workerComparison
	worker     *recorddeletion.V2DeletionWorker
}

func prepareWorker(ctx context.Context, database workerDatabase) (*workerService, error) {
	launch, digest, err := recordbirth.ReadPublishedLaunchBinding(launchFile, "center")
	if err != nil || launch.SourceGeneration != 0 || launch.BirthInstalled {
		return nil, errUnavailable
	}
	centerDigest, err := recordbirth.DigestExecutable("/usr/local/bin/houfeng-center")
	if err != nil || centerDigest != launch.BinaryDigest {
		return nil, errUnavailable
	}
	deployment, err := os.ReadFile(deploymentFile)
	if err != nil || string(deployment) != launch.DeploymentID+"\n" || recordplatform.ValidateDeploymentID(recordplatform.DeploymentID(launch.DeploymentID)) != nil {
		return nil, errUnavailable
	}
	if os.Getenv(attachments.ManagedLocalBootEnv) == "true" {
		if _, err := attachments.ReadManagedLocalBootRuntime(launch.DeploymentID); err != nil {
			return nil, err
		}
	}
	file, err := os.Open(workerPasswordFile)
	if err != nil {
		return nil, errUnavailable
	}
	password, readErr := io.ReadAll(io.LimitReader(file, 65537))
	closeErr := file.Close()
	password = []byte(strings.TrimRight(string(password), "\n"))
	if readErr != nil || closeErr != nil || len(password) == 0 || len(password) > 65536 || strings.ContainsRune(string(password), '\x00') {
		return nil, errUnavailable
	}
	dsn := (&url.URL{Scheme: "postgres", User: url.UserPassword(database.role, string(password)), Host: database.host, Path: "/" + database.name, RawQuery: "sslmode=disable"}).String()
	dsn, err = recordbirth.WithRuntimeLaunch(dsn, digest)
	if err != nil {
		return nil, errUnavailable
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, errUnavailable
	}
	ok := false
	defer func() {
		if !ok {
			pool.Close()
		}
	}()
	if err = storemigrate.AdmitOrdinaryComposeC90DeletionWorker(ctx, pool); err != nil {
		return nil, err
	}
	gate, err := store.NewDeploymentMembershipAdmissionGate(store.DeploymentMembershipIdentity{
		InstanceID: "compose-processor", DeploymentID: recordplatform.DeploymentID(launch.DeploymentID),
		ProjectID: recordplatform.ProjectIDDefault, InstanceKind: "worker", Capability: "records.runtime",
	})
	if err != nil {
		return nil, err
	}
	service := &workerService{pool: pool, database: database, gate: gate, binding: deletionworker.Binding{DeploymentID: launch.DeploymentID, LaunchSHA256: digest}}
	ok = true
	return service, nil
}

func bootstrap(ctx context.Context, database workerDatabase) (*workerService, func(), error) {
	service, err := prepareWorker(ctx, database)
	if err != nil {
		return nil, nil, err
	}
	pool, gate := service.pool, service.gate
	ok := false
	defer func() {
		if !ok {
			pool.Close()
		}
	}()
	if err = service.checkAdmissionWithLaunchProof(ctx, true); err != nil {
		return nil, nil, err
	}
	workerRepo := store.NewPostgresRecordDeletionRepository(pool, gate)
	attachmentRepo := store.NewPostgresAttachmentRepository(pool)
	if err = attachmentRepo.ConfigureDeletionWorkerAdmission(gate); err != nil {
		return nil, nil, err
	}
	closeBackend := func() {}
	defer func() {
		if !ok {
			closeBackend()
		}
	}()
	switch os.Getenv("HOUFENG_ATTACHMENT_BLOB_BACKEND") {
	case "local":
		localRepository := store.NewPostgresLocalBlobRepository(pool, nil, nil)
		if err = localRepository.ConfigureDeletionWorkerAdmission(gate); err != nil {
			return nil, nil, err
		}
		blob, err := attachments.NewComposeLocalBlobStore(ctx, blobRoot, localRepository, service.binding.DeploymentID)
		if err != nil {
			return nil, nil, err
		}
		closeBackend = func() { _ = blob.Close() }
		cleanup, err := attachments.NewLocalCleanupCoordinator(blob, localRepository)
		if err != nil {
			return nil, nil, err
		}
		cleanup, err = cleanup.WithWorkerEffectAdmission(localRepository.AdmitLocalCleanupEffect)
		if err != nil {
			return nil, nil, err
		}
		if err = workerRepo.ConfigurePortabilityDeletionLocalCleanup(cleanup); err != nil {
			return nil, nil, err
		}
		if err = attachmentRepo.ConfigureAttachmentDeletionLocalCleanup(cleanup); err != nil {
			return nil, nil, err
		}
	case "s3":
		blob, err := newWorkerS3BlobStore(s3SecretsDir)
		if err != nil {
			return nil, nil, err
		}
		checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err = blob.VerifyBucketContract(checkCtx)
		cancel()
		if err != nil {
			return nil, nil, errS3BucketUnavailable
		}
		if err = store.ConfigureS3DeletionV2(attachmentRepo, workerRepo, blob); err != nil {
			return nil, nil, err
		}
	default:
		return nil, nil, errUnavailable
	}
	workerEvidence := store.NewPostgresEvidenceRepository(pool, gate, nil)
	markdown, err := recorddeletion.NewMarkdownClientAdapter(workerRepo)
	if err != nil {
		return nil, nil, err
	}
	comparison, err := recorddeletion.NewComparisonAdapter(workerEvidence)
	if err != nil {
		return nil, nil, err
	}
	service.markdown = markdown
	service.comparison = &workerComparison{adapter: comparison, binding: service.binding}
	var adapters []recorddeletion.Adapter
	add := func(adapter recorddeletion.Adapter, err error) error {
		if err == nil {
			adapters = append(adapters, adapter)
		}
		return err
	}
	if err = add(recorddeletion.NewCoreAdapter(workerRepo)); err != nil {
		return nil, nil, err
	}
	if err = add(attachments.NewDeletionAdapter(attachmentRepo)); err != nil {
		return nil, nil, err
	}
	if err = add(evidence.NewDeletionAdapter(workerEvidence)); err != nil {
		return nil, nil, err
	}
	adapters = append(adapters, markdown)
	if err = add(recordsearch.NewDeletionAdapter(workerRepo)); err != nil {
		return nil, nil, err
	}
	if err = add(activity.NewDeletionAdapter(workerRepo)); err != nil {
		return nil, nil, err
	}
	adapters = append(adapters, service.comparison)
	if err = add(recordcollaboration.NewDeletionAdapter(workerRepo)); err != nil {
		return nil, nil, err
	}
	if err = add(portability.NewDeletionAdapter(workerRepo)); err != nil {
		return nil, nil, err
	}
	registry, err := recorddeletion.NewRegistry(adapters)
	if err != nil {
		return nil, nil, err
	}
	service.worker = recorddeletion.NewV2DeletionWorker(workerRepo, recorddeletion.NewRegistryPurger(registry), recorddeletion.DeletionWorkerOptions{OwnerID: "compose_deletion_worker", OwnerLeaseDuration: 5 * time.Minute})
	ok = true
	return service, func() { closeBackend(); pool.Close() }, nil
}

// The caller has released the startup lease and participant before waiting.
func waitForInitialMembership(ctx context.Context) error {
	timer := time.NewTimer(500 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func initialMembershipState(ctx context.Context, tx pgx.Tx, deployment string) (bool, error) {
	var valid, expired bool
	err := tx.QueryRow(ctx, `
		select m.deployment_id = $1 and m.project_id = 'default'
		   and m.instance_kind = 'worker' and m.capability = 'records.runtime'
		   and m.deployment_epoch > 0 and m.fence_contract_version > 0
		   and not m.load_balancer_admitted and m.queue_admitted and c.deployment_id = $1
		   and c.active_profile in ('postgres_sync', 's3_worm')
		   and c.minimum_fence_contract_version > 0
		   and m.fence_contract_version >= c.minimum_fence_contract_version,
		   m.heartbeat_expires_at <= clock_timestamp()
		from public.deployment_membership m
		join public.deployment_contract_state c on c.project_id = m.project_id
		where m.instance_id = 'compose-processor'`, deployment).Scan(&valid, &expired)
	if err != nil || !valid {
		return false, errUnavailable
	}
	return expired, nil
}

func proveWorkerLaunchRegistration(ctx context.Context, tx pgx.Tx, expectedDigest string) error {
	// Rejection aborts this transaction, so the temporary setting cannot escape
	// into the connection pool. The caller always rolls the transaction back.
	wrong := []byte(expectedDigest)
	if wrong[0] == '0' {
		wrong[0] = '1'
	} else {
		wrong[0] = '0'
	}
	if _, err := tx.Exec(ctx, `select set_config('houfeng.birth_launch_digest',$1,true)`, string(wrong)); err != nil {
		return errUnavailable
	}
	_, err := tx.Exec(ctx, `select public.source_application_admit()`)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" || pgErr.Message != "runtime launch admission is stale" {
		return errUnavailable
	}
	return tx.Rollback(ctx)
}

// checkAdmission observes the existing processor membership without renewing it.
// The restricted source admission function also checks the protected launch
// digest registered for the actual worker login in the same transaction.
func (s *workerService) checkAdmission(ctx context.Context) error {
	return s.checkAdmissionWithLaunchProof(ctx, false)
}

func (s *workerService) checkAdmissionWithLaunchProof(ctx context.Context, proveRegistration bool) error {
	launch, digest, err := recordbirth.ReadPublishedLaunchBinding(launchFile, "center")
	if err != nil || launch.SourceGeneration != 0 || launch.BirthInstalled || launch.DeploymentID != s.binding.DeploymentID || digest != s.binding.LaunchSHA256 {
		return errUnavailable
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var session, current, database, role, sessionDigest string
	var sourceEnrolled bool
	expectedDigest := hex.EncodeToString(s.binding.LaunchSHA256[:])
	if err = tx.QueryRow(ctx, `select session_user,current_user,current_database(),current_setting('role'),current_setting('houfeng.birth_launch_digest',true),exists(select 1 from public.source_authority_admission)`).Scan(&session, &current, &database, &role, &sessionDigest, &sourceEnrolled); err != nil || session != s.database.role || current != s.database.role || database != s.database.name || role != "none" || sessionDigest != expectedDigest || sourceEnrolled {
		return errUnavailable
	}
	if err = s.admitWorkerMembership(ctx, tx, proveRegistration, expectedDigest); err != nil {
		return err
	}
	if proveRegistration {
		return nil // The registration proof rolled the transaction back.
	}
	return tx.Commit(ctx)
}

func (s *workerService) admitWorkerMembership(ctx context.Context, tx pgx.Tx, proveRegistration bool, expectedDigest string) error {
	if err := s.gate.Admit(ctx, tx); err != nil {
		if proveRegistration && os.Getenv(attachments.ManagedLocalBootEnv) == "true" {
			expired, observationErr := initialMembershipState(ctx, tx, s.binding.DeploymentID)
			if observationErr == nil && expired && proveWorkerLaunchRegistration(ctx, tx, expectedDigest) == nil {
				return errInitialMembershipExpired
			}
		}
		return err
	}
	if proveRegistration {
		return proveWorkerLaunchRegistration(ctx, tx, expectedDigest)
	}
	return nil
}

func (s *workerService) probe(adapter recorddeletion.Adapter) deletionworker.Probe {
	return func(ctx context.Context) (recorddeletion.AdapterHealthSnapshot, error) {
		if err := s.checkAdmission(ctx); err != nil {
			return recorddeletion.AdapterHealthSnapshot{}, err
		}
		return adapter.HealthSnapshot(ctx)
	}
}

// Wait before the first claim so a starting Center cannot strand a work lease.
// PurgeOnline continues to check every adapter's health for each pass.
func (s *workerService) waitForComparison(ctx context.Context) error {
	for {
		health, err := deletionworker.ReadComparison(ctx, s.binding)
		if err == nil && health.Validate() == nil && health.Healthy() {
			return nil
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// The fence owns both goroutines: on freeze or shutdown it cancels and joins
// them before releasing the shared effect lease and closing local resources.
func (s *workerService) run(ctx context.Context) error {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 2)
	go func() {
		if err := s.waitForComparison(runCtx); err != nil {
			done <- err
			return
		}
		done <- s.worker.Run(runCtx)
	}()
	go func() {
		done <- deletionworker.ServeWorker(runCtx, s.binding, s.probe(s.markdown), s.probe(s.comparison))
	}()
	first := <-done
	cancel()
	second := <-done
	if first != nil && !errors.Is(first, context.Canceled) {
		return first
	}
	if second != nil && !errors.Is(second, context.Canceled) {
		return second
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return errUnavailable
}

type workerComparison struct {
	adapter *recorddeletion.ComparisonAdapter
	binding deletionworker.Binding
}

func (a *workerComparison) Descriptor() recorddeletion.AdapterDescriptor {
	return a.adapter.Descriptor()
}
func (a *workerComparison) HealthSnapshot(ctx context.Context) (recorddeletion.AdapterHealthSnapshot, error) {
	return deletionworker.ReadComparison(ctx, a.binding)
}
func (a *workerComparison) PurgeDeletion(ctx context.Context, target recorddeletion.PurgeTarget) (recorddeletion.AdapterPurgeReceipt, error) {
	return a.adapter.PurgeDeletion(ctx, target)
}
func (a *workerComparison) VerifyDeletion(ctx context.Context, target recorddeletion.PurgeTarget, receipt recorddeletion.AdapterPurgeReceipt) error {
	return a.adapter.VerifyDeletion(ctx, target, receipt)
}
