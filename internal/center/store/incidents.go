package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/ids"
	"houfeng/internal/center/incidents"
	"houfeng/internal/center/monitoringinstances"
	"houfeng/internal/center/targets"
)

type incidentStoreTx interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	QueryRow(context.Context, string, ...any) pgx.Row
	Commit(context.Context) error
	Rollback(context.Context) error
}

type ActiveIncidentListItem struct {
	IncidentID      string                  `json:"incident_id"`
	IncidentClass   incidents.IncidentClass `json:"incident_class"`
	ObjectType      incidents.ObjectType    `json:"object_type"`
	ObjectID        string                  `json:"object_id"`
	Severity        incidents.Severity      `json:"severity"`
	StartedAt       time.Time               `json:"started_at"`
	LastEvaluatedAt time.Time               `json:"last_evaluated_at"`
	SourceSummary   string                  `json:"source_summary"`
}

type IncidentsFilter struct {
	ObjectType      incidents.ObjectType
	ObjectID        string
	Severity        incidents.Severity
	Limit           int
	IncludeResolved bool
}

type PostgresIncidentRepository struct {
	beginTx func(context.Context, pgx.TxOptions) (incidentStoreTx, error)
	query   func(context.Context, string, ...any) (pgx.Rows, error)
}

// Summary projection changes non-key columns. Serialize it with competing
// writers while allowing the retention transaction's foreign-key KEY SHARE.
const incidentMonitoringInstanceRowVersionGuardSQL = `
	select xmin::text
	from monitoring_instances
	where monitoring_instance_id = $1
	for no key update`

const incidentTargetRowVersionGuardSQL = `
	select xmin::text
	from targets
	where target_id = $1
	for no key update`

func NewPostgresIncidentRepository(db *pgxpool.Pool) *PostgresIncidentRepository {
	return &PostgresIncidentRepository{
		beginTx: func(ctx context.Context, options pgx.TxOptions) (incidentStoreTx, error) {
			return db.BeginTx(ctx, options)
		},
		query: db.Query,
	}
}

func (r *PostgresIncidentRepository) ListActiveIncidents(ctx context.Context, filter IncidentsFilter) ([]ActiveIncidentListItem, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}

	args := []any{}
	conditions := []string{}
	if filter.ObjectType != "" {
		args = append(args, string(filter.ObjectType))
		conditions = append(conditions, fmt.Sprintf("object_type = $%d", len(args)))
	}
	if filter.ObjectID != "" {
		args = append(args, filter.ObjectID)
		conditions = append(conditions, fmt.Sprintf("object_id = $%d", len(args)))
	}
	if filter.Severity != "" {
		args = append(args, string(filter.Severity))
		conditions = append(conditions, fmt.Sprintf("severity = $%d", len(args)))
	}
	// Default behavior keeps the current contract: only return rows whose status
	// is "active". When IncludeResolved is true (e.g. monitoringInstance detail history drawer),
	// drop the status filter so historical/resolved rows are also returned.
	// Note: with V1's "delete on resolve" persistence, the active_incidents table
	// only contains active rows today; this contract change is forward-compatible
	// for a future schema that retains resolved rows.
	if !filter.IncludeResolved {
		args = append(args, incidents.IncidentStatusActive)
		conditions = append(conditions, fmt.Sprintf("status = $%d", len(args)))
	}
	args = append(args, limit)
	limitArg := len(args)

	query := `
		select incident_id, incident_class, object_type, object_id, severity, started_at, last_evaluated_at, source_summary
		from active_incidents`
	if len(conditions) > 0 {
		query += " where " + strings.Join(conditions, " and ")
	}
	query += fmt.Sprintf(` order by case severity
			when '严重' then 3
			when '告警' then 2
			when '关注' then 1
			else 0
		end desc, started_at desc, incident_id asc limit $%d`, limitArg)

	rows, err := r.query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query active incidents list: %w", err)
	}
	defer rows.Close()

	records := make([]ActiveIncidentListItem, 0)
	for rows.Next() {
		var record ActiveIncidentListItem
		if err := rows.Scan(
			&record.IncidentID,
			&record.IncidentClass,
			&record.ObjectType,
			&record.ObjectID,
			&record.Severity,
			&record.StartedAt,
			&record.LastEvaluatedAt,
			&record.SourceSummary,
		); err != nil {
			return nil, fmt.Errorf("scan active incidents list row: %w", err)
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate active incidents list: %w", err)
	}
	return records, nil
}

