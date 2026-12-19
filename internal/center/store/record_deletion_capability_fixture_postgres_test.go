package store

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/attachments"
	"houfeng/internal/center/deletionworker"
	"houfeng/internal/center/platformmigrate"
	"houfeng/internal/center/recordauthority"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/recordplatform"
	storemigrate "houfeng/internal/center/store/migrate"
)

// ClientCapabilityFixture provides the admitted roles used by the client
// capability and deletion checks, together with an isolated Center probe.
type ClientCapabilityFixture struct {
	Data       ImportAttachmentGCFixture
	Worker     *pgxpool.Pool
	WorkerGate *DeploymentMembershipAdmissionGate
	Binding    deletionworker.Binding

	binary               string
	runtimeURL           string
	workerURL            string
	runID                string
	ownerID              string
	owner                *testing.T
	stateRoot            string
	state                recordauthority.VerifiedComposeState
	blobRoot             string
	namespace            attachments.LocalNamespace
	measured             [32]byte
	authority            *pgxpool.Pool
	localBlob            *attachments.LocalBlobStore
	s3Blob               *attachments.S3BlobStore
	c88                  bool
	c89                  bool
	c90                  bool
	productionSocket     string
	productionProbeReady func() error
	productionProbeStop  func() error
	activation           []byte
	rotation             []byte
	receipt              []byte
	activationDigest     []byte
	ArchiveRoundTrip     func(*testing.T, context.Context, *os.File) *os.File
	S3RequestCount       func() uint64
}

func NewClientCapabilityFixture(t *testing.T, ctx context.Context) *ClientCapabilityFixture {
	return newClientCapabilityFixture(t, ctx, nil)
}

// NewS3PhysicalFixture uses the signed C87 candidate and a real S3 backend.
func NewS3PhysicalFixture(t *testing.T, ctx context.Context, blob *attachments.S3BlobStore) *ClientCapabilityFixture {
	t.Helper()
	if blob == nil {
		t.Fatal("S3 physical fixture requires a blob store")
	}
	return newClientCapabilityFixture(t, ctx, blob)
}

func newClientCapabilityFixture(t *testing.T, ctx context.Context, s3Blob *attachments.S3BlobStore) *ClientCapabilityFixture {
	return newClientCapabilityFixtureProfile(t, ctx, s3Blob, false, false)
}

// newC88RecordTrashFixture uses the signed ordinary C88 profile and real
// launch-bound runtime and worker identities without changing older fixtures.
func newC88RecordTrashFixture(t *testing.T, ctx context.Context) *ClientCapabilityFixture {
	return newClientCapabilityFixtureProfile(t, ctx, nil, true, false)
}

func newC89RecordTrashFixture(t *testing.T, ctx context.Context) *ClientCapabilityFixture {
	return newClientCapabilityFixtureProfile(t, ctx, nil, false, true)
}

func newC90RecordTrashFixture(t *testing.T, ctx context.Context) *ClientCapabilityFixture {
	return newClientCapabilityFixtureVersion(t, ctx, nil, false, false, true)
}

// NewC88ComparisonFixture exposes the same signed ordinary fixture to the
// external comparison integration tests.
func NewC88ComparisonFixture(t *testing.T, ctx context.Context) *ClientCapabilityFixture {
	return newC88RecordTrashFixture(t, ctx)
}

func newClientCapabilityFixtureProfile(t *testing.T, ctx context.Context, s3Blob *attachments.S3BlobStore, c88, c89 bool) *ClientCapabilityFixture {
	return newClientCapabilityFixtureVersion(t, ctx, s3Blob, c88, c89, false)
}

