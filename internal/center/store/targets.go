package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/assetlifecycle"
	"houfeng/internal/center/assetlinks"
	"houfeng/internal/center/ids"
	"houfeng/internal/center/incidents"
	"houfeng/internal/center/observations"
	"houfeng/internal/center/targets"
)

type targetDB interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error)
}

type PostgresTargetRepository struct {
	db targetDB
}

func NewPostgresTargetRepository(db *pgxpool.Pool) *PostgresTargetRepository {
	return &PostgresTargetRepository{db: db}
}

var ErrInvalidTargetRuntimeTransition = errors.New("invalid target runtime transition")

var targetSelectColumnNames = []string{
	"lifecycle_status",
	"target_id",
	"name",
	"target_type",
	"host",
	"base_port",
	"execution_monitoring_instance_labels",
	"run_status",
	"group",
	"labels",
	"note",
	"current_health_status",
	"current_active_incident_count",
	"last_success_at",
	"last_failure_at",
	"current_primary_issue_summary",
	"created_at",
	"updated_at",
}

const targetSelectColumnsBase = `
	lifecycle_status,
	target_id,
	name,
	target_type,
	host,
	base_port,
	execution_monitoring_instance_labels,
	run_status,
	"group",
	labels,
	note,
	current_health_status,
	current_active_incident_count,
	last_success_at,
	last_failure_at,
	current_primary_issue_summary,
	created_at,
	updated_at`

var targetSelectColumns = targetSelectColumnsBase + ",\n\t" + targetCoverageProjectionSQL("targets")

const probeItemSelectColumns = `
	probe_item_id,
	target_id,
	probe_kind,
	enabled,
	frequency_tier,
	timeout_seconds,
	config,
	created_at,
	updated_at`

type targetScanner interface {
	Scan(dest ...any) error
}

var _ targets.Repository = (*PostgresTargetRepository)(nil)
var _ observations.ProbeMetadataRepository = (*PostgresTargetRepository)(nil)

var _ targets.LifecycleReviewRepository = (*PostgresTargetRepository)(nil)

func scanTarget(row targetScanner) (targets.TargetRecord, error) {
	var record targets.TargetRecord
	if err := row.Scan(
		&record.LifecycleStatus,
		&record.TargetID,
		&record.Name,
		&record.TargetType,
		&record.Host,
		&record.BasePort,
		&record.ExecutionMonitoringInstanceLabels,
		&record.RunStatus,
		&record.Group,
		&record.Labels,
		&record.Note,
		&record.CurrentHealthStatus,
		&record.CurrentActiveIncidentCount,
		&record.LastSuccessAt,
		&record.LastFailureAt,
		&record.CurrentPrimaryIssueSummary,
		&record.CreatedAt,
		&record.UpdatedAt,
		&record.EnabledProbeCount,
		&record.MatchingExecutorCount,
	); err != nil {
		return targets.TargetRecord{}, err
	}
	record.CurrentHealthStatus = projectTargetHealth(record)
	return record, nil
}

func qualifiedTargetSelectColumns(alias string) string {
	parts := make([]string, 0, len(targetSelectColumnNames)+2)
	for _, column := range targetSelectColumnNames {
		parts = append(parts, alias+"."+column)
	}
	parts = append(parts, targetCoverageProjectionSQL(alias))
	return strings.Join(parts, ",\n\t\t")
}

func scanProbeItem(row targetScanner) (targets.ProbeItemRecord, error) {
	var record targets.ProbeItemRecord
	var config []byte
	if err := row.Scan(
		&record.ProbeItemID,
		&record.TargetID,
		&record.ProbeKind,
		&record.Enabled,
		&record.FrequencyTier,
		&record.TimeoutSeconds,
		&config,
		&record.CreatedAt,
		&record.UpdatedAt,
	); err != nil {
		return targets.ProbeItemRecord{}, err
	}
	record.Config = json.RawMessage(append([]byte(nil), config...))
	return record, nil
}

func (r *PostgresTargetRepository) ListIncidentTargetIDs(ctx context.Context) ([]string, error) {
	rows, err := r.db.Query(ctx, `select target_id from targets where `+targetCurrentVisibilitySQL("targets")+` order by created_at desc`)
	if err != nil {
		return nil, fmt.Errorf("query incident target IDs: %w", err)
	}
	defer rows.Close()

	ids := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan incident target ID: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate incident target IDs: %w", err)
	}
	return ids, nil
}

