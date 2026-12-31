package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/telemetry"
	"houfeng/internal/contracts/agentapi"
)

// MonitoringInstanceSparklinesRepository provides downsampled metric time-series for all
// active monitoring instances, grouped by monitoring_instance_id. Each metric returns exactly downSample
// bucket-level average values spanning the window [since, now]. A nil bucket indicates
// missing or incompatible data, including a network scope transition.
type MonitoringInstanceSparklinesRepository interface {
	GetMonitoringInstanceSparklines(ctx context.Context, metrics []string, since time.Time, downsample int) (map[string]map[string][]*float64, error)
}

type sparklinesQueryer interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

// PostgresMonitoringInstanceSparklinesRepository implements MonitoringInstanceSparklinesRepository against
// the host_samples table.
type PostgresMonitoringInstanceSparklinesRepository struct {
	db                  sparklinesQueryer
	hasTelemetryWindows bool
}

func NewPostgresMonitoringInstanceSparklinesRepository(db *pgxpool.Pool) *PostgresMonitoringInstanceSparklinesRepository {
	return &PostgresMonitoringInstanceSparklinesRepository{db: db}
}

// ValidSparklineMetrics contains every numeric column in host_samples that can
// be requested as a sparkline metric. The key is the snake_case column name
// matching the JSON tag used by runtimefacts.HostSample.
var ValidSparklineMetrics = map[string]bool{
	"cpu_usage_pct":            true,
	"load_1":                   true,
	"load_5":                   true,
	"load_15":                  true,
	"mem_used_pct":             true,
	"mem_available_bytes":      true,
	"mem_total_bytes":          true,
	"swap_used_pct":            true,
	"disk_used_pct":            true,
	"disk_total_bytes":         true,
	"inode_used_pct":           true,
	"net_in_bytes_per_sec":     true,
	"net_out_bytes_per_sec":    true,
	"cpu_iowait_pct":           true,
	"cpu_steal_pct":            true,
	"disk_read_bytes_per_sec":  true,
	"disk_write_bytes_per_sec": true,
	"disk_busy_pct":            true,
	"uptime_seconds":           true,
}

const monitoringSparklineSampleColumns = `
			observed_at,
			cpu_usage_pct,
			load_1,
			load_5,
			load_15,
			mem_used_pct,
			mem_available_bytes,
			mem_total_bytes,
			swap_used_pct,
			disk_used_pct,
			disk_total_bytes,
			inode_used_pct,
			net_in_bytes_per_sec,
			net_out_bytes_per_sec,
			cpu_iowait_pct,
			cpu_steal_pct,
			disk_read_bytes_per_sec,
			disk_write_bytes_per_sec,
			disk_busy_pct,
			uptime_seconds,
			cpu_rates_valid,
			case when $2::boolean then network_rates_valid end as network_rates_valid,
			case when $2::boolean then right(agent_version, length($3::text)) = $3 end as network_uplink`

const getMonitoringInstanceSparklinesSQL = `
	select monitoring_instance_id, ` + monitoringSparklineSampleColumns + `
	from host_samples
	where observed_at >= $1
	order by monitoring_instance_id, observed_at, id`

// Each sample has an instance foreign key. Enumerate those instances and scan
// each time range in order so the instance/time index bounds the list read.
const getRecentMonitoringInstanceSparklinesSQL = `
	select mi.monitoring_instance_id, hs.*
	from monitoring_instances mi
	cross join lateral (
		select ` + monitoringSparklineSampleColumns + `
		from host_samples
		where monitoring_instance_id = mi.monitoring_instance_id
			and observed_at >= $1
		order by observed_at, id
	) hs`

// Keep the same per-instance ordered scan as the raw path. Sequence numbers
// preserve its addition order (including ties) through the grouping sort.
const listSparklineBucketsSQL = `
	select mi.monitoring_instance_id, b.*
	from monitoring_instances mi
	cross join lateral (
		select bucket,
			coalesce(sum(cpu order by seq), 0), count(cpu),
			coalesce(sum(mem order by seq), 0), count(mem),
			coalesce(sum(disk order by seq), 0), count(disk)
		from (
			select width_bucket(observed_at, $2::timestamptz[]) as bucket,
				row_number() over (order by observed_at, id) as seq,
				case when cpu_rates_valid is not false and cpu_usage_pct between 0 and 100
					and cpu_iowait_pct between 0 and 100 and cpu_steal_pct between 0 and 100
					then cpu_usage_pct end as cpu,
				case when mem_used_pct > '-Infinity' and mem_used_pct < 'Infinity' then mem_used_pct end as mem,
				case when disk_used_pct > '-Infinity' and disk_used_pct < 'Infinity' then disk_used_pct end as disk
			from host_samples
			where monitoring_instance_id = mi.monitoring_instance_id and observed_at >= $1
		) samples
		group by bucket
	) b`

