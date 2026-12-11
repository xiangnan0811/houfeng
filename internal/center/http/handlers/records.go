package handlers

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"houfeng/internal/center/evidence"
	"houfeng/internal/center/http/sessionctx"
	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/recordidentity"
	"houfeng/internal/center/recordmarkdown"
	"houfeng/internal/center/recordplatform"
	"houfeng/internal/center/records"
	"houfeng/internal/center/store"
)

const (
	recordCursorVersion       = uint64(1)
	defaultRecordListLimit    = uint64(50)
	defaultRevisionListLimit  = uint64(50)
	initialVisibilityRevision = uint64(1)
	recordPrivateCacheControl = "private, no-store"
)

type recordHandlerApplication interface {
	GetRecord(context.Context, records.RecordGetRequest) (records.Record, error)
	ListRecords(context.Context, records.RecordListRequest) (records.RecordListResult, error)
	GetRevision(context.Context, records.RecordRevisionGetRequest) (records.RecordRevision, error)
	ListRevisions(context.Context, records.RecordRevisionListRequest) ([]records.RecordRevision, error)
	CreateRecord(context.Context, records.RecordCreateRequest) (records.RevisionCommitResult, error)
	CreateRevision(context.Context, records.RecordRevisionCreateRequest) (records.RevisionCommitResult, error)
	RestoreRevision(context.Context, records.RecordRestoreRequest) (records.RevisionCommitResult, error)
	ChangeLifecycle(context.Context, records.RecordLifecycleChangeRequest) (records.RecordLifecycleResult, error)
	ChangeTrashState(context.Context, records.RecordTrashStateChangeRequest) (records.RecordLifecycleResult, error)
	PreparePublish(context.Context, records.DraftPublishRequest) (records.Draft, error)
}

type RecordHandlerOptions struct {
	Birth                     *recordbirth.Coordinator
	Allocations               recordAllocationRepository
	CreateReplay              recordCreateReplayLookup
	ComparisonReplay          recordComparisonReplayService
	EvidencePreparer          recordEvidencePreparationService
	ComparisonSave            recordComparisonSaveService
	RevisionPublicationReplay recordRevisionPublicationReplay
}

type recordComparisonSaveService interface {
	PrepareComparisonSave(context.Context, evidence.ComparisonSaveRequest) (evidence.ComparisonSavePreparation, error)
}

type recordEvidencePreparationService interface {
	Prepare(context.Context, evidence.ActorScope, evidence.RevisionPreparationRequest) (evidence.RevisionPreparation, error)
}

type recordRevisionPublicationReplay interface {
	ReplayRevisionPublication(context.Context, records.RevisionPublicationBinding) (records.RevisionCommitResult, bool, error)
}

// publicationPreparationResponse holds a preparation failure until the
// one permitted completed-publication recheck has finished.
type publicationPreparationResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (response *publicationPreparationResponse) Header() http.Header { return response.header }
func (response *publicationPreparationResponse) WriteHeader(status int) {
	if response.status == 0 {
		response.status = status
	}
}
func (response *publicationPreparationResponse) Write(body []byte) (int, error) {
	if response.status == 0 {
		response.status = http.StatusOK
	}
	return response.body.Write(body)
}
func (response *publicationPreparationResponse) flush(w http.ResponseWriter) {
	for key, values := range response.header {
		w.Header()[key] = values
	}
	w.WriteHeader(response.status)
	_, _ = w.Write(response.body.Bytes())
}

func writeRevisionPublicationReplay(w http.ResponseWriter, request *http.Request, options RecordHandlerOptions, binding records.RevisionPublicationBinding) bool {
	if options.RevisionPublicationReplay == nil || binding.Validate() != nil {
		return false
	}
	result, found, err := options.RevisionPublicationReplay.ReplayRevisionPublication(request.Context(), binding)
	if err != nil {
		writeRecordsApplicationError(w, err)
		return true
	}
	if !found {
		return false
	}
	status := http.StatusOK
	if result.Created {
		status = http.StatusCreated
	}
	writeJSON(w, status, newRecordMutationResponse(result))
	return true
}

func recheckPublicationAfterMutationError(err error) bool {
	return errors.Is(err, records.ErrDraftNotFound) || errors.Is(err, records.ErrDraftConflict) ||
		errors.Is(err, records.ErrDraftRevisionConflict) || errors.Is(err, records.ErrRecordRevisionConflict) || errors.Is(err, recordplatform.ErrIdempotencyKeyReused) ||
		errors.Is(err, evidence.ErrCaptureIntentUnavailable) || errors.Is(err, evidence.ErrPreviewStale) ||
		errors.Is(err, evidence.ErrInvalidPreparedCapture) || errors.Is(err, evidence.ErrInvalidCaptureIntentBinding) ||
		errors.Is(err, evidence.ErrComparisonIntentStale) || errors.Is(err, evidence.ErrComparisonIntentUnavailable)
}

func Records(application recordHandlerApplication) http.Handler {
	return RecordsWithOptions(application, RecordHandlerOptions{})
}

func RecordsWithOptions(application recordHandlerApplication, options RecordHandlerOptions) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		w.Header().Set("Cache-Control", recordPrivateCacheControl)
		actor, ok := sessionctx.ActorScopeFromContext(request.Context())
		if !ok {
			writeRecordError(w, http.StatusServiceUnavailable, "authorization_unavailable", "authorization unavailable", nil)
			return
		}
		if application == nil {
			writeRecordError(w, http.StatusServiceUnavailable, "record_service_unavailable", "record service unavailable", nil)
			return
		}

		if request.URL.Path == "/api/records/allocations" {
			handleRecordAllocations(w, request, actor, options)
			return
		}
		if request.URL.Path == "/api/records" {
			handleRecordsCollection(w, request, actor, application, options)
			return
		}
		handleRecordSubtree(w, request, actor, application, options)
	})
}

