import type {
  ActiveIncidentRecord,
  MonitoringInstanceOnboardingState,
  MonitoringInstanceRecord,
  MonitoringInstanceRuntimeFacts,
  StateChangeEventRecord,
  VPSSummary,
} from '../../lib/types'

export type MonitoringDetailPageState = {
  requestedMonitoringInstanceId: string | null
  error: string | null
  monitoringInstance: MonitoringInstanceRecord | null
  runtimeFacts: MonitoringInstanceRuntimeFacts | null
  requestedIncidentsMonitoringInstanceId: string | null
  incidents: ActiveIncidentRecord[]
  incidentsError: string | null
  requestedEventsMonitoringInstanceId: string | null
  events: StateChangeEventRecord[]
  eventsError: string | null
}

export type BindingConflictState = {
  requestedMonitoringInstanceId: string | null
  onboarding: MonitoringInstanceOnboardingState | null
  loading: boolean
  error: string | null
}

export type BindingConflictAction = 'confirm' | 'reject' | 'reset'

export type FrozenDestructiveSubject = {
  monitoringInstanceId: string
  displayName: string
  updatedAt: string
}

export type PendingBindingConfirmation = FrozenDestructiveSubject & {
  action: BindingConflictAction
}

export type PendingRuntimeConfirmation = FrozenDestructiveSubject & {
  action: 'pause'
  monitoringStatus: MonitoringInstanceRecord['monitoring_status']
}

export type ManagementActionOutcome = 'success' | 'stale' | 'failed'


export type MetadataFormState = {
  group: string
  labels: string
  note: string
}

export type LinkedVPSState = {
  requestedMonitoringInstanceId: string | null
  records: VPSSummary[]
  loading: boolean
  loaded: boolean
  error: string | null
}

export type TimeWindow = 'realtime' | '24h' | '7d' | '30d' | '90d' | '1y' | 'all'
export type RuntimeStreamStatus = 'idle' | 'connecting' | 'connected' | 'reconnecting' | 'disconnected'

export type OnlineEvidenceStatus = 'connecting' | 'current' | 'interrupted' | 'unavailable'
export type HistoryTab = 'events' | 'incidents'
