import { render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import type { VPSAssetDetail } from '../../lib/types'
import { VPSRenewalDecisionForm } from './VPSRenewalDecisionForm'

function detailFixture(): VPSAssetDetail {
  return {
    vps_id: 'vps_a',
    display_name: '东京边缘',
    provider_id: null,
    provider_name: 'Example',
    product_name: 'VPS',
    order_ref: '',
    country: 'JP',
    region: 'Tokyo',
    city: 'Tokyo',
    datacenter: 'TK1',
    ipv4: '192.0.2.1',
    ipv6: '',
    ssh_host: '192.0.2.1',
    ssh_port: 22,
    ssh_user: 'root',
    os_name: 'Debian',
    virtualization: 'KVM',
    lifecycle_status: 'active',
    usage_tags: ['生产'],
    validity_mode: 'unknown',
    expires_at: null,
    auto_renew_check: 'unchecked',
    auto_renew_checked_at: null,
    renewal_reason: '',
    renewal_review_at: null,
    renewal_decision: 'keep',
    importance: 'high',
    labels: [],
    note: '',
    active_monitoring_instance_link_count: 0,
    created_at: '2026-08-01T00:00:00Z',
    updated_at: '2026-08-20T00:00:00Z',
    monitoring_instance_links: [],
  }
}

function renderDecision(overrides: {
  draft?: { renewalDecision: VPSAssetDetail['renewal_decision']; reason: string }
  submitting?: boolean
} = {}) {
  return render(
    <VPSRenewalDecisionForm
      formId="vps-decision-form"
      detail={detailFixture()}
      draft={overrides.draft ?? { renewalDecision: 'cancel', reason: '准备取消' }}
      submitting={overrides.submitting ?? false}
      onDraftChange={vi.fn()}
      onFeedbackClear={vi.fn()}
      onSubmit={vi.fn()}
    />
  )
}

describe('VPSRenewalDecisionForm', () => {
  it('prompts for provider verification without a lifecycle precondition', () => {
    renderDecision()
    expect(screen.getByRole('status')).toHaveTextContent('保存后不会替你关闭服务商的自动续费，核对完成前会保留提醒。')
    expect(screen.getAllByRole('radio')).toHaveLength(3)
    expect(screen.getByRole('radio', { name: '决定不续费' })).toBeEnabled()
    expect(screen.queryByText(/已替换要求/)).not.toBeInTheDocument()
  })
  it('disables decision controls while submitting / loading latest', () => {
    renderDecision({ submitting: true })

    for (const radio of screen.getAllByRole('radio')) expect(radio).toBeDisabled()
    expect(screen.getByRole('textbox', { name: '决策理由' })).toBeDisabled()
  })

  it('names the saved decision against a different pending selection only', () => {
    const { rerender } = renderDecision()

    expect(screen.getByText('东京边缘 的续费决策')).toBeInTheDocument()
    expect(screen.getByText('由「继续续费」改为此项')).toBeInTheDocument()

    rerender(
      <VPSRenewalDecisionForm
        formId="vps-decision-form"
        detail={detailFixture()}
        draft={{ renewalDecision: 'keep', reason: '' }}
        submitting={false}
        onDraftChange={vi.fn()}
        onFeedbackClear={vi.fn()}
        onSubmit={vi.fn()}
      />
    )

    expect(screen.getByText('东京边缘 的续费决策')).toBeInTheDocument()
    expect(screen.queryByText(/改为此项/)).not.toBeInTheDocument()
  })
})