func newClientCapabilityFixtureVersion(t *testing.T, ctx context.Context, s3Blob *attachments.S3BlobStore, c88, c89, c90 bool) *ClientCapabilityFixture {
	t.Helper()
	importAttachmentAuthorityMu.Lock()
	t.Cleanup(importAttachmentAuthorityMu.Unlock)
	platform := newRecordPlatformPostgresBaseFixture(t, ctx)
	runID, ownerID := os.Getenv("HOUFENG_RECORDS_RUN_ID"), os.Getenv("HOUFENG_RECORD_PLATFORM_EPHEMERAL_OWNER")
	if !regexp.MustCompile(`^[A-Za-z0-9_.-]{1,80}$`).MatchString(runID) || strings.TrimSpace(ownerID) == "" {
		t.Fatal("missing or invalid record-platform runner identity")
	}
	// The runner also removes these files if a signal prevents Go cleanups.
	workspace := os.Getenv("HOUFENG_RECORD_PLATFORM_PROBE_WORKSPACE")
	if !filepath.IsAbs(workspace) || filepath.Base(filepath.Dir(workspace)) != ownerID || filepath.Base(workspace) != "probes" {
		t.Fatal("missing runner-owned probe workspace")
	}
	t.Setenv("TMPDIR", workspace)
	// Build before issuing the short-lived membership heartbeat. In particular,
	// do not inherit GOFLAGS=-race: the probe must run in Alpine without libc.
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}
	binary := filepath.Join(t.TempDir(), "houfeng-center.test")
	build := exec.CommandContext(ctx, "go", "test", "-c", "-o", binary, "./cmd/houfeng-center")
	build.Dir = root
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "GOFLAGS=") && !strings.HasPrefix(entry, "CGO_ENABLED=") {
			build.Env = append(build.Env, entry)
		}
	}
	build.Env = append(build.Env, "GOFLAGS=", "CGO_ENABLED=0")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build Center capability helper: %v\n%s", err, output)
	}
	// The read-only bind mount runs under a different UID. Keep its parent private.
	if err := os.Chmod(binary, 0o755); err != nil {
		t.Fatal(err)
	}

	stateRoot := filepath.Join(t.TempDir(), "capability-authority")
	if _, err := recordauthority.CreateComposeState(stateRoot); err != nil {
		t.Fatalf("create Compose authority: %v", err)
	}
	state, err := recordauthority.PrepareComposeMembershipV2(stateRoot)
	if err != nil || state.MembershipVersion != 2 || state.MembershipRotation == nil {
		t.Fatalf("prepare Compose V2 membership: %v", err)
	}
	const authorityRole = "houfeng_records_authority"
	var exists bool
	if err := platform.db.QueryRow(ctx, `select pg_catalog.to_regrole($1) is not null`, authorityRole).Scan(&exists); err != nil || exists {
		t.Fatalf("capability fixture requires absent authority role: exists=%t error=%v", exists, err)
	}
	roles := platformmigrate.AppRoleSetV2{
		CenterRuntime: platform.runtime, PlatformAdmin: platform.admin,
		DeletionWorker: platform.deletionWorker, Migrator: platform.migrator,
	}
	if err := platformmigrate.ProvisionComposeBootstrap(ctx, platform.db, platformmigrate.ComposeBootstrapConfig{
		DatabaseName: platform.databaseName, BootstrapRole: platform.bootstrapOwner, AuthorityRole: authorityRole,
		Roles: roles,
		Passwords: platformmigrate.ComposeRolePasswords{
			Runtime: platform.passwords[platform.runtime], PlatformAdmin: platform.passwords[platform.admin],
			DeletionWorker: platform.passwords[platform.deletionWorker], Migrator: platform.passwords[platform.migrator],
			Authority: state.DatabasePassword(),
		},
	}); err != nil {
		t.Fatalf("provision Compose bootstrap: %v", err)
	}
	platform.passwords[authorityRole] = state.DatabasePassword()
	platform.dropRole(t, authorityRole)
	migrator := platform.openDirectRolePool(t, ctx, platform.migrator, "capability-migrator", 1)
	if c90 {
		if _, err := storemigrate.ConvergeOrdinaryComposeC90(ctx, migrator, platform.runtime, platform.admin, platform.deletionWorker, [32]byte{}); err != nil {
			t.Fatalf("converge ordinary Compose C90: %v", err)
		}
	} else if c89 {
		if _, err := storemigrate.ConvergeOrdinaryComposeC89(ctx, migrator, platform.runtime, platform.admin, platform.deletionWorker, [32]byte{}); err != nil {
			t.Fatalf("converge ordinary Compose C89: %v", err)
		}
	} else if c88 {
		if _, err := storemigrate.ConvergeOrdinaryComposeC88(ctx, migrator, platform.runtime, platform.admin, platform.deletionWorker, [32]byte{}); err != nil {
			t.Fatalf("converge ordinary Compose C88: %v", err)
		}
	} else if s3Blob == nil {
		if _, err := storemigrate.ConvergeOrdinaryComposeC85(ctx, migrator, platform.runtime, platform.admin, platform.deletionWorker, [32]byte{}); err != nil {
			t.Fatalf("converge ordinary Compose C85: %v", err)
		}
	} else if _, err := storemigrate.ConvergeOrdinaryComposeC87(ctx, migrator, platform.runtime, platform.admin, platform.deletionWorker, [32]byte{}); err != nil {
		t.Fatalf("converge ordinary Compose C87: %v", err)
	}
	activation, err := state.ActivationCommand.MarshalBinary()
	if err != nil {
		t.Fatalf("marshal activation: %v", err)
	}
	rotation, err := state.MembershipRotation.MarshalBinary()
	if err != nil {
		t.Fatalf("marshal V2 rotation: %v", err)
	}
	var receipt []byte
	if c90 {
		receipt, err = storemigrate.ProjectOrdinaryComposeC90MembershipV2(ctx, migrator, roles, activation, rotation, nil)
	} else if c89 {
		receipt, err = storemigrate.ProjectOrdinaryComposeC89MembershipV2(ctx, migrator, roles, activation, rotation, nil)
	} else if c88 {
		receipt, err = storemigrate.ProjectOrdinaryComposeC88MembershipV2(ctx, migrator, roles, activation, rotation, nil)
	} else if s3Blob == nil {
		receipt, err = storemigrate.ProjectOrdinaryComposeC85MembershipV2(ctx, migrator, roles, activation, rotation, nil)
	} else {
		receipt, err = storemigrate.ProjectOrdinaryComposeC87MembershipV2(ctx, migrator, roles, activation, rotation, nil)
	}
	if err != nil {
		t.Fatalf("project signed V2 membership: %v", err)
	}
	activationReceipt := recordplatform.ProjectionCASReceiptDigestV1(activation)
	if err := recordauthority.PersistActivationReceipt(stateRoot, state, activationReceipt[:]); err != nil {
		t.Fatalf("persist activation receipt: %v", err)
	}
	if err := recordauthority.PersistMembershipRotationReceipt(stateRoot, state, receipt); err != nil {
		t.Fatalf("persist rotation receipt: %v", err)
	}
	if err := recordauthority.VerifyActivationReceipt(stateRoot, state); err != nil {
		t.Fatalf("verify activation receipt: %v", err)
	}
	if err := recordauthority.VerifyMembershipRotationReceipt(stateRoot, state); err != nil {
		t.Fatalf("verify rotation receipt: %v", err)
	}
	centerGate, err := NewDeploymentMembershipAdmissionGate(DeploymentMembershipIdentity{
		InstanceID: "compose-center", DeploymentID: state.DeploymentID, ProjectID: recordplatform.ProjectIDDefault,
		InstanceKind: "api", Capability: "records.runtime",
	})
	if err != nil {
		t.Fatal(err)
	}
	workerGate, err := NewDeploymentMembershipAdmissionGate(DeploymentMembershipIdentity{
		InstanceID: "compose-processor", DeploymentID: state.DeploymentID, ProjectID: recordplatform.ProjectIDDefault,
		InstanceKind: "worker", Capability: "records.runtime",
	})
	if err != nil {
		t.Fatal(err)
	}
	platform.admissionGate = centerGate
	seedRecordsPostgresUsers(t, ctx, platform)
	if _, err := platform.db.Exec(ctx, `insert into public.vps_assets(vps_id,display_name,lifecycle_status,usage_status) values($1,'PostgreSQL VPS','active','in_use') on conflict(vps_id) do nothing`, testStoreRecordVPSID); err != nil {
		t.Fatalf("seed VPS source: %v", err)
	}

	// The local cleanup adapter requires a real provisioned namespace even
	// when the deletion inventory contains no attachment or export objects.
	blobRoot := filepath.Join(t.TempDir(), "capability-blob-root")
	var originalNamespace attachments.LocalNamespace
	if s3Blob == nil {
		if !t.Run("provision_local_namespace", func(t *testing.T) {
			initialBlob, err := newPostgresLocalBlobStore(t, ctx, platform, blobRoot)
			if err != nil {
				t.Fatalf("provision local cleanup namespace: %v", err)
			}
			originalNamespace = initialBlob.Namespace()
		}) {
			t.Fatal("provision local cleanup namespace failed")
		}
	}

	measured, err := recordbirth.DigestExecutable(binary)
	if err != nil {
		t.Fatalf("measure Center capability helper: %v", err)
	}
	var activationDigest []byte
	var enrolled bool
	if err := platform.db.QueryRow(ctx, `select activation_bundle_digest, exists(select 1 from public.source_authority_admission where singleton) from public.deployment_contract_state where project_id='default'`).Scan(&activationDigest, &enrolled); err != nil || enrolled || len(activationDigest) != sha256.Size {
		t.Fatalf("read active launch contract: enrolled=%t error=%v", enrolled, err)
	}
	launch := recordbirth.LaunchBinding{ProtocolVersion: 1, ProcessKind: "center", DeploymentID: string(state.DeploymentID), BinaryDigest: measured}
	copy(launch.ActivationBundleDigest[:], activationDigest)
	center, err := recordbirth.EncodeLaunchBinding(launch)
	if err != nil {
		t.Fatalf("encode Center launch: %v", err)
	}
	launch.ProcessKind = "content-processor"
	processor, err := recordbirth.EncodeLaunchBinding(launch)
	if err != nil {
		t.Fatalf("encode processor launch: %v", err)
	}
	var revision int64
	if err := migrator.QueryRow(ctx, `select record_platform_internal.record_birth_launch_stage($1::bytea,$2::bytea,$3::name,$4::name,0::bigint)`, center, processor, platform.runtime, platform.deletionWorker).Scan(&revision); err != nil || revision != 1 {
		t.Fatalf("stage launch: revision=%d error=%v", revision, err)
	}
	if _, err := migrator.Exec(ctx, `select record_platform_internal.record_birth_launch_open($1::bigint)`, revision); err != nil {
		t.Fatalf("open launch: %v", err)
	}
	migrator.Close()
	f := &ClientCapabilityFixture{
		Data:       ImportAttachmentGCFixture{platform: platform, Gate: centerGate, Backend: attachments.BackendKindLocal},
		WorkerGate: workerGate,
		Binding:    deletionworker.Binding{DeploymentID: string(state.DeploymentID), LaunchSHA256: sha256.Sum256(center)},
		binary:     binary,
		runtimeURL: contentProcessorCrashDatabaseURL(platform.directRoleConfig(t, platform.runtime, "capability-probe-runtime")),
		workerURL:  contentProcessorCrashDatabaseURL(platform.directRoleConfig(t, platform.deletionWorker, "capability-probe-worker")),
		runID:      runID, ownerID: ownerID, owner: t, stateRoot: stateRoot, state: state,
		blobRoot: blobRoot, namespace: originalNamespace, measured: measured, s3Blob: s3Blob, c88: c88, c89: c89, c90: c90,
		activation: activation, rotation: rotation, receipt: receipt, activationDigest: activationDigest,
	}
	t.Cleanup(func() { f.closeClientResources(t) })
	f.openClientResources(t, ctx, 0)
	return f
}

