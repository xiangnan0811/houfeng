import { visualAttrs } from '../../ui/visualAttrs'
import { Fragment, type CSSProperties, useState } from 'react'
import { Link } from 'react-router-dom'

import { Panel, State, toneStyle, type Tone } from '../../ui'
import type { SubscriptionOverview, SubscriptionRenewalQueueItem } from '../../lib/types'
import { daysUntilDate, renewalLabel, renewalTimingLabel, renewalUrgency, type RenewalUrgency } from '../assetPageUtils'
import { Amount } from './Amount'
import { exchangeRateStatusLabel } from './exchangeRatePresentation'
import { shortDate } from './shortDate'

const DECISION_TONES: Readonly<Record<string, Tone>> = { keep: 'ok', unreviewed: 'notice', cancel: 'alert' }

/** 面板内的空 / 加载 / 不可用状态，不撑高面板。 */
export function InsightEmpty({ title, detail, busy = false }: { title: string; detail?: string; busy?: boolean }) {
  return (
    <p className="sub-empty" role={busy ? 'status' : undefined} data-busy={busy || undefined}>
      <strong>{title}</strong>
      {detail ? <span>{detail}</span> : null}
    </p>
  )
}

/** 后端对 90 天续费队列最多返回 12 条（与工作台同一上限），达到上限时只能说“至少”。 */
const QUEUE_CAP = 12
const WINDOW_DAYS = 90
const MS_PER_DAY = 86400000

function queueMeta(overview: SubscriptionOverview): string {
  const upcoming = overview.upcoming_renewals.length
  const overdue = overview.overdue_renewal_count ?? overview.overdue_renewals?.length ?? 0
  const within = `90 天内${upcoming >= QUEUE_CAP ? '至少' : ''} ${upcoming} 项`
  return overdue > 0 ? `已逾期 ${overdue} 项 · ${within}` : within
}

const URGENCY_TONES: Record<RenewalUrgency, Tone> = { overdue: 'critical', soon: 'alert', later: 'maintenance' }
const urgencyStyle = (days: number | null, more?: CSSProperties) => toneStyle(URGENCY_TONES[renewalUrgency(days)], more)

type QueueEntry = { item: SubscriptionRenewalQueueItem; days: number | null; title: string }

/** 未来 90 天的刻度尺：位置是续费日，高度是月成本。它是列表的图形对照，键盘与读屏走下方列表。 */
function RenewalRuler({ entries, now, activeID, onActive, onSelectVPS }: {
  entries: QueueEntry[]
  now: number
  activeID: string | null
  onActive: (id: string | null) => void
  onSelectVPS: (vpsID: string) => void
}) {
  // 同日续费按月成本降序先画高柱再画矮柱，避免矮柱被同日高柱完全遮住。
  const upcoming = entries
    .filter((entry): entry is QueueEntry & { days: number } => entry.days != null && entry.days >= 0 && entry.days <= WINDOW_DAYS)
    .sort((a, b) => (b.item.monthly_price_base ?? 0) - (a.item.monthly_price_base ?? 0))
  const overdue = entries.filter((entry) => entry.days != null && entry.days < 0)
  const max = Math.max(...entries.map(({ item }) => item.monthly_price_base ?? 0), 0)
  const height = ({ item }: QueueEntry) => 26 + (max > 0 ? ((item.monthly_price_base ?? 0) / max) * 74 : 0)
  const mark = (entry: QueueEntry, left: string) => (
    <Fragment key={entry.item.subscription_id}>
    {/* a11y-allow-nonsemantic-click: keyboard-complete-row -- the list below exposes the same action as a button. */}
    <span
      className="sub-ruler__mark"
      data-active={entry.item.subscription_id === activeID || undefined}
      {...visualAttrs(urgencyStyle(entry.days, { left, height: `${height(entry)}%` }))}
      onPointerEnter={() => onActive(entry.item.subscription_id)}
      onClick={() => onSelectVPS(entry.item.vps_id)}
    />
    </Fragment>
  )
  const dayLabel = (days: number) => {
    const date = new Date(now + days * MS_PER_DAY)
    return `${date.getUTCMonth() + 1}/${date.getUTCDate()}`
  }
  return (
    <div className="sub-ruler" aria-hidden="true" data-overdue={overdue.length > 0 || undefined} onPointerLeave={() => onActive(null)}>
      {overdue.length > 0 ? (
        <div className="sub-ruler__late">
          <div className="sub-ruler__field">{overdue.map((entry, i) => mark(entry, `${((i + 1) / (overdue.length + 1)) * 100}%`))}</div>
          <span>逾期</span>
        </div>
      ) : null}
      <div className="sub-ruler__days">
        <div className="sub-ruler__field">{upcoming.map((entry) => mark(entry, `${(entry.days / WINDOW_DAYS) * 100}%`))}</div>
        {[0, 30, 60, 90].map((days) => <span key={days} {...visualAttrs({ left: `${(days / WINDOW_DAYS) * 100}%` })}>{days === 0 ? '今天' : dayLabel(days)}</span>)}
      </div>
    </div>
  )
}

