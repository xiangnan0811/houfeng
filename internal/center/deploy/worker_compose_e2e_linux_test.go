//go:build linux

package deploy

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"houfeng/internal/center/activity"
	"houfeng/internal/center/attachments"
	"houfeng/internal/center/backupfence"
	"houfeng/internal/center/deletionworker"
	"houfeng/internal/center/evidence"
	"houfeng/internal/center/portability"
	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/recordcollaboration"
	"houfeng/internal/center/recorddeletion"
	"houfeng/internal/center/recordplatform"
	"houfeng/internal/center/recordreadiness"
	"houfeng/internal/center/recordsearch"
	"houfeng/internal/center/store"
	storemigrate "houfeng/internal/center/store/migrate"
)

type workerE2EState struct {
	Record, Actor, Reservation, Token, Operation string
}

// TestWorkerComposeIssuerHelper runs in the fixture Center container using its
// direct runtime login. It never constructs or drives a deletion worker.
func TestWorkerComposeIssuerHelper(t *testing.T) {
	phase := os.Getenv("HOUFENG_WORKER_E2E_HELPER")
	if phase == "" {
		t.Skip("isolated Compose issuer helper")
	}
	if phase != "issue" && phase != "replay" && phase != "guarded-replay" && phase != "guarded-replay-offline" && phase != "live" && phase != "offline" {
		t.Fatal("invalid issuer phase")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	binding, digest, err := recordbirth.ReadPublishedLaunchBinding("/run/houfeng/records-authority/birth-launch.json", "center")
	if err != nil || binding.BirthInstalled || binding.SourceGeneration != 0 {
		t.Fatal("invalid witnessless Center launch")
	}
	password, err := os.ReadFile("/run/secrets/houfeng_runtime_password")
	if err != nil {
		t.Fatal(err)
	}
	endpoint := &url.URL{Scheme: "postgres", User: url.UserPassword("houfeng_runtime", strings.TrimSpace(string(password))), Host: "db:5432", Path: "houfeng", RawQuery: "sslmode=disable"}
	dsn, err := recordbirth.WithRuntimeLaunch(endpoint.String(), digest)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := storemigrate.AdmitOrdinaryComposeC88Runtime(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err := recordbirth.VerifyRuntimeLaunch(ctx, pool, nil, binding); err != nil {
		t.Fatal(err)
	}
	if phase == "live" || phase == "offline" {
		channelBinding := deletionworker.Binding{DeploymentID: binding.DeploymentID, LaunchSHA256: digest}
		for _, name := range []recorddeletion.AdapterName{recorddeletion.AdapterNameRecordMarkdownClient, recorddeletion.AdapterNameRecordComparison} {
			for {
				health, err := deletionworker.ReadWorker(ctx, channelBinding, name)
				if phase == "offline" {
					if !errors.Is(err, recorddeletion.ErrDeletionSafetyUnavailable) {
						t.Fatalf("stopped worker returned status for %s", name)
					}
					break
				}
				if err == nil && health.Validate() == nil && health.Healthy() {
					break
				}
				select {
				case <-ctx.Done():
					t.Fatalf("worker status for %s did not become healthy", name)
				case <-time.After(200 * time.Millisecond):
				}
			}
		}
		if phase == "live" {
			wrongBinding := channelBinding
			wrongBinding.LaunchSHA256[0] ^= 1
			for _, name := range []recorddeletion.AdapterName{recorddeletion.AdapterNameRecordMarkdownClient, recorddeletion.AdapterNameRecordComparison} {
				if _, err := deletionworker.ReadWorker(ctx, wrongBinding, name); !errors.Is(err, recorddeletion.ErrDeletionSafetyUnavailable) {
					t.Fatalf("worker status accepted wrong launch for %s", name)
				}
			}
		}
		return
	}
	var pgErr *pgconn.PgError
	workerEndpoint := &url.URL{Scheme: "postgres", User: url.UserPassword("houfeng_record_deletion_worker", os.Getenv("HOUFENG_WORKER_E2E_PASSWORD")), Host: "db:5432", Path: "houfeng", RawQuery: "sslmode=disable"}
	workerDSN, err := recordbirth.WithRuntimeLaunch(workerEndpoint.String(), digest)
	if err != nil {
		t.Fatal(err)
	}
	workerPool, err := pgxpool.New(ctx, workerDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer workerPool.Close()
	if err := storemigrate.AdmitOrdinaryComposeC88DeletionWorker(ctx, workerPool); err != nil {
		t.Fatal(err)
	}
	_, err = workerPool.Exec(ctx, `select * from public.evidence_snapshots limit 1`)
	if !errorsAsPG(err, &pgErr) || pgErr.Code != "42501" {
		t.Fatal("worker login unexpectedly admitted to evidence payloads")
	}
	// A direct runtime login must not be able to issue a worker purge command.
	_, err = pool.Exec(ctx, `select * from public.record_comparison_purge_v1($1::bytea)`, []byte(`{}`))
	if !errorsAsPG(err, &pgErr) || pgErr.Code != "42501" {
		t.Fatal("runtime login unexpectedly admitted to Comparison purge")
	}
	gate, err := store.NewDeploymentMembershipAdmissionGate(store.DeploymentMembershipIdentity{InstanceID: "compose-center", DeploymentID: recordplatform.DeploymentID(binding.DeploymentID), ProjectID: recordplatform.ProjectIDDefault, InstanceKind: "api", Capability: "records.runtime"})
	if err != nil {
		t.Fatal(err)
	}
	birth, err := recordbirth.NewCoordinator(store.NewPostgresRecordBirthRepository(pool, gate, nil), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	issuer, err := store.NewPostgresRecordDeletionIssuer(store.NewPostgresRecordDeletionRepository(pool, gate), recordplatform.DeploymentID(binding.DeploymentID), birth, recorddeletion.UnavailableDeletionBackupInventorySource{}, recorddeletion.ServiceOptions{OwnerID: "compose_e2e_issuer", OwnerLeaseDuration: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	state := workerE2EState{Record: os.Getenv("HOUFENG_WORKER_E2E_RECORD"), Actor: os.Getenv("HOUFENG_WORKER_E2E_ACTOR")}
	const statePath = "/tmp/houfeng-worker-e2e-state.json"
	if phase == "replay" || phase == "guarded-replay" || phase == "guarded-replay-offline" {
		raw, err := os.ReadFile(statePath)
		if err != nil || json.Unmarshal(raw, &state) != nil {
			t.Fatal("issuer state unavailable")
		}
	}
	actor, err := recordauth.NormalizeActorScope(recordauth.ActorScope{UserID: state.Actor, Role: recordauth.RoleProjectAdmin, ProjectID: recordauth.ProjectIDDefault})
	if err != nil {
		t.Fatal(err)
	}
	if phase == "guarded-replay" || phase == "guarded-replay-offline" {
		issuer = workerGuardedIssuerWithFailedQualification(t, ctx, pool, gate, birth, binding, digest, phase == "guarded-replay-offline")
		other := os.Getenv("HOUFENG_WORKER_E2E_OTHER_RECORD")
		if other == "" || other == state.Record {
			t.Fatal("guarded preview requires a separate live record")
		}
		if _, err := issuer.Preview(ctx, recorddeletion.PreviewRequest{Actor: actor, RecordID: other}); !errors.Is(err, recorddeletion.ErrDeletionSafetyUnavailable) {
			t.Fatalf("guarded preview did not refuse unavailable ordinary qualification: %v", err)
		}
	}
	if phase == "issue" {
		preview, err := issuer.Preview(ctx, recorddeletion.PreviewRequest{Actor: actor, RecordID: state.Record})
		if err != nil {
			t.Fatal(err)
		}
		if preview.Summary.Validate() != nil || preview.Summary.BackupInventory.Availability != recorddeletion.BackupInventoryUnavailable {
			t.Fatal("invalid online-only preview")
		}
		state.Reservation, state.Token = preview.ReservationID, preview.Token.Transport()
	}
	token, err := recordplatform.ParseDeletionRequestTokenTransportV1(state.Token)
	if err != nil {
		t.Fatal(err)
	}
	op, err := issuer.Execute(ctx, recorddeletion.ExecuteRequest{Actor: actor, RecordID: state.Record, ReservationID: state.Reservation, Token: token, ReasonCode: recorddeletion.DeletionReasonUserConfirmed})
	if err != nil {
		t.Fatal(err)
	}
	if phase == "issue" {
		if op.State != recorddeletion.DeletionStateOnlinePurging {
			t.Fatalf("initial state %s", op.State)
		}
		state.Operation = op.OperationID
		raw, err := json.Marshal(state)
		if err != nil || os.WriteFile(statePath, raw, 0600) != nil {
			t.Fatal("cannot persist issuer state")
		}
	} else if expected := os.Getenv("HOUFENG_WORKER_E2E_RECEIPT"); expected != "" && hex.EncodeToString(op.ReceiptDigest[:]) != expected {
		t.Fatal("terminal execute replay returned a different receipt")
	} else if op.State != recorddeletion.DeletionStateOnlinePurged || op.OperationID != state.Operation || op.ReceiptDigest == [32]byte{} {
		t.Fatal("terminal execute replay changed")
	}
}

// This mirrors Center's readiness adapter and reads the actual worker socket;
// Comparison also requires the actual strict database-backed health check.
type workerLiveReadiness struct {
	descriptor recorddeletion.AdapterDescriptor
	binding    deletionworker.Binding
	strict     deletionworker.Probe
}

func workerLiveReadinessAdapter(binding deletionworker.Binding, name recorddeletion.AdapterName, strict deletionworker.Probe) (recorddeletion.Adapter, error) {
	var surfaces []recorddeletion.SurfaceName
	switch name {
	case recorddeletion.AdapterNameRecordMarkdownClient:
		surfaces = recorddeletion.RecordMarkdownClientSurfaceNames()
	case recorddeletion.AdapterNameRecordComparison:
		surfaces = recorddeletion.RecordComparisonSurfaceNames()
	default:
		return nil, fmt.Errorf("unknown worker readiness adapter %q", name)
	}
	descriptor, err := recorddeletion.NewAdapterDescriptor(name, surfaces)
	if err != nil {
		return nil, err
	}
	return workerLiveReadiness{descriptor: descriptor, binding: binding, strict: strict}, nil
}

func (adapter workerLiveReadiness) Descriptor() recorddeletion.AdapterDescriptor {
	return adapter.descriptor
}

func (adapter workerLiveReadiness) HealthSnapshot(ctx context.Context) (recorddeletion.AdapterHealthSnapshot, error) {
	if adapter.strict != nil {
		health, err := adapter.strict(ctx)
		if err != nil || health.Validate() != nil || !health.Healthy() {
			return health, err
		}
	}
	return deletionworker.ReadWorker(ctx, adapter.binding, adapter.descriptor.Name())
}

// The helper is a separate executable inside the real Center container. Its
// running digest cannot satisfy the published Center launch, even though the
// admitted namespace and live authority are observed using the runtime login.
func workerGuardedIssuerWithFailedQualification(t *testing.T, ctx context.Context, pool *pgxpool.Pool, gate *store.DeploymentMembershipAdmissionGate, birth *recordbirth.Coordinator, binding recordbirth.LaunchBinding, digest [32]byte, offline bool) *store.PostgresRecordDeletionIssuer {
	t.Helper()
	deployment := recordplatform.DeploymentID(binding.DeploymentID)
	witness, err := store.NewWitnessedRecordSubjectTombstoneReader(deployment, recordauth.ProjectIDDefault, nil, pool)
	if err != nil {
		t.Fatal(err)
	}
	localRepository := store.NewPostgresLocalBlobRepository(pool, witness, birth)
	local, err := attachments.NewComposeLocalBlobStore(ctx, "/var/lib/houfeng/attachments", localRepository, binding.DeploymentID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := local.Close(); err != nil {
			t.Errorf("close fixture blob store: %v", err)
		}
	})
	if err := local.CheckIdentity(ctx); err != nil {
		t.Fatalf("fixture local identity unavailable: %v", err)
	}
	running, err := recordbirth.DigestExecutable("/proc/self/exe")
	if err != nil || running == binding.BinaryDigest {
		t.Fatal("fixture executable unexpectedly matches the admitted Center")
	}
	qualification := recordreadiness.NewOrdinaryQualification(deletionworker.Binding{DeploymentID: binding.DeploymentID, LaunchSHA256: digest}, local)
	if qualification == nil {
		t.Fatal("ordinary qualification was not constructed")
	}
	if _, err := qualification.Observe(ctx); err == nil {
		t.Fatal("ordinary qualification accepted the helper executable")
	}
	authority := func(ctx context.Context) ([32]byte, bool, bool) {
		return store.ObserveOrdinaryAuthority(ctx, pool, gate, witness, binding.DeploymentID, digest)
	}
	identity, membership, witnessed := authority(ctx)
	if identity == ([32]byte{}) || !membership || !witnessed {
		t.Fatal("fixture ordinary authority is unavailable")
	}
	repository := store.NewPostgresRecordDeletionRepository(pool, gate)
	attachmentRepository := store.NewPostgresAttachmentRepository(pool)
	cleanup, err := attachments.NewLocalCleanupCoordinator(local, localRepository)
	if err != nil {
		t.Fatal(err)
	}
	if err := attachmentRepository.ConfigureAttachmentDeletionLocalCleanup(cleanup); err != nil {
		t.Fatal(err)
	}
	if err := repository.ConfigurePortabilityDeletionLocalCleanup(cleanup); err != nil {
		t.Fatal(err)
	}
	core, err := recorddeletion.NewCoreAdapter(repository)
	if err != nil {
		t.Fatal(err)
	}
	attachment, err := attachments.NewDeletionAdapter(attachmentRepository)
	if err != nil {
		t.Fatal(err)
	}
	evidenceRepository := store.NewPostgresEvidenceRepository(pool, gate, nil)
	evidenceDeletion, err := evidence.NewDeletionAdapter(evidenceRepository)
	if err != nil {
		t.Fatal(err)
	}
	search, err := recordsearch.NewDeletionAdapter(repository)
	if err != nil {
		t.Fatal(err)
	}
	activityDeletion, err := activity.NewDeletionAdapter(repository)
	if err != nil {
		t.Fatal(err)
	}
	portabilityDeletion, err := portability.NewDeletionAdapter(repository)
	if err != nil {
		t.Fatal(err)
	}
	collaboration, err := recordcollaboration.NewDeletionAdapter(repository)
	if err != nil {
		t.Fatal(err)
	}
	channelBinding := deletionworker.Binding{DeploymentID: binding.DeploymentID, LaunchSHA256: digest}
	markdown, err := workerLiveReadinessAdapter(channelBinding, recorddeletion.AdapterNameRecordMarkdownClient, nil)
	if err != nil {
		t.Fatal(err)
	}
	comparison, err := workerLiveReadinessAdapter(channelBinding, recorddeletion.AdapterNameRecordComparison, evidenceRepository.RecordComparisonHealth)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := attachments.NewRecoveryAdapter(attachmentRepository); err != nil {
		t.Fatal(err)
	}
	activityRepository, err := store.NewActivityProjectionRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := activity.NewRecoveryAdapter(activityRepository); err != nil {
		t.Fatal(err)
	}
	rebuild, err := recordsearch.NewRebuildWorker(store.NewPostgresRecordSearchRebuildStore(pool, gate), recordsearch.RebuildWorkerOptions{
		OwnerID: "rso_worker_readiness", OwnerLeaseDuration: recordsearch.DefaultRebuildLeaseDuration,
		BatchSize: recordsearch.DefaultRebuildBatchSize, PollInterval: recordsearch.DefaultRebuildPollInterval,
	})
	if err != nil || rebuild == nil {
		t.Fatal("search rebuild assembly unavailable")
	}
	searchProbe := func(ctx context.Context) error {
		generation, err := store.NewPostgresRecordSearchStore(pool, gate).PublishedGeneration(ctx)
		if err != nil {
			return err
		}
		if generation == 0 {
			return errors.New("search projection unavailable")
		}
		return nil
	}
	activityProbe := func(ctx context.Context) error {
		_, err := activityRepository.LoadPublishedHead(ctx)
		return err
	}
	if err := searchProbe(ctx); err != nil {
		t.Fatalf("search projection unavailable: %v", err)
	}
	if err := activityProbe(ctx); err != nil {
		t.Fatalf("activity projection unavailable: %v", err)
	}
	registry, err := recordreadiness.NewRegistry(recordreadiness.RegistryInput{
		DeletionAdapters: []recorddeletion.Adapter{core, attachment, evidenceDeletion, markdown, search, activityDeletion, comparison, collaboration, portabilityDeletion},
		RecoveryAdapters: []recordreadiness.RecoveryAdapter{
			recordreadiness.NewPresentRecovery(recordreadiness.CapabilityRecoveryRecordAttachments, recordreadiness.CapabilityContractVersionV1),
			recordreadiness.NewPresentRecovery(recordreadiness.CapabilityRecoveryRecordSearch, recordreadiness.CapabilityContractVersionV1),
			recordreadiness.NewPresentRecovery(recordreadiness.CapabilityRecoveryRecordActivityProjection, recordreadiness.CapabilityContractVersionV1),
		},
		Membership: recordreadiness.MembershipAuthority(gate), Witness: recordreadiness.WitnessAuthority(witness),
	})
	if err != nil {
		t.Fatal(err)
	}
	evaluator := recordreadiness.NewOrdinaryEvaluator(registry, qualification, authority, searchProbe, activityProbe)
	matrix, err := evaluator.Evaluate(ctx)
	if err != nil || matrix.PermanentDelete() != recordreadiness.PermanentDeleteDisabled || len(matrix.Rows()) != 20 || len(matrix.Missing()) != 0 {
		t.Fatal("unqualified helper did not produce a complete disabled ordinary matrix")
	}
	for _, row := range matrix.Rows() {
		if row.Family() == "deletion" || row.Family() == "authority" {
			workerRow := row.Kind() == recordreadiness.CapabilityDeletionRecordMarkdownClient || row.Kind() == recordreadiness.CapabilityDeletionRecordComparison
			if offline && workerRow {
				if row.Healthy() || row.Reason() != recordreadiness.CapabilityReasonUnhealthy {
					t.Fatalf("stopped worker row %s unexpectedly healthy", row.Kind())
				}
			} else if !row.Healthy() || row.Reason() != recordreadiness.CapabilityReasonPresent {
				t.Fatalf("runtime capability %s is not healthy: %s", row.Kind(), row.Reason())
			}
		} else if row.Healthy() || row.Reason() != recordreadiness.CapabilityReasonUnhealthy {
			t.Fatalf("unqualified capability %s did not refuse: %s", row.Kind(), row.Reason())
		}
	}
	issuer, err := store.NewGuardedRecordDeletionIssuer(repository, deployment, birth, recorddeletion.UnavailableDeletionBackupInventorySource{}, recorddeletion.ServiceOptions{OwnerID: "compose_e2e_issuer", OwnerLeaseDuration: time.Second}, evaluator)
	if err != nil {
		t.Fatal(err)
	}
	return issuer
}

// A local wrapper keeps failed privilege assertions from exposing credentials.
func errorsAsPG(err error, target **pgconn.PgError) bool {
	if err == nil {
		return false
	}
	return errors.As(err, target)
}

func TestWorkerComposeE2E(t *testing.T) {
	if os.Getenv("HOUFENG_WORKER_COMPOSE_E2E") != "1" {
		t.Skip("requires the isolated ordinary Compose fixture")
	}
	logs := workerArchiveListen(t)
	t.Run("worker", func(t *testing.T) { workerComposeE2E(t, "worker", logs) })
	t.Run("archive-cut", func(t *testing.T) { workerComposeE2E(t, "archive-cut", logs) })
	t.Run("worker-kill", func(t *testing.T) { workerComposeE2E(t, "worker-kill", logs) })
}

func workerComposeE2E(t *testing.T, scenario string, logs *workerArchiveLogs) {
	archiveCut := scenario != "worker"
	if os.Getenv("HOUFENG_WORKER_COMPOSE_E2E") != "1" {
		t.Skip("requires the isolated ordinary Compose fixture")
	}
	image := os.Getenv("HOUFENG_ORDINARY_COMPOSE_RECOVERY_IMAGE")
	if os.Geteuid() != 0 || !regexp.MustCompile(`^sha256:[0-9a-f]{64}$`).MatchString(image) {
		t.Fatal("isolated root fixture and immutable image required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Minute)
	defer cancel()
	id := coldRandom(t, 8)
	f := &ordinaryColdFixture{ctx: ctx, work: "/srv/houfeng-worker-" + id, project: "hfworker" + id, operation: "worker" + id, password: coldRandom(t, 24), overlay: "compose.proxy-network.yaml"}
	t.Cleanup(func() { f.cleanup(t) })
	for _, dir := range []string{f.work, f.work + "/data/clamav", f.work + "/optional-secrets/comparison-keyring", f.work + "/optional-secrets/s3", "/root/fixture-evidence"} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if archiveCut {
		for _, dir := range []string{f.work + "/optional-secrets", f.work + "/optional-secrets/comparison-keyring", f.work + "/optional-secrets/s3"} {
			if err := os.Chown(dir, 10001, 10001); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dir, 0700); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.Chown(f.work, 0, 10001); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"compose.yaml", "compose.proxy-network.yaml", "compose.proxy-host.yaml"} {
		coldCopy(t, "/root/fixture-input/"+name, filepath.Join(f.work, name), 0644)
	}
	for _, name := range []string{"main.cvd", "daily.cvd", "bytecode.cvd"} {
		coldCopy(t, "/root/fixture-input/clamdb/"+name, f.work+"/data/clamav/"+name, 0644)
	}
	f.proxyNetwork = f.project + "-proxy"
	coldCommand(t, ctx, "/usr/bin/docker", "network", "create", "--label", "com.houfeng.fixture="+f.project, f.proxyNetwork)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	coldCommand(t, ctx, "/usr/bin/docker", "run", "--detach", "--name", f.project+"-proxy-client", "--label", "com.houfeng.fixture="+f.project, "--network", f.proxyNetwork, "--publish", fmt.Sprintf("127.0.0.1:%d:18080", port), "--mount", "type=bind,source=/usr/local/libexec/houfeng-fixture/deploy.test,destination=/fixture.test,readonly", "--env", "HOUFENG_ORDINARY_PROXY_HELPER=1", "--entrypoint", "/fixture.test", "postgres:16.12", "-test.run=^TestOrdinaryColdProxyHelper$", "-test.timeout=40m")
	upstream, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	f.proxy = httptest.NewUnstartedServer(httputil.NewSingleHostReverseProxy(upstream))
	f.proxy.StartTLS()
	defer f.proxy.Close()
	f.origin = f.proxy.URL
	roots := x509.NewCertPool()
	roots.AddCert(f.proxy.Certificate())
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	f.client = &http.Client{Jar: jar, Timeout: 30 * time.Second, Transport: &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}}
	env := fmt.Sprintf("COMPOSE_PROJECT_NAME=%s\nHOUFENG_IMAGE=%s\nHOUFENG_PUBLIC_BASE_URL=%s\nHOUFENG_INITIAL_USERNAME=coldfixture\nCOMPOSE_FILE=compose.yaml:%s\nHOUFENG_PROXY_NETWORK=%s\n", f.project, image, f.origin, f.overlay, f.proxyNetwork)
	workerPassword := coldRandom(t, 32)
	for _, key := range []string{"POSTGRES_BOOTSTRAP_PASSWORD", "HOUFENG_RUNTIME_PASSWORD", "HOUFENG_PLATFORM_ADMIN_PASSWORD", "HOUFENG_RECORD_DELETION_WORKER_PASSWORD", "HOUFENG_MIGRATOR_PASSWORD", "HOUFENG_SESSION_HMAC_KEY"} {
		value := coldRandom(t, 32)
		if key == "HOUFENG_RECORD_DELETION_WORKER_PASSWORD" {
			value = workerPassword
		}
		env += key + "=" + value + "\n"
	}
	env += "HOUFENG_INITIAL_PASSWORD=" + f.password + "\n"
	coldWrite(t, f.work+"/.env", []byte(env), 0600)
	f.compose(t, "up", "-d")
	f.waitHTTP(t)
	f.login(t)
	actor := coldString(t, coldJSON(t, f.requestHTTP(t, 200, "GET", "/api/auth/me", nil, nil)), "user_id")
	subject := coldString(t, coldJSON(t, f.requestHTTP(t, 201, "POST", "/api/vps", map[string]any{"display_name": "worker fixture", "lifecycle_status": "active"}, nil)), "vps_id")
	record, attachment, content := recoveryCreateRecord(t, f, subject, "# Worker fixture\n"+id, "worker-"+id, true)
	otherDraft := coldJSON(t, f.requestHTTP(t, 201, "POST", "/api/record-drafts", map[string]any{"payload": f.payload(subject, "# Guarded preview fixture\n"+id, []string{})}, nil))
	otherRecord := coldString(t, coldJSON(t, f.requestHTTP(t, 201, "POST", "/api/records", map[string]any{"draft_id": coldString(t, otherDraft, "draft_id"), "draft_etag": coldString(t, otherDraft, "etag")}, map[string]string{"Idempotency-Key": "worker-guarded-" + id})), "record_id")
	for _, route := range []string{"permanent-delete-preview", "permanent-delete"} {
		body := f.requestHTTP(t, 503, "POST", "/api/records/"+record+"/"+route, map[string]any{}, nil)
		if coldString(t, coldJSON(t, body), "code") != "deletion_safety_unavailable" || bytes.Contains(body, []byte("drt1_")) {
			t.Fatal("permanent deletion HTTP did not remain closed")
		}
	}
	db := recoveryDatabase(t, f)
	var cut *workerArchiveCut
	if archiveCut {
		cut = newWorkerArchiveCut(t, f, db, subject, image, id, scenario, logs)
	}
	if !regexp.MustCompile(`^[a-zA-Z0-9_-]+$`).MatchString(attachment) {
		t.Fatal("invalid attachment identity")
	}
	keys := strings.Split(strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, fmt.Sprintf("select blob_key,preview_blob_key from public.record_attachments where attachment_id='%s'", attachment)))), "|")
	if len(keys) != 2 {
		t.Fatal("missing physical attachment references")
	}
	for _, key := range keys {
		if !regexp.MustCompile(`^sha256/[0-9a-f]{64}$`).MatchString(key) {
			t.Fatal("invalid fixture blob key")
		}
		if _, err := os.Stat(filepath.Join(f.work, "data/attachments", key)); err != nil {
			t.Fatal(err)
		}
	}
	if blob, err := os.ReadFile(filepath.Join(f.work, "data/attachments", keys[0])); err != nil || !bytes.Equal(blob, content) {
		t.Fatal("fixture original bytes differ")
	}
	workerIDs := strings.Fields(string(f.compose(t, "ps", "--quiet", "houfeng-record-deletion-worker")))
	centerIDs := strings.Fields(string(f.compose(t, "ps", "--quiet", "houfeng")))
	if len(workerIDs) != 1 || len(centerIDs) != 1 {
		t.Fatal("expected running worker and Center")
	}
	inspectRunning := func(service string) []string {
		t.Helper()
		ids := strings.Fields(string(f.compose(t, "ps", "--quiet", service)))
		if len(ids) != 1 {
			t.Fatalf("expected one running %s", service)
		}
		fields := strings.Split(strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "inspect", "--format", "{{.Id}}|{{.State.Running}}|{{.State.Pid}}|{{.State.StartedAt}}", ids[0]))), "|")
		if len(fields) != 4 || fields[0] == "" || fields[1] != "true" || fields[2] == "0" || fields[2] == "" {
			t.Fatalf("%s is not running with a live process: %v", service, fields)
		}
		if _, err := time.Parse(time.RFC3339Nano, fields[3]); err != nil {
			t.Fatalf("invalid %s start time: %v", service, err)
		}
		return fields
	}
	centerIdentity := inspectRunning("houfeng")
	processorIdentity := inspectRunning("houfeng-content-processor")
	workerIdentity := inspectRunning("houfeng-record-deletion-worker")
	workerAssertIsolation(t, ctx, workerIDs[0], f.work, image)
	workerWaitParticipant(t, ctx, filepath.Join(f.work, "maintenance/backup/deletion-worker"))
	center := centerIDs[0]
	coldCommand(t, ctx, "/usr/bin/docker", "cp", "-a", "/usr/local/libexec/houfeng-fixture/deploy.test", center+":/tmp/worker-e2e.test")
	expectedReceipt := ""
	helper := func(phase string) {
		t.Helper()
		coldCommand(t, ctx, "/usr/bin/docker", "exec", "--user", "10001:10001", "--env", "HOUFENG_WORKER_E2E_HELPER="+phase, "--env", "HOUFENG_WORKER_E2E_RECORD="+record, "--env", "HOUFENG_WORKER_E2E_OTHER_RECORD="+otherRecord, "--env", "HOUFENG_WORKER_E2E_ACTOR="+actor, "--env", "HOUFENG_WORKER_E2E_PASSWORD="+workerPassword, "--env", "HOUFENG_WORKER_E2E_RECEIPT="+expectedReceipt, center, "/tmp/worker-e2e.test", "-test.run=^TestWorkerComposeIssuerHelper$", "-test.timeout=3m")
	}
	helper("live")
	var state workerE2EState
	if err := backupfence.WithDeletionWorkerFreeze(ctx, filepath.Join(f.work, "maintenance/backup"), func(context.Context) error {
		helper("issue")
		raw := coldCommand(t, ctx, "/usr/bin/docker", "exec", "--user", "10001:10001", center, "cat", "/tmp/houfeng-worker-e2e-state.json")
		if json.Unmarshal(raw, &state) != nil || state.Record != record || state.Actor != actor || state.Reservation == "" || state.Token == "" || !regexp.MustCompile(`^[a-zA-Z0-9_-]+$`).MatchString(state.Operation) {
			t.Fatal("invalid issuer state")
		}
		if cut != nil {
			cut.openClassifier(t)
			cut.assertClassifier(t, state.Operation, "post-issue")
			cut.closeClassifier()
			cut.install(t, state.Operation, keys, scenario == "archive-cut")
			if scenario == "worker-kill" {
				cut.installKillBarrier(t, state.Operation)
			}
		}
		before := workerSnapshot(t, ctx, db, state.Operation)
		if !strings.HasPrefix(before, "online_purging|") {
			t.Fatalf("unexpected frozen state %s", before)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(4 * time.Second):
		}
		if after := workerSnapshot(t, ctx, db, state.Operation); after != before {
			t.Fatal("worker changed operation while frozen")
		}
		for _, key := range keys {
			if _, err := os.Stat(filepath.Join(f.work, "data/attachments", key)); err != nil {
				t.Fatal("frozen worker removed blob")
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if cut != nil {
		if scenario == "worker-kill" {
			workerIdentity = cut.killAndRestart(t, state.Operation, workerIdentity, centerIdentity, processorIdentity, inspectRunning, helper)
		} else {
			cut.refuse(t, state.Operation, keys, workerIdentity, inspectRunning)
		}
		// Prevent the worker from crossing the lease takeover while installing the
		// finish barrier; reject any takeover that won the race to this gate.
		if err := backupfence.WithDeletionWorkerFreeze(ctx, filepath.Join(f.work, "maintenance/backup"), func(context.Context) error {
			query := fmt.Sprintf(`select exists(select 1 from public.record_purge_operations where operation_id='%s' and operation_state='online_purging' and owner_generation=%d and owner_expires_at>clock_timestamp())::text`, state.Operation, cut.operationGeneration)
			if cut.sql(t, query) != "true" {
				t.Fatal("worker operation changed or expired before finish barrier")
			}
			cut.openClassifier(t)
			cut.installFinishBarrier(t, state.Operation)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if scenario == "worker-kill" {
			cut.assertKillTakeover(t, state.Operation)
		}
		cut.assertBeforeFinish(t, state.Operation)
	}
	deadline := time.Now().Add(4 * time.Minute)
	if cut != nil {
		deadline = time.Now().Add(8 * time.Minute)
	}
	var snapshot string
	for time.Now().Before(deadline) && ctx.Err() == nil {
		snapshot = workerSnapshot(t, ctx, db, state.Operation)
		if strings.HasPrefix(snapshot, "online_purged|") {
			break
		}
		time.Sleep(time.Second)
	}
	if !strings.HasPrefix(snapshot, "online_purged|") {
		t.Fatalf("deployed worker did not finish: %s", snapshot)
	}
	parts := strings.Split(snapshot, "|")
	if len(parts) != 5 || parts[1] != "9" || len(parts[3]) != 64 || len(parts[4]) != 32 {
		t.Fatalf("missing nine receipts: %s", snapshot)
	}
	expectedReceipt = parts[3]
	others := []string{"attachment_purge_receipts", "evidence_purge_receipts", "record_markdown_client_purge_receipts", "record_search_purge_receipts", "record_activity_purge_receipts", "record_comparison_purge_receipts", "record_collaboration_purge_receipts", "record_portability_purge_receipts"}
	for _, table := range others {
		query := fmt.Sprintf("select (select created_at from public.record_core_purge_receipts where operation_id='%s') >= (select max(created_at) from public.%s where operation_id='%s')", state.Operation, table, state.Operation)
		if strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, query))) != "t" {
			t.Fatal("core receipt was not last")
		}
	}
	recoveryAssertPurgedRecordAbsent(t, ctx, db, record)
	for _, key := range keys {
		if _, err := os.Lstat(filepath.Join(f.work, "data/attachments", key)); !os.IsNotExist(err) {
			t.Fatal("exclusive fixture blob remains")
		}
	}
	if cut != nil {
		// Remove fixture-only DDL before the successful backup is created.
		cut.sql(t, `drop trigger houfeng_fixture_finish_cut on public.record_purge_operations; drop function public.houfeng_fixture_finish_cut()`)
		cut.finishInstalled = false
		cut.assertClassifier(t, state.Operation, "terminal")
		cut.assertLegacyClassifier(t)
		cut.closeClassifier()
		cut.settled(t, state.Operation, keys, workerIdentity, inspectRunning)
		for _, route := range []string{"permanent-delete-preview", "permanent-delete"} {
			body := f.requestHTTP(t, 503, "POST", "/api/records/"+record+"/"+route, map[string]any{}, nil)
			if coldString(t, coldJSON(t, body), "code") != "deletion_safety_unavailable" || bytes.Contains(body, []byte("drt1_")) {
				t.Fatal("permanent deletion HTTP did not remain closed after takeover")
			}
		}
	}
	helper("guarded-replay")
	if after := workerSnapshot(t, ctx, db, state.Operation); after != snapshot {
		t.Fatal("terminal replay changed worker effects")
	}
	if cut != nil {
		cut.afterReplay(t, state.Operation)
	}
	// Compose stop sends SIGTERM and waits for the real worker process to join.
	f.compose(t, "stop", "--timeout", "120", "houfeng-record-deletion-worker")
	workerExit := strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "inspect", "--format", "{{.State.ExitCode}}|{{.State.OOMKilled}}|{{.State.Running}}", workerIDs[0])))
	if workerExit != "0|false|false" {
		t.Fatalf("worker did not exit cleanly: %s", workerExit)
	}
	helper("offline")
	helper("guarded-replay-offline")
	if after := workerSnapshot(t, ctx, db, state.Operation); after != snapshot {
		t.Fatal("guarded offline replay changed terminal effects")
	}
	cutCtx, cutCancel := context.WithTimeout(ctx, 15*time.Second)
	err = backupfence.WithFreeze(cutCtx, filepath.Join(f.work, "maintenance/backup"), func(context.Context) error { return nil })
	cutCancel()
	if err != nil {
		t.Fatalf("stopped worker left the effect fence held: %v", err)
	}
	for _, route := range []string{"permanent-delete-preview", "permanent-delete"} {
		body := f.requestHTTP(t, 503, "POST", "/api/records/"+record+"/"+route, map[string]any{}, nil)
		if coldString(t, coldJSON(t, body), "code") != "deletion_safety_unavailable" || bytes.Contains(body, []byte("drt1_")) {
			t.Fatal("permanent deletion HTTP did not remain closed while worker stopped")
		}
	}
	f.compose(t, "start", "houfeng-record-deletion-worker")
	restartedWorker := inspectRunning("houfeng-record-deletion-worker")
	oldStart, _ := time.Parse(time.RFC3339Nano, workerIdentity[3])
	newStart, _ := time.Parse(time.RFC3339Nano, restartedWorker[3])
	if restartedWorker[0] != workerIdentity[0] || !newStart.After(oldStart) {
		t.Fatal("Compose start did not restart the original worker container")
	}
	for service, before := range map[string][]string{"houfeng": centerIdentity, "houfeng-content-processor": processorIdentity} {
		after := inspectRunning(service)
		if strings.Join(after, "|") != strings.Join(before, "|") {
			t.Fatalf("%s process identity changed during worker restart", service)
		}
	}
	f.waitHTTP(t)
	workerWaitParticipant(t, ctx, filepath.Join(f.work, "maintenance/backup/deletion-worker"))
	helper("live")
	helper("guarded-replay")
	if after := workerSnapshot(t, ctx, db, state.Operation); after != snapshot {
		t.Fatal("worker restart changed terminal effects")
	}
	for _, route := range []string{"permanent-delete-preview", "permanent-delete"} {
		body := f.requestHTTP(t, 503, "POST", "/api/records/"+record+"/"+route, map[string]any{}, nil)
		if coldString(t, coldJSON(t, body), "code") != "deletion_safety_unavailable" || bytes.Contains(body, []byte("drt1_")) {
			t.Fatal("permanent deletion HTTP did not remain closed after settlement")
		}
	}
	if cut != nil {
		cut.restore(t, state, workerPassword, snapshot, keys, id)
	}
	t.Logf("real Compose worker completed %s with nine receipts after freeze", state.Operation)
}