// closeClientResources leaves the stable platform pool alive for a same-name restore.
func (f *ClientCapabilityFixture) closeClientResources(t *testing.T) {
	t.Helper()
	if f.localBlob != nil {
		if err := f.localBlob.Close(); err != nil {
			t.Errorf("close local namespace: %v", err)
		}
		f.localBlob = nil
		f.Data.Blobs = nil
	}
	for _, pool := range []*pgxpool.Pool{f.Data.Runtime, f.Worker, f.authority} {
		if pool != nil {
			pool.Close()
		}
	}
	f.Data.Runtime, f.Worker, f.authority = nil, nil, nil
}

// openClientPool uses the active test for failures and the fixture cleanup for
// lifetime management, so resources opened in a subtest survive its return.
func (f *ClientCapabilityFixture) openClientPool(t *testing.T, ctx context.Context, role, application string, oid uint32, launchBound bool) *pgxpool.Pool {
	t.Helper()
	platform := f.Data.platform
	config := platform.directRoleConfig(t, role, application)
	config.MaxConns = 1
	if launchBound {
		var raw []byte
		var opened bool
		var runtimePrincipal, workerPrincipal string
		if err := platform.db.QueryRow(ctx, `select center_binding,opened,runtime_principal::text,worker_principal::text
			from record_platform_internal.record_birth_launch_state where singleton`).Scan(&raw, &opened, &runtimePrincipal, &workerPrincipal); err != nil {
			t.Fatalf("read staged runtime launch: %v", err)
		}
		launch, err := recordbirth.DecodeLaunchBinding(raw)
		if err != nil || !opened || runtimePrincipal != platform.runtime || workerPrincipal != platform.deletionWorker ||
			(role != runtimePrincipal && role != workerPrincipal) || launch.ProcessKind != "center" || launch.BinaryDigest != f.measured ||
			launch.BirthInstalled || launch.SourceGeneration != 0 || sha256.Sum256(raw) != f.Binding.LaunchSHA256 {
			t.Fatalf("invalid staged runtime launch binding: %v", err)
		}
		config.MaxConns = 4
		config.ConnConfig.RuntimeParams["houfeng.birth_launch_digest"] = hex.EncodeToString(f.Binding.LaunchSHA256[:])
	}
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatalf("open direct role pool: %v", err)
	}
	// Register immediately in case a subsequent assertion aborts the test.
	f.owner.Cleanup(pool.Close)
	var sessionUser, currentUser string
	var gotOID uint32
	if err := pool.QueryRow(ctx, `select session_user,current_user,(select oid from pg_database where datname=current_database())`).Scan(&sessionUser, &currentUser, &gotOID); err != nil || sessionUser != role || currentUser != role || (oid != 0 && gotOID != oid) {
		t.Fatalf("direct role identity or restored database OID mismatch: %v", err)
	}
	if launchBound {
		var generation int64
		if err := pool.QueryRow(ctx, `select public.source_application_admit()`).Scan(&generation); err != nil || generation != 0 {
			t.Fatalf("launch-bound admission generation=%d: %v", generation, err)
		}
		if role == platform.runtime {
			var raw []byte
			if err := platform.db.QueryRow(ctx, `select center_binding from record_platform_internal.record_birth_launch_state where singleton`).Scan(&raw); err != nil {
				t.Fatalf("read Center launch: %v", err)
			}
			launch, err := recordbirth.DecodeLaunchBinding(raw)
			if err != nil {
				t.Fatalf("decode Center launch: %v", err)
			}
			if err := recordbirth.VerifyRuntimeLaunch(ctx, pool, nil, launch); err != nil {
				t.Fatalf("verify runtime birth continuity: %v", err)
			}
		}
	}
	return pool
}

