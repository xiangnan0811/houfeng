import { visualAttrs } from '../../ui/visualAttrs'
import { useMemo, useRef, useState, type PointerEvent } from 'react'

import { Button, SegmentedControl } from '../../components/atoms'
import type { StateChangeEventRecord } from '../../lib/types'
import { cx, Panel } from '../../ui'
import { TIME_RANGE_DURATIONS_MS } from './eventsPageConstants'
import type { TimeRange } from './types'

const BIN_COUNT = 48

type Bin = {
  from: number
  to: number
  critical: number
  alert: number
  notice: number
  other: number
  recovered: number
}

const pad2 = (n: number) => String(n).padStart(2, '0')
function fmtDateTime(ms: number): string {
  const d = new Date(ms)
  return `${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}`
}

function fmtShort(ms: number, span: number, forceDate = false): string {
  const d = new Date(ms)
  if (!forceDate && span <= 86_400_000 * 1.5) return `${pad2(d.getHours())}:${pad2(d.getMinutes())}`
  return fmtDateTime(ms)
}

function fmtAxis(ms: number, span: number, forceDate = false): string {
  const d = new Date(ms)
  if (!forceDate && span <= 86_400_000 * 1.5) return `${pad2(d.getHours())}:${pad2(d.getMinutes())}`
  if (forceDate && span <= 86_400_000 * 1.5) return `${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}`
  if (span <= 86_400_000 * 180) return `${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}`
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}`
}

function parseCustomBound(raw: string): number {
  const trimmed = raw.trim()
  if (!trimmed) return NaN
  return Date.parse(trimmed)
}

const BAND_RANGE_ITEMS = [
  { value: '24h' as const, label: '24h' },
  { value: '7d' as const, label: '7d' },
  { value: '30d' as const, label: '30d' },
  { value: 'all' as const, label: '全部' },
]

type Props = {
  /** Context events used to populate the 48 bins (retained when narrowing to a custom brush). */
  events: readonly StateChangeEventRecord[]
  /** Events matching the currently committed filter/custom window so headline counts match the list 1:1. */
  selectedEvents?: readonly StateChangeEventRecord[]
  /** Preserved outer domain for the context bins (keeps handles stable across secondary handle drags). */
  contextDomain?: { start: number; end: number; isCustom: boolean }
  timeRange: TimeRange
  baseRange: Exclude<TimeRange, 'custom'>
  customFrom: string
  customTo: string
  onBaseRangeChange: (range: Exclude<TimeRange, 'custom'>) => void
  onSelectCustomRange: (fromIso: string, toIso: string) => void
  onClearCustomRange: () => void
}

type DragMode =
  | { kind: 'brush'; anchorIdx: number; currentIdx: number }
  | { kind: 'left'; fixedTo: number; currentFrom: number }
  | { kind: 'right'; fixedFrom: number; currentTo: number }

export function EventsDensityBand({
  events,
  selectedEvents,
  contextDomain,
  timeRange,
  baseRange,
  customFrom,
  customTo,
  onBaseRangeChange,
  onSelectCustomRange,
  onClearCustomRange,
}: Props) {
  const trackRef = useRef<HTMLDivElement>(null)
  const [hoverIdx, setHoverIdx] = useState<number | null>(null)
  const [drag, setDrag] = useState<DragMode | null>(null)
  const [nowMs] = useState(() => Date.now())

  const domain = useMemo(() => {
    if (contextDomain && contextDomain.end > contextDomain.start) {
      return {
        start: contextDomain.start,
        end: contextDomain.end,
        span: contextDomain.end - contextDomain.start,
        custom: contextDomain.isCustom,
      }
    }
    const times = events.map((e) => Date.parse(e.created_at)).filter(Number.isFinite)
    if (timeRange === 'custom') {
      const fromMs = parseCustomBound(customFrom)
      const toMs = parseCustomBound(customTo)
      const hasFrom = Number.isFinite(fromMs)
      const hasTo = Number.isFinite(toMs)
      if (hasFrom && hasTo && toMs > fromMs) {
        return { start: fromMs, end: toMs, span: toMs - fromMs, custom: true }
      }
      if (hasFrom && !hasTo) {
        const end = Math.max(nowMs, ...times, fromMs + 3_600_000)
        return { start: fromMs, end, span: Math.max(60_000, end - fromMs), custom: true }
      }
      if (!hasFrom && hasTo) {
        const earliest = times.length ? Math.min(...times) : toMs - 86_400_000
        const start = Math.min(earliest, toMs - 3_600_000)
        return { start, end: toMs, span: Math.max(60_000, toMs - start), custom: true }
      }
      if (hasFrom && hasTo && toMs === fromMs) {
        return { start: fromMs, end: fromMs + 86_400_000, span: 86_400_000, custom: true }
      }
    }
    if (baseRange !== 'all') {
      const dur = TIME_RANGE_DURATIONS_MS[baseRange]
      return { start: nowMs - dur, end: nowMs, span: dur, custom: false }
    }
    if (times.length >= 2) {
      const min = Math.min(...times)
      const max = Math.max(nowMs, ...times)
      const span = Math.max(3_600_000, max - min)
      return { start: max - span, end: max, span, custom: false }
    }
    const dur = 86_400_000
    return { start: nowMs - dur, end: nowMs, span: dur, custom: false }
  }, [contextDomain, timeRange, customFrom, customTo, baseRange, events, nowMs])

  const { bins, maxUp, maxDown, anomalyCount, recoveryCount } = useMemo(() => {
    const width = domain.span / BIN_COUNT
    const arr: Bin[] = Array.from({ length: BIN_COUNT }, (_, i) => ({
      from: domain.start + i * width,
      to: domain.start + (i + 1) * width,
      critical: 0,
      alert: 0,
      notice: 0,
      other: 0,
      recovered: 0,
    }))
    let anom = 0
    let rec = 0
    for (const evt of events) {
      const t = Date.parse(evt.created_at)
      if (!Number.isFinite(t) || t < domain.start || t > domain.end) continue
      const idx = Math.min(BIN_COUNT - 1, Math.max(0, Math.floor((t - domain.start) / width)))
      const b = arr[idx]!
      if (evt.event_type === 'incident_recovered') {
        b.recovered += 1
        rec += 1
      } else if (evt.severity === '严重') {
        b.critical += 1
        anom += 1
      } else if (evt.severity === '告警') {
        b.alert += 1
        anom += 1
      } else if (evt.severity === '关注') {
        b.notice += 1
        anom += 1
      } else {
        b.other += 1
      }
    }
    let up = 1
    let down = 1
    for (const b of arr) {
      up = Math.max(up, b.critical + b.alert + b.notice + b.other)
      down = Math.max(down, b.recovered)
    }
    return { bins: arr, maxUp: up, maxDown: down, anomalyCount: anom, recoveryCount: rec }
  }, [events, domain])

  // Active selection window: live drag OR committed custom range (keeps left/right handles interactive after commit)
  const selection = useMemo(() => {
    if (drag) {
      if (drag.kind === 'brush') {
        const lo = Math.min(drag.anchorIdx, drag.currentIdx)
        const hi = Math.max(drag.anchorIdx, drag.currentIdx)
        return { from: bins[lo]!.from, to: bins[hi]!.to }
      }
      if (drag.kind === 'left') {
        const minSpan = Math.min(60_000, domain.span / BIN_COUNT)
        return { from: Math.max(domain.start, Math.min(drag.currentFrom, drag.fixedTo - minSpan)), to: drag.fixedTo }
      }
      const minSpan = Math.min(60_000, domain.span / BIN_COUNT)
      return { from: drag.fixedFrom, to: Math.min(domain.end, Math.max(drag.currentTo, drag.fixedFrom + minSpan)) }
    }
    if (timeRange !== 'custom') return null
    const fromMs = parseCustomBound(customFrom)
    const toMs = parseCustomBound(customTo)
    if (!Number.isFinite(fromMs) && !Number.isFinite(toMs)) return null
    const lo = Number.isFinite(fromMs) ? Math.max(domain.start, Math.min(domain.end, fromMs)) : domain.start
    const hi = Number.isFinite(toMs) ? Math.max(lo, Math.min(domain.end, toMs)) : domain.end
    if (hi <= lo) return null
    return { from: lo, to: hi }
  }, [drag, bins, timeRange, customFrom, customTo, domain])

  function indexFromClientX(clientX: number): number {
    const el = trackRef.current
    if (!el) return 0
    const rect = el.getBoundingClientRect()
    const ratio = Math.max(0, Math.min(0.9999, (clientX - rect.left) / (rect.width || 1)))
    return Math.floor(ratio * BIN_COUNT)
  }

  function timeFromClientX(clientX: number): number {
    const el = trackRef.current
    if (!el) return domain.start
    const rect = el.getBoundingClientRect()
    const ratio = Math.max(0, Math.min(1, (clientX - rect.left) / (rect.width || 1)))
    return domain.start + ratio * domain.span
  }

  function handleTrackPointerDown(event: PointerEvent<HTMLDivElement>) {
    if (event.button !== 0) return
    if ((event.target as Element).closest('.ev-brush-handle')) return
    event.currentTarget.setPointerCapture(event.pointerId)
    const idx = indexFromClientX(event.clientX)
    setDrag({ kind: 'brush', anchorIdx: idx, currentIdx: idx })
  }

  function handleHandlePointerDown(side: 'left' | 'right', event: PointerEvent<HTMLButtonElement>) {
    if (!selection || event.button !== 0) return
    event.stopPropagation()
    trackRef.current?.setPointerCapture(event.pointerId)
    if (side === 'left') {
      setDrag({ kind: 'left', fixedTo: selection.to, currentFrom: selection.from })
    } else {
      setDrag({ kind: 'right', fixedFrom: selection.from, currentTo: selection.to })
    }
  }

  function handleTrackPointerMove(event: PointerEvent<HTMLDivElement>) {
    const idx = indexFromClientX(event.clientX)
    setHoverIdx(idx)
    if (!drag) return
    if (drag.kind === 'brush') {
      setDrag({ ...drag, currentIdx: idx })
    } else if (drag.kind === 'left') {
      setDrag({ ...drag, currentFrom: timeFromClientX(event.clientX) })
    } else {
      setDrag({ ...drag, currentTo: timeFromClientX(event.clientX) })
    }
  }

  function handleTrackPointerUp(event: PointerEvent<HTMLDivElement>) {
    if (!drag) return
    if (event.currentTarget.hasPointerCapture(event.pointerId)) {
      event.currentTarget.releasePointerCapture(event.pointerId)
    }
    let from = domain.start
    let to = domain.end
    if (drag.kind === 'brush') {
      const lo = Math.min(drag.anchorIdx, drag.currentIdx)
      const hi = Math.max(drag.anchorIdx, drag.currentIdx)
      from = bins[lo]!.from
      to = bins[hi]!.to
    } else if (drag.kind === 'left') {
      from = Math.max(domain.start, Math.min(drag.currentFrom, drag.fixedTo - 60_000))
      to = drag.fixedTo
    } else {
      from = drag.fixedFrom
      to = Math.min(domain.end, Math.max(drag.currentTo, drag.fixedFrom + 60_000))
    }
    setDrag(null)
    onSelectCustomRange(new Date(from).toISOString(), new Date(to).toISOString())
  }

  const hoveredBin = hoverIdx != null ? bins[hoverIdx] : null
  const customDateMode = domain.custom
  const formatRangeLabel = (start: number, end: number) => {
    const sameDay = new Date(start).toDateString() === new Date(end).toDateString()
    return `${fmtDateTime(start)}–${fmtShort(end, end - start, !sameDay)}`
  }

  // Headline counts match the active selection (and list) 1:1
  const headlineCounts = useMemo(() => {
    if (drag && selection) {
      let anom = 0
      let rec = 0
      for (const evt of events) {
        const t = Date.parse(evt.created_at)
        if (!Number.isFinite(t) || t < selection.from || t > selection.to) continue
        if (evt.event_type === 'incident_recovered') rec += 1
        else if (evt.severity === '严重' || evt.severity === '告警' || evt.severity === '关注') anom += 1
      }
      return { anom, rec }
    }
    if (timeRange === 'custom' && selectedEvents) {
      let anom = 0
      let rec = 0
      for (const evt of selectedEvents) {
        if (evt.event_type === 'incident_recovered') rec += 1
        else if (evt.severity === '严重' || evt.severity === '告警' || evt.severity === '关注') anom += 1
      }
      return { anom, rec }
    }
    return { anom: anomalyCount, rec: recoveryCount }
  }, [drag, selection, events, timeRange, selectedEvents, anomalyCount, recoveryCount])

  const activeRangeText = selection
    ? formatRangeLabel(selection.from, selection.to)
    : formatRangeLabel(domain.start, domain.end)
  const rangePrefix = selection || timeRange === 'custom'
    ? activeRangeText
    : baseRange === '24h'
      ? '24 小时'
      : baseRange === '7d'
        ? '近 7 天'
        : baseRange === '30d'
          ? '近 30 天'
          : '已载入区间'

  const rawLeftPct = selection ? Math.max(0, Math.min(100, ((selection.from - domain.start) / domain.span) * 100)) : null
  const rawWidthPct = selection
    ? Math.max(100 / BIN_COUNT, Math.min(100, ((selection.to - selection.from) / domain.span) * 100))
    : null
  const selLeftPct = rawLeftPct != null && rawWidthPct != null ? Math.min(rawLeftPct, 100 - rawWidthPct) : null
  const selWidthPct = rawWidthPct

  return (
    <Panel className="ev-band" aria-label="事件密度带">
      <div className="ev-band__head">
        <div className="ev-band__summary">
          <span className="ev-band__headline">
            {rangePrefix} <strong>{headlineCounts.anom}</strong> 起异常，<strong>{headlineCounts.rec}</strong> 起已恢复
          </span>
          {hoveredBin ? (
            <span className="ev-band__hover mono">
              {fmtShort(hoveredBin.from, domain.span, customDateMode)}–{fmtShort(hoveredBin.to, domain.span, false)}
              {hoveredBin.critical ? ` · 严重 ${hoveredBin.critical}` : ''}
              {hoveredBin.alert ? ` · 告警 ${hoveredBin.alert}` : ''}
              {hoveredBin.notice ? ` · 关注 ${hoveredBin.notice}` : ''}
              {hoveredBin.recovered ? ` · 恢复 ${hoveredBin.recovered}` : ''}
              {!hoveredBin.critical && !hoveredBin.alert && !hoveredBin.notice && !hoveredBin.other && !hoveredBin.recovered ? ' · 无事件' : ''}
            </span>
          ) : (
            <span className="ev-band__legend" aria-hidden="true">
              <span><i className="is-crit" />严重</span>
              <span><i className="is-alert" />告警</span>
              <span><i className="is-notice" />关注</span>
              <span><i className="is-rec" />恢复</span>
            </span>
          )}
        </div>
        <div className="ev-band__controls">
          {selection || timeRange === 'custom' ? (
            <span className="ev-band__sel-tag">
              <span className="mono">{activeRangeText}</span>
              <Button variant="ghost" size="sm" onClick={onClearCustomRange}>清除</Button>
            </span>
          ) : null}
          <div className="ev-band__win">
            <SegmentedControl<TimeRange>
              label="密度带时间范围"
              items={BAND_RANGE_ITEMS}
              value={timeRange}
              onChange={(next) => {
                if (next !== 'custom') onBaseRangeChange(next)
              }}
            />
          </div>
        </div>
      </div>

      {/* 48-bin stacked chart with baseline */}
      <div
        ref={trackRef}
        className="ev-band__track"
        role="application"
        aria-label="事件密度柱状图，点击或拖拽选择时段"
        onPointerDown={handleTrackPointerDown}
        onPointerMove={handleTrackPointerMove}
        onPointerUp={handleTrackPointerUp}
        onPointerLeave={() => { if (!drag) setHoverIdx(null) }}
      >
        <div className="ev-band__baseline" aria-hidden="true" />
        <div className="ev-band__bins">
          {bins.map((b, i) => {
            const upTotal = b.critical + b.alert + b.notice + b.other
            const inSel = !selection || (b.to >= selection.from && b.from <= selection.to)
            return (
              <div
                key={i}
                className={cx('ev-bin', hoverIdx === i && 'is-hover', !inSel && 'is-dim')}
              >
                <div className="ev-bin__up">
                  {upTotal > 0 ? (
                    <div
                      className="ev-bin__stack"
                      {...visualAttrs({ height: `${Math.max(14, (upTotal / maxUp) * 100)}%` })}
                    >
                      {b.critical > 0 ? <i className="is-crit" {...visualAttrs({ flexGrow: b.critical })} /> : null}
                      {b.alert > 0 ? <i className="is-alert" {...visualAttrs({ flexGrow: b.alert })} /> : null}
                      {b.notice > 0 ? <i className="is-notice" {...visualAttrs({ flexGrow: b.notice })} /> : null}
                      {b.other > 0 ? <i className="is-other" {...visualAttrs({ flexGrow: b.other })} /> : null}
                    </div>
                  ) : null}
                </div>
                <div className="ev-bin__down">
                  {b.recovered > 0 ? (
                    <i
                      className="ev-bin__rec"
                      {...visualAttrs({ height: `${Math.max(18, (b.recovered / maxDown) * 100)}%` })}
                    />
                  ) : null}
                </div>
              </div>
            )
          })}
        </div>

        {/* Selected custom range brush overlay with handles */}
        {selLeftPct != null && selWidthPct != null ? (
          <div
            className="ev-brush"
            {...visualAttrs({ left: `${selLeftPct}%`, width: `${selWidthPct}%` })}
          >
            <button
              type="button"
              className="ev-brush-handle is-left"
              aria-label="拖动调整开始时间"
              onPointerDown={(e) => handleHandlePointerDown('left', e)}
            />
            <button
              type="button"
              className="ev-brush-handle is-right"
              aria-label="拖动调整结束时间"
              onPointerDown={(e) => handleHandlePointerDown('right', e)}
            />
          </div>
        ) : null}
      </div>

      <div className="ev-band__axis mono" aria-hidden="true">
        <span>{fmtAxis(domain.start, domain.span, customDateMode)}</span>
        <span className="ev-band__axis-mid">{fmtAxis(domain.start + domain.span * 0.5, domain.span, false)}</span>
        <span className="ev-band__axis-end">{fmtAxis(domain.end, domain.span, customDateMode)}</span>
      </div>
    </Panel>
  )
}