func workerWaitParticipant(t *testing.T, ctx context.Context, path string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Minute)
	for time.Now().Before(deadline) && ctx.Err() == nil {
		f, err := os.Open(path)
		if err == nil {
			err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
			if errors.Is(err, syscall.EWOULDBLOCK) {
				f.Close()
				return
			}
			if err == nil {
				_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
			}
			f.Close()
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("deployed worker did not join backup fence")
}

func workerSnapshot(t *testing.T, ctx context.Context, db, operation string) string {
	t.Helper()
	tables := []string{"record_core_purge_receipts", "attachment_purge_receipts", "evidence_purge_receipts", "record_markdown_client_purge_receipts", "record_search_purge_receipts", "record_activity_purge_receipts", "record_comparison_purge_receipts", "record_collaboration_purge_receipts", "record_portability_purge_receipts"}
	counts := make([]string, 0, len(tables))
	material := make([]string, 0, len(tables)+2)
	for _, table := range tables {
		expected := 1
		if table == "attachment_purge_receipts" {
			expected = 3
		}
		counts = append(counts, fmt.Sprintf("((select count(*) from public.%s where operation_id='%s')=%d)::int", table, operation, expected))
		material = append(material, fmt.Sprintf("(select coalesce(jsonb_agg(to_jsonb(r) order by to_jsonb(r)::text),'[]'::jsonb)::text from public.%s r where operation_id='%s')", table, operation))
	}
	material = append(material, fmt.Sprintf("(select coalesce(jsonb_agg(to_jsonb(g) order by to_jsonb(g)::text),'[]'::jsonb)::text from public.blob_gc_deletions g where operation_id='%s')", operation))
	material = append(material, "(select physical_bytes::text from public.attachment_quota_accounts where project_id='default')")
	query := fmt.Sprintf("select operation_state,(%s),owner_generation,coalesce(encode(receipt_digest,'hex'),''),md5(concat_ws('|',%s)) from public.record_purge_operations where operation_id='%s'", strings.Join(counts, "+"), strings.Join(material, ","), operation)
	return strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, query)))
}

