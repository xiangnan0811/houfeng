import type { HostMetricPoint, MonitoringInstanceRuntimeFacts, TelemetryPoint } from './types'

function eventPoint(event: TelemetryPoint, precision: number, scope: string | undefined): HostMetricPoint {
  const values = event.Values
  return {
    observed_at: event.At,
    precision_seconds: precision,
    sample_count: 1,
    cpu_usage_pct: values?.cpu_usage_pct ?? null,
    mem_used_pct: values?.mem_used_pct ?? null,
    disk_used_pct: values?.disk_used_pct ?? null,
    inode_used_pct: values?.inode_used_pct ?? null,
    load_1: values?.load_1 ?? null,
    load_5: values?.load_5 ?? null,
    load_15: values?.load_15 ?? null,
    cpu_iowait_pct: values?.cpu_iowait_pct ?? null,
    swap_used_pct: values?.swap_used_pct ?? null,
    disk_busy_pct: values?.disk_busy_pct ?? null,
    disk_await_ms: values?.disk_await_ms ?? null,
    disk_queue_depth: values?.disk_queue_depth ?? null,
    io_psi_some_pct: values?.io_psi_some_pct ?? null,
    io_psi_full_pct: values?.io_psi_full_pct ?? null,
    disk_read_bytes_per_sec: values?.disk_read_bytes_per_sec ?? null,
    disk_write_bytes_per_sec: values?.disk_write_bytes_per_sec ?? null,
    net_in_bytes_per_sec: scope === 'mixed' ? null : values?.net_in_bytes_per_sec ?? null,
    net_out_bytes_per_sec: scope === 'mixed' ? null : values?.net_out_bytes_per_sec ?? null,
    ...(scope === 'uplink' || scope === 'legacy' ? { network_rate_scope: scope } : {}),
  }
}

// Events survive independently of the representative point budget. Both history
// consumers need the same complete set of timestamps, including for shared axes.
export function withHostEventPoints(facts: MonitoringInstanceRuntimeFacts): MonitoringInstanceRuntimeFacts {
  const windows = facts.history_windows
  if (!windows?.some((w) => w.payload.Events?.length)) return facts
  const points = new Map(facts.host_metric_points?.map((p) => [p.observed_at, p]))
  for (const { payload, span_seconds } of windows) {
    for (const event of payload.Events ?? []) {
      if (!points.get(event.At)?.precision_seconds) {
        points.set(event.At, eventPoint(event, span_seconds, event.NetworkScope || payload.NetworkScope))
      }
    }
  }
  return { ...facts, host_metric_points: [...points.values()] }
}
