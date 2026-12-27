import { useId, useState } from 'react'
import { Icon, Meter } from '../../../ui'

import { Button, Modal } from '../../../components/atoms'
import type { RecordTrashItem } from '../../../lib/types'
import { RecordDeletionDisclosure, RecordDeletionOnlineOnlyNotice } from './RecordDeletionDisclosure'
import { shortDay } from '../recordSearchPresentation'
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
  const checked = ready.length + blocked.length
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
        <>
          <label className="rt-ack" htmlFor={ackId}>
            <input
              id={ackId}
              type="checkbox"
              checked={acknowledged}
              disabled={review.phase !== 'ready' || ready.length === 0}
              onChange={(event) => setAcknowledged(event.target.checked)}
            />
            我已了解这些记录将从在线系统永久删除
          </label>
          <Button variant="secondary" onClick={onCancel}>取消</Button>
          <Button variant="danger" disabled={!canConfirm} onClick={onConfirm}>
            {review.phase === 'previewing' ? '正在获取预览…' : `确认永久删除 ${ready.length} 条`}
          </Button>
        </>
      )}
    >
      <div className="rt-dialog">
        <RecordDeletionOnlineOnlyNotice />
        <div className="rt-dialog__summary">
          <p role="status">
            {review.phase === 'previewing'
              ? `正在逐条获取删除预览（${checked} / ${review.rows.length}）…`
              : `${ready.length} 条可永久删除${blocked.length > 0 ? `，${blocked.length} 条无法删除，不会提交` : ''}`}
          </p>
          {review.phase === 'previewing' ? <Meter value={checked} max={review.rows.length} /> : null}
        </div>
        <ol className="rt-dialog__list" aria-label="待确认的记录">
          {review.rows.map((row) => {
            const title = row.title || row.record_id
            const head = <><Icon name={row.status === 'preview_failed' ? 'critical' : row.status === 'previewed' ? 'trash' : 'clock'} size={15} /><strong>{title}</strong><em>{reviewRowStatus(row)}</em></>
            return (
              <li key={row.record_id} className={`is-${row.status}`}>
                {row.preview ? (
                  <details open={review.rows.length === 1 || undefined}>
                    <summary aria-label={`查看删除范围 ${title}`}>{head}<Icon name="down" size={13} /></summary>
                    <RecordDeletionDisclosure preview={row.preview} title={title} />
                  </details>
                ) : <div>{head}</div>}
              </li>
            )
          })}
        </ol>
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
        <>
          <Button variant="secondary" onClick={onCancel}>取消</Button>
          <Button variant="primary" onClick={onConfirm}>确认恢复 {items.length} 条</Button>
        </>
      )}
    >
      <div className="rt-dialog">
        <ol className="rt-dialog__list" aria-label="待恢复的记录">
          {items.map((item) => (
            <li key={item.record_id}><div><Icon name="history" size={15} /><strong>{item.title || item.record_id}</strong><em>{shortDay(item.trashed_at)} 移入</em></div></li>
          ))}
        </ol>
        <p className="hf-note">恢复到在用状态，正文、修订、证据与附件不变。期间被改动过的记录会提示，不会覆盖。</p>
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
        <>
          <Button variant="secondary" onClick={onLeave}>仍要离开</Button>
          <Button variant="primary" onClick={onStay}>继续处理</Button>
        </>
      )}
    >
      <p>
        回收站中仍有已到期或超出容量的记录。离开不会删除任何记录：宽限期内它们不会被自动清理，宽限期结束后自动清理会按规则处理。
      </p>
    </Modal>
  )
}
