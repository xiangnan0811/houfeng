import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'

import {
  getAgentUpgradeBatch,
  postAgentUpgradeAction,
  type AgentUpgradeBatch,
  type AgentUpgradeBatchTarget,
} from '../../lib/agentUpgradeApi'
import { ApiError } from '../../lib/apiRequest'
import { AgentUpgradeBatchPage } from './AgentUpgradeBatchPage'

vi.mock('../../lib/agentUpgradeApi', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../../lib/agentUpgradeApi')>()),
  getAgentUpgradeBatch: vi.fn(),
  postAgentUpgradeAction: vi.fn(),
}))

function target(instanceId: string, wave: number, state: string, overrides: Partial<AgentUpgradeBatchTarget> = {}): AgentUpgradeBatchTarget {
  return {
    instance_id: instanceId,
    name: instanceId === 'mi_001' ? 'Tokyo' : instanceId === 'mi_002' ? 'Osaka' : 'Seoul',
    current_version: 'v1.29.1',
    observed_version: '',
    arch: 'amd64',
    target_digest: 'digest',
    rollback_version: 'v1.29.1',
    wave,
    state,
    reason: '',
    attempt_id: '',
    live_sequence: null,
    batch_sequence: null,
    confirmed_at: null,
    attempts: [],
    attempts_truncated: false,
    allowed_actions: [],
    action_requires_reason: [],
    action_reasons: {},
    ...overrides,
  }
}

function batch(overrides: Partial<AgentUpgradeBatch> = {}): AgentUpgradeBatch {
  return {
    id: 'batch_1',
    version: 'v1.30.0',
    state: 'running',
    revision: 5,
    wave: 1,
    wave_size: 1,
    created_at: '2026-08-20T09:00:00Z',
    rollback_source_id: '',
    targets: [
      target('mi_001', 1, 'succeeded', {
        observed_version: 'v1.30.0',
        attempt_id: 'attempt-1',
        live_sequence: 9,
        batch_sequence: 4,
        confirmed_at: '2026-08-20T09:05:00Z',
      }),
      target('mi_002', 2, 'pending'),
    ],
    audit: [
      { at: '2026-08-20T09:00:00Z', actor: 'operator', action: 'create' },
      { at: '2026-08-20T09:03:00Z', actor: 'operator', action: 'pause', reason: '观察金丝雀' },
    ],
    allowed_actions: ['release_wave', 'pause', 'cancel'],
    action_requires_reason: ['cancel'],
    action_reasons: {},
    ...overrides,
  }
}

function renderPage() {
  return render(
    <MemoryRouter initialEntries={['/monitoring/upgrades/batch_1']}>
      <Routes>
        <Route path="/monitoring/upgrades/:batchId" element={<AgentUpgradeBatchPage />} />
      </Routes>
    </MemoryRouter>,
  )
}

function openBatchMenu() {
  fireEvent.click(screen.getByRole('button', { name: '批次操作' }))
  return screen.getByRole('menu', { name: '批次操作' })
}

async function openHostSheet(hostName: string) {
  fireEvent.click(await screen.findByRole('button', { name: new RegExp(hostName) }))
  return screen.findByRole('dialog', { name: hostName })
}

afterEach(() => {
  vi.clearAllMocks()
})

