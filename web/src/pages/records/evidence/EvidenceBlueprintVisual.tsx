import { visualAttrs } from '../../../ui/visualAttrs'
import { useId, useMemo } from 'react'
import { Link } from 'react-router-dom'

import { formatMoney } from '../../../lib/format'
import type { EvidenceSnapshotRead } from '../../../lib/types'
import {
  decodeCommandAuditEvidenceReadModel,
  decodeIPQualityEvidenceReadModel,
  decodeMonitoringEventEvidenceReadModel,
  decodeMonitoringEvidenceReadModel,
  decodeSubscriptionCostEvidenceReadModel,
  type MonitoringEvidenceReadModel,
  type ComparisonResultReadModel,
} from './evidenceReadModels'
import { evidenceKindLabel, eventTypeLabel, formatMetricValue, metricLabel } from './evidencePresentation'
import { cx, Icon, Panel, State, type Tone } from '../../../ui'

const pad2 = (n: number) => String(n).padStart(2, '0')
const CHART_COLORS = ['var(--chart-1)', 'var(--chart-2)', 'var(--chart-3)', 'var(--chart-4)', 'var(--chart-5)', 'var(--chart-6)']

function shortTime(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return `${pad2(d.getHours())}:${pad2(d.getMinutes())}`
}

function shortDateTime(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return `${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}`
}

const UNIT_LABELS: Record<string, string> = {
  percent: '%',
  ratio: '%',
  bytes_per_second: '吞吐率',
  bytes: '容量',
  ms: 'ms',
  seconds: 's',
  days: '天',
  load: '负载',
  status_code: 'HTTP',
}

function displayUnit(unit: string): string {
  return UNIT_LABELS[unit] ?? unit
}

type MonitoringRow = {
  key: string
  seriesId: string
  metric: string
  unit: string
  points: Array<{ ms: number; value: number; gapBefore: boolean }>
  gaps: Array<{ startMs: number; endMs: number }>
  peak: { value: number; at: string; ms: number } | null
}

function buildMonitoringBlueprint(model: MonitoringEvidenceReadModel) {
  const startMs = Date.parse(model.coverage_start)
  const endMs = Date.parse(model.coverage_end)
  const rowMap = new Map<string, MonitoringRow>()

  for (const bucket of model.buckets) {
    const bEndMs = Date.parse(bucket.end)
    if (!Number.isFinite(bEndMs)) continue
    for (const metric of bucket.metrics) {
      const value = metric.average ?? metric.max ?? metric.min ?? metric.p95 ?? null
      if (value == null || !Number.isFinite(value)) continue
      const key = `${bucket.series_id}\0${metric.name}`
      let row = rowMap.get(key)
      if (!row) {
        const gaps = model.gaps
          .filter((g) => g.series_id === bucket.series_id && (!g.metric || g.metric === metric.name))
          .map((g) => ({ startMs: Date.parse(g.start), endMs: Date.parse(g.end) }))
          .filter((g) => Number.isFinite(g.startMs) && Number.isFinite(g.endMs) && g.endMs > g.startMs)
        const p = model.peaks.find((pk) => pk.series_id === bucket.series_id && pk.metric === metric.name)
        row = {
          key,
          seriesId: bucket.series_id,
          metric: metric.name,
          unit: metric.unit,
          points: [],
          gaps,
          peak: p ? { value: p.value, at: p.at, ms: Date.parse(p.at) } : null,
        }
        rowMap.set(key, row)
      }
      const prev = row.points[row.points.length - 1]
      const bStartMs = Date.parse(bucket.start)
      const gapBefore = prev != null && (
        (Number.isFinite(bStartMs) && bStartMs > prev.ms + 1000)
        || row.gaps.some((g) => g.startMs < bStartMs && g.endMs > prev.ms)
      )
      row.points.push({ ms: bEndMs, value, gapBefore })
    }
  }

  const rows = [...rowMap.values()].map((row) => {
    // Points sit on bucket ends, so the break in the curve is wider than the gap itself: hatch what is actually blank.
    row.gaps = row.gaps.map((gap) => ({
      startMs: row.points.findLast((p) => p.ms <= gap.startMs)?.ms ?? gap.startMs,
      endMs: row.points.find((p) => p.ms >= gap.endMs)?.ms ?? gap.endMs,
    }))
    if (!row.peak && row.points.length > 0) {
      let best = row.points[0]!
      for (const pt of row.points) if (pt.value > best.value) best = pt
      row.peak = { value: best.value, at: new Date(best.ms).toISOString(), ms: best.ms }
    }
    return row
  })

  const times = rows.flatMap((r) => r.points.map((p) => p.ms))
  const axisStart = Number.isFinite(startMs) ? startMs : (times.length ? Math.min(...times) : 0)
  const axisEnd = Number.isFinite(endMs) && endMs > axisStart ? endMs : (times.length ? Math.max(...times) : axisStart + 1)
  return { rows, axisStart, axisEnd }
}