func (f *ClientCapabilityFixture) openClientResources(t *testing.T, ctx context.Context, oid uint32) {
	t.Helper()
	platform := f.Data.platform
	f.Data.Runtime = f.openClientPool(t, ctx, platform.runtime, "capability-runtime", oid, true)
	if f.c90 {
		if err := storemigrate.AdmitOrdinaryComposeC90Runtime(ctx, f.Data.Runtime); err != nil {
			t.Fatalf("admit C90 runtime: %v", err)
		}
	} else if f.c89 {
		if err := storemigrate.AdmitOrdinaryComposeC89Runtime(ctx, f.Data.Runtime); err != nil {
			t.Fatalf("admit C89 runtime: %v", err)
		}
	} else if f.c88 {
		if err := storemigrate.AdmitOrdinaryComposeC88Runtime(ctx, f.Data.Runtime); err != nil {
			t.Fatalf("admit C88 runtime: %v", err)
		}
	} else if f.s3Blob == nil {
		if err := storemigrate.AdmitOrdinaryComposeC85Runtime(ctx, f.Data.Runtime); err != nil {
			t.Fatalf("admit C85 runtime: %v", err)
		}
	} else if err := storemigrate.AdmitOrdinaryComposeC87Runtime(ctx, f.Data.Runtime); err != nil {
		t.Fatalf("admit C87 runtime: %v", err)
	}
	f.Worker = f.openClientPool(t, ctx, platform.deletionWorker, "capability-worker", oid, true)
	if f.c90 {
		if err := storemigrate.AdmitOrdinaryComposeC90DeletionWorker(ctx, f.Worker); err != nil {
			t.Fatalf("admit C90 deletion worker: %v", err)
		}
	} else if f.c89 {
		if err := storemigrate.AdmitOrdinaryComposeC89DeletionWorker(ctx, f.Worker); err != nil {
			t.Fatalf("admit C89 deletion worker: %v", err)
		}
	} else if f.c88 {
		if err := storemigrate.AdmitOrdinaryComposeC88DeletionWorker(ctx, f.Worker); err != nil {
			t.Fatalf("admit C88 deletion worker: %v", err)
		}
	} else if f.s3Blob == nil {
		if err := storemigrate.AdmitOrdinaryComposeC85DeletionWorker(ctx, f.Worker); err != nil {
			t.Fatalf("admit C85 deletion worker: %v", err)
		}
	} else if err := storemigrate.AdmitOrdinaryComposeC87DeletionWorker(ctx, f.Worker); err != nil {
		t.Fatalf("admit C87 deletion worker: %v", err)
	}
	if f.s3Blob != nil {
		f.Data.Backend = attachments.BackendKindS3
		f.Data.Blobs = f.s3Blob
		writer, err := attachments.NewManagedBlobWriter(f.s3Blob, attachments.BackendKindS3, NewPostgresLocalBlobRepository(f.Data.Runtime, localBlobFixtureWitness(t, f.Data.Runtime), nil))
		if err != nil {
			t.Fatalf("create managed S3 writer: %v", err)
		}
		f.Data.Writer = writer
		f.Data.Repository = NewPostgresAttachmentRepository(f.Data.Runtime)
	} else {
		blob, err := attachments.NewLocalBlobStore(ctx, f.blobRoot, NewPostgresLocalBlobRepository(f.Data.Runtime, nil, nil))
		if err != nil {
			t.Fatalf("reopen launch-bound local namespace: %v", err)
		}
		f.Data.Blobs = blob
		f.localBlob = blob
		f.owner.Cleanup(func() {
			if f.localBlob == blob {
				if err := blob.Close(); err != nil {
					f.owner.Errorf("close local namespace: %v", err)
				}
				f.localBlob = nil
				f.Data.Blobs = nil
			}
		})
		currentNamespace, originalNamespace := blob.Namespace(), f.namespace
		if currentNamespace.NamespaceID != originalNamespace.NamespaceID || currentNamespace.IncarnationID != originalNamespace.IncarnationID ||
			currentNamespace.Device != originalNamespace.Device || currentNamespace.RootInode != originalNamespace.RootInode ||
			currentNamespace.DigestInode != originalNamespace.DigestInode || currentNamespace.LocksInode != originalNamespace.LocksInode ||
			currentNamespace.MarkerInode != originalNamespace.MarkerInode || currentNamespace.MarkerDigest != originalNamespace.MarkerDigest ||
			currentNamespace.MarkerNonce != originalNamespace.MarkerNonce {
			t.Fatal("local namespace identity changed across launch")
		}
	}
	f.authority = f.openClientPool(t, ctx, "houfeng_records_authority", "capability-authority-heartbeat", oid, false)
	f.Data.RefreshHeartbeat = func() {
		command, want, err := recordauthority.MarshalMembershipHeartbeatCommandV2(f.state, time.Now().UTC())
		if err != nil {
			f.owner.Fatalf("marshal V2 heartbeat: %v", err)
		}
		var got time.Time
		if err := f.authority.QueryRow(ctx, `select public.record_platform_compose_membership_heartbeat_v2($1::bytea)`, command).Scan(&got); err != nil || !got.Equal(want) {
			f.owner.Fatalf("V2 heartbeat expiry=%v want=%v error=%v", got, want, err)
		}
	}
	f.Data.RefreshHeartbeat()
	for _, gate := range []*DeploymentMembershipAdmissionGate{f.Data.Gate.(*DeploymentMembershipAdmissionGate), f.WorkerGate} {
		tx, err := f.Data.Runtime.Begin(ctx)
		if err != nil {
			t.Fatalf("begin membership check: %v", err)
		}
		if err := gate.Admit(ctx, tx); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatalf("admit signed membership: %v", err)
		}
		if err := tx.Rollback(ctx); err != nil {
			t.Fatalf("end membership check: %v", err)
		}
	}
}

