import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import {
  getAgentReleaseSource,
  saveAgentReleaseSource,
  type AgentReleaseSourceState,
} from '../../lib/agentUpgradeApi'
import { ApiError } from '../../lib/apiRequest'
import { AgentReleaseSourceControl } from './AgentReleaseSourceControl'
import { isCommandSuperseded } from './agentUpgradePresentation'

vi.mock('../../lib/agentUpgradeApi', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../../lib/agentUpgradeApi')>()),
  getAgentReleaseSource: vi.fn(),
  saveAgentReleaseSource: vi.fn(),
}))

const CACHE = { available: true, bytes: 3 * 1024 * 1024, limit_bytes: 1024 * 1024 * 1024, hits: 3, misses: 1, last_error: '' }
const PROXY = { mode: 'proxy', proxy: 'https://mirror.example.com/gh' } as const

function sourceState(overrides: Partial<AgentReleaseSourceState> = {}): AgentReleaseSourceState {
  return {
    revision: 4,
    policy: null,
    effective: { mode: 'center' },
    capability: 'supported',
    observed_source: '',
    observed_at: null,
    cache: CACHE,
    history: [],
    ...overrides,
  }
}

async function expand(name = /^下载来源/) {
  fireEvent.click(screen.getByRole('button', { name }))
  return screen.findByRole('group', { name: /下载来源$/ })
}

function fact(label: string) {
  return screen.getByText(label, { selector: 'dt' }).nextElementSibling as HTMLElement
}

afterEach(() => {
  vi.resetAllMocks()
})

describe('isCommandSuperseded', () => {
  it('drops a command only for a newer revision, or on a local save when Center omits revisions', () => {
    expect(isCommandSuperseded(4, 5, 'read')).toBe(true)
    expect(isCommandSuperseded(5, 5, 'read')).toBe(false)
    // A read that started before the command was issued can return an older revision.
    expect(isCommandSuperseded(6, 5, 'read')).toBe(false)
    expect(isCommandSuperseded(null, 9, 'read')).toBe(false)
    expect(isCommandSuperseded(null, 9, 'save')).toBe(true)
  })
})

