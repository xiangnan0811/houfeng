package store

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/incidents"
	"houfeng/internal/center/retention"
	"houfeng/internal/center/telemetry"
	"houfeng/internal/contracts/agentapi"
)

// Each transaction moves a bounded number of input rows. It never deletes a
// row until its contribution has been merged into a durable window.
const telemetryRetentionBatch = 5000

type retentionQueryTx interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

type telemetryKey struct {
	instance, kind string
	at             time.Time
	span           int
}

type telemetryRaw struct {
	id       int64
	instance string
	sample   telemetry.Sample
}

func applyTelemetryRetention(ctx context.Context, tx retentionTx, q retentionQueryTx, policy retention.Policy, now time.Time, hostIO bool) (retention.Result, error) {
	now = now.UTC()
	rawCutoff := now.Add(-72 * time.Hour)
	probeCutoff := now.AddDate(0, 0, -policy.RawLayerDays)
	aggregateCutoff := startOfUTCDay(now.AddDate(0, 0, -policy.AggregateLayerDays))
	var result retention.Result

	hosts, err := loadTelemetryHosts(ctx, q, rawCutoff, now, hostIO)
	if err != nil {
		return result, err
	}
	result.Telemetry = true
	result.More = len(hosts) == telemetryRetentionBatch
	if len(hosts) != 0 {
		ids := make([]int64, len(hosts))
		type subjectDay struct {
			instance string
			day      time.Time
		}
		days := make(map[subjectDay]struct{})
		var instances []string
		var dayStarts []time.Time
		for i := range hosts {
			ids[i] = hosts[i].id
			key := subjectDay{hosts[i].instance, startOfUTCDay(hosts[i].sample.At)}
			if _, exists := days[key]; !exists {
				days[key] = struct{}{}
				instances = append(instances, key.instance)
				dayStarts = append(dayStarts, key.day)
			}
		}
		// The repeatable-read snapshot preserves the latest bound sample.
		// A new binding starts a new epoch, so it cannot make an already
		// selected old sample current; newly received samples are not selected.
		if err := markTelemetryEvents(ctx, q, hosts, ids); err != nil {
			return result, err
		}
		// A legacy daily baseline must be computed from the complete day before
		// the first contributing raw row is removed. Finalized days are immutable.
		start := time.Now()
		result.MonitoringInstanceAggregateRows, err = execRows(ctx, tx, telemetrySelectedHostDailySQL, "finalize host daily baselines", startOfUTCDay(now), rawCutoff, instances, dayStarts)
		result.Stages.AggregateHosts = time.Since(start)
		if err != nil {
			return result, err
		}
		if err = mergeTelemetryRaw(ctx, tx, hosts, "host", now); err != nil {
			return result, err
		}
		start = time.Now()
		result.DeletedHostSamples, err = execRows(ctx, tx, `delete from host_samples where id = any($1::bigint[])`, "delete compacted host samples", ids)
		result.Stages.DeleteHostSamples = time.Since(start)
		if err != nil {
			return result, err
		}
	}

	heartbeats, err := loadTelemetryHeartbeats(ctx, q, rawCutoff)
	if err != nil {
		return result, err
	}
	result.More = result.More || len(heartbeats) == telemetryRetentionBatch
	if len(heartbeats) != 0 {
		ids := make([]int64, len(heartbeats))
		for i := range heartbeats {
			ids[i] = heartbeats[i].id
		}
		if err = mergeTelemetryRaw(ctx, tx, heartbeats, "heartbeat", now); err != nil {
			return result, err
		}
		start := time.Now()
		result.DeletedHeartbeats, err = execRows(ctx, tx, `delete from monitoring_instance_heartbeats where id = any($1::bigint[])`, "delete compacted heartbeats", ids)
		result.Stages.DeleteHeartbeats = time.Since(start)
		if err != nil {
			return result, err
		}
	}
	more, err := promoteTelemetryWindows(ctx, tx, q, 300, 3600, now.AddDate(0, 0, -30))
	if err != nil {
		return result, err
	}
	result.More = result.More || more
	more, err = promoteTelemetryWindows(ctx, tx, q, 3600, 86400, now.AddDate(0, 0, -365))
	if err != nil {
		return result, err
	}
	result.More = result.More || more

	if policy.CompactOnly {
		return result, nil
	}
	start := time.Now()
	recent, err := execRows(ctx, tx, telemetryRecentHostDailySQL, "refresh recent host daily baselines", startOfUTCDay(now), rawCutoff, startOfUTCDay(rawCutoff))
	result.Stages.AggregateHosts += time.Since(start)
	result.MonitoringInstanceAggregateRows += recent
	if err != nil {
		return result, err
	}
	start = time.Now()
	result.TargetAggregateRows, err = execRows(ctx, tx, upsertTargetProbeDailyAggregatesSQL, "upsert target probe daily aggregates", startOfUTCDay(now), probeCutoff)
	result.Stages.AggregateProbes = time.Since(start)
	if err != nil {
		return result, err
	}
	start = time.Now()
	result.DeletedProbeObservations, err = execRows(ctx, tx, deleteExpiredProbeObservationsSQL, "delete expired probe observations", probeCutoff)
	result.Stages.DeleteProbeObservations = time.Since(start)
	if err != nil {
		return result, err
	}
	start = time.Now()
	result.DeletedMonitoringInstanceAggregates, err = execRows(ctx, tx, deleteExpiredMonitoringInstanceAggregatesSQL, "delete expired host baselines", aggregateCutoff)
	result.Stages.DeleteHostBuckets = time.Since(start)
	if err != nil {
		return result, err
	}
	start = time.Now()
	result.DeletedTargetAggregates, err = execRows(ctx, tx, deleteExpiredTargetAggregatesSQL, "delete expired probe buckets", aggregateCutoff)
	result.Stages.DeleteProbeBuckets = time.Since(start)
	return result, err
}

