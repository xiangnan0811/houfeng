import { useState } from 'react'

import { Panel, Views } from '../../ui'
import { paymentMethodLabel } from '../../lib/assetOptions'
import type { SubscriptionBreakdownItem, SubscriptionCostRow, SubscriptionStatistics } from '../../lib/types'
import { Amount } from './Amount'
import { knownShareCaption, type KnownMonthlyAmount } from './exchangeRatePresentation'
import { money } from './insightFormat'
import { InsightEmpty } from './SubscriptionInsightLists'

export type SubscriptionBreakdownKind = 'subscription' | 'provider' | 'category' | 'currency' | 'payment' | 'region'

export type DetailsFilter = { vps_id?: string; provider_id?: string; currency?: string; renew_within_days?: string }

const KINDS: ReadonlyArray<{ value: SubscriptionBreakdownKind; label: string }> = [
  { value: 'subscription', label: '订阅' },
  { value: 'provider', label: '服务商' },
  { value: 'category', label: '分类' },
  { value: 'currency', label: '币种' },
  { value: 'payment', label: '支付方式' },
  { value: 'region', label: '区域' },
]

type Slice = { key: string; label: string; hint: string; cost: number; filter: DetailsFilter | null }

function fromRows(rows: SubscriptionCostRow[]): Slice[] {
  return rows
    .filter((row) => row.monthly_price_base != null)
    .map((row) => ({
      key: row.subscription_id,
      label: row.display_name || row.vps_display_name || row.vps_id,
      hint: `${money(row.price, row.currency)}${row.exchange_rate_status === 'stale' ? ' · 汇率过期' : ''}`,
      cost: row.monthly_price_base ?? 0,
      filter: { vps_id: row.vps_id },
    }))
}

function fromStatistics(statistics: SubscriptionStatistics | null, kind: Exclude<SubscriptionBreakdownKind, 'subscription'>, providerIDs: ReadonlySet<string>): Slice[] {
  const items: SubscriptionBreakdownItem[] = statistics?.[`${kind}_breakdown`] ?? []
  return items.map((item) => ({
    key: item.key,
    label: kind === 'payment' ? paymentMethodLabel(item.label) : item.label,
    hint: `${item.subscription_count} 项订阅`,
    cost: item.monthly_cost,
    // 只有明细页真实支持的维度可以下钻；没有服务商 ID 的分组不能筛选。
    filter: kind === 'currency' ? { currency: item.key } : kind === 'provider' && providerIDs.has(item.key) ? { provider_id: item.key } : null,
  }))
}

const CENTER = 70
const RADIUS = 58
const TOP = 5
const GAP_RAD = 1.5 / RADIUS
const MIN_ARC_RAD = 1.5 / RADIUS

/** 从 12 点钟起按真实弧段画 path，避免多个 circle 的 stroke-dasharray 在命中测试里互相遮挡。 */
function arcPath(startAngle: number, endAngle: number): string {
  const span = Math.max(MIN_ARC_RAD, endAngle - startAngle)
  const start = startAngle - Math.PI / 2
  const end = startAngle + span - Math.PI / 2
  const x1 = CENTER + RADIUS * Math.cos(start)
  const y1 = CENTER + RADIUS * Math.sin(start)
  const x2 = CENTER + RADIUS * Math.cos(end)
  const y2 = CENTER + RADIUS * Math.sin(end)
  const large = span > Math.PI ? 1 : 0
  return `M ${x1.toFixed(2)} ${y1.toFixed(2)} A ${RADIUS} ${RADIUS} 0 ${large} 1 ${x2.toFixed(2)} ${y2.toFixed(2)}`
}

type Props = {
  kind: SubscriptionBreakdownKind
  onKindChange: (kind: SubscriptionBreakdownKind) => void
  rows: SubscriptionCostRow[]
  overviewLoading: boolean
  overviewError: string | null
  statistics: SubscriptionStatistics | null
  statisticsLoading: boolean
  statisticsError: string | null
  knownAmount: KnownMonthlyAmount
  baseCurrency: string
  onSelect: (filter: DetailsFilter) => void
}

