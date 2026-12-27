import { useMemo, useState } from 'react'

import { Button } from '../../../components/atoms'
import { formatMoney } from '../../../lib/format'
import type { SubscriptionRecord, VPSAssetRecord } from '../../../lib/types'
import { groupSubscriptionsByVPS, selectPrimarySubscription } from '../../assetPageUtils'
import { exchangeRateNeedsAttention } from '../../subscriptions/exchangeRatePresentation'
import type { DecisionQueueItem, RenewalWindow } from '../types'
import { daysUntilDate } from '../utils'
import { cx, Icon, Panel, type Tone } from '../../../ui'

export type ScatterHostPoint = {
  vps: VPSAssetRecord
  subscription: SubscriptionRecord | null
  daysUntilRenew: number | null
  inWindow: boolean
  monthlyBase: number | null
  costNeedsCheck: boolean
  currencyLabel: string
  peakLoad: number | null
  needsAction: boolean
  tone: Tone
  decided: boolean
  reason: string
  priority: number
}

type Props = {
  allVPS: readonly VPSAssetRecord[]
  subscriptions: readonly SubscriptionRecord[]
  decisionQueue: readonly DecisionQueueItem[]
  peakLoadByVPS: ReadonlyMap<string, number | null>
  renewalWindow: RenewalWindow
  loading: boolean
  error: string | null
  onRetry: () => void
  onSelectVPS: (vps: VPSAssetRecord) => void
}

function hostReason(
  vps: VPSAssetRecord,
  sub: SubscriptionRecord | null,
  days: number | null,
  inWindow: boolean,
  costCheck: boolean,
  peakLoad: number | null,
): string {
  if (vps.renewal_decision === 'cancel' && (!vps.auto_renew_check || vps.auto_renew_check === 'unchecked' || vps.auto_renew_check === 'enabled')) {
    return '拟结束使用，自动续费待核对'
  }
  if (vps.renewal_decision === 'cancel') return vps.renewal_reason || '已标记结束使用，待归档收尾'
  if (inWindow && days !== null) {
    if (days <= 0) return '已到续费日，尚未明确取舍'
    return `${days} 天后续费，${vps.renewal_decision === 'unreviewed' ? '尚未评估' : '待复核'}`
  }
  if (costCheck) return '缺有效汇率，月费待核对'
  if (!sub) return '缺少订阅账单记录'
  if (vps.active_monitoring_instance_link_count <= 0) return '未接入监控实例'
  if (peakLoad !== null && peakLoad >= 85) return `分桶均值最高负载 ${peakLoad.toFixed(0)}%，需核对承载`
  if (vps.renewal_decision === 'unreviewed') return '尚未记录续费意向'
  return vps.renewal_reason || '已确认保留意向'
}

/** Log-like segmented Y mapping (returns 0..1 from bottom to top). */
function costToRatio(value: number, maxCost: number): number {
  const top = Math.max(maxCost, 60)
  const clamped = Math.max(0, value)
  return Math.min(1, Math.log1p(clamped / 12) / Math.log1p(top / 12))
}

function dotRadius(peakLoad: number | null): number {
  if (peakLoad == null || !Number.isFinite(peakLoad)) return 5
  const clamped = Math.max(0, Math.min(100, peakLoad))
  return 3 + (clamped / 100) * 5 // diameter 6px – 16px
}

