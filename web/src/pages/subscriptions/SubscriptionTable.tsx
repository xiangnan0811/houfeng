import { visualAttrs } from '../../ui/visualAttrs'
import type { CSSProperties } from 'react'
import { Link } from 'react-router-dom'

import { Icon, type Tone } from '../../ui'
import { periodLabel, renewalModeFromLegacy, renewalModeLabel } from '../../lib/assetOptions'
import type { SubscriptionRecord, VPSAssetRecord } from '../../lib/types'
import { daysUntilDate, renewalTimingLabel, subscriptionStatusLabel } from '../assetPageUtils'
import { Amount } from './Amount'
import { exchangeRateStatusLabel } from './exchangeRatePresentation'
import { shortDate } from './shortDate'

const WINDOW_DAYS = 90

/** 90 天倒计时环：剩余越少弧越短；逾期为整圈。 */
function DueRing({ days }: { days: number | null }) {
  const circumference = 2 * Math.PI * 9
  const left = days == null ? 0 : days < 0 ? 1 : Math.min(1, Math.max(0.04, days / WINDOW_DAYS))
  return (
    <svg className="sub-due__ring" viewBox="0 0 24 24" aria-hidden="true">
      <circle cx="12" cy="12" r="9" />
      {left > 0 ? <circle cx="12" cy="12" r="9" strokeDasharray={`${left * circumference} ${circumference}`} /> : null}
    </svg>
  )
}

type Row = { record: SubscriptionRecord; days: number | null; active: boolean }

const GROUPS: ReadonlyArray<{ key: string; label: string; has: (row: Row) => boolean }> = [
  { key: 'overdue', label: '已逾期', has: ({ active, days }) => active && days != null && days < 0 },
  { key: 'soon', label: '30 天内续费', has: ({ active, days }) => active && days != null && days >= 0 && days <= 30 },
  { key: 'window', label: '31 至 90 天', has: ({ active, days }) => active && days != null && days > 30 && days <= WINDOW_DAYS },
  { key: 'later', label: '90 天以后', has: ({ active, days }) => active && days != null && days > WINDOW_DAYS },
  { key: 'undated', label: '尚无续费日', has: ({ active, days }) => active && days == null },
  { key: 'inactive', label: '非在用账单', has: ({ active }) => !active },
]

type Props = {
  subscriptions: SubscriptionRecord[]
  vps: ReadonlyMap<string, VPSAssetRecord>
  /** 摘要里的续费意向，VPS 列表不可用时使用。 */
  decisions: ReadonlyMap<string, string>
  referenceNow: number
  baseCurrency: string
  onEdit: (record: SubscriptionRecord) => void
}

export function SubscriptionTable({ subscriptions, vps, decisions, referenceNow, baseCurrency, onEdit }: Props) {
  // 列表由后端按续费日升序返回；分组只切段，不改变组内顺序。
  const rows: Row[] = subscriptions.map((record) => ({ record, days: daysUntilDate(record.renew_at, referenceNow), active: record.status === 'active' }))
  const max = Math.max(...subscriptions.map((record) => record.monthly_price_base ?? 0), 0)

  return (
    <div className="sub-table-scroll" role="region" aria-labelledby="subscription-table-title" tabIndex={0}>
      <table className="data-table sub-table">
        <thead className="data-table__head">
          <tr><th>订阅</th><th>续费</th><th>账单</th><th>{baseCurrency} 月成本</th><th>分类与标签</th><th>资产判断</th></tr>
        </thead>
        {GROUPS.map((group) => {
          const members = rows.filter(group.has)
          if (members.length === 0) return null
          return (
            <tbody key={group.key} data-group={group.key}>
              <tr className="sub-table__group"><th colSpan={6} scope="rowgroup">{group.label}<span>{members.length}</span></th></tr>
              {members.map(({ record, days, active }) => {
                const asset = vps.get(record.vps_id)
                const hostName = asset?.display_name ?? record.vps_id
                const title = record.display_name || hostName
                // 与 VPS 列表、续费窗口和后端“30 天续费”同口径：含第 30 天，按 UTC 日历日。
                const urgent = active && days != null && days <= 30
                const tone: Tone = !active || days == null ? 'idle' : days < 0 ? 'critical' : urgent ? 'alert' : 'maintenance'
                const decision: string | null = asset?.renewal_decision ?? decisions.get(record.vps_id) ?? null
                const needsDecision = urgent || decision === 'unreviewed' || decision === 'undecided'
                const currency = record.base_currency ?? baseCurrency
                const rateLabel = exchangeRateStatusLabel(record.exchange_rate_status)
                const labels = record.labels ?? []
                return (
                  <tr className="data-table__row sub-table__row" key={record.subscription_id}>
                    <td>
                      <button type="button" className="sub-table__open" title="编辑订阅" onClick={() => onEdit(record)}>{title}</button>
                      <small>{[record.display_name ? hostName : '', asset?.provider_name].filter(Boolean).join(' · ')}</small>
                    </td>
                    <td>
                      <div className="sub-due" data-tone={tone}>
                        <DueRing days={active ? days : null} />
                        <div>
                          <span><time className="mono" dateTime={record.renew_at ?? undefined} title={record.renew_at ?? undefined}>{shortDate(record.renew_at, referenceNow)}</time>{active && days != null ? <b>{renewalTimingLabel(days)}</b> : null}</span>
                          <small>{active ? renewalModeLabel(record.renewal_mode ?? renewalModeFromLegacy(record)) : `${subscriptionStatusLabel(record.status)} · ${renewalModeLabel(record.renewal_mode ?? renewalModeFromLegacy(record))}`}</small>
                        </div>
                      </div>
                    </td>
                    <td>
                      <Amount value={record.price} currency={record.currency} />
                      <small>{periodLabel(record.billing_period_unit, record.billing_period_length, record.billing_months)}</small>
                    </td>
                    <td>
                      <div className="sub-cost" {...visualAttrs({ '--share': max > 0 ? (record.monthly_price_base ?? 0) / max : 0 } as CSSProperties)}>
                        <Amount value={record.monthly_price_base} currency={currency} />
                        <small>{[rateLabel, record.yearly_price_base != null ? `${record.yearly_price_base.toFixed(2)}/年` : null].filter(Boolean).join(' · ')}</small>
                        <i aria-hidden="true" />
                      </div>
                    </td>
                    <td>
                      <div className="sub-tags" title={labels.join('、') || undefined}>
                        <span>{record.cost_category || '未分类'}</span>
                        {labels.slice(0, 2).map((label) => <i key={label}>{label}</i>)}
                        {labels.length > 2 ? <i>+{labels.length - 2}</i> : null}
                      </div>
                    </td>
                    <td>
                      <Link
                        className="sub-table__decide"
                        data-needed={urgent ? 'urgent' : needsDecision ? 'review' : undefined}
                        to={asset?.lifecycle_status === 'archived' ? `/archive/${encodeURIComponent(record.vps_id)}` : `/vps/${encodeURIComponent(record.vps_id)}#vps-section-ops`}
                      >
                        {needsDecision ? '需要资产判断' : '进入决策'}<Icon name="right" size={12} />
                      </Link>
                    </td>
                  </tr>
                )
              })}
            </tbody>
          )
        })}
      </table>
    </div>
  )
}
