import { fireEvent, render, screen, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'

import {
  getAgentReleaseSource,
  listAgentUpgradeBatches,
  saveAgentReleaseSource,
  type AgentReleaseSourceState,
  type AgentUpgradeBatch,
} from '../../lib/agentUpgradeApi'
import { ApiError } from '../../lib/apiRequest'
import { AgentUpgradesPage } from './AgentUpgradesPage'

vi.mock('../../lib/agentUpgradeApi', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../../lib/agentUpgradeApi')>()),
  listAgentUpgradeBatches: vi.fn(),
  getAgentReleaseSource: vi.fn(),
  saveAgentReleaseSource: vi.fn(),
}))

const NO_POLICY: AgentReleaseSourceState = {
  revision: 0,
  policy: null,
  effective: { mode: 'direct' },
  capability: 'unknown',
  observed_source: '',
  observed_at: null,
  cache: { available: true, bytes: 512, limit_bytes: 1024, hits: 0, misses: 0, last_error: '' },
  history: [],
}

const ROLLBACK: AgentUpgradeBatch = {
  id: 'batch_rb',
  version: 'v1.29.1',
  state: 'running',
  revision: 1,
  wave: 1,
  wave_size: 1,
  created_at: '2026-08-20T10:00:00Z',
  rollback_source_id: 'batch_1',
  allowed_actions: [],
  action_requires_reason: [],
  action_reasons: {},
  targets: [{
    instance_id: 'mi_001',
    name: 'Tokyo',
    current_version: 'v1.30.0',
    observed_version: 'v1.30.0',
    arch: 'amd64',
    target_digest: 'd',
    rollback_version: '',
    wave: 1,
    state: 'issued',
    reason: '',
    attempt_id: 'a',
    live_sequence: null,
    batch_sequence: null,
    confirmed_at: null,
    attempts: [],
    attempts_truncated: false,
    allowed_actions: [],
    action_requires_reason: [],
    action_reasons: {},
  }],
  audit: [{ at: '2026-08-20T10:00:00Z', actor: 'operator', action: 'rollback_created', instance_id: 'mi_001', reason: 'batch_1' }],
}

function LocationProbe() {
  const location = useLocation()
  return <span data-testid="location">{location.pathname}{location.search}</span>
}

function renderPage(path: string) {
  render(
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route path="/monitoring/upgrades" element={<><AgentUpgradesPage /><LocationProbe /></>} />
      </Routes>
    </MemoryRouter>,
  )
}

afterEach(() => {
  vi.clearAllMocks()
})

describe('AgentUpgradesPage', () => {
  it('reads persisted batches for one instance and can widen back to all history', async () => {
    vi.mocked(listAgentUpgradeBatches).mockResolvedValue([ROLLBACK])
    renderPage('/monitoring/upgrades?instance_id=mi_001')

    expect(await within(screen.getByRole('region', { name: '升级批次列表' })).findByRole('link', { name: /v1\.29\.1/ })).toHaveAttribute('href', '/monitoring/upgrades/batch_rb')
    expect(screen.getByText('回滚')).toBeInTheDocument()
    expect(screen.getByText('Tokyo')).toBeInTheDocument()
    expect(listAgentUpgradeBatches).toHaveBeenLastCalledWith('mi_001')

    fireEvent.click(screen.getByRole('button', { name: '显示全部' }))

    expect(screen.getByTestId('location')).toHaveTextContent(/^\/monitoring\/upgrades$/)
    expect(listAgentUpgradeBatches).toHaveBeenLastCalledWith(undefined)
  })

  it('saves the global source on demand and keeps the draft when the history filter widens', async () => {
    vi.mocked(listAgentUpgradeBatches).mockResolvedValue([ROLLBACK])
    vi.mocked(getAgentReleaseSource).mockResolvedValue(NO_POLICY)
    vi.mocked(saveAgentReleaseSource).mockResolvedValue({ ...NO_POLICY, revision: 1, policy: { mode: 'center' }, effective: { mode: 'center' } })
    renderPage('/monitoring/upgrades?instance_id=mi_001')
    await within(screen.getByRole('region', { name: '升级批次列表' })).findByRole('link', { name: /v1\.29\.1/ })
    expect(getAgentReleaseSource).not.toHaveBeenCalled()

    fireEvent.click(screen.getByRole('button', { name: '下载来源' }))
    const group = await screen.findByRole('group', { name: '全局下载来源' })
    expect(screen.getByText(/512 B \/ 1\.0 KB/)).toBeInTheDocument()
    fireEvent.click(within(group).getByRole('radio', { name: /经 Center 缓存/ }))

    fireEvent.click(screen.getByRole('button', { name: '显示全部' }))
    expect(screen.getByTestId('location')).toHaveTextContent(/^\/monitoring\/upgrades$/)
    expect(within(group).getByRole('radio', { name: /经 Center 缓存/ })).toBeChecked()
    expect(getAgentReleaseSource).toHaveBeenCalledTimes(1)

    fireEvent.click(screen.getByRole('button', { name: '保存下载来源' }))
    expect(await screen.findByText(/已保存（修订/)).toBeInTheDocument()
    expect(saveAgentReleaseSource).toHaveBeenCalledWith(undefined, 0, { mode: 'center' })
  })

  it('fails closed without retry when Center has upgrades disabled', async () => {
    vi.mocked(listAgentUpgradeBatches).mockRejectedValue(new ApiError(503, 'disabled', { code: 'upgrade_unavailable' }))
    renderPage('/monitoring/upgrades')

    expect(await screen.findByText('Agent 升级未启用')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '重试' })).toBeNull()
  })
})