func (r *PostgresIncidentRepository) ApplyIncidentMutation(ctx context.Context, mutation incidents.IncidentMutation) error {
	if mutation.ExpectedObjectRowVersion == "" {
		return errors.New("incident mutation object row version is required")
	}
	tx, err := r.beginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return fmt.Errorf("begin incident mutation tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockAssetGraphForSync(ctx, tx); err != nil {
		return err
	}
	if err := assertIncidentSourceWritable(ctx, tx, mutation.ObjectType, mutation.ObjectID); err != nil {
		return err
	}

	if err := guardIncidentObjectRowVersion(ctx, tx, mutation); err != nil {
		return err
	}
	// Even an unchanged empty projection must advance xmin to fence older
	// evaluations. Check the actual active set under the guarded object lock.
	projected := false
	if len(mutation.Active) == 0 && len(mutation.Events) == 0 {
		projected, err = updateObjectSummary(ctx, tx, mutation.ObjectType, mutation.ObjectID, 0, string(incidents.SeverityNormal), "", true)
		if err != nil {
			return err
		}
	}
	if !projected {
		if err := replaceActiveIncidents(ctx, tx, mutation); err != nil {
			return err
		}
		if err := insertStateChangeEvents(ctx, tx, mutation.Events); err != nil {
			return err
		}
		if err := projectObjectSummary(ctx, tx, mutation.ObjectType, mutation.ObjectID); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit incident mutation tx: %w", err)
	}
	return nil
}

func guardIncidentObjectRowVersion(ctx context.Context, tx incidentStoreTx, mutation incidents.IncidentMutation) error {
	var query string
	switch mutation.ObjectType {
	case incidents.ObjectTypeMonitoringInstance:
		query = incidentMonitoringInstanceRowVersionGuardSQL
	case incidents.ObjectTypeTarget:
		query = incidentTargetRowVersionGuardSQL
	default:
		return fmt.Errorf("unsupported incident mutation object type %q", mutation.ObjectType)
	}

	var currentRowVersion string
	if err := tx.QueryRow(ctx, query, mutation.ObjectID).Scan(&currentRowVersion); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("incident mutation object not found: %w: %w", incidents.ErrIncidentProjectionObjectNotFound, err)
		}
		return fmt.Errorf("query incident mutation object row version: %w", err)
	}
	if currentRowVersion != mutation.ExpectedObjectRowVersion {
		return incidents.ErrIncidentProjectionConflict
	}
	return nil
}

func (r *PostgresIncidentRepository) AppendNotificationRecords(ctx context.Context, notifications []incidents.NotificationRecordWrite) error {
	tx, err := r.beginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return fmt.Errorf("begin notification append tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockAssetGraphForSync(ctx, tx); err != nil {
		return err
	}
	for _, notification := range notifications {
		if err := assertIncidentSourceWritable(ctx, tx, notification.ObjectType, notification.ObjectID); err != nil {
			return err
		}
	}

	if err := insertNotificationRecords(ctx, tx, notifications); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit notification append tx: %w", err)
	}
	return nil
}

func replaceActiveIncidents(ctx context.Context, tx incidentStoreTx, mutation incidents.IncidentMutation) error {
	if _, err := tx.Exec(ctx, `
		delete from active_incidents
		where object_type = $1 and object_id = $2`,
		string(mutation.ObjectType),
		mutation.ObjectID,
	); err != nil {
		return fmt.Errorf("delete active incidents for %s %q: %w", mutation.ObjectType, mutation.ObjectID, err)
	}

	for _, incident := range mutation.Active {
		if _, err := tx.Exec(ctx, `
			insert into active_incidents (
				incident_id,
				object_type,
				object_id,
				incident_class,
				severity,
				started_at,
				last_evaluated_at,
				status,
				source_summary
			) values ($1,$2,$3,$4,$5,$6,$7,$8,$9)
			on conflict (incident_id) do update set
				object_type = excluded.object_type,
				object_id = excluded.object_id,
				incident_class = excluded.incident_class,
				severity = excluded.severity,
				started_at = least(active_incidents.started_at, excluded.started_at),
				last_evaluated_at = excluded.last_evaluated_at,
				status = excluded.status,
				source_summary = excluded.source_summary`,
			incident.IncidentID,
			string(incident.ObjectType),
			incident.ObjectID,
			string(incident.IncidentClass),
			string(incident.Severity),
			incident.StartedAt,
			incident.LastEvaluatedAt,
			incident.Status,
			incident.SourceSummary,
		); err != nil {
			return fmt.Errorf("insert active incident %q: %w", incident.IncidentID, err)
		}
	}
	return nil
}

