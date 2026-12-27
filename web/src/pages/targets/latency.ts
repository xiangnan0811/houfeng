import { useCallback, useRef, useState } from 'react'

import type { Tone } from '../../ui'
import type { TargetRecord, TargetSparklinesResponse } from '../../lib/types'
import { isAbnormalTarget, isCoverageGapTarget, isStaleTarget, isUnobservedTarget } from './targetHelpers'

export type LatencyTone = Extract<Tone, 'ok' | 'notice' | 'alert' | 'critical'>

/** Same bands the trend cell has always used. */
export const LATENCY_BANDS: ReadonlyArray<{ from: number; tone: LatencyTone }> = [
  { from: 0, tone: 'ok' },
  { from: 150, tone: 'notice' },
  { from: 400, tone: 'alert' },
  { from: 1000, tone: 'critical' },
]

export function latencyTone(ms: number): LatencyTone {
  let tone: LatencyTone = 'ok'
  for (const band of LATENCY_BANDS) if (ms > band.from) tone = band.tone
  return tone
}

export function median(values: number[]): number | null {
  if (values.length === 0) return null
  const sorted = [...values].sort((a, b) => a - b)
  const middle = sorted.length >> 1
  return sorted.length % 2 ? sorted[middle]! : (sorted[middle - 1]! + sorted[middle]!) / 2
}

export type LatencyHours = Array<number | null>

/** Hourly means for one target, oldest first. A bucket without samples stays a gap, never 0 ms. */
export function targetSparklineHours(sparklines: TargetSparklinesResponse | null, targetId: string): LatencyHours | null {
  const raw = sparklines?.targets?.[targetId]?.latency
  if (!raw) return null
  const presence = sparklines?.bucket_presence?.[targetId]?.latency
  const aligned = presence?.length === raw.length ? presence : undefined
  return raw.map((value, index) => (
    value != null && Number.isFinite(value) && (aligned ? aligned[index] === true : value !== 0) ? value : null
  ))
}

/** Hourly means, oldest first. A bucket without samples stays a gap, never 0 ms. */
export function targetHours(target: TargetRecord, sparklines: TargetSparklinesResponse | null): LatencyHours | null {
  return targetSparklineHours(sparklines, target.target_id)
}

/** Final bucket only ("最近一小时"): never substitute an older hour for a trailing sampling gap. */
export function latestHour(hours: LatencyHours | null): number | null {
  if (!hours || hours.length === 0) return null
  return hours[hours.length - 1] ?? null
}

/** Most recent non-null bucket and its index, used only as explicit context when the final hour is a gap. */
export function lastSampledHour(hours: LatencyHours | null): { index: number; value: number } | null {
  if (!hours) return null
  for (let index = hours.length - 1; index >= 0; index -= 1) {
    const value = hours[index]
    if (value != null) return { index, value }
  }
  return null
}

function attentionRank(target: TargetRecord): number {
  if (target.lifecycle_status === 'retired') return 9
  if (isAbnormalTarget(target)) return ['严重', '告警', '关注'].indexOf(target.current_health_status)
  if (isStaleTarget(target)) return 3
  if (isUnobservedTarget(target) || isCoverageGapTarget(target)) return 4
  if (target.run_status === '维护中') return 6
  if (target.run_status === '暂停') return 7
  return 5
}

/** What needs a decision comes first; everything else keeps the server order. */
export function attentionFirst(targets: TargetRecord[]): TargetRecord[] {
  return [...targets].sort((a, b) => attentionRank(a) - attentionRank(b))
}

const HOUR_MS = 3_600_000

export function clock(value: number | string): string {
  const date = new Date(value)
  return `${String(date.getHours()).padStart(2, '0')}:${String(date.getMinutes()).padStart(2, '0')}`
}

export function hourRange(axisEnd: number, hour: number): string {
  return `${clock(axisEnd - (24 - hour) * HOUR_MS)}–${clock(axisEnd - (23 - hour) * HOUR_MS)}`
}

export function useWidth<T extends HTMLElement>() {
  const observer = useRef<ResizeObserver | null>(null)
  const [width, setWidth] = useState(0)
  const ref = useCallback((element: T | null) => {
    observer.current?.disconnect()
    observer.current = null
    if (!element) return
    setWidth(element.clientWidth)
    if (typeof ResizeObserver === 'undefined') return
    observer.current = new ResizeObserver(() => setWidth(element.clientWidth))
    observer.current.observe(element)
  }, [])
  return { ref, width }
}
