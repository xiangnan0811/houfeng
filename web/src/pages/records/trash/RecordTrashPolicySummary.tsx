import { useId, useState } from 'react'
import { Link } from 'react-router-dom'
import { Icon, State, toneOf } from '../../../ui'

import { Button } from '../../../components/atoms'
import { RecordTrashPolicyFacts } from './RecordTrashPolicyFacts'
import { RECORD_TRASH_STATE_COPY } from './recordTrashPresentation'
import { recordTrashPagePath } from './recordTrashRoutes'
import { useRecordTrashPolicy } from './useRecordTrashPolicy'
import './RecordTrash.css'

/** 回收站筛选上方的策略摘要；调用方只在当前账号可管理时渲染。 */
export function RecordTrashPolicySummary() {
  const bodyId = useId()
  const [expanded, setExpanded] = useState(false)
  const { load, reload } = useRecordTrashPolicy()
  if (load.phase === 'forbidden') return null
  const status = load.phase === 'ready' ? load.status : null
  const copy = status ? RECORD_TRASH_STATE_COPY[status.status] : null

  return (
    <section className="hf-panel rt-summary" aria-label="回收站策略" aria-busy={load.phase === 'loading'}>
      <div className="rt-summary__head">
        {copy ? <State tone={toneOf(copy.tone)} mark="icon">{copy.label}</State> : null}
        {load.phase === 'loading' ? <span className="hf-dim" role="status">正在读取回收站策略…</span> : null}
        {load.phase === 'error' ? <span role="alert">{load.message}</span> : null}
        {status ? (
          <button
            type="button"
            className="rt-summary__toggle"
            aria-expanded={expanded}
            aria-controls={bodyId}
            onClick={() => setExpanded((open) => !open)}
          >
            规则与占用<Icon name="down" size={12} />
          </button>
        ) : null}
        <span className="hf-spring" />
        {load.phase === 'error' ? <Button size="sm" variant="secondary" onClick={reload}>重试</Button> : null}
        <Link className="text-link" to="/settings?tab=record-trash">调整规则</Link>
        <Link className="text-link" to={recordTrashPagePath()}>管理回收站</Link>
      </div>
      {expanded && status && copy ? (
        <div id={bodyId} className="rt-summary__body">
          <p className="hf-note">{copy.description}</p>
          <RecordTrashPolicyFacts status={status} />
        </div>
      ) : null}
    </section>
  )
}