function MonitoringBlueprint({ model }: { model: MonitoringEvidenceReadModel }) {
  const hatchId = useId()
  const { rows, axisStart, axisEnd } = useMemo(() => buildMonitoringBlueprint(model), [model])
  const span = Math.max(1, axisEnd - axisStart)
  const W = 680
  const H = 104
  const padX = 6
  const padT = 12
  const padB = 10

  const ticks = [0, 0.25, 0.5, 0.75, 1].map((frac) => shortTime(new Date(axisStart + frac * span).toISOString()))

  return (
    <Panel flush className="ev-blueprint" aria-label="监控趋势图纸">
      <div className="ev-bp-stack">
        {rows.length === 0 ? (
          <div className="ev-state-row">该时间窗口内没有有效样本点。</div>
        ) : rows.map((row, idx) => {
          const vals = row.points.map((p) => p.value)
          const cap = row.unit === 'percent' ? 100 : row.unit === 'ratio' ? 1 : Infinity
          const rawMin = Math.min(...vals)
          const rawMax = Math.max(...vals)
          const pad = (rawMax - rawMin || rawMax || 1) * 0.12
          const yMin = Math.max(0, rawMin - pad)
          const yMax = Math.min(cap, rawMax + pad)
          const ySpan = Math.max(1e-6, yMax - yMin)

          const xOf = (ms: number) => padX + Math.max(0, Math.min(1, (ms - axisStart) / span)) * (W - padX * 2)
          const yOf = (val: number) => H - padB - ((val - yMin) / ySpan) * (H - padT - padB)

          // Break polyline cleanly across gaps
          const segments: Array<Array<{ x: number; y: number }>> = []
          for (const pt of row.points) {
            const coord = { x: xOf(pt.ms), y: yOf(pt.value) }
            if (segments.length === 0 || pt.gapBefore) segments.push([coord])
            else segments[segments.length - 1]!.push(coord)
          }
          const color = CHART_COLORS[idx % CHART_COLORS.length]
          const peakPt = row.peak && Number.isFinite(row.peak.ms)
            ? { x: xOf(row.peak.ms), y: yOf(row.peak.value) }
            : null

          return (
            <div key={row.key} className="ev-bp-row">
              <div className="ev-bp-metric">
                <strong>{metricLabel(row.metric)}</strong>
                <span className="mono">{displayUnit(row.unit)}</span>
              </div>

              <div className="ev-bp-chart">
                <svg viewBox={`0 0 ${W} ${H}`} className="ev-bp-svg" preserveAspectRatio="none" role="img" aria-label={`${metricLabel(row.metric)} 趋势`}>
                  <defs>
                    <pattern id={`${hatchId}-${idx}`} width="8" height="8" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
                      <line x1="0" y1="0" x2="0" y2="8" stroke="var(--t-alert)" strokeWidth="1.5" strokeOpacity="0.38" />
                    </pattern>
                  </defs>
                  {/* Reference horizontal lines */}
                  <line x1={0} y1={padT} x2={W} y2={padT} stroke="var(--line)" strokeWidth={1} vectorEffect="non-scaling-stroke" />
                  <line x1={0} y1={H - padB} x2={W} y2={H - padB} stroke="var(--line)" strokeWidth={1} vectorEffect="non-scaling-stroke" />

                  {/* Gap regions drawn with diagonal hatching */}
                  {row.gaps.map((g, gi) => {
                    const gx1 = xOf(g.startMs)
                    const gx2 = Math.max(gx1 + 6, xOf(g.endMs))
                    return (
                      <rect
                        key={gi}
                        x={gx1}
                        y={padT}
                        width={gx2 - gx1}
                        height={H - padT - padB}
                        fill={`url(#${hatchId}-${idx})`}
                      />
                    )
                  })}

                  {/* Series segments */}
                  {segments.map((seg, si) => (
                    <polyline
                      key={si}
                      fill="none"
                      stroke={color}
                      strokeWidth={1.8}
                      points={seg.length === 1 ? `${seg[0]!.x},${seg[0]!.y} ${seg[0]!.x + 0.5},${seg[0]!.y}` : seg.map((p) => `${p.x.toFixed(1)},${p.y.toFixed(1)}`).join(' ')}
                      vectorEffect="non-scaling-stroke"
                    />
                  ))}

                  {/* Peak highlight point */}
                  {peakPt ? (
                    <g>
                      <line x1={peakPt.x} y1={padT} x2={peakPt.x} y2={H - padB} stroke={color} strokeOpacity={0.3} strokeDasharray="3 3" vectorEffect="non-scaling-stroke" />
                      <circle cx={peakPt.x} cy={peakPt.y} r={4} fill={color} stroke="var(--panel)" strokeWidth={1.5} />
                    </g>
                  ) : null}
                </svg>
              </div>

              <div className="ev-bp-peak">
                {row.peak ? (
                  <>
                    <strong className="mono">{formatMetricValue(row.peak.value, row.unit)}</strong>
                    <span className="mono">峰值 {shortTime(row.peak.at)}</span>
                  </>
                ) : (
                  <span className="hf-dim">—</span>
                )}
              </div>
            </div>
          )
        })}
      </div>

      {/* Shared bottom time axis */}
      {rows.length > 0 ? (
        <div className="ev-bp-axis" aria-hidden="true">
          <div className="ev-bp-axis__ticks mono">
            {ticks.map((t, i) => <span key={i}>{t}</span>)}
          </div>
        </div>
      ) : null}
    </Panel>
  )
}