// width_bucket counts crossed thresholds. Find the first representable PostgreSQL
// instant in each next bucket using the raw path's nanosecond float arithmetic.
func listSparklineThresholds(since time.Time, duration time.Duration) []time.Time {
	thresholds := make([]time.Time, 23)
	for i := range thresholds {
		at := since.Add(duration * time.Duration(i+1) / 24).Truncate(time.Microsecond)
		if int(float64(at.Sub(since))/float64(duration)*24) <= i {
			at = at.Add(time.Microsecond)
		}
		thresholds[i] = at
	}
	return thresholds
}

func (r *PostgresMonitoringInstanceSparklinesRepository) GetMonitoringInstanceSparklines(ctx context.Context, metrics []string, since time.Time, downsample int) (map[string]map[string][]*float64, error) {
	if pool, ok := r.db.(*pgxpool.Pool); ok {
		tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
		if err != nil {
			return nil, fmt.Errorf("begin sparkline history snapshot: %w", err)
		}
		defer tx.Rollback(ctx)
		var hasWindows bool
		if err := tx.QueryRow(ctx, `select to_regclass('public.telemetry_windows') is not null`).Scan(&hasWindows); err != nil {
			return nil, fmt.Errorf("detect telemetry history: %w", err)
		}
		if since.Year() == 1 {
			query := `select min(observed_at) from host_samples`
			if hasWindows {
				query = `select least((select min(observed_at) from host_samples), (select min(bucket_at) from public.telemetry_windows where kind='host'))`
			}
			var earliest sql.NullTime
			if err := tx.QueryRow(ctx, query).Scan(&earliest); err != nil {
				return nil, fmt.Errorf("query earliest sparkline history: %w", err)
			}
			if earliest.Valid {
				since = earliest.Time
			} else {
				since = time.Now().Add(-24 * time.Hour)
			}
		}
		snapshot := &PostgresMonitoringInstanceSparklinesRepository{db: tx, hasTelemetryWindows: hasWindows}
		result, err := snapshot.getMonitoringInstanceSparklines(ctx, metrics, since, downsample)
		if err != nil {
			return nil, err
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, fmt.Errorf("commit sparkline history snapshot: %w", err)
		}
		return result, nil
	}
	return r.getMonitoringInstanceSparklines(ctx, metrics, since, downsample)
}

func (r *PostgresMonitoringInstanceSparklinesRepository) getMonitoringInstanceSparklines(ctx context.Context, metrics []string, since time.Time, downsample int) (map[string]map[string][]*float64, error) {
	if downsample <= 0 {
		return nil, fmt.Errorf("downsample must be positive, got %d", downsample)
	}

	list := downsample == 24 && time.Since(since) < 48*time.Hour && len(metrics) == 3 &&
		slices.Contains(metrics, "cpu_usage_pct") && slices.Contains(metrics, "mem_used_pct") && slices.Contains(metrics, "disk_used_pct")
	return r.readSparklineHistory(ctx, metrics, since, time.Time{}, downsample, list)
}

