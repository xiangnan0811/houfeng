import { useEffect, useRef, type FormEvent, type RefObject } from 'react'

import { Menu, PageHead, State, toneOf } from '../../ui'
import type { PendingProbeConfirmation, ProbeCreateFormState, ProbeFormMode, TargetRuntimeAction } from '../../components/target-detail'
import { showsLatestKnownHealth } from '../../components/target-detail/observationFreshness'
import { Hostname, Timestamp } from '../../components/atoms'
import { Button } from '../../components/atoms/Button'
import { READ_ONLY_PREVIEW } from '../../lib/readOnlyPreview'
import type {
  ActiveIncidentRecord,
  AssetContextForTarget,
  GlobalActionConfirmation,
  ProbeItemRecord,
  ProbeKind,
  ProbeObservation,
  ProbeObservationFreshness,
  StateChangeEventRecord,
  TargetObservationFreshness,
  TargetRecord,
} from '../../lib/types'
import { targetControlBadge, targetHealthBadge } from '../targets/targetHelpers'
import { ProbeLanes } from './ProbeLanes'
import { TargetDetailNotices } from './TargetDetailNotices'
import { TargetDetailRecentEvents } from './TargetDetailRecentEvents'
import { TargetHistoryDrawer } from './TargetHistoryDrawer'
import { TargetMetadataSheet } from './TargetMetadataSheet'
import { TargetProbeFormDrawer } from './TargetProbeFormDrawer'
import { TargetProfile } from './TargetProfile'
import { TargetRuntimePauseConfirmation } from './TargetRuntimePauseConfirmation'
import type { HistoryTab, MetadataFormState, PendingRuntimeConfirmation, TimeWindow } from './types'
import './target-detail.css'

type TargetDetailPageBodyProps = {
  target: TargetRecord
  probeItems: ProbeItemRecord[]
  activityLoaded: boolean
  incidents: ActiveIncidentRecord[]
  incidentsError: string | null
  events: StateChangeEventRecord[]
  eventsError: string | null
  incidentsRetrying: boolean
  eventsRetrying: boolean
  onRetryIncidents: () => void
  onRetryEvents: () => void
  recentObservations: ProbeObservation[]
  observationsByProbe: Map<string, ProbeObservation[]>
  observationFreshness: TargetObservationFreshness
  freshnessByProbe: Map<string, ProbeObservationFreshness>
  projectionRefreshFailedAt: string | null
  onRetryProjection?: () => void
  windowError?: string | null
  onRetryWindow?: () => void
  runtimeSubmitting: boolean
  runtimeError: string | null
  reviewGeneration?: number
  pendingRuntimeConfirmation: PendingRuntimeConfirmation | null
  runtimeConfirmationActive: boolean
  probeConfirmationActive: boolean
  assetContext: AssetContextForTarget | null
  assetContextError: string | null
  onRuntimeAction: (action: TargetRuntimeAction, confirmed?: boolean, confirmation?: GlobalActionConfirmation) => void
  onCancelPauseConfirmation: () => void
  onCancelArchiveConfirmation: () => void
  registerActionRef: (
    action: TargetRuntimeAction,
    element: HTMLButtonElement | null,
  ) => void
  timeWindow: TimeWindow
  onTimeWindowChange: (value: TimeWindow) => void
  addProbeButtonRef: RefObject<HTMLButtonElement | null>
  probeCreateOpen: boolean
  probeFormMode: ProbeFormMode
  probeCreateForm: ProbeCreateFormState
  probeCreateSubmitting: boolean
  probeCreateError: string | null
  probeMutationError: string | null
  onOpenProbeCreate: () => void
  onCloseProbeForm: () => void
  onProbeSubmit: (event: FormEvent<HTMLFormElement>) => void
  onProbeKindChange: (probeKind: ProbeKind) => void
  onProbeFieldChange: <K extends keyof ProbeCreateFormState>(
    field: K,
    value: ProbeCreateFormState[K],
  ) => void
  metadataEditing: boolean
  metadataSubmitting: boolean
  metadataError: string | null
  metadataForm: MetadataFormState
  metadataCanRebase: boolean
  onMetadataGroupChange: (value: string) => void
  onMetadataLabelChange: (value: string) => void
  onMetadataNoteChange: (value: string) => void
  onStartMetadataEdit: () => void
  onCancelMetadataEdit: () => void
  onRebaseMetadata: () => void
  onMetadataSubmit: (event: FormEvent<HTMLFormElement>) => void
  probeMutationBusyId: string | null
  pendingProbeConfirmation: PendingProbeConfirmation | null
  registerDeleteButtonRef: (probeItemId: string, element: HTMLButtonElement | null) => void
  onAddProbe: () => void
  onEditProbe: (probeItem: ProbeItemRecord) => void
  onToggleProbe: (probeItem: ProbeItemRecord) => void
  onDeleteProbe: (probeItem: ProbeItemRecord) => void
  onConfirmDeleteProbe: (probeItem: ProbeItemRecord) => void
  onCancelDeleteConfirmation: (probeItem: ProbeItemRecord) => void
  historyOpen: boolean
  historyTab: HistoryTab
  historyIncidents: ActiveIncidentRecord[] | null
  historyIncidentsLoading: boolean
  historyIncidentsError: string | null
  onOpenHistory: (tab: HistoryTab) => void
  onCloseHistory: () => void
  onHistoryTabChange: (tab: HistoryTab) => void
  onRetryHistoryIncidents: () => void
  maintenanceOpen: boolean
  onOpenMaintenance: () => void
  onCloseMaintenance: () => void
}

