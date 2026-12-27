import { visualAttrs } from '../../../ui/visualAttrs'
import { Icon, Meter } from '../../../ui'

import { fullTime, shortDay, spanOf } from '../recordSearchPresentation'
import { RECORD_TRASH_CLEANUP_UNKNOWN, type RecordTrashCleanupEstimate, type RecordTrashUrgency } from './recordTrashPresentation'
import './RecordTrash.css'

/** Time left before automatic cleanup, as a bar that empties. Only a date the server gave is ever drawn. */
export function CleanupCountdown({ estimate, urgency, since, graceUntil, nowMs }: {
  estimate: RecordTrashCleanupEstimate
  urgency: RecordTrashUrgency | null
  since: string
  graceUntil: string | null
  nowMs: number
}) {
  const grace = graceUntil ? <span title={`宽限期至 ${fullTime(graceUntil)}`}>宽限期至 {shortDay(graceUntil)}</span> : null
  if (estimate.kind === 'protected') return <div className="rt-count is-still"><span><Icon name="shield" size={14} />受保护，不自动清理</span>{grace}</div>
  if (estimate.kind === 'inactive') return <div className="rt-count is-still"><span>未运行</span>{grace}</div>
  if (estimate.kind === 'unknown') return <div className="rt-count"><span>{RECORD_TRASH_CLEANUP_UNKNOWN}</span>{grace}<Meter value={null} /></div>
  const end = Date.parse(estimate.at), start = Date.parse(since)
  const tone = urgency === 'imminent' ? 'critical' : urgency === 'soon' ? 'alert' : undefined
  return (
    <div className="rt-count" title={`最早 ${fullTime(estimate.at)} 自动清理`}>
      <strong {...visualAttrs(tone ? { color: `var(--t-${tone})` } : undefined)}>{end <= nowMs ? '等待清理' : `${spanOf(end - nowMs)}后`}</strong>
      {grace ?? <span>{shortDay(estimate.at)}</span>}
      <Meter value={Math.max(0, end - nowMs)} max={Math.max(1, end - start)} tone={tone} />
    </div>
  )
}
