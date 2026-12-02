import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { issueAgentUpgradeSetupCommand, type AgentUpgradeSetupCommand } from '../../lib/agentUpgradeApi'
import { ApiError } from '../../lib/apiRequest'
import { AgentUpgradeSetupDialog } from './AgentUpgradeSetupDialog'

const { copyMock } = vi.hoisted(() => ({ copyMock: vi.fn(async () => true) }))

vi.mock('../../lib/useCopyToClipboard', () => ({
  useCopyToClipboard: () => ({ copy: copyMock, copied: false }),
}))

vi.mock('../../lib/agentUpgradeApi', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../../lib/agentUpgradeApi')>()),
  issueAgentUpgradeSetupCommand: vi.fn(),
}))

const FIRST = 'curl -fsSL https://center.example.invalid/api/agent/install.sh | sudo bash -s -- --enable-online-upgrades-existing --upgrade-setup-stdin <<< grant-one'
const SECOND = 'curl -fsSL https://center.example.invalid/api/agent/install.sh | sudo bash -s -- --enable-online-upgrades-existing --upgrade-setup-stdin <<< grant-two'

function setup(command: string, expiresAt = '2099-01-01T00:10:00Z'): AgentUpgradeSetupCommand {
  return { command, expires_at: expiresAt }
}

function renderDialog(onClose = vi.fn()) {
  const view = render(<AgentUpgradeSetupDialog open instanceId="mi_001" displayName="Tokyo" onClose={onClose} />)
  return { ...view, dialog: screen.getByRole('dialog', { name: '准备在线升级 · Tokyo' }), onClose }
}

afterEach(() => {
  vi.useRealTimers()
  vi.clearAllMocks()
  copyMock.mockReset()
  copyMock.mockResolvedValue(true)
})

