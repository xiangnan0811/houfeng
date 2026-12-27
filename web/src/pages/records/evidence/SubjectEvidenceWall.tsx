import { visualAttrs } from '../../../ui/visualAttrs'
import { useEffect, useMemo, useState } from 'react'
import { Link } from 'react-router-dom'

import { Button } from '../../../components/atoms'
import { formatMoney } from '../../../lib/format'
import { useAuth } from '../../../lib/auth-context'
import { createRecordSecurityController, type RecordSecurityController } from '../../../lib/recordSecurity'
import { openIndexedDBDraftBuffer } from '../draftBuffer'
import { decideRegisteredEvidenceRender } from './EvidenceRendererRegistry'
import { getEvidenceSnapshot } from '../../../lib/recordsApi'
import type { EvidenceSnapshotRead, SubjectActivityItem } from '../../../lib/types'
import { comparisonEntryHref } from '../compare/comparisonQueryState'
import {
  decodeIPQualityEvidenceReadModel,
  decodeMonitoringEvidenceReadModel,
  decodeSubscriptionCostEvidenceReadModel,
} from './evidenceReadModels'
import { evidenceKindLabel, formatDuration, presentGeneratedEvidenceTitle } from './evidencePresentation'
import { wholeUtcDays } from './windowText'
import { cx, Icon } from '../../../ui'

const CHART_COLORS = ['var(--chart-1)', 'var(--chart-2)', 'var(--chart-3)', 'var(--chart-4)']
const pad2 = (n: number) => String(n).padStart(2, '0')

function compactWindowRange(startIso?: string, endIso?: string, precisionSec?: number): string {
  const days = wholeUtcDays(startIso, endIso)
  if (days) return days
  const parts: string[] = []
  if (startIso && endIso) {
    const s = new Date(startIso)
    const e = new Date(endIso)
    if (!Number.isNaN(s.getTime()) && !Number.isNaN(e.getTime())) {
      const sameDay = s.getFullYear() === e.getFullYear() && s.getMonth() === e.getMonth() && s.getDate() === e.getDate()
      const left = `${pad2(s.getMonth() + 1)}-${pad2(s.getDate())} ${pad2(s.getHours())}:${pad2(s.getMinutes())}`
      const leftHm = `${pad2(s.getHours())}:${pad2(s.getMinutes())}`
      const rightHm = `${pad2(e.getHours())}:${pad2(e.getMinutes())}`
      if (sameDay && leftHm === rightHm) {
        parts.push(left)
      } else {
        const right = sameDay
          ? rightHm
          : `${pad2(e.getMonth() + 1)}-${pad2(e.getDate())} ${rightHm}`
        parts.push(`${left}–${right}`)
      }
    }
  }
  if (precisionSec && precisionSec >= 60) parts.push(formatDuration(precisionSec))
  return parts.join('，')
}