describe('AgentUpgradeBatchPage', () => {
  it('renders per-wave outcomes, host-reported version, current-attempt evidence and audit', async () => {
    vi.mocked(getAgentUpgradeBatch).mockResolvedValue(batch())
    renderPage()

    expect(await screen.findByText('第 1 波 金丝雀')).toBeInTheDocument()
    expect(screen.getByText('第 2 波')).toBeInTheDocument()
    expect(screen.getByText('观察金丝雀')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '放行第 2 波' })).toBeInTheDocument()

    const menu = openBatchMenu()
    expect(within(menu).getByRole('menuitem', { name: '暂停' })).toBeInTheDocument()
    expect(within(menu).getByRole('menuitem', { name: '取消批次' })).toBeInTheDocument()
    expect(within(menu).getByRole('menuitem', { name: '升级记录列表' })).toHaveAttribute('href', '/monitoring/upgrades')
    fireEvent.keyDown(menu, { key: 'Escape' })

    const sheet = await openHostSheet('Tokyo')
    expect(within(sheet).getAllByText(/主机回报 v1\.30\.0/).length).toBeGreaterThan(0)
    expect(within(sheet).getByText('尝试序列').nextElementSibling).toHaveTextContent('9 / 4')
  })

  it('translates host source evidence and a rollback blocked by an old helper', async () => {
    vi.mocked(getAgentUpgradeBatch).mockResolvedValue(batch({
      targets: [target('mi_001', 1, 'succeeded', {
        allowed_actions: [],
        action_reasons: { rollback: 'release_source_unsupported' },
      })],
      audit: [
        { at: '2026-08-20T09:04:00Z', actor: 'host', action: 'source_observed', instance_id: 'mi_001', reason: 'source:local' },
        { at: '2026-08-20T09:02:00Z', actor: 'host', action: 'source_observed', instance_id: 'mi_001', reason: 'source:proxy' },
      ],
    }))
    renderPage()

    const local = await screen.findByText('实际来源：本地已验证的回滚镜像')
    expect(local.closest('li')).toHaveTextContent('主机回报下载来源')
    expect(screen.getByText('实际来源：经代理（回报不含代理地址）')).toBeInTheDocument()
    expect(screen.queryByText('source:local')).toBeNull()

    const sheet = await openHostSheet('Tokyo')
    expect(within(sheet).getByText(/回滚不可用：主机升级助手为旧版，只能直连 GitHub/)).toHaveTextContent('准备在线升级…')
    expect(within(sheet).getByRole('button', { name: '回滚 Tokyo' })).toBeDisabled()
  })

  it('keeps the prior accepted sample and sequence under the original attempt', async () => {
    vi.mocked(getAgentUpgradeBatch).mockResolvedValue(batch({ targets: [target('mi_001', 1, 'authorized', {
      attempt_id: 'new-attempt',
      attempts: [{
        id: 'old-attempt', state: 'failed', outcome: 'rolled_back', created_at: '2026-08-20T09:00:00Z',
        completed_at: '2026-08-20T09:05:00Z', live_sequence: 9, batch_sequence: 4,
        sampled_version: 'v1.29.1', reported_version: 'v1.29.1',
      }],
    })] }))
    renderPage()

    const sheet = await openHostSheet('Tokyo')
    expect(within(sheet).getByTitle('new-attempt')).toBeVisible()
    expect(within(sheet).getByText('历史尝试（1）')).toBeInTheDocument()
    expect(within(sheet).getByTitle('old-attempt').closest('li')).toHaveTextContent('采样 v1.29.1')
    expect(within(sheet).getByTitle('old-attempt').closest('li')).toHaveTextContent('序列 9/4')
  })

  it('releases the next wave with the frozen revision and adopts the authoritative response', async () => {
    vi.mocked(getAgentUpgradeBatch).mockResolvedValue(batch())
    vi.mocked(postAgentUpgradeAction).mockResolvedValue(batch({
      revision: 6,
      wave: 2,
      targets: [target('mi_001', 1, 'succeeded'), target('mi_002', 2, 'authorized')],
      allowed_actions: ['pause', 'cancel'],
    }))
    renderPage()

    fireEvent.click(await screen.findByRole('button', { name: '放行第 2 波' }))
    const dialog = screen.getByRole('alertdialog', { name: '放行第 2 波' })
    expect(within(dialog).getByLabelText('原因（可选）')).toBeInTheDocument()
    fireEvent.click(within(dialog).getByRole('button', { name: '确认' }))

    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
    expect(postAgentUpgradeAction).toHaveBeenCalledWith('batch_1', { action: 'release_wave', revision: 5 }, expect.any(String))
    expect(screen.getByText('已授权')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /放行第/ })).toBeNull()
  })

  it('requires the reason Center asks for and stops on a stale revision instead of resubmitting', async () => {
    vi.mocked(getAgentUpgradeBatch)
      .mockResolvedValueOnce(batch())
      .mockResolvedValueOnce(batch({ revision: 7 }))
    vi.mocked(postAgentUpgradeAction).mockRejectedValue(new ApiError(409, 'revision mismatch', { code: 'upgrade_conflict' }))
    renderPage()

    await screen.findByRole('button', { name: '批次操作' })
    fireEvent.click(within(openBatchMenu()).getByRole('menuitem', { name: '取消批次' }))
    const dialog = screen.getByRole('alertdialog', { name: '取消批次' })
    expect(within(dialog).getByRole('button', { name: '确认' })).toBeDisabled()
    fireEvent.change(within(dialog).getByLabelText('原因（必填）'), { target: { value: '发现回归' } })
    fireEvent.click(within(dialog).getByRole('button', { name: '确认' }))

    expect(await within(dialog).findByText('批次已更新（修订 5 → 7），请关闭后按最新状态重新确认。')).toBeInTheDocument()
    expect(within(dialog).getByRole('button', { name: '确认' })).toBeDisabled()
    expect(postAgentUpgradeAction).toHaveBeenCalledTimes(1)
    expect(postAgentUpgradeAction).toHaveBeenCalledWith('batch_1', { action: 'cancel', revision: 5, reason: '发现回归' }, expect.any(String))
  })

  it('withdraws old actions when Center revokes upgrade access during confirmation', async () => {
    vi.mocked(getAgentUpgradeBatch).mockResolvedValue(batch())
    vi.mocked(postAgentUpgradeAction).mockRejectedValue(new ApiError(403, 'denied', { code: 'upgrade_forbidden' }))
    renderPage()

    await screen.findByRole('button', { name: '批次操作' })
    fireEvent.click(within(openBatchMenu()).getByRole('menuitem', { name: '暂停' }))
    const dialog = screen.getByRole('alertdialog', { name: '暂停' })
    fireEvent.click(within(dialog).getByRole('button', { name: '确认' }))

    expect(await within(dialog).findByText('当前账号没有 Agent 升级权限。')).toBeVisible()
    expect(within(dialog).getByRole('button', { name: '确认' })).toBeDisabled()
    expect(screen.queryByRole('button', { name: '放行第 2 波' })).toBeNull()
    expect(postAgentUpgradeAction).toHaveBeenCalledTimes(1)
  })

  it('retries an unknown network outcome with the same idempotency key', async () => {
    vi.mocked(getAgentUpgradeBatch).mockResolvedValue(batch())
    vi.mocked(postAgentUpgradeAction)
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockResolvedValueOnce(batch({ state: 'paused', revision: 6, allowed_actions: ['cancel'] }))
    renderPage()

    await screen.findByRole('button', { name: '批次操作' })
    fireEvent.click(within(openBatchMenu()).getByRole('menuitem', { name: '暂停' }))
    const dialog = screen.getByRole('alertdialog', { name: '暂停' })
    fireEvent.click(within(dialog).getByRole('button', { name: '确认' }))
    fireEvent.click(await within(dialog).findByRole('button', { name: '重试' }))

    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
    const keys = vi.mocked(postAgentUpgradeAction).mock.calls.map((call) => call[2])
    expect(keys).toHaveLength(2)
    expect(keys[0]).toBe(keys[1])
  })

  it('keeps in-flight permits truthful while paused and explains why Center blocks resume', async () => {
    vi.mocked(getAgentUpgradeBatch).mockResolvedValue(batch({
      state: 'paused',
      targets: [
        target('mi_001', 1, 'uncertain', { reason: 'permit_expired', action_reasons: { retry: 'permit_expired' } }),
        target('mi_002', 1, 'issued'),
      ],
      allowed_actions: ['cancel'],
      action_reasons: { resume: 'permit_expired' },
    }))
    renderPage()

    expect(await screen.findByText('仍有 2 个已签发的许可在执行中。')).toBeInTheDocument()
    const menu = openBatchMenu()
    expect(within(menu).getByRole('menuitem', { name: '取消批次' })).toBeInTheDocument()
    const blockedResume = within(menu).getByRole('menuitem', { name: /继续/ })
    expect(blockedResume).toHaveAttribute('aria-disabled', 'true')
    expect(blockedResume).toHaveTextContent('许可已过期，等待主机签名终态回报后对账')
    fireEvent.keyDown(menu, { key: 'Escape' })

    const sheet = await openHostSheet('Tokyo')
    expect(within(sheet).getAllByText('待对账').length).toBeGreaterThan(0)
    expect(within(sheet).getByText('重试不可用：许可已过期，等待主机签名终态回报后对账')).toBeInTheDocument()
    expect(within(sheet).getByRole('button', { name: '重试 Tokyo' })).toBeDisabled()
  })

  it('offers per-host rollback after a cancelled batch when Center allows it and moves to the new rollback batch', async () => {
    const rollback = batch({
      id: 'batch_rb',
      version: 'v1.29.1',
      revision: 1,
      rollback_source_id: 'batch_1',
      targets: [target('mi_001', 1, 'authorized')],
      audit: [{ at: '2026-08-20T10:00:00Z', actor: 'operator', action: 'rollback_created', instance_id: 'mi_001', reason: 'batch_1' }],
      allowed_actions: ['pause', 'cancel'],
    })
    vi.mocked(getAgentUpgradeBatch).mockImplementation(async (id) => (
      id === 'batch_rb' ? rollback : batch({
        state: 'cancelled',
        targets: [target('mi_001', 1, 'succeeded', { allowed_actions: ['rollback'], action_requires_reason: ['rollback'] })],
        allowed_actions: [],
      })
    ))
    vi.mocked(postAgentUpgradeAction).mockResolvedValue(rollback)
    renderPage()

    const sheet = await openHostSheet('Tokyo')
    fireEvent.click(within(sheet).getByRole('button', { name: '回滚 Tokyo' }))
    const dialog = screen.getByRole('alertdialog', { name: '回滚 · Tokyo' })
    expect(within(dialog).getByText('本批次的结果与历史保持不变，只追加一条审计。')).toBeInTheDocument()
    fireEvent.change(within(dialog).getByLabelText('原因（必填）'), { target: { value: '业务回归' } })
    fireEvent.click(within(dialog).getByRole('button', { name: '确认' }))

    expect(await screen.findByRole('heading', { name: '回滚到 v1.29.1' })).toBeInTheDocument()
    expect(postAgentUpgradeAction).toHaveBeenCalledWith(
      'batch_1',
      { action: 'rollback', revision: 5, instance_id: 'mi_001', reason: '业务回归' },
      expect.any(String),
    )
    expect(screen.getByRole('link', { name: 'batch_1' })).toHaveAttribute('href', '/monitoring/upgrades/batch_1')
  })

  it('never offers rollback for a host Center has not authorised', async () => {
    vi.mocked(getAgentUpgradeBatch).mockResolvedValue(batch({
      state: 'succeeded',
      wave: 2,
      targets: [target('mi_001', 1, 'succeeded', { action_reasons: { rollback: 'stale_release_metadata' } })],
      allowed_actions: [],
    }))
    renderPage()

    const sheet = await openHostSheet('Tokyo')
    expect(within(sheet).getByText(/回滚不可用：/)).toBeInTheDocument()
    expect(within(sheet).getByRole('button', { name: '回滚 Tokyo' })).toBeDisabled()
  })

  it('releases past an ordinary-wave exception with the reason Center requires', async () => {
    vi.mocked(getAgentUpgradeBatch).mockResolvedValue(batch({
      state: 'paused',
      wave: 2,
      targets: [
        target('mi_001', 1, 'succeeded'),
        target('mi_002', 2, 'failed', { reason: 'not_started' }),
        target('mi_003', 3, 'pending'),
      ],
      allowed_actions: ['release_wave', 'cancel'],
      action_requires_reason: ['release_wave', 'cancel'],
    }))
    vi.mocked(postAgentUpgradeAction).mockResolvedValue(batch({ revision: 6, wave: 3 }))
    renderPage()

    expect(await screen.findByText('第 2 波已结束，1 台失败，Center 允许附原因放行。')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '例外放行第 3 波' }))
    const dialog = screen.getByRole('alertdialog', { name: '放行第 3 波' })
    expect(within(dialog).getByRole('button', { name: '确认' })).toBeDisabled()
    fireEvent.change(within(dialog).getByLabelText('原因（必填）'), { target: { value: '主机未切换，已核实' } })
    fireEvent.click(within(dialog).getByRole('button', { name: '确认' }))

    await waitFor(() => expect(postAgentUpgradeAction).toHaveBeenCalledWith(
      'batch_1',
      { action: 'release_wave', revision: 5, reason: '主机未切换，已核实' },
      expect.any(String),
    ))
  })

  it('offers no release past a failed canary', async () => {
    vi.mocked(getAgentUpgradeBatch).mockResolvedValue(batch({
      state: 'paused',
      targets: [target('mi_001', 1, 'failed', { reason: 'not_started' }), target('mi_002', 2, 'pending')],
      allowed_actions: ['cancel'],
      action_reasons: { release_wave: 'canary_failed' },
    }))
    renderPage()

    expect(await screen.findByText('金丝雀未通过')).toBeInTheDocument()
    const menu = openBatchMenu()
    const blockedRelease = within(menu).getByRole('menuitem', { name: /放行第 2 波/ })
    expect(blockedRelease).toHaveAttribute('aria-disabled', 'true')
    expect(blockedRelease).toHaveTextContent('试点主机必须全部确认成功')
    expect(screen.queryByRole('button', { name: /放行第/ })).toBeNull()
    expect(screen.queryByText(/Center 允许附原因放行/)).toBeNull()
  })

  it('fails closed when Center does not state which actions are available', async () => {
    vi.mocked(getAgentUpgradeBatch).mockResolvedValue(batch({ allowed_actions: null }))
    renderPage()

    expect(await screen.findByText('Center 未返回此批次的可用操作，暂不提供操作。')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /放行第/ })).toBeNull()
  })

  it('shows a fail-closed state when Center has upgrades disabled', async () => {
    vi.mocked(getAgentUpgradeBatch).mockRejectedValue(new ApiError(503, 'disabled', { code: 'upgrade_unavailable' }))
    renderPage()

    expect(await screen.findByText('Agent 升级未启用')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '重试' })).toBeNull()
  })
})