func handleRecordsCollection(
	w http.ResponseWriter,
	request *http.Request,
	actor recordauth.ActorScope,
	application recordHandlerApplication,
	options RecordHandlerOptions,
) {
	switch request.Method {
	case http.MethodGet:
		listRequest, err := recordListRequestFromHTTP(request, actor)
		if errors.Is(err, errRecordListFilterRetired) {
			writeRecordError(w, http.StatusBadRequest, "filter_retired",
				"record filtering moved to /api/records/search", nil)
			return
		}
		if err != nil {
			writeRecordError(w, http.StatusBadRequest, "cursor_invalid", "invalid record cursor or query", nil)
			return
		}
		result, err := application.ListRecords(request.Context(), listRequest)
		if err != nil {
			writeRecordsApplicationError(w, err)
			return
		}
		response := recordListResponse{Items: make([]recordResponse, 0, len(result.Records))}
		for _, record := range result.Records {
			response.Items = append(response.Items, newRecordResponse(record))
		}
		if result.NextCursor != nil {
			encoded, err := encodeRecordCursor(*result.NextCursor)
			if err != nil {
				writeRecordError(w, http.StatusInternalServerError, "internal_error", "internal server error", nil)
				return
			}
			response.NextCursor = encoded
		}
		writeJSON(w, http.StatusOK, response)
	case http.MethodPost:
		idempotencyKey, ok := recordIdempotencyKey(request)
		if !ok {
			writeRecordError(w, http.StatusBadRequest, "invalid_request", "Idempotency-Key is required", nil)
			return
		}
		var input recordPublishRequest
		if !decodeRecordsRequestJSON(w, request, &input) {
			return
		}
		allocation, ok := prepareRecordCreatePublication(w, request, actor, application, options, input, idempotencyKey)
		if !ok {
			return
		}
		draft, etag, values, references, ok := prepareRecordDraftForPublish(w, request, actor, application, input)
		if !ok {
			return
		}
		if draft.RecordID != "" || draft.BaseRevisionID != "" {
			writeRecordsApplicationError(w, records.ErrDraftRevisionConflict)
			return
		}
		recordID := allocation.RecordID
		evidencePreparation, ok := prepareRecordEvidenceOrComparison(
			w, request, actor, options, recordID, input,
		)
		if !ok {
			return
		}
		result, err := application.CreateRecord(request.Context(), records.RecordCreateRequest{
			Actor:               actor,
			Allocation:          &allocation,
			RecordID:            recordID,
			DraftID:             draft.DraftID,
			DraftETag:           etag,
			Values:              values,
			SubjectReferences:   references,
			EvidencePreparation: evidencePreparation,
			IdempotencyKey:      idempotencyKey,
		})
		if err != nil {
			writeRecordsApplicationError(w, err)
			return
		}
		status := http.StatusOK
		if result.Created {
			status = http.StatusCreated
		}
		writeJSON(w, status, newRecordMutationResponse(result))
	default:
		writeRecordError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed", nil)
	}
}

func handleRecordSubtree(
	w http.ResponseWriter,
	request *http.Request,
	actor recordauth.ActorScope,
	application recordHandlerApplication,
	options RecordHandlerOptions,
) {
	segments, ok := recordPathSegments(request.URL.Path)
	if !ok {
		writeRecordNotFound(w)
		return
	}
	recordID := segments[0]
	switch {
	case len(segments) == 1:
		if request.Method != http.MethodGet {
			writeRecordError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed", nil)
			return
		}
		record, err := application.GetRecord(request.Context(), records.RecordGetRequest{Actor: actor, RecordID: recordID})
		if err != nil {
			writeRecordsApplicationError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, newRecordResponse(record))
	case len(segments) == 2 && segments[1] == "revisions":
		handleRecordRevisions(w, request, actor, application, options, recordID)
	case len(segments) == 3 && segments[1] == "revisions" && validRevisionTransportID(segments[2]):
		if request.Method != http.MethodGet {
			writeRecordError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed", nil)
			return
		}
		revision, err := application.GetRevision(request.Context(), records.RecordRevisionGetRequest{
			Actor: actor, RecordID: recordID, RevisionID: segments[2],
		})
		if err != nil {
			writeRecordsApplicationError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, newRecordRevisionResponse(revision))
	case len(segments) == 4 && segments[1] == "revisions" && validRevisionTransportID(segments[2]) && segments[3] == "restore":
		handleRecordRevisionRestore(w, request, actor, application, options, recordID, segments[2])
	case len(segments) == 2 && (segments[1] == "archive" || segments[1] == "restore"):
		handleRecordLifecycle(w, request, actor, application, recordID, segments[1])
	case len(segments) == 2 && (segments[1] == "trash" || segments[1] == "restore-from-trash"):
		handleRecordTrashState(w, request, actor, application, recordID, segments[1])
	default:
		writeRecordNotFound(w)
	}
}

func handleRecordRevisions(
	w http.ResponseWriter,
	request *http.Request,
	actor recordauth.ActorScope,
	application recordHandlerApplication,
	options RecordHandlerOptions,
	recordID string,
) {
	switch request.Method {
	case http.MethodGet:
		limit, ok := boundedUintQuery(request, "limit", defaultRevisionListLimit, 200)
		if !ok {
			writeRecordError(w, http.StatusBadRequest, "invalid_request", "invalid revision limit", nil)
			return
		}
		revisions, err := application.ListRevisions(request.Context(), records.RecordRevisionListRequest{
			Actor: actor, RecordID: recordID, Limit: limit,
		})
		if err != nil {
			writeRecordsApplicationError(w, err)
			return
		}
		response := recordRevisionListResponse{Items: make([]recordRevisionResponse, 0, len(revisions))}
		for _, revision := range revisions {
			response.Items = append(response.Items, newRecordRevisionResponse(revision))
		}
		writeJSON(w, http.StatusOK, response)
	case http.MethodPost:
		idempotencyKey, ok := recordIdempotencyKey(request)
		if !ok {
			writeRecordError(w, http.StatusBadRequest, "invalid_request", "Idempotency-Key is required", nil)
			return
		}
		var input recordRevisionPublishRequest
		if !decodeRecordsRequestJSON(w, request, &input) {
			return
		}
		etag, etagErr := records.ParseDraftETag(input.DraftETag)
		binding := records.RevisionPublicationBinding{Actor: actor, RecordID: recordID, IdempotencyKey: idempotencyKey, BaseRevisionID: input.BaseRevisionID, LockVersion: input.LockVersion, AuthorizationEpoch: input.AuthorizationEpoch, DraftID: input.DraftID, DraftETag: etag, ComparisonIntent: input.ComparisonIntent}
		for _, item := range input.EvidenceItems {
			binding.EvidenceItems = append(binding.EvidenceItems, records.RevisionPublicationEvidenceItem{CaptureIntentID: item.CaptureIntentID, ExistingSnapshotID: item.ExistingSnapshotID})
		}
		if etagErr == nil && writeRevisionPublicationReplay(w, request, options, binding) {
			return
		}
		failure := &publicationPreparationResponse{header: make(http.Header)}
		draft, etag, values, references, ok := prepareRecordDraftForPublish(failure, request, actor, application, input.recordPublishRequest)
		if !ok {
			if etagErr == nil && writeRevisionPublicationReplay(w, request, options, binding) {
				return
			}
			failure.flush(w)
			return
		}
		if draft.RecordID != recordID || draft.BaseRevisionID != input.BaseRevisionID || input.LockVersion == 0 || input.AuthorizationEpoch == 0 {
			if etagErr == nil && writeRevisionPublicationReplay(w, request, options, binding) {
				return
			}
			writeRecordsApplicationError(w, records.ErrDraftRevisionConflict)
			return
		}
		evidencePreparation, ok := prepareRecordEvidenceOrComparison(failure, request, actor, options, recordID, input.recordPublishRequest)
		if !ok {
			if etagErr == nil && writeRevisionPublicationReplay(w, request, options, binding) {
				return
			}
			failure.flush(w)
			return
		}
		result, err := application.CreateRevision(request.Context(), records.RecordRevisionCreateRequest{
			Actor: actor, RecordID: recordID, BaseRevisionID: input.BaseRevisionID,
			LockVersion: input.LockVersion, AuthorizationEpoch: input.AuthorizationEpoch,
			DraftID: draft.DraftID, DraftETag: etag, Values: values, SubjectReferences: references,
			EvidencePreparation: evidencePreparation, IdempotencyKey: idempotencyKey,
			PublicationBinding: &binding,
		})
		if err != nil {
			if etagErr == nil && recheckPublicationAfterMutationError(err) && writeRevisionPublicationReplay(w, request, options, binding) {
				return
			}
			writeRecordsApplicationError(w, err)
			return
		}
		status := http.StatusOK
		if result.Created {
			status = http.StatusCreated
		}
		writeJSON(w, status, newRecordMutationResponse(result))
	default:
		writeRecordError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed", nil)
	}
}

