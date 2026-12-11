//go:build linux

package store_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/attachments"
	"houfeng/internal/center/auth"
	"houfeng/internal/center/evidence"
	"houfeng/internal/center/evidence/adapters"
	centerhttp "houfeng/internal/center/http"
	"houfeng/internal/center/http/handlers"
	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/records"
	"houfeng/internal/center/store"
	"houfeng/internal/center/vpsassets"
)

// The marker is specific to publication cleanup, inside the same transaction as
// the revision, activity, outbox and completed idempotency claim.
const draftCommitLossMarker = "delete from public.record_drafts\n\t\twhere draft_id = $1 and author_id = $2 and etag_digest = $3"

type draftLossComparisonSigner struct {
	evidence.ComparisonIntentSigner
	now *time.Time
}

func (signer draftLossComparisonSigner) Verify(token string, _ time.Time) (evidence.ComparisonIntentClaims, error) {
	return signer.ComparisonIntentSigner.Verify(token, *signer.now)
}

// Interleave a second publication after draft preparation on the first.
type draftPublicationInterleave struct {
	*records.Application
	afterPrepare func(context.Context) error
}

func (app draftPublicationInterleave) PreparePublish(ctx context.Context, request records.DraftPublishRequest) (records.Draft, error) {
	draft, err := app.Application.PreparePublish(ctx, request)
	if err != nil {
		return draft, err
	}
	if err := app.afterPrepare(ctx); err != nil {
		return records.Draft{}, err
	}
	return draft, nil
}

type draftCommitLossState struct {
	Head, Title, Status, RequestFingerprint, ResultFingerprint string
	Lock, Epoch                                                int64
	Revisions, Activities, Outbox, Drafts, Checkpoints, Keys   int
}

func readDraftCommitLossState(t *testing.T, ctx context.Context, pool *pgxpool.Pool, recordID, draftID, key string) draftCommitLossState {
	t.Helper()
	var state draftCommitLossState
	err := pool.QueryRow(ctx, `select r.current_revision_id, r.current_title, r.lock_version, r.authorization_epoch,
		(select count(*) from public.record_revisions where record_id=r.record_id),
		(select count(*) from public.record_domain_activities where record_id=r.record_id),
		(select count(*) from public.record_outbox where subject_kind='record' and subject_id=r.record_id),
		(select count(*) from public.record_drafts where draft_id=$2),
		(select count(*) from public.record_draft_checkpoints where draft_id=$2),
		(select count(*) from public.record_idempotency_keys where idempotency_key=$3),
		(select status from public.record_idempotency_keys where idempotency_key=$3),
		(select encode(request_fingerprint,'hex') from public.record_idempotency_keys where idempotency_key=$3),
		(select encode(result_fingerprint,'hex') from public.record_idempotency_keys where idempotency_key=$3)
		from public.records r where r.record_id=$1`, recordID, draftID, key).Scan(
		&state.Head, &state.Title, &state.Lock, &state.Epoch, &state.Revisions, &state.Activities,
		&state.Outbox, &state.Drafts, &state.Checkpoints, &state.Keys, &state.Status,
		&state.RequestFingerprint, &state.ResultFingerprint)
	if err != nil {
		t.Fatalf("read durable draft publication: %v", err)
	}
	return state
}

func TestPostgresIntegrationRecordDraftHTTPCommitAcknowledgementLost(t *testing.T) {
	for _, scenario := range []struct {
		name           string
		noChange       bool
		withEvidence   bool
		withComparison bool
		withdrawal     string
	}{
		{name: "created"},
		{name: "no_change", noChange: true},
		{name: "consumed_evidence", withEvidence: true},
		{name: "expired_comparison", withComparison: true},
		{name: "current_read_withdrawn", withdrawal: "visibility"},
		{name: "deletion_fenced", withdrawal: "fence"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			runDraftHTTPCommitAcknowledgementLost(t, scenario.noChange, scenario.withEvidence, scenario.withComparison, scenario.withdrawal)
		})
	}
}