// Resolve the selected subject-days before fetching their complete raw inputs.
// OFFSET 0 keeps each lateral lookup as an indexed subject/day range rather
// than allowing a join plan that scans unrelated history.
const telemetrySelectedHostDailySQL = hostDailyAggregateSelectSQL + `
 from (with unfinalized_days as materialized (
   select day.instance_key, day.day_start from unnest($3::text[], $4::timestamptz[]) day(instance_key, day_start)
   where not exists (select 1 from monitoring_instance_host_sample_daily_aggregates done
     where done.monitoring_instance_id=day.instance_key
       and done.bucket_date=(day.day_start at time zone 'UTC')::date and done.finalized)
 ) select * from unfinalized_days) day
 cross join lateral (select h.* from host_samples h where h.monitoring_instance_id=day.instance_key
   and h.observed_at >= day.day_start and h.observed_at < day.day_start + interval '24 hours' offset 0) raw
 where observed_at < $1` + hostDailyAggregateUpsertSQL

// The fixed 72-hour window spans three complete UTC days before today. Exclude
// sealed subject-days before the indexed per-day reads, including the partial
// cutoff day whose survivors may remain raw.
const telemetryRecentHostDailySQL = hostDailyAggregateSelectSQL + `
 from (with unfinalized_days as materialized (
   select instance.monitoring_instance_id as instance_key, days.day_start
   from monitoring_instances instance
   cross join (values ($3::timestamptz), ($3::timestamptz + interval '24 hours'),
     ($3::timestamptz + interval '48 hours')) days(day_start)
   where days.day_start < $1 and not exists (select 1 from monitoring_instance_host_sample_daily_aggregates done
     where done.monitoring_instance_id=instance.monitoring_instance_id
       and done.bucket_date=(days.day_start at time zone 'UTC')::date and done.finalized)
 ) select * from unfinalized_days) day
 cross join lateral (select h.* from host_samples h where h.monitoring_instance_id=day.instance_key
   and h.observed_at >= day.day_start and h.observed_at < day.day_start + interval '24 hours' offset 0) raw
 where observed_at < $1` + hostDailyAggregateUpsertSQL