export function ComparisonResultBlueprint({ model }: { model: ComparisonResultReadModel }) {
  return (
    <Panel flush className="ev-blueprint" aria-label="比较结果对照">
      <div className="ev-cmp-res">
        <div className="ev-cmp-res__head">
          <span>{model.items.length} 份证据，与基准逐桶对齐</span>
          <span className="mono">{shortDateTime(model.requested_from)} → {shortDateTime(model.requested_to)}</span>
        </div>
        {model.items.map((item, idx) => {
          const isBase = idx === model.baseline_index
          const diffs = model.system_differences.filter((d) => d.item_index === idx)
          const kindText = evidenceKindLabel(item.kind.split('/')[0] || item.kind)
          const displayName = `${kindText} · ${shortDateTime(model.requested_from)}`
          const subText = kindText

          const matched = diffs.reduce((sum, d) => sum + (d.matched ?? 0), 0)
          const unmatched = diffs.reduce((sum, d) => sum + (d.unmatched_baseline ?? 0) + (d.unmatched_item ?? 0), 0)
          const total = matched + unmatched
          const incompatible = diffs.some((d) => !d.compatible)

          return (
            <div key={idx} className="ev-cmp-res__row">
              <div className="ev-cmp-res__name">
                <strong>
                  {displayName}
                  {' '}<State tone="idle" mark="none">{isBase ? '基准' : '对照'}</State>
                </strong>
                <span>{subText}</span>
              </div>

              <div className="ev-cmp-align">
                {isBase ? (
                  <span className="ev-cmp-align__meta hf-dim">—</span>
                ) : incompatible ? (
                  <State tone="alert" mark="dot">不可比较</State>
                ) : total > 0 ? (
                  <>
                    <div className="ev-cmp-align__bar" aria-hidden="true">
                      <span className="ev-cmp-align__seg is-match" {...visualAttrs({ width: `${(matched / total) * 100}%` })} />
                      {unmatched > 0 ? (
                        <span className="ev-cmp-align__seg is-unmatch" {...visualAttrs({ width: `${(unmatched / total) * 100}%` })} />
                      ) : null}
                    </div>
                    <span className="ev-cmp-align__meta mono">
                      匹配 {matched}、未匹配 {unmatched}
                    </span>
                  </>
                ) : (
                  <span className="ev-cmp-align__meta hf-dim">无匹配统计</span>
                )}
              </div>

              <div {...visualAttrs({ textAlign: 'right' })}>
                {item.copied_snapshot_id ? (
                  <Link className="text-link" to={`/evidence/${encodeURIComponent(item.copied_snapshot_id)}`}>
                    证据副本 <Icon name="arrowRight" size={12} />
                  </Link>
                ) : (
                  <span className="hf-dim" {...visualAttrs({ fontSize: 12 })}>未留副本</span>
                )}
              </div>
            </div>
          )
        })}
      </div>
    </Panel>
  )
}

