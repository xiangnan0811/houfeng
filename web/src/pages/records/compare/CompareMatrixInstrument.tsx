import { visualAttrs } from '../../../ui/visualAttrs'
import { Fragment, useMemo, useState } from 'react'

import type { ComparisonEvaluateResponse, ComparisonPairwise, ComparisonReason, ComparisonSeries } from '../../../lib/types'
import { formatMetricValue, metricLabel } from '../evidence/evidencePresentation'
import { comparisonEvidenceKindLabel, presentComparisonReason } from './comparisonLabels'
import { comparisonKindKey, isHostOrProbeKind, seriesForKindAndMetric } from './comparisonQueryState'
import { SLOT_COLORS } from './comparisonSlots'
import { cx, Icon, Panel, State } from '../../../ui'

type SlotLabel = {
  index: number
  title: string
  color: string
  isBase: boolean
}

const CHECK_GROUPS: ReadonlyArray<{
  key: string
  label: string
  reasons: ReadonlySet<ComparisonReason>
}> = [
  { key: 'kind', label: '类型', reasons: new Set(['kind_missing', 'schema_incompatible', 'metadata_only', 'snapshot_unreadable', 'source_tombstoned', 'source_unavailable']) },
  { key: 'unit', label: '单位', reasons: new Set(['unit_incompatible', 'metric_missing']) },
  { key: 'precision', label: '精度', reasons: new Set(['precision_incompatible']) },
  { key: 'coverage', label: '覆盖', reasons: new Set(['coverage_partial', 'coverage_truncated']) },
  { key: 'overlap', label: '时间重叠', reasons: new Set(['common_overlap_unsupported', 'common_overlap_empty']) },
]

/** 对象轨道下方一条细带：等分为 5 项检查（类型 / 单位 / 精度 / 覆盖 / 时间重叠），点开看完整审查。 */
export function CompareCompatStrip({
  comparison,
  slots,
}: {
  comparison: ComparisonEvaluateResponse
  slots: readonly SlotLabel[]
}) {
  const [open, setOpen] = useState(false)
  const findings = comparison.review

  return (
    <div className="rc-compat-wrap">
      <button
        type="button"
        className="rc-compat-strip"
        aria-expanded={open}
        aria-label="可比性检查摘要，点击展开完整审查"
        onClick={() => setOpen((v) => !v)}
      >
        {CHECK_GROUPS.map((group) => {
          const hits = findings.filter((f) => group.reasons.has(f.reason))
          const warn = hits.length > 0
          return (
            <span key={group.key} className={cx('rc-compat-cell', warn && 'is-warn')}>
              <span className="rc-compat-bar" aria-hidden="true" />
              <span className="rc-compat-label">
                <span>{group.label}</span>
                <span>{warn ? `${hits.length} 项注意` : '通过'}</span>
              </span>
            </span>
          )
        })}
      </button>

      {open ? (
        <div className="rc-compat-drawer" role="region" aria-label="完整可比性审查">
          {findings.length === 0 ? (
            <p className="hf-dim" {...visualAttrs({ margin: 0, fontSize: 12.5 })}>全部 5 项可比性检查通过，所选对象可直接对齐比较。</p>
          ) : (
            <ul className="rc-compat-list">
              {findings.map((f, idx) => {
                const slot = slots[f.item_index]
                const reason = presentComparisonReason(f.reason)
                return (
                  <li key={`${f.item_index}-${f.reason}-${idx}`}>
                    <span>
                      {slot?.title ?? `第 ${f.item_index + 1} 项`}
                      {f.kind ? ` · ${comparisonEvidenceKindLabel(f.kind)}` : ''}
                    </span>
                    <strong>{reason.label}</strong>
                  </li>
                )
              })}
            </ul>
          )}
        </div>
      ) : null}
    </div>
  )
}