export function RenewalQueue({ overview, loading, error, baseCurrency, onSelectVPS }: {
  overview: SubscriptionOverview | null
  loading: boolean
  error: string | null
  baseCurrency: string
  onSelectVPS: (vpsID: string) => void
}) {
  const [mountedAt] = useState(Date.now)
  const [activeID, setActiveID] = useState<string | null>(null)
  // 剩余天数与后端 90 天窗口、逾期队列取同一个 UTC“今天”，摘要时刻无效时退回当前时间。
  const generatedAt = Date.parse(overview?.snapshot_generated_at ?? '')
  const now = Number.isNaN(generatedAt) ? mountedAt : generatedAt
  const entries: QueueEntry[] = [...(overview?.overdue_renewals ?? []), ...(overview?.upcoming_renewals ?? [])].map((item) => ({
    item,
    days: daysUntilDate(item.renew_at, now),
    title: item.display_name || item.vps_display_name || item.vps_id,
  }))

  return (
    <Panel flush className="sub-renewals" title="续费队列" meta={overview ? queueMeta(overview) : loading ? '加载中' : '不可用'}>
      {loading ? (
        <InsightEmpty title="正在加载续费队列" busy />
      ) : error ? (
        <InsightEmpty title="续费队列不可用" detail={error} />
      ) : entries.length === 0 ? (
        <InsightEmpty title="暂无临近续费" detail="未来 90 天没有需要处理的订阅续费。" />
      ) : (
        <>
          <RenewalRuler entries={entries} now={now} activeID={activeID} onActive={setActiveID} onSelectVPS={onSelectVPS} />
          <ul className="sub-queue" role="list" aria-label="续费项目" tabIndex={entries.length > 5 ? 0 : undefined} onPointerLeave={() => setActiveID(null)}>
            {entries.map(({ item, days, title }) => {
              const rateLabel = exchangeRateStatusLabel(item.exchange_rate_status)
              const id = item.subscription_id
              return (
                <li key={id}>
                  <button
                    type="button"
                    className="sub-queue__row"
                    {...visualAttrs(urgencyStyle(days))}
                    data-active={id === activeID || undefined}
                    onPointerEnter={() => setActiveID(id)}
                    onFocus={() => setActiveID(id)}
                    onBlur={() => setActiveID(null)}
                    onClick={() => onSelectVPS(item.vps_id)}
                  >
                    <span className="sub-queue__when">
                      <strong>{renewalTimingLabel(days)}</strong>
                      <time className="mono" dateTime={item.renew_at ?? undefined} title={item.renew_at ?? undefined}>{shortDate(item.renew_at, now)}</time>
                    </span>
                    <span className="sub-queue__name">
                      <strong>{title}</strong>
                      <small>{[item.vps_display_name !== title ? item.vps_display_name : '', item.provider_name || '未记录服务商'].filter(Boolean).join(' · ')}</small>
                    </span>
                    <State tone={Object.hasOwn(DECISION_TONES, item.renewal_decision) ? DECISION_TONES[item.renewal_decision]! : 'idle'}>{renewalLabel(item.renewal_decision)}</State>
                    <span className="sub-queue__cost">
                      <Amount value={item.monthly_price_base} currency={item.base_currency || baseCurrency} per="月" />
                      {rateLabel ? <small>{rateLabel}</small> : null}
                    </span>
                  </button>
                </li>
              )
            })}
          </ul>
        </>
      )}
    </Panel>
  )
}

export function ArchivedCharges({ overview, baseCurrency }: { overview: SubscriptionOverview; baseCurrency: string }) {
  const unknownCount = overview.archived_unknown_amount_count ?? 0
  const costs = overview.archived_potential_costs ?? []
  const missing = overview.archived_missing_subscription_assets ?? []
  const empty = costs.length === 0 && missing.length === 0
  return (
    <Panel
      flush
      className="sub-archived"
      title="已归档资产潜在扣费"
      meta={empty ? '暂无待核对的归档扣费' : '不计入当前成本'}
      action={empty ? null : <Amount value={unknownCount > 0 ? null : overview.archived_potential_monthly_cost} currency={baseCurrency} per="月" />}
    >
      {unknownCount > 0 ? <p className="sub-note" role="status">{unknownCount} 项金额未知，未按零费用处理。</p> : null}
      {empty ? null : (
        <ul className="sub-archived__list">
          {costs.map((row) => {
            const rateLabel = exchangeRateStatusLabel(row.exchange_rate_status)
            return (
              <li key={row.subscription_id}>
                <strong>{row.vps_display_name || row.vps_id}</strong>
                <State tone={row.auto_renew_check === 'enabled' ? 'alert' : 'notice'}>{row.auto_renew_check === 'enabled' ? '服务商自动续费已开启' : '服务商自动续费待核对'}</State>
                <span>{rateLabel ? <small>{rateLabel}</small> : null}<Amount value={row.monthly_price_base} currency={baseCurrency} per="月" /></span>
                <Link className="btn sm secondary" to={`/archive/${encodeURIComponent(row.vps_id)}`}>核对扣费</Link>
              </li>
            )
          })}
          {missing.map((asset) => (
            <li key={asset.vps_id}>
              <strong>{asset.display_name || asset.vps_id}</strong>
              <State tone="notice">缺少账单</State>
              <span><Amount value={null} currency={baseCurrency} /></span>
              <Link className="btn sm secondary" to={`/archive/${encodeURIComponent(asset.vps_id)}`}>核对扣费</Link>
            </li>
          ))}
        </ul>
      )}
    </Panel>
  )
}