func handleRecordRevisionRestore(
	w http.ResponseWriter,
	request *http.Request,
	actor recordauth.ActorScope,
	application recordHandlerApplication,
	options RecordHandlerOptions,
	recordID string,
	revisionID string,
) {
	if request.Method != http.MethodPost {
		writeRecordError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed", nil)
		return
	}
	idempotencyKey, ok := recordIdempotencyKey(request)
	if !ok {
		writeRecordError(w, http.StatusBadRequest, "invalid_request", "Idempotency-Key is required", nil)
		return
	}
	var input recordRestoreRequest
	if !decodeRecordsRequestJSON(w, request, &input) {
		return
	}
	historical, err := application.GetRevision(request.Context(), records.RecordRevisionGetRequest{
		Actor: actor, RecordID: recordID, RevisionID: revisionID,
	})
	if err != nil {
		writeRecordsApplicationError(w, err)
		return
	}
	historicalSnapshotIDs := historical.Input.EvidenceSnapshotIDs()
	evidenceItems := make([]recordEvidenceItemInput, 0, len(historicalSnapshotIDs))
	for _, snapshotID := range historicalSnapshotIDs {
		evidenceItems = append(evidenceItems, recordEvidenceItemInput{ExistingSnapshotID: snapshotID})
	}
	evidencePreparation, ok := prepareRecordEvidence(
		w, request, actor, options.EvidencePreparer, recordID, "", evidenceItems,
	)
	if !ok {
		return
	}
	result, err := application.RestoreRevision(request.Context(), records.RecordRestoreRequest{
		Actor: actor, RecordID: recordID, RevisionID: revisionID,
		SaveReason: input.SaveReason, EvidencePreparation: evidencePreparation, IdempotencyKey: idempotencyKey,
	})
	if err != nil {
		writeRecordsApplicationError(w, err)
		return
	}
	status := http.StatusOK
	if result.Created {
		status = http.StatusCreated
	}
	writeJSON(w, status, newRecordMutationResponse(result))
}

func handleRecordLifecycle(
	w http.ResponseWriter,
	request *http.Request,
	actor recordauth.ActorScope,
	application recordHandlerApplication,
	recordID string,
	action string,
) {
	if request.Method != http.MethodPost {
		writeRecordError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed", nil)
		return
	}
	idempotencyKey, ok := recordIdempotencyKey(request)
	if !ok {
		writeRecordError(w, http.StatusBadRequest, "invalid_request", "Idempotency-Key is required", nil)
		return
	}
	target := records.LifecycleArchived
	if action == "restore" {
		target = records.LifecycleActive
	}
	result, err := application.ChangeLifecycle(request.Context(), records.RecordLifecycleChangeRequest{
		Actor: actor, RecordID: recordID, TargetLifecycle: target, IdempotencyKey: idempotencyKey,
	})
	if err != nil {
		writeRecordsApplicationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, newRecordLifecycleResponse(result))
}

func handleRecordTrashState(
	w http.ResponseWriter,
	request *http.Request,
	actor recordauth.ActorScope,
	application recordHandlerApplication,
	recordID string,
	action string,
) {
	if request.Method != http.MethodPost {
		writeRecordError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed", nil)
		return
	}
	idempotencyKey, ok := recordIdempotencyKey(request)
	key := recordplatform.IdempotencyKey{
		ProjectID: recordplatform.ProjectID(actor.ProjectID), OperationKind: recordplatform.OperationKindRecordUpdate,
		Key: idempotencyKey,
	}
	if !ok || key.Validate() != nil {
		writeRecordError(w, http.StatusBadRequest, "invalid_request", "Idempotency-Key is required", nil)
		return
	}
	var input recordTrashStateRequest
	if !decodeRecordsRequestJSON(w, request, &input) {
		return
	}
	if !validRevisionTransportID(input.CurrentRevisionID) || input.LockVersion == 0 || input.AuthorizationEpoch == 0 {
		writeRecordError(w, http.StatusBadRequest, "invalid_request", "invalid record version", nil)
		return
	}
	target := records.LifecycleTrashed
	if action == "restore-from-trash" {
		target = records.LifecycleActive
	}
	result, err := application.ChangeTrashState(request.Context(), records.RecordTrashStateChangeRequest{
		Actor: actor, RecordID: recordID, CurrentRevisionID: input.CurrentRevisionID,
		LockVersion: input.LockVersion, AuthorizationEpoch: input.AuthorizationEpoch,
		TargetLifecycle: target, IdempotencyKey: idempotencyKey,
	})
	if err != nil {
		writeRecordsApplicationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, newRecordLifecycleResponse(result))
}

type recordPublishRequest struct {
	Allocation       *recordAllocationResponse `json:"allocation,omitempty"`
	RecordID         string                    `json:"record_id,omitempty"`
	DraftID          string                    `json:"draft_id"`
	DraftETag        string                    `json:"draft_etag"`
	EvidenceItems    []recordEvidenceItemInput `json:"evidence_items,omitempty"`
	ComparisonIntent string                    `json:"comparison_intent,omitempty"`
}

type recordEvidenceItemInput struct {
	CaptureIntentID    string `json:"capture_intent_id,omitempty"`
	ExistingSnapshotID string `json:"existing_snapshot_id,omitempty"`
}

type recordRevisionPublishRequest struct {
	recordPublishRequest
	BaseRevisionID     string `json:"base_revision_id"`
	LockVersion        uint64 `json:"lock_version"`
	AuthorizationEpoch uint64 `json:"authorization_epoch"`
}

func (input *recordRevisionPublishRequest) UnmarshalJSON(data []byte) error {
	type revisionPublishAlias struct {
		DraftID            string                    `json:"draft_id"`
		DraftETag          string                    `json:"draft_etag"`
		BaseRevisionID     string                    `json:"base_revision_id"`
		LockVersion        uint64                    `json:"lock_version"`
		AuthorizationEpoch uint64                    `json:"authorization_epoch"`
		EvidenceItems      []recordEvidenceItemInput `json:"evidence_items,omitempty"`
		ComparisonIntent   string                    `json:"comparison_intent,omitempty"`
	}
	var decoded revisionPublishAlias
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&decoded); err != nil {
		return err
	}
	input.recordPublishRequest = recordPublishRequest{
		DraftID: decoded.DraftID, DraftETag: decoded.DraftETag,
		EvidenceItems:    append([]recordEvidenceItemInput(nil), decoded.EvidenceItems...),
		ComparisonIntent: decoded.ComparisonIntent,
	}
	input.BaseRevisionID = decoded.BaseRevisionID
	input.LockVersion = decoded.LockVersion
	input.AuthorizationEpoch = decoded.AuthorizationEpoch
	return nil
}

