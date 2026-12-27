import { useState } from 'react'

import { Panel, Spine, SpineItem } from '../../ui'
import { Button } from '../../components/atoms/Button'
import { PageState } from '../../components/PageState'
import { incidentClassLabel } from '../../lib/observabilityLabels'
import { STATE_CHANGE_EVENT_TYPE_LABELS, type StateChangeEventRecord } from '../../lib/types'
import { clockText, dayText, eventTone, momentText } from './probeSeries'

export function EventBody({ event }: { event: StateChangeEventRecord }) {
  const type = STATE_CHANGE_EVENT_TYPE_LABELS[event.event_type] ?? event.event_type
  return (
    <span className="td-event">
      <span>{event.summary || type}</span>
      <small>{[event.summary && type, incidentClassLabel(event.incident_class), event.severity].filter(Boolean).join('，')}</small>
    </span>
  )
}

type Props = {
  loaded: boolean
  events: StateChangeEventRecord[]
  error: string | null
  onRetry: () => void
  retrying: boolean
  incidentsError: string | null
  incidentsRetrying: boolean
  onRetryIncidents: () => void
  onOpenHistory: () => void
}

export function TargetDetailRecentEvents({ loaded, events, error, onRetry, retrying, incidentsError, incidentsRetrying, onRetryIncidents, onOpenHistory }: Props) {
  const [mountNowMs] = useState(() => Date.now())
  const today = dayText(mountNowMs)
  return (
    <Panel
      title="近期事件"
      flush
      count={events.length || undefined}
      action={<Button variant="ghost" size="sm" onClick={onOpenHistory}>查看历史</Button>}
    >
      {incidentsError ? (
        <p className="td-line-error" role="alert">
          <span>活跃异常暂不可用：{incidentsError}</span>
          <button type="button" className="btn sm ghost" disabled={incidentsRetrying} aria-label="重试加载活跃异常" onClick={onRetryIncidents}>{incidentsRetrying ? '重试中…' : '重试'}</button>
        </p>
      ) : null}
      {!loaded ? <PageState kind="loading" title="正在加载相关事件…" surface="empty" compact />
        : error ? (
          <PageState
            kind="error"
            title="相关事件暂不可用"
            description={error}
            surface="empty"
            compact
            action={<Button variant="secondary" size="sm" disabled={retrying} onClick={onRetry} aria-label="重试加载相关事件">{retrying ? '重试中…' : '重试'}</Button>}
          />
        ) : events.length > 0 ? (
          <Spine className="td-spine">
            {events.slice(0, 6).map((event, index) => {
              const at = Date.parse(event.created_at)
              return (
                <SpineItem key={event.event_id ?? index} tone={eventTone(event)} solid={index === 0} time={<span title={momentText(at)}>{dayText(at) === today ? clockText(at) : dayText(at)}</span>}>
                  <EventBody event={event} />
                </SpineItem>
              )
            })}
          </Spine>
        ) : <p className="td-quiet">未发现新的状态变更事件</p>}
    </Panel>
  )
}