func runDraftHTTPCommitAcknowledgementLost(t *testing.T, noChange, withEvidence, withComparison bool, withdrawal string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	fixture := store.NewImportAttachmentGCBackendFixture(t, ctx, attachments.BackendKindLocal, false)
	actor := importDestinationActor(t, recordauth.RoleProjectAdmin)
	const monitoringID = "mi_0123456789abcdef"
	now := time.Now().UTC().Truncate(time.Second)
	if withEvidence || withComparison {
		fixture.SeedMonitoringEvidenceSource(t, ctx, monitoringID, now)
	}
	comparisonNow := now
	var signer evidence.ComparisonIntentSigner
	if withComparison {
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			t.Fatal(err)
		}
		directory := t.TempDir()
		if err := os.WriteFile(filepath.Join(directory, "draftloss"), key, 0o400); err != nil {
			t.Fatal(err)
		}
		opened, err := evidence.OpenComparisonIntentKeyring(directory, "draftloss", nil)
		if err != nil {
			t.Fatal(err)
		}
		signer = draftLossComparisonSigner{ComparisonIntentSigner: opened, now: &comparisonNow}
	}

	// Session creation and every HTTP request use the real session repository and
	// RequireSession middleware. The fixture has already seeded this user.
	sessions, err := store.NewPostgresSessionRepository(fixture.Runtime, []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	const sessionID = "draft-commit-loss-session"
	_, err = sessions.CreateIfPasswordHash(ctx, "test-hash", auth.Session{SessionID: sessionID, UserID: actor.UserID}, time.Now, time.Hour)
	if err != nil {
		t.Fatalf("create authenticated fixture session: %v", err)
	}
	const otherSessionID = "draft-commit-loss-other-session"
	_, err = sessions.CreateIfPasswordHash(ctx, "test-hash", auth.Session{SessionID: otherSessionID, UserID: "usr_bbbbbbbbbbbbbbbbbbbbbbbb"}, time.Now, time.Hour)
	if err != nil {
		t.Fatalf("create second authenticated fixture session: %v", err)
	}
	authService := auth.New(store.NewPostgresUserRepository(fixture.Runtime), sessions, auth.Options{SessionTTL: time.Hour})
	scopes := store.NewPostgresRecordAuthorizationRepository(fixture.Runtime)

	// Seed the original record through the actual revision service and admitted
	// runtime role, before the proxy is armed.
	vps := store.NewPostgresVPSAssetRepository(fixture.Runtime)
	subject, err := vps.CreateVPSAsset(ctx, vpsassets.CreateInput{DisplayName: "Draft commit loss", LifecycleStatus: vpsassets.LifecycleActive, UsageStatus: vpsassets.UsageInUse})
	if err != nil {
		t.Fatal(err)
	}
	makeApp := func(pool *pgxpool.Pool) (*records.Application, *store.PostgresRecordDraftRepository, *records.RevisionService, *recordbirth.Coordinator, *store.PostgresRecordRepository, *evidence.Service, *evidence.RevisionPreparer) {
		t.Helper()
		subjects, err := records.NewSubjectAdapterRegistry([]records.SubjectSourceAdapter{
			store.NewVPSRecordSubjectAdapter(store.NewPostgresVPSAssetRepository(pool)),
			store.NewMonitoringInstanceRecordSubjectAdapter(store.NewPostgresMonitoringInstanceRepository(pool)),
			store.NewTargetRecordSubjectAdapter(store.NewPostgresTargetRepository(pool)),
		})
		if err != nil {
			t.Fatal(err)
		}
		witness, err := store.NewWitnessedRecordSubjectTombstoneReader("", recordauth.ProjectIDDefault, nil, pool)
		if err != nil {
			t.Fatal(err)
		}
		resolver := store.NewRecordSubjectReadResolver(subjects, witness)
		current := store.NewPostgresCurrentRecordAuthorizationSource(pool, resolver, fixture.Gate)
		var participants []records.RevisionParticipant
		var evidenceService *evidence.Service
		var preparer *evidence.RevisionPreparer
		if withEvidence || withComparison {
			sourceResolver, err := adapters.NewRecordEvidenceSourceResolver(subjects)
			if err != nil {
				t.Fatal(err)
			}
			host, err := adapters.NewMonitoringHostAdapter(store.NewPostgresRuntimeFactsRepository(pool), sourceResolver, adapters.AdapterOptions{Clock: func() time.Time { return now }})
			if err != nil {
				t.Fatal(err)
			}
			kinds := []evidence.Kind{host}
			if withComparison {
				comparisonKind, err := evidence.NewComparisonResultKind()
				if err != nil {
					t.Fatal(err)
				}
				kinds = append(kinds, comparisonKind)
			}
			registry, err := evidence.NewRegistry(kinds)
			if err != nil {
				t.Fatal(err)
			}
			evidenceRepo, err := store.NewPostgresEvidenceRepositoryWithReadSources(pool, fixture.Gate, registry, current, resolver, nil)
			if err != nil {
				t.Fatal(err)
			}
			capacity, err := evidence.NewCapacityEnforcer(evidence.DefaultCapacityPolicy(), evidenceRepo)
			if err != nil {
				t.Fatal(err)
			}
			evidenceService, err = evidence.NewService(registry, evidenceRepo, evidenceRepo, capacity)
			if err != nil {
				t.Fatal(err)
			}
			if withComparison {
				admission, err := evidence.NewComparisonAdmission(64 << 20)
				if err != nil {
					t.Fatal(err)
				}
				evidenceService = evidenceService.WithFixedComparison(evidenceRepo, admission, signer)
				participants = append(participants, store.NewComparisonRevisionParticipant(signer))
			}
			preparer, err = evidence.NewRevisionPreparer(registry, evidenceRepo, evidenceRepo, evidenceRepo, capacity)
			if err != nil {
				t.Fatal(err)
			}
			participants = append(participants, store.NewRecordEvidenceRevisionParticipant())
		}
		repository, err := store.NewPostgresRecordRepository(pool, fixture.Gate, participants, current, nil)
		if err != nil {
			t.Fatal(err)
		}
		birth, err := recordbirth.NewCoordinator(store.NewPostgresRecordBirthRepository(pool, fixture.Gate, nil), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		revisions, err := records.NewRevisionService(subjects, current, repository, birth)
		if err != nil {
			t.Fatal(err)
		}
		read, err := records.NewRecordReadService(current, current, repository)
		if err != nil {
			t.Fatal(err)
		}
		lifecycle, err := records.NewRecordLifecycleService(current, repository)
		if err != nil {
			t.Fatal(err)
		}
		draftRepo := store.NewPostgresRecordDraftRepository(pool, fixture.Gate)
		if err := draftRepo.ConfigureRecordMutationAuthorization(store.NewPostgresCollaborationMembershipReader(), current); err != nil {
			t.Fatal(err)
		}
		drafts, err := records.NewDraftService(draftRepo, current)
		if err != nil {
			t.Fatal(err)
		}
		app, err := records.NewApplication(read, revisions, lifecycle, drafts, records.ApplicationOptions{IdempotencyOwnerID: "draft-commit-loss", OwnerLeaseDuration: time.Minute, IdempotencyTTL: time.Hour, OutboxTTL: time.Hour})
		if err != nil {
			t.Fatal(err)
		}
		return app, draftRepo, revisions, birth, repository, evidenceService, preparer
	}
	directApp, draftRepo, revisions, birth, directRepository, evidenceService, directPreparer := makeApp(fixture.Runtime)
	allocation, err := birth.Reserve(ctx, recordbirth.Request{ProjectID: string(actor.ProjectID), ActorID: actor.UserID, ActorScopeDigest: actor.CanonicalHash(), Purpose: recordbirth.PurposeComparison, IdempotencyKey: "draft-loss-seed-allocation", RequestFingerprint: sha256.Sum256([]byte("draft-loss-seed-allocation"))})
	if err != nil {
		t.Fatal(err)
	}
	visibility, err := recordauth.NormalizeVisibilityScope(recordauth.VisibilityScope{Version: recordauth.VisibilityScopeVersionV1, Kind: recordauth.VisibilityKindProject, ProjectID: actor.ProjectID, PolicyVersion: recordauth.PolicyVersionV1, PolicyRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	preparation, err := evidence.NewRevisionPreparation(allocation.RecordID, evidence.RevisionPreparationValues{})
	if err != nil {
		t.Fatal(err)
	}
	seed, err := revisions.SaveRevision(ctx, records.RevisionSaveRequest{Actor: actor, RecordID: allocation.RecordID, Allocation: &allocation,
		Values:            records.CompleteRevisionValues{Title: "Before lost acknowledgement", BodyMarkdown: "before", MarkdownDialectVersion: records.MarkdownDialectVersionV1, RecordType: records.RecordTypeNote, ImpactLevel: "informational", VisibilityScope: visibility},
		SubjectReferences: []records.SubjectReference{importDestinationReference(records.SubjectKindVPS, subject.VPSID)}, EvidencePreparation: preparation,
		ActivityKind: records.DomainActivityRecordCreated, IdempotencyKey: "draft-loss-seed", IdempotencyOwnerID: "draft-loss-seed", OwnerLeaseDuration: time.Minute, IdempotencyTTL: time.Hour, OutboxTTL: time.Hour})
	if err != nil {
		t.Fatalf("seed revision: %v", err)
	}
	const snapshotID = "evs_draftcommitloss"
	var intentID string
	if withEvidence {
		preview, err := evidenceService.CapturePreview(ctx, evidence.CapturePreviewRequest{
			Actor: actor, RecordID: seed.RecordID, SnapshotID: snapshotID,
			Selection: evidence.Selection{Key: evidence.MonitoringHostV1Key(), SourceType: "monitoring_instance", SourceID: monitoringID,
				RequestedWindow: evidence.TimeWindow{Start: now.Add(-time.Hour), End: now}, Metrics: []string{"mem_used_pct"}, Precision: time.Minute},
		})
		if err != nil {
			t.Fatalf("create real capture preview: %v", err)
		}
		intentID = preview.Preview.IntentID
		var storedSnapshot string
		if err := fixture.Runtime.QueryRow(ctx, `select snapshot_id from public.evidence_capture_intents where intent_id=$1 and record_id=$2`, intentID, seed.RecordID).Scan(&storedSnapshot); err != nil || storedSnapshot != snapshotID {
			t.Fatalf("capture intent precondition = %q: %v", storedSnapshot, err)
		}
	}
	var comparisonIntent *evidence.ComparisonIntent
	comparisonSourceSnapshot := "evs_losscomparisonsource"
	if withComparison {
		sourceAllocation, err := birth.Reserve(ctx, recordbirth.Request{ProjectID: string(actor.ProjectID), ActorID: actor.UserID, ActorScopeDigest: actor.CanonicalHash(), Purpose: recordbirth.PurposeComparison, IdempotencyKey: "draft-loss-source-allocation", RequestFingerprint: sha256.Sum256([]byte("draft-loss-source-allocation"))})
		if err != nil {
			t.Fatal(err)
		}
		empty, err := evidence.NewRevisionPreparation(sourceAllocation.RecordID, evidence.RevisionPreparationValues{})
		if err != nil {
			t.Fatal(err)
		}
		source, err := revisions.SaveRevision(ctx, records.RevisionSaveRequest{Actor: actor, RecordID: sourceAllocation.RecordID, Allocation: &sourceAllocation,
			Values:            records.CompleteRevisionValues{Title: "Comparison source", BodyMarkdown: "source", MarkdownDialectVersion: records.MarkdownDialectVersionV1, RecordType: records.RecordTypeNote, ImpactLevel: "informational", VisibilityScope: visibility},
			SubjectReferences: []records.SubjectReference{importDestinationReference(records.SubjectKindVPS, subject.VPSID)}, EvidencePreparation: empty,
			ActivityKind: records.DomainActivityRecordCreated, IdempotencyKey: "draft-loss-source", IdempotencyOwnerID: "draft-loss-source", OwnerLeaseDuration: time.Minute, IdempotencyTTL: time.Hour, OutboxTTL: time.Hour})
		if err != nil {
			t.Fatalf("create comparison source: %v", err)
		}
		preview, err := evidenceService.CapturePreview(ctx, evidence.CapturePreviewRequest{Actor: actor, RecordID: source.RecordID, SnapshotID: comparisonSourceSnapshot,
			Selection: evidence.Selection{Key: evidence.MonitoringHostV1Key(), SourceType: "monitoring_instance", SourceID: monitoringID, RequestedWindow: evidence.TimeWindow{Start: now.Add(-time.Hour), End: now}, Metrics: []string{"mem_used_pct"}, Precision: time.Minute}})
		if err != nil {
			t.Fatalf("preview comparison source: %v", err)
		}
		capture, err := directPreparer.Prepare(ctx, actor, evidence.RevisionPreparationRequest{RecordID: source.RecordID, Items: []evidence.RevisionPreparationItem{{CaptureIntentID: preview.Preview.IntentID}}})
		if err != nil {
			t.Fatalf("prepare comparison source: %v", err)
		}
		_, err = revisions.SaveRevision(ctx, records.RevisionSaveRequest{Actor: actor, RecordID: source.RecordID, BaseRevisionID: source.RevisionID, LockVersion: source.LockVersion, AuthorizationEpoch: source.AuthorizationEpoch,
			Values:            records.CompleteRevisionValues{Title: "Comparison source evidence", BodyMarkdown: "source evidence", MarkdownDialectVersion: records.MarkdownDialectVersionV1, RecordType: records.RecordTypeNote, ImpactLevel: "informational", VisibilityScope: visibility},
			SubjectReferences: []records.SubjectReference{importDestinationReference(records.SubjectKindVPS, subject.VPSID)}, EvidencePreparation: capture,
			ActivityKind: records.DomainActivityRecordRevised, IdempotencyKey: "draft-loss-source-evidence", IdempotencyOwnerID: "draft-loss-source-evidence", OwnerLeaseDuration: time.Minute, IdempotencyTTL: time.Hour, OutboxTTL: time.Hour})
		if err != nil {
			t.Fatalf("publish comparison source: %v", err)
		}
		result, err := evidenceService.EvaluateFixedComparison(ctx, evidence.ComparisonEvaluateRequest{Actor: actor,
			Items:         []evidence.ComparisonFixedItem{{SnapshotID: &comparisonSourceSnapshot}, {Revision: &evidence.ComparisonFixedRevision{RecordID: seed.RecordID, RevisionID: seed.RevisionID}}},
			BaselineIndex: 0, Alignment: evidence.CoverageActual, RequestedWindow: evidence.TimeWindow{Start: now.Add(-time.Hour), End: now}, Now: comparisonNow})
		if err != nil || !result.SaveEligibility.Eligible || result.Intent == nil {
			t.Fatalf("evaluate signed comparison: eligible=%t intent=%v error=%v", result.SaveEligibility.Eligible, result.Intent != nil, err)
		}
		comparisonIntent = result.Intent
	}
	payload := func(title string) records.DraftPayload {
		t.Helper()
		body, reason := "published body", "publish"
		if noChange && title == "Before lost acknowledgement" {
			body, reason = "before", ""
		}
		raw := fmt.Sprintf(`{"title":%q,"body_markdown":%q,"markdown_dialect_version":1,"record_type":"note","business_status":"","impact_level":"informational","visibility":{"kind":"project","allowed_roles":[],"allowed_group_ids":[]},"subjects":[{"registry_version":1,"kind":"vps","role":"affected","source_id":%q,"primary":true}],"tags":[],"owner_id":"","participant_ids":[],"attachment_ids":[],"save_reason":%q}`, title, body, subject.VPSID, reason)
		p, err := records.NewDraftPayload([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	const draftID = "rdf_commitloss"
	draft, err := draftRepo.CreateDraft(ctx, records.DraftCreateCommand{DraftID: draftID, ProjectID: actor.ProjectID, RecordID: seed.RecordID, BaseRevisionID: seed.RevisionID, AuthorID: actor.UserID, Payload: payload("Before checkpoint"), Policy: records.DefaultDraftRetentionPolicy()})
	if err != nil {
		t.Fatalf("create draft: %v", err)
	}
	staleETag := draft.ETag.String()
	publishedTitle := "Published despite lost acknowledgement"
	if noChange {
		publishedTitle = "Before lost acknowledgement"
	}
	draft, err = draftRepo.PatchDraft(ctx, records.DraftPatchCommand{DraftID: draftID, AuthorID: actor.UserID, IfMatch: draft.ETag, Payload: payload(publishedTitle), Policy: records.DefaultDraftRetentionPolicy()})
	if err != nil {
		t.Fatalf("patch draft: %v", err)
	}
	var checkpoints int
	if err := fixture.Runtime.QueryRow(ctx, `select count(*) from public.record_draft_checkpoints where draft_id=$1`, draftID).Scan(&checkpoints); err != nil || checkpoints != 1 {
		t.Fatalf("checkpoint precondition = %d: %v", checkpoints, err)
	}

	directConfig := fixture.Runtime.Config().Copy()
	if directConfig.ConnConfig.TLSConfig != nil {
		t.Fatal("commit-loss proxy requires unencrypted PostgreSQL")
	}
	var role, currentRole, database string
	var constrained bool
	if err := fixture.Runtime.QueryRow(ctx, `select session_user,current_user,current_database(),rolcanlogin and not rolsuper and not rolcreaterole and not rolcreatedb and not rolreplication and not rolbypassrls and not rolinherit from pg_catalog.pg_roles where rolname=session_user`).Scan(&role, &currentRole, &database, &constrained); err != nil || role != currentRole || !constrained {
		t.Fatalf("runtime identity is not constrained: %v", err)
	}
	network, address := pgconn.NetworkAddress(directConfig.ConnConfig.Host, directConfig.ConnConfig.Port)
	proxy := newCommitLossProxy(t, ctx, network, address, draftCommitLossMarker, false)
	config := directConfig.Copy()
	config.ConnConfig.Host, config.ConnConfig.Port = "127.0.0.1", uint16(proxy.listener.Addr().(*net.TCPAddr).Port)
	config.ConnConfig.TLSConfig, config.ConnConfig.Fallbacks = nil, nil
	config.MaxConns, config.MinConns = 1, 0
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	var proxyRole, proxyCurrent, proxyDB string
	if err := pool.QueryRow(ctx, `select session_user,current_user,current_database()`).Scan(&proxyRole, &proxyCurrent, &proxyDB); err != nil || proxyRole != role || proxyCurrent != role || proxyDB != database {
		t.Fatalf("proxied identity mismatch: %v", err)
	}
	app, _, _, _, replayRepository, comparisonService, preparer := makeApp(pool)
	server := httptest.NewServer(centerhttp.RequireSession(authService, scopes)(handlers.RecordsWithOptions(app, handlers.RecordHandlerOptions{RevisionPublicationReplay: replayRepository, EvidencePreparer: preparer, ComparisonSave: comparisonService})))
	defer server.Close()
	const key = "draft-http-commit-loss"
	requestFields := map[string]any{"draft_id": draftID, "draft_etag": draft.ETag.String(), "base_revision_id": seed.RevisionID, "lock_version": seed.LockVersion, "authorization_epoch": seed.AuthorizationEpoch}
	if withEvidence {
		requestFields["evidence_items"] = []map[string]string{{"capture_intent_id": intentID}}
	}
	if withComparison {
		requestFields["comparison_intent"] = comparisonIntent.Token
	}
	body, err := json.Marshal(requestFields)
	if err != nil {
		t.Fatal(err)
	}
	postTo := func(server *httptest.Server, data []byte, cookie, requestKey string) (int, []byte) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/api/records/"+seed.RecordID+"/revisions", bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", requestKey)
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: cookie})
		response, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		content, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		return response.StatusCode, content
	}
	postWithKey := func(data []byte, cookie, requestKey string) (int, []byte) {
		return postTo(server, data, cookie, requestKey)
	}
	postAs := func(data []byte, cookie string) (int, []byte) { return postWithKey(data, cookie, key) }
	post := func(data []byte) (int, []byte) { return postAs(data, sessionID) }
	status, response := post(body)
	observed := proxy.snapshot()
	if !observed.dropped || observed.droppedID == 0 || len(observed.queries[draftCommitLossMarker]) != 1 || observed.queries[draftCommitLossMarker][0] != observed.droppedID {
		t.Fatalf("expected exactly one publication COMMIT acknowledgement loss: %+v", observed)
	}
	if status != http.StatusInternalServerError {
		t.Fatalf("lost COMMIT acknowledgement response = %d %s, want 500", status, response)
	}

	// Fresh, independent runtime connection bypasses the proxy and establishes
	// durable state before any replay is attempted.
	directConfig.MaxConns, directConfig.MinConns = 1, 0
	direct, err := pgxpool.NewWithConfig(ctx, directConfig)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(direct.Close)
	before := readDraftCommitLossState(t, ctx, direct, seed.RecordID, draftID, key)
	wantHead, wantLock, wantEpoch := seed.RevisionID, int64(seed.LockVersion), int64(seed.AuthorizationEpoch)
	wantRevisions, wantStatus := 1, http.StatusOK
	if !noChange {
		wantHead, wantLock, wantEpoch = "", wantLock+1, wantEpoch+1
		wantRevisions, wantStatus = 2, http.StatusCreated
	}
	if (noChange && before.Head != wantHead) || (!noChange && before.Head == seed.RevisionID) || before.Title != publishedTitle || before.Lock != wantLock || before.Epoch != wantEpoch || before.Revisions != wantRevisions || before.Activities != wantRevisions || before.Outbox != wantRevisions || before.Drafts != 0 || before.Checkpoints != 0 || before.Keys != 1 || before.Status != "completed" || len(before.RequestFingerprint) != 64 || len(before.ResultFingerprint) != 64 {
		t.Fatalf("unexpected committed state: %+v", before)
	}
	var revisionTitle string
	var revisionNo int
	if err := direct.QueryRow(ctx, `select title,revision_no from public.record_revisions where record_id=$1 and revision_id=$2`, seed.RecordID, before.Head).Scan(&revisionTitle, &revisionNo); err != nil || revisionTitle != before.Title || revisionNo != wantRevisions {
		t.Fatalf("durable head revision = %q/%d: %v", revisionTitle, revisionNo, err)
	}
	type evidenceState struct {
		Intents, Snapshots, Links, Payloads                     int
		SnapshotID, RevisionID, SourceID, Authorization, Digest string
	}
	readEvidence := func() evidenceState {
		t.Helper()
		var state evidenceState
		err := direct.QueryRow(ctx, `select
			(select count(*) from public.evidence_capture_intents where intent_id=$1),
			(select count(*) from public.evidence_snapshots where record_id=$2),
			(select count(*) from public.record_revision_evidence where record_id=$2),
			(select count(*) from public.evidence_payloads),
			s.snapshot_id, l.revision_id, s.source_id, s.capture_authorization::text, encode(s.payload_digest,'hex')
			from public.evidence_snapshots s join public.record_revision_evidence l
			  on l.record_id=s.record_id and l.snapshot_id=s.snapshot_id
			where s.record_id=$2 and s.snapshot_id=$3`, intentID, seed.RecordID, snapshotID).Scan(
			&state.Intents, &state.Snapshots, &state.Links, &state.Payloads,
			&state.SnapshotID, &state.RevisionID, &state.SourceID, &state.Authorization, &state.Digest)
		if err != nil {
			t.Fatalf("read committed evidence: %v", err)
		}
		return state
	}
	var evidenceBefore evidenceState
	if withEvidence {
		evidenceBefore = readEvidence()
		if evidenceBefore.Intents != 0 || evidenceBefore.Snapshots != 1 || evidenceBefore.Links != 1 || evidenceBefore.Payloads != 1 || evidenceBefore.SnapshotID != snapshotID || evidenceBefore.RevisionID != before.Head || evidenceBefore.SourceID != monitoringID || evidenceBefore.Authorization == "" || len(evidenceBefore.Digest) != 64 {
			t.Fatalf("published evidence state = %+v", evidenceBefore)
		}
		if _, err := evidenceService.ReadSnapshot(ctx, evidence.ReadSnapshotRequest{Actor: actor, SnapshotID: snapshotID}); err != nil {
			t.Fatalf("authorize published evidence: %v", err)
		}
	}
	type comparisonState struct {
		Snapshots, Links, Copies, Payloads                                                   int
		ResultID, CopyID, CopySource, ResultRevision, CopyRevision, ResultDigest, CopyDigest string
	}
	readComparison := func() comparisonState {
		t.Helper()
		var state comparisonState
		err := direct.QueryRow(ctx, `select
			(select count(*) from public.evidence_snapshots where record_id=$1),
			(select count(*) from public.record_revision_evidence where record_id=$1),
			(select count(*) from public.evidence_copy_lineage c join public.evidence_snapshots s on s.snapshot_id=c.snapshot_id where s.record_id=$1),
			(select count(*) from public.evidence_payloads),
			result.snapshot_id, copy.snapshot_id, lineage.copied_from_snapshot_id,
			result_link.revision_id, copy_link.revision_id, encode(result.payload_digest,'hex'), encode(copy.payload_digest,'hex')
			from public.evidence_snapshots result
			join public.record_revision_evidence result_link on result_link.record_id=result.record_id and result_link.snapshot_id=result.snapshot_id
			join public.evidence_snapshots copy on copy.record_id=result.record_id and copy.snapshot_id<>result.snapshot_id
			join public.record_revision_evidence copy_link on copy_link.record_id=copy.record_id and copy_link.snapshot_id=copy.snapshot_id
			join public.evidence_copy_lineage lineage on lineage.snapshot_id=copy.snapshot_id
			where result.record_id=$1 and result.kind='comparison.result'`, seed.RecordID).Scan(
			&state.Snapshots, &state.Links, &state.Copies, &state.Payloads,
			&state.ResultID, &state.CopyID, &state.CopySource, &state.ResultRevision, &state.CopyRevision, &state.ResultDigest, &state.CopyDigest)
		if err != nil {
			t.Fatalf("read committed comparison: %v", err)
		}
		return state
	}
	var comparisonBefore comparisonState
	var disabledServer *httptest.Server
	if withComparison {
		comparisonBefore = readComparison()
		if comparisonBefore.Snapshots != 2 || comparisonBefore.Links != 2 || comparisonBefore.Copies != 1 || comparisonBefore.Payloads != 2 || comparisonBefore.ResultID == "" || comparisonBefore.CopyID == "" || comparisonBefore.CopySource != comparisonSourceSnapshot || comparisonBefore.ResultRevision != before.Head || comparisonBefore.CopyRevision != before.Head || len(comparisonBefore.ResultDigest) != 64 || len(comparisonBefore.CopyDigest) != 64 {
			t.Fatalf("committed comparison state = %+v", comparisonBefore)
		}
		if _, err := signer.Verify(comparisonIntent.Token, comparisonNow); err != nil {
			t.Fatalf("comparison token was not initially valid: %v", err)
		}
		disabledServer = httptest.NewServer(centerhttp.RequireSession(authService, scopes)(handlers.RecordsWithOptions(app, handlers.RecordHandlerOptions{RevisionPublicationReplay: replayRepository, EvidencePreparer: preparer})))
		defer disabledServer.Close()
		freshDraft, err := draftRepo.CreateDraft(ctx, records.DraftCreateCommand{DraftID: "rdf_losscomparisonfresh", ProjectID: actor.ProjectID, RecordID: seed.RecordID, BaseRevisionID: before.Head, AuthorID: actor.UserID, Payload: payload("Fresh comparison"), Policy: records.DefaultDraftRetentionPolicy()})
		if err != nil {
			t.Fatalf("create fresh comparison draft: %v", err)
		}
		freshBody, err := json.Marshal(map[string]any{"draft_id": freshDraft.DraftID, "draft_etag": freshDraft.ETag.String(), "base_revision_id": before.Head, "lock_version": before.Lock, "authorization_epoch": before.Epoch, "comparison_intent": comparisonIntent.Token})
		if err != nil {
			t.Fatal(err)
		}
		status, response := postTo(disabledServer, freshBody, sessionID, "draft-loss-disabled-comparison")
		if status != http.StatusNotFound {
			t.Errorf("fresh comparison while disabled = %d %s, want 404", status, response)
		}
		comparisonNow = comparisonIntent.ExpiresAt.Add(time.Second)
		if _, err := signer.Verify(comparisonIntent.Token, comparisonNow); !errors.Is(err, evidence.ErrComparisonIntentExpired) {
			t.Fatalf("comparison token did not expire: %v", err)
		}
		status, response = postWithKey(freshBody, sessionID, "draft-loss-expired-comparison")
		if status != http.StatusUnprocessableEntity {
			t.Errorf("fresh expired comparison = %d %s, want 422", status, response)
		}
		var retained int
		if err := direct.QueryRow(ctx, `select count(*) from public.record_drafts where draft_id=$1`, freshDraft.DraftID).Scan(&retained); err != nil || retained != 1 {
			t.Fatalf("fresh rejected comparison draft = %d: %v", retained, err)
		}
	}
	status, response = post(body)
	var replay struct {
		RecordID           string `json:"record_id"`
		RevisionID         string `json:"revision_id"`
		RevisionNo         uint64 `json:"revision_no"`
		LockVersion        uint64 `json:"lock_version"`
		AuthorizationEpoch uint64 `json:"authorization_epoch"`
		Created            bool   `json:"created"`
		Replayed           bool   `json:"replayed"`
	}
	if status != wantStatus {
		t.Fatalf("exact HTTP replay = %d %s, want original %d", status, response, wantStatus)
	} else if err := json.Unmarshal(response, &replay); err != nil || replay.RecordID != seed.RecordID || replay.RevisionID != before.Head || replay.RevisionNo != uint64(wantRevisions) || replay.LockVersion != uint64(before.Lock) || replay.AuthorizationEpoch != uint64(before.Epoch) || replay.Created == noChange || !replay.Replayed {
		t.Fatalf("replay result = %+v (%v)", replay, err)
	}
	after := readDraftCommitLossState(t, ctx, direct, seed.RecordID, draftID, key)
	if !reflect.DeepEqual(before, after) {
		t.Errorf("replay changed durable publication: before=%+v after=%+v", before, after)
	}
	if withEvidence {
		if afterEvidence := readEvidence(); !reflect.DeepEqual(evidenceBefore, afterEvidence) {
			t.Errorf("replay changed committed evidence: before=%+v after=%+v", evidenceBefore, afterEvidence)
		}
	}
	if withComparison {
		if afterComparison := readComparison(); !reflect.DeepEqual(comparisonBefore, afterComparison) {
			t.Errorf("expired replay changed comparison: before=%+v after=%+v", comparisonBefore, afterComparison)
		}
		disabledStatus, disabledResponse := postTo(disabledServer, body, sessionID, key)
		if disabledStatus != http.StatusCreated || !bytes.Equal(disabledResponse, response) {
			t.Errorf("expired comparison replay while disabled = %d %s, want original 201 %s", disabledStatus, disabledResponse, response)
		}
		if afterComparison := readComparison(); !reflect.DeepEqual(comparisonBefore, afterComparison) {
			t.Errorf("disabled replay changed comparison: before=%+v after=%+v", comparisonBefore, afterComparison)
		}
		if state := readDraftCommitLossState(t, ctx, direct, seed.RecordID, draftID, key); !reflect.DeepEqual(before, state) {
			t.Errorf("comparison retries changed publication: before=%+v after=%+v", before, state)
		}
	}
	observed = proxy.snapshot()
	if len(observed.queries[draftCommitLossMarker]) != 1 {
		t.Errorf("replay repeated publication cleanup: %v", observed.queries[draftCommitLossMarker])
	}
	if observed.connections <= observed.droppedID {
		t.Errorf("replay did not open a fresh PostgreSQL connection: connections=%d dropped=%d", observed.connections, observed.droppedID)
	}
	if withComparison {
		return
	}
	if withdrawal != "" {
		sessionActor := func() recordauth.ActorScope {
			t.Helper()
			user, err := authService.UserBySession(ctx, sessionID)
			if err != nil || user.UserID != actor.UserID || user.Role != auth.RoleAdmin || user.DisabledAt != nil {
				t.Fatalf("original session is no longer authenticated: %+v %v", user, err)
			}
			groups, err := scopes.ListActorGroupIDs(ctx, actor.ProjectID, user.UserID)
			if err != nil {
				t.Fatal(err)
			}
			currentActor, err := recordauth.NormalizeActorScope(recordauth.ActorScope{UserID: user.UserID, Role: recordauth.RoleProjectAdmin, ProjectID: actor.ProjectID, GroupIDs: groups})
			if err != nil || currentActor.CanonicalHash() != actor.CanonicalHash() {
				t.Fatalf("original actor fingerprint changed: %+v %v", currentActor, err)
			}
			return currentActor
		}
		sessionActor()
		if _, err := directApp.GetRecord(ctx, records.RecordGetRequest{Actor: actor, RecordID: seed.RecordID}); err != nil {
			t.Fatalf("original actor could not read before withdrawal: %v", err)
		}
		if withdrawal == "visibility" {
			const group = "rag_lossother"
			if _, err := fixture.Runtime.Exec(ctx, `insert into public.record_access_groups(group_id,display_name) values($1,'Other reader')`, group); err != nil {
				t.Fatalf("create other reader group: %v", err)
			}
			if _, err := fixture.Runtime.Exec(ctx, `insert into public.record_access_group_members(group_id,user_id) values($1,$2)`, group, "usr_bbbbbbbbbbbbbbbbbbbbbbbb"); err != nil {
				t.Fatalf("grant other reader group: %v", err)
			}
			other, err := recordauth.NormalizeActorScope(recordauth.ActorScope{UserID: "usr_bbbbbbbbbbbbbbbbbbbbbbbb", Role: recordauth.RoleProjectAdmin, ProjectID: actor.ProjectID, GroupIDs: []string{group}})
			if err != nil {
				t.Fatal(err)
			}
			restricted, err := recordauth.NormalizeVisibilityScope(recordauth.VisibilityScope{Version: recordauth.VisibilityScopeVersionV1, Kind: recordauth.VisibilityKindRestricted, ProjectID: actor.ProjectID, PolicyVersion: recordauth.PolicyVersionV1, PolicyRevision: 1, AllowedGroupIDs: []string{group}})
			if err != nil {
				t.Fatal(err)
			}
			later, err := revisions.SaveRevision(ctx, records.RevisionSaveRequest{
				Actor: other, RecordID: seed.RecordID, BaseRevisionID: before.Head, LockVersion: uint64(before.Lock), AuthorizationEpoch: uint64(before.Epoch),
				Values:            records.CompleteRevisionValues{Title: "Read authority withdrawn", BodyMarkdown: "restricted", MarkdownDialectVersion: records.MarkdownDialectVersionV1, RecordType: records.RecordTypeNote, ImpactLevel: "informational", VisibilityScope: restricted},
				SubjectReferences: []records.SubjectReference{importDestinationReference(records.SubjectKindVPS, subject.VPSID)}, EvidencePreparation: preparation,
				ActivityKind: records.DomainActivityRecordRevised, IdempotencyKey: "draft-loss-withdraw", IdempotencyOwnerID: "draft-loss-withdraw", OwnerLeaseDuration: time.Minute, IdempotencyTTL: time.Hour, OutboxTTL: time.Hour,
			})
			if err != nil || !later.Created {
				t.Fatalf("withdraw current visibility: %+v %v", later, err)
			}
		} else {
			fixture.SeedCommittedRecordDeletionFence(t, ctx, seed.RecordID, before.Head, before.Lock, before.Epoch)
		}
		sessionActor()
		_, readErr := directApp.GetRecord(ctx, records.RecordGetRequest{Actor: actor, RecordID: seed.RecordID})
		wantReadErr := recordauth.ErrDenied
		if withdrawal == "fence" {
			wantReadErr = records.ErrRecordDeletionReserved
		}
		if !errors.Is(readErr, wantReadErr) {
			t.Fatalf("%s current read error = %v, want %v", withdrawal, readErr, wantReadErr)
		}
		withdrawn := readDraftCommitLossState(t, ctx, direct, seed.RecordID, draftID, key)
		status, response = post(body)
		if status != http.StatusNotFound {
			t.Errorf("%s replay = %d %s, want opaque 404", withdrawal, status, response)
		}
		if after := readDraftCommitLossState(t, ctx, direct, seed.RecordID, draftID, key); !reflect.DeepEqual(withdrawn, after) {
			t.Errorf("%s replay changed durable publication: before=%+v after=%+v", withdrawal, withdrawn, after)
		}
		if observed := proxy.snapshot(); len(observed.queries[draftCommitLossMarker]) != 1 {
			t.Errorf("%s replay repeated publication cleanup: %v", withdrawal, observed.queries[draftCommitLossMarker])
		}
		return
	}
	// None of these changed references or request preconditions may reuse the
	// completed response, even when the original draft has already been removed.
	for _, changed := range []struct {
		name, field string
		value       any
	}{
		{"malformed draft", "draft_id", "not-a-draft"},
		{"different draft", "draft_id", "rdf_commitlossdifferent"},
		{"malformed etag", "draft_etag", "invalid"},
		{"changed etag", "draft_etag", staleETag},
		{"changed base", "base_revision_id", "rrv_different"},
		{"changed lock", "lock_version", seed.LockVersion + 1},
		{"changed epoch", "authorization_epoch", seed.AuthorizationEpoch + 1},
		{"changed evidence", "evidence_items", []map[string]string{{"existing_snapshot_id": "evs_httpcontract"}}},
		{"changed comparison", "comparison_intent", "different-intent"},
	} {
		mutated := make(map[string]any, len(requestFields)+1)
		for field, value := range requestFields {
			mutated[field] = value
		}
		mutated[changed.field] = changed.value
		data, err := json.Marshal(mutated)
		if err != nil {
			t.Fatal(err)
		}
		status, response := post(data)
		if status < 400 || status >= 500 {
			t.Errorf("%s under completed key = %d %s, want a client rejection", changed.name, status, response)
		}
	}
	status, response = postAs(body, otherSessionID)
	if status != http.StatusNotFound && status != http.StatusForbidden {
		t.Errorf("different authenticated actor received %d %s, want authorization rejection", status, response)
	}
	if state := readDraftCommitLossState(t, ctx, direct, seed.RecordID, draftID, key); !reflect.DeepEqual(before, state) {
		t.Errorf("changed requests or actor changed committed publication: before=%+v after=%+v", before, state)
	}
	if withEvidence {
		if afterEvidence := readEvidence(); !reflect.DeepEqual(evidenceBefore, afterEvidence) {
			t.Errorf("changed requests or actor changed evidence: before=%+v after=%+v", evidenceBefore, afterEvidence)
		}
		return
	}
	// A different live draft and ETag under the same key must never be mistaken
	// for the completed request, even though the original draft no longer exists.
	other, err := draftRepo.CreateDraft(ctx, records.DraftCreateCommand{DraftID: "rdf_commitlossother", ProjectID: actor.ProjectID, RecordID: seed.RecordID, BaseRevisionID: before.Head, AuthorID: actor.UserID, Payload: payload("Different draft"), Policy: records.DefaultDraftRetentionPolicy()})
	if err != nil {
		t.Fatalf("create different draft: %v", err)
	}
	otherBody, err := json.Marshal(map[string]any{"draft_id": other.DraftID, "draft_etag": other.ETag.String(), "base_revision_id": before.Head, "lock_version": before.Lock, "authorization_epoch": before.Epoch})
	if err != nil {
		t.Fatal(err)
	}
	status, response = post(otherBody)
	if status != http.StatusConflict {
		t.Errorf("different draft with completed key = %d %s, want 409", status, response)
	}
	if state := readDraftCommitLossState(t, ctx, direct, seed.RecordID, draftID, key); !reflect.DeepEqual(before, state) {
		t.Errorf("different draft changed committed publication: before=%+v after=%+v", before, state)
	}
	var retained int
	if err := direct.QueryRow(ctx, `select count(*) from public.record_drafts where draft_id=$1`, other.DraftID).Scan(&retained); err != nil || retained != 1 {
		t.Errorf("different draft was not retained: count=%d error=%v", retained, err)
	}
	if err := draftRepo.DeleteDraft(ctx, records.DraftDeleteCommand{DraftID: other.DraftID, AuthorID: actor.UserID, Reason: records.DraftDeleteDiscarded}); err != nil {
		t.Fatalf("discard different draft: %v", err)
	}
	// A later revision must not alter the recorded response for the original
	// publication, including the no-change case whose result references the old head.
	later, err := revisions.SaveRevision(ctx, records.RevisionSaveRequest{
		Actor: actor, RecordID: seed.RecordID, BaseRevisionID: before.Head,
		LockVersion: uint64(before.Lock), AuthorizationEpoch: uint64(before.Epoch),
		Values:            records.CompleteRevisionValues{Title: "Later head", BodyMarkdown: "later", MarkdownDialectVersion: records.MarkdownDialectVersionV1, RecordType: records.RecordTypeNote, ImpactLevel: "informational", VisibilityScope: visibility},
		SubjectReferences: []records.SubjectReference{importDestinationReference(records.SubjectKindVPS, subject.VPSID)}, EvidencePreparation: preparation,
		ActivityKind: records.DomainActivityRecordRevised, IdempotencyKey: "draft-loss-later", IdempotencyOwnerID: "draft-loss-later", OwnerLeaseDuration: time.Minute, IdempotencyTTL: time.Hour, OutboxTTL: time.Hour,
	})
	if err != nil || !later.Created || later.RevisionID == before.Head {
		t.Fatalf("create later head: %+v %v", later, err)
	}
	laterState := readDraftCommitLossState(t, ctx, direct, seed.RecordID, draftID, key)
	if laterState.Head != later.RevisionID || laterState.Revisions != wantRevisions+1 || laterState.Activities != wantRevisions+1 || laterState.Outbox != wantRevisions+1 {
		t.Fatalf("later head state: %+v", laterState)
	}
	status, response = post(body)
	var laterReplay struct {
		RecordID           string `json:"record_id"`
		RevisionID         string `json:"revision_id"`
		RevisionNo         uint64 `json:"revision_no"`
		LockVersion        uint64 `json:"lock_version"`
		AuthorizationEpoch uint64 `json:"authorization_epoch"`
		Created            bool   `json:"created"`
		Replayed           bool   `json:"replayed"`
	}
	if status != wantStatus {
		t.Errorf("original replay after later head = %d %s, want %d", status, response, wantStatus)
	} else if err := json.Unmarshal(response, &laterReplay); err != nil || laterReplay.RecordID != seed.RecordID || laterReplay.RevisionID != before.Head || laterReplay.RevisionNo != uint64(wantRevisions) || laterReplay.LockVersion != uint64(before.Lock) || laterReplay.AuthorizationEpoch != uint64(before.Epoch) || laterReplay.Created == noChange || !laterReplay.Replayed {
		t.Errorf("original result after later head = %+v (%v)", laterReplay, err)
	}
	if state := readDraftCommitLossState(t, ctx, direct, seed.RecordID, draftID, key); !reflect.DeepEqual(laterState, state) {
		t.Errorf("original replay changed later head: before=%+v after=%+v", laterState, state)
	}

	// Save through the public revision service without an HTTP receipt, as a
	// publication made before transport receipts existed would have been saved.
	const legacyKey = "draft-loss-legacy"
	legacyDraft, err := draftRepo.CreateDraft(ctx, records.DraftCreateCommand{DraftID: "rdf_commitlosslegacy", ProjectID: actor.ProjectID, RecordID: seed.RecordID, BaseRevisionID: later.RevisionID, AuthorID: actor.UserID, Payload: payload("Legacy publication"), Policy: records.DefaultDraftRetentionPolicy()})
	if err != nil {
		t.Fatalf("create legacy draft: %v", err)
	}
	legacy, err := revisions.SaveRevision(ctx, records.RevisionSaveRequest{
		Actor: actor, RecordID: seed.RecordID, BaseRevisionID: later.RevisionID,
		LockVersion: later.LockVersion, AuthorizationEpoch: later.AuthorizationEpoch,
		DraftID: legacyDraft.DraftID, DraftETag: legacyDraft.ETag,
		Values:            records.CompleteRevisionValues{Title: "Legacy publication", BodyMarkdown: "published body", MarkdownDialectVersion: records.MarkdownDialectVersionV1, RecordType: records.RecordTypeNote, ImpactLevel: "informational", VisibilityScope: visibility, SaveReason: "publish"},
		SubjectReferences: []records.SubjectReference{importDestinationReference(records.SubjectKindVPS, subject.VPSID)}, EvidencePreparation: preparation,
		ActivityKind: records.DomainActivityRecordRevised, IdempotencyKey: legacyKey, IdempotencyOwnerID: legacyKey, OwnerLeaseDuration: time.Minute, IdempotencyTTL: time.Hour, OutboxTTL: time.Hour,
	})
	if err != nil || !legacy.Created {
		t.Fatalf("save legacy-shaped publication: %+v %v", legacy, err)
	}
	legacyState := readDraftCommitLossState(t, ctx, direct, seed.RecordID, legacyDraft.DraftID, legacyKey)
	if legacyState.Head != legacy.RevisionID || legacyState.Drafts != 0 || legacyState.Status != "completed" || legacyState.RequestFingerprint != legacyState.ResultFingerprint {
		t.Fatalf("legacy publication state: %+v", legacyState)
	}
	legacyFields := map[string]any{"draft_id": legacyDraft.DraftID, "draft_etag": legacyDraft.ETag.String(), "base_revision_id": later.RevisionID, "lock_version": later.LockVersion, "authorization_epoch": later.AuthorizationEpoch}
	legacyBody, err := json.Marshal(legacyFields)
	if err != nil {
		t.Fatal(err)
	}
	status, response = postWithKey(legacyBody, sessionID, legacyKey)
	var legacyReplay struct {
		RecordID           string `json:"record_id"`
		RevisionID         string `json:"revision_id"`
		RevisionNo         uint64 `json:"revision_no"`
		LockVersion        uint64 `json:"lock_version"`
		AuthorizationEpoch uint64 `json:"authorization_epoch"`
		Created            bool   `json:"created"`
		Replayed           bool   `json:"replayed"`
	}
	if status != http.StatusCreated {
		t.Errorf("legacy HTTP replay = %d %s, want 201", status, response)
	} else if err := json.Unmarshal(response, &legacyReplay); err != nil || legacyReplay.RecordID != legacy.RecordID || legacyReplay.RevisionID != legacy.RevisionID || legacyReplay.RevisionNo != legacy.RevisionNo || legacyReplay.LockVersion != legacy.LockVersion || legacyReplay.AuthorizationEpoch != legacy.AuthorizationEpoch || !legacyReplay.Created || !legacyReplay.Replayed {
		t.Errorf("legacy replay result = %+v (%v)", legacyReplay, err)
	}
	legacyFields["evidence_items"] = []map[string]string{{"existing_snapshot_id": "evs_httpcontract"}}
	changedLegacyBody, err := json.Marshal(legacyFields)
	if err != nil {
		t.Fatal(err)
	}
	status, response = postWithKey(changedLegacyBody, sessionID, legacyKey)
	if status < 400 || status >= 500 {
		t.Errorf("legacy replay with evidence = %d %s, want client rejection", status, response)
	}
	status, response = postWithKey(legacyBody, otherSessionID, legacyKey)
	if status != http.StatusNotFound && status != http.StatusForbidden {
		t.Errorf("legacy replay by another actor = %d %s, want authorization rejection", status, response)
	}
	if state := readDraftCommitLossState(t, ctx, direct, seed.RecordID, legacyDraft.DraftID, legacyKey); !reflect.DeepEqual(legacyState, state) {
		t.Errorf("legacy replay changed committed publication: before=%+v after=%+v", legacyState, state)
	}

	// The first request has missed the receipt and prepared its draft before
	// the second publishes. Rename the subject between the two preparations.
	const overlapKey = "draft-loss-overlap"
	overlapDraft, err := draftRepo.CreateDraft(ctx, records.DraftCreateCommand{DraftID: "rdf_commitlossoverlap", ProjectID: actor.ProjectID, RecordID: seed.RecordID, BaseRevisionID: legacy.RevisionID, AuthorID: actor.UserID, Payload: payload("Overlapping publication"), Policy: records.DefaultDraftRetentionPolicy()})
	if err != nil {
		t.Fatalf("create overlap draft: %v", err)
	}
	overlapBody, err := json.Marshal(map[string]any{"draft_id": overlapDraft.DraftID, "draft_etag": overlapDraft.ETag.String(), "base_revision_id": legacy.RevisionID, "lock_version": legacy.LockVersion, "authorization_epoch": legacy.AuthorizationEpoch})
	if err != nil {
		t.Fatal(err)
	}
	var winnerBody []byte
	var winnerState struct {
		head                          string
		lock, epoch                   int64
		revisions, activities, outbox int
	}
	interleaved := draftPublicationInterleave{Application: directApp, afterPrepare: func(callCtx context.Context) error {
		if _, err := vps.PatchVPSAsset(callCtx, subject.VPSID, vpsassets.PatchInput{DisplayName: vpsassets.PatchString("Draft commit loss renamed")}); err != nil {
			return fmt.Errorf("rename subject: %w", err)
		}
		req, err := http.NewRequestWithContext(callCtx, http.MethodPost, server.URL+"/api/records/"+seed.RecordID+"/revisions", bytes.NewReader(overlapBody))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", overlapKey)
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: sessionID})
		resp, err := server.Client().Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		winnerBody, err = io.ReadAll(resp.Body)
		if err != nil {
			return err
		}
		if resp.StatusCode != http.StatusCreated {
			return fmt.Errorf("overlap winner: %d %s", resp.StatusCode, winnerBody)
		}
		return direct.QueryRow(callCtx, `select r.current_revision_id, r.lock_version, r.authorization_epoch,
			(select count(*) from public.record_revisions where record_id=r.record_id),
			(select count(*) from public.record_domain_activities where record_id=r.record_id),
			(select count(*) from public.record_outbox where subject_kind='record' and subject_id=r.record_id)
			from public.records r where r.record_id=$1`, seed.RecordID).Scan(&winnerState.head, &winnerState.lock, &winnerState.epoch, &winnerState.revisions, &winnerState.activities, &winnerState.outbox)
	}}
	interleavedServer := httptest.NewServer(centerhttp.RequireSession(authService, scopes)(handlers.RecordsWithOptions(interleaved, handlers.RecordHandlerOptions{RevisionPublicationReplay: directRepository})))
	defer interleavedServer.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, interleavedServer.URL+"/api/records/"+seed.RecordID+"/revisions", bytes.NewReader(overlapBody))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", overlapKey)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: sessionID})
	resp, err := interleavedServer.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	overlapResponse, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	var winner, loser struct {
		RecordID           string `json:"record_id"`
		RevisionID         string `json:"revision_id"`
		RevisionNo         uint64 `json:"revision_no"`
		LockVersion        uint64 `json:"lock_version"`
		AuthorizationEpoch uint64 `json:"authorization_epoch"`
		Created            bool   `json:"created"`
		Replayed           bool   `json:"replayed"`
	}
	if err := json.Unmarshal(winnerBody, &winner); err != nil {
		t.Fatalf("decode overlap winner: %v", err)
	}
	if err := json.Unmarshal(overlapResponse, &loser); err != nil {
		t.Fatalf("decode overlap replay: %v", err)
	}
	if resp.StatusCode != http.StatusCreated || !winner.Created || winner.Replayed || !loser.Replayed {
		t.Fatalf("overlap responses: winner=%s replay=%d %s", winnerBody, resp.StatusCode, overlapResponse)
	}
	winner.Replayed = true
	if winner != loser || winner.RevisionID != winnerState.head || int64(winner.LockVersion) != winnerState.lock || int64(winner.AuthorizationEpoch) != winnerState.epoch {
		t.Fatalf("overlap result mismatch: winner=%+v replay=%+v state=%+v", winner, loser, winnerState)
	}
	overlapState := readDraftCommitLossState(t, ctx, direct, seed.RecordID, overlapDraft.DraftID, overlapKey)
	if overlapState.Head != winnerState.head || overlapState.Lock != winnerState.lock || overlapState.Epoch != winnerState.epoch || overlapState.Revisions != winnerState.revisions || overlapState.Activities != winnerState.activities || overlapState.Outbox != winnerState.outbox || overlapState.Drafts != 0 || overlapState.Status != "completed" {
		t.Fatalf("overlap changed durable state: winner=%+v after=%+v", winnerState, overlapState)
	}

	// A lifecycle claim for another record must preserve the ordinary conflict
	// when a live draft is submitted with a different base revision.
	const archiveKey = "draft-loss-unrelated-archive"
	otherAllocation, err := birth.Reserve(ctx, recordbirth.Request{ProjectID: string(actor.ProjectID), ActorID: actor.UserID, ActorScopeDigest: actor.CanonicalHash(), Purpose: recordbirth.PurposeComparison, IdempotencyKey: "draft-loss-other-allocation", RequestFingerprint: sha256.Sum256([]byte("draft-loss-other-allocation"))})
	if err != nil {
		t.Fatal(err)
	}
	otherPreparation, err := evidence.NewRevisionPreparation(otherAllocation.RecordID, evidence.RevisionPreparationValues{})
	if err != nil {
		t.Fatal(err)
	}
	otherRecord, err := revisions.SaveRevision(ctx, records.RevisionSaveRequest{Actor: actor, RecordID: otherAllocation.RecordID, Allocation: &otherAllocation, Values: records.CompleteRevisionValues{Title: "Unrelated lifecycle", BodyMarkdown: "body", MarkdownDialectVersion: records.MarkdownDialectVersionV1, RecordType: records.RecordTypeNote, ImpactLevel: "informational", VisibilityScope: visibility}, SubjectReferences: []records.SubjectReference{importDestinationReference(records.SubjectKindVPS, subject.VPSID)}, EvidencePreparation: otherPreparation, ActivityKind: records.DomainActivityRecordCreated, IdempotencyKey: "draft-loss-other-create", IdempotencyOwnerID: "draft-loss-other-create", OwnerLeaseDuration: time.Minute, IdempotencyTTL: time.Hour, OutboxTTL: time.Hour})
	if err != nil {
		t.Fatalf("create unrelated record: %v", err)
	}
	if _, err := directApp.ChangeLifecycle(ctx, records.RecordLifecycleChangeRequest{Actor: actor, RecordID: otherRecord.RecordID, TargetLifecycle: records.LifecycleArchived, IdempotencyKey: archiveKey}); err != nil {
		t.Fatalf("archive unrelated record: %v", err)
	}
	conflictDraft, err := draftRepo.CreateDraft(ctx, records.DraftCreateCommand{DraftID: "rdf_commitlossconflict", ProjectID: actor.ProjectID, RecordID: seed.RecordID, BaseRevisionID: winner.RevisionID, AuthorID: actor.UserID, Payload: payload("Live conflicting draft"), Policy: records.DefaultDraftRetentionPolicy()})
	if err != nil {
		t.Fatalf("create conflict draft: %v", err)
	}
	conflictBody, err := json.Marshal(map[string]any{"draft_id": conflictDraft.DraftID, "draft_etag": conflictDraft.ETag.String(), "base_revision_id": "rrv_missing", "lock_version": winner.LockVersion, "authorization_epoch": winner.AuthorizationEpoch})
	if err != nil {
		t.Fatal(err)
	}
	freshStatus, freshResponse := postWithKey(conflictBody, sessionID, "draft-loss-fresh-conflict")
	reusedStatus, reusedResponse := postWithKey(conflictBody, sessionID, archiveKey)
	if freshStatus != http.StatusConflict || reusedStatus != freshStatus || !bytes.Equal(freshResponse, reusedResponse) {
		t.Errorf("unrelated lifecycle key changed conflict: fresh=%d %s reused=%d %s", freshStatus, freshResponse, reusedStatus, reusedResponse)
	}
	if state := readDraftCommitLossState(t, ctx, direct, seed.RecordID, overlapDraft.DraftID, overlapKey); !reflect.DeepEqual(overlapState, state) {
		t.Errorf("conflicting requests changed publication: before=%+v after=%+v", overlapState, state)
	}
	if err := direct.QueryRow(ctx, `select count(*) from public.record_drafts where draft_id=$1`, conflictDraft.DraftID).Scan(&retained); err != nil || retained != 1 {
		t.Errorf("conflict draft retained = %d: %v", retained, err)
	}
}
