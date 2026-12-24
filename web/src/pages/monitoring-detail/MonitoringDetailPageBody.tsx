import { useState, type FormEvent } from 'react'
import { useSearchParams } from 'react-router-dom'

import {
  MonitoringInstanceWatchtowerHeader,
  type MonitoringInstanceRuntimeAction,
} from '../../components/monitoring-detail'
import { Button } from '../../components/atoms/Button'
import { COMMAND_LABELS, COMMAND_LIST } from '../../config/commands'
import type { MetricThresholds } from '../../config/thresholds'
import type { HeartbeatFreshness } from '../monitoring/types'
import { hostSampleToMetricPoint, isEligibleHostSample } from './runtimeObservation'
import { ActionConfirmationModal } from '../../components/ActionConfirmationModal'
import type {
  ActiveIncidentRecord,
  HostSample,
  GlobalActionConfirmation,
  MonitoringInstanceOnboardingState,
  MonitoringInstanceManagementReview,
  MonitoringInstanceRecord,
  MonitoringInstanceRuntimeFacts,
  StateChangeEventRecord,
  VPSSummary,
} from '../../lib/types'
import { READ_ONLY_PREVIEW } from '../../lib/readOnlyPreview'
import { MonitoringDetailManagementMenu } from './MonitoringDetailManagementMenu'
import { MonitoringDetailMetadataDialog } from './MonitoringDetailMetadataDialog'
import { MonitoringDetailNotices } from './MonitoringDetailNotices'
import { MonitoringDetailObservations } from './MonitoringDetailObservations'
import { MonitoringDetailRecentEvents } from './MonitoringDetailRecentEvents'
import { MonitoringDetailStatusBand } from './MonitoringDetailStatusBand'
import { MonitoringInstancePhases } from './MonitoringInstancePhases'
import { MonitoringInstanceBindingConflictDialog } from './MonitoringInstanceBindingConflictDialog'
import { MonitoringInstanceCommandDrawer, type MonitoringInstanceCommandDrawerMode } from './MonitoringInstanceCommandDrawer'
import { MonitoringInstanceHistoryDrawer } from './MonitoringInstanceHistoryDrawer'
import { MonitoringInstanceOnboardingDrawer } from './MonitoringInstanceOnboardingDrawer'
import { MonitoringInstanceRuntimePauseConfirmation } from './MonitoringInstanceRuntimePauseConfirmation'
import { MonitoringInstanceTimeWindowTabs } from './MonitoringInstanceTimeWindowTabs'
import {
  MONITORING_INSTANCE_BINDING_CONFIRM_REBIND_LABEL,
  MONITORING_INSTANCE_BINDING_CONFLICT_STATUS,
  MONITORING_INSTANCE_BINDING_REJECT_PENDING_LABEL,
  MONITORING_INSTANCE_BINDING_RESET_LABEL,
} from './monitoringDetailConstants'
import { monitoringInstanceCommandsExecutable, monitoringInstanceRuntimeActions, validateReturnVPSId } from './monitoringDetailHelpers'
import type {
  BindingConflictAction,
  HistoryTab,
  PendingBindingConfirmation,
  PendingRuntimeConfirmation,
  OnlineEvidenceStatus,
  RuntimeStreamStatus,
  TimeWindow,
} from './types'

const bindingConfirmationCopy: Record<
  BindingConflictAction,
  {
    title: string
    current: string
    result: string
    impact: string
    unchanged: string
    confirmLabel: string
    submittingLabel: string
  }
