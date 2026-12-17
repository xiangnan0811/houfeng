import { useId } from 'react'
import { Link } from 'react-router-dom'

import { Badge, Button } from '../../../components/atoms'
import { RecordTrashPolicyFacts } from './RecordTrashPolicyFacts'
import { RECORD_TRASH_STATE_COPY } from './recordTrashPresentation'
import { recordTrashPagePath } from './recordTrashRoutes'
import { useRecordTrashPolicy } from './useRecordTrashPolicy'

/** 回收站筛选上方的策略摘要；调用方只在当前账号可管理时渲染。 */
export function RecordTrashPolicySummary() {
  const headingId = useId()
  const { load, reload } = useRecordTrashPolicy()
  if (load.phase === 'forbidden') return null
  const status = load.phase === 'ready' ? load.status : null
  const copy = status ? RECORD_TRASH_STATE_COPY[status.status] : null

  return (
    <section className="record-trash-summary" aria-labelledby={headingId} aria-busy={load.phase === 'loading'}>
      <div className="record-trash-summary__head">
        <h2 className="record-trash-summary__title" id={headingId}>回收站策略</h2>
        {copy ? <Badge variant="state" tone={copy.tone} withDot>{copy.label}</Badge> : null}
        <span className="record-trash-summary__links">
          <Link className="text-link" to={recordTrashPagePath()}>管理回收站</Link>
          <Link className="text-link" to="/settings?tab=record-trash">调整规则</Link>
        </span>
      </div>
      {load.phase === 'loading' ? <p className="record-trash-summary__desc" role="status">正在读取回收站策略…</p> : null}
      {load.phase === 'error' ? (
        <div className="record-trash-summary__error">
          <p className="record-trash-summary__desc" role="alert">{load.message}</p>
          <Button size="sm" variant="secondary" onClick={reload}>重试</Button>
        </div>
      ) : null}
      {status && copy ? (
        <>
          <p className="record-trash-summary__desc">{copy.description}</p>
          <RecordTrashPolicyFacts status={status} />
        </>
      ) : null}
    </section>
  )
}