// Rows that establish the backfill status of older events remain raw until the
// event itself carries that fact; otherwise the existing dashboard loses it.
const telemetryPreserveLegacyEventSQL = ` and (not h.is_backfilled or not exists (
 select 1 from state_change_events e where e.object_type='monitoring_instance'
 and e.object_id=h.monitoring_instance_id
 and jsonb_typeof(e.payload->'is_backfilled') is distinct from 'boolean'
 and (case when jsonb_typeof(e.payload->'event_at')='string'
   then (e.payload->>'event_at')::timestamptz else e.created_at end)=h.observed_at))`

const telemetryHostValuesSQL = `
 select h.id, h.monitoring_instance_id, h.observed_at, h.received_at, h.agent_version,
        h.is_backfilled, h.maintenance_context, h.cpu_rates_valid, h.network_rates_valid,
        jsonb_build_object('cpu_usage_pct',h.cpu_usage_pct,'load_1',h.load_1,'load_5',h.load_5,'load_15',h.load_15,
          'mem_used_pct',h.mem_used_pct,'mem_available_bytes',h.mem_available_bytes,'mem_total_bytes',h.mem_total_bytes,
          'swap_used_pct',h.swap_used_pct,'disk_used_pct',h.disk_used_pct,'disk_total_bytes',h.disk_total_bytes,
          'inode_used_pct',h.inode_used_pct,'net_in_bytes_per_sec',h.net_in_bytes_per_sec,'net_out_bytes_per_sec',h.net_out_bytes_per_sec,
          'cpu_iowait_pct',h.cpu_iowait_pct,'cpu_steal_pct',h.cpu_steal_pct,'disk_read_bytes_per_sec',h.disk_read_bytes_per_sec,
          'disk_write_bytes_per_sec',h.disk_write_bytes_per_sec,'disk_busy_pct',h.disk_busy_pct,'uptime_seconds',h.uptime_seconds`
const telemetryHostIOSQL = `,
          'disk_await_ms',h.disk_await_ms,'disk_queue_depth',h.disk_queue_depth,
          'io_psi_some_pct',h.io_psi_some_pct,'io_psi_full_pct',h.io_psi_full_pct`
const telemetryHostSourceSQL = `)
 from monitoring_instances mi
 left join lateral (select latest.id from host_samples latest
     where latest.monitoring_instance_id=mi.monitoring_instance_id and mi.binding_fingerprint <> ''
       and latest.fingerprint=mi.binding_fingerprint and latest.received_at>=mi.binding_epoch_started_at
       and latest.observed_at <= $3 and latest.received_at <= $3
     order by latest.observed_at desc, latest.is_backfilled asc, latest.received_at desc, latest.id desc limit 1) current_host on true
 cross join lateral (select h.* from host_samples h
   where h.monitoring_instance_id=mi.monitoring_instance_id and h.observed_at < $1
     and h.id is distinct from current_host.id` + telemetryPreserveLegacyEventSQL + `
   order by h.observed_at, h.id limit $2) h
 limit $2`