func prepareRecordEvidenceOrComparison(
	w http.ResponseWriter,
	request *http.Request,
	actor recordauth.ActorScope,
	options RecordHandlerOptions,
	recordID string,
	input recordPublishRequest,
) (evidence.RevisionPreparation, bool) {
	allocationID := ""
	if input.Allocation != nil {
		allocationID = input.Allocation.AllocationID
	}
	if input.ComparisonIntent != "" {
		if len(input.EvidenceItems) != 0 {
			writeRecordError(w, http.StatusBadRequest, "invalid_request", "comparison save cannot include client evidence items", nil)
			return evidence.RevisionPreparation{}, false
		}
		if nilEvidenceHandlerDependency(options.ComparisonSave) {
			writeRecordNotFound(w)
			return evidence.RevisionPreparation{}, false
		}
		saveRequest := evidence.ComparisonSaveRequest{
			Actor: actor, RecordID: recordID, Token: input.ComparisonIntent,
			AllocationID: allocationID,
		}
		plan, err := options.ComparisonSave.PrepareComparisonSave(request.Context(), saveRequest)
		// A completed-key peek does not authorize expired comparison work.
		if err != nil {
			writeRecordsApplicationError(w, err)
			return evidence.RevisionPreparation{}, false
		}
		prepared, err := evidence.NewRevisionPreparationFromComparisonSave(recordID, plan)
		if err != nil {
			writeRecordInternalError(w)
			return evidence.RevisionPreparation{}, false
		}
		return prepared, true
	}
	return prepareRecordEvidence(w, request, actor, options.EvidencePreparer, recordID, allocationID, input.EvidenceItems)
}

func prepareRecordEvidence(
	w http.ResponseWriter,
	request *http.Request,
	actor recordauth.ActorScope,
	preparer recordEvidencePreparationService,
	recordID string,
	allocationID string,
	inputs []recordEvidenceItemInput,
) (evidence.RevisionPreparation, bool) {
	items := make([]evidence.RevisionPreparationItem, 0, len(inputs))
	for _, input := range inputs {
		hasIntent := input.CaptureIntentID != ""
		hasSnapshot := input.ExistingSnapshotID != ""
		if hasIntent == hasSnapshot || (hasIntent && !evidence.ValidCaptureIntentID(input.CaptureIntentID)) ||
			(hasSnapshot && !evidence.ValidSnapshotID(input.ExistingSnapshotID)) {
			writeRecordError(w, http.StatusBadRequest, "invalid_request", "invalid evidence reference", nil)
			return evidence.RevisionPreparation{}, false
		}
		items = append(items, evidence.RevisionPreparationItem{
			CaptureIntentID: input.CaptureIntentID, ExistingSnapshotID: input.ExistingSnapshotID,
		})
	}
	if nilEvidenceHandlerDependency(preparer) {
		if len(items) != 0 {
			writeRecordError(w, http.StatusServiceUnavailable, "record_service_unavailable", "record service unavailable", nil)
			return evidence.RevisionPreparation{}, false
		}
		prepared, err := evidence.NewRevisionPreparation(recordID, evidence.RevisionPreparationValues{})
		if err != nil {
			writeRecordInternalError(w)
			return evidence.RevisionPreparation{}, false
		}
		return prepared, true
	}
	prepared, err := preparer.Prepare(request.Context(), actor, evidence.RevisionPreparationRequest{
		RecordID: recordID, Items: items,
		AllocationID: allocationID,
	})
	if err != nil {
		writeRecordsApplicationError(w, err)
		return evidence.RevisionPreparation{}, false
	}
	if err := prepared.ValidateForRecord(recordID); err != nil {
		writeRecordInternalError(w)
		return evidence.RevisionPreparation{}, false
	}
	preparedSnapshotIDs := prepared.SnapshotIDs()
	if len(preparedSnapshotIDs) != len(items) {
		writeRecordInternalError(w)
		return evidence.RevisionPreparation{}, false
	}
	for index, input := range inputs {
		if input.ExistingSnapshotID != "" && preparedSnapshotIDs[index] != input.ExistingSnapshotID {
			writeRecordInternalError(w)
			return evidence.RevisionPreparation{}, false
		}
	}
	return prepared, true
}

type recordRestoreRequest struct {
	SaveReason string `json:"save_reason"`
}

type recordTrashStateRequest struct {
	CurrentRevisionID  string `json:"current_revision_id"`
	LockVersion        uint64 `json:"lock_version"`
	AuthorizationEpoch uint64 `json:"authorization_epoch"`
}

type recordDraftPayloadInput struct {
	Title                  string                         `json:"title"`
	BodyMarkdown           string                         `json:"body_markdown"`
	MarkdownDialectVersion records.MarkdownDialectVersion `json:"markdown_dialect_version"`
	RecordType             records.RecordType             `json:"record_type"`
	BusinessStatus         records.BusinessStatus         `json:"business_status"`
	ImpactLevel            records.ImpactLevel            `json:"impact_level"`
	OccurredAt             *time.Time                     `json:"occurred_at,omitempty"`
	CompletedAt            *time.Time                     `json:"completed_at,omitempty"`
	Visibility             recordVisibilityInput          `json:"visibility"`
	Subjects               []recordSubjectReferenceInput  `json:"subjects"`
	Tags                   []string                       `json:"tags"`
	OwnerID                string                         `json:"owner_id"`
	ParticipantIDs         []string                       `json:"participant_ids"`
	AttachmentIDs          []string                       `json:"attachment_ids"`
	FollowUpAt             *time.Time                     `json:"follow_up_at,omitempty"`
	Template               *recordTemplateInput           `json:"template,omitempty"`
	SaveReason             string                         `json:"save_reason"`
}

type recordVisibilityInput struct {
	Kind            recordauth.VisibilityKind `json:"kind"`
	AllowedRoles    []recordauth.Role         `json:"allowed_roles"`
	AllowedGroupIDs []string                  `json:"allowed_group_ids"`
}

type recordSubjectReferenceInput struct {
	RegistryVersion uint64               `json:"registry_version"`
	Kind            records.SubjectKind  `json:"kind"`
	Role            records.RelationRole `json:"role"`
	SourceID        string               `json:"source_id"`
	Primary         bool                 `json:"primary"`
}

type recordTemplateInput struct {
	ID      string `json:"id"`
	Version uint64 `json:"version"`
}

func prepareRecordDraftForPublish(
	w http.ResponseWriter,
	request *http.Request,
	actor recordauth.ActorScope,
	application recordHandlerApplication,
	input recordPublishRequest,
) (records.Draft, records.DraftETag, records.CompleteRevisionValues, []records.SubjectReference, bool) {
	etag, err := records.ParseDraftETag(input.DraftETag)
	if err != nil || records.ValidateDraftID(input.DraftID) != nil {
		writeRecordError(w, http.StatusBadRequest, "invalid_request", "invalid draft reference", nil)
		return records.Draft{}, records.DraftETag{}, records.CompleteRevisionValues{}, nil, false
	}
	draft, err := application.PreparePublish(request.Context(), records.DraftPublishRequest{Actor: actor, DraftID: input.DraftID})
	if err != nil {
		writeRecordsApplicationError(w, err)
		return records.Draft{}, records.DraftETag{}, records.CompleteRevisionValues{}, nil, false
	}
	if draft.DraftID != input.DraftID || draft.ETag != etag {
		writeRecordsApplicationError(w, records.ErrDraftConflict)
		return records.Draft{}, records.DraftETag{}, records.CompleteRevisionValues{}, nil, false
	}
	payload, err := decodeRecordDraftPayload(draft.Payload.JSON())
	if err != nil {
		writeRecordInternalError(w)
		return records.Draft{}, records.DraftETag{}, records.CompleteRevisionValues{}, nil, false
	}
	values, references, err := payload.toDomain(actor)
	if err != nil {
		writeRecordsApplicationError(w, err)
		return records.Draft{}, records.DraftETag{}, records.CompleteRevisionValues{}, nil, false
	}
	return draft, etag, values, references, true
}