function formatDeltaText(delta: number, unit: string): string {
  const sign = delta > 0 ? '+' : delta < 0 ? '−' : ''
  const abs = Math.abs(delta)
  const rounded = (value: number, digits: number) => {
    const formatted = value.toFixed(digits)
    return value !== 0 && Number(formatted) === 0 ? value.toPrecision(2) : formatted
  }
  if (unit === '%' || unit === 'percent') {
    return `${sign}${rounded(abs, abs >= 10 ? 1 : 2)} 个百分点`
  }
  if (unit === 'ms') return `${sign}${rounded(abs, 0)} ms`
  if (unit === 'ratio') return `${sign}${rounded(abs * 100, 1)} 个百分点`
  if (unit === 'bytes_per_second') {
    const mb = abs / 1_000_000
    return mb >= 0.1 ? `${sign}${rounded(mb, 1)} MB/s` : `${sign}${rounded(abs / 1000, 0)} KB/s`
  }
  const digits = abs >= 100 ? 0 : abs >= 10 ? 1 : 2
  return `${sign}${rounded(abs, digits)}${unit ? ` ${unit}` : ''}`
}

function formatOffset(sec: number): string {
  if (sec <= 0) return '起点'
  if (sec < 3600) return `${Math.round(sec / 60)} 分后`
  return `${(sec / 3600).toFixed(sec % 3600 === 0 ? 0 : 1)} 小时后`
}

type AlignedSeries = {
  itemIndex: number
  segments: Array<Array<{ offsetSec: number; value: number }>>
}

function AlignedOverlayTrend({
  metricId,
  unit,
  baseline,
  slots,
  series,
}: {
  metricId: string
  unit: string
  baseline: number
  slots: readonly SlotLabel[]
  series: readonly AlignedSeries[]
}) {
  const hasNonBaseline = series.some((s) => s.itemIndex !== baseline && s.segments.some((seg) => seg.length > 0))
  const W = 760
  const H = 176
  const padT = 10
  const padB = 10

  const allPts = series.flatMap((s) => s.segments.flat())
  if (allPts.length === 0) {
    return <p className="hf-dim" {...visualAttrs({ margin: 0, fontSize: 12.5 })}>该指标暂无可绘制的对齐序列。</p>
  }

  const maxOff = Math.max(1, ...allPts.map((p) => p.offsetSec))
  const rawMin = Math.min(...allPts.map((p) => p.value))
  const rawMax = Math.max(...allPts.map((p) => p.value))
  const pad = (rawMax - rawMin || Math.abs(rawMax) || 1) * 0.1
  const min = Math.max(0, rawMin - pad)
  const max = unit === '%' || unit === 'percent' ? Math.min(100, rawMax + pad) : rawMax + pad
  const spanY = Math.max(1e-6, max - min)
  const mid = (min + max) / 2

  const xOf = (off: number) => (off / maxOff) * W
  const yOf = (val: number) => H - padB - ((val - min) / spanY) * (H - padT - padB)

  return (
    <div>
      <div className="rc-trend-head">
        <span className="rc-trend-title">
          {metricLabel(metricId)} · 对齐重叠趋势
          {!hasNonBaseline ? <span className="hf-dim" {...visualAttrs({ fontWeight: 400, marginLeft: 8 })}>其他对象无匹配桶，仅显示基准序列</span> : null}
        </span>
        <div className="rc-trend-legend">
          {series.map((s) => {
            const slot = slots[s.itemIndex]
            const isBase = s.itemIndex === baseline
            const color = slot?.color ?? SLOT_COLORS[s.itemIndex % SLOT_COLORS.length]
            return (
              <span key={s.itemIndex}>
                <i className={cx(isBase && 'is-base')} {...visualAttrs({ background: color })} />
                {slot?.title ?? `第 ${s.itemIndex + 1} 项`}{isBase ? '（基准）' : ''}
              </span>
            )
          })}
        </div>
      </div>

      <div className="rc-trend-box">
        <div className="rc-trend-y mono" aria-hidden="true">
          <span>{formatMetricValue(max, unit === '%' ? 'percent' : unit)}</span>
          <span>{formatMetricValue(mid, unit === '%' ? 'percent' : unit)}</span>
          <span>{formatMetricValue(min, unit === '%' ? 'percent' : unit)}</span>
        </div>
        <svg viewBox={`0 0 ${W} ${H}`} className="rc-trend-svg" preserveAspectRatio="none" role="img" aria-label={`${metricLabel(metricId)} 重叠趋势图`}>
          {[max, mid, min].map((v, i) => (
            <line key={i} x1={0} y1={yOf(v)} x2={W} y2={yOf(v)} stroke="var(--line)" strokeWidth={1} vectorEffect="non-scaling-stroke" />
          ))}
          {series.map((s) => {
            const isBase = s.itemIndex === baseline
            const color = slots[s.itemIndex]?.color ?? SLOT_COLORS[s.itemIndex % SLOT_COLORS.length]
            return (
              <g key={s.itemIndex}>
                {s.segments.map((seg, si) => {
                  if (seg.length === 0) return null
                  const pts = seg.length === 1
                    ? `${xOf(seg[0]!.offsetSec)},${yOf(seg[0]!.value)} ${xOf(seg[0]!.offsetSec) + 0.5},${yOf(seg[0]!.value)}`
                    : seg.map((p) => `${xOf(p.offsetSec).toFixed(1)},${yOf(p.value).toFixed(1)}`).join(' ')
                  return (
                    <polyline
                      key={si}
                      fill="none"
                      stroke={color}
                      strokeWidth={isBase ? 2.6 : 1.6}
                      strokeOpacity={isBase ? 1 : 0.82}
                      points={pts}
                      vectorEffect="non-scaling-stroke"
                    />
                  )
                })}
              </g>
            )
          })}
        </svg>
        <div className="rc-trend-x mono" aria-hidden="true">
          {[0, 0.25, 0.5, 0.75, 1].map((f, i) => <span key={i}>{formatOffset(f * maxOff)}</span>)}
        </div>
      </div>
    </div>
  )
}