func loadTelemetryHosts(ctx context.Context, q retentionQueryTx, cutoff, now time.Time, hostIO bool) ([]telemetryRaw, error) {
	query := telemetryHostValuesSQL + telemetryHostSourceSQL
	if hostIO {
		query = telemetryHostValuesSQL + telemetryHostIOSQL + telemetryHostSourceSQL
	}
	rows, err := q.Query(ctx, query, cutoff, telemetryRetentionBatch, now)
	if err != nil {
		return nil, fmt.Errorf("select host telemetry: %w", err)
	}
	defer rows.Close()
	var result []telemetryRaw
	for rows.Next() {
		var r telemetryRaw
		var cpuValid, netValid *bool
		var raw []byte
		if err := rows.Scan(&r.id, &r.instance, &r.sample.At, &r.sample.ReceivedAt, &r.sample.AgentVersion, &r.sample.Backfilled, &r.sample.Maintenance, &cpuValid, &netValid, &raw); err != nil {
			return nil, fmt.Errorf("scan host telemetry: %w", err)
		}
		var values map[string]json.RawMessage
		if err := json.Unmarshal(raw, &values); err != nil {
			return nil, fmt.Errorf("decode host telemetry: %w", err)
		}
		r.sample.Values = make(map[string]float64, len(values))
		for name, encoded := range values {
			var value float64
			if string(encoded) != "null" && json.Unmarshal(encoded, &value) == nil && !math.IsNaN(value) && !math.IsInf(value, 0) {
				if (name == "mem_total_bytes" || name == "disk_total_bytes") && value <= 0 {
					continue
				}
				if (name == "disk_await_ms" || name == "disk_queue_depth") && value < 0 {
					continue
				}
				if (name == "io_psi_some_pct" || name == "io_psi_full_pct") && (value < 0 || value > 100) {
					continue
				}
				r.sample.Values[name] = value
			}
		}
		validCPU := cpuValid == nil || *cpuValid
		for _, name := range []string{"cpu_usage_pct", "cpu_iowait_pct", "cpu_steal_pct"} {
			v, ok := r.sample.Values[name]
			validCPU = validCPU && ok && v >= 0 && v <= 100
		}
		if !validCPU {
			for _, name := range []string{"cpu_usage_pct", "cpu_iowait_pct", "cpu_steal_pct"} {
				delete(r.sample.Values, name)
			}
		}
		if netValid == nil || !*netValid {
			delete(r.sample.Values, "net_in_bytes_per_sec")
			delete(r.sample.Values, "net_out_bytes_per_sec")
		} else if strings.HasSuffix(r.sample.AgentVersion, agentapi.HostNetworkUplinkVersionSuffix) {
			r.sample.NetworkScope = "uplink"
		} else {
			r.sample.NetworkScope = "legacy"
		}
		result = append(result, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read host telemetry: %w", err)
	}
	return result, nil
}

// Mark the nearest preceding raw observation within one minute of a real
// monitoring-instance event. Event records themselves remain independently kept.
func markTelemetryEvents(ctx context.Context, q retentionQueryTx, samples []telemetryRaw, ids []int64) error {
	rows, err := q.Query(ctx, `select h.id from host_samples h
		where h.id = any($1::bigint[]) and exists (
		 select 1 from state_change_events e
		 cross join lateral (select case when jsonb_typeof(e.payload->'event_at')='string'
		   then (e.payload->>'event_at')::timestamptz else e.created_at end as at) event
		 where e.object_type='monitoring_instance' and e.object_id=h.monitoring_instance_id
		   and event.at >= h.observed_at and event.at <= h.observed_at + interval '1 minute'
		   and not exists (select 1 from host_samples later
		     where later.monitoring_instance_id=h.monitoring_instance_id
		       and later.observed_at <= event.at and (later.observed_at,later.id) > (h.observed_at,h.id)))`, ids)
	if err != nil {
		return fmt.Errorf("select telemetry event boundaries: %w", err)
	}
	defer rows.Close()
	marked := make(map[int64]bool)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return fmt.Errorf("scan telemetry event boundary: %w", err)
		}
		marked[id] = true
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read telemetry event boundaries: %w", err)
	}
	for i := range samples {
		samples[i].sample.Event = marked[samples[i].id]
	}
	return nil
}

// Keep the full live recovery prefix and latest subject evidence when compacting.
const telemetryHeartbeatRowsSQL = `
  select h.id, h.monitoring_instance_id, case when h.is_backfilled then h.observed_at else h.received_at end,
        h.received_at, h.agent_version, h.is_backfilled
 from monitoring_instances mi
 cross join lateral (select count(*) n, min(observed_at) oldest_observed, min(received_at) oldest_received from (
   select observed_at, received_at from monitoring_instance_heartbeats p
   where p.monitoring_instance_id=mi.monitoring_instance_id and not p.is_backfilled
   order by p.received_at desc, p.id desc limit $2) prefix) recovery
 left join lateral (select latest.id from monitoring_instance_heartbeats latest
   where latest.monitoring_instance_id=mi.monitoring_instance_id
   order by latest.observed_at desc, latest.is_backfilled asc, latest.received_at desc, latest.id desc limit 1) current_heartbeat on true
 cross join lateral (select h.* from monitoring_instance_heartbeats h
   where h.monitoring_instance_id=mi.monitoring_instance_id and h.observed_at < $1
     and (h.is_backfilled or (recovery.n = $2 and h.received_at < recovery.oldest_received and h.observed_at <= recovery.oldest_observed))
     and h.id is distinct from current_heartbeat.id` + telemetryPreserveLegacyEventSQL + `
   order by h.observed_at, h.id limit $3) h
 limit $3`

