import { useId, useState } from 'react'

import { Button, Modal } from '../../../components/atoms'
import type { RecordTrashItem } from '../../../lib/types'
import { RecordDeletionDisclosure, RecordDeletionOnlineOnlyNotice } from './RecordDeletionDisclosure'
import type { RecordTrashBatchRow, RecordTrashDeleteReview } from './useRecordTrashBatch'

function reviewRowStatus(row: RecordTrashBatchRow): string {
  if (row.status === 'queued') return '等待获取预览'
  if (row.status === 'previewing') return '正在获取预览…'
  if (row.status === 'previewed') return '预览就绪'
  return row.failure?.message ?? '无法删除'
}

/**
 * 批量永久删除的最终确认：逐条展示真实预览，只有预览成功的记录会被提交。
 * 勾选知情并点击确认前不会发出任何删除请求。
 */
export function RecordTrashDeleteReviewDialog({
  review,
  onCancel,
  onConfirm,
}: {
  review: RecordTrashDeleteReview
  onCancel: () => void
  onConfirm: () => void
}) {
  const ackId = useId()
  const [acknowledged, setAcknowledged] = useState(false)
  const ready = review.rows.filter((row) => row.status === 'previewed')
  const blocked = review.rows.filter((row) => row.status === 'preview_failed')
  const canConfirm = review.phase === 'ready' && ready.length > 0 && acknowledged

  return (
    <Modal
      open
      onClose={onCancel}
      title="确认永久删除"
      dialogRole="alertdialog"
      size="lg"
      persistent
      footer={(
        <div className="record-deletion-dialog__actions">
          <Button variant="secondary" onClick={onCancel}>取消</Button>
          <Button variant="danger" disabled={!canConfirm} onClick={onConfirm}>
            {review.phase === 'previewing' ? '正在获取预览…' : `确认永久删除 ${ready.length} 条`}
          </Button>
        </div>
      )}
    >
      <div className="record-deletion-dialog page-stack">
        <RecordDeletionOnlineOnlyNotice />
        <p className="record-trash-review__summary" role="status">
          {review.phase === 'previewing'
            ? `正在逐条获取删除预览（${review.rows.filter((row) => row.status === 'previewed' || row.status === 'preview_failed').length} / ${review.rows.length}）…`
            : `${ready.length} 条可永久删除${blocked.length > 0 ? `，${blocked.length} 条无法删除，不会提交；确认后原因会列入处理进度` : ''}。`}
        </p>
        <ol className="record-trash-review__list" aria-label="待确认的记录">
          {review.rows.map((row) => (
            <li
              key={row.record_id}
              className={['record-trash-review__item', `record-trash-review__item--${row.status}`].join(' ')}
            >
              <div className="record-trash-review__item-head">
                <span className="record-trash-review__title">{row.title || row.record_id}</span>
                <span className="record-trash-review__state">{reviewRowStatus(row)}</span>
              </div>
              {row.preview ? (
                <details className="record-trash-review__details">
                  <summary>查看删除范围</summary>
                  <RecordDeletionDisclosure preview={row.preview} title={row.title || row.record_id} />
                </details>
              ) : null}
            </li>
          ))}
        </ol>
        <label className="record-deletion-dialog__ack" htmlFor={ackId}>
          <input
            id={ackId}
            type="checkbox"
            checked={acknowledged}
            disabled={review.phase !== 'ready' || ready.length === 0}
            onChange={(event) => setAcknowledged(event.target.checked)}
          />
          我已了解这些记录将从在线系统永久删除
        </label>
      </div>
    </Modal>
  )
}

/** 批量恢复确认：恢复使用每条记录读取到的版本与独立幂等键。 */
export function RecordTrashRestoreDialog({
  items,
  onCancel,
  onConfirm,
}: {
  items: RecordTrashItem[]
  onCancel: () => void
  onConfirm: () => void
}) {
  return (
    <Modal
      open
      onClose={onCancel}
      title="恢复所选记录"
      dialogRole="alertdialog"
      size="md"
      footer={(
        <div className="record-deletion-dialog__actions">
          <Button variant="secondary" onClick={onCancel}>取消</Button>
          <Button variant="primary" onClick={onConfirm}>确认恢复 {items.length} 条</Button>
        </div>
      )}
    >
      <div className="page-stack">
        <p className="record-muted">记录将回到在用状态，正文、修订历史、证据与附件保持不变。若记录已被他人修改，该条会提示状态已变化而不会覆盖。</p>
        <ol className="record-trash-review__list" aria-label="待恢复的记录">
          {items.map((item) => (
            <li key={item.record_id} className="record-trash-review__item">
              <span className="record-trash-review__title">{item.title || item.record_id}</span>
            </li>
          ))}
        </ol>
      </div>
    </Modal>
  )
}

/** 应用内离开提醒：只出现一次；关闭页面或刷新不会触发，也不会因此执行任何操作。 */
export function RecordTrashLeaveDialog({ onStay, onLeave }: { onStay: () => void; onLeave: () => void }) {
  return (
    <Modal
      open
      onClose={onStay}
      title="离开前确认"
      dialogRole="alertdialog"
      size="sm"
      footer={(
        <div className="record-deletion-dialog__actions">
          <Button variant="secondary" onClick={onLeave}>仍要离开</Button>
          <Button variant="primary" onClick={onStay}>继续处理</Button>
        </div>
      )}
    >
      <p className="record-muted">
        回收站中仍有已到期或超出容量的记录。离开不会删除任何记录：宽限期内它们不会被自动清理，宽限期结束后自动清理会按规则处理。
      </p>
    </Modal>
  )
}