> = {
  confirm: {
    title: MONITORING_INSTANCE_BINDING_CONFIRM_REBIND_LABEL,
    current: '当前：监控实例保留原有 agent 指纹，并有一个待确认的新指纹。',
    result: '操作后：新指纹成为当前绑定指纹，待确认状态清空。',
    impact: '会允许这次 agent 指纹变更继续接入，适用于确认重装或合法替换 agent 后。',
    unchanged: '不会删除历史事件、观测记录或监控实例资料。',
    confirmLabel: MONITORING_INSTANCE_BINDING_CONFIRM_REBIND_LABEL,
    submittingLabel: '正在确认…',
  },
  reject: {
    title: MONITORING_INSTANCE_BINDING_REJECT_PENDING_LABEL,
    current: '当前：监控实例存在一个待确认的新指纹。',
    result: '操作后：待确认新指纹会被拒绝，当前绑定保持不变。',
    impact: '会阻止这次未知指纹接管该监控实例，后续合法接入可能需要重新生成一次性命令。',
    unchanged: '不会删除当前已绑定 agent、历史事件或观测记录。',
    confirmLabel: MONITORING_INSTANCE_BINDING_REJECT_PENDING_LABEL,
    submittingLabel: '正在拒绝…',
  },
  reset: {
    title: MONITORING_INSTANCE_BINDING_RESET_LABEL,
    current: '当前：监控实例已有绑定或待确认绑定状态。',
    result: '操作后：绑定状态重置为未绑定，等待重新接入。',
    impact: '会清空当前绑定和待确认指纹，后续需要重新生成一次性接入命令完成绑定。',
    unchanged: '不会删除监控实例资料、历史事件或观测记录。',
    confirmLabel: MONITORING_INSTANCE_BINDING_RESET_LABEL,
    submittingLabel: '正在重置…',
  },
}

type MonitoringDetailPageBodyProps = {
  monitoringInstance: MonitoringInstanceRecord
  runtimeFacts: MonitoringInstanceRuntimeFacts | null
  latestSample: HostSample | null
  /** Latest raw sample from the realtime window's own snapshot or stream; null until this realtime visit produces one. */
  realtimeLatestSample: HostSample | null
  snapshotReadAt: Date | null
  heartbeatFreshness: HeartbeatFreshness
  waitingForHeartbeat: boolean
  reconnectError: string | null
  onlineEvidenceStatus: OnlineEvidenceStatus
  onRetryOnlineEvidence: () => void
  runtimeFactsError: string | null
  runtimeFactsLoading: boolean
  onRetryRuntimeFacts: () => void
  onRetrySettings: () => void
  runtimeSubmitting: boolean
  runtimeError: string | null
  pendingRuntimeConfirmation: PendingRuntimeConfirmation | null
  metadataEditing: boolean
  metadataGroupDraft: string
  metadataLabelDraft: string
  metadataNoteDraft: string
  metadataSubmitting: boolean
  metadataError: string | null
  managementReview: MonitoringInstanceManagementReview | null
  managementLoading: boolean
  managementError: string | null
  managementSubmittingAction: 'retire' | null
  managementActionError: string | null
  pauseConfirmationReset: number
  onRuntimeAction: (action: MonitoringInstanceRuntimeAction, confirmed?: boolean, confirmation?: GlobalActionConfirmation) => void
  onCancelRuntimeConfirmation: () => void
  registerActionRef: (action: MonitoringInstanceRuntimeAction, element: HTMLButtonElement | null) => void
  onMetadataGroupDraftChange: (value: string) => void
  onMetadataLabelDraftChange: (value: string) => void
  onMetadataNoteDraftChange: (value: string) => void
  onMetadataStartEdit: () => void
  onMetadataCancelEdit: () => void
  onMetadataSubmit: (event: FormEvent<HTMLFormElement>) => void
  onManagementLoadReview: (force?: boolean) => void
  onManagementRetire: (reason: string, confirmation: { preview_digest: string; confirm_shared_impact: boolean }) => void
  incidents: ActiveIncidentRecord[]
  incidentsError: string | null
  events: StateChangeEventRecord[]
  eventsError: string | null
  incidentsLoaded: boolean
  eventsLoaded: boolean
  incidentsRetrying: boolean
  eventsRetrying: boolean
  onRetryIncidents: () => void
  onRetryEvents: () => void
  onRetryBindingConflict: () => void
  onRetryLinkedVPS: () => void
  commandPollError: string | null
  onRetryCommandPoll: () => void
  linkedVPS: VPSSummary[]
  linkedVPSLoading: boolean
  linkedVPSLoaded: boolean
  linkedVPSError: string | null
  bindingConflict: MonitoringInstanceOnboardingState | null
  bindingConflictLoading: boolean
  bindingConflictError: string | null
  bindingAction: BindingConflictAction | null
  pendingBindingConfirmation: PendingBindingConfirmation | null
  onBindingConfirm: () => void
  onBindingReject: () => void
  onBindingReset: () => void
  onRequestBindingAction: (action: BindingConflictAction) => void
  onCancelBindingConfirmation: () => void
  timeWindow: TimeWindow
  onTimeWindowChange: (value: TimeWindow) => void
  realtimeSamples: HostSample[]
  runtimeStreamStatus: RuntimeStreamStatus
  runtimeStreamError: string | null
  thresholds: MetricThresholds | null
  historyOpen: boolean
  historyTab: HistoryTab
  historyIncidents: ActiveIncidentRecord[] | null
  historyIncidentsLoading: boolean
  historyIncidentsError: string | null
  onOpenHistory: (tab: HistoryTab) => void
  onCloseHistory: () => void
  onHistoryTabChange: (tab: HistoryTab) => void
  onRetryHistoryIncidents: () => void
  commandOpen: boolean
  commandMode: MonitoringInstanceCommandDrawerMode
  commandSubmitting: boolean
  commandError: string | null
  onOpenCommands: (mode: MonitoringInstanceCommandDrawerMode) => void
  onCloseCommand: () => void
  onExecuteCommand: (commandId: string, options?: { confirmedSensitive?: boolean }) => void
  onboardingOpen: boolean
  onboardingReturnVPSId: string | null
  onOpenOnboarding: () => void
  onCloseOnboarding: () => void
  onRefresh: () => void
}