func loadTelemetryHeartbeats(ctx context.Context, q retentionQueryTx, rawCutoff time.Time) ([]telemetryRaw, error) {
	rows, err := q.Query(ctx, telemetryHeartbeatRowsSQL, rawCutoff, incidents.HeartbeatRecoveryCandidateLimit, telemetryRetentionBatch)
	if err != nil {
		return nil, fmt.Errorf("select heartbeat telemetry: %w", err)
	}
	defer rows.Close()
	var result []telemetryRaw
	for rows.Next() {
		var r telemetryRaw
		if err := rows.Scan(&r.id, &r.instance, &r.sample.At, &r.sample.ReceivedAt, &r.sample.AgentVersion, &r.sample.Backfilled); err != nil {
			return nil, fmt.Errorf("scan heartbeat telemetry: %w", err)
		}
		result = append(result, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read heartbeat telemetry: %w", err)
	}
	return result, nil
}

// A transition may straddle a batch, a five-minute boundary or UTC midnight.
// Read the preceding real observation once per affected instance. Archive
// endpoints are retained even when interior observations are downsampled.
const telemetryPredecessorSQL = `
 with recent as (
   select payload from public.telemetry_windows
   where monitoring_instance_id=$1 and kind='host' and bucket_at < $2
   order by bucket_at desc,span_seconds limit 4
 ), candidates as (
   select point, (point->>'At')::timestamptz at_time from recent
   cross join lateral jsonb_array_elements(payload->'Points') point
   where (point->>'At')::timestamptz < $2
   union all
   (select jsonb_build_object('At',observed_at,'Maintenance',maintenance_context,
      'Values',jsonb_strip_nulls(jsonb_build_object('uptime_seconds',uptime_seconds,
      'mem_total_bytes',nullif(mem_total_bytes,0),'disk_total_bytes',nullif(disk_total_bytes,0)))), observed_at
    from host_samples where monitoring_instance_id=$1 and observed_at < $2
    order by observed_at desc,id desc limit 1)
 ) select point from candidates order by at_time desc limit 1`

func markBatchTransitions(ctx context.Context, tx retentionTx, rows []telemetryRaw) error {
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.instance != b.instance {
			return a.instance < b.instance
		}
		if a.sample.At.Equal(b.sample.At) {
			return a.id < b.id
		}
		return a.sample.At.Before(b.sample.At)
	})
	for i := range rows {
		row := &rows[i]
		if i > 0 && rows[i-1].instance == row.instance {
			telemetry.MarkTransition(rows[i-1].sample, &row.sample)
			continue
		}
		var prev telemetry.Sample
		err := tx.QueryRow(ctx, telemetryPredecessorSQL, row.instance, row.sample.At).Scan(&prev)
		if err == pgx.ErrNoRows {
			continue
		}
		if err != nil {
			return fmt.Errorf("load previous host state: %w", err)
		}
		telemetry.MarkTransition(prev, &row.sample)
	}
	return nil
}