function extractMiniVisual(snapshot: EvidenceSnapshotRead) {
  if (decideRegisteredEvidenceRender(snapshot).status !== 'rendered') return { type: 'fallback' as const, kindLabel: '不支持的证据类型', window: '', partial: false }
  if (snapshot.kind === 'monitoring.host' || snapshot.kind === 'monitoring.probe') {
    const expected = snapshot.kind === 'monitoring.host'
      ? 'monitoring_host_read_model/v1'
      : 'monitoring_probe_read_model/v1'
    const model = decodeMonitoringEvidenceReadModel(snapshot.read_model, expected)
    if (model && model.buckets.length >= 2) {
      const byMetric = new Map<string, Array<{ value: number; start: number; end: number; breakBefore: boolean }>>()
      for (const b of model.buckets) {
        for (const m of b.metrics) {
          const val = m.average ?? m.max ?? m.min ?? m.p95 ?? null
          if (val == null || !Number.isFinite(val)) continue
          const key = `${b.series_id}\0${m.name}`
          const arr = byMetric.get(key) ?? []
          const start = Date.parse(b.start)
          const end = Date.parse(b.end)
          const previous = arr.at(-1)
          const breakBefore = Boolean(previous && (start > previous.end || model.gaps.some((gap) => gap.series_id === b.series_id && (!gap.metric || gap.metric === m.name) && Date.parse(gap.start) < start && Date.parse(gap.end) > previous.end)))
          arr.push({ value: val, start, end, breakBefore })
          byMetric.set(key, arr)
        }
      }
      const series = [...byMetric.entries()]
        .filter(([, points]) => points.length >= 2)
        .slice(0, 4)
        .map(([name, points]) => ({ name, vals: points.flatMap((point) => point.breakBefore ? [null, point.value] : [point.value]) }))
      if (series.length > 0) {
        return { type: 'lines' as const, series, partial: snapshot.quality.partial }
      }
    }
  }

  if (snapshot.kind === 'ip_quality.report') {
    const model = decodeIPQualityEvidenceReadModel(snapshot.read_model)
    if (model) {
      const dots = [
        ...model.providers.map((p) => ({
          key: `p:${p.provider}`,
          label: p.provider,
          cls: p.status === 'success'
            ? (p.risk_level === 'high' ? 'is-crit' : p.risk_level === 'medium' ? 'is-alert' : 'is-ok')
            : p.status === 'failure'
              ? 'is-crit'
              : '',
        })),
        ...model.services.map((s) => ({
          key: `s:${s.service}:${s.source}`,
          label: s.service,
          cls: s.status === 'unlocked' ? 'is-ok' : s.status === 'blocked' ? 'is-alert' : '',
        })),
      ]
      return {
        type: 'dots' as const,
        dots,
        caption: `${model.providers.length} 个风险库，${model.services.filter((s) => s.status === 'unlocked').length}/${model.services.length} 项服务可用`,
        partial: snapshot.quality.partial,
      }
    }
  }

  if (snapshot.kind === 'subscription.cost') {
    const model = decodeSubscriptionCostEvidenceReadModel(snapshot.read_model)
    if (model) {
      const known = model.budget_status !== 'unknown' && model.budget_monthly_limit > 0
      const ratio = known ? Math.min(1, model.budget_actual_spend / model.budget_monthly_limit) : 0
      return {
        type: 'budget' as const,
        known,
        ratio,
        warnPct: model.budget_warning_pct,
        status: model.budget_status,
        left: formatMoney(model.base_amount, model.base_currency),
        right: known
          ? `${formatMoney(model.budget_actual_spend, model.budget_currency)} / ${formatMoney(model.budget_monthly_limit, model.budget_currency)}`
          : `${model.covered_days}/${model.total_days} 天`,
        partial: snapshot.quality.partial,
      }
    }
  }

  return {
    type: 'fallback' as const,
    kindLabel: evidenceKindLabel(snapshot.kind),
    window: compactWindowRange(snapshot.actual_window.start, snapshot.actual_window.end, snapshot.actual_precision_seconds),
    partial: snapshot.quality.partial,
  }
}

function MiniMultiSpark({ series }: { series: Array<{ name: string; vals: Array<number | null> }> }) {
  const W = 280
  const H = 74
  const padY = 6
  return (
    <svg viewBox={`0 0 ${W} ${H}`} className="ev-mini-lines" preserveAspectRatio="none" aria-hidden="true">
      {series.map((s, idx) => {
        const values = s.vals.filter((v): v is number => v !== null)
        const min = Math.min(...values)
        const max = Math.max(...values)
        const span = max - min || 1
        const segments: string[][] = [[]]
        s.vals.forEach((v, i) => {
          if (v === null) { segments.push([]); return }
          const x = (i / Math.max(1, s.vals.length - 1)) * W
          const y = H - padY - ((v - min) / span) * (H - padY * 2)
          segments[segments.length - 1]!.push(`${x.toFixed(1)},${y.toFixed(1)}`)
        })
        return segments.map((pts, segment) => (
          <polyline key={`${s.name}:${segment}`} fill="none" stroke={CHART_COLORS[idx % CHART_COLORS.length]}
            strokeWidth={idx === 0 ? 1.8 : 1.3} strokeOpacity={idx === 0 ? 0.95 : 0.72}
            points={pts.join(' ')} vectorEffect="non-scaling-stroke" />
        ))
      })}
    </svg>
  )
}

type Props = {
  items: readonly SubjectActivityItem[]
  canCompare: boolean
  linkState: unknown
}