func decodeRecordDraftPayload(raw []byte) (recordDraftPayloadInput, error) {
	draftPayload, err := records.NewDraftPayload(raw)
	if err != nil {
		return recordDraftPayloadInput{}, err
	}
	var input recordDraftPayloadInput
	if err := decodeJSONValue(bytes.NewReader(draftPayload.JSON()), &input); err != nil {
		return recordDraftPayloadInput{}, fmt.Errorf("decode record draft payload: %w", err)
	}
	if input.Visibility.AllowedRoles == nil || input.Visibility.AllowedGroupIDs == nil ||
		input.Subjects == nil || input.Tags == nil || input.ParticipantIDs == nil || input.AttachmentIDs == nil {
		return recordDraftPayloadInput{}, errors.New("record draft payload arrays must not be null")
	}
	return input, nil
}

func (input recordDraftPayloadInput) toDomain(
	actor recordauth.ActorScope,
) (records.CompleteRevisionValues, []records.SubjectReference, error) {
	visibility, err := recordauth.NormalizeVisibilityScope(recordauth.VisibilityScope{
		Version:         recordauth.VisibilityScopeVersionV1,
		Kind:            input.Visibility.Kind,
		ProjectID:       actor.ProjectID,
		AllowedRoles:    append([]recordauth.Role(nil), input.Visibility.AllowedRoles...),
		AllowedGroupIDs: append([]string(nil), input.Visibility.AllowedGroupIDs...),
		PolicyVersion:   recordauth.PolicyVersionV1,
		PolicyRevision:  initialVisibilityRevision,
	})
	if err != nil {
		return records.CompleteRevisionValues{}, nil, records.ErrInvalidRevisionInput
	}
	references := make([]records.SubjectReference, 0, len(input.Subjects))
	for _, subject := range input.Subjects {
		references = append(references, records.SubjectReference{
			RegistryVersion: subject.RegistryVersion,
			Kind:            subject.Kind,
			Role:            subject.Role,
			SourceID:        subject.SourceID,
			Primary:         subject.Primary,
		})
	}
	participants := make([]records.RevisionParticipantSnapshot, 0, len(input.ParticipantIDs))
	for _, participantID := range input.ParticipantIDs {
		participants = append(participants, records.RevisionParticipantSnapshot{
			ParticipantID: participantID,
			IdentitySnapshot: map[string]string{
				"display_name": participantID,
			},
		})
	}
	var template *records.TemplateProvenance
	if input.Template != nil {
		template = &records.TemplateProvenance{ID: input.Template.ID, Version: input.Template.Version}
	}
	return records.CompleteRevisionValues{
		Title:                  input.Title,
		BodyMarkdown:           input.BodyMarkdown,
		MarkdownDialectVersion: input.MarkdownDialectVersion,
		RecordType:             input.RecordType,
		BusinessStatus:         input.BusinessStatus,
		ImpactLevel:            input.ImpactLevel,
		OccurredAt:             input.OccurredAt,
		CompletedAt:            input.CompletedAt,
		VisibilityScope:        visibility,
		Tags:                   append([]string{}, input.Tags...),
		OwnerID:                input.OwnerID,
		Participants:           participants,
		AttachmentIDs:          append([]string{}, input.AttachmentIDs...),
		FollowUpAt:             input.FollowUpAt,
		Template:               template,
		SaveReason:             input.SaveReason,
	}, references, nil
}

type recordListResponse struct {
	Items      []recordResponse `json:"items"`
	NextCursor string           `json:"next_cursor,omitempty"`
}

type recordRevisionListResponse struct {
	Items []recordRevisionResponse `json:"items"`
}

type recordResponse struct {
	RecordID           string                 `json:"record_id"`
	Lifecycle          records.Lifecycle      `json:"lifecycle"`
	CurrentRevisionID  string                 `json:"current_revision_id"`
	LockVersion        uint64                 `json:"lock_version"`
	AuthorizationEpoch uint64                 `json:"authorization_epoch"`
	Current            recordRevisionResponse `json:"current"`
	Capabilities       recordCapabilities     `json:"capabilities"`
	CreatedAt          time.Time              `json:"created_at"`
	UpdatedAt          time.Time              `json:"updated_at"`
	ArchivedAt         *time.Time             `json:"archived_at,omitempty"`
}

type recordCapabilities struct {
	Read             bool `json:"read"`
	Update           bool `json:"update"`
	Archive          bool `json:"archive"`
	Restore          bool `json:"restore"`
	Trash            bool `json:"trash"`
	RestoreFromTrash bool `json:"restore_from_trash"`
	Draft            bool `json:"draft"`
	PermanentDelete  bool `json:"permanent_delete"`
}

type recordRevisionResponse struct {
	RecordID            string                              `json:"record_id"`
	RevisionID          string                              `json:"revision_id"`
	BaseRevisionID      string                              `json:"base_revision_id,omitempty"`
	RevisionNo          uint64                              `json:"revision_no"`
	Title               string                              `json:"title"`
	BodyMarkdown        string                              `json:"body_markdown"`
	MarkdownDialect     records.MarkdownDialectVersion      `json:"markdown_dialect_version"`
	RecordType          records.RecordType                  `json:"record_type"`
	BusinessStatus      records.BusinessStatus              `json:"business_status,omitempty"`
	StatusGroup         records.StatusGroup                 `json:"status_group,omitempty"`
	ImpactLevel         records.ImpactLevel                 `json:"impact_level"`
	OccurredAt          *time.Time                          `json:"occurred_at,omitempty"`
	CompletedAt         *time.Time                          `json:"completed_at,omitempty"`
	Visibility          recordVisibilityResponse            `json:"visibility"`
	Subjects            []recordSubjectResponse             `json:"subjects"`
	Tags                []string                            `json:"tags"`
	OwnerID             string                              `json:"owner_id,omitempty"`
	Participants        []recordParticipantResponse         `json:"participants"`
	AttachmentIDs       []string                            `json:"attachment_ids"`
	EvidenceSnapshotIDs []string                            `json:"evidence_snapshot_ids"`
	FollowUpAt          *time.Time                          `json:"follow_up_at,omitempty"`
	Template            *recordTemplateResponse             `json:"template,omitempty"`
	AuthorID            string                              `json:"author_id"`
	SaveReason          string                              `json:"save_reason"`
	CreatedAt           time.Time                           `json:"created_at"`
	RenderModel         *recordmarkdown.DocumentRenderModel `json:"render_model,omitempty"`
	RenderModelStatus   recordmarkdown.DocumentRenderStatus `json:"render_model_status"`
}