export function SpendBreakdown({ kind, onKindChange, rows, overviewLoading, overviewError, statistics, statisticsLoading, statisticsError, knownAmount, baseCurrency, onSelect }: Props) {
  const [activeKey, setActiveKey] = useState<string | null>(null)
  const bySubscription = kind === 'subscription'
  const loading = bySubscription ? overviewLoading : statisticsLoading && !statistics
  const error = bySubscription ? overviewError : statisticsError ? '年度统计未加载，成本构成暂不展示。' : null

  const slices = (bySubscription ? fromRows(rows) : fromStatistics(statistics, kind, new Set(rows.map((row) => row.provider_id).filter(Boolean))))
    .sort((left, right) => right.cost - left.cost)
  const total = slices.reduce((sum, slice) => sum + slice.cost, 0)
  const max = slices[0]?.cost ?? 0
  const share = (cost: number) => (total > 0 ? (cost / total) * 100 : 0)

  // 环图保留前五项，其余合并；列表始终列全。
  const rest = slices.slice(TOP)
  const arcs = [
    ...slices.slice(0, TOP).map((slice) => ({ key: slice.key, cost: slice.cost, slice: slice as Slice | null })),
    ...(rest.length > 0 ? [{ key: 'other', cost: rest.reduce((sum, slice) => sum + slice.cost, 0), slice: null }] : []),
  ]
  const activeArc = activeKey == null ? null : rest.some((slice) => slice.key === activeKey) ? 'other' : activeKey
  const focused = activeKey === 'other'
    ? { label: `其他 ${rest.length} 项`, cost: arcs.at(-1)!.cost }
    : slices.find((slice) => slice.key === activeKey) ?? null

  const caption = bySubscription && overviewLoading ? null : knownShareCaption(knownAmount)

  return (
    <Panel
      flush
      className="sub-spend"
      title="成本构成"
      action={<Views label="构成维度" items={KINDS} value={kind} onChange={(next) => { setActiveKey(null); onKindChange(next) }} />}
    >
      {caption && !knownAmount.allUnknown ? <p className="sub-note" role="status">{caption}</p> : null}
      {loading ? (
        <InsightEmpty title="正在加载成本构成" busy />
      ) : error ? (
        <InsightEmpty title={bySubscription ? '月成本不可用' : '构成数据不可用'} detail={error} />
      ) : knownAmount.allUnknown ? (
        <InsightEmpty title="金额待核对" detail={`另有 ${knownAmount.unknownCount} 项待核对，不能按零金额绘制构成。`} />
      ) : slices.length === 0 ? (
        <InsightEmpty title="暂无可展示成本" detail="当前没有可换算为基准货币的订阅成本。" />
      ) : (
        <div className="sub-spend__body" onPointerLeave={() => setActiveKey(null)}>
          <div className="sub-donut">
            <svg viewBox="0 0 140 140" role="img" aria-label={`月成本构成，总计 ${money(total, baseCurrency)}`}>
              <circle className="sub-donut__track" cx={CENTER} cy={CENTER} r={RADIUS} />
              {arcs.map((arc, i) => {
                if (!(arc.cost > 0) || !(total > 0)) return null
                const before = arcs.slice(0, i).reduce((sum, prior) => sum + prior.cost, 0)
                const filter = arc.slice?.filter
                const common = {
                  className: 'sub-donut__arc',
                  'data-slice': arc.slice ? i : 'other',
                  'data-active': activeArc === arc.key || undefined,
                  'data-dim': (activeArc != null && activeArc !== arc.key) || undefined,
                  'data-link': filter ? '' : undefined,
                  onPointerEnter: () => setActiveKey(arc.key),
                  onClick: filter ? () => onSelect(filter) : undefined,
                }
                if (arc.cost >= total) {
                  return <circle key={arc.key} {...common} cx={CENTER} cy={CENTER} r={RADIUS} />
                }
                const startAngle = (before / total) * Math.PI * 2
                const sweep = (arc.cost / total) * Math.PI * 2
                const endAngle = startAngle + Math.max(MIN_ARC_RAD, sweep - GAP_RAD)
                return <path key={arc.key} {...common} d={arcPath(startAngle, endAngle)} />
              })}
            </svg>
            <div className="sub-donut__center" aria-hidden="true">
              <span>{focused ? focused.label : baseCurrency}</span>
              <strong>{focused ? `${share(focused.cost).toFixed(1)}%` : total.toFixed(total >= 10000 ? 0 : 2)}</strong>
              <span>{focused ? money(focused.cost, baseCurrency) : '每月'}</span>
            </div>
          </div>
          <ul className="sub-spend__list" role="list" aria-label="成本构成明细" tabIndex={slices.length > 5 ? 0 : undefined}>
            {slices.map((slice, i) => {
              const filter = slice.filter
              const body = (
                <>
                  <span className="sub-spend__name">
                    <strong>{slice.label}</strong>
                    <small>{slice.hint}</small>
                  </span>
                  <span className="sub-spend__cost">
                    <Amount value={slice.cost} currency={baseCurrency} />
                    <small>{share(slice.cost).toFixed(1)}%</small>
                  </span>
                  <progress aria-label={`${slice.label} 月成本`} max={max || 1} value={slice.cost} />
                </>
              )
              const shared = {
                className: 'sub-spend__row',
                'data-slice': i < TOP ? i : 'other',
                'data-active': slice.key === activeKey || (activeKey === 'other' && i >= TOP) || undefined,
                onPointerEnter: () => setActiveKey(slice.key),
              }
              return (
                <li key={slice.key}>
                  {filter
                    ? <button type="button" {...shared} onFocus={() => setActiveKey(slice.key)} onBlur={() => setActiveKey(null)} onClick={() => onSelect(filter)}>{body}</button>
                    : <div {...shared}>{body}</div>}
                </li>
              )
            })}
          </ul>
        </div>
      )}
    </Panel>
  )
}
