import type { MetricThreshold, MetricThresholds } from '../config/thresholds'
import type { MonitoringInstanceSparklinesResponse } from './types'
import type { Tone } from '../ui'

export type Reading = {
  key: 'cpu' | 'mem' | 'disk'
  label: string
  /** 24h hourly bucket averages; null preserves sampling gaps (never zero-filled). */
  values: Array<number | null>
  /** Most recent sampled bucket average (not a single raw sample). */
  latest: number | null
  tone: Tone
  /** Threshold the latest bucket average has crossed, else the next one up. */
  limit: number | null
}
export type HostReadings = {
  cpu: Reading
  mem: Reading
  disk: Reading
  /** Highest among CPU/Mem/Disk bucket averages (not a raw sample peak), null when nothing was sampled. */
  peak: Reading | null
  /** Closest to, or furthest past, its own threshold. */
  worst: Reading | null
  /** True when the trailing bucket(s) after the last sampled bucket are gaps. */
  trailingGap: boolean
}

const METRICS = [['cpu', 'cpu_usage_pct', 'CPU'], ['mem', 'mem_used_pct', '内存'], ['disk', 'disk_used_pct', '磁盘']] as const
const TONE_RANK: Record<Tone, number> = { ok: 0, idle: 0, stale: 0, maintenance: 0, notice: 1, alert: 2, critical: 3 }
const finite = (v: number | null | undefined): v is number => v != null && Number.isFinite(v)

export function toneForReading(value: number | null, threshold?: MetricThreshold | null): Tone {
  if (value == null || !threshold) return 'ok'
  return value >= threshold.critical ? 'critical' : value >= threshold.alert ? 'alert' : value >= threshold.warning ? 'notice' : 'ok'
}

export function hostReadings(sparklines: MonitoringInstanceSparklinesResponse | null, id: string, thresholds: MetricThresholds | null): HostReadings | null {
  const series = sparklines?.monitoring_instances?.[id]
  if (!series) return null
  // Memory and disk exist on every sample row, so they locate the latest sampled bucket. A missing CPU reading is not walked backward.
  const bucketCount = Math.max(0, ...METRICS.map(([, field]) => series[field]?.length ?? 0))
  const hasLocatorMetric = series.mem_used_pct != null || series.disk_used_pct != null
  const now = hasLocatorMetric
    ? Math.max(...['mem_used_pct', 'disk_used_pct'].map(key => (series[key] ?? []).findLastIndex(finite)))
    : (series.cpu_usage_pct ?? []).findLastIndex(finite)
  const [cpu, mem, disk] = METRICS.map(([key, field, label]): Reading => {
    const values = (series[field] ?? []).map(v => finite(v) ? v : null)
    const latest = key === 'cpu' ? values[now] ?? null : values.findLast(finite) ?? null
    const t = thresholds?.[key] ?? null
    return { key, label, values, latest, tone: toneForReading(latest, t), limit: t ? latest != null && latest >= t.alert ? t.alert : t.warning : null }
  }) as [Reading, Reading, Reading]
  const known = [cpu, mem, disk].filter(r => r.latest != null)
  const best = (score: (r: Reading) => number) => known.length ? known.reduce((a, b) => score(b) > score(a) ? b : a) : null
  return {
    cpu,
    mem,
    disk,
    peak: best(r => r.latest!),
    worst: best(r => TONE_RANK[r.tone] * 10 + r.latest! / (r.limit ?? 100)),
    trailingGap: now >= 0 && now < bucketCount - 1,
  }
}