type recordVisibilityResponse struct {
	Kind            recordauth.VisibilityKind `json:"kind"`
	AllowedRoles    []recordauth.Role         `json:"allowed_roles"`
	AllowedGroupIDs []string                  `json:"allowed_group_ids"`
}

type recordSubjectResponse struct {
	RegistryVersion uint64                        `json:"registry_version"`
	Kind            records.SubjectKind           `json:"kind"`
	Role            records.RelationRole          `json:"role"`
	SourceID        string                        `json:"source_id"`
	Primary         bool                          `json:"primary"`
	Identity        recordSubjectIdentityResponse `json:"identity"`
}

type recordSubjectIdentityResponse struct {
	DisplayName string `json:"display_name"`
	Provider    string `json:"provider,omitempty"`
	Region      string `json:"region,omitempty"`
	Purpose     string `json:"purpose,omitempty"`
	Version     string `json:"version,omitempty"`
	TargetType  string `json:"target_type,omitempty"`
}

type recordParticipantResponse struct {
	ParticipantID string `json:"participant_id"`
	DisplayName   string `json:"display_name"`
}

type recordTemplateResponse struct {
	ID      string `json:"id"`
	Version uint64 `json:"version"`
}

type recordMutationResponse struct {
	RecordID             string            `json:"record_id"`
	RevisionID           string            `json:"revision_id"`
	RevisionNo           uint64            `json:"revision_no"`
	LockVersion          uint64            `json:"lock_version"`
	AuthorizationEpoch   uint64            `json:"authorization_epoch"`
	Lifecycle            records.Lifecycle `json:"lifecycle"`
	Created              bool              `json:"created"`
	Replayed             bool              `json:"replayed"`
	CertificationPending bool              `json:"certification_pending,omitempty"`
	CommittedAt          time.Time         `json:"committed_at"`
}

type recordLifecycleResponse struct {
	RecordID           string            `json:"record_id"`
	CurrentRevisionID  string            `json:"current_revision_id"`
	LockVersion        uint64            `json:"lock_version"`
	AuthorizationEpoch uint64            `json:"authorization_epoch"`
	Lifecycle          records.Lifecycle `json:"lifecycle"`
	Replayed           bool              `json:"replayed"`
	ChangedAt          time.Time         `json:"changed_at"`
}

func newRecordLifecycleResponse(result records.RecordLifecycleResult) recordLifecycleResponse {
	return recordLifecycleResponse{
		RecordID: result.RecordID, CurrentRevisionID: result.CurrentRevisionID,
		LockVersion: result.LockVersion, AuthorizationEpoch: result.AuthorizationEpoch,
		Lifecycle: result.Lifecycle, Replayed: result.Replayed, ChangedAt: result.ChangedAt.UTC(),
	}
}

func newRecordResponse(record records.Record) recordResponse {
	archivedAt := utcTimePointer(record.ArchivedAt)
	return recordResponse{
		RecordID:           record.RecordID,
		Lifecycle:          record.Lifecycle,
		CurrentRevisionID:  record.CurrentRevisionID,
		LockVersion:        record.LockVersion,
		AuthorizationEpoch: record.AuthorizationEpoch,
		Current:            newRecordRevisionResponse(record.Current),
		Capabilities: recordCapabilities{
			Read: record.Capabilities.Read, Update: record.Capabilities.Update,
			Archive: record.Capabilities.Archive, Restore: record.Capabilities.Restore,
			Trash: record.Capabilities.Trash, RestoreFromTrash: record.Capabilities.RestoreFromTrash,
			Draft: record.Capabilities.Draft, PermanentDelete: record.Capabilities.PermanentDelete,
		},
		CreatedAt: record.CreatedAt.UTC(), UpdatedAt: record.UpdatedAt.UTC(), ArchivedAt: archivedAt,
	}
}

func newRecordRevisionResponse(revision records.RecordRevision) recordRevisionResponse {
	input := revision.Input
	visibility := input.VisibilityScope()
	response := recordRevisionResponse{
		RecordID: revision.RecordID, RevisionID: revision.RevisionID,
		BaseRevisionID: revision.BaseRevisionID, RevisionNo: revision.RevisionNo,
		Title: input.Title(), BodyMarkdown: input.BodyMarkdown(), MarkdownDialect: input.MarkdownDialectVersion(),
		RecordType: input.RecordType(), BusinessStatus: input.BusinessStatus(), StatusGroup: input.StatusGroup(),
		ImpactLevel: input.ImpactLevel(), OccurredAt: utcTimePointer(input.OccurredAt()),
		CompletedAt: utcTimePointer(input.CompletedAt()),
		Visibility: recordVisibilityResponse{
			Kind: visibility.Kind, AllowedRoles: append([]recordauth.Role{}, visibility.AllowedRoles...),
			AllowedGroupIDs: append([]string{}, visibility.AllowedGroupIDs...),
		},
		Subjects: make([]recordSubjectResponse, 0), Tags: append([]string{}, input.Tags()...),
		OwnerID: input.OwnerID(), Participants: make([]recordParticipantResponse, 0),
		AttachmentIDs:       append([]string{}, input.AttachmentIDs()...),
		EvidenceSnapshotIDs: append([]string{}, input.EvidenceSnapshotIDs()...),
		FollowUpAt:          utcTimePointer(input.FollowUpAt()), AuthorID: input.AuthorID(),
		SaveReason: input.SaveReason(), CreatedAt: revision.CreatedAt.UTC(),
	}
	for _, subject := range input.Subjects() {
		identity := subject.IdentitySnapshot
		response.Subjects = append(response.Subjects, recordSubjectResponse{
			RegistryVersion: subject.RegistryVersion, Kind: subject.Kind, Role: subject.Role,
			SourceID: subject.SourceID, Primary: subject.Primary,
			Identity: recordSubjectIdentityResponse{
				DisplayName: identity["display_name"], Provider: identity["provider"],
				Region: identity["region"], Purpose: identity["purpose"],
				Version: identity["version"], TargetType: identity["target_type"],
			},
		})
	}
	for _, participant := range input.Participants() {
		response.Participants = append(response.Participants, recordParticipantResponse{
			ParticipantID: participant.ParticipantID,
			DisplayName:   participant.IdentitySnapshot["display_name"],
		})
	}
	if template := input.Template(); template != nil {
		response.Template = &recordTemplateResponse{ID: template.ID, Version: template.Version}
	}
	// A body the document dialect cannot represent still has to be readable, so the
	// response reports why the render model is missing instead of dropping it
	// silently and leaving the client to guess.
	if model, err := recordmarkdown.ParseDocumentMarkdownV1(input.BodyMarkdown(), authorizedDocumentReferences(input)); err == nil {
		cloned := model.Clone()
		response.RenderModel = &cloned
		response.RenderModelStatus = recordmarkdown.DocumentRenderReady
	} else {
		response.RenderModelStatus = recordmarkdown.DocumentRenderUnsupported
	}
	return response
}

func authorizedDocumentReferences(input records.CompleteRevisionInput) []recordmarkdown.DocumentReference {
	references := make([]recordmarkdown.DocumentReference, 0, len(input.AttachmentIDs())+len(input.EvidenceSnapshotIDs()))
	for _, id := range input.AttachmentIDs() {
		references = append(references, recordmarkdown.DocumentReference{Kind: "attachment", ID: id})
	}
	for _, id := range input.EvidenceSnapshotIDs() {
		references = append(references, recordmarkdown.DocumentReference{Kind: "evidence", ID: id})
	}
	return references
}