function latestRuntimeObservation(observations: ProbeObservation[]): ProbeObservation | null {
  let latest: ProbeObservation | null = null
  let latestMs = -Infinity
  for (const observation of observations) {
    const ms = Date.parse(observation.observed_at)
    if (Number.isFinite(ms) && ms > latestMs) {
      latestMs = ms
      latest = observation
    }
  }
  return latest
}

export function TargetDetailPageBody(props: TargetDetailPageBodyProps) {
  const { target, incidents, pendingRuntimeConfirmation, runtimeSubmitting, runtimeError, metadataSubmitting } = props
  const retired = target.lifecycle_status === 'retired'
  const probeBusy = props.probeMutationBusyId !== null
  const confirming = props.runtimeConfirmationActive || props.probeConfirmationActive
  const firstIncident = [...incidents].sort((a, b) => Date.parse(a.started_at) - Date.parse(b.started_at))[0]
  const latestObservation = latestRuntimeObservation([
    ...props.recentObservations,
    ...Array.from(props.observationsByProbe.values()).flat(),
  ])
  const retryRef = useRef({ events: props.onRetryEvents, incidents: props.onRetryIncidents })
  useEffect(() => {
    retryRef.current = { events: props.onRetryEvents, incidents: props.onRetryIncidents }
  })
  const prevStateRef = useRef({ id: target.target_id, run: target.run_status, life: target.lifecycle_status })
  useEffect(() => {
    const prev = prevStateRef.current
    prevStateRef.current = { id: target.target_id, run: target.run_status, life: target.lifecycle_status }
    if (prev.id === target.target_id && (prev.run !== target.run_status || prev.life !== target.lifecycle_status)) {
      retryRef.current.events()
      retryRef.current.incidents()
    }
  }, [target.target_id, target.run_status, target.lifecycle_status])

  return (
    <div className="hf-page td-page">
      <TargetHead {...props} />
      <TargetDetailNotices
        target={target}
        firstIncident={firstIncident}
        runtimeError={pendingRuntimeConfirmation ? null : runtimeError}
        onOpenIncidents={() => props.onOpenHistory('incidents')}
      />
      <ProbeLanes
        target={target}
        probeItems={props.probeItems}
        recentObservations={props.recentObservations}
        observationsByProbe={props.observationsByProbe}
        freshnessByProbe={props.freshnessByProbe}
        timeWindow={props.timeWindow}
        onTimeWindowChange={props.onTimeWindowChange}
        windowError={props.windowError ?? null}
        onRetryWindow={props.onRetryWindow}
        since={!retired && target.run_status === '启用' && firstIncident ? Date.parse(firstIncident.started_at) : null}
        readOnly={READ_ONLY_PREVIEW || retired}
        actionsDisabled={props.probeCreateSubmitting || probeBusy || confirming}
        addDisabled={props.probeCreateSubmitting || confirming || props.probeCreateOpen}
        mutationError={props.probeMutationError}
        pendingConfirmation={props.pendingProbeConfirmation}
        confirmationDisabled={props.probeCreateSubmitting || probeBusy}
        addProbeButtonRef={props.addProbeButtonRef}
        registerDeleteButtonRef={props.registerDeleteButtonRef}
        onAdd={props.onOpenProbeCreate}
        onEdit={props.onEditProbe}
        onToggle={props.onToggleProbe}
        onDelete={props.onDeleteProbe}
        onConfirmDelete={props.onConfirmDeleteProbe}
        onCancelDelete={props.onCancelDeleteConfirmation}
      />
      <div className="hf-cols td-cols">
        <TargetDetailRecentEvents
          loaded={props.activityLoaded}
          events={props.events}
          error={props.eventsError}
          retrying={props.eventsRetrying}
          onRetry={props.onRetryEvents}
          incidentsError={props.incidentsError}
          incidentsRetrying={props.incidentsRetrying}
          onRetryIncidents={props.onRetryIncidents}
          onOpenHistory={() => props.onOpenHistory('events')}
        />
        <TargetProfile
          target={target}
          probeItems={props.probeItems}
          latestObservation={latestObservation}
          assetContext={props.assetContext}
          assetContextError={props.assetContextError}
          readOnly={READ_ONLY_PREVIEW}
          onEdit={props.onStartMetadataEdit}
        />
      </div>

      {pendingRuntimeConfirmation ? (
        <TargetRuntimePauseConfirmation
          target={target}
          action={pendingRuntimeConfirmation.action}
          disabled={runtimeSubmitting}
          error={runtimeError}
          reviewGeneration={props.reviewGeneration ?? 0}
          onConfirm={(confirmation) => props.onRuntimeAction(pendingRuntimeConfirmation.action, true, confirmation)}
          onCancel={pendingRuntimeConfirmation.action === 'archive' ? props.onCancelArchiveConfirmation : props.onCancelPauseConfirmation}
        />
      ) : null}
      <TargetMetadataSheet
        open={props.metadataEditing}
        form={props.metadataForm}
        submitting={metadataSubmitting}
        error={props.metadataError}
        canRebase={props.metadataCanRebase}
        onGroupChange={props.onMetadataGroupChange}
        onLabelChange={props.onMetadataLabelChange}
        onNoteChange={props.onMetadataNoteChange}
        onCancel={props.onCancelMetadataEdit}
        onRebase={props.onRebaseMetadata}
        onSubmit={props.onMetadataSubmit}
      />
      <TargetProbeFormDrawer
        target={target}
        open={props.probeCreateOpen}
        mode={props.probeFormMode}
        form={props.probeCreateForm}
        submitting={props.probeCreateSubmitting}
        error={props.probeCreateError}
        onClose={props.onCloseProbeForm}
        onSubmit={props.onProbeSubmit}
        onProbeKindChange={props.onProbeKindChange}
        onFieldChange={props.onProbeFieldChange}
      />
      <TargetHistoryDrawer
        target={target}
        open={props.historyOpen}
        tab={props.historyTab}
        activityLoaded={props.activityLoaded}
        events={props.events}
        eventsError={props.eventsError}
        onRetryEvents={props.onRetryEvents}
        activeIncidents={incidents}
        incidentsError={props.incidentsError}
        incidentsRetrying={props.incidentsRetrying}
        onRetryIncidents={props.onRetryIncidents}
        historyIncidents={props.historyIncidents}
        historyIncidentsLoading={props.historyIncidentsLoading}
        historyIncidentsError={props.historyIncidentsError}
        onClose={props.onCloseHistory}
        onTabChange={props.onHistoryTabChange}
        onRetryHistoryIncidents={props.onRetryHistoryIncidents}
      />
    </div>
  )
}