// restoreClientDatabase retains the parent's fixture resources across subtests.
// verify reads restored inputs before recovery and again after re-admission.
func (f *ClientCapabilityFixture) restoreClientDatabase(t *testing.T, ctx context.Context, verify func()) {
	t.Helper()
	f.closeClientResources(t)
	oid := restoreClientDatabaseDump(t, ctx, f.Data.platform, f.ArchiveRoundTrip)
	var activation, rotation, receipt, activationDigest []byte
	var deployment string
	if err := f.Data.platform.db.QueryRow(ctx, `select a.activation_command,a.rotation_command,a.rotation_receipt,c.deployment_id,c.activation_bundle_digest
		from record_platform_internal.compose_membership_transition a
		join public.deployment_contract_state c on c.project_id='default' where a.singleton`).Scan(&activation, &rotation, &receipt, &deployment, &activationDigest); err != nil ||
		!bytes.Equal(activation, f.activation) || !bytes.Equal(rotation, f.rotation) || !bytes.Equal(receipt, f.receipt) ||
		deployment != string(f.state.DeploymentID) || !bytes.Equal(activationDigest, f.activationDigest) {
		t.Fatalf("restored signed authority projection differs: %v", err)
	}
	verify()
	if err := recordauthority.VerifyActivationReceipt(f.stateRoot, f.state); err != nil {
		t.Fatalf("verify restored activation receipt: %v", err)
	}
	if err := recordauthority.VerifyMembershipRotationReceipt(f.stateRoot, f.state); err != nil {
		t.Fatalf("verify restored membership receipt: %v", err)
	}
	migrator := f.openClientPool(t, ctx, f.Data.platform.migrator, "capability-recovery-migrator", oid, false)
	defer migrator.Close()
	read, err := migrator.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		t.Fatalf("begin restored ACL snapshot: %v", err)
	}
	var snapshot storemigrate.OrdinaryComposeAppACLSnapshot
	if f.c90 {
		snapshot, err = storemigrate.ReadOrdinaryComposeC90SnapshotInTransaction(ctx, read)
	} else if f.c89 {
		snapshot, err = storemigrate.ReadOrdinaryComposeC89SnapshotInTransaction(ctx, read)
	} else if f.c88 {
		snapshot, err = storemigrate.ReadOrdinaryComposeC88SnapshotInTransaction(ctx, read)
	} else {
		snapshot, err = storemigrate.ReadOrdinaryComposeC85SnapshotInTransaction(ctx, read)
	}
	if err != nil || snapshot.LegacyC80 || snapshot.LegacyC81 || snapshot.LegacyC82 || snapshot.LegacyC83 || snapshot.LegacyC84 || ((f.c88 || f.c89 || f.c90) && (snapshot.LegacyC85 || snapshot.LegacyC87)) || ((f.c89 || f.c90) && snapshot.LegacyC88) || (f.c90 && snapshot.LegacyC89) || snapshot.Manifest.Head == nil {
		_ = read.Rollback(ctx)
		t.Fatal("restored ACL snapshot invalid")
	}
	if err := read.Commit(ctx); err != nil {
		t.Fatalf("commit restored ACL snapshot: %v", err)
	}
	tx, err := migrator.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		t.Fatalf("begin restored evidence recovery: %v", err)
	}
	recoverRecords := RecoverRestoredEvidence
	if f.c88 || f.c89 || f.c90 {
		recoverRecords = RecoverOrdinaryRestoredRecords
	}
	complete, err := recoverRecords(ctx, tx)
	if err != nil || !complete {
		_ = tx.Rollback(ctx)
		t.Fatalf("recover restored evidence complete=%t: %v", complete, err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit restored evidence recovery: %v", err)
	}
	migrator.Close()
	f.openClientResources(t, ctx, oid)
	verify()
}