export function MonitoringDetailPageBody({
  monitoringInstance,
  runtimeFacts,
  latestSample,
  realtimeLatestSample,
  snapshotReadAt,
  heartbeatFreshness,
  onlineEvidenceStatus,
  waitingForHeartbeat,
  reconnectError,
  onRetryOnlineEvidence,
  runtimeFactsError,
  runtimeFactsLoading,
  onRetryRuntimeFacts,
  onRetrySettings,
  runtimeSubmitting,
  runtimeError,
  pendingRuntimeConfirmation,
  metadataEditing,
  metadataGroupDraft,
  metadataLabelDraft,
  metadataNoteDraft,
  metadataSubmitting,
  metadataError,
  managementReview,
  managementLoading,
  managementError,
  managementSubmittingAction,
  managementActionError,
  pauseConfirmationReset,
  onRuntimeAction,
  onCancelRuntimeConfirmation,
  registerActionRef,
  onMetadataGroupDraftChange,
  onMetadataLabelDraftChange,
  onMetadataNoteDraftChange,
  onMetadataStartEdit,
  onMetadataCancelEdit,
  onMetadataSubmit,
  onManagementLoadReview,
  onManagementRetire,
  incidents,
  incidentsError,
  events,
  eventsError,
  incidentsLoaded,
  eventsLoaded,
  incidentsRetrying,
  eventsRetrying,
  onRetryIncidents,
  onRetryEvents,
  onRetryBindingConflict,
  onRetryLinkedVPS,
  commandPollError,
  onRetryCommandPoll,
  linkedVPS,
  linkedVPSLoading,
  linkedVPSLoaded,
  linkedVPSError,
  bindingConflict,
  bindingConflictLoading,
  bindingConflictError,
  bindingAction,
  pendingBindingConfirmation,
  onBindingConfirm,
  onBindingReject,
  onBindingReset,
  onRequestBindingAction,
  onCancelBindingConfirmation,
  timeWindow,
  onTimeWindowChange,
  realtimeSamples,
  runtimeStreamStatus,
  runtimeStreamError,
  thresholds,
  historyOpen,
  historyTab,
  historyIncidents,
  historyIncidentsLoading,
  historyIncidentsError,
  onOpenHistory,
  onCloseHistory,
  onHistoryTabChange,
  onRetryHistoryIncidents,
  commandOpen,
  commandMode,
  commandSubmitting,
  commandError,
  onOpenCommands,
  onCloseCommand,
  onExecuteCommand,
  onboardingOpen,
  onboardingReturnVPSId,
  onOpenOnboarding,
  onCloseOnboarding,
  onRefresh,
}: MonitoringDetailPageBodyProps) {
  const [searchParams] = useSearchParams()
  const [bindingDialogOpen, setBindingDialogOpen] = useState(false)
  const returnVPSId = validateReturnVPSId(searchParams.get('return_vps'))
  const sample = latestSample
  const metricPoints =
    timeWindow === 'realtime'
      ? realtimeSamples.map(hostSampleToMetricPoint)
      : runtimeFacts?.host_metric_points ?? []
  // Network and mixed-history readouts use only the displayed window's own latest sample.
  const snapshotSample = runtimeFacts?.latest_host_sample
  const networkSample =
    timeWindow === 'realtime'
      ? realtimeLatestSample
      : isEligibleHostSample(snapshotSample, monitoringInstance.monitoring_instance_id, { allowBackfilled: true })
        ? snapshotSample
        : null
  const isMaintenance = monitoringInstance.monitoring_status === '维护中'
  const archived = Boolean(monitoringInstance.archived_at) || monitoringInstance.vps_lifecycle_status === 'archived'
  const showBindingConflict = !archived && monitoringInstance.lifecycle_status !== '已退役' && monitoringInstance.binding_status === MONITORING_INSTANCE_BINDING_CONFLICT_STATUS
  const bindingActionsDisabled = bindingAction !== null || bindingConflictLoading || !bindingConflict
  const isUpgradeOnboarding =
    monitoringInstance.binding_status !== '未绑定' ||
    Boolean(monitoringInstance.ever_connected || monitoringInstance.last_trusted_online_at || monitoringInstance.last_sync_at || sample)
  const readOnly = READ_ONLY_PREVIEW
  const commandsExecutable = monitoringInstanceCommandsExecutable(monitoringInstance, readOnly)
  // An unbound, unarchived instance gets "接入 agent…" as the header primary action.
  const showOnboardingPrimary =
    !readOnly && !archived && monitoringInstance.lifecycle_status !== '已退役' && monitoringInstance.binding_status === '未绑定'
  const subjectBase = `/monitoring/${encodeURIComponent(monitoringInstance.monitoring_instance_id)}`
  const bindingDialogVisible =
    bindingDialogOpen && showBindingConflict && !pendingBindingConfirmation

  return (
    <div className="monitoring-detail-route">
      <MonitoringInstanceWatchtowerHeader
        monitoringInstance={monitoringInstance}
        readOnly={readOnly}
        linkedVPS={linkedVPS}
        linkedVPSLoading={linkedVPSLoading}
        linkedVPSLoaded={linkedVPSLoaded}
        linkedVPSError={linkedVPSError}
        onRetryLinkedVPS={onRetryLinkedVPS}
        actions={
          <>
            {onRefresh ? (
              <Button variant="ghost" size="sm" onClick={onRefresh}>
                刷新
              </Button>
            ) : null}
            {monitoringInstance.last_action ? (
              <Button variant="ghost" size="sm" onClick={() => onOpenCommands('result')}>
                查看最近命令结果
              </Button>
            ) : null}
            {readOnly ? null : (
              <MonitoringDetailManagementMenu
                monitoringInstance={monitoringInstance}
                runtimeActions={monitoringInstanceRuntimeActions(monitoringInstance)}
                runtimeSubmitting={runtimeSubmitting}
                onRuntimeAction={(action) => onRuntimeAction(action)}
                registerActionRef={registerActionRef}
                onOpenOnboarding={onOpenOnboarding}
                onboardingActionLabel={isUpgradeOnboarding ? '升级/重新接入 agent…' : '接入 agent…'}
                onOpenCommands={() => onOpenCommands('execute')}
                onOpenMetadata={onMetadataStartEdit}
                triggerVariant={showOnboardingPrimary ? 'ghost' : 'primary'}
                triggerSize={showOnboardingPrimary ? 'sm' : 'md'}
                review={managementReview}
                loading={managementLoading}
                error={managementError}
                submittingAction={managementSubmittingAction}
                actionError={managementActionError}
                confirmationResetKey={pauseConfirmationReset}
                onLoadReview={onManagementLoadReview}
                onRetire={onManagementRetire}
              />
            )}
            {showOnboardingPrimary ? (
              <Button variant="primary" onClick={onOpenOnboarding}>
                {isUpgradeOnboarding ? '升级/重新接入 agent…' : '接入 agent…'}
              </Button>
            ) : null}
          </>
        }
        aside={
          <MonitoringDetailStatusBand
            monitoringInstance={monitoringInstance}
            heartbeatFreshness={heartbeatFreshness}
            waitingForHeartbeat={waitingForHeartbeat}
            onlineEvidenceStatus={onlineEvidenceStatus}
            snapshotReadAt={snapshotReadAt}
            sample={sample}
          />
        }
      />

      <MonitoringDetailNotices
        monitoringInstance={monitoringInstance}
        incidents={incidents}
        incidentsError={incidentsError}
        incidentsLoaded={incidentsLoaded}
        incidentsRetrying={incidentsRetrying}
        onRetryIncidents={onRetryIncidents}
        runtimeError={pendingRuntimeConfirmation ? null : runtimeError}
        runtimeFactsError={runtimeFactsError}
        runtimeFactsLoading={runtimeFactsLoading}
        hasRetainedRuntimeFacts={Boolean(runtimeFacts)}
        onRetryRuntimeFacts={onRetryRuntimeFacts}
        bindingConflictLoading={bindingConflictLoading}
        bindingConflictError={bindingConflictError}
        onRetryBindingConflict={onRetryBindingConflict}
        onOpenBindingConflict={() => setBindingDialogOpen(true)}
        onOpenIncidentHistory={() => onOpenHistory('incidents')}
        heartbeatFreshness={heartbeatFreshness}
        waitingForHeartbeat={waitingForHeartbeat}
        reconnectError={reconnectError}
        onlineEvidenceStatus={onlineEvidenceStatus}
        onRetryOnlineEvidence={onRetryOnlineEvidence}
        snapshotReadAt={snapshotReadAt}
        sample={sample}
      />

      <MonitoringDetailObservations
        key={monitoringInstance.monitoring_instance_id}
        historyWindows={runtimeFacts?.history_windows}
        heartbeatHistory={runtimeFacts?.heartbeat_history}
        timeRangeControl={
          <MonitoringInstanceTimeWindowTabs
            value={timeWindow}
            onChange={onTimeWindowChange}
            streamStatus={runtimeStreamStatus}
            streamError={runtimeStreamError}
          />
        }
        sample={sample}
        networkSample={networkSample}
        metricPoints={metricPoints}
        timeWindow={timeWindow}
        {...(runtimeFacts?.window === undefined ? {} : { window: runtimeFacts.window })}
        isMaintenance={isMaintenance}
        thresholds={thresholds}
        loading={runtimeFactsLoading}
        error={runtimeFactsError}
        onRetryThresholds={onRetrySettings}
      />

      <MonitoringDetailRecentEvents
        subjectBase={subjectBase}
        returnVPSId={returnVPSId}
        events={events}
        eventsError={eventsError}
        eventsLoaded={eventsLoaded}
        eventsRetrying={eventsRetrying}
        onRetryEvents={onRetryEvents}
        onOpenHistory={() => onOpenHistory('events')}
      />

      <MonitoringInstancePhases key={monitoringInstance.monitoring_instance_id} monitoringInstanceId={monitoringInstance.monitoring_instance_id} refreshKey={monitoringInstance.updated_at} />

      {pendingRuntimeConfirmation?.action === 'pause' ? (
        <MonitoringInstanceRuntimePauseConfirmation
          monitoringInstanceId={monitoringInstance.monitoring_instance_id}
          monitoringStatus={pendingRuntimeConfirmation.monitoringStatus}
          impacts={managementReview?.dependency_impacts ?? []}
          previewDigest={managementReview?.preview_digest ?? ''}
          reviewLoaded={managementReview != null && !managementLoading}
          reviewError={managementError}
          resetKey={pauseConfirmationReset}
          disabled={runtimeSubmitting}
          error={runtimeError}
          onConfirm={(confirmation) => onRuntimeAction('pause', true, confirmation)}
          onCancel={onCancelRuntimeConfirmation}
        />
      ) : null}

      <MonitoringDetailMetadataDialog
        open={metadataEditing}
        monitoringInstance={monitoringInstance}
        groupDraft={metadataGroupDraft}
        labelDraft={metadataLabelDraft}
        noteDraft={metadataNoteDraft}
        submitting={metadataSubmitting}
        error={metadataError}
        onGroupDraftChange={onMetadataGroupDraftChange}
        onLabelDraftChange={onMetadataLabelDraftChange}
        onNoteDraftChange={onMetadataNoteDraftChange}
        onSubmit={onMetadataSubmit}
        onClose={onMetadataCancelEdit}
      />

      <MonitoringInstanceBindingConflictDialog
        open={bindingDialogVisible}
        readOnly={readOnly}
        bindingConflict={bindingConflict}
        loading={bindingConflictLoading}
        error={bindingConflictError}
        bindingAction={bindingAction}
        actionsDisabled={bindingActionsDisabled}
        onConfirm={() => {
          setBindingDialogOpen(false)
          onRequestBindingAction('confirm')
        }}
        onReject={() => {
          setBindingDialogOpen(false)
          onRequestBindingAction('reject')
        }}
        onReset={() => {
          setBindingDialogOpen(false)
          onRequestBindingAction('reset')
        }}
        onRetry={onRetryBindingConflict}
        onClose={() => setBindingDialogOpen(false)}
      />

      {pendingBindingConfirmation && bindingConflict ? (
        <ActionConfirmationModal
          open
          title={bindingConfirmationCopy[pendingBindingConfirmation.action].title}
          current={bindingConfirmationCopy[pendingBindingConfirmation.action].current}
          result={bindingConfirmationCopy[pendingBindingConfirmation.action].result}
          impact={bindingConfirmationCopy[pendingBindingConfirmation.action].impact}
          unchanged={bindingConfirmationCopy[pendingBindingConfirmation.action].unchanged}
          confirmLabel={
            bindingAction === pendingBindingConfirmation.action
              ? bindingConfirmationCopy[pendingBindingConfirmation.action].submittingLabel
              : bindingConfirmationCopy[pendingBindingConfirmation.action].confirmLabel
          }
          disabled={bindingAction !== null}
          error={bindingConflictError}
          onCancel={onCancelBindingConfirmation}
          onConfirm={() => {
            if (pendingBindingConfirmation.action === 'confirm') {
              onBindingConfirm()
            } else if (pendingBindingConfirmation.action === 'reject') {
              onBindingReject()
            } else {
              onBindingReset()
            }
          }}
        />
      ) : null}

      <MonitoringInstanceHistoryDrawer
        monitoringInstance={monitoringInstance}
        open={historyOpen}
        tab={historyTab}
        events={events}
        eventsError={eventsError}
        onRetryEvents={onRetryEvents}
        historyIncidents={historyIncidents}
        historyIncidentsLoading={historyIncidentsLoading}
        historyIncidentsError={historyIncidentsError}
        onClose={onCloseHistory}
        onTabChange={onHistoryTabChange}
        onRetryHistoryIncidents={onRetryHistoryIncidents}
      />

      <MonitoringInstanceCommandDrawer
        monitoringInstance={monitoringInstance}
        open={commandOpen}
        mode={commandMode === 'execute' && commandsExecutable ? 'execute' : 'result'}
        commands={COMMAND_LIST}
        commandLabels={COMMAND_LABELS}
        submitting={commandSubmitting}
        error={commandError}
        pollError={commandPollError}
        onRetryPoll={onRetryCommandPoll}
        onClose={onCloseCommand}
        onExecute={onExecuteCommand}
      />

      {readOnly ? null : (
        <MonitoringInstanceOnboardingDrawer
          monitoringInstance={monitoringInstance}
          open={onboardingOpen}
          returnVPSId={onboardingReturnVPSId}
          mode={isUpgradeOnboarding ? 'upgrade' : 'connect'}
          onClose={onCloseOnboarding}
        />
      )}
    </div>
  )
}
