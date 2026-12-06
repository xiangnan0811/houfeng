import { fireEvent, render, screen, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import type { RecordActionPromotionPhase } from '../workspace/useRecordCollaboration'
import { PromoteChecklistActionDialog } from './PromoteChecklistActionDialog'

const SOURCE = '- [x] execute\n- [ ] verify'

type View = { phase: RecordActionPromotionPhase; open?: boolean; source?: string; operationTitle?: string | null; retryBlocked?: boolean }

function setup(initial: View) {
  const handlers = {
    onClose: vi.fn(),
    onConfirm: vi.fn(),
    onRetryConfirmation: vi.fn(),
    onRetryRefresh: vi.fn(),
  }
  let props: View = initial
  const element = () => (
    <PromoteChecklistActionDialog
      open={props.open ?? true}
      source={props.source ?? SOURCE}
      phase={props.phase}
      operationTitle={props.operationTitle ?? null}
      retryBlocked={props.retryBlocked ?? false}
      {...handlers}
    />
  )
  const view = render(element())
  const rerender = (next: Partial<View>) => {
    props = { ...props, ...next }
    view.rerender(element())
  }
  return { ...handlers, rerender }
}

function previewSecondItem() {
  fireEvent.click(screen.getByRole('radio', { name: 'verify' }))
  fireEvent.click(screen.getByRole('button', { name: '预览行动项' }))
}

function dialogButtons() {
  return within(screen.getByRole('alertdialog')).getAllByRole('button').map((button) => button.textContent)
}

describe('PromoteChecklistActionDialog', () => {
  it('requires explicit preview before creating an action and does not rewrite markdown', () => {
    const { onConfirm } = setup({ phase: 'ready' })
    expect(screen.queryByRole('button', { name: '确认创建行动项' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: '预览行动项' }))
    expect(screen.getByText(/不会改写正文/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '确认创建行动项' })).toHaveFocus()
    fireEvent.click(screen.getByRole('button', { name: '确认创建行动项' }))
    expect(onConfirm).toHaveBeenCalledWith({ title: 'execute', details: 'execute' })
  })

  it('explains the collaboration read from the start, then confirms the same selection once ready', () => {
    const { onConfirm, rerender } = setup({ phase: 'waiting' })
    expect(screen.getByRole('status')).toHaveTextContent('正在读取协作数据')
    previewSecondItem()
    const confirm = screen.getByRole('button', { name: '确认创建行动项' })
    expect(confirm).toBeDisabled()
    expect(screen.getByRole('status')).toHaveFocus()
    fireEvent.click(confirm)
    expect(onConfirm).not.toHaveBeenCalled()

    rerender({ phase: 'ready' })
    expect(screen.getByRole('radio', { name: 'verify' })).toBeChecked()
    expect(screen.getByText(/将创建标题为“verify”/)).toBeInTheDocument()
    expect(screen.queryByText('正在读取协作数据')).toBeNull()
    expect(screen.getByRole('button', { name: '确认创建行动项' })).toHaveFocus()
    fireEvent.click(screen.getByRole('button', { name: '确认创建行动项' }))
    expect(onConfirm).toHaveBeenCalledWith({ title: 'verify', details: 'verify' })
  })

  it('keeps focus where the user left it when the initial collaboration read finishes', () => {
    const { rerender } = setup({ phase: 'waiting' })
    const radio = screen.getByRole('radio', { name: 'verify' })
    radio.focus()
    rerender({ phase: 'ready' })
    expect(radio).toHaveFocus()
  })

  it('shows only a neutral notice and dismissal when collaboration is unavailable, discarding the selection', () => {
    const { onClose, rerender } = setup({ phase: 'waiting' })
    previewSecondItem()
    rerender({ phase: 'unavailable' })
    expect(screen.getByRole('status')).toHaveTextContent('当前无法创建行动项')
    expect(screen.getByRole('status')).toHaveFocus()
    expect(screen.queryByRole('radio')).toBeNull()
    expect(screen.queryByText(/标题为/)).toBeNull()
    expect(dialogButtons()).toEqual(['✕', '取消'])
    fireEvent.click(screen.getByRole('button', { name: '取消' }))
    expect(onClose).toHaveBeenCalledTimes(1)

    rerender({ phase: 'ready' })
    expect(screen.getByRole('radio', { name: 'execute' })).toBeChecked()
    expect(screen.queryByRole('button', { name: '确认创建行动项' })).toBeNull()
  })

  it('blocks closing, changes and repeat submits while creating, keeping the confirmed content visible', () => {
    const { onClose, onConfirm, rerender } = setup({ phase: 'ready' })
    previewSecondItem()
    fireEvent.click(screen.getByRole('button', { name: '确认创建行动项' }))
    expect(onConfirm).toHaveBeenCalledTimes(1)
    rerender({ phase: 'submitting', operationTitle: 'verify' })
    const status = screen.getByRole('status')
    expect(status).toHaveTextContent('正在创建行动项')
    expect(status).toHaveFocus()
    expect(screen.getByRole('radio', { name: 'verify' })).toBeChecked()
    expect(screen.getByRole('radio', { name: 'verify' })).toBeDisabled()
    expect(screen.getByRole('button', { name: '关闭' })).toBeDisabled()
    expect(screen.getByRole('button', { name: '取消' })).toBeDisabled()
    expect(screen.getByRole('button', { name: '确认创建行动项' })).toBeDisabled()
    fireEvent.click(screen.getByRole('button', { name: '确认创建行动项' }))
    fireEvent.keyDown(document, { key: 'Escape' })
    expect(onConfirm).toHaveBeenCalledTimes(1)
    expect(onClose).not.toHaveBeenCalled()

    rerender({ phase: 'refreshing' })
    expect(screen.getByRole('status')).toHaveTextContent('行动项已创建，正在刷新列表')
    expect(screen.getByRole('status')).toHaveFocus()
    expect(screen.getByText(/已创建标题为“verify”/)).toBeInTheDocument()
    expect(screen.queryByRole('radio')).toBeNull()
    expect(screen.getByRole('button', { name: '关闭' })).toBeDisabled()
    fireEvent.keyDown(document, { key: 'Escape' })
    expect(onClose).not.toHaveBeenCalled()
  })

  it('keeps the previewed selection after a rejection and requires an explicit reconfirmation', () => {
    const { onConfirm, rerender } = setup({ phase: 'ready' })
    previewSecondItem()
    fireEvent.click(screen.getByRole('button', { name: '确认创建行动项' }))
    rerender({ phase: 'submitting', operationTitle: 'verify' })
    rerender({ phase: 'rejected', operationTitle: null })
    const alert = screen.getByRole('alert')
    expect(alert).toHaveTextContent('未能创建行动项')
    expect(alert).toHaveFocus()
    expect(screen.getByText(/将创建标题为“verify”/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '确认创建行动项' }))
    expect(onConfirm).toHaveBeenCalledTimes(2)
    expect(onConfirm).toHaveBeenLastCalledWith({ title: 'verify', details: 'verify' })
  })

  it('offers only confirmation retry and dismissal for the frozen original title when the result is unconfirmed', () => {
    const { onConfirm, onRetryConfirmation, onClose, rerender } = setup({ phase: 'ready' })
    previewSecondItem()
    fireEvent.click(screen.getByRole('button', { name: '确认创建行动项' }))
    rerender({ phase: 'submitting', operationTitle: 'verify' })
    rerender({ phase: 'unconfirmed' })
    expect(screen.getByRole('alert')).toHaveTextContent('暂无法确认行动项是否已创建')
    expect(screen.getByRole('alert')).toHaveFocus()
    expect(screen.getByText(/待确认标题为“verify”/)).toBeInTheDocument()
    expect(screen.queryByRole('radio')).toBeNull()
    expect(dialogButtons()).toEqual(['✕', '返回编辑', '重试确认'])
    fireEvent.click(screen.getByRole('button', { name: '重试确认' }))
    expect(onRetryConfirmation).toHaveBeenCalledTimes(1)

    rerender({ phase: 'submitting' })
    expect(screen.getByRole('status')).toHaveTextContent('正在创建行动项')
    expect(screen.getByText(/待确认标题为“verify”/)).toBeInTheDocument()
    expect(screen.queryByRole('radio')).toBeNull()
    expect(screen.queryByRole('button', { name: '确认创建行动项' })).toBeNull()

    rerender({ phase: 'unconfirmed' })
    fireEvent.click(screen.getByRole('button', { name: '返回编辑' }))
    expect(onClose).toHaveBeenCalledTimes(1)
    expect(onConfirm).toHaveBeenCalledTimes(1)
  })

  it('reopens a recovery after the markdown changed with the frozen title instead of the current checklist', () => {
    const { rerender } = setup({ phase: 'unconfirmed', operationTitle: 'verify' })
    rerender({ open: false })
    rerender({ open: true, source: '正文已改写，没有勾选条目' })
    expect(screen.getByText(/待确认标题为“verify”/)).toBeInTheDocument()
    expect(screen.queryByRole('radio')).toBeNull()
    expect(screen.queryByText(/没有可提升/)).toBeNull()

    rerender({ open: false })
    rerender({ open: true, phase: 'refresh-failed', source: '- [ ] rewritten' })
    expect(screen.getByText(/已创建标题为“verify”/)).toBeInTheDocument()
    expect(screen.queryByText('rewritten')).toBeNull()
  })

  it('retries only the action list read when the created action could not be refreshed', () => {
    const { onConfirm, onRetryConfirmation, onRetryRefresh } = setup({ phase: 'refresh-failed', operationTitle: 'verify' })
    expect(screen.getByRole('status')).toHaveTextContent('行动项已创建，列表暂未刷新')
    expect(screen.getByText(/已创建标题为“verify”/)).toBeInTheDocument()
    expect(dialogButtons()).toEqual(['✕', '返回编辑', '重试读取行动项'])
    fireEvent.click(screen.getByRole('button', { name: '重试读取行动项' }))
    expect(onRetryRefresh).toHaveBeenCalledTimes(1)
    expect(onRetryConfirmation).not.toHaveBeenCalled()
    expect(onConfirm).not.toHaveBeenCalled()
  })

  it('holds retries while another collaboration write is busy', () => {
    const { onRetryConfirmation, onRetryRefresh, rerender } = setup({
      phase: 'unconfirmed',
      operationTitle: 'verify',
      retryBlocked: true,
    })
    const retry = screen.getByRole('button', { name: '重试确认' })
    expect(retry).toBeDisabled()
    expect(retry).toHaveAccessibleDescription('其他协作操作进行中，完成后可重试')
    fireEvent.click(retry)
    expect(onRetryConfirmation).not.toHaveBeenCalled()

    rerender({ phase: 'refresh-failed' })
    fireEvent.click(screen.getByRole('button', { name: '重试读取行动项' }))
    expect(onRetryRefresh).not.toHaveBeenCalled()

    rerender({ retryBlocked: false })
    expect(screen.queryByText('其他协作操作进行中，完成后可重试')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: '重试读取行动项' }))
    expect(onRetryRefresh).toHaveBeenCalledTimes(1)
  })

  it('starts from a fresh selection when reopened after cancelling', () => {
    const { rerender } = setup({ phase: 'ready' })
    previewSecondItem()
    rerender({ open: false })
    rerender({ open: true })
    expect(screen.getByRole('radio', { name: 'execute' })).toBeChecked()
    expect(screen.queryByRole('button', { name: '确认创建行动项' })).toBeNull()
  })
})
