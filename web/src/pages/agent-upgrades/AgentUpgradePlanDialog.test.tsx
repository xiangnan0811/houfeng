import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import {
  createAgentUpgradeBatch,
  getAgentUpgradeReleases,
  previewAgentUpgrade,
  type AgentUpgradePreview,
} from '../../lib/agentUpgradeApi'
import { ApiError } from '../../lib/apiRequest'
import { AgentUpgradePlanDialog } from './AgentUpgradePlanDialog'

vi.mock('../../lib/agentUpgradeApi', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../../lib/agentUpgradeApi')>()),
  getAgentUpgradeReleases: vi.fn(),
  previewAgentUpgrade: vi.fn(),
  createAgentUpgradeBatch: vi.fn(),
}))

const RELEASE = {
  version: 'v1.30.0',
  revision: 2,
  queue_format: 2,
  compatibility: 1,
  min_updater: 1,
  assets: { amd64: { sha256: 'a', size: 1 } },
}

const SUBJECTS = [
  { instance_id: 'mi_001', name: 'Tokyo' },
  { instance_id: 'mi_002', name: 'Osaka' },
  { instance_id: 'mi_003', name: 'Seoul' },
]

function preview(overrides: Partial<AgentUpgradePreview> = {}): AgentUpgradePreview {
  return {
    digest: 'digest-1',
    version: 'v1.30.0',
    canary_ids: ['mi_001'],
    wave_size: 2,
    targets: SUBJECTS.map((subject, index) => ({
      instance_id: subject.instance_id,
      name: subject.name,
      current_version: 'v1.29.1',
      arch: 'amd64',
      target_digest: 't',
      rollback_version: 'v1.29.1',
      eligible: true,
      reason: '',
      wave: index === 0 ? 1 : 2,
    })),
    ...overrides,
  }
}

function renderDialog(onCreated = vi.fn()) {
  render(<AgentUpgradePlanDialog open subjects={SUBJECTS} onClose={vi.fn()} onCreated={onCreated} />)
  return { onCreated, dialog: () => screen.getByRole('dialog', { name: '在线升级 agent' }) }
}

beforeEach(() => {
  vi.mocked(getAgentUpgradeReleases).mockResolvedValue({ center_public_key: 'center', releases: [RELEASE] })
})

afterEach(() => {
  vi.clearAllMocks()
})

