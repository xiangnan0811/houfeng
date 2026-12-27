import { fireEvent, render, screen, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import type { SubscriptionRecord, VPSAssetRecord } from '../../../lib/types'
import { subscription, vps } from '../testFixtures'
import { AssetDecisionScatter } from './AssetDecisionScatter'

const host = vps as VPSAssetRecord
const freeSubscription = { ...subscription, monthly_price_base: 0, yearly_price_base: 0, exchange_rate_status: 'fresh' } as SubscriptionRecord

function renderScatter(overrides: { loading?: boolean; error?: string | null } = {}) {
  const retry = vi.fn()
  render(<AssetDecisionScatter allVPS={[host]} subscriptions={[freeSubscription]} decisionQueue={[]} peakLoadByVPS={new Map([[host.vps_id, 48]])} renewalWindow={30} loading={overrides.loading ?? false} error={overrides.error ?? null} onRetry={retry} onSelectVPS={vi.fn()} />)
  return retry
}

describe('asset decision scatter', () => {
  it('keeps true zero spending on the known-cost axis and identifies bucket averages', () => {
    renderScatter()
    const point = screen.getByRole('button', { name: /Tokyo Review.*CNY 0\.00/ })
    expect(point).toBeInTheDocument()
    fireEvent.focus(point)
    expect(screen.getByText(/分桶均值最高负载 48%/)).toBeInTheDocument()
    expect(within(screen.getByRole('complementary', { name: '处理顺序' })).queryByText('缺有效汇率，月费待核对')).not.toBeInTheDocument()
  })

  it('does not count a cancelled historical subscription as a current renewal or cost', () => {
    const historical = { ...freeSubscription, status: 'cancelled', renew_at: '2020-01-01' } as SubscriptionRecord
    render(<AssetDecisionScatter allVPS={[host]} subscriptions={[historical]} decisionQueue={[]} peakLoadByVPS={new Map()} renewalWindow={30} loading={false} error={null} onRetry={vi.fn()} onSelectVPS={vi.fn()} />)
    expect(screen.getByRole('button', { name: /Tokyo Review.*缺订阅/ })).toBeInTheDocument()
    expect(within(screen.getByRole('complementary', { name: '处理顺序' })).getByText('无日期')).toBeInTheDocument()
    expect(screen.queryByText('已到期')).not.toBeInTheDocument()
  })

  it('chooses the earliest active renewal even when historical and later subscriptions come first', () => {
    const subscriptions = [
      { ...freeSubscription, status: 'expired' as const, monthly_price_base: 30, renew_at: '2020-01-01' },
      { ...freeSubscription, monthly_price_base: 50, renew_at: '2027-09-01' },
      { ...freeSubscription, monthly_price_base: 20, renew_at: '2027-08-01' },
    ]
    render(<AssetDecisionScatter allVPS={[host]} subscriptions={subscriptions} decisionQueue={[]} peakLoadByVPS={new Map()} renewalWindow={30} loading={false} error={null} onRetry={vi.fn()} onSelectVPS={vi.fn()} />)
    expect(screen.getByRole('button', { name: /Tokyo Review.*CNY 20\.00/ })).toBeInTheDocument()
  })

  it('does not present incomplete or failed inputs as a completed decision queue', () => {
    const retry = renderScatter({ error: '订阅读取失败' })
    expect(screen.getByRole('alert')).toHaveTextContent('订阅读取失败')
    expect(screen.queryByRole('button', { name: /Tokyo Review/ })).not.toBeInTheDocument()
    expect(screen.getByText('数据不可用')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '重试' }))
    expect(retry).toHaveBeenCalledOnce()
  })

  it('shows reading status rather than an empty conclusion while a source is pending', () => {
    renderScatter({ loading: true })
    expect(screen.getByRole('status')).toHaveTextContent('正在读取资产与订阅数据')
    expect(screen.queryByText('暂无待处理资产')).not.toBeInTheDocument()
  })
})