func insertStateChangeEvents(ctx context.Context, tx incidentStoreTx, events []incidents.StateChangeEventRecord) error {
	for _, event := range events {
		eventID, err := ids.New("evt")
		if err != nil {
			return fmt.Errorf("generate event id: %w", err)
		}
		recordedAt := time.Now().UTC().Truncate(time.Microsecond)
		var naturalRecovery *bool
		closureKind := ""
		if event.EventType == incidents.EventIncidentClosedByManagement {
			v := false
			naturalRecovery = &v
			closureKind = "management"
		}
		payload, err := marshalTask4MonitoringEventPayload(task4MonitoringEventPayload{
			ClosureKind: closureKind, ClosureReason: event.ClosureReason, NaturalRecovery: naturalRecovery,
			ObjectType:          event.ObjectType,
			EventType:           event.EventType,
			Severity:            event.Severity,
			EventAt:             event.CreatedAt,
			RecordedAt:          recordedAt,
			IsBackfilled:        event.IsBackfilled,
			Provenance:          monitoringEventProvenance(event.Provenance),
			ProducerVersion:     event.ProducerVersion,
			RuleVersion:         event.RuleVersion,
			PriorState:          event.PriorState,
			ResultingState:      event.ResultingState,
			CorrectionOfEventID: event.CorrectionOfEventID,
			IncidentID:          event.IncidentID,
			IncidentClass:       string(event.IncidentClass),
		})
		if err != nil {
			return fmt.Errorf("build event payload: %w", err)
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
			string(event.ObjectType),
			event.ObjectID,
			string(event.EventType),
			string(event.Severity),
			event.Summary,
			payload,
			recordedAt,
		); err != nil {
			return fmt.Errorf("insert state change event %q: %w", eventID, err)
		}
	}
	return nil
}

