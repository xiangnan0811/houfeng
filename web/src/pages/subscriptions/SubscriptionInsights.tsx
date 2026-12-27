import type { ReactNode } from 'react'

import { Notice, Panel } from '../../ui'
import type { SubscriptionOverview, SubscriptionStatistics } from '../../lib/types'
import { BudgetCostTrendChart } from './BudgetCostTrendChart'
import type { KnownMonthlyAmount } from './exchangeRatePresentation'
import { type DetailsFilter, SpendBreakdown, type SubscriptionBreakdownKind } from './SpendBreakdown'
import { ArchivedCharges, InsightEmpty, RenewalQueue } from './SubscriptionInsightLists'

export type SubscriptionInsightsProps = {
  summary: ReactNode
  /** 仅在最近一次摘要读取成功且不在重新加载时给出。 */
  overview: SubscriptionOverview | null
  overviewLoading: boolean
  overviewError: string | null
  statistics: SubscriptionStatistics | null
  statisticsLoading: boolean
  statisticsError: string | null
  onRetryStatistics: () => void
  knownAmount: KnownMonthlyAmount
  baseCurrency: string
  breakdownKind: SubscriptionBreakdownKind
  onBreakdownKindChange: (kind: SubscriptionBreakdownKind) => void
  onOpenDetails: (filter: DetailsFilter) => void
}

export function SubscriptionInsights({
  summary, overview, overviewLoading, overviewError, statistics, statisticsLoading, statisticsError,
  onRetryStatistics, knownAmount, baseCurrency, breakdownKind, onBreakdownKindChange, onOpenDetails,
}: SubscriptionInsightsProps) {
  const buckets = statistics?.cost_month_buckets ?? []
  const insufficient = buckets.some((bucket) => bucket.data_insufficient)
  const estimated = buckets.some((bucket) => bucket.rate_estimated)
  const currentUnknownCount = overview ? knownAmount.unknownCount : 0
  const currentMonthBucket = overview?.snapshot_generated_at?.slice(0, 7) ?? null
  const drawable = !insufficient && buckets.length >= 2 && buckets.some((bucket) => bucket.monthly_cost > 0 || (bucket.budget_limit ?? 0) > 0)
  const trendNotes = [
    currentUnknownCount > 0 ? `本月另有 ${currentUnknownCount} 项金额待核对，当月柱高仅计已知订阅。` : null,
    estimated ? '部分月份缺少当时的汇率记录，按此后最早的汇率估算。' : null,
  ].filter(Boolean)

  return (
    <section className="sub-insights" aria-label="订阅成本洞察">
      <div className="hf-panel is-flush sub-hero">
        {summary}
        <Panel className="sub-hero__trend" title="月成本与月预算" meta={statisticsLoading ? '加载中' : statisticsError ? '不可用' : `管理中资产 · 最近 ${buckets.length} 个月`}>
          {statisticsError ? (
            <Notice tone="critical" action={<button type="button" className="btn sm secondary" onClick={onRetryStatistics}>重试统计</button>}>{statisticsError}</Notice>
          ) : drawable ? (
            <BudgetCostTrendChart
              buckets={buckets}
              baseCurrency={baseCurrency}
              currentUnknownCount={currentUnknownCount}
              currentAllUnknown={Boolean(overview && knownAmount.allUnknown)}
              currentMonthBucket={currentMonthBucket}
            />
          ) : statisticsLoading ? (
            <InsightEmpty title="正在加载年度统计" busy />
          ) : (
            <InsightEmpty
              title="历史成本数据不足"
              detail={insufficient ? '部分历史月份缺少可用汇率或预算币种不一致，暂不绘制可能误导的趋势。' : '还没有足够的历史月成本与月预算。'}
            />
          )}
          {drawable && !statisticsError && trendNotes.length > 0 ? <p className="sub-note">{trendNotes.join(' ')}</p> : null}
        </Panel>
      </div>
      <RenewalQueue
        overview={overview}
        loading={overviewLoading}
        error={overviewError}
        baseCurrency={baseCurrency}
        onSelectVPS={(vpsID) => onOpenDetails({ vps_id: vpsID })}
      />
      <SpendBreakdown
        kind={breakdownKind}
        onKindChange={onBreakdownKindChange}
        rows={overview?.vps_costs ?? []}
        overviewLoading={overviewLoading}
        overviewError={overviewError}
        statistics={statistics}
        statisticsLoading={statisticsLoading}
        statisticsError={statisticsError}
        knownAmount={knownAmount}
        baseCurrency={baseCurrency}
        onSelect={onOpenDetails}
      />
      {overview ? <ArchivedCharges overview={overview} baseCurrency={baseCurrency} /> : null}
    </section>
  )
}
