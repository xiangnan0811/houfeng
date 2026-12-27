import { MoreLink, Spine, SpineItem, toneOf } from '../../ui'
import { Modal, TabPanel, Tabs } from '../../components/atoms'
import { Button } from '../../components/atoms/Button'
import { PageState } from '../../components/PageState'
import { formatElapsedSince } from '../../lib/format'
import { incidentClassLabel } from '../../lib/observabilityLabels'
import type { ActiveIncidentRecord, StateChangeEventRecord, TargetRecord } from '../../lib/types'
import { eventTone, momentText } from './probeSeries'
import { HISTORY_TAB_ITEMS } from './targetDetailConstants'
import { EventBody } from './TargetDetailRecentEvents'
import type { HistoryTab } from './types'

type TargetHistoryDrawerProps = {
  target: TargetRecord
  open: boolean
  tab: HistoryTab
  activityLoaded: boolean
  events: StateChangeEventRecord[]
  eventsError: string | null
  onRetryEvents: () => void
  activeIncidents: ActiveIncidentRecord[]
  incidentsError: string | null
  incidentsRetrying: boolean
  onRetryIncidents: () => void
  historyIncidents: ActiveIncidentRecord[] | null
  historyIncidentsLoading: boolean
  historyIncidentsError: string | null
  onClose: () => void
  onTabChange: (tab: HistoryTab) => void
  onRetryHistoryIncidents: () => void
}

/** Explicit recovery evidence from the event stream: only the latest event per incident counts. */
function recoveredTimestamps(events: StateChangeEventRecord[], activityLoaded: boolean, eventsError: string | null): Map<string, number> {
  const recovered = new Map<string, number>()
  if (!activityLoaded || eventsError) return recovered
  const latest = new Map<string, { at: number; eventType: StateChangeEventRecord['event_type'] }>()
  for (const event of events) {
    if (!event.incident_id) continue
    const at = Date.parse(event.created_at)
    if (!Number.isFinite(at)) continue
    const previous = latest.get(event.incident_id)
    if (!previous || at > previous.at) {
      latest.set(event.incident_id, { at, eventType: event.event_type })
    }
  }
  for (const [incidentId, entry] of latest) {
    if (entry.eventType === 'incident_recovered') recovered.set(incidentId, entry.at)
  }
  return recovered
}

export function TargetHistoryDrawer(props: TargetHistoryDrawerProps) {
  const { target, open, tab, onClose, onTabChange } = props
  return (
    <Modal open={open} onClose={onClose} title={`${target.name} · 历史`} ariaLabel="目标历史抽屉" contentClassName="hf-sheet td-sheet td-history">
      <Tabs<HistoryTab> label="目标历史类型" idBase="target-history" value={tab} onChange={onTabChange} items={HISTORY_TAB_ITEMS} />
      <TabPanel idBase="target-history" value={tab}>
        {tab === 'events' ? <Events {...props} /> : <Incidents {...props} />}
      </TabPanel>
      <div className="td-history__foot"><MoreLink to={`/events?object_type=target&object_id=${encodeURIComponent(target.target_id)}`}>在事件流中查看</MoreLink></div>
    </Modal>
  )
}

function Events({ events, eventsError, onRetryEvents }: TargetHistoryDrawerProps) {
  if (eventsError) {
    return <PageState kind="error" title="事件时间线暂不可用" description={eventsError} surface="empty" compact action={<Button variant="secondary" size="sm" onClick={onRetryEvents}>重试</Button>} />
  }
  if (events.length === 0) return <PageState kind="empty" title="近期无状态变更事件" surface="empty" compact />
  return (
    <Spine className="td-spine is-dated">
      {events.map((event, index) => {
        const at = Date.parse(event.created_at)
        return (
          <SpineItem key={event.event_id ?? index} tone={eventTone(event)} time={Number.isFinite(at) ? momentText(at) : '—'}>
            <EventBody event={event} />
          </SpineItem>
        )
      })}
    </Spine>
  )
}

function Incidents({
  target,
  activityLoaded,
  events,
  eventsError,
  activeIncidents,
  incidentsError,
  incidentsRetrying,
  onRetryIncidents,
  historyIncidents,
  historyIncidentsLoading,
  historyIncidentsError,
  onRetryHistoryIncidents,
}: TargetHistoryDrawerProps) {
  if (historyIncidentsLoading) return <PageState kind="loading" title="正在加载历史异常" surface="empty" compact />
  if (historyIncidentsError) {
    return <PageState kind="error" title="历史异常暂不可用" description={historyIncidentsError} surface="empty" compact action={<Button variant="secondary" size="sm" onClick={onRetryHistoryIncidents}>重试</Button>} />
  }
  if (!historyIncidents?.length) return <PageState kind="empty" title="近期无异常发生" surface="empty" compact />
  const canBeOngoing = target.lifecycle_status === 'active' && target.run_status === '启用'
  const activeConfirmed = activityLoaded && !incidentsError
  const active = canBeOngoing && activeConfirmed ? new Set(activeIncidents.map((incident) => incident.incident_id)) : null
  const recovered = recoveredTimestamps(events, activityLoaded, eventsError)
  return (
    <>
      {incidentsError && canBeOngoing ? (
        <p className="td-history__notice" role="status">
          <span>活跃异常状态未确认，未匹配恢复事件的记录仅显示最近评估时间。</span>
          <button type="button" className="btn sm ghost" disabled={incidentsRetrying} onClick={onRetryIncidents}>
            {incidentsRetrying ? '重试中…' : '重试'}
          </button>
        </p>
      ) : null}
      <Spine className="td-spine is-dated">
        {historyIncidents.map((incident) => {
          const startedAt = Date.parse(incident.started_at)
          const evaluatedAt = Date.parse(incident.last_evaluated_at)
          const ongoing = active?.has(incident.incident_id) ?? false
          const recoveredAt = ongoing ? undefined : recovered.get(incident.incident_id)
          const hasExplicitRecovery = recoveredAt != null && (!Number.isFinite(startedAt) || recoveredAt >= startedAt)
          const kind = incidentClassLabel(incident.incident_class) || '异常'
          const evaluatedText = Number.isFinite(evaluatedAt) ? `最近评估 ${momentText(evaluatedAt)}` : undefined
          const trail = ongoing
            ? `已持续 ${formatElapsedSince(incident.started_at)}`
            : hasExplicitRecovery
              ? `历时 ${formatElapsedSince(incident.started_at, recoveredAt)}`
              : evaluatedText ?? '—'
          const title = hasExplicitRecovery
            ? [`恢复于 ${momentText(recoveredAt)}`, evaluatedText].filter(Boolean).join(' · ')
            : evaluatedText
          return (
            <SpineItem
              key={incident.incident_id}
              tone={toneOf(incident.severity)}
              solid={ongoing}
              time={Number.isFinite(startedAt) ? momentText(startedAt) : '—'}
              trail={trail}
            >
              <span className="td-event" title={title}>
                <span>{incident.source_summary || kind}</span>
                <small>{[incident.severity, incident.source_summary && kind].filter(Boolean).join('，')}</small>
              </span>
            </SpineItem>
          )
        })}
      </Spine>
    </>
  )
}