// CheckReadiness runs the Center helper in its own private socket namespace.
func (f *ClientCapabilityFixture) CheckReadiness(t *testing.T, ctx context.Context, phase string) {
	t.Helper()
	f.Data.RefreshHeartbeat()
	contract := "c85"
	if f.c90 {
		contract = "c90"
	} else if f.c89 {
		contract = "c89"
	} else if f.c88 {
		contract = "c88"
	} else if f.s3Blob != nil {
		contract = "c87"
	}
	request := struct {
		RuntimeURL string
		WorkerURL  string
		Binding    deletionworker.Binding
		Phase      string
		Contract   string
	}{f.runtimeURL, f.workerURL, f.Binding, phase, contract}
	input, err := json.Marshal(request)
	if err != nil {
		t.Fatalf("encode Center capability request: %v", err)
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		t.Fatal("generate capability probe identity")
	}
	token := hex.EncodeToString(nonce[:])
	name := "houfeng-capability-" + token
	var containerID string
	// The parent may have to finish cleanup if interrupted between create and start.
	marker := filepath.Join(os.Getenv("HOUFENG_RECORD_PLATFORM_PROBE_WORKSPACE"), name)
	file, err := os.OpenFile(marker, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		id, err := f.capabilityContainer(cleanupCtx, name, token)
		if err != nil {
			t.Errorf("cannot verify capability probe ownership during cleanup")
			return
		}
		if id == "" {
			if err := os.Remove(marker); err != nil {
				t.Error(err)
			}
			return // Docker's --rm already removed it.
		}
		if containerID != "" && id != containerID {
			t.Errorf("capability probe container identity changed during cleanup")
			return
		}
		if err := exec.CommandContext(cleanupCtx, "docker", "rm", "--force", "--volumes", id).Run(); err != nil {
			// It may have exited and been auto-removed while cleanup inspected it.
			remaining, inspectErr := f.capabilityContainer(cleanupCtx, name, token)
			if inspectErr != nil || remaining != "" {
				t.Errorf("cannot remove owned capability probe container")
				return
			}
		}
		if err := os.Remove(marker); err != nil {
			t.Error(err)
		}
	})
	if ctx.Err() != nil {
		t.Fatalf("Center capability probe %q context ended before creation", phase)
	}
	// Keep creation bounded independently of the caller's cancellation, so
	// cleanup can discover a container even if cancellation arrives mid-create.
	createCtx, cancelCreate := context.WithTimeout(context.Background(), 30*time.Second)
	socketMount := []string{"--tmpfs", "/run/houfeng-deletion:rw,uid=10001,gid=10001,mode=0700"}
	if phase == "real_worker_ready" {
		if f.productionSocket == "" {
			t.Fatal("real worker readiness requires shared socket directory")
		}
		socketMount = []string{"--mount", "type=bind,source=" + f.productionSocket + ",target=/run/houfeng-deletion"}
	}
	args := []string{"create", "--rm", "--interactive", "--name", name,
		"--label", "com.houfeng.records.runner=record-platform",
		"--label", "com.houfeng.records.run=" + f.runID,
		"--label", "com.houfeng.records.owner=" + f.ownerID,
		"--label", "com.houfeng.records.capability=" + token,
		"--network=host", "--read-only", "--user", "10001:10001",
		"--tmpfs", "/var/lib/postgresql/data:rw,noexec,nosuid,size=1m"}
	args = append(args, socketMount...)
	args = append(args, "--mount", "type=bind,source="+f.binary+",target=/capability-helper,readonly",
		"--env", "HOUFENG_CLIENT_CAPABILITY_PROBE=1", "--entrypoint", "/capability-helper", "postgres:16-alpine",
		"-test.run=^TestClientCapabilityProbeHelper$", "-test.v")
	create := exec.CommandContext(createCtx, "docker", args...)
	created, createErr := create.Output()
	cancelCreate()
	if createErr != nil {
		t.Fatalf("create Center capability probe %q failed", phase)
	}
	containerID = strings.TrimSpace(string(created))
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(containerID) {
		t.Fatal("invalid capability probe container identity")
	}
	verifyCtx, cancelVerify := context.WithTimeout(context.Background(), 30*time.Second)
	verifiedID, verifyErr := f.capabilityContainer(verifyCtx, name, token)
	cancelVerify()
	if verifyErr != nil || verifiedID != containerID {
		t.Fatal("cannot verify capability probe container identity and labels")
	}
	command := exec.CommandContext(ctx, "docker", "start", "--attach", "--interactive", containerID)
	if phase == "real_worker_ready" {
		stdin, err := command.StdinPipe()
		if err != nil {
			t.Fatal("create Center capability control pipe")
		}
		stdout, err := command.StdoutPipe()
		if err != nil {
			t.Fatal("create Center capability output pipe")
		}
		if err := command.Start(); err != nil {
			t.Fatal("start Center capability probe")
		}
		comparisonReady := make(chan struct{}, 1)
		ready := make(chan struct{}, 1)
		done := make(chan error, 1)
		go func() {
			scanner := bufio.NewScanner(stdout)
			readyCount, passCount := 0, 0
			for scanner.Scan() {
				switch strings.TrimSuffix(scanner.Text(), "\r") {
				case "CLIENT_COMPARISON_READY":
					comparisonReady <- struct{}{}
				case "CLIENT_CAPABILITY_OK=real_worker_ready":
					readyCount++
					if readyCount == 1 {
						ready <- struct{}{}
					}
				case "PASS":
					passCount++
				}
			}
			scanErr := scanner.Err()
			waitErr := command.Wait()
			if scanErr != nil || waitErr != nil || readyCount != 1 || passCount != 1 {
				done <- errors.New("Center capability probe did not complete successfully")
				return
			}
			done <- nil
		}()
		var once sync.Once
		var stopErr error
		f.productionProbeStop = func() error {
			once.Do(func() {
				if err := json.NewEncoder(stdin).Encode("stop"); err != nil {
					stopErr = errors.New("send Center capability stop")
				}
				_ = stdin.Close()
				select {
				case err := <-done:
					if err != nil {
						stopErr = err
					}
				case <-time.After(15 * time.Second):
					_ = command.Process.Kill()
					<-done
					stopErr = errors.New("Center capability probe shutdown timeout")
				}
			})
			return stopErr
		}
		t.Cleanup(func() {
			if err := f.productionProbeStop(); err != nil {
				t.Error(err)
			}
		})
		if _, err := stdin.Write(append(input, '\n')); err != nil {
			t.Fatal("send Center capability request")
		}
		f.productionProbeReady = func() error {
			select {
			case <-ready:
				return nil
			case err := <-done:
				done <- err
				return errors.New("Center capability probe exited before worker readiness")
			case <-ctx.Done():
				return errors.New("Center capability probe readiness canceled")
			}
		}
		select {
		case <-comparisonReady:
		case err := <-done:
			done <- err
			t.Fatal("Center comparison server exited before readiness")
		case <-ctx.Done():
			t.Fatal("Center comparison server readiness canceled")
		}
		return
	}
	command.Stdin = bytes.NewReader(input)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("Center capability probe %q failed", phase)
	}
	successLines, pass, matrixLines := 0, 0, 0
	matrixCounts := map[string]string{
		"missing_wiring":                             "present=12 missing=8 unhealthy=0",
		"wired_worker_offline":                       "present=12 missing=6 unhealthy=2",
		"live_worker_ready":                          "present=14 missing=6 unhealthy=0",
		"strict_comparison_blocks_continuation_only": "present=13 missing=6 unhealthy=1",
		"v2_effects_and_replay":                      "present=14 missing=6 unhealthy=0",
	}
	expectedMatrix := "CLIENT_CAPABILITY_MATRIX=" + phase + " " + matrixCounts[phase]
	for _, line := range strings.Split(string(output), "\n") {
		switch strings.TrimSuffix(line, "\r") {
		case "CLIENT_CAPABILITY_OK=" + phase:
			successLines++
		case "PASS":
			pass++
		case expectedMatrix:
			matrixLines++
		}
	}
	if successLines != 1 || pass != 1 || ((f.c88 || f.c89 || f.c90) && (matrixCounts[phase] == "" || matrixLines != 1)) {
		t.Fatalf("Center capability probe %q did not produce its required evidence", phase)
	}
	if f.c88 || f.c89 || f.c90 {
		t.Log(expectedMatrix)
	}
}