/** 证据快照左侧图纸：监控单列共用时间轴 + 缺口斜线 + 峰值点，其余类型同框切换。 */
export function EvidenceBlueprintVisual({ snapshot }: { snapshot: EvidenceSnapshotRead }) {
  if (snapshot.kind === 'monitoring.host' || snapshot.kind === 'monitoring.probe') {
    const expected = snapshot.kind === 'monitoring.host'
      ? 'monitoring_host_read_model/v1'
      : 'monitoring_probe_read_model/v1'
    const model = decodeMonitoringEvidenceReadModel(snapshot.read_model, expected)
    if (model) return <MonitoringBlueprint model={model} />
  }

  if (snapshot.kind === 'ip_quality.report') {
    const model = decodeIPQualityEvidenceReadModel(snapshot.read_model)
    if (model) {
      const riskLabels: Record<string, string> = { low: '低风险', medium: '中风险', high: '高风险' }
      const sourceLabels: Record<string, string> = { success: '成功', failure: '失败', skipped: '已跳过', not_configured: '未接入' }
      const riskTone: Tone = model.risk_level === 'high' ? 'critical' : model.risk_level === 'medium' ? 'alert' : model.risk_level === 'low' ? 'ok' : 'idle'
      const riskText = (model.risk_level && riskLabels[model.risk_level]) || model.risk_level || '未判定'
      return (
        <Panel className="ev-blueprint" title="IP 质量报告" meta={<State tone={riskTone} mark="dot">{riskText}</State>}>
          <div className="ev-bp-pad ev-bp-cols">
            <div>
              <h3 className="ev-bp-subhead">数据库检测</h3>
              <ul className="ev-bp-kvlist">
                {model.providers.map((p) => {
                  const pRisk = p.risk_level?.trim()
                  const pText = p.status === 'success'
                    ? ((pRisk && riskLabels[pRisk]) || pRisk || '正常')
                    : (sourceLabels[p.status] ?? p.status)
                  return (
                    <li key={p.provider}>
                      <span>{p.provider}</span>
                      <State
                        tone={p.status === 'success' ? (pRisk === 'high' ? 'critical' : pRisk === 'medium' ? 'alert' : 'ok') : p.status === 'failure' ? 'alert' : 'idle'}
                        mark="dot"
                      >
                        {pText}
                      </State>
                    </li>
                  )
                })}
              </ul>
            </div>
            <div>
              <h3 className="ev-bp-subhead">流媒体与服务解锁</h3>
              <ul className="ev-bp-kvlist">
                {model.services.map((s) => (
                  <li key={`${s.service}-${s.source}`}>
                    <span>{s.service}</span>
                    <State tone={s.status === 'unlocked' ? 'ok' : s.status === 'blocked' ? 'alert' : 'idle'} mark="dot">
                      {s.status === 'unlocked' ? '解锁' : s.status === 'blocked' ? '受阻' : '未知'}
                    </State>
                  </li>
                ))}
              </ul>
            </div>
          </div>
        </Panel>
      )
    }
  }

  if (snapshot.kind === 'subscription.cost') {
    const model = decodeSubscriptionCostEvidenceReadModel(snapshot.read_model)
    if (model) {
      const budgetKnown = model.budget_status !== 'unknown' && model.budget_monthly_limit > 0
      const ratio = budgetKnown ? Math.min(1, model.budget_actual_spend / model.budget_monthly_limit) : 0
      return (
        <Panel className="ev-blueprint" title="订阅成本核算">
          <div className="ev-bp-pad">
            <div className="ev-cost-grid">
              <div className="ev-cost-card">
                <span>账单金额</span>
                <strong className="mono">{formatMoney(model.original_amount, model.original_currency)}</strong>
              </div>
              <div className="ev-cost-card">
                <span>折算基准</span>
                <strong className="mono">{formatMoney(model.base_amount, model.base_currency)}</strong>
              </div>
            </div>
            {budgetKnown ? (
              <div className="ev-mini-budget">
                <div className="ev-mini-budget__nums mono">
                  <span>{model.budget_month} 预算</span>
                  <strong>{formatMoney(model.budget_actual_spend, model.budget_currency)} / {formatMoney(model.budget_monthly_limit, model.budget_currency)}</strong>
                </div>
                <div className="ev-mini-budget__track">
                  <div
                    className={cx('ev-mini-budget__fill', model.budget_status === 'over' ? 'is-over' : model.budget_status === 'warning' ? 'is-warn' : '')}
                    {...visualAttrs({ width: `${Math.max(3, Math.round(ratio * 100))}%` })}
                  />
                  {model.budget_warning_pct > 0 && model.budget_warning_pct < 100 ? (
                    <span className="ev-mini-budget__mark" {...visualAttrs({ left: `${model.budget_warning_pct}%` })} />
                  ) : null}
                </div>
              </div>
            ) : (
              <p className="hf-dim">未设置月度预算或有订阅缺少汇率，覆盖 {model.covered_days}/{model.total_days} 天。</p>
            )}
          </div>
        </Panel>
      )
    }
  }

  if (snapshot.kind === 'monitoring.event') {
    const model = decodeMonitoringEventEvidenceReadModel(snapshot.read_model)
    if (model) {
      return (
        <Panel flush className="ev-blueprint" title="监控事件" count={model.event_count}>
          <ol className="ev-spine-list">
            {model.events.map((ev) => (
              <li key={ev.event_id} className="ev-spine-item">
                <div className="ev-spine-row">
                  <time className="ev-spine-time mono">{shortTime(ev.event_at)}</time>
                  <span className="ev-mark is-system" aria-hidden="true"><i /></span>
                  <span className="ev-spine-body">
                    <span className="ev-spine-title">{ev.summary || eventTypeLabel(ev.event_type)}</span>
                    <span className="ev-spine-sub">{eventTypeLabel(ev.event_type)}{ev.backfilled ? ' · 回填' : ''}</span>
                  </span>
                  <span />
                </div>
              </li>
            ))}
          </ol>
        </Panel>
      )
    }
  }

  if (snapshot.kind === 'command.audit') {
    const model = decodeCommandAuditEvidenceReadModel(snapshot.read_model)
    if (model) {
      return (
        <Panel flush className="ev-blueprint" title="命令审计" count={model.audit_count}>
          <ol className="ev-spine-list">
            {model.audits.map((a) => (
              <li key={a.audit_id} className="ev-spine-item">
                <div className="ev-spine-row">
                  <time className="ev-spine-time mono">{shortTime(a.occurred_at)}</time>
                  <span className="ev-mark is-system" aria-hidden="true"><i /></span>
                  <span className="ev-spine-body">
                    <span className="ev-spine-title mono">{a.command_id}</span>
                    <span className="ev-spine-sub">
                      {a.outcome}{a.exit_code ? ` · 退出码 ${a.exit_code}` : ''}{a.actor_display_name ? ` · ${a.actor_display_name}` : ''}
                    </span>
                  </span>
                  <span />
                </div>
              </li>
            ))}
          </ol>
        </Panel>
      )
    }
  }

  return null
}