func mergeTelemetryRaw(ctx context.Context, tx retentionTx, rows []telemetryRaw, kind string, now time.Time) error {
	if kind == "host" {
		if err := markBatchTransitions(ctx, tx, rows); err != nil {
			return err
		}
	}
	groups := make(map[telemetryKey][]telemetry.Sample)
	for _, row := range rows {
		span := 3600
		if kind == "host" {
			span = 300
			if row.sample.At.Before(now.AddDate(0, 0, -365)) {
				span = 86400
			} else if row.sample.At.Before(now.AddDate(0, 0, -30)) {
				span = 3600
			}
		}
		key := telemetryKey{row.instance, kind, row.sample.At.UTC().Truncate(time.Duration(span) * time.Second), span}
		groups[key] = append(groups[key], row.sample)
	}
	for key, samples := range groups {
		var window telemetry.Window
		if kind == "host" {
			window = telemetry.Compress(samples)
		} else {
			sort.SliceStable(samples, func(i, j int) bool { return samples[i].At.Before(samples[j].At) })
			window = telemetry.Heartbeats(samples)
		}
		if err := mergeTelemetryWindow(ctx, tx, key, window); err != nil {
			return err
		}
	}
	return nil
}

func mergeTelemetryWindow(ctx context.Context, tx retentionTx, key telemetryKey, window telemetry.Window) error {
	var payload []byte
	err := tx.QueryRow(ctx, `select payload from public.telemetry_windows where monitoring_instance_id=$1 and kind=$2 and bucket_at=$3 and span_seconds=$4 for update`, key.instance, key.kind, key.at, key.span).Scan(&payload)
	if err != nil && err != pgx.ErrNoRows {
		return fmt.Errorf("read telemetry window: %w", err)
	}
	if err == nil {
		var previous telemetry.Window
		if err := json.Unmarshal(payload, &previous); err != nil {
			return fmt.Errorf("decode telemetry window: %w", err)
		}
		window = telemetry.Merge(previous, window)
	}
	payload, err = json.Marshal(window)
	if err != nil {
		return fmt.Errorf("encode telemetry window: %w", err)
	}
	_, err = tx.Exec(ctx, `insert into public.telemetry_windows(monitoring_instance_id,kind,bucket_at,span_seconds,payload) values($1,$2,$3,$4,$5::jsonb) on conflict(monitoring_instance_id,kind,bucket_at,span_seconds) do update set payload=excluded.payload`, key.instance, key.kind, key.at, key.span, payload)
	if err != nil {
		return fmt.Errorf("save telemetry window: %w", err)
	}
	return nil
}

type storedTelemetryWindow struct {
	key     telemetryKey
	payload []byte
}

func promoteTelemetryWindows(ctx context.Context, tx retentionTx, q retentionQueryTx, from, to int, cutoff time.Time) (bool, error) {
	rows, err := q.Query(ctx, `select monitoring_instance_id,kind,bucket_at,span_seconds,payload from public.telemetry_windows where kind='host' and span_seconds=$1 and bucket_at <= $2 order by bucket_at,monitoring_instance_id limit $3`, from, cutoff.Add(-time.Duration(from)*time.Second), telemetryRetentionBatch)
	if err != nil {
		return false, fmt.Errorf("select telemetry windows for promotion: %w", err)
	}
	var items []storedTelemetryWindow
	for rows.Next() {
		var item storedTelemetryWindow
		if err := rows.Scan(&item.key.instance, &item.key.kind, &item.key.at, &item.key.span, &item.payload); err != nil {
			rows.Close()
			return false, fmt.Errorf("scan telemetry window: %w", err)
		}
		items = append(items, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return false, fmt.Errorf("read telemetry windows: %w", err)
	}
	for _, item := range items {
		var window telemetry.Window
		if err := json.Unmarshal(item.payload, &window); err != nil {
			return false, fmt.Errorf("decode promoted telemetry: %w", err)
		}
		target := telemetryKey{item.key.instance, item.key.kind, item.key.at.UTC().Truncate(time.Duration(to) * time.Second), to}
		if err := mergeTelemetryWindow(ctx, tx, target, window); err != nil {
			return false, err
		}
		if _, err := tx.Exec(ctx, `delete from public.telemetry_windows where monitoring_instance_id=$1 and kind=$2 and bucket_at=$3 and span_seconds=$4`, item.key.instance, item.key.kind, item.key.at, item.key.span); err != nil {
			return false, fmt.Errorf("delete promoted telemetry window: %w", err)
		}
	}
	return len(items) == telemetryRetentionBatch, nil
}