function summarizePairwise(entry: ComparisonPairwise): string {
  const v = entry.values
  const matched = typeof v.matched === 'number' ? v.matched : null
  const ub = typeof v.unmatched_baseline === 'number' ? v.unmatched_baseline : 0
  const ui = typeof v.unmatched_item === 'number' ? v.unmatched_item : 0
  if (matched != null) {
    const eq = v.equal === true ? '相等' : '有差值'
    const different = Array.isArray(v.deltas) ? v.deltas.filter((item: unknown) => typeof item === 'object' && item !== null && 'delta' in item && typeof item.delta === 'number' && item.delta !== 0).length : null
    return `${eq}，匹配 ${matched} 桶，基准未匹配 ${ub}，候选项未匹配 ${ui}${different === null ? '' : `，差值 ${different} 桶`}`
  }
  return entry.compatible ? '可比' : presentComparisonReason(entry.reason).label
}

function extractAlignedFromSeries(list: readonly ComparisonSeries[]): AlignedSeries[] {
  let origin = Infinity
  for (const series of list) {
    for (const segment of series.segments) {
      for (const point of segment) {
        const start = Date.parse(point.start)
        if (Number.isFinite(start) && start < origin) origin = start
      }
    }
  }
  const timed = Number.isFinite(origin)
  return list
    .filter((s) => s.segments.some((seg) => seg.length > 0))
    .map((s) => {
      let ord = 0
      return {
        itemIndex: s.item_index,
        segments: s.segments.map((seg) =>
          seg.map((pt) => {
            const ms = Date.parse(pt.start)
            const offsetSec = timed && Number.isFinite(ms) ? Math.max(0, (ms - origin) / 1000) : ord * 300
            ord += 1
            return { offsetSec, value: pt.value }
          }),
        ),
      }
    })
}

const BLOCKING_REASONS: ReadonlySet<ComparisonReason> = new Set([
  'common_overlap_unsupported',
  'common_overlap_empty',
  'schema_incompatible',
  'unit_incompatible',
  'precision_incompatible',
  'snapshot_unreadable',
  'metadata_only',
  'kind_missing',
  'metric_missing',
  'source_tombstoned',
])

type PairDeltaEntry = {
  baseline_value: number
  item_value: number
  delta: number
}

