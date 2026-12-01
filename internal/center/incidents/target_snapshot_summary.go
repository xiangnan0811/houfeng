package incidents

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"time"

	"houfeng/internal/center/runtimefacts"
	"houfeng/internal/contracts/agentapi"
)

type ProbeSeriesSummary struct {
	Head         runtimefacts.ProbeObservation
	FailureCount int64
	SuccessCount int64
}

type LatencySeriesSummary struct {
	ProbeItemID          string
	MonitoringInstanceID string
	Count                int64
	Total                float64
	Newest, Oldest       time.Time
}

type TargetTrendSummary struct {
	Head      *runtimefacts.ProbeObservation
	Items     []LatencySeriesSummary
	Executors []LatencySeriesSummary
}

func summarizeProbeSeries(observations []runtimefacts.ProbeObservation) []ProbeSeriesSummary {
	groups := groupProbeSeries(observations)
	out := make([]ProbeSeriesSummary, 0, len(groups))
	for _, group := range groups {
		out = append(out, ProbeSeriesSummary{Head: group[0], FailureCount: int64(len(leadingUnsuppressedFailureObservations(group))), SuccessCount: int64(consecutiveResults(group, agentapi.ProbeResultSuccess))})
	}
	return out
}

func summarizeTargetTrend(observations []runtimefacts.ProbeObservation) TargetTrendSummary {
	observations = normalizeProbeObservations(observations)
	var out TargetTrendSummary
	if len(observations) == 0 {
		return out
	}
	out.Head = &observations[0]
	items := make(map[string]*LatencySeriesSummary)
	type executorKey struct{ item, executor string }
	executors := make(map[executorKey]*LatencySeriesSummary)
	add := func(s *LatencySeriesSummary, observation runtimefacts.ProbeObservation) {
		if s.Count == 0 {
			s.Newest = observation.ObservedAt
		}
		s.Oldest = observation.ObservedAt
		s.Count++
		s.Total += float64(*observation.LatencyMS)
	}
	for _, observation := range observations {
		if observation.MaintenanceContext || observation.IsBackfilled || observation.ResultKind != agentapi.ProbeResultSuccess || observation.LatencyMS == nil || observation.ProbeItemID == "" {
			continue
		}
		item := items[observation.ProbeItemID]
		if item == nil {
			item = &LatencySeriesSummary{ProbeItemID: observation.ProbeItemID}
			items[observation.ProbeItemID] = item
		}
		add(item, observation)
		key := executorKey{observation.ProbeItemID, observation.MonitoringInstanceID}
		executor := executors[key]
		if executor == nil {
			executor = &LatencySeriesSummary{ProbeItemID: observation.ProbeItemID, MonitoringInstanceID: observation.MonitoringInstanceID}
			executors[key] = executor
		}
		add(executor, observation)
	}
	for _, item := range items {
		out.Items = append(out.Items, *item)
	}
	for _, executor := range executors {
		out.Executors = append(out.Executors, *executor)
	}
	return out
}

const incidentProbeSeriesSummarySQL = `
	with ranked as (
		select po.probe_item_id, po.monitoring_instance_id, pi.probe_kind, po.observed_at,
			po.received_at, po.id, po.is_backfilled, po.maintenance_context, po.result_kind,
			po.tls_expiry_days, coalesce(po.error_summary, '') as error_summary,
			row_number() over w as rn,
			sum(case when po.result_kind = 'failure' and not po.maintenance_context and not po.is_backfilled then 0 else 1 end) over w as failure_breaks,
			sum(case when po.result_kind = 'success' then 0 else 1 end) over w as success_breaks
		from probe_observations po join probe_items pi on pi.probe_item_id = po.probe_item_id
		where po.target_id = $1 and po.observed_at >= $2
		window w as (partition by po.probe_item_id || '|' || po.monitoring_instance_id
			order by po.observed_at desc, po.is_backfilled asc, po.received_at desc, po.id desc rows unbounded preceding)
	), totals as (
		select probe_item_id || '|' || monitoring_instance_id as series_key,
			count(*) filter (where failure_breaks = 0) as failure_count,
			count(*) filter (where success_breaks = 0) as success_count
		from ranked group by series_key
	)
	select r.probe_item_id, r.monitoring_instance_id, r.probe_kind, r.observed_at,
		r.received_at, r.is_backfilled, r.maintenance_context, r.result_kind,
		r.tls_expiry_days, r.error_summary, t.failure_count, t.success_count
	from ranked r join totals t on t.series_key = r.probe_item_id || '|' || r.monitoring_instance_id
	where r.rn = 1`