func workerAssertIsolation(t *testing.T, ctx context.Context, id, work, image string) {
	t.Helper()
	raw := coldCommand(t, ctx, "/usr/bin/docker", "inspect", id)
	var containers []struct {
		Image  string
		Config struct {
			User       string
			Entrypoint []string
		}
		HostConfig struct {
			ReadonlyRootfs bool
			CapDrop        []string
			SecurityOpt    []string
		}
		Mounts []struct {
			Source, Destination string
			RW                  bool
		}
	}
	if json.Unmarshal(raw, &containers) != nil || len(containers) != 1 {
		t.Fatal("invalid worker inspection")
	}
	c := containers[0]
	if c.Image != image || c.Config.User != "10001:10001" || !c.HostConfig.ReadonlyRootfs || len(c.Config.Entrypoint) != 1 || c.Config.Entrypoint[0] != "/usr/local/bin/houfeng-record-deletion-worker" {
		t.Fatal("unexpected worker process identity")
	}
	want := map[string]struct {
		source string
		rw     bool
	}{
		"/var/lib/houfeng/attachments":     {"data/attachments", true},
		"/run/houfeng-backup":              {"maintenance/backup", false},
		"/run/houfeng/records-authority":   {"data/center-config", false},
		"/run/secrets":                     {"data/secrets/deletion-worker", false},
		"/run/houfeng-deletion/center":     {"maintenance/record-deletion/center", false},
		"/run/houfeng-deletion/worker":     {"maintenance/record-deletion/worker", true},
		"/run/houfeng/optional-secrets/s3": {"optional-secrets/local", false},
	}
	if len(c.Mounts) != len(want) {
		t.Fatal("unexpected worker mounts")
	}
	for _, mount := range c.Mounts {
		expected, ok := want[mount.Destination]
		if !ok || mount.Source != filepath.Join(work, expected.source) || mount.RW != expected.rw {
			t.Fatalf("unexpected worker mount %s", mount.Destination)
		}
		delete(want, mount.Destination)
	}
	if len(want) != 0 || !containsWorkerString(c.HostConfig.CapDrop, "ALL") || !containsWorkerString(c.HostConfig.SecurityOpt, "no-new-privileges:true") {
		t.Fatal("worker isolation settings missing")
	}
	emptyPath := filepath.Join(work, "optional-secrets", "local")
	info, err := os.Lstat(emptyPath)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		t.Fatal("worker local optional-secret source is not a directory")
	}
	entries, err := os.ReadDir(emptyPath)
	if err != nil || len(entries) != 0 {
		t.Fatal("worker local optional-secret source is not empty")
	}
}

func containsWorkerString(values []string, value string) bool {
	for _, got := range values {
		if got == value {
			return true
		}
	}
	return false
}