function readPairDeltas(values: Record<string, unknown>): PairDeltaEntry[] {
  if (!Array.isArray(values.deltas)) return []
  const out: PairDeltaEntry[] = []
  for (const raw of values.deltas) {
    if (!raw || typeof raw !== 'object') continue
    const rec = raw as Record<string, unknown>
    if (
      typeof rec.baseline_value === 'number' && Number.isFinite(rec.baseline_value)
      && typeof rec.item_value === 'number' && Number.isFinite(rec.item_value)
      && typeof rec.delta === 'number' && Number.isFinite(rec.delta)
    ) {
      out.push({ baseline_value: rec.baseline_value, item_value: rec.item_value, delta: rec.delta })
    }
  }
  return out
}

type MatrixCell =
  | { kind: 'unevaluated' }
  | { kind: 'base'; mean: number; count: number }
  | { kind: 'paired'; delta: number; baseMean: number; itemMean: number; matched: number; changed: number; unmatchedBaseline: number; unmatchedItem: number; equal: boolean }
  | { kind: 'reason'; label: string; title?: string }
  | { kind: 'summary'; text: string }

/**
 * 矩阵主仪表：
 * - 严格使用比较引擎返回的 comparison.series / pairwise / review，不用整份快照均值或未对齐曲线补齐
 * - 行 = 指标，列 = 对象；基准列给数值，其余列仅按真实配对给偏移条（--chart-1 / --chart-4 仅表示方向）
 * - 服务端确认相同才写“相同”，其余显示配对均值差、变化桶数与未匹配覆盖
 * - 点任一行展开该指标的权威对齐重叠趋势图（基准加粗）
 */
