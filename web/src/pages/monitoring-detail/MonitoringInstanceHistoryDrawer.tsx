import { Button } from '../../components/atoms/Button'
import { Modal, TabPanel, Tabs } from '../../components/atoms'
import { PageState } from '../../components/PageState'
import { formatElapsedSince } from '../../lib/format'
import { incidentClassLabel } from '../../lib/observabilityLabels'
import type { ActiveIncidentRecord, MonitoringInstanceRecord, StateChangeEventRecord } from '../../lib/types'
import { MoreLink, Spine, SpineItem, toneOf } from '../../ui'
import { EventBody } from './MonitoringDetailRecentEvents'
import { eventTone } from './monitoringDetailHelpers'
import { HISTORY_TAB_ITEMS } from './monitoringDetailConstants'
import { shortStamp, stamp } from './trendModel'
import type { HistoryTab } from './types'

type MonitoringInstanceHistoryDrawerProps = {
  monitoringInstance: MonitoringInstanceRecord
  open: boolean
  tab: HistoryTab
  events: StateChangeEventRecord[]
  eventsError: string | null
  onRetryEvents?: () => void
  activeIncidents?: ActiveIncidentRecord[]
  historyIncidents: ActiveIncidentRecord[] | null
  historyIncidentsLoading: boolean
  historyIncidentsError: string | null
  onClose: () => void
  onTabChange: (tab: HistoryTab) => void
  onRetryHistoryIncidents: () => void
}

export function MonitoringInstanceHistoryDrawer({
  monitoringInstance,
  open,
  tab,
  events,
  eventsError,
  onRetryEvents,
  activeIncidents = [],
  historyIncidents,
  historyIncidentsLoading,
  historyIncidentsError,
  onClose,
  onTabChange,
  onRetryHistoryIncidents,
}: MonitoringInstanceHistoryDrawerProps) {
  return (
    <Modal
      open={open}
      onClose={onClose}
      title={`${monitoringInstance.display_name} · 历史`}
      ariaLabel="监控实例历史抽屉"
      contentClassName="hf-sheet md-sheet md-history"
    >
      <div className="md-history__tabs">
        <Tabs<HistoryTab>
          label="监控实例历史类型"
          idBase="monitoring-history"
          value={tab}
          onChange={onTabChange}
          items={HISTORY_TAB_ITEMS}
        />
      </div>

      <TabPanel idBase="monitoring-history" value={tab}>
        {tab === 'events' ? (
          eventsError ? (
            <PageState
              kind="error"
              title="事件时间线暂不可用"
              description={eventsError}
              surface="empty"
              compact
              action={onRetryEvents ? <Button variant="secondary" size="sm" onClick={onRetryEvents}>重试</Button> : null}
            />
          ) : events.length === 0 ? (
            <PageState
              kind="empty"
              title="近期无状态变更事件"
              description="该监控实例近期没有发生过被记录的状态变更事件。"
              surface="empty"
              compact
            />
          ) : (
            <Spine className="md-spine is-dated">
              {events.map((event, index) => {
                const at = Date.parse(event.created_at)
                return (
                  <SpineItem
                    key={event.event_id ?? `${event.created_at}-${index}`}
                    tone={eventTone(event)}
                    solid={index === 0}
                    time={<span title={Number.isFinite(at) ? stamp(at) : undefined}>{Number.isFinite(at) ? shortStamp(at) : '—'}</span>}
                  >
                    <EventBody event={event} />
                  </SpineItem>
                )
              })}
            </Spine>
          )
        ) : historyIncidentsLoading ? (
          <PageState kind="loading" title="正在加载历史异常" surface="empty" compact />
        ) : historyIncidentsError ? (
          <PageState
            kind="error"
            title="历史异常暂不可用"
            description={historyIncidentsError}
            surface="empty"
            compact
            action={<Button variant="secondary" size="sm" onClick={onRetryHistoryIncidents}>重试</Button>}
          />
        ) : historyIncidents && historyIncidents.length > 0 ? (
          <Spine className="md-spine is-dated">
            {(() => {
              const activeIds = new Set(activeIncidents.map(item => item.incident_id))
              return historyIncidents.map(incident => {
              const startedAt = Date.parse(incident.started_at)
              const evaluatedAt = Date.parse(incident.last_evaluated_at)
              const kind = incidentClassLabel(incident.incident_class) || '异常'
              const isActive = activeIds.has(incident.incident_id)
              return (
                <SpineItem
                  key={incident.incident_id}
                  tone={toneOf(incident.severity)}
                  solid={isActive}
                  time={<span title={Number.isFinite(startedAt) ? stamp(startedAt) : undefined}>{Number.isFinite(startedAt) ? shortStamp(startedAt) : '—'}</span>}
                  trail={
                    isActive
                      ? `已持续 ${formatElapsedSince(incident.started_at)}`
                      : Number.isFinite(evaluatedAt)
                        ? `历时 ${formatElapsedSince(incident.started_at, evaluatedAt)}`
                        : `已持续 ${formatElapsedSince(incident.started_at)}`
                  }
                >
                  <span className="md-event" title={Number.isFinite(evaluatedAt) ? `最近评估 ${stamp(evaluatedAt)}` : undefined}>
                    <span>{incident.source_summary || kind}</span>
                    <small>{[incident.severity, incident.source_summary && kind].filter(Boolean).join(' · ')}</small>
                  </span>
                </SpineItem>
              )
            })
            })()}
          </Spine>
        ) : (
          <PageState
            kind="empty"
            title="近期无异常发生"
            description="该监控实例近期没有触发过被记录的异常。"
            surface="empty"
            compact
          />
        )}
      </TabPanel>

      <div className="md-history__foot">
        <MoreLink to={`/events?object_type=monitoring_instance&object_id=${encodeURIComponent(monitoringInstance.monitoring_instance_id)}`}>
          在事件流中查看
        </MoreLink>
      </div>
    </Modal>
  )
}