describe('AgentUpgradeSetupDialog', () => {
  it('generates, copies and regenerates a setup command without asking for any key', async () => {
    vi.mocked(issueAgentUpgradeSetupCommand).mockResolvedValueOnce(setup(FIRST)).mockResolvedValueOnce(setup(SECOND))
    const { dialog, onClose } = renderDialog()

    expect(within(dialog).queryByRole('textbox')).toBeNull()
    expect(issueAgentUpgradeSetupCommand).not.toHaveBeenCalled()
    fireEvent.click(within(dialog).getByRole('button', { name: '生成准备命令' }))

    expect(await within(dialog).findByText(FIRST)).toBeInTheDocument()
    expect(issueAgentUpgradeSetupCommand).toHaveBeenCalledWith('mi_001')
    expect(copyMock).toHaveBeenCalledWith(FIRST)
    expect(within(dialog).getByText('准备命令已自动复制到剪贴板。')).toBeInTheDocument()
    expect(within(dialog).getByText('过期时间')).toBeInTheDocument()

    fireEvent.click(within(dialog).getByRole('button', { name: '复制准备命令' }))
    expect(copyMock).toHaveBeenLastCalledWith(FIRST)

    fireEvent.click(within(dialog).getByRole('button', { name: '重新生成准备命令' }))
    expect(await within(dialog).findByText(SECOND)).toBeInTheDocument()
    expect(within(dialog).queryByText(FIRST)).toBeNull()

    fireEvent.click(within(dialog).getByRole('button', { name: '完成' }))
    expect(onClose).toHaveBeenCalledTimes(1)
  })

  it('keeps the command only while the dialog is open', async () => {
    vi.mocked(issueAgentUpgradeSetupCommand).mockResolvedValue(setup(FIRST))
    const { dialog, rerender } = renderDialog()
    fireEvent.click(within(dialog).getByRole('button', { name: '生成准备命令' }))
    await within(dialog).findByText(FIRST)

    const hide = within(dialog).getByRole('button', { name: '已保存，隐藏命令' })
    hide.focus()
    fireEvent.click(hide)
    expect(within(dialog).queryByText(FIRST)).toBeNull()
    const reveal = within(dialog).getByRole('button', { name: '重新展开命令' })
    expect(reveal).toHaveFocus()
    fireEvent.click(reveal)
    expect(within(dialog).getByText(FIRST)).toBeInTheDocument()
    expect(within(dialog).getByRole('button', { name: '复制准备命令' })).toHaveFocus()

    rerender(<AgentUpgradeSetupDialog open={false} instanceId="mi_001" displayName="Tokyo" onClose={vi.fn()} />)
    rerender(<AgentUpgradeSetupDialog open instanceId="mi_001" displayName="Tokyo" onClose={vi.fn()} />)
    expect(screen.queryByText(FIRST)).toBeNull()
    expect(screen.getByRole('button', { name: '生成准备命令' })).toBeEnabled()
  })

  it('tells the operator to copy by hand when the automatic copy fails', async () => {
    copyMock.mockResolvedValue(false)
    vi.mocked(issueAgentUpgradeSetupCommand).mockResolvedValue(setup(FIRST))
    const { dialog } = renderDialog()
    fireEvent.click(within(dialog).getByRole('button', { name: '生成准备命令' }))

    expect(await within(dialog).findByText('自动复制失败，请使用手动复制按钮。')).toBeInTheDocument()
    expect(within(dialog).getByText(FIRST)).toBeInTheDocument()
  })

  it('clears the automatic-copy warning once a manual copy succeeds', async () => {
    copyMock.mockResolvedValueOnce(false).mockResolvedValueOnce(true)
    vi.mocked(issueAgentUpgradeSetupCommand).mockResolvedValue(setup(FIRST))
    const { dialog } = renderDialog()
    fireEvent.click(within(dialog).getByRole('button', { name: '生成准备命令' }))
    await within(dialog).findByText('自动复制失败，请使用手动复制按钮。')

    fireEvent.click(within(dialog).getByRole('button', { name: '复制准备命令' }))
    expect(await within(dialog).findByText('准备命令已复制到剪贴板。')).toBeInTheDocument()
    expect(within(dialog).queryByText('自动复制失败，请使用手动复制按钮。')).toBeNull()
  })

  it('falls back to copying the selected command when the clipboard API refuses', async () => {
    copyMock.mockResolvedValue(false)
    const execCommand = vi.fn(() => true)
    Object.defineProperty(document, 'execCommand', { configurable: true, value: execCommand })
    try {
      vi.mocked(issueAgentUpgradeSetupCommand).mockResolvedValue(setup(FIRST))
      const { dialog } = renderDialog()
      fireEvent.click(within(dialog).getByRole('button', { name: '生成准备命令' }))
      await within(dialog).findByText('自动复制失败，请使用手动复制按钮。')

      fireEvent.click(within(dialog).getByRole('button', { name: '复制准备命令' }))
      expect(await within(dialog).findByText('准备命令已复制到剪贴板。')).toBeInTheDocument()
      expect(execCommand).toHaveBeenCalledWith('copy')
      expect(within(dialog).queryByRole('alert')).toBeNull()
    } finally {
      Reflect.deleteProperty(document, 'execCommand')
    }
  })

  it('selects the command for Ctrl+C when every copy path fails', async () => {
    copyMock.mockResolvedValueOnce(true).mockResolvedValueOnce(false)
    vi.mocked(issueAgentUpgradeSetupCommand).mockResolvedValue(setup(FIRST))
    const { dialog } = renderDialog()
    fireEvent.click(within(dialog).getByRole('button', { name: '生成准备命令' }))
    await within(dialog).findByText('准备命令已自动复制到剪贴板。')

    const copyButton = within(dialog).getByRole('button', { name: '复制准备命令' })
    copyButton.focus()
    fireEvent.click(copyButton)
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('复制失败：命令已选中，请按 Ctrl+C')
    expect(within(dialog).queryByText('准备命令已自动复制到剪贴板。')).toBeNull()
    expect(window.getSelection()?.toString()).toBe(FIRST)
    expect(copyButton).toHaveFocus()
  })

  it('removes the command once it expires and offers a fresh one', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] })
    vi.setSystemTime(new Date('2026-08-20T09:00:00Z'))
    vi.mocked(issueAgentUpgradeSetupCommand).mockResolvedValue(setup(FIRST, '2026-08-20T09:10:00Z'))
    const { dialog } = renderDialog()

    fireEvent.click(within(dialog).getByRole('button', { name: '生成准备命令' }))
    await act(async () => {})
    expect(within(dialog).getByText(FIRST)).toBeInTheDocument()
    within(dialog).getByRole('button', { name: '复制准备命令' }).focus()

    act(() => {
      vi.advanceTimersByTime(10 * 60 * 1000)
    })
    expect(within(dialog).queryByText(FIRST)).toBeNull()
    expect(within(dialog).getByRole('alert')).toHaveTextContent('准备命令已于')
    expect(within(dialog).getByRole('alert')).toHaveTextContent('过期，已从页面移除')
    expect(within(dialog).getByRole('button', { name: '重新生成准备命令' })).toBeEnabled()
    expect(within(dialog).getByRole('button', { name: '重新生成准备命令' })).toHaveFocus()
  })

  it('leaves focus where it is when the command expires elsewhere', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] })
    vi.setSystemTime(new Date('2026-08-20T09:00:00Z'))
    vi.mocked(issueAgentUpgradeSetupCommand).mockResolvedValue(setup(FIRST, '2026-08-20T09:10:00Z'))
    const { dialog } = renderDialog()
    fireEvent.click(within(dialog).getByRole('button', { name: '生成准备命令' }))
    await act(async () => {})
    const done = within(dialog).getByRole('button', { name: '完成' })
    done.focus()

    act(() => {
      vi.advanceTimersByTime(10 * 60 * 1000)
    })
    expect(within(dialog).queryByText(FIRST)).toBeNull()
    expect(done).toHaveFocus()
  })

  it('blocks generation truthfully when Center is not served over HTTPS', async () => {
    vi.mocked(issueAgentUpgradeSetupCommand).mockRejectedValue(
      new ApiError(409, 'https required', { code: 'upgrade_setup_https_required' }),
    )
    const { dialog } = renderDialog()
    fireEvent.click(within(dialog).getByRole('button', { name: '生成准备命令' }))

    expect(await within(dialog).findByRole('alert')).toHaveTextContent('Center 公开地址不是 HTTPS')
    expect(within(dialog).getByRole('button', { name: '生成准备命令' })).toBeDisabled()
    expect(copyMock).not.toHaveBeenCalled()
  })

  it('lets the operator retry after Center reports the instance ineligible', async () => {
    vi.mocked(issueAgentUpgradeSetupCommand)
      .mockRejectedValueOnce(new ApiError(409, 'not eligible', { code: 'upgrade_conflict' }))
      .mockResolvedValueOnce(setup(FIRST))
    const { dialog } = renderDialog()
    fireEvent.click(within(dialog).getByRole('button', { name: '生成准备命令' }))

    expect(await within(dialog).findByRole('alert')).toHaveTextContent('Center 判定该实例当前不能准备在线升级')
    fireEvent.click(within(dialog).getByRole('button', { name: '生成准备命令' }))
    expect(await within(dialog).findByText(FIRST)).toBeInTheDocument()
    expect(within(dialog).queryByRole('alert')).toBeNull()
  })

  it('holds the dialog open while generating and ignores a response after close', async () => {
    let resolve!: (value: AgentUpgradeSetupCommand) => void
    vi.mocked(issueAgentUpgradeSetupCommand).mockReturnValue(new Promise((done) => { resolve = done }))
    const { dialog, onClose, rerender } = renderDialog()
    fireEvent.click(within(dialog).getByRole('button', { name: '生成准备命令' }))

    expect(within(dialog).getByRole('button', { name: '正在生成…' })).toBeDisabled()
    fireEvent.click(within(dialog).getByRole('button', { name: '关闭' }))
    expect(onClose).not.toHaveBeenCalled()

    rerender(<AgentUpgradeSetupDialog open={false} instanceId="mi_001" displayName="Tokyo" onClose={onClose} />)
    await act(async () => {
      resolve(setup(FIRST))
    })
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(copyMock).not.toHaveBeenCalled()
  })
})
