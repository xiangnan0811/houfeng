import { visualAttrs } from '../../ui/visualAttrs'
import { type CSSProperties, type KeyboardEvent, useState } from 'react'

import type { SubscriptionSeriesPoint } from '../../lib/types'
import { findNiceStep, formatMonthLabel, formatTickValue, getReadoutFacts } from './budgetCostTrend'

export type BudgetCostTrendChartProps = {
  buckets: SubscriptionSeriesPoint[]
  baseCurrency: string
  /** 当前月存在缺账单或缺汇率时的待核对项数，防止把当月已知支出当成完整结果。 */
  currentUnknownCount?: number
  /** 当前月没有任何已知金额时为 true，读数显示待核对而非 0.00。 */
  currentAllUnknown?: boolean
  /** 当前月桶（YYYY-MM），来自摘要生成时刻；未提供时回退到最后一个月。 */
  currentMonthBucket?: string | null
}

const known = (value: number | null | undefined): value is number => value != null && Number.isFinite(value) && value >= 0
const percent = (value: number) => `${value * 100}%`

/** 每月一根柱，从零开始；阶梯虚线是当月预算，超出的部分单独着色。读数行同时充当图例。 */
export function BudgetCostTrendChart({
  buckets,
  baseCurrency,
  currentUnknownCount = 0,
  currentAllUnknown = false,
  currentMonthBucket = null,
}: BudgetCostTrendChartProps) {
  const last = buckets.length - 1
  const [activeIndex, setActiveIndex] = useState(last)
  const index = Math.min(Math.max(0, activeIndex), last)
  const active = buckets[index]
  if (!active) return null

  const peak = Math.max(...buckets.flatMap((b) => [b.monthly_cost, b.budget_limit]).filter(known), 0)
  const step = peak > 0 ? findNiceStep((peak * 1.08) / 2) : 5
  const max = step * 2
  const facts = getReadoutFacts(active, baseCurrency)
  const incompleteIndex = currentUnknownCount > 0
    ? (currentMonthBucket ? buckets.findIndex((bucket) => bucket.bucket === currentMonthBucket) : last)
    : -1
  const activeIncomplete = index === incompleteIndex
  const activeAllUnknown = activeIncomplete && currentAllUnknown && facts.cost === 0
  const activeProvenOver = activeIncomplete && facts.hasBudget && facts.budget != null && facts.budget > 0 && facts.cost >= facts.budget

  function handleKeyDown(event: KeyboardEvent) {
    const next = { ArrowLeft: index - 1, ArrowRight: index + 1, Home: 0, End: last }[event.key]
    if (next === undefined) return
    event.preventDefault()
    setActiveIndex(Math.min(Math.max(0, next), last))
  }

  return (
    <div className="sub-trend">
      <div className="sub-trend__readout" role="status" aria-live="polite">
        <strong className="mono">{facts.bucket}</strong>
        <span>
          <i className="sub-key sub-key--cost" aria-hidden="true" />
          {activeAllUnknown ? <>月成本 <b>金额待核对</b></> : <>{activeIncomplete ? '已知月成本' : '月成本'} <b className="mono">{facts.costText}</b></>}
        </span>
        <span><i className="sub-key sub-key--budget" aria-hidden="true" />月预算 <b className="mono">{facts.budgetText}</b></span>
        {activeIncomplete ? (
          activeProvenOver ? (
            <span className="sub-trend__delta" data-tone="over">
              {facts.cost > (facts.budget ?? 0) ? '已知超预算' : '已知已达上限'}
              {facts.cost > (facts.budget ?? 0) && facts.deltaText ? (
                <> <b className="mono">{facts.deltaText}{facts.percentText ? ` (${facts.percentText})` : ''}</b></>
              ) : null}
            </span>
          ) : (
            <span className="sub-trend__delta" data-tone="unknown">
              另有 {currentUnknownCount} 项待核对
            </span>
          )
        ) : facts.deltaText ? (
          <span className="sub-trend__delta" data-tone={facts.deltaTone}>
            {facts.statusText} <b className="mono">{facts.deltaText}{facts.percentText ? ` (${facts.percentText})` : ''}</b>
          </span>
        ) : null}
      </div>
      <div
        className="sub-trend__plot"
        role="region"
        tabIndex={0}
        aria-label={`月度成本与预算图表，使用左右箭头键切换月份。当前选中：${facts.bucket}，${activeAllUnknown ? '月成本 金额待核对' : `${activeIncomplete ? '已知月成本' : '月成本'} ${facts.costText}`}`}
        onKeyDown={handleKeyDown}
        onPointerLeave={(event) => { if (event.pointerType === 'mouse') setActiveIndex(last) }}
      >
        <div className="sub-trend__scale" aria-hidden="true">
          {[0, step, max].map((tick) => <span key={tick} {...visualAttrs({ bottom: percent(tick / max) })}>{formatTickValue(tick)}</span>)}
        </div>
        <div className="sub-trend__months">
          {buckets.map((bucket, i) => {
            const cost = known(bucket.monthly_cost) ? bucket.monthly_cost : 0
            const budget = known(bucket.budget_limit) ? bucket.budget_limit : null
            const over = budget != null && cost > budget
            return (
              <button
                type="button"
                key={bucket.bucket}
                aria-label={`选择 ${formatMonthLabel(bucket.bucket)}`}
                className="sub-month"
                data-active={i === index || undefined}
                data-incomplete={i === incompleteIndex || undefined}
                {...visualAttrs({ '--i': i } as CSSProperties)}
                onPointerEnter={() => setActiveIndex(i)}
                onFocus={() => setActiveIndex(i)}
                onClick={() => setActiveIndex(i)}
              >
                <span className="sub-month__plot">
                  {budget != null ? <i className="sub-month__budget" {...visualAttrs({ height: percent(budget / max) })} /> : null}
                  <i className="sub-month__cost" {...visualAttrs({ height: percent(cost / max) })}>
                    {over ? <i {...visualAttrs({ height: percent((cost - budget) / cost) })} /> : null}
                  </i>
                </span>
                <span className="sub-month__label">{formatMonthLabel(bucket.bucket)}</span>
              </button>
            )
          })}
        </div>
      </div>
    </div>
  )
}
