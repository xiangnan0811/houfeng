import { expect, it } from 'vitest'
import type { TelemetryWindow } from '../../lib/types'
import { archiveStats, heartbeatStats } from './metricHistory'

it('keeps counts, weighted statistics, source spans and independent events across a detail summary', () => {
  const start = '2026-01-01T00:00:00Z'
  const end = '2026-01-02T00:00:00Z'
  const first = { At: start, Values: { cpu_usage_pct: 0 }, Backfilled: true }
  const peak = { At: end, Values: { cpu_usage_pct: 80, cpu_steal_pct: 5 }, Maintenance: true }
  const zero = { N: 3, Sum: 0, Min: 0, Max: 0, MinAt: start, MaxAt: start }
  const max = { N: 1, Sum: 80, Min: 80, Max: 80, MinAt: end, MaxAt: end }
  const a: TelemetryWindow = {
    kind: 'host', bucket_at: start, span_seconds: 300,
    payload: { N: 3, Backfilled: 1, Maintenance: 0, Partial: false, Gaps: 0, MaxGapMS: 0, First: start, Last: start,
      NetworkScope: 'legacy', Points: [first], Events: [], Stats: { cpu_usage_pct: zero, net_in_bytes_per_sec: zero } },
  }
  const b: TelemetryWindow = {
    kind: 'host', bucket_at: end, span_seconds: 3600, approximate: true,
    payload: { ...a.payload, First: end, Last: end, N: 1, Backfilled: 0, Maintenance: 1, NetworkScope: 'uplink',
      Partial: true, Points: [], Events: [peak], Stats: { cpu_usage_pct: max } },
  }
  const detail: TelemetryWindow = {
    ...b, bucket_at: start, source_spans: [300, 3600],
    payload: { ...b.payload, N: 4, Backfilled: 1, First: start, NetworkScope: 'mixed', Points: [first],
      Stats: { cpu_usage_pct: { ...zero, N: 4, Sum: 80, Max: 80, MaxAt: end } } },
  }
  expect(archiveStats([detail])).toEqual(archiveStats([a, b]))
})

it('keeps a live heartbeat gap across a replay-only detail bucket', () => {
  const buckets = [0, 1, 2].map((minute): TelemetryWindow => {
    const at = `2026-01-01T00:0${minute}:00Z`
    return { kind: 'heartbeat', bucket_at: at, span_seconds: 60,
      payload: { N: 1, Backfilled: minute === 1 ? 1 : 0, Maintenance: 0, First: at, Last: at,
        LiveFirst: at, LiveLast: at, Gaps: 0, MaxGapMS: 0, Partial: false } }
  })
  expect(heartbeatStats(buckets)).toMatchObject({ live: 2, backfilled: 1, gaps: 1, maxGap: 120000 })
})
