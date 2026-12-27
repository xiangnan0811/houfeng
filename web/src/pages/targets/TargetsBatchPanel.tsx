import { useEffect, useRef, type RefObject } from 'react'

import { Icon } from '../../ui'
import { ActionConfirmationModal } from '../../components/ActionConfirmationModal'
import type { TargetRuntimeAction } from './types'

const ACTIONS: ReadonlyArray<{ action: TargetRuntimeAction; label: string }> = [
  { action: 'enter-maintenance', label: '进入维护' },
  { action: 'exit-maintenance', label: '退出维护' },
  { action: 'pause', label: '暂停' },
  { action: 'resume', label: '恢复' },
  { action: 'archive', label: '退役' },
]

type TargetsBatchPanelProps = {
  selectedCount: number
  batchSubmitting: boolean
  pendingBatchAction: string | null
  onBatchAction: (action: TargetRuntimeAction) => void
  onClearSelection: () => void
  selectAllRef: RefObject<HTMLInputElement | null>
  onConfirmBatchPause: () => void
  onConfirmBatchArchive: () => void
  onCancelBatchConfirm: () => void
}

/** Shows up with the first selection and leaves with the last, so an empty selection costs no space. */
export function TargetsBatchPanel({
  selectedCount,
  batchSubmitting,
  pendingBatchAction,
  onBatchAction,
  onClearSelection,
  selectAllRef,
  onConfirmBatchPause,
  onConfirmBatchArchive,
  onCancelBatchConfirm,
}: TargetsBatchPanelProps) {
  const dockRef = useRef<HTMLDivElement>(null)
  const idle = selectedCount > 0 && !batchSubmitting && pendingBatchAction === null
  useEffect(() => {
    if (!idle) return
    function handleKeyDown(event: KeyboardEvent) {
      if (event.key === 'Escape' && !event.defaultPrevented) {
        const wasInDock = dockRef.current?.contains(document.activeElement)
        onClearSelection()
        if (wasInDock) selectAllRef.current?.focus()
      }
    }
    document.addEventListener('keydown', handleKeyDown)
    return () => document.removeEventListener('keydown', handleKeyDown)
  }, [idle, onClearSelection, selectAllRef])

  if (selectedCount === 0) return null
  return (
    <>
      <div ref={dockRef} className="tg-dock" role="group" aria-label="批量操作">
        <span className="tg-dock__count" role="status">
          {batchSubmitting ? `正在处理 ${selectedCount} 个入口…` : <>已选 <b>{selectedCount}</b></>}
        </span>
        <span className="tg-dock__actions">
          {ACTIONS.map(({ action, label }) => (
            <button
              key={action}
              type="button"
              className={`btn sm ${action === 'archive' ? 'danger' : 'ghost'}`}
              disabled={batchSubmitting}
              onClick={() => onBatchAction(action)}
            >
              {label}
            </button>
          ))}
        </span>
        <button type="button" className="tg-dock__clear" disabled={batchSubmitting} onClick={() => { onClearSelection(); selectAllRef.current?.focus() }} aria-label="取消选择"><Icon name="x" size={14} /></button>
      </div>
      {pendingBatchAction === 'pause' ? (
        <ActionConfirmationModal
          open
          title="确认批量暂停目标"
          current={`将对已选的 ${selectedCount} 个目标执行暂停。`}
          result="操作后：已选目标运行状态变为暂停。"
          impact="会停止这些目标下所有探测项的执行，不再产生新的入口探测记录。"
          unchanged="不会删除历史事件、观测记录或探测项配置。"
          confirmLabel="确认批量暂停"
          disabled={batchSubmitting}
          onConfirm={onConfirmBatchPause}
          onCancel={onCancelBatchConfirm}
        />
      ) : null}
      {pendingBatchAction === 'archive' ? (
        <ActionConfirmationModal
          open
          title="确认批量退役目标"
          current={`将对已选的 ${selectedCount} 个目标执行退役。`}
          result="操作后：已选目标退出默认工作集，变为退役对象。"
          impact="退役后不再作为活跃入口探测，需要恢复后才能继续观测。"
          unchanged="不会删除历史观测、事件或探测项配置。"
          confirmLabel="确认批量退役"
          disabled={batchSubmitting}
          onConfirm={onConfirmBatchArchive}
          onCancel={onCancelBatchConfirm}
        />
      ) : null}
    </>
  )
}
