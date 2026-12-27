import { fireEvent, render, screen, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { VPSObservationRows } from './VPSObservationRows'

describe('VPSObservationRows', () => {
  it('shows conclusions without empty description, time or action content', () => {
    render(<VPSObservationRows ariaLabel="运行观测" rows={[
      { key: 'bare', project: 'IP 质量', conclusion: '未检测' },
      { key: 'full', project: '监控', conclusion: '正常', description: '最近一次心跳正常', time: '2026-10-09T08:00:00Z', action: <button type="button">查看实例</button> },
    ]} />)

    const bare = screen.getByRole('listitem', { name: 'IP 质量' })
    expect(within(bare).getByText('未检测')).toBeInTheDocument()
    expect(bare.querySelector('p, time, button')).toBeNull()
    const full = screen.getByRole('listitem', { name: '监控' })
    expect(within(full).getByText('正常')).toBeInTheDocument()
    expect(within(full).getByText('最近一次心跳正常')).toBeInTheDocument()
    expect(full.querySelector('time')).toHaveAttribute('datetime', '2026-10-09T08:00:00Z')
    expect(within(full).getByRole('button', { name: '查看实例' })).toBeInTheDocument()
  })

  it('keeps named observation items inside the labelled list', () => {
    render(<VPSObservationRows ariaLabel="运行观测" rows={[{ key: 'bare', project: 'IP 质量', conclusion: '未检测' }]} />)
    const list = screen.getByRole('list', { name: '运行观测' })
    expect(within(list).getByRole('listitem', { name: 'IP 质量' })).toHaveTextContent('未检测')
  })

  it('shows only available source times', () => {
    render(<VPSObservationRows ariaLabel="运行观测" rows={[
      { key: 'pending', project: '监控', conclusion: '未接入', section: { state: 'ready', observed_at: null, last_success_at: null, reason_code: '' } },
      { key: 'seen', project: 'IP 质量', conclusion: '正常', section: { state: 'ready', observed_at: '2026-10-09T08:00:00Z', last_success_at: null, reason_code: '' } },
    ]} />)
    expect(screen.getByRole('listitem', { name: '监控' }).querySelector('time')).toBeNull()
    expect(screen.getByRole('listitem', { name: 'IP 质量' }).querySelector('time')).toHaveAttribute('datetime', '2026-10-09T08:00:00Z')
  })

  it('does not repeat a description identical to the conclusion', () => {
    render(<VPSObservationRows ariaLabel="运行观测" rows={[{ key: 'dup', project: '综合', conclusion: '正常', description: ' 正常 ' }]} />)
    expect(within(screen.getByRole('listitem', { name: '综合' })).getAllByText('正常')).toHaveLength(1)
  })

  it('keeps diagnostics and retry available for degraded sources', () => {
    const retry = vi.fn()
    render(<VPSObservationRows ariaLabel="运行观测" rows={[{
      key: 'diag', project: '监控', conclusion: '不可用', diagnostics: [{ label: '原因', detail: '读取失败' }],
      section: { state: 'unavailable', observed_at: null, last_success_at: null, reason_code: 'read_failed' }, onRetry: retry,
    }]} />)
    const row = screen.getByRole('listitem', { name: '监控' })
    const details = within(row).getByText('诊断信息').closest('details')
    expect(details).not.toHaveAttribute('open')
    expect(details).toHaveTextContent('读取失败')
    fireEvent.click(within(row).getByRole('button', { name: '重试 概览 监控' }))
    expect(retry).toHaveBeenCalledTimes(1)
  })
})