export function AssetDecisionScatter({
  allVPS,
  subscriptions,
  decisionQueue,
  peakLoadByVPS,
  renewalWindow,
  loading,
  error,
  onRetry,
  onSelectVPS,
}: Props) {
  const [hoveredId, setHoveredId] = useState<string | null>(null)
  const [expandedQueue, setExpandedQueue] = useState(false)

  const queueMap = useMemo(
    () => new Map(decisionQueue.map((item) => [item.vps.vps_id, item])),
    [decisionQueue],
  )

  const activeByVPS = useMemo(
    () => groupSubscriptionsByVPS(subscriptions.filter(subscription => subscription.status === 'active')),
    [subscriptions],
  )

  const points: ScatterHostPoint[] = useMemo(() => {
    const merged = new Map<string, VPSAssetRecord>()
    for (const v of allVPS) if (v.lifecycle_status !== 'archived') merged.set(v.vps_id, v)
    for (const q of decisionQueue) if (!merged.has(q.vps.vps_id)) merged.set(q.vps.vps_id, q.vps)

    return [...merged.values()].map((vps) => {
      const qItem = queueMap.get(vps.vps_id)
      const sub = qItem?.subscription?.status === 'active'
        ? qItem.subscription
        : selectPrimarySubscription(activeByVPS, vps.vps_id)
      const days = daysUntilDate(sub?.renew_at)
      const inWindow = days !== null && days <= renewalWindow
      const rateAttention = Boolean(sub && exchangeRateNeedsAttention(sub.exchange_rate_status))
      const rawBase = sub?.monthly_price_base
      const hasValidBase = sub != null && !rateAttention && rawBase != null && Number.isFinite(rawBase) && rawBase >= 0
      const costNeedsCheck = sub == null || rateAttention || !hasValidBase
      const currencyLabel = hasValidBase
        ? `${formatMoney(rawBase!, sub.base_currency || 'CNY')}/月`
        : sub
          ? `${formatMoney(sub.monthly_price, sub.currency)}/月（待折算）`
          : '缺订阅'
      const peakLoad = peakLoadByVPS.get(vps.vps_id) ?? null
      const isCancel = vps.renewal_decision === 'cancel'
      const isDecided = vps.renewal_decision === 'keep'
      const needsAction = isCancel || vps.renewal_decision === 'unreviewed' || inWindow || costNeedsCheck
      // Beyond the window nothing is due yet; colouring every dot would leave no signal.
      const tone: Tone = isCancel ? 'critical' : (inWindow || costNeedsCheck) && !isDecided ? 'alert' : 'idle'
      let priority = 0
      if (inWindow && days !== null) {
        priority += 1000 + Math.max(0, renewalWindow - Math.max(0, days)) * 10
      }
      if (isCancel) {
        const autoUnchecked = !vps.auto_renew_check || vps.auto_renew_check === 'unchecked' || vps.auto_renew_check === 'enabled'
        priority += autoUnchecked ? 420 : 220
      }
      if (vps.renewal_decision === 'unreviewed') priority += 120
      if (costNeedsCheck) priority += 90
      if (peakLoad !== null && peakLoad >= 85) priority += 70
      if (qItem && qItem.qualityIssues.length > 0) priority += qItem.qualityIssues.length * 6

      return {
        vps,
        subscription: sub,
        daysUntilRenew: days,
        inWindow,
        monthlyBase: hasValidBase ? rawBase! : null,
        costNeedsCheck,
        currencyLabel,
        peakLoad,
        needsAction,
        tone,
        decided: isDecided && !costNeedsCheck,
        reason: hostReason(vps, sub, days, inWindow, costNeedsCheck, peakLoad),
        priority,
      }
    }).sort((a, b) => {
      if (b.priority !== a.priority) return b.priority - a.priority
      const da = a.daysUntilRenew ?? 9999
      const db = b.daysUntilRenew ?? 9999
      if (da !== db) return da - db
      return (b.monthlyBase ?? 0) - (a.monthlyBase ?? 0)
    })
  }, [allVPS, decisionQueue, queueMap, activeByVPS, renewalWindow, peakLoadByVPS])
  // Scatter layout coordinates in a 760x350 logical SVG coordinate space
  const chart = useMemo(() => {
    const W = 760
    const H = 352
    const padL = 56
    const padT = 22
    const padR = 14
    const noDateW = 166
    const gapCol = 14
    const checkTotal = points.filter((p) => p.costNeedsCheck).length
    const costCheckH = checkTotal > 0 ? 40 : 0
    const padB = 26

    const mainLeft = padL
    const mainRight = W - padR - noDateW - gapCol
    const mainWidth = mainRight - mainLeft
    const noDateLeft = mainRight + gapCol
    const noDateRight = W - padR

    const plotTop = padT
    const plotBottom = H - padB - (checkTotal > 0 ? costCheckH + 8 : 4)
    const plotHeight = plotBottom - plotTop
    const checkRowTop = plotBottom + 8
    const checkRowY = checkRowTop + costCheckH / 2
    const costY = (value: number, maxCost: number) => plotBottom - 10 - costToRatio(value, maxCost) * (plotHeight - 20)

    const knownCosts = points.map((p) => p.monthlyBase).filter((v): v is number => v != null && v > 0)
    const maxCost = knownCosts.length ? Math.max(80, Math.ceil(Math.max(...knownCosts) / 50) * 50) : 200

    const yTicks = [0, 30, 80, maxCost].filter((v, i, arr) => i === 0 || v > arr[i - 1]! + 15)
    const xTicks = [0, Math.round(renewalWindow / 3), Math.round((renewalWindow * 2) / 3), renewalWindow]

    // Sort no-date / out-of-window hosts by descending cost and distribute vertically without collision
    const noDatePts = points
      .filter((p) => !p.inWindow && !p.costNeedsCheck)
      .sort((a, b) => (b.monthlyBase ?? 0) - (a.monthlyBase ?? 0) || a.vps.display_name.localeCompare(b.vps.display_name))
    const noDatePos = new Map<string, { x: number; y: number }>()
    const ndStep = noDatePts.length > 1 ? Math.min(24, (plotHeight - 40) / Math.max(1, noDatePts.length - 1)) : 0
    noDatePts.forEach((pt, idx) => {
      const targetY = plotBottom - 14 - costToRatio(pt.monthlyBase!, maxCost) * (plotHeight - 40)
      const slotY = plotTop + 28 + idx * ndStep
      const prevY = idx > 0 ? noDatePos.get(noDatePts[idx - 1]!.vps.vps_id)!.y : -Infinity
      const finalY = Math.min(plotBottom - 10, Math.max(plotTop + 26, Math.max(prevY + 21, targetY * 0.35 + slotY * 0.65)))
      noDatePos.set(pt.vps.vps_id, { x: noDateLeft + 18, y: finalY })
    })

    let checkRowCount = 0

    const positioned = points.map((pt) => {
      const r = dotRadius(pt.peakLoad)
      let cxPos: number
      let cyPos: number
      let inNoDate = false
      if (pt.costNeedsCheck) {
        const idx = checkRowCount++
        if (pt.inWindow && pt.daysUntilRenew !== null) {
          const ratio = Math.max(0, Math.min(1, pt.daysUntilRenew / Math.max(1, renewalWindow)))
          cxPos = mainLeft + 14 + ratio * (mainWidth - 28)
        } else {
          const frac = checkTotal <= 1 ? 0.5 : (idx + 0.5) / checkTotal
          cxPos = noDateLeft + 18 + frac * (noDateRight - noDateLeft - 36)
        }
        cyPos = checkRowY
      } else if (pt.inWindow && pt.daysUntilRenew !== null) {
        cyPos = costY(pt.monthlyBase!, maxCost)
        const xRatio = Math.max(0, Math.min(1, pt.daysUntilRenew / Math.max(1, renewalWindow)))
        cxPos = mainLeft + 14 + xRatio * (mainWidth - 28)
      } else {
        inNoDate = true
        const p = noDatePos.get(pt.vps.vps_id)!
        cxPos = p.x
        cyPos = p.y
      }
      return { pt, x: cxPos, y: cyPos, r, inNoDate, lx: cxPos + r + 6, ly: cyPos + 4, anchor: 'start' as 'start' | 'end' }
    })

    const placed: Array<{ x1: number; y1: number; x2: number; y2: number }> = []
    for (const item of positioned) {
      if (item.inNoDate) {
        item.lx = item.x + item.r + 7
        item.ly = item.y + 4
        item.anchor = 'start'
        continue
      }
      const estW = Math.min(98, item.pt.vps.display_name.length * 6.8 + 8)
      const estH = 14
      const preferLeft = item.x + item.r + estW > mainRight - 4
      const candidates: Array<{ lx: number; ly: number; anchor: 'start' | 'end' }> = preferLeft
        ? [
            { lx: item.x - item.r - 6, ly: item.y + 4, anchor: 'end' },
            { lx: item.x - item.r - 6, ly: item.y - item.r - 5, anchor: 'end' },
            { lx: item.x - item.r - 6, ly: item.y + item.r + 13, anchor: 'end' },
          ]
        : [
            { lx: item.x + item.r + 6, ly: item.y + 4, anchor: 'start' },
            { lx: item.x + item.r + 6, ly: item.y - item.r - 4, anchor: 'start' },
            { lx: item.x + item.r + 6, ly: item.y + item.r + 13, anchor: 'start' },
            { lx: item.x - item.r - 6, ly: item.y + 4, anchor: 'end' },
          ]
      let chosen = candidates[0]!
      for (const c of candidates) {
        const x1 = c.anchor === 'start' ? c.lx : c.lx - estW
        const x2 = x1 + estW
        const y1 = c.ly - estH + 2
        const y2 = c.ly + 2
        const hits = placed.some((b) => x1 < b.x2 && x2 > b.x1 && y1 < b.y2 && y2 > b.y1)
        if (!hits) {
          chosen = c
          break
        }
      }
      const fx1 = chosen.anchor === 'start' ? chosen.lx : chosen.lx - estW
      placed.push({ x1: fx1, y1: chosen.ly - estH + 2, x2: fx1 + estW, y2: chosen.ly + 2 })
      item.lx = chosen.lx
      item.ly = chosen.ly
      item.anchor = chosen.anchor
    }

    return {
      W,
      H,
      mainLeft,
      mainRight,
      mainWidth,
      noDateLeft,
      noDateRight,
      plotTop,
      plotBottom,
      plotHeight,
      checkRowTop,
      checkRowY,
      costCheckH,
      maxCost,
      yTicks: yTicks.map((value) => ({ value, y: costY(value, maxCost) })),
      xTicks,
      positioned,
      hasCheckRow: checkTotal > 0,
      midX: mainLeft + mainWidth * 0.5,
      midY: plotTop + plotHeight * 0.48,
    }
  }, [points, renewalWindow])

  const visibleQueue = expandedQueue ? points : points.slice(0, 6)
  const hoveredPoint = hoveredId ? points.find((p) => p.vps.vps_id === hoveredId) ?? null : null

  return (
    <Panel flush className="ad-hero" aria-label="资产取舍象限与处理顺序">
      <div className="ad-hero__grid">
        {/* Left: Quadrant Scatter */}
        <div className="ad-scatter">
          <div className="ad-scatter__head">
            <span className="ad-scatter__title">到期 × 月费象限</span>
            {hoveredPoint ? (
              <span className="ad-scatter__hover">
                <strong>{hoveredPoint.vps.display_name}</strong>
                <span className="mono"> · {hoveredPoint.currencyLabel}</span>
                {hoveredPoint.daysUntilRenew !== null ? (
                  <span className="mono"> · {hoveredPoint.daysUntilRenew <= 0 ? '已到期' : `${hoveredPoint.daysUntilRenew} 天`}</span>
                ) : (
                  <span> · 无续费日期</span>
                )}
                {hoveredPoint.peakLoad !== null ? (
                  <span className="mono"> · 分桶均值最高负载 {hoveredPoint.peakLoad.toFixed(0)}%</span>
                ) : null}
              </span>
            ) : (
              <span className="ad-scatter__legend">
                <span><i className="is-crit" />结束使用</span>
                <span><i className="is-alert" />待核对</span>
                <span><i className="is-decided" />已决定</span>
                <span className="hf-dim">圆径 = 分桶均值最高负载</span>
              </span>
            )}
          </div>

          {loading ? (
            <div className="ad-scatter__state" role="status">正在读取资产与订阅数据…</div>
          ) : error ? (
            <div className="ad-scatter__state" role="alert">
              <span>资产数据不可用：{error}</span>
              <Button variant="secondary" size="sm" onClick={onRetry}>重试</Button>
            </div>
          ) : points.length === 0 ? (
            <div className="ad-scatter__state" role="status">暂无在役 VPS 资产参与决策。</div>
          ) : (
            <div className="ad-scatter__canvas" role="region" aria-label="到期与月费象限" tabIndex={0}>
              <svg
                viewBox={`0 0 ${chart.W} ${chart.H}`}
                className="ad-scatter__svg"
                role="group"
                aria-label="资产距续费天数与月费散点图，点击节点处理续费决策"
              >
                {/* Quadrant background & "近且贵" focus zone */}
                <rect
                  x={chart.mainLeft}
                  y={chart.plotTop}
                  width={chart.midX - chart.mainLeft}
                  height={chart.midY - chart.plotTop}
                  className="ad-q-hot"
                />
                <text x={chart.mainLeft + 8} y={chart.midY - 9} className="ad-q-label">
                  近且贵
                </text>

                {/* Narrow right column: 窗口外 / 无日期 */}
                <rect
                  x={chart.noDateLeft}
                  y={chart.plotTop}
                  width={chart.noDateRight - chart.noDateLeft}
                  height={chart.plotHeight}
                  className="ad-q-nodate"
                />
                <text x={(chart.noDateLeft + chart.noDateRight) / 2} y={chart.plotTop + 14} textAnchor="middle" className="ad-q-sublabel">
                  窗口外 / 无日期
                </text>

                {/* Bottom band: 金额待核对 (missing exchange rate / missing subscription, never treated as 0) */}
                {chart.hasCheckRow ? (
                  <>
                    <rect x={chart.mainLeft} y={chart.checkRowTop} width={chart.noDateRight - chart.mainLeft} height={chart.costCheckH} className="ad-q-check" />
                    <text x={chart.mainLeft - 8} y={chart.checkRowY + 4} textAnchor="end" className="ad-axis-label">待核对</text>
                  </>
                ) : null}

                {/* Horizontal cost grid lines */}
                {chart.yTicks.map(({ value: val, y }) => {
                  return (
                    <g key={val}>
                      <line x1={chart.mainLeft} y1={y} x2={chart.mainRight} y2={y} className="ad-grid-line" />
                      <text x={chart.mainLeft - 8} y={y + 4} textAnchor="end" className="ad-axis-label mono">
                        ¥{val}
                      </text>
                    </g>
                  )
                })}

                {/* Quadrant split dashed lines */}
                <line x1={chart.midX} y1={chart.plotTop} x2={chart.midX} y2={chart.plotBottom} className="ad-quad-line" />
                <line x1={chart.mainLeft} y1={chart.midY} x2={chart.mainRight} y2={chart.midY} className="ad-quad-line" />

                {/* X-axis ticks (0 -> renewalWindow) */}
                {chart.xTicks.map((d) => {
                  const x = chart.mainLeft + 14 + (d / Math.max(1, renewalWindow)) * (chart.mainWidth - 28)
                  return (
                    <g key={d}>
                      <line x1={x} y1={chart.plotBottom} x2={x} y2={chart.plotBottom + 4} className="ad-tick-line" />
                      <text x={x} y={chart.H - 8} textAnchor="middle" className="ad-axis-label mono">
                        {d === 0 ? '今天' : `${d} 天`}
                      </text>
                    </g>
                  )
                })}

                {/* Asset scatter points */}
                {chart.positioned.map(({ pt, x, y, r, lx, ly, anchor }) => {
                  const active = hoveredId === pt.vps.vps_id
                  const dimmed = hoveredId !== null && !active
                  return (
                    <g
                      key={pt.vps.vps_id}
                      role="button"
                      tabIndex={0}
                      aria-label={`${pt.vps.display_name}，${pt.currencyLabel}，${pt.reason}，点击处理续费决策`}
                      className={cx(
                        'ad-pt',
                        pt.decided && 'is-decided',
                        active && 'is-active',
                        dimmed && 'is-dim',
                      )}
                      data-tone={pt.tone}
                      onPointerEnter={() => setHoveredId(pt.vps.vps_id)}
                      onPointerLeave={() => setHoveredId(null)}
                      onFocus={() => setHoveredId(pt.vps.vps_id)}
                      onBlur={() => setHoveredId(null)}
                      onClick={() => onSelectVPS(pt.vps)}
                      onKeyDown={(e) => {
                        if (e.key === 'Enter' || e.key === ' ') {
                          e.preventDefault()
                          onSelectVPS(pt.vps)
                        }
                      }}
                    >
                      <circle cx={x} cy={y} r={Math.max(11, r + 5)} className="ad-pt__hit" />
                      <circle cx={x} cy={y} r={active ? r + 2 : r} className="ad-pt__dot" />
                      <text x={lx} y={ly} textAnchor={anchor} className="ad-pt__label">
                        {pt.vps.display_name}
                      </text>
                    </g>
                  )
                })}
              </svg>
            </div>
          )}
        </div>

        {/* Right: Priority Order List (340px, capped at 6 rows + expand all) */}
        <aside className="ad-queue" aria-label="处理顺序">
          <header className="ad-queue__head">
            <h2>处理顺序</h2>
            <span className="hf-count">{loading || error ? '—' : points.length}</span>
          </header>

          {loading || error ? (
            <div className="ad-queue__empty">{loading ? '正在读取数据…' : '数据不可用'}</div>
          ) : points.length === 0 ? (
            <div className="ad-queue__empty">暂无待处理资产</div>
          ) : (
            <ol className="ad-queue__list">
              {visibleQueue.map((pt, idx) => {
                const active = hoveredId === pt.vps.vps_id
                const daysText = pt.daysUntilRenew === null
                  ? '无日期'
                  : pt.daysUntilRenew <= 0
                    ? '已到期'
                    : `${pt.daysUntilRenew} 天`
                return (
                  <li
                    key={pt.vps.vps_id}
                    className={cx('ad-qrow', active && 'is-active')}
                    onPointerEnter={() => setHoveredId(pt.vps.vps_id)}
                    onPointerLeave={() => setHoveredId(null)}
                  >
                    {idx === 0 ? (
                      <div className="ad-qrow__inner is-first">
                        <div className="ad-qrow__copy">
                          <div className="ad-qrow__top">
                            <span className="ad-qrow__name hf-clip">{pt.vps.display_name}</span>
                            <span className={cx('ad-qrow__days mono', pt.inWindow && 'is-soon')}>{daysText}</span>
                          </div>
                          <span className="ad-qrow__reason hf-clip" title={pt.reason}>{pt.reason}</span>
                        </div>
                        <Button
                          variant="primary"
                          size="sm"
                          onClick={() => onSelectVPS(pt.vps)}
                        >
                          处理
                        </Button>
                      </div>
                    ) : (
                      <button
                        type="button"
                        className="ad-qrow__inner is-btn"
                        onClick={() => onSelectVPS(pt.vps)}
                      >
                        <div className="ad-qrow__copy">
                          <div className="ad-qrow__top">
                            <span className="ad-qrow__name hf-clip">{pt.vps.display_name}</span>
                            <span className={cx('ad-qrow__days mono', pt.inWindow && 'is-soon')}>{daysText}</span>
                          </div>
                          <span className="ad-qrow__reason hf-clip" title={pt.reason}>{pt.reason}</span>
                        </div>
                        <Icon name="right" size={13} className="ad-qrow__chev" />
                      </button>
                    )}
                  </li>
                )
              })}
            </ol>
          )}

          {!loading && !error && points.length > 6 ? (
            <div className="ad-queue__more">
              <Button variant="ghost" size="sm" onClick={() => setExpandedQueue((v) => !v)}>
                {expandedQueue ? '收起顺序列表' : `全部 ${points.length}`}
              </Button>
            </div>
          ) : null}
        </aside>
      </div>
    </Panel>
  )
}