/** 证据材料墙：两列 168px 卡片格，上半真实数据微缩图 + 部分覆盖角标，悬停显“加入比较”，底部出现“已选 N 份 · 比较”栏。 */
export function SubjectEvidenceWall({ items, canCompare, linkState }: Props) {
  const userId = useAuth().user?.user_id ?? ''
  const store = useMemo(() => openIndexedDBDraftBuffer(), [])
  const [snapshotState, setSnapshotState] = useState<{ scope: string; entries: ReadonlyMap<string, EvidenceSnapshotRead | 'failed'> }>({ scope: '', entries: new Map() })
  const [basketState, setBasketState] = useState<{ scope: string; ids: string[] }>({ scope: '', ids: [] })

  const snapshotIds = useMemo(() => {
    const ids: string[] = []
    for (const item of items) {
      const id = item.evidence_snapshot_id?.trim()
        || item.subjects.find((s) => s.identity.evidence_snapshot_id)?.identity.evidence_snapshot_id
      if (id && !ids.includes(id)) ids.push(id)
    }
    return ids
  }, [items])

  const idsKey = snapshotIds.join(',')
  const scope = `${userId}\0${idsKey}`
  const snapshots = snapshotState.scope === scope ? snapshotState.entries : new Map<string, EvidenceSnapshotRead | 'failed'>()
  const basket = basketState.scope === scope ? basketState.ids : []
  const setBasket = (update: string[] | ((ids: string[]) => string[])) => {
    setBasketState((current) => ({ scope, ids: typeof update === 'function' ? update(current.scope === scope ? current.ids : []) : update }))
  }

  useEffect(() => {
    const controller = new AbortController()
    const guards: RecordSecurityController[] = []
    let active = true
    if (!userId || !snapshotIds.length) return () => { active = false; controller.abort() }
    const queue = [...snapshotIds]
    const userScope = store.captureScope(userId)
    async function worker() {
      for (let id = queue.shift(); id && active; id = queue.shift()) {
        try {
          const [snap, capturedUser] = await Promise.all([getEvidenceSnapshot(id, controller.signal), userScope])
          if (snap.snapshot_id !== id) throw new Error('证据身份不匹配')
          const sourceScope = await store.captureScope(userId, snap.record_id)
          await store.validateScopes([capturedUser, sourceScope])
          if (!active) return
          const snapshotId = id
          const guard = createRecordSecurityController(snap.record_id, userId, 0, () => {
            setSnapshotState((current) => ({ scope, entries: new Map(current.scope === scope ? current.entries : []).set(snapshotId, 'failed') }))
            setBasketState((current) => ({ scope, ids: (current.scope === scope ? current.ids : []).filter((entry) => entry !== snapshotId) }))
          })
          guards.push(guard)
          if (!guard.bindRecordId(snap.record_id)) continue
          setSnapshotState((current) => ({ scope, entries: new Map(current.scope === scope ? current.entries : []).set(snapshotId, snap) }))
        } catch {
          if (active) setSnapshotState((current) => ({ scope, entries: new Map(current.scope === scope ? current.entries : []).set(id!, 'failed') }))
        }
      }
    }
    for (let i = 0; i < Math.min(4, queue.length); i++) void worker()
    return () => { active = false; controller.abort(); guards.forEach((guard) => guard.dispose()) }
  }, [scope, snapshotIds, store, userId])

  function togglePick(snapshotId: string) {
    setBasket((curr) => {
      if (curr.includes(snapshotId)) return curr.filter((x) => x !== snapshotId)
      if (curr.length >= 6) return curr
      return [...curr, snapshotId]
    })
  }

  return (
    <>
      <div className="ev-wall" aria-label="证据材料墙">
        {items.map((item) => {
          const snapshotId = item.evidence_snapshot_id?.trim()
            || item.subjects.find((s) => s.identity.evidence_snapshot_id)?.identity.evidence_snapshot_id
            || ''
          const entry = snapshotId ? snapshots.get(snapshotId) : undefined
          const snap = entry && entry !== 'failed' ? entry : null
          const visual = snap ? extractMiniVisual(snap) : null
          const title = snap ? presentGeneratedEvidenceTitle(snap.title || '证据快照') : entry === 'failed' ? '证据不可读取' : '正在读取证据'
          const identity = item.subjects.find((s) => s.identity.coverage || s.identity.bucket)?.identity
          const fallbackMeta = snap ? [identity?.coverage, identity?.bucket].filter(Boolean).join('，') : ''
          const timeLine = snap
            ? compactWindowRange(snap.actual_window.start, snap.actual_window.end, snap.actual_precision_seconds)
            : fallbackMeta
          const isPartial = Boolean(visual?.partial || identity?.quality === '部分覆盖')
          const picked = Boolean(snapshotId && basket.includes(snapshotId))
          const comparable = canCompare && Boolean(snapshotId && snap)

          return (
            <article key={item.activity_id} className={cx('ev-card', picked && 'is-picked')}>
              {comparable ? (
                <button
                  type="button"
                  className={cx('ev-card__pick', picked && 'is-picked')}
                  aria-pressed={picked}
                  onClick={(e) => {
                    e.preventDefault()
                    e.stopPropagation()
                    togglePick(snapshotId)
                  }}
                >
                  <Icon name={picked ? 'check' : 'compare'} size={12} />
                  {picked ? '已选' : '加入比较'}
                </button>
              ) : null}

              <Link
                to={snapshotId ? `/evidence/${encodeURIComponent(snapshotId)}` : '#'}
                state={linkState}
                className="ev-card__link"
              >
                <div className="ev-card__vis">
                  {isPartial ? <span className="ev-card__partial">部分覆盖</span> : null}

                  {visual?.type === 'lines' ? (
                    <MiniMultiSpark series={visual.series} />
                  ) : visual?.type === 'dots' ? (
                    <div className="ev-mini-dots">
                      <div className="ev-mini-dots__row" aria-hidden="true">
                        {visual.dots.map((d) => (
                          <span key={d.key} className={cx('ev-mini-dot', d.cls)} title={d.label} />
                        ))}
                      </div>
                      <span className="ev-mini-dots__caption">{visual.caption}</span>
                    </div>
                  ) : visual?.type === 'budget' ? (
                    <div className="ev-mini-budget">
                      <div className="ev-mini-budget__nums mono">
                        <strong>{visual.left}</strong>
                        <span className="hf-dim">{visual.right}</span>
                      </div>
                      {visual.known ? (
                        <div className="ev-mini-budget__track" aria-hidden="true">
                          <div
                            className={cx(
                              'ev-mini-budget__fill',
                              visual.status === 'over' ? 'is-over' : visual.status === 'warning' ? 'is-warn' : '',
                            )}
                            {...visualAttrs({ width: `${Math.max(4, Math.round(visual.ratio * 100))}%` })}
                          />
                          {visual.warnPct > 0 && visual.warnPct < 100 ? (
                            <span className="ev-mini-budget__mark" {...visualAttrs({ left: `${visual.warnPct}%` })} />
                          ) : null}
                        </div>
                      ) : null}
                    </div>
                  ) : (
                    <div className="ev-mini-fallback">
                      <strong>{visual?.kindLabel || (entry === undefined ? '正在读取微缩图…' : '系统证据')}</strong>
                      <span className="mono">{visual?.window || fallbackMeta || '范围以快照为准'}</span>
                    </div>
                  )}
                </div>

                <div className="ev-card__foot">
                  <span className="ev-card__title" title={title}>{title}</span>
                  <span className="ev-card__meta mono">{timeLine || '—'}</span>
                  {snap ? <span className="ev-card__meta">不可变证据{identity?.coverage ? ` · 覆盖 ${identity.coverage}` : ''}{identity?.bucket ? ` · 桶 ${identity.bucket}` : ''}</span> : null}
                </div>
              </Link>
            </article>
          )
        })}
      </div>

      {/* Bottom fixed/sticky comparison basket bar */}
      {canCompare && basket.length > 0 ? (
        <div className="ev-basket-bar" role="region" aria-label="证据比较篮">
          <span className="ev-basket-bar__copy">
            已选 <strong className="mono">{basket.length}</strong> 份证据
            {basket.length < 2 ? <span className="hf-dim">（再选 1 份即可直接比较）</span> : null}
          </span>
          <div className="ev-basket-bar__actions">
            <Button size="sm" variant="ghost" onClick={() => setBasket([])}>清空</Button>
            <Link
              className="btn sm secondary"
              to={comparisonEntryHref({ items: basket.map((snapshot_id) => ({ snapshot_id })) })}
              state={linkState}
            >
              比较
            </Link>
          </div>
        </div>
      ) : null}
    </>
  )
}
