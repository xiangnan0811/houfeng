import { fireEvent, render, screen, within } from '@testing-library/react'
import { useState } from 'react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { SubscriptionCostRow, SubscriptionOverview, SubscriptionRenewalQueueItem } from '../../lib/types'
import { SubscriptionInsights } from './SubscriptionInsights'
import { knownMonthlyAmount } from './exchangeRatePresentation'
import type { SubscriptionBreakdownKind } from './SpendBreakdown'

function overviewWith(patch: Partial<SubscriptionOverview>): SubscriptionOverview {
  return {
    snapshot_generated_at: '2026-09-26T00:00:00Z', base_currency: 'CNY', total_monthly_cost: 25, total_yearly_cost: 300,
    active_subscription_count: 1, renewal_due_14d_count: 0, renewal_due_30d_count: 0, budget_risk_count: 0,
    current_missing_rate_count: 0, current_stale_rate_count: 0, current_unknown_amount_count: 0, decision_attention_count: 0, missing_subscription_vps_count: 0,
    upcoming_renewals: [], provider_breakdown: [], currency_breakdown: [], category_breakdown: [], budget_risks: [], vps_costs: [], missing_subscription_assets: [],
    archived_potential_costs: [], archived_potential_monthly_cost: 0, archived_unknown_amount_count: 0,
    archived_missing_subscription_assets: [],
    ...patch,
  }
}

function renderInsights(overview: SubscriptionOverview, onSelectVPS = vi.fn()) {
  const knownAmount = knownMonthlyAmount({ activeSubscriptionCount: overview.active_subscription_count, totalMonthlyCost: overview.total_monthly_cost ?? 0, unknownCount: overview.current_unknown_amount_count ?? 0, rows: overview.vps_costs })
  function Insights() {
    const [kind, setKind] = useState<SubscriptionBreakdownKind>('provider')
    return <SubscriptionInsights summary={null} knownAmount={knownAmount} overview={overview} overviewLoading={false} overviewError={null} statistics={null} statisticsLoading={false} statisticsError={null} onRetryStatistics={vi.fn()} baseCurrency="CNY" breakdownKind={kind} onBreakdownKindChange={setKind} onOpenDetails={(filter) => onSelectVPS(filter.vps_id)} />
  }
  render(<MemoryRouter><Insights /></MemoryRouter>)
  return onSelectVPS
}

function renewal(id: string, renewAt: string, decision: string, patch: Partial<SubscriptionRenewalQueueItem> = {}): SubscriptionRenewalQueueItem {
  return {
    subscription_id: `sub_${id}`, vps_id: `vps_${id}`, vps_display_name: `VPS ${id}`, display_name: `Plan ${id}`,
    provider_name: 'Example Cloud', renew_at: renewAt, monthly_price_base: 42, yearly_price_base: 504,
    base_currency: 'CNY', currency: 'USD', renewal_decision: decision, lifecycle_status: 'active', exchange_rate_status: 'fresh',
    ...patch,
  }
}

describe('archived potential charges', () => {
  it('keeps missing amounts explicit and provides an archived VPS review link', () => {
    renderInsights(overviewWith({
      archived_potential_monthly_cost: null, archived_unknown_amount_count: 1,
      archived_missing_subscription_assets: [{ vps_id: 'vps_old', display_name: '旧服务器', provider_name: 'Example', lifecycle_status: 'archived', renewal_decision: 'cancel' }],
    }))
    const charges = screen.getByRole('region', { name: '已归档资产潜在扣费' })
    expect(within(charges).getByText('1 项金额未知，未按零费用处理。')).toBeInTheDocument()
    expect(charges).toHaveTextContent('缺少账单')
    expect(charges).toHaveTextContent('金额待核对')
    expect(within(charges).getByRole('link', { name: '核对扣费' })).toHaveAttribute('href', '/archive/vps_old')
    expect(charges).toHaveTextContent('不计入当前成本')
    expect(charges).not.toHaveTextContent('¥0.00')
  })
})