function TargetHead({ target, incidents, runtimeSubmitting, probeConfirmationActive, projectionRefreshFailedAt, onRetryProjection, onRuntimeAction, registerActionRef, onOpenHistory, onStartMetadataEdit }: TargetDetailPageBodyProps) {
  const retired = target.lifecycle_status === 'retired'
  const control = targetControlBadge(target)
  const health = targetHealthBadge(target)
  const healthy = !control && !health && target.current_health_status === '正常' && target.observation_freshness.state === 'fresh' && target.enabled_probe_count > 0 && target.matching_executor_count > 0 && target.current_active_incident_count === 0 && incidents.length === 0
  const run = (action: TargetRuntimeAction) => () => onRuntimeAction(action)
  // The menu trigger stands in for whichever command it issued, so focus returns to it after a confirmation.
  const register = (node: HTMLSpanElement | null) => {
    const trigger = node?.querySelector('button') ?? null
    for (const action of ['enter-maintenance', 'exit-maintenance', 'pause', 'resume', 'archive', 'restore-to-paused'] as const) registerActionRef(action, trigger)
  }
  return (
    <PageHead
      title={target.name}
      meta={(
        <>
          {healthy ? <State tone="ok">正常</State> : null}
          {control ? <State tone={toneOf(control.label)}>{control.label}</State> : null}
          {health ? <span title={showsLatestKnownHealth(target) ? '最近已知健康' : undefined}><State tone={toneOf(health.label)} mark="icon">{health.label}</State></span> : null}
          <Hostname>{target.base_port ? `${target.host}:${target.base_port}` : target.host}</Hostname>
          {READ_ONLY_PREVIEW ? <span>只读预览</span> : null}
          {projectionRefreshFailedAt ? (
            <span role="status" className="td-stale">
              更新失败，显示上次结果 <Timestamp value={projectionRefreshFailedAt} mode="relative" />
              {onRetryProjection ? <button type="button" className="btn-text" onClick={onRetryProjection} aria-label="重试刷新目标">重试</button> : null}
            </span>
          ) : null}
        </>
      )}
      actions={(
        <>
          <Button variant="ghost" onClick={() => onOpenHistory('events')}>历史</Button>
          {READ_ONLY_PREVIEW ? null : (
            <span ref={register}>
              <Menu
                label="管理"
                ariaLabel="运行控制操作"
                disabled={runtimeSubmitting || probeConfirmationActive}
                groups={retired ? [
                  { label: '生命周期', items: [{ label: '恢复到暂停', icon: 'play', hint: '重新纳入工作集', onSelect: run('restore-to-paused') }] },
                  { items: [{ label: '编辑标签与备注', icon: 'edit', onSelect: onStartMetadataEdit }] },
                ] : [
                  { label: '运行控制', items: [
                    target.run_status === '启用' && { label: '进入维护', icon: 'wrench', hint: '继续采集，不通知', onSelect: run('enter-maintenance') },
                    target.run_status === '维护中' && { label: '退出维护', icon: 'wrench', onSelect: run('exit-maintenance') },
                    target.run_status === '暂停'
                      ? { label: '恢复', icon: 'play', onSelect: run('resume') }
                      : { label: '暂停', icon: 'pause', hint: '停止采集', onSelect: run('pause') },
                  ] },
                  { items: [{ label: '编辑标签与备注', icon: 'edit', onSelect: onStartMetadataEdit }] },
                  { items: [{ label: '退役', icon: 'archive', hint: '保留历史', danger: true, onSelect: run('archive') }] },
                ]}
              />
            </span>
          )}
        </>
      )}
    />
  )
}