func newRecordMutationResponse(result records.RevisionCommitResult) recordMutationResponse {
	return recordMutationResponse{
		RecordID: result.RecordID, RevisionID: result.RevisionID, RevisionNo: result.RevisionNo,
		LockVersion: result.LockVersion, AuthorizationEpoch: result.AuthorizationEpoch,
		Lifecycle: result.Lifecycle, Created: result.Created, Replayed: result.Replayed,
		CertificationPending: result.CertificationPending,
		CommittedAt:          result.CommittedAt.UTC(),
	}
}

type recordErrorResponse struct {
	Code        string             `json:"code"`
	Message     string             `json:"message"`
	FieldErrors []recordFieldError `json:"field_errors"`
	Recovery    any                `json:"recovery,omitempty"`
}

type recordFieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

func writeRecordError(w http.ResponseWriter, status int, code, message string, recovery any) {
	writeJSON(w, status, recordErrorResponse{
		Code: code, Message: message, FieldErrors: make([]recordFieldError, 0), Recovery: recovery,
	})
}

func writeRecordInternalError(w http.ResponseWriter) {
	writeRecordError(w, http.StatusInternalServerError, "internal_error", "internal server error", nil)
}

func writeRecordNotFound(w http.ResponseWriter) {
	writeRecordError(w, http.StatusNotFound, "resource_not_found", "resource not found", nil)
}

func writeRecordsApplicationError(w http.ResponseWriter, err error) {
	var draftConflict *records.DraftConflictError
	var draftRevisionConflict *records.DraftRevisionConflictError
	switch {
	case errors.As(err, &draftConflict):
		serverDraft, serverErr := newRecordDraftResponse(draftConflict.Server)
		if serverErr != nil {
			writeRecordInternalError(w)
			return
		}
		if _, localErr := decodeRecordDraftPayload(draftConflict.LocalPayload.JSON()); localErr != nil {
			writeRecordInternalError(w)
			return
		}
		writeRecordError(w, http.StatusConflict, "draft_conflict", "draft changed", recordDraftConflictRecovery{
			ServerDraft:  serverDraft,
			LocalPayload: json.RawMessage(draftConflict.LocalPayload.JSON()),
		})
	case errors.As(err, &draftRevisionConflict):
		recovery := recordRevisionConflictRecovery{
			ServerRevisionID:         draftRevisionConflict.ServerRevisionID,
			ServerLockVersion:        draftRevisionConflict.ServerLockVersion,
			ServerAuthorizationEpoch: draftRevisionConflict.ServerAuthorizationEpoch,
		}
		// 在旧基准上创建草稿时服务端还没有草稿，recovery 只带当前头。
		if draftRevisionConflict.Draft.DraftID != "" {
			draft, draftErr := newRecordDraftResponse(draftRevisionConflict.Draft)
			if draftErr != nil {
				writeRecordInternalError(w)
				return
			}
			recovery.Draft = &draft
		}
		writeRecordError(w, http.StatusConflict, "record_revision_conflict", "record revision changed", recovery)
	// 发布时重新采集证据失败：来源已不可访问、窗口已无数据、超出上限或写入冲突，都说明预览不再成立。
	// 必须排在 ErrDenied 之前——来源错误链里带着内层的拒绝，误判成 404 会让编辑器以为记录被撤销。
	case errors.Is(err, store.ErrRecordSubjectUnavailable) && errors.Is(err, evidence.ErrSourceNotFound),
		errors.Is(err, evidence.ErrCapacityUnavailable):
		writeRecordError(w, http.StatusServiceUnavailable, "record_service_unavailable", "record service unavailable", nil)
	case errors.Is(err, evidence.ErrSourceNotFound), errors.Is(err, evidence.ErrSourceEmpty),
		errors.Is(err, evidence.ErrWindowTooLarge), errors.Is(err, store.ErrEvidencePersistenceConflict):
		writeRecordError(w, http.StatusConflict, "evidence_preview_stale", "evidence preview is stale", nil)
	case errors.Is(err, evidence.ErrSnapshotNotFound):
		writeRecordError(w, http.StatusUnprocessableEntity, "record_invalid", "record content is invalid", nil)
	case errors.Is(err, recordauth.ErrDenied), errors.Is(err, records.ErrRecordNotFound),
		errors.Is(err, records.ErrDraftNotFound), errors.Is(err, records.ErrRecordDeletionReserved),
		errors.Is(err, store.ErrRecordSubjectNotFound):
		writeRecordNotFound(w)
	case errors.Is(err, records.ErrRecordRevisionConflict), errors.Is(err, records.ErrDraftRevisionConflict):
		writeRecordError(w, http.StatusConflict, "record_revision_conflict", "record revision changed", nil)
	case errors.Is(err, records.ErrDraftConflict):
		writeRecordError(w, http.StatusConflict, "draft_conflict", "draft changed", nil)
	case errors.Is(err, records.ErrDraftAttachmentsBusy):
		w.Header().Set("Retry-After", "5")
		writeRecordError(w, http.StatusConflict, "draft_attachments_busy", "draft attachments are still processing", nil)
	case errors.Is(err, records.ErrRecordAlreadyExists):
		writeRecordError(w, http.StatusConflict, "record_conflict", "record already exists", nil)
	case errors.Is(err, recordplatform.ErrIdempotencyKeyReused), errors.Is(err, recordplatform.ErrIdempotencyConflictState):
		writeRecordError(w, http.StatusConflict, "idempotency_key_reused", "idempotency key was reused", nil)
	case errors.Is(err, recordplatform.ErrIdempotencyInProgress):
		writeRecordError(w, http.StatusConflict, "record_operation_in_progress", "record operation is in progress", nil)
	case errors.Is(err, store.ErrRecordPlatformAdmissionUnavailable), errors.Is(err, store.ErrRecordSubjectUnavailable),
		errors.Is(err, recordplatform.ErrDeletionReservationUnavailable), errors.Is(err, evidence.ErrInvalidRevisionPreparer),
		errors.Is(err, evidence.ErrKindNotRegistered), errors.Is(err, evidence.ErrUnknownKindVersion):
		writeRecordError(w, http.StatusServiceUnavailable, "record_service_unavailable", "record service unavailable", nil)
	case errors.Is(err, evidence.ErrPreviewStale), errors.Is(err, evidence.ErrCaptureIntentUnavailable),
		errors.Is(err, evidence.ErrInvalidPreparedCapture), errors.Is(err, evidence.ErrInvalidCaptureIntentBinding):
		writeRecordError(w, http.StatusConflict, "evidence_preview_stale", "evidence preview is stale", nil)
	case errors.Is(err, evidence.ErrSourceUnstable):
		writeRecordError(w, http.StatusConflict, "evidence_source_unstable", "evidence source is unstable", nil)
	case errors.Is(err, evidence.ErrComparisonIntentInvalid), errors.Is(err, evidence.ErrComparisonIntentUnavailable):
		writeRecordError(w, http.StatusUnprocessableEntity, "comparison_intent_invalid", "comparison intent is invalid", nil)
	case errors.Is(err, evidence.ErrComparisonIntentExpired):
		writeRecordError(w, http.StatusUnprocessableEntity, "comparison_intent_expired", "comparison intent expired", nil)
	case errors.Is(err, evidence.ErrComparisonIntentStale):
		writeRecordError(w, http.StatusUnprocessableEntity, "comparison_intent_stale", "comparison intent is stale", nil)
	case recordSemanticValidationError(err):
		writeRecordError(w, http.StatusUnprocessableEntity, "record_invalid", "record content is invalid", nil)
	default:
		writeRecordError(w, http.StatusInternalServerError, "internal_error", "internal server error", nil)
	}
}