describe('renewal queue', () => {
  afterEach(() => {
    vi.useRealTimers()
  })

  it('shows days left, highlights near renewals and labels each renewal decision', () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    // 系统时钟放在与摘要不同的 UTC 日：天数只能来自摘要。
    vi.setSystemTime(new Date('2026-10-20T12:00:00Z'))
    const onSelectVPS = renderInsights(overviewWith({
      snapshot_generated_at: '2026-10-02T02:00:00Z',
      upcoming_renewals: [
        renewal('a', '2026-09-30', 'unreviewed'),
        renewal('b', '2026-10-06', 'keep', { exchange_rate_status: 'stale' }),
        renewal('c', '2026-10-23', 'cancel'),
        renewal('d', '2026-11-09', 'mystery'),
      ],
    }))
    const rows = within(screen.getByRole('region', { name: '续费队列' })).getAllByRole('button')
    expect(rows).toHaveLength(4)
    expect(rows.map((row) => row.getAttribute('data-tone'))).toEqual(['critical', 'alert', 'maintenance', 'maintenance'])
    expect(rows[0]).toHaveTextContent('已逾期 2 天')
    expect(rows[0]).toHaveTextContent('待决定')
    expect(rows[1]).toHaveTextContent('4 天后')
    expect(rows[1]).toHaveTextContent('汇率过期')
    expect(rows[1]).toHaveTextContent('CNY 42.00')
    expect(rows[2]).toHaveTextContent('决定不续费')
    // 未知决策原样显示，不猜测含义。
    expect(rows[3]).toHaveTextContent('mystery')
    expect(rows[3]).toHaveTextContent('VPS d · Example Cloud')
    fireEvent.click(rows[2]!)
    expect(onSelectVPS).toHaveBeenCalledWith('vps_c')
  })

  it('lists overdue renewals ahead of the 90-day window with a separate count', () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2026-10-20T12:00:00Z'))
    renderInsights(overviewWith({
      snapshot_generated_at: '2026-10-09T02:00:00Z',
      overdue_renewals: [renewal('late', '2026-10-01', 'keep')],
      overdue_renewal_count: 13,
      upcoming_renewals: [renewal('soon', '2026-10-20', 'keep')],
    }))
    const rows = within(screen.getByRole('region', { name: '续费队列' })).getAllByRole('button')
    expect(rows).toHaveLength(2)
    expect(rows.map((row) => row.getAttribute('data-tone'))).toEqual(['critical', 'alert'])
    expect(rows[0]).toHaveTextContent('已逾期 8 天')
    expect(screen.getByText('已逾期 13 项 · 90 天内 1 项')).toBeInTheDocument()
  })

  it('measures overdue days from the summary UTC day, not the browser calendar', () => {
    const originalTZ = process.env.TZ
    try {
      // 洛杉矶 2026-10-08 17:30 = UTC 2026-10-09 00:30：后端已把 10-08 列为逾期，本地日历仍是 10-08。
      process.env.TZ = 'America/Los_Angeles'
      vi.useFakeTimers({ toFake: ['Date'] })
      vi.setSystemTime(new Date('2026-10-09T00:30:00Z'))
      // 时区切换必须生效：洛杉矶本地仍是 10-08，否则用例在 UTC 进程上会假通过。
      expect(new Date().getTimezoneOffset()).toBe(420)
      expect(new Date().getDate()).toBe(8)
      renderInsights(overviewWith({
        snapshot_generated_at: '2026-10-09T00:30:00Z',
        overdue_renewals: [renewal('late', '2026-10-08', 'keep')],
        overdue_renewal_count: 1,
        upcoming_renewals: [],
      }))
      const rows = within(screen.getByRole('region', { name: '续费队列' })).getAllByRole('button')
      expect(rows).toHaveLength(1)
      expect(rows[0]).toHaveAttribute('data-tone', 'critical')
      expect(rows[0]).toHaveTextContent('已逾期 1 天')
    } finally {
      if (originalTZ === undefined) delete process.env.TZ
      else process.env.TZ = originalTZ
    }
  })

  it('labels a capped 90-day window as a lower bound next to the overdue count', () => {
    const upcoming = Array.from({ length: 12 }, (_, index) => renewal(`u${index}`, `2026-11-${String(index + 1).padStart(2, '0')}`, 'keep'))
    renderInsights(overviewWith({
      snapshot_generated_at: '2026-10-09T02:00:00Z',
      overdue_renewals: [renewal('late', '2026-09-01', 'keep')],
      overdue_renewal_count: 2,
      upcoming_renewals: upcoming,
    }))
    expect(screen.getByText('已逾期 2 项 · 90 天内至少 12 项')).toBeInTheDocument()
  })

  it('collapses an empty queue into a single compact line', () => {
    renderInsights(overviewWith({}))
    expect(screen.getByRole('region', { name: '续费队列' })).toBeInTheDocument()
    expect(screen.getByText('暂无临近续费')).toBeInTheDocument()
  })
})