// capabilityContainer returns the immutable ID only after checking all runner
// labels and the per-probe identity. An absent candidate is not an error.
func (f *ClientCapabilityFixture) capabilityContainer(ctx context.Context, name, token string) (string, error) {
	lookup := func() (string, error) {
		output, err := exec.CommandContext(ctx, "docker", "container", "ls", "--all", "--no-trunc",
			"--filter", "name=^/"+name+"$", "--format", "{{.ID}}").Output()
		if err != nil {
			return "", errors.New("cannot list capability candidate")
		}
		id := strings.TrimSpace(string(output))
		if id != "" && !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(id) {
			return "", errors.New("invalid capability candidate ID")
		}
		return id, nil
	}
	id, err := lookup()
	if err != nil || id == "" {
		return id, err
	}
	output, err := exec.CommandContext(ctx, "docker", "container", "inspect", "--format", `{{json .Id}}|{{json .Config.Labels}}`, id).Output()
	if err != nil {
		// Auto-removal can finish between the list and inspect operations.
		remaining, listErr := lookup()
		if listErr == nil && remaining == "" {
			return "", nil
		}
		return "", errors.New("cannot inspect capability candidate")
	}
	parts := strings.Split(strings.TrimSpace(string(output)), "|")
	var inspectedID string
	var labels map[string]string
	if len(parts) != 2 || json.Unmarshal([]byte(parts[0]), &inspectedID) != nil ||
		json.Unmarshal([]byte(parts[1]), &labels) != nil || inspectedID != id ||
		labels["com.houfeng.records.runner"] != "record-platform" || labels["com.houfeng.records.run"] != f.runID ||
		labels["com.houfeng.records.owner"] != f.ownerID || labels["com.houfeng.records.capability"] != token {
		return "", errors.New("capability candidate ownership mismatch")
	}
	return id, nil
}