func (r *PostgresMonitoringInstanceSparklinesRepository) readSparklineHistory(ctx context.Context, metrics []string, since, now time.Time, downsample int, list bool) (map[string]map[string][]*float64, error) {
	var rows pgx.Rows
	var err error
	if list {
		if now.IsZero() {
			now = time.Now()
		}
		if !now.After(since) {
			return map[string]map[string][]*float64{}, nil
		}
		rows, err = r.db.Query(ctx, listSparklineBucketsSQL, since, listSparklineThresholds(since, now.Sub(since)))
	} else {
		// Longer windows can visit the same pages repeatedly with per-instance scans.
		query := getMonitoringInstanceSparklinesSQL
		if time.Since(since) < 48*time.Hour {
			query = getRecentMonitoringInstanceSparklinesSQL
		}
		wantsNetwork := slices.Contains(metrics, "net_in_bytes_per_sec") || slices.Contains(metrics, "net_out_bytes_per_sec")
		rows, err = r.db.Query(ctx, query, since, wantsNetwork, agentapi.HostNetworkUplinkVersionSuffix)
	}
	if err != nil {
		return nil, fmt.Errorf("query host_samples for sparklines: %w", err)
	}
	defer rows.Close()

	// Build metric index (column position in the scan) from the fixed query order.
	metricIndex := func(m string) int {
		switch m {
		case "cpu_usage_pct":
			return 0
		case "load_1":
			return 1
		case "load_5":
			return 2
		case "load_15":
			return 3
		case "mem_used_pct":
			return 4
		case "mem_available_bytes":
			return 5
		case "mem_total_bytes":
			return 6
		case "swap_used_pct":
			return 7
		case "disk_used_pct":
			return 8
		case "disk_total_bytes":
			return 9
		case "inode_used_pct":
			return 10
		case "net_in_bytes_per_sec":
			return 11
		case "net_out_bytes_per_sec":
			return 12
		case "cpu_iowait_pct":
			return 13
		case "cpu_steal_pct":
			return 14
		case "disk_read_bytes_per_sec":
			return 15
		case "disk_write_bytes_per_sec":
			return 16
		case "disk_busy_pct":
			return 17
		case "uptime_seconds":
			return 18
		default:
			return -1
		}
	}

	// Pre-build a list of metric indices for efficient scanning.
	var metricIndices []int
	if !list {
		metricIndices = make([]int, len(metrics))
		for i, m := range metrics {
			metricIndices[i] = metricIndex(m)
		}
	}
	if now.IsZero() {
		now = time.Now()
	}
	windowDuration := now.Sub(since)
	if windowDuration <= 0 {
		return map[string]map[string][]*float64{}, nil
	}

	// Accumulators: per-monitoring instance -> per-metric -> per-bucket -> (sum, count)
	type bucketAcc struct {
		sum           float64
		count         int
		networkScopes uint8
	}
	type metricAcc map[string][]bucketAcc // metric name -> bucket slice
	monitoringInstanceAcc := make(map[string]metricAcc)
	instance := func(id string) metricAcc {
		ma := monitoringInstanceAcc[id]
		if ma == nil {
			ma = make(metricAcc, len(metrics))
			for _, m := range metrics {
				ma[m] = make([]bucketAcc, downsample)
			}
			monitoringInstanceAcc[id] = ma
		}
		return ma
	}

	for rows.Next() {
		var monitoringInstanceID string
		if list {
			var bucket int
			var cpu, mem, disk bucketAcc
			if err := rows.Scan(&monitoringInstanceID, &bucket, &cpu.sum, &cpu.count, &mem.sum, &mem.count, &disk.sum, &disk.count); err != nil {
				return nil, fmt.Errorf("scan sparkline bucket: %w", err)
			}
			ma := instance(monitoringInstanceID)
			ma["cpu_usage_pct"][bucket] = cpu
			ma["mem_used_pct"][bucket] = mem
			ma["disk_used_pct"][bucket] = disk
			continue
		}
		var observedAt time.Time
		var cpuRatesValid sql.NullBool
		var networkRatesValid, networkUplink sql.NullBool
		// 19 numeric columns matching the SELECT order.
		var vals [19]float64
		if err := rows.Scan(
			&monitoringInstanceID,
			&observedAt,
			&vals[0],  // cpu_usage_pct
			&vals[1],  // load_1
			&vals[2],  // load_5
			&vals[3],  // load_15
			&vals[4],  // mem_used_pct
			&vals[5],  // mem_available_bytes
			&vals[6],  // mem_total_bytes
			&vals[7],  // swap_used_pct
			&vals[8],  // disk_used_pct
			&vals[9],  // disk_total_bytes
			&vals[10], // inode_used_pct
			&vals[11], // net_in_bytes_per_sec
			&vals[12], // net_out_bytes_per_sec
			&vals[13], // cpu_iowait_pct
			&vals[14], // cpu_steal_pct
			&vals[15], // disk_read_bytes_per_sec
			&vals[16], // disk_write_bytes_per_sec
			&vals[17], // disk_busy_pct
			&vals[18], // uptime_seconds
			&cpuRatesValid,
			&networkRatesValid,
			&networkUplink,
		); err != nil {
			return nil, fmt.Errorf("scan host_sample row: %w", err)
		}

		var cpuRatesMarker *bool
		if cpuRatesValid.Valid {
			cpuRatesMarker = &cpuRatesValid.Bool
		}
		cpuUsable := agentapi.CPURatesUsable(cpuRatesMarker, vals[0], vals[13], vals[14])

		// Determine bucket index.
		bucketIdx := int(float64(observedAt.Sub(since)) / float64(windowDuration) * float64(downsample))
		if bucketIdx < 0 {
			bucketIdx = 0
		}
		if bucketIdx >= downsample {
			bucketIdx = downsample - 1
		}

		ma := instance(monitoringInstanceID)

		// Accumulate each requested metric.
		for i, m := range metrics {
			idx := metricIndices[i]
			if idx < 0 {
				continue
			}
			if (m == "cpu_usage_pct" || m == "cpu_iowait_pct" || m == "cpu_steal_pct") && !cpuUsable {
				continue
			}
			if m == "net_in_bytes_per_sec" || m == "net_out_bytes_per_sec" {
				if !networkRatesValid.Valid || !networkRatesValid.Bool {
					continue
				}
				scope := uint8(1)
				if networkUplink.Bool {
					scope = 2
				}
				ma[m][bucketIdx].networkScopes |= scope
			}
			v := vals[idx]
			// Some integer columns come back as 0.0 when NULL; that's fine for
			// aggregation (skipping NaN / Inf values).
			if math.IsNaN(v) || math.IsInf(v, 0) {
				continue
			}
			ma[m][bucketIdx].sum += v
			ma[m][bucketIdx].count++
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate host_samples: %w", err)
	}

	if r.hasTelemetryWindows {
		archiveRows, err := r.db.Query(ctx, `select monitoring_instance_id, bucket_at, span_seconds, payload
			from public.telemetry_windows where kind='host' and bucket_at >= $1 and bucket_at + span_seconds * interval '1 second' <= $2
			order by monitoring_instance_id, bucket_at`, since, now)
		if err != nil {
			return nil, fmt.Errorf("query sparkline telemetry windows: %w", err)
		}
		defer archiveRows.Close()
		for archiveRows.Next() {
			var id string
			var bucketAt time.Time
			var span int
			var encoded []byte
			if err := archiveRows.Scan(&id, &bucketAt, &span, &encoded); err != nil {
				return nil, fmt.Errorf("scan sparkline telemetry window: %w", err)
			}
			var window telemetry.Window
			if err := json.Unmarshal(encoded, &window); err != nil {
				return nil, fmt.Errorf("decode sparkline telemetry window: %w", err)
			}
			at := window.First
			if at.IsZero() {
				at = bucketAt
			}
			bucketIdx := int(float64(at.Sub(since)) / float64(windowDuration) * float64(downsample))
			if bucketIdx < 0 {
				bucketIdx = 0
			}
			if bucketIdx >= downsample {
				bucketIdx = downsample - 1
			}
			ma := instance(id)
			for _, m := range metrics {
				stat, ok := window.Stats[m]
				if !ok || stat.N == 0 {
					continue
				}
				if m == "net_in_bytes_per_sec" || m == "net_out_bytes_per_sec" {
					switch window.NetworkScope {
					case "legacy":
						ma[m][bucketIdx].networkScopes |= 1
					case "uplink":
						ma[m][bucketIdx].networkScopes |= 2
					default:
						ma[m][bucketIdx].networkScopes |= 3
					}
				}
				ma[m][bucketIdx].sum += stat.Sum
				ma[m][bucketIdx].count += int(stat.N)
			}
		}
		if err := archiveRows.Err(); err != nil {
			return nil, fmt.Errorf("iterate sparkline telemetry windows: %w", err)
		}
	}

	// Build the result map. MonitoringInstances with no rows in the window are absent.
	result := make(map[string]map[string][]*float64, len(monitoringInstanceAcc))
	for monitoringInstanceID, ma := range monitoringInstanceAcc {
		monitoringInstanceResult := make(map[string][]*float64, len(metrics))
		for _, m := range metrics {
			// Keep bucket values in one backing slice and expose pointers only for
			// buckets with observations; JSON encodes nil pointers as null.
			values := make([]float64, downsample)
			buckets := make([]*float64, downsample)
			acc := ma[m]
			for b := range downsample {
				if acc[b].count > 0 && acc[b].networkScopes != 3 {
					// Adjacent homogeneous network buckets of different scopes must
					// not be joined by a line. Empty and mixed buckets already break it.
					if b > 0 && acc[b].networkScopes != 0 && acc[b-1].count > 0 &&
						acc[b-1].networkScopes != 3 && acc[b-1].networkScopes != acc[b].networkScopes {
						continue
					}
					values[b] = math.Round(acc[b].sum/float64(acc[b].count)*10) / 10
					buckets[b] = &values[b]
				}
			}
			monitoringInstanceResult[m] = buckets
		}
		result[monitoringInstanceID] = monitoringInstanceResult
	}

	return result, nil
}