function costRow(patch: Partial<SubscriptionCostRow> = {}): SubscriptionCostRow {
  return {
    subscription_id: 'sub_cost',
    vps_id: 'vps_cost',
    vps_display_name: 'Known Box',
    provider_id: 'pv_cost',
    provider_name: 'Example Cloud',
    display_name: 'Known plan',
    cost_category: 'compute',
    labels: [],
    price: 12,
    currency: 'USD',
    monthly_price: 12,
    monthly_price_base: 84,
    yearly_price_base: 1008,
    base_currency: 'CNY',
    exchange_rate_status: 'fresh',
    status: 'active',
    payment_method: 'card',
    country: 'JP',
    region: 'Kanto',
    lifecycle_status: 'active',
    renewal_decision: 'keep',
    budget_status: 'ok',
    ...patch,
  }
}

describe('known amount charts', () => {
  it('keeps a true zero in the ranking instead of treating it as missing', () => {
    renderInsights(overviewWith({
      active_subscription_count: 1,
      total_monthly_cost: 0,
      current_unknown_amount_count: 0,
      vps_costs: [costRow({ display_name: 'Zero plan', price: 0, monthly_price: 0, monthly_price_base: 0, yearly_price_base: 0, exchange_rate_status: 'identity' })],
    }))
    fireEvent.click(screen.getByRole('button', { name: '订阅' }))
    const ranking = screen.getByRole('list', { name: '成本构成明细' })
    expect(within(ranking).getByText('Zero plan')).toBeInTheDocument()
    expect(ranking).toHaveTextContent('CNY 0.00')
    expect(ranking).not.toHaveTextContent('金额待核对')
  })

  it('shows a known subtotal and limits chart share to known money', () => {
    renderInsights(overviewWith({
      active_subscription_count: 2,
      total_monthly_cost: 84,
      current_unknown_amount_count: 1,
      current_missing_rate_count: 1,
      vps_costs: [
        costRow(),
        costRow({ subscription_id: 'sub_missing', vps_id: 'vps_missing', display_name: 'Missing plan', monthly_price_base: null, yearly_price_base: null, exchange_rate_status: 'missing' }),
      ],
    }))
    fireEvent.click(screen.getByRole('button', { name: '订阅' }))
    expect(screen.getByText('已知金额小计（另有 1 项待核对），占比仅指已知金额')).toBeInTheDocument()
    expect(screen.getByRole('img', { name: '月成本构成，总计 CNY 84.00' })).toBeInTheDocument()
    expect(screen.getByRole('list', { name: '成本构成明细' })).not.toHaveTextContent('Missing plan')
  })

  it('does not draw an all-unknown total as zero money', () => {
    renderInsights(overviewWith({
      active_subscription_count: 1,
      total_monthly_cost: 0,
      current_unknown_amount_count: 1,
      current_missing_rate_count: 1,
      vps_costs: [costRow({ monthly_price_base: null, yearly_price_base: null, exchange_rate_status: 'missing' })],
    }))
    fireEvent.click(screen.getByRole('button', { name: '订阅' }))
    const composition = screen.getByRole('region', { name: '成本构成' })
    expect(composition).toHaveTextContent('金额待核对')
    expect(composition).not.toHaveTextContent('0.00')
    expect(screen.queryByRole('img', { name: /月成本构成，总计/ })).not.toBeInTheDocument()
  })

  it('keeps a stale numeric amount in the ranking and on an archived charge', () => {
    renderInsights(overviewWith({
      total_monthly_cost: 84,
      current_stale_rate_count: 1,
      vps_costs: [costRow({ exchange_rate_status: 'stale', display_name: 'Stale plan' })],
      archived_potential_costs: [costRow({
        subscription_id: 'sub_archived',
        vps_id: 'vps_archived',
        vps_display_name: 'Old Box',
        exchange_rate_status: 'stale',
        monthly_price_base: 18,
      })],
      archived_potential_monthly_cost: 18,
      archived_unknown_amount_count: 0,
    }))
    fireEvent.click(screen.getByRole('button', { name: '订阅' }))
    const ranking = screen.getByRole('list', { name: '成本构成明细' })
    expect(ranking).toHaveTextContent('Stale plan')
    expect(ranking).toHaveTextContent('CNY 84.00')
    expect(ranking).toHaveTextContent('汇率过期')
    const charges = screen.getByRole('region', { name: '已归档资产潜在扣费' })
    expect(charges).toHaveTextContent('CNY 18.00')
    expect(charges).toHaveTextContent('汇率过期')
    expect(charges).not.toHaveTextContent('金额待核对')
  })
})