func (r *PostgresSnapshotReader) ListProbeSeriesSummaries(ctx context.Context, targetID string, since time.Time) ([]ProbeSeriesSummary, error) {
	rows, err := r.db.Query(ctx, incidentProbeSeriesSummarySQL, targetID, since)
	if err != nil {
		return nil, fmt.Errorf("query probe series summaries for %q: %w", targetID, err)
	}
	defer rows.Close()
	var out []ProbeSeriesSummary
	for rows.Next() {
		var series ProbeSeriesSummary
		h := &series.Head
		if err := rows.Scan(&h.ProbeItemID, &h.MonitoringInstanceID, &h.ProbeKind, &h.ObservedAt,
			&h.ReceivedAt, &h.IsBackfilled, &h.MaintenanceContext, &h.ResultKind, &h.TLSExpiryDays,
			&h.ErrorSummary, &series.FailureCount, &series.SuccessCount); err != nil {
			return nil, fmt.Errorf("scan probe series summary: %w", err)
		}
		out = append(out, series)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate probe series summaries: %w", err)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Head.ProbeItemID+"|"+out[i].Head.MonitoringInstanceID < out[j].Head.ProbeItemID+"|"+out[j].Head.MonitoringInstanceID
	})
	return out, nil
}

const incidentTargetTrendSummarySQL = `
	with samples as materialized (
		select po.probe_item_id, po.monitoring_instance_id, po.observed_at, po.received_at, po.id,
			po.is_backfilled, po.maintenance_context, po.result_kind, po.latency_ms
		from probe_observations po join probe_items pi on pi.probe_item_id = po.probe_item_id
		where po.target_id = $1 and po.observed_at >= $2
	), head as (
		select observed_at, maintenance_context, is_backfilled from samples
		order by observed_at desc, is_backfilled asc, received_at desc, id desc limit 1
	), series as (
		select probe_item_id, monitoring_instance_id, grouping(monitoring_instance_id) as item_total,
			count(*) as count, sum(latency_ms::float8 order by observed_at desc, is_backfilled asc, received_at desc, id desc) as total,
			max(observed_at) as newest, min(observed_at) as oldest
		from samples
		where not maintenance_context and not is_backfilled and result_kind = 'success'
			and latency_ms is not null and probe_item_id <> ''
		group by grouping sets ((probe_item_id), (probe_item_id, monitoring_instance_id))
	)
	select h.observed_at, h.maintenance_context, h.is_backfilled,
		s.probe_item_id, s.monitoring_instance_id, s.item_total, s.count, s.total, s.newest, s.oldest
	from head h left join series s on true`

func (r *PostgresSnapshotReader) GetTargetTrendSummary(ctx context.Context, targetID string, since time.Time) (TargetTrendSummary, error) {
	rows, err := r.db.Query(ctx, incidentTargetTrendSummarySQL, targetID, since)
	if err != nil {
		return TargetTrendSummary{}, fmt.Errorf("query target trend summary for %q: %w", targetID, err)
	}
	defer rows.Close()
	var out TargetTrendSummary
	for rows.Next() {
		var head runtimefacts.ProbeObservation
		var itemID, executorID sql.NullString
		var itemTotal, count sql.NullInt64
		var total sql.NullFloat64
		var newest, oldest *time.Time
		if err := rows.Scan(&head.ObservedAt, &head.MaintenanceContext, &head.IsBackfilled, &itemID, &executorID, &itemTotal, &count, &total, &newest, &oldest); err != nil {
			return TargetTrendSummary{}, fmt.Errorf("scan target trend summary: %w", err)
		}
		out.Head = &head
		if !itemID.Valid {
			continue
		}
		series := LatencySeriesSummary{ProbeItemID: itemID.String, MonitoringInstanceID: executorID.String, Count: count.Int64, Total: total.Float64, Newest: *newest, Oldest: *oldest}
		if itemTotal.Int64 == 1 {
			out.Items = append(out.Items, series)
		} else {
			out.Executors = append(out.Executors, series)
		}
	}
	if err := rows.Err(); err != nil {
		return TargetTrendSummary{}, fmt.Errorf("iterate target trend summary: %w", err)
	}
	return out, nil
}