func recordSemanticValidationError(err error) bool {
	return errors.Is(err, records.ErrInvalidRevisionInput) ||
		errors.Is(err, records.ErrInvalidSubjectReference) ||
		errors.Is(err, records.ErrInvalidLifecycle) ||
		errors.Is(err, records.ErrInvalidRecordType) ||
		errors.Is(err, records.ErrInvalidBusinessStatus) ||
		errors.Is(err, records.ErrStatusTransitionReasonRequired) ||
		errors.Is(err, records.ErrInvalidTemplate) ||
		errors.Is(err, records.ErrTemplateNotFound) ||
		errors.Is(err, records.ErrInvalidDraftPayload) ||
		errors.Is(err, records.ErrInvalidDraftCommand) ||
		errors.Is(err, records.ErrInvalidRecordReadRequest) ||
		errors.Is(err, records.ErrInvalidRevisionServiceRequest) ||
		errors.Is(err, records.ErrInvalidRevisionCommand) ||
		errors.Is(err, records.ErrInvalidRecordLifecycleRequest) ||
		errors.Is(err, records.ErrInvalidRecordLifecycleCommand) ||
		errors.Is(err, records.ErrInvalidApplicationRequest) ||
		errors.Is(err, evidence.ErrInvalidRevisionPreparationRequest) ||
		errors.Is(err, recordplatform.ErrInvalidIdempotencyKey) ||
		errors.Is(err, recordplatform.ErrInvalidIdempotencyClaim)
}

type recordDraftConflictRecovery struct {
	ServerDraft  recordDraftResponse `json:"server_draft"`
	LocalPayload json.RawMessage     `json:"local_payload"`
}

type recordRevisionConflictRecovery struct {
	ServerRevisionID         string               `json:"server_revision_id"`
	ServerLockVersion        uint64               `json:"server_lock_version"`
	ServerAuthorizationEpoch uint64               `json:"server_authorization_epoch"`
	Draft                    *recordDraftResponse `json:"draft,omitempty"`
}

func decodeRecordsRequestJSON(w http.ResponseWriter, request *http.Request, destination any) bool {
	err := decodeJSONLimited(w, request, destination, DefaultJSONBodyLimit)
	var maxBytesError *http.MaxBytesError
	if errors.As(err, &maxBytesError) {
		writeRecordError(w, http.StatusRequestEntityTooLarge, "request_too_large", "request body is too large", nil)
		return false
	}
	if err != nil {
		writeRecordError(w, http.StatusBadRequest, "invalid_json", "invalid JSON request", nil)
		return false
	}
	return true
}

// retiredRecordListFilters moved to GET /api/records/search. Accepting and
// ignoring them here would answer a narrowed request with the unfiltered page,
// which reads as "these are your matches".
var retiredRecordListFilters = []string{"q", "lifecycle", "record_type"}

var errRecordListFilterRetired = errors.New("record list filter retired")

func recordListRequestFromHTTP(request *http.Request, actor recordauth.ActorScope) (records.RecordListRequest, error) {
	query := request.URL.Query()
	for _, retired := range retiredRecordListFilters {
		if query.Has(retired) {
			return records.RecordListRequest{}, errRecordListFilterRetired
		}
	}
	limit, ok := boundedUintQuery(request, "limit", defaultRecordListLimit, 100)
	if !ok {
		return records.RecordListRequest{}, errors.New("invalid limit")
	}
	result := records.RecordListRequest{
		Actor: actor,
		Sort:  records.RecordSort(query.Get("sort")), Limit: limit,
	}
	if result.Sort == "" {
		result.Sort = records.RecordSortUpdatedDesc
	}
	if encoded := query.Get("cursor"); encoded != "" {
		cursor, err := decodeRecordCursor(encoded)
		if err != nil {
			return records.RecordListRequest{}, err
		}
		result.After = &cursor
	}
	return result, nil
}

type recordCursorEnvelope struct {
	Version   uint64    `json:"version"`
	UpdatedAt time.Time `json:"updated_at"`
	RecordID  string    `json:"record_id"`
}

func encodeRecordCursor(cursor records.RecordCursor) (string, error) {
	if cursor.UpdatedAt.IsZero() || !recordidentity.IsValid(cursor.RecordID) {
		return "", errors.New("invalid record cursor")
	}
	encoded, err := json.Marshal(recordCursorEnvelope{
		Version: recordCursorVersion, UpdatedAt: cursor.UpdatedAt.UTC(), RecordID: cursor.RecordID,
	})
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(encoded), nil
}

func decodeRecordCursor(value string) (records.RecordCursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return records.RecordCursor{}, errors.New("invalid record cursor")
	}
	var envelope recordCursorEnvelope
	if err := decodeJSONValue(bytes.NewReader(raw), &envelope); err != nil ||
		envelope.Version != recordCursorVersion || envelope.UpdatedAt.IsZero() || !recordidentity.IsValid(envelope.RecordID) {
		return records.RecordCursor{}, errors.New("invalid record cursor")
	}
	return records.RecordCursor{UpdatedAt: envelope.UpdatedAt.UTC(), RecordID: envelope.RecordID}, nil
}

func boundedUintQuery(request *http.Request, name string, defaultValue, maximum uint64) (uint64, bool) {
	raw := request.URL.Query().Get(name)
	if raw == "" {
		return defaultValue, true
	}
	value, err := strconv.ParseUint(raw, 10, 64)
	return value, err == nil && value > 0 && value <= maximum
}

func recordIdempotencyKey(request *http.Request) (string, bool) {
	value := strings.TrimSpace(request.Header.Get("Idempotency-Key"))
	return value, value != "" && len(value) <= 200
}

func recordPathSegments(path string) ([]string, bool) {
	if !strings.HasPrefix(path, "/api/records/") {
		return nil, false
	}
	trimmed := strings.TrimPrefix(path, "/api/records/")
	if trimmed == "" {
		return nil, false
	}
	segments := strings.Split(trimmed, "/")
	if !recordidentity.IsValid(segments[0]) {
		return nil, false
	}
	return segments, true
}

func validRevisionTransportID(value string) bool {
	return validPrefixedTransportID(value, "rrv_")
}

func validPrefixedTransportID(value, prefix string) bool {
	if len(value) < len(prefix)+1 || len(value) > len(prefix)+64 || !strings.HasPrefix(value, prefix) {
		return false
	}
	for _, character := range value[len(prefix):] {
		if (character < 'a' || character > 'z') && (character < '0' || character > '9') {
			return false
		}
	}
	return true
}

func utcTimePointer(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	utc := value.UTC()
	return &utc
}
