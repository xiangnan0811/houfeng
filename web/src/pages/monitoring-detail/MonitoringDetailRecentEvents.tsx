import { useState } from 'react'
import { Link, useLocation } from 'react-router-dom'

import { Button } from '../../components/atoms/Button'
import { PageState } from '../../components/PageState'
import { capabilityFlagsForSession } from '../../lib/auth-client'
import { useAuth } from '../../lib/auth-context'
import { incidentClassLabel } from '../../lib/observabilityLabels'
import { STATE_CHANGE_EVENT_TYPE_LABELS, type StateChangeEventRecord } from '../../lib/types'
import { Panel, Spine, SpineItem } from '../../ui'
import { eventTone, withReturnVPSQuery } from './monitoringDetailHelpers'
import { clock, shortStamp, stamp } from './trendModel'

export function EventBody({ event }: { event: StateChangeEventRecord }) {
  const type = STATE_CHANGE_EVENT_TYPE_LABELS[event.event_type] ?? event.event_type
  const meta = [event.summary && type, incidentClassLabel(event.incident_class), event.severity].filter(Boolean).join(' · ')
  return (
    <span className="md-event">
      <span>{event.summary || type}</span>
      {meta ? <small>{meta}</small> : null}
    </span>
  )
}

type Props = {
  subjectBase: string
  returnVPSId: string | null
  events: StateChangeEventRecord[]
  eventsError: string | null
  eventsLoaded: boolean
  eventsRetrying: boolean
  onRetryEvents: () => void
  incidentsError?: string | null
  incidentsRetrying?: boolean
  onRetryIncidents?: () => void
  onOpenHistory: () => void
}

const RECENT_EVENT_LIMIT = 6

const dayKey = (ms: number) => {
  const d = new Date(ms)
  return `${d.getFullYear()}-${d.getMonth()}-${d.getDate()}`
}

export function MonitoringDetailRecentEvents({
  subjectBase,
  returnVPSId,
  events,
  eventsError,
  eventsLoaded,
  eventsRetrying,
  onRetryEvents,
  incidentsError,
  incidentsRetrying,
  onRetryIncidents,
  onOpenHistory,
}: Props) {
  const location = useLocation()
  const auth = useAuth()
  const { records } = capabilityFlagsForSession(auth)
  const [renderNowMs] = useState(() => Date.now())
  const today = dayKey(renderNowMs)

  return (
    <Panel
      title="近期事件"
      flush
      count={events.length || undefined}
      action={
        <nav className="md-recent__links" aria-label={records ? '历史、活动、记录与证据' : '历史'}>
          <Button variant="ghost" size="sm" onClick={onOpenHistory}>历史</Button>
          {records ? (
            <>
              <Link className="btn sm ghost" to={withReturnVPSQuery(`${subjectBase}/activity`, returnVPSId)} state={location.state}>活动</Link>
              <Link className="btn sm ghost" to={withReturnVPSQuery(`${subjectBase}/records`, returnVPSId)} state={location.state}>记录</Link>
              <Link className="btn sm ghost" to={withReturnVPSQuery(`${subjectBase}/evidence`, returnVPSId)} state={location.state}>证据</Link>
            </>
          ) : null}
        </nav>
      }
    >
      {incidentsError && onRetryIncidents ? (
        <p className="md-line-error" role="alert">
          <span>活跃异常暂不可用：{incidentsError}</span>
          <Button variant="ghost" size="sm" disabled={incidentsRetrying} aria-label="重试加载活跃异常" onClick={onRetryIncidents}>
            {incidentsRetrying ? '重试中…' : '重试'}
          </Button>
        </p>
      ) : null}

      {!eventsLoaded ? (
        <PageState kind="loading" title="正在加载相关事件…" surface="empty" compact />
      ) : eventsError ? (
        <PageState
          kind="error"
          title="相关事件暂不可用"
          description={eventsError}
          surface="empty"
          compact
          action={
            <Button
              variant="secondary"
              size="sm"
              aria-label="重试加载相关事件"
              disabled={eventsRetrying}
              onClick={onRetryEvents}
            >
              {eventsRetrying ? '重试中…' : '重试'}
            </Button>
          }
        />
      ) : events.length === 0 ? (
        <p className="md-quiet" role="status">暂无新的状态变更</p>
      ) : (
        <Spine className="md-spine">
          {events.slice(0, RECENT_EVENT_LIMIT).map((event, index) => {
            const at = Date.parse(event.created_at)
            const timeLabel = Number.isFinite(at)
              ? dayKey(at) === today
                ? clock(at)
                : shortStamp(at).slice(0, 5)
              : '—'
            return (
              <SpineItem
                key={event.event_id ?? `${event.created_at}-${index}`}
                tone={eventTone(event)}
                solid={index === 0}
                time={<span title={Number.isFinite(at) ? stamp(at) : undefined}>{timeLabel}</span>}
              >
                <EventBody event={event} />
              </SpineItem>
            )
          })}
        </Spine>
      )}
    </Panel>
  )
}