export function CompareMatrixInstrument({
  comparison,
  activeKind,
  activeMetric,
  baseline,
  slots,
  onSelectMetric,
}: {
  comparison: ComparisonEvaluateResponse
  activeKind?: string | undefined
  activeMetric?: string | undefined
  baseline: number
  slots: readonly SlotLabel[]
  onSelectMetric: (metric: string) => void
}) {
  const [expandedMetric, setExpandedMetric] = useState<string | null>(activeMetric ?? null)
  const [prevActiveMetric, setPrevActiveMetric] = useState<string | undefined>(activeMetric)

  if (prevActiveMetric !== activeMetric) {
    setPrevActiveMetric(activeMetric)
    if (activeMetric) setExpandedMetric(activeMetric)
  }

  const showSeries = isHostOrProbeKind(activeKind)

  const alignmentBlocker = useMemo(
    () => comparison.review.find((f) => f.reason === 'common_overlap_unsupported' || f.reason === 'common_overlap_empty') ?? null,
    [comparison.review],
  )

  const matrixRows = useMemo(() => {
    if (!showSeries || alignmentBlocker) return []

    const metricMeta = new Map<string, string>()
    for (const s of comparison.series) {
      if (!metricMeta.has(s.metric_id)) metricMeta.set(s.metric_id, s.unit)
    }

    const kindPairwise = comparison.pairwise.filter(
      (p) => !activeKind || comparisonKindKey(p) === activeKind,
    )

    return [...metricMeta.entries()].map(([metricId, unit]) => {
      const authSeries = seriesForKindAndMetric(comparison.series, activeKind, metricId)
        .filter((s) => s.segments.some((seg) => seg.length > 0))
      const isEvaluated = authSeries.length > 0 || (metricId === activeMetric && kindPairwise.length > 0)

      if (!isEvaluated) {
        return {
          metricId,
          unit,
          evaluated: false,
          cells: comparison.items.map((): MatrixCell => ({ kind: 'unevaluated' })),
          maxAbsDelta: 1,
          alignedSeries: [] as AlignedSeries[],
        }
      }

      const cells: MatrixCell[] = comparison.items.map((_, itemIdx) => {
        const itemBlocking = comparison.review.find(
          (f) => f.item_index === itemIdx && BLOCKING_REASONS.has(f.reason) && (!f.kind || !activeKind || `${f.kind}/v${f.schema_version ?? 1}` === activeKind),
        )

        if (itemIdx === baseline) {
          const auth = authSeries.find((s) => s.item_index === itemIdx)
          if (auth) {
            const pts = auth.segments.flat()
            const mean = pts.reduce((sum, p) => sum + p.value, 0) / pts.length
            return { kind: 'base', mean, count: pts.length }
          }
          const reason = itemBlocking ? presentComparisonReason(itemBlocking.reason).label : '缺少指标'
          return { kind: 'reason', label: reason }
        }

        if (itemBlocking) {
          const copy = presentComparisonReason(itemBlocking.reason)
          return copy.diagnostic
            ? { kind: 'reason', label: copy.label, title: copy.diagnostic }
            : { kind: 'reason', label: copy.label }
        }

        const pair = kindPairwise.find((p) => p.item_index === itemIdx)
        if (!pair) {
          return { kind: 'reason', label: '未匹配' }
        }
        if (!pair.compatible) {
          const copy = presentComparisonReason(pair.reason)
          return copy.diagnostic
            ? { kind: 'reason', label: copy.label, title: copy.diagnostic }
            : { kind: 'reason', label: copy.label }
        }

        const matched = typeof pair.values.matched === 'number' ? pair.values.matched : null
        const ub = typeof pair.values.unmatched_baseline === 'number' ? pair.values.unmatched_baseline : 0
        const ui = typeof pair.values.unmatched_item === 'number' ? pair.values.unmatched_item : 0
        const pairedDeltas = readPairDeltas(pair.values)

        if (matched === 0) {
          return {
            kind: 'reason',
            label: '零匹配',
            title: `匹配 0 桶（未匹配基准 ${ub}、未匹配项 ${ui}），不以整份快照均值替代`,
          }
        }
        if (matched != null && pairedDeltas.length !== matched) {
          return { kind: 'reason', label: '配对数据不完整', title: `匹配 ${matched} 桶，但配对数据不完整` }
        }

        if (pairedDeltas.length > 0) {
          const delta = pairedDeltas.reduce((sum, d) => sum + d.delta, 0) / pairedDeltas.length
          const baseMean = pairedDeltas.reduce((sum, d) => sum + d.baseline_value, 0) / pairedDeltas.length
          const itemMean = pairedDeltas.reduce((sum, d) => sum + d.item_value, 0) / pairedDeltas.length
          return {
            kind: 'paired',
            delta,
            baseMean,
            itemMean,
            matched: pairedDeltas.length,
            changed: pairedDeltas.filter((d) => d.delta !== 0).length,
            unmatchedBaseline: ub,
            unmatchedItem: ui,
            equal: pair.values.equal === true && ub === 0 && ui === 0,
          }
        }

        return { kind: 'summary', text: summarizePairwise(pair) }
      })

      const baseCell = cells[baseline]
      const baseRef = baseCell?.kind === 'base' ? Math.abs(baseCell.mean) : 1
      const pairedDeltas = cells.flatMap((c) => (c.kind === 'paired' ? [Math.abs(c.delta)] : []))
      const maxAbsDelta = Math.max(
        unit === '%' || unit === 'percent' ? 20 : baseRef * 0.25,
        ...pairedDeltas,
        1e-6,
      )

      return {
        metricId,
        unit,
        evaluated: true,
        cells,
        maxAbsDelta,
        alignedSeries: extractAlignedFromSeries(authSeries),
      }
    })
  }, [showSeries, alignmentBlocker, comparison, activeKind, activeMetric, baseline])

  const openMetric = expandedMetric && matrixRows.some((r) => r.metricId === expandedMetric && r.evaluated)
    ? expandedMetric
    : null

  const seriesUnavailableReasons = useMemo(() => {
    if (!showSeries || matrixRows.length > 0) return []
    const seen = new Set<string>()
    const out: Array<{ label: string; diagnostic: string | null }> = []
    const list = alignmentBlocker ? [alignmentBlocker, ...comparison.review.filter((f) => f !== alignmentBlocker)] : comparison.review
    for (const f of list) {
      const key = `${f.reason}:${f.kind ?? ''}`
      if (seen.has(key)) continue
      seen.add(key)
      const copy = presentComparisonReason(f.reason)
      out.push({ label: copy.label, diagnostic: copy.diagnostic })
    }
    return out
  }, [showSeries, matrixRows.length, alignmentBlocker, comparison.review])

  return (
    <Panel flush className="rc-matrix-panel" aria-label="横向比较矩阵">
      {showSeries && matrixRows.length > 0 ? (
        <div className="rc-matrix-scroll" role="region" aria-label="横向比较矩阵滚动区" tabIndex={0}>
          <table className="rc-matrix">
            <caption className="visually-hidden">指标偏差对比矩阵</caption>
            <thead>
              <tr>
                <th {...visualAttrs({ width: 156 })}>指标</th>
                {slots.map((slot) => (
                  <th key={slot.index}>
                    <span className="rc-matrix__th-item">
                      <span className="rc-swatch" {...visualAttrs({ background: slot.color })} />
                      <span title={slot.title}>{slot.title}</span>
                      {slot.isBase ? <span className="rc-base-tag">基准</span> : null}
                    </span>
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {matrixRows.map((row) => {
                const isOpen = openMetric === row.metricId
                const fmtUnit = row.unit === '%' ? 'percent' : row.unit
                const activate = () => {
                  if (!row.evaluated) {
                    setExpandedMetric(row.metricId)
                    onSelectMetric(row.metricId)
                    return
                  }
                  setExpandedMetric(isOpen ? null : row.metricId)
                  if (!isOpen && row.metricId !== activeMetric) onSelectMetric(row.metricId)
                }
                return (
                  <Fragment key={row.metricId}>
                    {/* a11y-allow-nonsemantic-click: keyboard-complete-row */}
                    <tr
                      className={cx('rc-matrix-row', isOpen && 'is-open')}
                      onClick={(event) => {
                        if (event.target instanceof Element && event.target.closest('button')) return
                        activate()
                      }}
                    >
                      <td>
                        <button type="button" className="rc-metric-cell" aria-expanded={isOpen} onClick={activate}>
                          <Icon name={isOpen ? 'down' : 'right'} size={13} />
                          <strong>{metricLabel(row.metricId)}</strong>
                        </button>
                      </td>

                      {slots.map((slot) => {
                        const cell = row.cells[slot.index]
                        if (!cell || cell.kind === 'unevaluated') {
                          return (
                            <td key={slot.index}>
                              <span className="hf-dim" {...visualAttrs({ fontSize: 12 })}>
                                {slot.isBase ? '点击切换评估' : '—'}
                              </span>
                            </td>
                          )
                        }
                        if (cell.kind === 'reason') {
                          return (
                            <td key={slot.index} title={cell.title}>
                              <span className="rc-missing-cell">{cell.label}</span>
                            </td>
                          )
                        }
                        if (cell.kind === 'summary') {
                          return (
                            <td key={slot.index}>
                              <span className="mono hf-dim" {...visualAttrs({ fontSize: 12 })}>{cell.text}</span>
                            </td>
                          )
                        }
                        if (cell.kind === 'base') {
                          return (
                            <td key={slot.index}>
                              <div className="rc-base-cell">
                                <strong className="mono">{formatMetricValue(cell.mean, fmtUnit)}</strong>
                                <span className="mono">{cell.count} 桶均值</span>
                              </div>
                            </td>
                          )
                        }
                        const tip = `真实配对 ${cell.matched} 桶 · 基准配对均值 ${formatMetricValue(cell.baseMean, fmtUnit)} · 本项配对均值 ${formatMetricValue(cell.itemMean, fmtUnit)}`
                        if (cell.equal) {
                          return (
                            <td key={slot.index} title={tip}>
                              <span className="rc-same-cell">
                                <i />
                                相同
                              </span>
                            </td>
                          )
                        }
                        const pct = Math.max(6, Math.min(48, (Math.abs(cell.delta) / row.maxAbsDelta) * 48))
                        const pos = cell.delta > 0
                        return (
                          <td key={slot.index} title={tip}>
                            <div className="rc-dev-cell">
                              <div className="rc-dev-track" aria-hidden="true">
                                <span className="rc-dev-mid" />
                                {cell.delta !== 0 ? (
                                  <span
                                    className={cx('rc-dev-fill', pos ? 'is-pos' : 'is-neg')}
                                    {...visualAttrs({ width: `${pct}%` })}
                                  />
                                ) : null}
                              </div>
                              <span className={cx('rc-dev-val mono', cell.delta !== 0 && (pos ? 'is-pos' : 'is-neg'))}>
                                均值差 {formatDeltaText(cell.delta, row.unit)}
                              </span>
                            </div>
                            <small>变化 {cell.changed}/{cell.matched} 桶{cell.unmatchedBaseline || cell.unmatchedItem ? ` · 未匹配基准 ${cell.unmatchedBaseline}、本项 ${cell.unmatchedItem}` : ''}</small>
                          </td>
                        )
                      })}
                    </tr>

                    {isOpen ? (
                      <tr className="rc-trend-row">
                        <td colSpan={slots.length + 1}>
                          <AlignedOverlayTrend
                            metricId={row.metricId}
                            unit={row.unit}
                            baseline={baseline}
                            slots={slots}
                            series={row.alignedSeries}
                          />
                        </td>
                      </tr>
                    ) : null}
                  </Fragment>
                )
              })}
            </tbody>
          </table>
        </div>
      ) : showSeries ? (
        <div className="rc-state-row" role="status">
          <div className="rc-state-copy">
            <strong>{seriesUnavailableReasons[0]?.label ?? '当前条件无法对齐计算差异'}</strong>
            <span>
              {seriesUnavailableReasons[0]?.diagnostic
                ? `诊断代码：${seriesUnavailableReasons[0].diagnostic}。当前对象在此对齐方式或条件下没有可配对的趋势数据，不会用整份快照均值替代。`
                : '当前对象在此对齐方式或条件下没有可配对的趋势数据，不会用整份快照均值替代。'}
            </span>
          </div>
          {alignmentBlocker ? <State tone="alert" mark="dot">{alignmentBlocker.reason === 'common_overlap_unsupported' ? '不支持共同重叠' : '重叠为空'}</State> : null}
        </div>
      ) : (
        <ul className="rc-pair-list" aria-label="非趋势证据精确对比">
          {slots.map((slot) => {
            const pair = comparison.pairwise.find((p) => p.item_index === slot.index)
            return (
              <li key={slot.index} className="rc-pair-row">
                <span className="rc-pair-name">
                  <span className="rc-swatch" {...visualAttrs({ background: slot.color })} />
                  <span className="hf-clip">{slot.title}</span>
                  {slot.isBase ? <span className="rc-base-tag">基准</span> : null}
                </span>
                <span className="mono" {...visualAttrs({ fontSize: 13, color: 'var(--sub)' })}>
                  {slot.isBase
                    ? '对照基准项'
                    : pair
                      ? summarizePairwise(pair)
                      : <State tone="idle" mark="none">无配对差异</State>}
                </span>
              </li>
            )
          })}
        </ul>
      )}

      {showSeries && comparison.pairwise.length > 0 ? (
        <ul className="rc-pair-list" aria-label="系统差异">
          {comparison.pairwise.map((pair, index) => (
            <li key={`${pair.item_index}-${pair.kind}-${index}`} className="rc-pair-row">
              {comparisonEvidenceKindLabel(pair.kind)}：{summarizePairwise(pair)}
            </li>
          ))}
        </ul>
      ) : null}

      <details className="rc-tech-foot">
        <summary>技术细节（摘要与快照哈希）</summary>
        <dl className="rc-tech-dl mono">
          <div><dt>比较摘要</dt><dd>{comparison.digest}</dd></div>
          {comparison.items.map((item, idx) => (
            <div key={`${item.snapshot_id}-${idx}`}>
              <dt>{slots[idx]?.title ?? `第 ${idx + 1} 项`}</dt>
              <dd>{item.snapshot_id || item.revision_id || '—'} · {item.canonical_hash}</dd>
            </div>
          ))}
        </dl>
      </details>
    </Panel>
  )
}