func (r *PostgresTargetRepository) ListTargets(ctx context.Context) ([]targets.TargetRecord, error) {
	return r.ListTargetsByScope(ctx, targets.ListScopeCurrent)
}

func (r *PostgresTargetRepository) ListTargetsByScope(ctx context.Context, scope targets.ListScope) ([]targets.TargetRecord, error) {
	var ok bool
	scope, ok = targets.NormalizeListScope(scope)
	if !ok {
		return nil, fmt.Errorf("invalid target list scope")
	}
	filter := targetCurrentVisibilitySQL("targets")
	switch scope {
	case targets.ListScopeRetired:
		filter = "lifecycle_status = 'retired'"
	case targets.ListScopeAll:
		filter = "true"
	}
	rows, err := r.db.Query(ctx, `select `+targetSelectColumns+` from targets where `+filter+` order by created_at desc`)
	if err != nil {
		return nil, fmt.Errorf("query targets: %w", err)
	}
	defer rows.Close()

	records := make([]targets.TargetRecord, 0)
	for rows.Next() {
		record, err := scanTarget(rows)
		if err != nil {
			return nil, fmt.Errorf("scan target: %w", err)
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate targets: %w", err)
	}
	rows.Close()

	return hydrateTargetRecords(ctx, r.db, records, time.Now().UTC())
}

func (r *PostgresTargetRepository) UpdateTargetMetadata(ctx context.Context, targetID string, input targets.UpdateMetadataInput) (targets.TargetRecord, error) {
	tx, err := beginAssetGraphTx(ctx, r.db.BeginTx)
	if err != nil {
		return targets.TargetRecord{}, fmt.Errorf("begin target metadata transaction for %q: %w", targetID, err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := assertSourceWritable(ctx, tx, "target", targetID); err != nil {
		return targets.TargetRecord{}, err
	}

	args := []any{targetID}
	if input.Group != nil {
		args = append(args, *input.Group)
	} else {
		args = append(args, nil)
	}
	args = append(args, input.Labels, input.Note)
	precondition := ""
	if input.ExpectedUpdatedAt != nil {
		args = append(args, *input.ExpectedUpdatedAt)
		precondition = `
		  and updated_at = $5`
	}

	record, err := scanTarget(tx.QueryRow(ctx, `
		update targets
		set "group" = coalesce($2, "group"),
		    labels = $3,
		    note = $4,
		    updated_at = now()
		where target_id = $1`+precondition+`
		returning `+targetSelectColumns, args...))
	if errors.Is(err, pgx.ErrNoRows) {
		if input.ExpectedUpdatedAt != nil {
			var exists bool
			if existsErr := tx.QueryRow(ctx, `select exists (select 1 from targets where target_id = $1)`, targetID).Scan(&exists); existsErr != nil {
				return targets.TargetRecord{}, fmt.Errorf("check target metadata conflict %q: %w", targetID, existsErr)
			}
			if exists {
				return targets.TargetRecord{}, targets.ErrTargetMetadataConflict
			}
		}
		return targets.TargetRecord{}, targets.ErrTargetNotFound
	}
	if err != nil {
		return targets.TargetRecord{}, fmt.Errorf("update target metadata %q: %w", targetID, err)
	}
	record, err = hydrateTargetRecord(ctx, tx, record, time.Now().UTC())
	if err != nil {
		return targets.TargetRecord{}, fmt.Errorf("hydrate target metadata %q: %w", targetID, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return targets.TargetRecord{}, fmt.Errorf("commit target metadata update %q: %w", targetID, err)
	}
	return record, nil
}

func (r *PostgresTargetRepository) GetIncidentTargetState(ctx context.Context, targetID string) (targets.TargetRecord, error) {
	var record targets.TargetRecord
	err := r.db.QueryRow(ctx, `select target_id, lifecycle_status, run_status from targets where target_id = $1`, targetID).
		Scan(&record.TargetID, &record.LifecycleStatus, &record.RunStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		return targets.TargetRecord{}, targets.ErrTargetNotFound
	}
	if err != nil {
		return targets.TargetRecord{}, fmt.Errorf("query incident target state %q: %w", targetID, err)
	}
	return record, nil
}

func (r *PostgresTargetRepository) GetTarget(ctx context.Context, targetID string) (targets.TargetRecord, error) {
	record, err := scanTarget(r.db.QueryRow(ctx, `
		select `+targetSelectColumns+`
		from targets
		where target_id = $1`, targetID))
	if errors.Is(err, pgx.ErrNoRows) {
		return targets.TargetRecord{}, targets.ErrTargetNotFound
	}
	if err != nil {
		return targets.TargetRecord{}, fmt.Errorf("query target %q: %w", targetID, err)
	}
	record, err = hydrateTargetRecord(ctx, r.db, record, time.Now().UTC())
	if err != nil {
		return targets.TargetRecord{}, fmt.Errorf("hydrate target %q: %w", targetID, err)
	}
	return record, nil
}

func (r *PostgresTargetRepository) GetTargetLifecycleReview(ctx context.Context, targetID string) (targets.LifecycleReview, error) {
	tx, err := beginAssetGraphTx(ctx, r.db.BeginTx)
	if err != nil {
		return targets.LifecycleReview{}, fmt.Errorf("begin target lifecycle review for %q: %w", targetID, err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	_, impacts, digest, err := loadTargetLifecycleReviewTx(ctx, tx, targetID)
	if err != nil {
		return targets.LifecycleReview{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return targets.LifecycleReview{}, fmt.Errorf("commit target lifecycle review for %q: %w", targetID, err)
	}
	return targets.LifecycleReview{DependencyImpacts: impacts, PreviewDigest: digest}, nil
}

func (r *PostgresTargetRepository) loadTargetRecordSubject(ctx context.Context, targetID string) (targetRecordSubject, error) {
	return loadTargetRecordSubject(ctx, r.db, targetID)
}

func loadTargetRecordSubject(ctx context.Context, db currentRecordAuthorizationDB, targetID string) (targetRecordSubject, error) {
	var subject targetRecordSubject
	err := db.QueryRow(ctx, `
		select target_id, name, target_type
		from targets
		where target_id = $1`, targetID).Scan(
		&subject.TargetID,
		&subject.DisplayName,
		&subject.TargetType,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return targetRecordSubject{}, targets.ErrTargetNotFound
	}
	if err != nil {
		return targetRecordSubject{}, fmt.Errorf("query target record subject: %w", err)
	}
	return subject, nil
}

func (r *PostgresTargetRepository) CreateTarget(ctx context.Context, input targets.CreateTargetInput) (targets.TargetRecord, error) {
	targetID, err := ids.New("tg")
	if err != nil {
		return targets.TargetRecord{}, fmt.Errorf("generate target id: %w", err)
	}

	tx, err := beginAssetGraphTx(ctx, r.db.BeginTx)
	if err != nil {
		return targets.TargetRecord{}, fmt.Errorf("begin create target transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := assertSourceWritable(ctx, tx, "target", targetID); err != nil {
		return targets.TargetRecord{}, err
	}

	record, err := scanTarget(tx.QueryRow(ctx, `
		insert into targets (
			target_id,
			name,
			target_type,
			host,
			base_port,
			execution_monitoring_instance_labels,
			run_status,
			"group",
			labels,
			note,
			current_health_status,
			current_active_incident_count,
			current_primary_issue_summary
		) values (
			$1,
			$2,
			$3,
			$4,
			$5,
			$6,
			$7,
			$8,
			$9,
			$10,
			$11,
			0,
			''
		)
		returning `+targetSelectColumns,
		targetID,
		input.Name,
		input.TargetType,
		input.Host,
		input.BasePort,
		input.ExecutionMonitoringInstanceLabels,
		input.RunStatus,
		input.Group,
		input.Labels,
		input.Note,
		targets.HealthNormal,
	))
	if err != nil {
		return targets.TargetRecord{}, fmt.Errorf("create target: %w", err)
	}
	record, err = hydrateTargetRecord(ctx, tx, record, time.Now().UTC())
	if err != nil {
		return targets.TargetRecord{}, fmt.Errorf("hydrate created target: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return targets.TargetRecord{}, fmt.Errorf("commit create target: %w", err)
	}
	return record, nil
}

func insertTargetRuntimeEvent(
	ctx context.Context,
	tx pgx.Tx,
	record targets.TargetRecord,
	eventType incidents.EventType,
	summary string,
	priorState string,
	provenance monitoringEventProvenance,
) error {
	eventID, err := ids.New("evt")
	if err != nil {
		return fmt.Errorf("generate target runtime event id: %w", err)
	}

	resultingState := record.RunStatus
	if eventType == incidents.EventTargetArchived {
		priorState = targets.LifecycleActive
		resultingState = targets.LifecycleRetired
	}
	if eventType == incidents.EventTargetRestoredToPaused {
		priorState = targets.LifecycleRetired
		resultingState = targets.LifecycleActive
	}
	eventAt := canonicalTask4MonitoringEventTimestamp(record.UpdatedAt)
	payload, err := marshalTask4MonitoringEventPayload(task4MonitoringEventPayload{
		ObjectType:          incidents.ObjectTypeTarget,
		EventType:           eventType,
		EventAt:             eventAt,
		RecordedAt:          eventAt,
		IsBackfilled:        false,
		Provenance:          provenance,
		ProducerVersion:     monitoringEventProducerVersion,
		RuleVersion:         monitoringEventTargetRuleVersion,
		PriorState:          priorState,
		ResultingState:      resultingState,
		CorrectionOfEventID: "",
		RunStatus:           record.RunStatus,
	})
	if err != nil {
		return fmt.Errorf("build target runtime event payload: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		insert into state_change_events (
			event_id,
			object_type,
			object_id,
			event_type,
			severity,
			summary,
			payload,
			created_at
		) values ($1,$2,$3,$4,$5,$6,$7::jsonb,$8)`,
		eventID,
		string(incidents.ObjectTypeTarget),
		record.TargetID,
		string(eventType),
		"",
		summary,
		payload,
		eventAt,
	); err != nil {
		return fmt.Errorf("insert runtime event for target %q: %w", record.TargetID, err)
	}
	return nil
}

var ErrInvalidTargetRuntimeAction = errors.New("invalid target runtime action")

type targetTransitionSpec struct {
	lifecycleStatus string
	runStatus       string
	eventType       incidents.EventType
	summary         string
	noChange        bool
}

func validTargetRuntimeAction(action string) bool {
	switch action {
	case "maintenance", "pause", "resume", "archive", "restore_to_paused":
		return true
	default:
		return false
	}
}

func targetTransitionForRecord(current targets.TargetRecord, action string) (targetTransitionSpec, error) {
	lifecycle := current.LifecycleStatus
	if lifecycle == "" {
		lifecycle = targets.LifecycleActive
	}
	if action == "archive" {
		if lifecycle == targets.LifecycleRetired {
			return targetTransitionSpec{}, ErrInvalidTargetRuntimeTransition
		}
		return targetTransitionSpec{runStatus: targets.RunStatusPaused, lifecycleStatus: targets.LifecycleRetired, eventType: incidents.EventTargetArchived, summary: "目标已退役"}, nil
	}
	if action == "restore_to_paused" {
		if lifecycle != targets.LifecycleRetired {
			return targetTransitionSpec{}, ErrInvalidTargetRuntimeTransition
		}
		return targetTransitionSpec{runStatus: targets.RunStatusPaused, lifecycleStatus: targets.LifecycleActive, eventType: incidents.EventTargetRestoredToPaused, summary: "目标已恢复到暂停"}, nil
	}
	if lifecycle != targets.LifecycleActive {
		return targetTransitionSpec{}, ErrInvalidTargetRuntimeTransition
	}
	if (action == "maintenance" && current.RunStatus == targets.RunStatusMaintenance) || (action == "resume" && current.RunStatus == targets.RunStatusEnabled) {
		return targetTransitionSpec{runStatus: current.RunStatus, lifecycleStatus: lifecycle, noChange: true}, nil
	}
	spec, err := targetTransitionFor(current.RunStatus, action)
	spec.lifecycleStatus = lifecycle
	return spec, err
}

func targetTransitionFor(currentStatus, action string) (targetTransitionSpec, error) {
	if !validTargetRuntimeAction(action) {
		return targetTransitionSpec{}, fmt.Errorf("%w: %q", ErrInvalidTargetRuntimeAction, action)
	}
	switch action {
	case "maintenance":
		if currentStatus == targets.RunStatusEnabled {
			return targetTransitionSpec{
				runStatus: targets.RunStatusMaintenance,
				eventType: incidents.EventTargetMaintenanceEntered,
				summary:   "目标运行已进入维护",
			}, nil
		}
	case "pause":
		if currentStatus == targets.RunStatusPaused {
			return targetTransitionSpec{runStatus: targets.RunStatusPaused, noChange: true}, nil
		}
		if currentStatus == targets.RunStatusEnabled || currentStatus == targets.RunStatusMaintenance {
			return targetTransitionSpec{
				runStatus: targets.RunStatusPaused,
				eventType: incidents.EventTargetPaused,
				summary:   "目标运行已暂停",
			}, nil
		}
	case "resume":
		if currentStatus == targets.RunStatusMaintenance {
			return targetTransitionSpec{
				runStatus: targets.RunStatusEnabled,
				eventType: incidents.EventTargetMaintenanceExited,
				summary:   "目标运行已退出维护",
			}, nil
		}
		if currentStatus == targets.RunStatusPaused {
			return targetTransitionSpec{
				runStatus: targets.RunStatusEnabled,
				eventType: incidents.EventTargetResumed,
				summary:   "目标运行已恢复",
			}, nil
		}
	case "archive":
		if currentStatus == targets.RunStatusArchived {
			return targetTransitionSpec{runStatus: targets.RunStatusArchived, noChange: true}, nil
		}
		if currentStatus == targets.RunStatusEnabled || currentStatus == targets.RunStatusMaintenance || currentStatus == targets.RunStatusPaused {
			return targetTransitionSpec{
				runStatus: targets.RunStatusArchived,
				eventType: incidents.EventTargetArchived,
				summary:   "目标已归档",
			}, nil
		}
	case "restore_to_paused":
		if currentStatus == targets.RunStatusArchived {
			return targetTransitionSpec{
				runStatus: targets.RunStatusPaused,
				eventType: incidents.EventTargetRestoredToPaused,
				summary:   "目标已恢复到暂停",
			}, nil
		}
	}
	return targetTransitionSpec{}, fmt.Errorf("%w: action %q cannot transition from run status %q", ErrInvalidTargetRuntimeTransition, action, currentStatus)
}

func targetLifecycleDigestState(record targets.TargetRecord) []string {
	state, _ := json.Marshal(struct {
		LifecycleStatus                   string   `json:"lifecycle_status"`
		Name                              string   `json:"name"`
		TargetType                        string   `json:"target_type"`
		Host                              string   `json:"host"`
		BasePort                          *int     `json:"base_port"`
		ExecutionMonitoringInstanceLabels []string `json:"execution_monitoring_instance_labels"`
		RunStatus                         string   `json:"run_status"`
		Group                             string   `json:"group"`
		Labels                            []string `json:"labels"`
		Note                              string   `json:"note"`
	}{
		LifecycleStatus:                   record.LifecycleStatus,
		Name:                              record.Name,
		TargetType:                        record.TargetType,
		Host:                              record.Host,
		BasePort:                          record.BasePort,
		ExecutionMonitoringInstanceLabels: record.ExecutionMonitoringInstanceLabels,
		RunStatus:                         record.RunStatus,
		Group:                             record.Group,
		Labels:                            record.Labels,
		Note:                              record.Note,
	})
	return []string{string(state)}
}

func loadTargetLifecycleReviewTx(ctx context.Context, tx pgx.Tx, targetID string) (targets.TargetRecord, []assetlinks.DependencyImpact, string, error) {
	record, err := scanTarget(tx.QueryRow(ctx, `
		select `+targetSelectColumns+`
		from targets
		where target_id = $1`, targetID))
	if errors.Is(err, pgx.ErrNoRows) {
		return targets.TargetRecord{}, nil, "", targets.ErrTargetNotFound
	}
	if err != nil {
		return targets.TargetRecord{}, nil, "", fmt.Errorf("load target lifecycle review for %q: %w", targetID, err)
	}

	impacts, err := loadAssetDependencyImpacts(ctx, tx, nil, []string{targetID})
	if err != nil {
		return targets.TargetRecord{}, nil, "", err
	}
	digest := digestAssetManagementReview(assetlifecycle.ObjectTypeTarget, targetID, targetLifecycleDigestState(record), impacts)
	return record, impacts, digest, nil
}

func requireTargetLifecycleConfirmation(impacts []assetlinks.DependencyImpact, expectedDigest string, input assetlinks.GlobalActionConfirmation) error {
	if err := requireSharedAssetConfirmation(impacts, expectedDigest, input); err != nil {
		return err
	}
	if strings.TrimSpace(input.PreviewDigest) == "" || !input.ConfirmSharedImpact {
		for _, impact := range impacts {
			if impact.Classification == assetlinks.DependencyNeedsConfirmation {
				return assetlifecycle.ErrSharedImpactConfirmationRequired
			}
		}
	}
	return nil
}

func (r *PostgresTargetRepository) runTargetLifecycleAction(ctx context.Context, targetID, action string, confirmations ...assetlinks.GlobalActionConfirmation) (targets.TargetRecord, error) {
	if len(confirmations) > 1 {
		return targets.TargetRecord{}, fmt.Errorf("%w: at most one confirmation is allowed", ErrInvalidTargetRuntimeAction)
	}
	var confirmation assetlinks.GlobalActionConfirmation
	if len(confirmations) == 1 {
		confirmation = confirmations[0]
	}

	tx, err := beginAssetGraphTx(ctx, r.db.BeginTx)
	if err != nil {
		return targets.TargetRecord{}, fmt.Errorf("begin target %s transaction for %q: %w", action, targetID, err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := assertSourceWritable(ctx, tx, "target", targetID); err != nil {
		return targets.TargetRecord{}, err
	}

	current, impacts, digest, err := loadTargetLifecycleReviewTx(ctx, tx, targetID)
	if err != nil {
		return targets.TargetRecord{}, err
	}
	spec, err := targetTransitionForRecord(current, action)
	if err != nil {
		return targets.TargetRecord{}, err
	}
	if spec.noChange {
		if strings.TrimSpace(confirmation.PreviewDigest) != "" {
			confirmation.ConfirmSharedImpact = true
			err = requireSharedAssetConfirmation(impacts, digest, confirmation)
		}
	} else {
		err = requireTargetLifecycleConfirmation(impacts, digest, confirmation)
	}
	if err != nil {
		return targets.TargetRecord{}, err
	}

	record, _, err := transitionTargetTx(ctx, tx, targetID, action)
	if err != nil {
		return targets.TargetRecord{}, err
	}
	record, err = hydrateTargetRecord(ctx, tx, record, time.Now().UTC())
	if err != nil {
		return targets.TargetRecord{}, fmt.Errorf("hydrate target %s response for %q: %w", action, targetID, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return targets.TargetRecord{}, fmt.Errorf("commit target %s transaction for %q: %w", action, targetID, err)
	}
	return record, nil
}

func transitionTargetTx(ctx context.Context, tx pgx.Tx, targetID, action string) (targets.TargetRecord, bool, error) {
	if !validTargetRuntimeAction(action) {
		return targets.TargetRecord{}, false, fmt.Errorf("%w: %q", ErrInvalidTargetRuntimeAction, action)
	}
	if err := assertSourceWritable(ctx, tx, "target", targetID); err != nil {
		return targets.TargetRecord{}, false, err
	}

	current, err := scanTarget(tx.QueryRow(ctx, `
		select `+targetSelectColumns+`
		from targets
		where target_id = $1
		for update`, targetID))
	if errors.Is(err, pgx.ErrNoRows) {
		return targets.TargetRecord{}, false, targets.ErrTargetNotFound
	}
	if err != nil {
		return targets.TargetRecord{}, false, fmt.Errorf("lock target %q for %s: %w", targetID, action, err)
	}

	spec, err := targetTransitionForRecord(current, action)
	if err != nil {
		return targets.TargetRecord{}, false, err
	}
	if spec.noChange {
		record, err := scanTarget(tx.QueryRow(ctx, `update targets set control_revision=control_revision+1,updated_at=now() where target_id=$1 returning `+targetSelectColumns, targetID))
		return record, false, err
	}

	// The transaction may have waited for the graph lock; clock_timestamp in the
	// guarded write keeps the reset boundary at the actual transition.
	resetFreshness := spec.runStatus == targets.RunStatusEnabled && current.RunStatus != targets.RunStatusEnabled

	record, err := scanTarget(tx.QueryRow(ctx, `
		update targets
		set control_revision=control_revision+1, run_status = $2,
			lifecycle_status = $4,
			freshness_reset_at = case
				when $5 then clock_timestamp()
				else freshness_reset_at
			end,
			updated_at = now()
		where target_id = $1
			and run_status = $3
		returning `+targetSelectColumns,
		targetID,
		spec.runStatus,
		current.RunStatus,
		spec.lifecycleStatus,
		resetFreshness,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return targets.TargetRecord{}, false, fmt.Errorf("%w: target %q changed run status during %s", ErrInvalidTargetRuntimeTransition, targetID, action)
	}
	if err != nil {
		return targets.TargetRecord{}, false, fmt.Errorf("update target %q for %s: %w", targetID, action, err)
	}
	if err := insertTargetRuntimeEvent(ctx, tx, record, spec.eventType, spec.summary, current.RunStatus, monitoringEventProvenanceWeb); err != nil {
		return targets.TargetRecord{}, false, err
	}
	return record, true, nil
}

func (r *PostgresTargetRepository) SetTargetMaintenance(ctx context.Context, targetID string, confirmation ...assetlinks.GlobalActionConfirmation) (targets.TargetRecord, error) {
	return r.runTargetLifecycleAction(ctx, targetID, "maintenance", confirmation...)
}

func (r *PostgresTargetRepository) PauseTargetRun(ctx context.Context, targetID string, confirmation ...assetlinks.GlobalActionConfirmation) (targets.TargetRecord, error) {
	return r.runTargetLifecycleAction(ctx, targetID, "pause", confirmation...)
}

func (r *PostgresTargetRepository) ResumeTargetRun(ctx context.Context, targetID string, confirmation ...assetlinks.GlobalActionConfirmation) (targets.TargetRecord, error) {
	return r.runTargetLifecycleAction(ctx, targetID, "resume", confirmation...)
}

func (r *PostgresTargetRepository) ArchiveTarget(ctx context.Context, targetID string, confirmation ...assetlinks.GlobalActionConfirmation) (targets.TargetRecord, error) {
	return r.runTargetLifecycleAction(ctx, targetID, "archive", confirmation...)
}

func (r *PostgresTargetRepository) RestoreArchivedTargetToPaused(ctx context.Context, targetID string, confirmation ...assetlinks.GlobalActionConfirmation) (targets.TargetRecord, error) {
	return r.runTargetLifecycleAction(ctx, targetID, "restore_to_paused", confirmation...)
}

func (r *PostgresTargetRepository) ListProbeItems(ctx context.Context, targetID string) ([]targets.ProbeItemRecord, error) {
	if _, err := r.GetTarget(ctx, targetID); err != nil {
		return nil, err
	}

	rows, err := r.db.Query(ctx, `
		select `+probeItemSelectColumns+`
		from probe_items
		where target_id = $1
		order by created_at desc`, targetID)
	if err != nil {
		return nil, fmt.Errorf("query probe items for target %q: %w", targetID, err)
	}
	defer rows.Close()

	records := make([]targets.ProbeItemRecord, 0)
	for rows.Next() {
		record, err := scanProbeItem(rows)
		if err != nil {
			return nil, fmt.Errorf("scan probe item: %w", err)
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate probe items: %w", err)
	}

	return records, nil
}

func (r *PostgresTargetRepository) GetProbeMetadata(ctx context.Context, probeItemID string) (observations.ProbeMetadata, error) {
	return getProbeMetadata(ctx, r.db, probeItemID)
}

func (r *PostgresTargetRepository) CreateProbeItem(ctx context.Context, targetID string, input targets.CreateProbeItemInput) (targets.ProbeItemRecord, error) {
	tx, err := beginAssetGraphTx(ctx, r.db.BeginTx)
	if err != nil {
		return targets.ProbeItemRecord{}, fmt.Errorf("begin create probe item transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := assertTargetProbeWritable(ctx, tx, targetID); err != nil {
		return targets.ProbeItemRecord{}, err
	}

	probeItemID, err := ids.New("pb")
	if err != nil {
		return targets.ProbeItemRecord{}, fmt.Errorf("generate probe item id: %w", err)
	}

	config := input.Config
	if len(config) == 0 {
		config = json.RawMessage(`{}`)
	}

	record, err := scanProbeItem(tx.QueryRow(ctx, `
		insert into probe_items (
			probe_item_id,
			target_id,
			probe_kind,
			enabled,
			frequency_tier,
			timeout_seconds,
			config
		) values (
			$1,
			$2,
			$3,
			$4,
			$5,
			$6,
			$7::jsonb
		)
		returning `+probeItemSelectColumns,
		probeItemID,
		targetID,
		input.ProbeKind,
		input.Enabled,
		input.FrequencyTier,
		input.TimeoutSeconds,
		[]byte(config),
	))
	if err != nil {
		return targets.ProbeItemRecord{}, fmt.Errorf("create probe item for target %q: %w", targetID, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return targets.ProbeItemRecord{}, fmt.Errorf("commit create probe item transaction: %w", err)
	}
	return record, nil
}

// Use the database wall clock for a new probe generation rather than a
// transaction-start timestamp.
func (r *PostgresTargetRepository) UpdateProbeItem(ctx context.Context, targetID string, probeItemID string, input targets.UpdateProbeItemInput) (targets.ProbeItemRecord, error) {
	tx, err := beginAssetGraphTx(ctx, r.db.BeginTx)
	if err != nil {
		return targets.ProbeItemRecord{}, fmt.Errorf("begin update probe item transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := assertTargetProbeWritable(ctx, tx, targetID); err != nil {
		return targets.ProbeItemRecord{}, err
	}
	config := input.Config
	if len(config) == 0 {
		config = json.RawMessage(`{}`)
	}

	record, err := scanProbeItem(tx.QueryRow(ctx, `
		update probe_items
		set probe_kind = $3,
			enabled = $4,
			frequency_tier = $5,
			timeout_seconds = $6,
			config = $7::jsonb,
			freshness_reset_at = case
				when (enabled = false and $4 = true)
					or probe_kind is distinct from $3
					or config is distinct from $7::jsonb
				then clock_timestamp()
				else freshness_reset_at
			end,
			updated_at = now()
		where target_id = $1
			and probe_item_id = $2
		returning `+probeItemSelectColumns,
		targetID,
		probeItemID,
		input.ProbeKind,
		input.Enabled,
		input.FrequencyTier,
		input.TimeoutSeconds,
		[]byte(config),
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return targets.ProbeItemRecord{}, fmt.Errorf("%w: probe item %q under target %q", targets.ErrProbeItemNotFound, probeItemID, targetID)
	}
	if err != nil {
		return targets.ProbeItemRecord{}, fmt.Errorf("update probe item %q for target %q: %w", probeItemID, targetID, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return targets.ProbeItemRecord{}, fmt.Errorf("commit update probe item transaction: %w", err)
	}
	return record, nil
}

func (r *PostgresTargetRepository) DeleteProbeItem(ctx context.Context, targetID string, probeItemID string) error {
	tx, err := beginAssetGraphTx(ctx, r.db.BeginTx)
	if err != nil {
		return fmt.Errorf("begin delete probe item transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := assertTargetProbeWritable(ctx, tx, targetID); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `
		delete from probe_items
		where target_id = $1
			and probe_item_id = $2`, targetID, probeItemID)
	if err != nil {
		return fmt.Errorf("delete probe item %q for target %q: %w", probeItemID, targetID, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: probe item %q under target %q", targets.ErrProbeItemNotFound, probeItemID, targetID)
	}
	return tx.Commit(ctx)
}

// Probe existence checks and writes share the graph snapshot, including deletes
// whose database cascades remove raw observations and daily aggregates.
func assertTargetProbeWritable(ctx context.Context, tx pgx.Tx, targetID string) error {
	if err := assertSourceWritable(ctx, tx, "target", targetID); err != nil {
		return err
	}
	var exists bool
	if err := tx.QueryRow(ctx, `select exists(select 1 from targets where target_id=$1)`, targetID).Scan(&exists); err != nil {
		return fmt.Errorf("check probe target: %w", err)
	}
	if !exists {
		return targets.ErrTargetNotFound
	}
	return nil
}
