import { visualAttrs } from '../../ui/visualAttrs'
import { Link } from 'react-router-dom'

import { Icon, Meter, toneStyle, type Tone } from '../../ui'
import type { SubscriptionOverview, SubscriptionSeriesPoint } from '../../lib/types'
import { Amount } from './Amount'
import { knownAmountNote, type KnownMonthlyAmount } from './exchangeRatePresentation'

type Props = {
  /** stack：洞察页首屏的主读数；strip：明细页列表上方的一行。 */
  layout: 'stack' | 'strip'
  overview: SubscriptionOverview | null
  knownAmount: KnownMonthlyAmount
  baseCurrency: string
  /** 本月的成本与预算，仅在年度统计可用时给出。 */
  month: SubscriptionSeriesPoint | null
  onSelectCost: () => void
  onSelectRenewals: () => void
}

function BudgetMeter({ overview, knownAmount, month, baseCurrency }: {
  overview: SubscriptionOverview
  knownAmount: KnownMonthlyAmount
  month: SubscriptionSeriesPoint
  baseCurrency: string
}) {
  const limit = month.budget_limit
  if (limit == null) {
    return (
      <p className="sub-budget">本月未设预算 <Link className="text-link" to="/settings?tab=subscriptions">设置月预算</Link></p>
    )
  }
  const budgetCurrency = month.budget_currency || baseCurrency
  if (budgetCurrency !== baseCurrency) {
    return (
      <div
        className="sub-budget"
        data-tone={'stale'}
        title={`月预算币种（${budgetCurrency}）与基准货币（${baseCurrency}）不一致，暂无法换算使用率`}
      >
        <Meter value={null} tone="stale" />
        <p>
          <span>月预算 <Amount value={limit} currency={budgetCurrency} /></span>
          <strong>币种不一致</strong>
        </p>
      </div>
    )
  }
  if (!(limit > 0)) {
    return (
      <div className="sub-budget" data-tone={'idle'} title="月预算限额未大于 0，状态未知">
        <Meter value={null} tone="idle" />
        <p>
          <span>月预算 <Amount value={limit} currency={budgetCurrency} /></span>
          <strong>限额未生效</strong>
        </p>
      </div>
    )
  }

  const spend = overview.total_monthly_cost
  const incomplete = knownAmount.unknownCount > 0
  const warning = month.budget_warning_pct != null && month.budget_warning_pct > 0 ? month.budget_warning_pct : undefined
  const warningThreshold = warning ?? 80
  const used = (spend / limit) * 100
  // 与后端 EvaluateBudgetStatus 一致：达到限额（>=）即超预算；金额不完整时仅已知超限才保留 critical，未超限只展示已知下限。
  const over = spend >= limit

  if (incomplete && knownAmount.allUnknown) {
    return (
      <div
        className="sub-budget"
        data-incomplete=""
        data-tone={'notice'}
        title={`另有 ${knownAmount.unknownCount} 项金额待核对，暂无法确认预算使用率`}
      >
        <Meter value={null} tone="notice" limit={warning} />
        <p>
          <span>月预算 <Amount value={limit} currency={budgetCurrency} /></span>
          <strong>使用率待核对</strong>
        </p>
      </div>
    )
  }

  if (incomplete) {
    const tone: Tone = over ? 'critical' : 'notice'
    const label = spend > limit
      ? `已知已超 ${(used - 100).toFixed(1)}%`
      : over
        ? '已知已达上限'
        : `已知至少 ${used.toFixed(1)}%`
    const title = over
      ? `另有 ${knownAmount.unknownCount} 项金额待核对，仅已知支出已达到月预算上限`
      : `另有 ${knownAmount.unknownCount} 项金额待核对，仅展示已知支出下限，预算状态待核对`
    return (
      <div
        className="sub-budget"
        data-incomplete=""
        data-over={over || undefined}
        data-tone={tone}
        title={title}
      >
        <Meter value={used} tone={tone} limit={warning} />
        <p>
          <span>月预算 <Amount value={limit} currency={budgetCurrency} /></span>
          <strong>{label}</strong>
        </p>
      </div>
    )
  }

  const tone: Tone = over ? 'critical' : used >= warningThreshold ? 'alert' : 'ok'
  const label = spend > limit
    ? `超出 ${(used - 100).toFixed(1)}%`
    : over
      ? '已达上限'
      : `已用 ${used.toFixed(1)}%`
  return (
    <div className="sub-budget" data-tone={tone} title={`达到 ${warningThreshold}% 时预警`}>
      <Meter value={used} tone={tone} limit={warning} />
      <p>
        <span>月预算 <Amount value={limit} currency={budgetCurrency} /></span>
        <strong>{label}</strong>
      </p>
    </div>
  )
}

function Signal({ value, label, tone }: { value: number | undefined; label: string; tone: Tone }) {
  return <><b {...visualAttrs(value ? toneStyle(tone) : undefined)}>{value ?? '—'}</b><span>{label}<Icon name="right" size={11} /></span></>
}

export function CostSummary({ layout, overview, knownAmount, baseCurrency, month, onSelectCost, onSelectRenewals }: Props) {
  const note = overview ? knownAmountNote(knownAmount) : null
  const rateNote = [
    overview && overview.current_missing_rate_count > 0 ? `缺汇率 ${overview.current_missing_rate_count}` : null,
    overview && overview.current_stale_rate_count > 0 ? `汇率过期 ${overview.current_stale_rate_count}` : null,
  ].filter(Boolean).join(' · ')

  return (
    <div className={`sub-summary sub-summary--${layout}`} role="group" aria-label="订阅摘要">
      <button type="button" className="sub-summary__cost" onClick={onSelectCost}>
        <span className="sub-summary__label">当前预计月成本</span>
        <span className="sub-summary__value">
          {!overview ? '—' : knownAmount.allUnknown ? '金额待核对' : <Amount value={overview.total_monthly_cost} currency={baseCurrency} />}
        </span>
        {overview && !knownAmount.allUnknown ? (
          <small>
            <span>年化 <Amount value={overview.total_yearly_cost} currency={baseCurrency} /></span>
            <span>{overview.active_subscription_count} 项在用</span>
          </small>
        ) : null}
        {note ? <small className="sub-summary__note">{note}</small> : null}
        {rateNote ? <small className="sub-summary__note">{rateNote}</small> : null}
      </button>
      {layout === 'stack' && overview && month ? (
        <BudgetMeter overview={overview} knownAmount={knownAmount} month={month} baseCurrency={baseCurrency} />
      ) : null}
      <div className="sub-summary__signals">
        <button type="button" onClick={onSelectRenewals}><Signal value={overview?.renewal_due_30d_count} label="30 天续费" tone="alert" /></button>
        <Link to="/settings?tab=subscriptions"><Signal value={overview?.budget_risk_count} label="预算风险" tone="critical" /></Link>
        <Link to="/vps?view=missing_subscription"><Signal value={overview?.missing_subscription_vps_count} label="缺订阅" tone="critical" /></Link>
      </div>
    </div>
  )
}
