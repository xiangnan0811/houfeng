import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { getAgentUpgradeCenterKey, registerAgentUpgradeHostKey } from '../../lib/agentUpgradeApi'
import { ApiError } from '../../lib/apiRequest'
import { AgentUpgradeHostKeyDialog } from './AgentUpgradeHostKeyDialog'

vi.mock('../../lib/agentUpgradeApi', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../../lib/agentUpgradeApi')>()),
  getAgentUpgradeCenterKey: vi.fn(),
  registerAgentUpgradeHostKey: vi.fn(),
}))

const CENTER_KEY = Buffer.alloc(32, 1).toString('base64url')
const HOST_KEY = Buffer.alloc(32, 2).toString('base64url')

function renderDialog() {
  return render(<AgentUpgradeHostKeyDialog open instanceId="mi_001" displayName="Tokyo" onClose={vi.fn()} />)
}

afterEach(() => {
  vi.clearAllMocks()
})

describe('AgentUpgradeHostKeyDialog', () => {
  it('shows the Center key and pins only a valid host key', async () => {
    vi.mocked(getAgentUpgradeCenterKey).mockResolvedValue({ center_public_key: CENTER_KEY })
    vi.mocked(registerAgentUpgradeHostKey).mockResolvedValue({ center_public_key: CENTER_KEY })
    renderDialog()

    expect(await screen.findByText(CENTER_KEY)).toBeInTheDocument()
    fireEvent.change(screen.getByLabelText('主机升级公钥'), { target: { value: 'not-a-key' } })
    fireEvent.click(screen.getByRole('button', { name: '登记主机公钥' }))
    expect(screen.getByText('公钥格式无效：应为 43 个字符的 base64url（32 字节 Ed25519）')).toBeInTheDocument()
    expect(registerAgentUpgradeHostKey).not.toHaveBeenCalled()

    fireEvent.change(screen.getByLabelText('主机升级公钥'), { target: { value: ` ${HOST_KEY} ` } })
    fireEvent.click(screen.getByRole('button', { name: '登记主机公钥' }))

    expect(await screen.findByText('已登记。Center 收到该主机的签名回报后，才能确认升级资格。')).toBeInTheDocument()
    expect(registerAgentUpgradeHostKey).toHaveBeenCalledWith('mi_001', HOST_KEY)
  })

  it('explains that a different key cannot replace one with open targets', async () => {
    vi.mocked(getAgentUpgradeCenterKey).mockResolvedValue({ center_public_key: CENTER_KEY })
    vi.mocked(registerAgentUpgradeHostKey).mockRejectedValue(new ApiError(409, 'open target', { code: 'upgrade_conflict' }))
    renderDialog()

    await screen.findByText(CENTER_KEY)
    fireEvent.change(screen.getByLabelText('主机升级公钥'), { target: { value: HOST_KEY } })
    fireEvent.click(screen.getByRole('button', { name: '登记主机公钥' }))

    expect(await screen.findByText('该主机已登记不同公钥且仍有未结束的升级目标，暂不能替换。请在目标结束后重试。')).toBeInTheDocument()
    expect(screen.getByRole('dialog', { name: '登记主机升级公钥 · Tokyo' })).toBeInTheDocument()
  })

  it('fails closed when Center has upgrades disabled', async () => {
    vi.mocked(getAgentUpgradeCenterKey).mockRejectedValue(new ApiError(503, 'disabled', { code: 'upgrade_unavailable' }))
    renderDialog()

    expect(await screen.findByText('Center 未启用 Agent 升级，不能登记主机公钥。')).toBeInTheDocument()
    expect(screen.getByLabelText('主机升级公钥')).toBeDisabled()
    expect(screen.getByRole('button', { name: '登记主机公钥' })).toBeDisabled()
  })

  it('blocks key entry and retry when Center denies upgrade permission', async () => {
    vi.mocked(getAgentUpgradeCenterKey).mockRejectedValue(new ApiError(403, 'denied', { code: 'upgrade_forbidden' }))
    renderDialog()

    expect(await screen.findByRole('alert')).toHaveTextContent('当前账号没有 Agent 升级权限。')
    expect(screen.getByLabelText('主机升级公钥')).toBeDisabled()
    expect(screen.getByRole('button', { name: '登记主机公钥' })).toBeDisabled()
    expect(screen.queryByRole('button', { name: '重试' })).toBeNull()
  })

  it('ignores a key read that resolves after the dialog closed', async () => {
    let resolve!: (value: { center_public_key: string }) => void
    vi.mocked(getAgentUpgradeCenterKey).mockReturnValue(new Promise((done) => { resolve = done }))
    const view = renderDialog()
    view.rerender(<AgentUpgradeHostKeyDialog open={false} instanceId="mi_001" displayName="Tokyo" onClose={vi.fn()} />)
    resolve({ center_public_key: CENTER_KEY })

    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(screen.queryByText(CENTER_KEY)).toBeNull()
  })
})