describe('AgentUpgradePlanDialog', () => {
  it('previews the frozen scope with the default canary and creates a batch from the current digest', async () => {
    vi.mocked(previewAgentUpgrade).mockResolvedValue(preview())
    vi.mocked(createAgentUpgradeBatch).mockResolvedValue({ id: 'batch_1' } as never)
    const { onCreated } = renderDialog()

    await screen.findByRole('radio', { name: /v1\.30\.0/ })
    expect(screen.getByRole('button', { name: '创建升级批次' })).toBeDisabled()
    fireEvent.change(screen.getByLabelText('金丝雀后每波台数'), { target: { value: '2' } })
    fireEvent.click(screen.getByRole('button', { name: '生成预览' }))

    await screen.findByText(/摘要 digest-1/)
    expect(previewAgentUpgrade).toHaveBeenCalledWith({
      instance_ids: ['mi_001', 'mi_002', 'mi_003'],
      version: 'v1.30.0',
      canary_ids: ['mi_001'],
      wave_size: 2,
    })
    fireEvent.click(screen.getByRole('button', { name: '创建升级批次' }))

    await waitFor(() => expect(onCreated).toHaveBeenCalledWith({ id: 'batch_1' }))
    expect(createAgentUpgradeBatch).toHaveBeenCalledWith(
      expect.objectContaining({ wave_size: 2 }),
      'digest-1',
      expect.stringMatching(/^[0-9a-f-]{36}$/),
    )
  })

  it('invalidates the preview when the plan changes and never auto-resubmits', async () => {
    vi.mocked(previewAgentUpgrade).mockResolvedValue(preview({ wave_size: 1 }))
    renderDialog()
    await screen.findByRole('radio', { name: /v1\.30\.0/ })
    fireEvent.click(screen.getByRole('button', { name: '生成预览' }))
    await screen.findByText(/摘要 digest-1/)

    fireEvent.click(screen.getByRole('checkbox', { name: '金丝雀 Osaka' }))

    expect(screen.getByText('版本、范围或波次已修改，旧预览不再有效，请重新生成预览。')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '创建升级批次' })).toBeDisabled()
    expect(previewAgentUpgrade).toHaveBeenCalledTimes(1)
  })

  it('refuses ineligible scopes and lets the operator drop them before a fresh preview', async () => {
    const blocked = preview()
    blocked.targets[2] = { ...blocked.targets[2]!, eligible: false, reason: 'host_key_missing' }
    vi.mocked(previewAgentUpgrade).mockResolvedValue(blocked)
    renderDialog()
    await screen.findByRole('radio', { name: /v1\.30\.0/ })
    fireEvent.click(screen.getByRole('button', { name: '生成预览' }))

    expect(await screen.findByText('尚未准备在线升级：在实例详情的管理菜单中选择“准备在线升级…”，在主机上执行一次准备命令')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '创建升级批次' })).toBeDisabled()
    fireEvent.click(screen.getByRole('button', { name: '移出不符合条件的 1 台' }))

    expect(within(screen.getByRole('list', { name: '升级范围' })).queryByText('Seoul')).toBeNull()
    expect(screen.getByRole('button', { name: '创建升级批次' })).toBeDisabled()
  })

  it('previews the last remaining host with a single wave when the original canary is removed', async () => {
    const response = preview()
    vi.mocked(previewAgentUpgrade).mockResolvedValue(preview({
      canary_ids: ['mi_002'], wave_size: 1, targets: [{ ...response.targets[1]!, wave: 1 }],
    }))
    renderDialog()
    await screen.findByRole('radio', { name: /v1\.30\.0/ })
    fireEvent.click(screen.getByRole('button', { name: '从范围移出 Tokyo' }))
    fireEvent.click(screen.getByRole('button', { name: '从范围移出 Seoul' }))
    expect(screen.queryByLabelText('金丝雀后每波台数')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: '生成预览' }))
    await screen.findByText(/摘要 digest-1/)
    expect(screen.getByText(/可升级/)).toBeInTheDocument()
    expect(screen.getAllByText('Osaka').length).toBeGreaterThan(0)
    expect(previewAgentUpgrade).toHaveBeenCalledWith({
      instance_ids: ['mi_002'], version: 'v1.30.0', canary_ids: ['mi_002'], wave_size: 1,
    })
  })

  it('keeps the same idempotency key when a network failure leaves the outcome unknown', async () => {
    vi.mocked(previewAgentUpgrade).mockResolvedValue(preview({ wave_size: 1 }))
    vi.mocked(createAgentUpgradeBatch)
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockResolvedValueOnce({ id: 'batch_1' } as never)
    const { onCreated } = renderDialog()
    await screen.findByRole('radio', { name: /v1\.30\.0/ })
    fireEvent.click(screen.getByRole('button', { name: '生成预览' }))
    await screen.findByText(/摘要 digest-1/)

    fireEvent.click(screen.getByRole('button', { name: '创建升级批次' }))
    fireEvent.click(await screen.findByRole('button', { name: '重试创建' }))

    await waitFor(() => expect(onCreated).toHaveBeenCalled())
    const keys = vi.mocked(createAgentUpgradeBatch).mock.calls.map((call) => call[2])
    expect(keys[0]).toBe(keys[1])
  })

  it('drops a stale preview on conflict and requires a new preview', async () => {
    vi.mocked(previewAgentUpgrade).mockResolvedValue(preview({ wave_size: 1 }))
    vi.mocked(createAgentUpgradeBatch).mockRejectedValue(new ApiError(409, 'preview digest mismatch', { code: 'upgrade_conflict' }))
    renderDialog()
    await screen.findByRole('radio', { name: /v1\.30\.0/ })
    fireEvent.click(screen.getByRole('button', { name: '生成预览' }))
    await screen.findByText(/摘要 digest-1/)
    fireEvent.click(screen.getByRole('button', { name: '创建升级批次' }))

    expect(await screen.findByText('预览已过期或范围已变化，未创建批次。请重新生成预览后再确认。')).toBeInTheDocument()
    expect(screen.queryByText(/摘要 digest-1/)).toBeNull()
    expect(screen.getByRole('button', { name: '创建升级批次' })).toBeDisabled()
    expect(createAgentUpgradeBatch).toHaveBeenCalledTimes(1)
  })

  it('allows selecting and previewing a verified tag when latest release discovery fails', async () => {
    vi.mocked(getAgentUpgradeReleases).mockRejectedValueOnce(new ApiError(502, 'catalog', { code: 'release_lookup_failed' }))
    vi.mocked(previewAgentUpgrade).mockResolvedValue(preview())
    renderDialog()
    await screen.findByRole('alert')
    fireEvent.change(screen.getByLabelText('按版本号查询'), { target: { value: 'v1.30.0' } })
    fireEvent.click(screen.getByRole('button', { name: '查询' }))
    expect(await screen.findByRole('radio', { name: /v1\.30\.0/ })).toBeChecked()
    fireEvent.click(screen.getByRole('button', { name: '生成预览' }))
    expect(await screen.findByText(/摘要 digest-1/)).toBeVisible()
  })

  it('fails closed when Center has upgrades disabled', async () => {
    vi.mocked(getAgentUpgradeReleases).mockRejectedValue(new ApiError(503, 'disabled', { code: 'upgrade_unavailable' }))
    const { dialog } = renderDialog()

    expect(await within(dialog()).findByRole('alert')).toHaveTextContent('Center 未启用 Agent 升级')
    expect(screen.getByRole('button', { name: '生成预览' })).toBeDisabled()
    expect(screen.queryByLabelText('按版本号查询')).toBeNull()
  })
})