describe('AgentReleaseSourceControl', () => {
  it('reads nothing while collapsed and shows the host report separately from the saved policy', async () => {
    vi.mocked(getAgentReleaseSource).mockResolvedValue(sourceState({
      policy: { mode: 'center' },
      capability: 'direct_only',
      observed_source: 'direct',
      observed_at: '2026-08-20T09:00:00Z',
    }))
    const onPolicy = vi.fn()
    render(<AgentReleaseSourceControl context="install" instanceId="mi_001" onPolicy={onPolicy} />)
    expect(getAgentReleaseSource).not.toHaveBeenCalled()

    const group = await expand()
    expect(getAgentReleaseSource).toHaveBeenCalledWith('mi_001')
    expect(onPolicy).toHaveBeenCalledWith(expect.objectContaining({ revision: 4 }), 'read')
    expect(within(group).getByRole('radio', { name: /经 Center 缓存/ })).toBeChecked()
    expect(fact('已保存')).toHaveTextContent('节点覆盖 · 经 Center 缓存')
    expect(fact('实际使用')).toHaveTextContent('直连 GitHub')
    expect(fact('实际使用').querySelector('.timestamp')).not.toBeNull()
    expect(screen.getByText(/升级助手为旧版，只能直连 GitHub，在线升级不会应用“经 Center 缓存”/)).toHaveTextContent('准备在线升级…')
    expect(screen.getByText(/保存不等于已应用/)).toBeInTheDocument()

    // Collapsing and re-expanding keeps the read result instead of fetching again.
    fireEvent.click(screen.getByRole('button', { name: /^下载来源/ }))
    await expand()
    expect(getAgentReleaseSource).toHaveBeenCalledTimes(1)
  })

  it('treats revision 0 as the host local selection, never as a direct match, and allows an explicit inheritance reset', async () => {
    vi.mocked(getAgentReleaseSource).mockResolvedValue(sourceState({
      revision: 0,
      effective: { mode: 'direct' },
      observed_source: 'direct',
      observed_at: '2026-08-20T09:00:00Z',
    }))
    vi.mocked(saveAgentReleaseSource).mockResolvedValue(sourceState({ revision: 1, effective: { mode: 'direct' } }))
    render(<AgentReleaseSourceControl context="install" instanceId="mi_001" />)
    const group = await expand()

    for (const radio of within(group).getAllByRole('radio')) expect(radio).not.toBeChecked()
    expect(fact('已保存')).toHaveTextContent('无（Center 未保存任何策略）')
    expect(fact('生效')).toHaveTextContent('主机本地选择（未选择时直连 GitHub）')
    expect(screen.queryByText('主机最近一次下载与生效策略一致。')).toBeNull()
    expect(screen.getByRole('button', { name: /^下载来源/ })).toHaveTextContent('未配置 · 沿用主机本地选择')

    fireEvent.click(within(group).getByRole('radio', { name: /继承全局/ }))
    fireEvent.click(screen.getByRole('button', { name: '保存下载来源' }))
    await waitFor(() => expect(saveAgentReleaseSource).toHaveBeenCalledWith('mi_001', 0, null))
    expect(await screen.findByText(/已保存（修订/)).toHaveTextContent('已保存（修订 1）')
    expect(fact('已保存')).toHaveTextContent('继承全局')
  })

  it('saves an explicit proxy at the observed revision and reports pending and saving to the parent', async () => {
    vi.mocked(getAgentReleaseSource).mockResolvedValue(sourceState())
    const saved = sourceState({ revision: 5, policy: PROXY, effective: PROXY })
    let resolveSave!: (value: AgentReleaseSourceState) => void
    vi.mocked(saveAgentReleaseSource).mockReturnValue(new Promise((done) => { resolveSave = done }))
    const onPendingChange = vi.fn()
    const onPolicy = vi.fn()
    render(<AgentReleaseSourceControl context="setup" instanceId="mi_001" onPendingChange={onPendingChange} onPolicy={onPolicy} />)
    const group = await expand()
    expect(within(group).getByRole('radio', { name: /继承全局/ })).toBeChecked()

    fireEvent.click(within(group).getByRole('radio', { name: /经 HTTPS 代理/ }))
    expect(onPendingChange).toHaveBeenLastCalledWith('dirty')
    const field = within(group).getByLabelText('代理地址')
    // No error before the operator has left the empty field.
    expect(field).not.toHaveAttribute('aria-invalid', 'true')
    const save = screen.getByRole('button', { name: '保存下载来源' })
    expect(save).toBeDisabled()
    fireEvent.change(field, { target: { value: 'http://mirror.example.com/gh' } })
    fireEvent.blur(field)
    expect(field).toHaveAttribute('aria-invalid', 'true')
    expect(screen.getByText(/须为 https:\/\/ 开头/)).toBeInTheDocument()
    fireEvent.change(field, { target: { value: ' https://mirror.example.com/gh ' } })
    expect(save).toBeEnabled()

    fireEvent.click(save)
    expect(onPendingChange).toHaveBeenLastCalledWith('saving')
    resolveSave(saved)
    expect(await screen.findByText(/已保存（修订/)).toHaveTextContent('已保存（修订 5）。保存不等于已应用')
    expect(saveAgentReleaseSource).toHaveBeenCalledWith('mi_001', 4, PROXY)
    expect(onPolicy).toHaveBeenLastCalledWith(saved, 'save')
    expect(onPendingChange).toHaveBeenLastCalledWith('idle')
    expect(screen.getByText(/已保存（修订/)).toHaveFocus()
  })

  it('distinguishes clearing an override from saving explicit direct', async () => {
    vi.mocked(getAgentReleaseSource).mockResolvedValue(sourceState({ policy: PROXY }))
    vi.mocked(saveAgentReleaseSource).mockResolvedValue(sourceState({ revision: 5 }))
    render(<AgentReleaseSourceControl context="install" instanceId="mi_001" />)
    const group = await expand()

    fireEvent.click(within(group).getByRole('radio', { name: /继承全局/ }))
    fireEvent.click(screen.getByRole('button', { name: '保存下载来源' }))
    await waitFor(() => expect(saveAgentReleaseSource).toHaveBeenLastCalledWith('mi_001', 4, null))

    fireEvent.click(await within(group).findByRole('radio', { name: /直连 GitHub/ }))
    fireEvent.click(screen.getByRole('button', { name: '保存下载来源' }))
    await waitFor(() => expect(saveAgentReleaseSource).toHaveBeenLastCalledWith('mi_001', 5, { mode: 'direct' }))
  })

  it('reverts an edit without saving and returns focus to the saved choice', async () => {
    vi.mocked(getAgentReleaseSource).mockResolvedValue(sourceState({ policy: { mode: 'center' } }))
    const onPendingChange = vi.fn()
    render(<AgentReleaseSourceControl context="install" instanceId="mi_001" onPendingChange={onPendingChange} />)
    const group = await expand()
    fireEvent.click(within(group).getByRole('radio', { name: /直连 GitHub/ }))
    fireEvent.click(screen.getByRole('button', { name: '撤销修改' }))

    const center = within(group).getByRole('radio', { name: /经 Center 缓存/ })
    expect(center).toBeChecked()
    expect(center).toHaveFocus()
    expect(onPendingChange).toHaveBeenLastCalledWith('idle')
    expect(saveAgentReleaseSource).not.toHaveBeenCalled()
  })

  it('keeps the draft on a revision conflict and only discards it when the operator reads the latest policy', async () => {
    vi.mocked(getAgentReleaseSource)
      .mockResolvedValueOnce(sourceState())
      .mockResolvedValueOnce(sourceState({ revision: 6, policy: { mode: 'direct' }, effective: { mode: 'direct' } }))
    vi.mocked(saveAgentReleaseSource).mockRejectedValue(new ApiError(409, 'revision changed', { code: 'upgrade_conflict' }))
    render(<AgentReleaseSourceControl context="install" instanceId="mi_001" />)
    const group = await expand()
    fireEvent.click(within(group).getByRole('radio', { name: /经 Center 缓存/ }))
    fireEvent.click(screen.getByRole('button', { name: '保存下载来源' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('下载来源已在别处修改')
    expect(within(group).getByRole('radio', { name: /经 Center 缓存/ })).toBeChecked()
    fireEvent.click(screen.getByRole('button', { name: '读取最新并放弃修改' }))
    await waitFor(() => expect(within(group).getByRole('radio', { name: /直连 GitHub/ })).toBeChecked())
    expect(screen.queryByRole('alert')).toBeNull()
    expect(fact('已保存')).toHaveTextContent('节点覆盖 · 直连 GitHub')
  })

  it('clears a stale confirmation on re-read and a stale failure once the proxy is edited', async () => {
    vi.mocked(getAgentReleaseSource)
      .mockResolvedValueOnce(sourceState())
      .mockResolvedValueOnce(sourceState({ revision: 6, policy: { mode: 'direct' }, effective: { mode: 'direct' } }))
    vi.mocked(saveAgentReleaseSource)
      .mockResolvedValueOnce(sourceState({ revision: 5, policy: { mode: 'center' } }))
      .mockRejectedValueOnce(new ApiError(400, 'invalid request', { code: 'invalid_request' }))
    render(<AgentReleaseSourceControl context="page" />)
    const group = await expand(/^下载来源与 Center 缓存/)

    fireEvent.click(within(group).getByRole('radio', { name: /经 Center 缓存/ }))
    fireEvent.click(screen.getByRole('button', { name: '保存下载来源' }))
    expect(await screen.findByText(/已保存（修订/)).toHaveTextContent('已保存（修订 5）')
    fireEvent.click(screen.getByRole('button', { name: '重新读取' }))
    await waitFor(() => expect(fact('已保存')).toHaveTextContent('修订 6'))
    expect(screen.queryByText(/已保存（修订/)).toBeNull()

    fireEvent.click(within(group).getByRole('radio', { name: /经 HTTPS 代理/ }))
    fireEvent.change(within(group).getByLabelText('代理地址'), { target: { value: 'https://mirror.example.com/github.com' } })
    fireEvent.click(screen.getByRole('button', { name: '保存下载来源' }))
    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('Center 未接受该代理地址')
    expect(alert).not.toHaveTextContent('invalid request')
    fireEvent.change(within(group).getByLabelText('代理地址'), { target: { value: 'https://mirror.example.com/gh' } })
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('explains an HTTP Center refusing the Center cache mode without proxy advice', async () => {
    vi.mocked(getAgentReleaseSource).mockResolvedValue(sourceState({ policy: { mode: 'direct' }, effective: { mode: 'direct' } }))
    vi.mocked(saveAgentReleaseSource).mockRejectedValue(new ApiError(400, 'HTTPS is required', { code: 'upgrade_setup_https_required' }))
    render(<AgentReleaseSourceControl context="page" />)
    const group = await expand(/^下载来源与 Center 缓存/)
    fireEvent.click(within(group).getByRole('radio', { name: /经 Center 缓存/ }))
    fireEvent.click(screen.getByRole('button', { name: '保存下载来源' }))

    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('Center 公开地址不是 HTTPS')
    expect(alert).toHaveTextContent('改用直连或 HTTPS 代理')
    expect(alert).not.toHaveTextContent('HTTPS is required')
    expect(within(group).getByRole('radio', { name: /经 Center 缓存/ })).toBeChecked()
  })

  it('does not treat a proxy report as proof of the saved proxy endpoint', async () => {
    vi.mocked(getAgentReleaseSource).mockResolvedValue(sourceState({ policy: PROXY, effective: PROXY, observed_source: 'proxy', observed_at: '2026-08-20T09:00:00Z' }))
    render(<AgentReleaseSourceControl context="install" instanceId="mi_001" />)
    await expand()
    expect(screen.getByText(/回报不含代理地址，无法确认/)).toBeInTheDocument()
    expect(screen.queryByText('主机最近一次下载与生效策略一致。')).toBeNull()
  })

  it('labels a local observation as the verified rollback image and flags a read older than the shown command', async () => {
    vi.mocked(getAgentReleaseSource).mockResolvedValue(sourceState({ observed_source: 'local', observed_at: '2026-08-20T09:00:00Z' }))
    render(<AgentReleaseSourceControl context="setup" instanceId="mi_001" commandRevision={7} />)
    await expand()
    expect(fact('实际使用')).toHaveTextContent('本地回滚镜像（已验证）')
    expect(screen.getByRole('alert')).toHaveTextContent('当前命令按 Center 修订 7 生成')
  })

  it('shows an unsaved global policy as no policy and the cache as unavailable rather than empty', async () => {
    vi.mocked(getAgentReleaseSource).mockResolvedValue(sourceState({
      revision: 0,
      effective: { mode: 'direct' },
      capability: 'unknown',
      cache: { available: false, bytes: 0, limit_bytes: 2 * 1024 * 1024 * 1024, hits: 0, misses: 2, last_error: 'storage_unavailable' },
    }))
    render(<AgentReleaseSourceControl context="page" />)
    const group = await expand(/^下载来源与 Center 缓存/)

    expect(getAgentReleaseSource).toHaveBeenCalledWith(undefined)
    expect(within(group).queryByRole('radio', { name: /继承全局/ })).toBeNull()
    for (const radio of within(group).getAllByRole('radio')) expect(radio).not.toBeChecked()
    expect(fact('已保存')).toHaveTextContent('无（Center 未保存任何策略）')
    expect(screen.getByText(/与明确选择“直连 GitHub”不同/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '保存下载来源' })).toBeDisabled()

    expect(fact('缓存占用')).toHaveTextContent('缓存存储不可用')
    expect(fact('缓存占用')).not.toHaveTextContent('0 B')
    expect(fact('最近错误')).toHaveTextContent('缓存存储不可用')
    expect(fact('命中 / 未命中')).toHaveTextContent('0 / 2')

    fireEvent.click(within(group).getByRole('radio', { name: /直连 GitHub/ }))
    expect(screen.getByRole('status')).toHaveTextContent(/^修改尚未保存。$/)
  })

  it('lists recent policy changes with actor, time and an inheritance reset', async () => {
    vi.mocked(getAgentReleaseSource).mockResolvedValue(sourceState({
      revision: 3,
      history: [
        { revision: 3, actor: 'alice', at: '2026-08-20T09:00:00Z', policy: null },
        { revision: 2, actor: 'bob', at: '2026-08-19T09:00:00Z', policy: PROXY },
      ],
    }))
    render(<AgentReleaseSourceControl context="install" instanceId="mi_001" />)
    await expand()
    fireEvent.click(screen.getByText(/最近变更/))
    const items = screen.getAllByRole('listitem')
    expect(items[0]).toHaveTextContent('修订 3清除节点覆盖（继承全局）alice')
    expect(items[1]).toHaveTextContent('经代理 https://mirror.example.com/gh')
    expect(items[1]).toHaveTextContent('bob')
  })

  it('locks editing while the parent issues a command', async () => {
    vi.mocked(getAgentReleaseSource).mockResolvedValue(sourceState())
    const { rerender } = render(<AgentReleaseSourceControl context="setup" instanceId="mi_001" />)
    const group = await expand()
    rerender(<AgentReleaseSourceControl context="setup" instanceId="mi_001" disabled />)
    expect(group).toBeDisabled()
  })
})