describe('cost trend gap', () => {
  it('describes a missing history in Chinese without the bucket field name', () => {
    renderInsights(overviewWith({}))
    expect(screen.getByText('历史成本数据不足')).toBeInTheDocument()
    expect(screen.getByText('还没有足够的历史月成本与月预算。')).toBeInTheDocument()
    expect(screen.queryByText(/bucket/i)).not.toBeInTheDocument()
  })
})

describe('cost trend estimation note', () => {
  it('draws the trend and states which months use the earliest later exchange rate', () => {
    const bucket = (month: string, cost: number, estimated: boolean) => ({ bucket: month, monthly_cost: cost, renewal_count: 0, data_insufficient: false, rate_estimated: estimated })
    const statistics = {
      window: 'year', base_currency: 'CNY', total_monthly_cost: 80, total_yearly_cost: 960,
      provider_breakdown: [], currency_breakdown: [], category_breakdown: [], payment_breakdown: [], region_breakdown: [],
      cost_month_buckets: [bucket('2026-08', 70, true), bucket('2026-09', 70, true), bucket('2026-10', 80, false)],
      renewal_month_buckets: [], budget_statuses: [],
    }
    render(<MemoryRouter><SubscriptionInsights summary={null} knownAmount={{ allUnknown: false, completeZero: false, unknownCount: 0, total: 25 }} overview={overviewWith({})} overviewLoading={false} overviewError={null} statistics={statistics} statisticsLoading={false} statisticsError={null} onRetryStatistics={vi.fn()} baseCurrency="CNY" breakdownKind="provider" onBreakdownKindChange={vi.fn()} onOpenDetails={vi.fn()} /></MemoryRouter>)
    expect(screen.getByText(/部分月份缺少当时的汇率记录，按此后最早的汇率估算/)).toBeInTheDocument()
    expect(screen.queryByText('历史成本数据不足')).not.toBeInTheDocument()
  })
})