func insertNotificationRecords(ctx context.Context, tx incidentStoreTx, notifications []incidents.NotificationRecordWrite) error {
	for _, notification := range notifications {
		notificationID, err := ids.New("notif")
		if err != nil {
			return fmt.Errorf("generate notification id: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			insert into notification_records (
				notification_id,
				incident_id,
				object_type,
				object_id,
				channel,
				delivery_status,
				summary,
				sent_at
			) values ($1,$2,$3,$4,$5,$6,$7,$8)`,
			notificationID,
			notification.IncidentID,
			string(notification.ObjectType),
			notification.ObjectID,
			string(notification.Channel),
			string(notification.DeliveryStatus),
			notification.Summary,
			notification.SentAt,
		); err != nil {
			return fmt.Errorf("insert notification record %q: %w", notificationID, err)
		}
	}
	return nil
}

const incidentSummarySQL = `
		select
			count(*),
			coalesce((
				select severity
				from active_incidents
				where object_type = $1 and object_id = $2
				order by case severity
					when '严重' then 3
					when '告警' then 2
					when '关注' then 1
					else 0
				end desc, started_at desc
				limit 1
			), '正常'),
			coalesce((
				select source_summary
				from active_incidents
				where object_type = $1 and object_id = $2
				order by case severity
					when '严重' then 3
					when '告警' then 2
					when '关注' then 1
					else 0
				end desc, started_at desc
				limit 1
			), '')
		from active_incidents
		where object_type = $1 and object_id = $2`

const monitoringHealthUnavailableSQL = `lifecycle_status<>'已接入' or binding_status<>'已绑定' or monitoring_status<>'启用'
	or last_trusted_online_at is null or not exists (
		select 1 from host_samples hs where hs.monitoring_instance_id=monitoring_instances.monitoring_instance_id
		and hs.fingerprint=monitoring_instances.binding_fingerprint and hs.received_at >= monitoring_instances.binding_epoch_started_at)`

// Compare persisted values before display-time health overrides. This read
// never authorizes a write: repairs still use the original snapshot's CAS.
func (r *PostgresMonitoringInstanceRepository) MonitoringInstanceSummaryCurrent(ctx context.Context, id string) (bool, error) {
	var current bool
	err := r.db.QueryRow(ctx, `
		with projected(n, severity, summary) as (`+incidentSummarySQL+`)
		select current_active_incident_count = n and current_primary_issue_summary = summary
			and current_health_status = case when `+monitoringHealthUnavailableSQL+` then 'unknown' else severity end
		from monitoring_instances cross join projected where monitoring_instance_id = $2`,
		string(incidents.ObjectTypeMonitoringInstance), id).Scan(&current)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, incidents.ErrIncidentProjectionObjectNotFound
	}
	if err != nil {
		return false, fmt.Errorf("check monitoring instance incident summary: %w", err)
	}
	return current, nil
}

func projectObjectSummary(ctx context.Context, tx incidentStoreTx, objectType incidents.ObjectType, objectID string) error {
	var (
		count    int
		severity string
		summary  string
	)
	if err := tx.QueryRow(ctx, incidentSummarySQL, string(objectType), objectID).Scan(&count, &severity, &summary); err != nil {
		return fmt.Errorf("query incident summary for %s %q: %w", objectType, objectID, err)
	}

	updated, err := updateObjectSummary(ctx, tx, objectType, objectID, count, severity, summary, false)
	if err != nil {
		return err
	}
	if !updated {
		return fmt.Errorf("update %s summary %q: object not found", objectType, objectID)
	}
	return nil
}

func updateObjectSummary(ctx context.Context, tx incidentStoreTx, objectType incidents.ObjectType, objectID string, count int, severity, summary string, requireEmpty bool) (bool, error) {
	const instanceSQL = `
		update monitoring_instances
		set current_health_status = case when ` + monitoringHealthUnavailableSQL + ` then 'unknown' else $2 end,
			current_active_incident_count = $3,
			current_primary_issue_summary = $4,
			updated_at = now()
		where monitoring_instance_id = $1`
	const targetSQL = `
		update targets
		set current_health_status = case when lifecycle_status<>'active' or run_status<>'启用' then 'unknown' else $2 end,
			current_active_incident_count = $3,
			current_primary_issue_summary = $4,
			updated_at = now()
		where target_id = $1`
	const emptyGuard = ` and not exists (select 1 from active_incidents where object_type = $5 and object_id = $1)`
	var query, emptyQuery string
	switch objectType {
	case incidents.ObjectTypeMonitoringInstance:
		query, emptyQuery = instanceSQL, instanceSQL+emptyGuard
	case incidents.ObjectTypeTarget:
		query, emptyQuery = targetSQL, targetSQL+emptyGuard
	default:
		return false, fmt.Errorf("unsupported object type %q", objectType)
	}
	var tag pgconn.CommandTag
	var err error
	if requireEmpty {
		tag, err = tx.Exec(ctx, emptyQuery, objectID, severity, count, summary, string(objectType))
	} else {
		tag, err = tx.Exec(ctx, query, objectID, severity, count, summary)
	}
	if err != nil {
		return false, fmt.Errorf("update %s summary %q: %w", objectType, objectID, err)
	}
	return tag.RowsAffected() != 0, nil
}

func assertIncidentSourceWritable(ctx context.Context, tx incidentStoreTx, objectType incidents.ObjectType, objectID string) error {
	var err error
	switch objectType {
	case incidents.ObjectTypeMonitoringInstance:
		err = assertMonitoringSourceWritable(ctx, tx, objectID)
	case incidents.ObjectTypeTarget:
		err = assertSourceWritable(ctx, tx, "target", objectID)
	default:
		return fmt.Errorf("unsupported incident mutation object type %q", objectType)
	}
	if errors.Is(err, monitoringinstances.ErrMonitoringInstanceNotFound) || errors.Is(err, targets.ErrTargetNotFound) {
		return incidents.ErrIncidentProjectionObjectNotFound
	}
	return err
}
