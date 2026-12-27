import type { ReactNode } from 'react'
import { useLocation } from 'react-router-dom'
import { Facts, MoreLink, Notice, Readout, State, type Tone } from '../../ui'

import { Button } from '../../components/atoms'
import { RENEWAL_MODE_OPTIONS, paymentMethodLabel, renewalModeFromLegacy } from '../../lib/assetOptions'
import { formatMoney } from '../../lib/format'
import { VPS_AUTO_RENEW_CHECK_LABELS, type SubscriptionRecord, type VPSAutoRenewCheck, type VPSOverview } from '../../lib/types'
import { overviewSummaryCellLabel } from '../../lib/vpsOverviewPresentation'
import type { ResourceState } from './hooks/useVPSDetailResources'
import { When } from './VPSWhen'
import { subscriptionCadenceLabel, subscriptionDueLabel, subscriptionResourceName } from './vpsDetailResourcePresentation'

const DECISION_TONES: Record<string, Tone> = { keep: 'ok', cancel: 'critical', unreviewed: 'notice' }

type Props = {
  overview: VPSOverview
  subscriptions: ResourceState<SubscriptionRecord>
  subscriptionsHref: string
  onRetry: () => void
  onDecide?: (() => void) | undefined
  onAdd?: (() => void) | undefined
  trailing?: ReactNode
}

/** 账单、期限与续费意向放在同一处，决定时不用来回核对。 */
export function VPSRenewalPanel({ overview, subscriptions, subscriptionsHref, onRetry, onDecide, onAdd, trailing }: Props) {
  const location = useLocation()
  const { identity } = overview
  const [primary, ...extras] = subscriptions.items
  const planned = identity.renewal_decision === 'cancel'
  const mode = primary ? RENEWAL_MODE_OPTIONS.find((option) => option.value === renewalModeFromLegacy(primary))?.label : ''
  const check = VPS_AUTO_RENEW_CHECK_LABELS[identity.auto_renew_check as VPSAutoRenewCheck] ?? '尚未核对'
  const expiry = identity.validity_mode === 'fixed' ? identity.expires_at?.slice(0, 10) : null
  const review = identity.renewal_review_at?.slice(0, 10)

  return (
    <>
      <header className="hf-panel__head">
        <h2 id="vps-section-ops-title">订阅与续费</h2>
        <div className="hf-panel__action"><MoreLink to={subscriptionsHref} state={location.state}><span aria-label="查看订阅列表">订阅</span></MoreLink></div>
      </header>
      {subscriptions.status === 'error' ? (
        <Notice tone="alert" action={<Button size="sm" variant="ghost" aria-label="重试 订阅" onClick={onRetry}>重试</Button>}>
          {subscriptions.error || '订阅暂不可用，请稍后重试。'}
        </Notice>
      ) : null}
      {subscriptions.status === 'loading' ? <p className="as-empty" role="status">正在加载订阅…</p> : null}
      {primary ? (
        <>
          <div className="as-bill">
            <Readout size="s" value={primary.currency.trim() ? formatMoney(primary.price, primary.currency) : '—'} unit={subscriptionCadenceLabel(primary)} />
            <span className="hf-clip" title={primary.subscription_id}>{subscriptionResourceName(primary)}</span>
            <small>{subscriptionDueLabel(primary, { plannedCancellation: planned }) ?? '未登记续费日期'}</small>
            <small>{[mode, paymentMethodLabel(primary.payment_method)].filter(Boolean).join('，')}</small>
          </div>
          {extras.length > 0 ? (
            <ul className="as-bills">
              {extras.map((item) => (
                <li key={item.subscription_id} title={item.subscription_id}>
                  <span className="hf-clip">{subscriptionResourceName(item)}</span>
                  <span className="mono">{item.currency.trim() ? formatMoney(item.price, item.currency) : ''}{subscriptionCadenceLabel(item)}</span>
                  <small>{subscriptionDueLabel(item, { plannedCancellation: planned })}</small>
                </li>
              ))}
            </ul>
          ) : null}
        </>
      ) : subscriptions.status === 'ready' ? (
          <div className="as-none"><span>暂无订阅</span>{onAdd ? <Button size="sm" variant="secondary" aria-label="为此 VPS 新增订阅" onClick={onAdd}>新增订阅</Button> : null}</div>
        ) : null}
      <div className="as-decision">
        <div>
          <small>续费意向</small>
          <State tone={DECISION_TONES[identity.renewal_decision] ?? 'idle'}>{overviewSummaryCellLabel('renewal', overview.summary.renewal.status) || '—'}</State>
        </div>
        {onDecide ? <Button size="sm" variant="secondary" aria-label="设置续费决策" onClick={onDecide}>{identity.renewal_decision === 'unreviewed' ? '去决定' : '修改'}</Button> : null}
        {identity.renewal_reason ? <p>{identity.renewal_reason}</p> : null}
      </div>
      <Facts items={[
        { label: '服务商自动续费', value: <span title={identity.auto_renew_checked_at ? `核对于 ${new Date(identity.auto_renew_checked_at).toLocaleString()}` : undefined}>{check}</span> },
        { label: '资源有效期', value: identity.validity_mode === 'fixed' ? expiry || '到期日未知' : identity.validity_mode === 'unlimited' ? '无固定期限' : '未知' },
        identity.auto_renew_checked_at && { label: '核对时间', value: <When value={identity.auto_renew_checked_at} /> },
        review && { label: '意向复核', value: review },
      ]} />
      {trailing}
    </>
  )
}
