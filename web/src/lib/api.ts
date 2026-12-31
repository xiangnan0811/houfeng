import { withHostEventPoints } from './hostEventPoints'
import type { CenterDiagnostics } from './centerDiagnostics'
import type { VPSAssociationRecord, VPSFollowupRecord } from './types'
import type {
  AssetDomainListFilter,
  AssetDomainRecord,
  AssetContextForTarget,
  AssetDecisionGroupDetail,
  AssetDecisionGroupListFilter,
  AssetDecisionGroupSummary,
  AssetDecisionManualGroupDetail,
  AssetDecisionManualGroupSummary,
  AssetDecisionOverview,
  AssetDecisionRecordDetail,
  AssetDecisionRecordSummary,
  AssetDecisionScenarioTemplateDetail,
  AssetDecisionScenarioTemplateSummary,
  AssetServiceListFilter,
  AssetServiceRecord,
  ApplyArchiveInput,
  ArchiveReview,
  BulkUpsertSubscriptionMonthlyBudgetInput,
  BulkUpsertSubscriptionMonthlyBudgetResult,
  CreateAssetDomainInput,
  DependencyStatusCorrectionInput,
  GlobalActionConfirmation,
  CreateAssetDecisionManualGroupInput,
  CreateAssetDecisionManualGroupMemberInput,
  CreateProviderInput,
  CreateAssetServiceInput,
  CreateAssetDecisionRecordInput,
  CreateAssetDecisionScenarioTemplateInput,
  CreateManualGroupFromScenarioTemplateInput,
  CreateMonitoringInstanceInput,
  CreateProbeItemInput,
  CreateSubscriptionInput,
  CreateSubscriptionBudgetInput,
  CreateVPSMonitoringInstanceInput,
  CreateVPSMonitoringInstanceResponse,
  CreateTargetInput,
  CreateVPSAssetInput,
  CreateVPSExperienceLogInput,
  CreateVPSSubscriptionInput,
  LifecycleActionResult,
  UpdateProbeItemInput,
  ExtendVPSValidityInput,
  IPQualityCollectIPVersions,
  IPQualityCollectStatus,
  IPQualityIPVersion,
  MonitoringInstanceInstallCommandIssue,
  MonitoringInstanceLifecycleManagementInput,
  MonitoringInstanceListScope,
  MonitoringInstanceManagementReview,
  MonitoringInstanceOnboardingState,
  RestoreArchiveInput,
  StartMigrationInput,
  TargetLifecycleReview,
  MonitoringInstanceRecord,
  MonitoringInstanceRuntimeFacts,
  HostMetricPoint,
  MonitoringInstanceSparklinesResponse,
  MonitoringInstanceRuntimeSummariesResponse,
  ProbeItemRecord,
  ProviderRecord,
  DeploymentSettingsSnapshot,
  SettingsRecord,
  SubscriptionBudgetRecord,
  SubscriptionCostSettings,
  SubscriptionCostSettingsUpdateInput,
  SubscriptionMonthlyBudgetRecord,
  SettingsUpdateInput,
  ExchangeRateStatusSnapshot,
  SubscriptionListFilter,
  SubscriptionOverview,
  SubscriptionRecord,
  SubscriptionStatistics,
  TargetRecord,
  TargetRuntimeFacts,
  TargetSparklinesResponse,
  UpdateMonitoringInstanceMetadataInput,
  UpdateProviderInput,
  UpdateSubscriptionInput,
  UpsertSubscriptionMonthlyBudgetInput,
  PatchSubscriptionBudgetInput,
  PatchAssetDecisionManualGroupInput,
  PatchAssetDecisionManualGroupMemberInput,
  PatchAssetDecisionRecordInput,
  PatchAssetDecisionScenarioTemplateInput,
  UpdateTargetMetadataInput,
  UpdateVPSAssetInput,
  VPSAssetDetail,
  VPSAssetListFilter,
  VPSAssetRecord,
  VPSAssetUpdateResult,
  VPSExperienceLogRecord,
  VPSIPQualityReport,
  VPSMonitoringInstanceSummary,
  VPSSummary,
  VPSTimeline,
} from './types'
import allowlistedApiError from './apiError'
import { isArchiveReview } from './assetLifecycle'
import { jsonBodyInit, postJSON, postJSONBody, requestEmpty, requestJSON, withQuery } from './apiRequest'
import type { ApiErrorDetails } from './apiRequest'

export {
  ApiError,
  postJSON,
  postJSONBody,
  requestEmpty,
  requestJSON,
  setUnauthorizedHandler,
  withQuery,
} from './apiRequest'

type PatchJSONOptions = {
  ifMatch?: string
}

function decodeAssetActionError(errorBody: unknown, rawBody: string): [string, ApiErrorDetails<unknown>] {
  const [message, details] = allowlistedApiError(errorBody, rawBody)
  if (typeof errorBody === 'object' && errorBody !== null && 'review' in errorBody && isArchiveReview(errorBody.review)) {
    return [message, { ...details, review: errorBody.review }]
  }
  return [message, details]
}

function postAssetAction<T>(path: string, body?: unknown): Promise<T> {
  return requestJSON<T>(path, body === undefined ? { method: 'POST' } : jsonBodyInit('POST', body), decodeAssetActionError)
}

function patchJSONBody<T>(path: string, body: unknown, options: PatchJSONOptions = {}): Promise<T> {
  return requestJSON<T>(path, jsonBodyInit('PATCH', body, options.ifMatch
    ? { 'If-Match': `"${options.ifMatch}"` }
    : undefined), decodeAssetActionError)
}

export function listMonitoringInstances(scope?: MonitoringInstanceListScope) {
  return requestJSON<MonitoringInstanceRecord[]>(
    withQuery('/api/monitoring-instances', {
      scope,
    }),
  )
}

export function createMonitoringInstance(input: CreateMonitoringInstanceInput): Promise<MonitoringInstanceRecord> {
  return postJSONBody<MonitoringInstanceRecord>('/api/monitoring-instances', {
    ...input,
    lifecycle_status: '待接入',
  })
}

export function getMonitoringInstance(monitoringInstanceId: string) {
  return requestJSON<MonitoringInstanceRecord>(`/api/monitoring-instances/${monitoringInstanceId}`)
}

type MetadataUpdateOptions = {
  expectedUpdatedAt?: string
}

export function updateMonitoringInstanceMetadata(
  monitoringInstanceId: string,
  input: UpdateMonitoringInstanceMetadataInput,
  options: MetadataUpdateOptions = {},
) {
  return patchJSONBody<MonitoringInstanceRecord>(
    `/api/monitoring-instances/${monitoringInstanceId}`,
    input,
    options.expectedUpdatedAt ? { ifMatch: options.expectedUpdatedAt } : {},
  )
}

export function getMonitoringInstanceRuntimeFacts(monitoringInstanceId: string, timeWindow = '24h') {
  return requestJSON<MonitoringInstanceRuntimeFacts>(
    `/api/monitoring-instances/${monitoringInstanceId}/runtime-facts?window=${timeWindow}`,
  ).then(withHostEventPoints)
}

export async function getMonitoringInstanceDetailFacts(instanceId: string, timeWindow: string, signal?: AbortSignal): Promise<MonitoringInstanceRuntimeFacts> {
  const query = new URLSearchParams({ window: timeWindow })
  if (timeWindow !== 'realtime') query.set('projection', 'detail')
  const facts = await requestJSON<MonitoringInstanceRuntimeFacts>(
    `/api/monitoring-instances/${encodeURIComponent(instanceId)}/runtime-facts?${query}`,
    signal ? { signal } : undefined,
  )
  // Restore snapshot-only readouts before any legacy event projection can
  // collapse simultaneous raw and archived observations to one timestamp.
  for (const window of facts.history_windows ?? []) {
    for (const samples of [window.payload.Points, window.payload.Events]) {
      for (const sample of samples ?? []) {
        if (sample.PointIndex === undefined) continue
        const point = facts.host_metric_points?.[sample.PointIndex]
        if (!point?.precision_seconds || point.observed_at !== sample.At) throw new Error('归档快照与曲线点不一致')
        const values = (sample.Values ??= {})
        for (const key in point) {
          const value = point[key as keyof HostMetricPoint]
          if (typeof value === 'number' && key !== 'sample_count' && key !== 'precision_seconds') values[key] = value
        }
      }
    }
  }
  return facts.history_windows?.[0]?.source_spans ? facts : withHostEventPoints(facts)
}

export function getMonitoringInstanceBaseline(monitoringInstanceId: string, signal?: AbortSignal) {
  return requestJSON<Required<Pick<MonitoringInstanceRuntimeFacts, 'monitoring_instance_id' | 'read_at' | 'host_metric_points'>>>(
    `/api/monitoring-instances/${encodeURIComponent(monitoringInstanceId)}/runtime-facts?window=30d&projection=baseline`,
    signal ? { signal } : undefined,
  )
}

export function monitoringInstanceRuntimeStreamURL(monitoringInstanceId: string, origin = globalThis.location.origin, includeSamples = true) {
  const url = new URL(`/api/monitoring-instances/${encodeURIComponent(monitoringInstanceId)}/runtime-stream`, origin)
  url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:'
  if (!includeSamples) url.searchParams.set('include_samples', 'false')
  return url.toString()
}

export function listMonitoringInstanceSparklines(metrics: string[]) {
  const qs = new URLSearchParams({
    metrics: metrics.join(','),
    window: '24h',
    downsample: '24',
  })
  return requestJSON<MonitoringInstanceSparklinesResponse>(`/api/monitoring-instances/sparklines?${qs}`)
}

export function listMonitoringInstanceRuntimeSummaries() {
  return requestJSON<MonitoringInstanceRuntimeSummariesResponse>(
    '/api/monitoring-instances/runtime-summaries',
  )
}

export const getMonitoringInstanceRuntimeSummaries = listMonitoringInstanceRuntimeSummaries

export function enterMonitoringInstanceMaintenance(monitoringInstanceId: string) {
  return postJSON<MonitoringInstanceRecord>(
    `/api/monitoring-instances/${monitoringInstanceId}/runtime/enter-maintenance`,
  )
}

export function exitMonitoringInstanceMaintenance(monitoringInstanceId: string) {
  return postJSON<MonitoringInstanceRecord>(
    `/api/monitoring-instances/${monitoringInstanceId}/runtime/exit-maintenance`,
  )
}

export function pauseMonitoringInstanceMonitoring(
  monitoringInstanceId: string,
  confirmation?: GlobalActionConfirmation,
) {
  return postAssetAction<MonitoringInstanceRecord>(
    `/api/monitoring-instances/${monitoringInstanceId}/runtime/pause`,
    confirmation,
  )
}

export function resumeMonitoringInstanceMonitoring(monitoringInstanceId: string) {
  return postJSON<MonitoringInstanceRecord>(`/api/monitoring-instances/${monitoringInstanceId}/runtime/resume`)
}

export function getMonitoringInstanceManagementReview(monitoringInstanceId: string) {
  return requestJSON<MonitoringInstanceManagementReview>(
    `/api/monitoring-instances/${monitoringInstanceId}/management-review`,
  )
}

export function listMonitoringInstancePhases(monitoringInstanceId: string) {
  return requestJSON<import('./types').MonitoringInstancePhase[]>(
    `/api/monitoring-instances/${encodeURIComponent(monitoringInstanceId)}/phases`,
  )
}

export function retireMonitoringInstance(
  monitoringInstanceId: string,
  input: MonitoringInstanceLifecycleManagementInput,
  idempotencyKey: string = crypto.randomUUID(),
) {
  return requestJSON<MonitoringInstanceRecord>(
    `/api/monitoring-instances/${monitoringInstanceId}/lifecycle/retire`,
    jsonBodyInit('POST', input, { 'Idempotency-Key': idempotencyKey }),
    decodeAssetActionError,
  )
}

export function getMonitoringInstanceOnboarding(monitoringInstanceId: string) {
  return requestJSON<MonitoringInstanceOnboardingState>(
    `/api/monitoring-instances/${monitoringInstanceId}/onboarding`,
  )
}

export function issueMonitoringInstanceInstallCommand(monitoringInstanceId: string) {
  return postJSON<MonitoringInstanceInstallCommandIssue>(
    `/api/monitoring-instances/${monitoringInstanceId}/install-command`,
  )
}

export function confirmMonitoringInstanceRebind(monitoringInstanceId: string) {
  return postJSON<MonitoringInstanceOnboardingState>(
    `/api/monitoring-instances/${monitoringInstanceId}/binding/confirm-rebind`,
  )
}

export function rejectPendingMonitoringInstanceBinding(monitoringInstanceId: string) {
  return postJSON<MonitoringInstanceOnboardingState>(
    `/api/monitoring-instances/${monitoringInstanceId}/binding/reject-pending`,
  )
}

export function resetMonitoringInstanceBinding(monitoringInstanceId: string) {
  return postJSON<MonitoringInstanceOnboardingState>(
    `/api/monitoring-instances/${monitoringInstanceId}/binding/reset`,
  )
}

export function listTargets(scope: 'current' | 'retired' | 'all' = 'current') {
  return requestJSON<TargetRecord[]>(scope === 'current' ? '/api/targets' : `/api/targets?scope=${scope}`)
}

export function listTargetSparklines() {
  const qs = new URLSearchParams({
    metrics: 'latency',
    window: '24h',
    downsample: '24',
  })
  return requestJSON<TargetSparklinesResponse>(`/api/targets/sparklines?${qs}`)
}

export function createTarget(input: CreateTargetInput): Promise<TargetRecord> {
  return postJSONBody<TargetRecord>('/api/targets', input)
}

export function getTarget(targetId: string) {
  return requestJSON<TargetRecord>(`/api/targets/${targetId}`)
}

export function updateTargetMetadata(
  targetId: string,
  input: UpdateTargetMetadataInput,
  options: MetadataUpdateOptions = {},
) {
  return patchJSONBody<TargetRecord>(
    `/api/targets/${targetId}`,
    input,
    options.expectedUpdatedAt ? { ifMatch: options.expectedUpdatedAt } : {},
  )
}

export function listTargetProbeItems(targetId: string) {
  return requestJSON<ProbeItemRecord[]>(`/api/targets/${targetId}/probe-items`)
}

export function createProbeItem(
  targetId: string,
  input: CreateProbeItemInput,
): Promise<ProbeItemRecord> {
  return postJSONBody<ProbeItemRecord>(`/api/targets/${targetId}/probe-items`, input)
}

export function updateProbeItem(
  targetId: string,
  probeItemId: string,
  input: UpdateProbeItemInput,
): Promise<ProbeItemRecord> {
  return requestJSON<ProbeItemRecord>(
    `/api/targets/${targetId}/probe-items/${probeItemId}`,
    jsonBodyInit('PUT', input),
  )
}

export function deleteProbeItem(targetId: string, probeItemId: string): Promise<void> {
  return requestEmpty(`/api/targets/${targetId}/probe-items/${probeItemId}`, {
    method: 'DELETE',
  })
}

export function getTargetRuntimeFacts(targetId: string, timeWindow = '24h') {
  return requestJSON<TargetRuntimeFacts>(`/api/targets/${targetId}/runtime-facts?window=${timeWindow}`)
}

export function enterTargetMaintenance(targetId: string, confirmation?: GlobalActionConfirmation) {
  return postAssetAction<TargetRecord>(`/api/targets/${targetId}/runtime/enter-maintenance`, confirmation)
}

export function exitTargetMaintenance(targetId: string, confirmation?: GlobalActionConfirmation) {
  return postAssetAction<TargetRecord>(`/api/targets/${targetId}/runtime/exit-maintenance`, confirmation)
}

export function pauseTarget(targetId: string, confirmation?: GlobalActionConfirmation) {
  return postAssetAction<TargetRecord>(`/api/targets/${targetId}/runtime/pause`, confirmation)
}

export function resumeTarget(targetId: string, confirmation?: GlobalActionConfirmation) {
  return postAssetAction<TargetRecord>(`/api/targets/${targetId}/runtime/resume`, confirmation)
}

export function archiveTarget(targetId: string, confirmation?: GlobalActionConfirmation) {
  return postAssetAction<TargetRecord>(`/api/targets/${targetId}/runtime/archive`, confirmation)
}

export function restoreTargetToPaused(targetId: string, confirmation?: GlobalActionConfirmation) {
  return postAssetAction<TargetRecord>(`/api/targets/${targetId}/runtime/restore-to-paused`, confirmation)
}

export function getTargetLifecycleReview(targetId: string) {
  return requestJSON<TargetLifecycleReview>(`/api/targets/${encodeURIComponent(targetId)}/lifecycle-review`)
}

export function getSettings() {
  return requestJSON<SettingsRecord>('/api/settings')
}

export function getCenterDiagnostics(signal: AbortSignal) {
  return requestJSON<CenterDiagnostics>('/api/settings/diagnostics', { signal })
}

export function getDeploymentSettings(signal?: AbortSignal) {
  return requestJSON<DeploymentSettingsSnapshot>(
    '/api/settings/deployment',
    signal ? { signal } : undefined,
  )
}

export function updateSettings(settings: SettingsUpdateInput) {
  return requestJSON<SettingsRecord>('/api/settings', jsonBodyInit('PUT', settings))
}

export type MonitoringInstanceActionOptions = {
  confirmedSensitive?: boolean
}

export function postMonitoringInstanceAction(
  monitoringInstanceId: string,
  commandId: string,
  options: MonitoringInstanceActionOptions = {},
) {
  return postJSONBody<{ action_id: string; command_id: string; status: 'pending' }>(
    `/api/monitoring-instances/${monitoringInstanceId}/actions`,
    {
      command_id: commandId,
      ...(options.confirmedSensitive ? { confirmed_sensitive: true } : {}),
    },
  )
}

export type BatchActionResult = {
  monitoring_instance_id: string
  ok: boolean
  error?: string
}

export function postMonitoringInstanceBatch(
  monitoringInstanceIDs: string[],
  action: string,
  confirmations?: Record<string, GlobalActionConfirmation>,
) {
  return postAssetAction<{ results: BatchActionResult[] }>('/api/monitoring-instances/batch', {
    monitoring_instance_ids: monitoringInstanceIDs,
    action,
    ...(confirmations ? { confirmations } : {}),
  })
}
export function listProviders() {
  return requestJSON<ProviderRecord[]>('/api/providers')
}

export function listAssetServices(filter?: AssetServiceListFilter) {
  return requestJSON<AssetServiceRecord[]>(
    withQuery('/api/services', {
      vps_id: filter?.vps_id,
      target_id: filter?.target_id,
      service_type: filter?.service_type,
      status: filter?.status,
    }),
  )
}

export function createAssetService(input: CreateAssetServiceInput): Promise<AssetServiceRecord> {
  return postJSONBody<AssetServiceRecord>('/api/services', input)
}

export function listAssetDomains(filter?: AssetDomainListFilter) {
  return requestJSON<AssetDomainRecord[]>(
    withQuery('/api/domains', {
      vps_id: filter?.vps_id,
      service_id: filter?.service_id,
      target_id: filter?.target_id,
      status: filter?.status,
    }),
  )
}

export function createAssetDomain(input: CreateAssetDomainInput): Promise<AssetDomainRecord> {
  return postJSONBody<AssetDomainRecord>('/api/domains', input)
}

export function updateAssetServiceStatus(serviceId: string, input: DependencyStatusCorrectionInput) {
  return requestJSON<AssetServiceRecord>(
    `/api/services/${encodeURIComponent(serviceId)}/status`,
    jsonBodyInit('PATCH', input),
    decodeAssetActionError,
  )
}

export function updateAssetDomainStatus(domainId: string, input: DependencyStatusCorrectionInput) {
  return requestJSON<AssetDomainRecord>(
    `/api/domains/${encodeURIComponent(domainId)}/status`,
    jsonBodyInit('PATCH', input),
    decodeAssetActionError,
  )
}

export function createProvider(input: CreateProviderInput): Promise<ProviderRecord> {
  return postJSONBody<ProviderRecord>('/api/providers', input)
}

export function getProvider(providerId: string) {
  return requestJSON<ProviderRecord>(`/api/providers/${providerId}`)
}

export function updateProvider(providerId: string, input: UpdateProviderInput): Promise<ProviderRecord> {
  return patchJSONBody<ProviderRecord>(`/api/providers/${providerId}`, input)
}

export function listVPSAssets(filter?: VPSAssetListFilter) {
  return requestJSON<VPSAssetRecord[]>(
    withQuery('/api/vps', {
      provider_id: filter?.provider_id,
      lifecycle_status: filter?.lifecycle_status,
      usage_tag: filter?.usage_tag,
      renewal_decision: filter?.renewal_decision,
      asset_scope: filter?.asset_scope,
    }),
  )
}

export function createVPSAsset(input: CreateVPSAssetInput): Promise<VPSAssetRecord> {
  return postJSONBody<VPSAssetRecord>('/api/vps', input)
}

export function getVPSAsset(vpsId: string) {
  return requestJSON<VPSAssetDetail>(`/api/vps/${vpsId}`)
}

// 未显式选择族时不带 query，由服务端默认族算法决定；显式 4/6 只读该族，不回退另一族。
export function getVPSIPQuality(vpsId: string, ipVersion?: IPQualityIPVersion) {
  const query = ipVersion === undefined ? '' : `?ip_version=${ipVersion}`
  return requestJSON<VPSIPQualityReport>(`/api/vps/${encodeURIComponent(vpsId)}/ip-quality${query}`)
}

export function getVPSIPQualityReport(vpsId: string, reportId: string) {
  return requestJSON<VPSIPQualityReport>(
    `/api/vps/${encodeURIComponent(vpsId)}/ip-quality/reports/${encodeURIComponent(reportId)}`,
  )
}

export function getVPSIPQualityCollectStatus(vpsId: string) {
  return requestJSON<IPQualityCollectStatus>(`/api/vps/${encodeURIComponent(vpsId)}/ip-quality/collect`)
}

// 立即采集只发送用户明确选择的族集合；不同范围的在途请求由服务端 409 拒绝，页面随后读取真实在途范围。
export function requestVPSIPQualityCollect(vpsId: string, ipVersions: IPQualityCollectIPVersions) {
  return postJSONBody<IPQualityCollectStatus>(`/api/vps/${encodeURIComponent(vpsId)}/ip-quality/collect`, {
    ip_versions: [...ipVersions],
  })
}

export function updateVPSAsset(
  vpsId: string,
  input: UpdateVPSAssetInput,
  options: { expectedUpdatedAt: string },
): Promise<VPSAssetUpdateResult> {
  return patchJSONBody<VPSAssetUpdateResult>(`/api/vps/${vpsId}`, input, {
    ifMatch: options.expectedUpdatedAt,
  })
}

export function getAssetDecisionOverview(filter?: AssetDecisionGroupListFilter) {
  return requestJSON<AssetDecisionOverview>(
    withQuery('/api/asset-decisions/overview', assetDecisionFilterQuery(filter)),
  )
}

export function listAssetDecisionGroups(filter?: AssetDecisionGroupListFilter) {
  return requestJSON<AssetDecisionGroupSummary[]>(
    withQuery('/api/asset-decisions/groups', assetDecisionFilterQuery(filter)),
  )
}

export function getAssetDecisionGroup(groupId: string, filter?: Pick<AssetDecisionGroupListFilter, 'renew_within_days'>) {
  return requestJSON<AssetDecisionGroupDetail>(
    withQuery(`/api/asset-decisions/groups/${encodeURIComponent(groupId)}`, {
      renew_within_days: filter?.renew_within_days,
    }),
  )
}

export function listAssetDecisionManualGroups(filter?: AssetDecisionGroupListFilter) {
  return requestJSON<AssetDecisionManualGroupSummary[]>(
    withQuery('/api/asset-decisions/manual-groups', assetDecisionFilterQuery(filter)),
  )
}

export function createAssetDecisionManualGroup(
  input: CreateAssetDecisionManualGroupInput,
): Promise<AssetDecisionManualGroupDetail> {
  return postJSONBody<AssetDecisionManualGroupDetail>('/api/asset-decisions/manual-groups', input)
}

export function getAssetDecisionManualGroup(manualGroupId: string) {
  return requestJSON<AssetDecisionManualGroupDetail>(
    `/api/asset-decisions/manual-groups/${encodeURIComponent(manualGroupId)}`,
  )
}

export function patchAssetDecisionManualGroup(
  manualGroupId: string,
  input: PatchAssetDecisionManualGroupInput,
): Promise<AssetDecisionManualGroupDetail> {
  return patchJSONBody<AssetDecisionManualGroupDetail>(
    `/api/asset-decisions/manual-groups/${encodeURIComponent(manualGroupId)}`,
    input,
  )
}

export function addAssetDecisionManualGroupMember(
  manualGroupId: string,
  input: CreateAssetDecisionManualGroupMemberInput,
): Promise<AssetDecisionManualGroupDetail> {
  return postJSONBody<AssetDecisionManualGroupDetail>(
    `/api/asset-decisions/manual-groups/${encodeURIComponent(manualGroupId)}/members`,
    input,
  )
}

export function patchAssetDecisionManualGroupMember(
  manualGroupId: string,
  vpsId: string,
  input: PatchAssetDecisionManualGroupMemberInput,
): Promise<AssetDecisionManualGroupDetail> {
  return patchJSONBody<AssetDecisionManualGroupDetail>(
    `/api/asset-decisions/manual-groups/${encodeURIComponent(manualGroupId)}/members/${encodeURIComponent(vpsId)}`,
    input,
  )
}

export function deleteAssetDecisionManualGroupMember(
  manualGroupId: string,
  vpsId: string,
): Promise<AssetDecisionManualGroupDetail> {
  return requestJSON<AssetDecisionManualGroupDetail>(
    `/api/asset-decisions/manual-groups/${encodeURIComponent(manualGroupId)}/members/${encodeURIComponent(vpsId)}`,
    { method: 'DELETE' },
  )
}

export function listAssetDecisionScenarioTemplates() {
  return requestJSON<AssetDecisionScenarioTemplateSummary[]>('/api/asset-decisions/scenario-templates')
}

export function createAssetDecisionScenarioTemplate(
  input: CreateAssetDecisionScenarioTemplateInput,
): Promise<AssetDecisionScenarioTemplateDetail> {
  return postJSONBody<AssetDecisionScenarioTemplateDetail>('/api/asset-decisions/scenario-templates', input)
}

export function getAssetDecisionScenarioTemplate(templateId: string) {
  return requestJSON<AssetDecisionScenarioTemplateDetail>(
    `/api/asset-decisions/scenario-templates/${encodeURIComponent(templateId)}`,
  )
}

export function patchAssetDecisionScenarioTemplate(
  templateId: string,
  input: PatchAssetDecisionScenarioTemplateInput,
): Promise<AssetDecisionScenarioTemplateDetail> {
  return patchJSONBody<AssetDecisionScenarioTemplateDetail>(
    `/api/asset-decisions/scenario-templates/${encodeURIComponent(templateId)}`,
    input,
  )
}

export function createManualGroupFromScenarioTemplate(
  templateId: string,
  input: CreateManualGroupFromScenarioTemplateInput,
): Promise<AssetDecisionManualGroupDetail> {
  return postJSONBody<AssetDecisionManualGroupDetail>(
    `/api/asset-decisions/scenario-templates/${encodeURIComponent(templateId)}/manual-groups`,
    input,
  )
}

export function listAssetDecisionRecords(filter?: AssetDecisionGroupListFilter) {
  return requestJSON<AssetDecisionRecordSummary[]>(
    withQuery('/api/asset-decisions/records', assetDecisionFilterQuery(filter)),
  )
}

export function createAssetDecisionRecord(input: CreateAssetDecisionRecordInput): Promise<AssetDecisionRecordDetail> {
  return postJSONBody<AssetDecisionRecordDetail>('/api/asset-decisions/records', input)
}

export function getAssetDecisionRecord(recordId: string) {
  return requestJSON<AssetDecisionRecordDetail>(`/api/asset-decisions/records/${encodeURIComponent(recordId)}`)
}

export function patchAssetDecisionRecord(recordId: string, input: PatchAssetDecisionRecordInput): Promise<AssetDecisionRecordDetail> {
  return patchJSONBody<AssetDecisionRecordDetail>(`/api/asset-decisions/records/${encodeURIComponent(recordId)}`, input)
}

function assetDecisionFilterQuery(filter?: AssetDecisionGroupListFilter) {
  return {
    view: filter?.view,
    renew_within_days: filter?.renew_within_days,
    provider_id: filter?.provider_id,
    vps_id: filter?.vps_id,
    country: filter?.country,
    region: filter?.region,
    city: filter?.city,
    scenario: filter?.scenario,
  }
}

export function getVPSArchiveReview(vpsId: string) {
  return requestJSON<ArchiveReview>(`/api/vps/${vpsId}/archive-review`)
}

export function archiveVPS(vpsId: string, input: ApplyArchiveInput): Promise<ArchiveReview> {
  return postAssetAction<ArchiveReview>(`/api/vps/${vpsId}/archive`, input)
}

export function restoreVPSFromArchive(vpsId: string, input: RestoreArchiveInput): Promise<VPSAssetRecord> {
  return postAssetAction<VPSAssetRecord>(`/api/vps/${vpsId}/restore-from-archive`, input)
}

export function startVPSMigration(vpsId: string, input: StartMigrationInput): Promise<LifecycleActionResult> {
  return postAssetAction<LifecycleActionResult>(`/api/vps/${vpsId}/start-migration`, input)
}

export function extendVPSValidity(vpsId: string, input: ExtendVPSValidityInput): Promise<LifecycleActionResult> {
  return postJSONBody<LifecycleActionResult>(`/api/vps/${vpsId}/extend-validity`, input)
}

export function getVPSTimeline(vpsId: string) {
  return requestJSON<VPSTimeline>(`/api/vps/${vpsId}/timeline`)
}

export function listVPSExperienceLogs(vpsId: string) {
  return requestJSON<VPSExperienceLogRecord[]>(`/api/vps/${vpsId}/experience-logs`)
}

export function createVPSExperienceLog(
  vpsId: string,
  input: CreateVPSExperienceLogInput,
  idempotencyKey: string,
): Promise<VPSExperienceLogRecord> {
  return requestJSON<VPSExperienceLogRecord>(
    `/api/vps/${vpsId}/experience-logs`,
    jsonBodyInit('POST', input, { 'Idempotency-Key': idempotencyKey }),
  )
}

export function listVPSServices(vpsId: string) {
  return requestJSON<AssetServiceRecord[]>(`/api/vps/${vpsId}/services`)
}

export function buildVPSServiceCreateBody(
  input: CreateAssetServiceInput,
): Omit<CreateAssetServiceInput, 'vps_id'> {
  return {
    ...(input.target_id === undefined ? {} : { target_id: input.target_id }),
    name: input.name,
    ...(input.service_type === undefined ? {} : { service_type: input.service_type }),
    ...(input.status === undefined ? {} : { status: input.status }),
    ...(input.url === undefined ? {} : { url: input.url }),
    ...(input.port === undefined ? {} : { port: input.port }),
    ...(input.labels === undefined ? {} : { labels: input.labels }),
    ...(input.note === undefined ? {} : { note: input.note }),
  }
}

export function createVPSService(
  vpsId: string,
  input: CreateAssetServiceInput,
  idempotencyKey: string,
): Promise<AssetServiceRecord> {
  const body = buildVPSServiceCreateBody(input)
  return requestJSON<AssetServiceRecord>(
    `/api/vps/${vpsId}/services`,
    jsonBodyInit('POST', body, { 'Idempotency-Key': idempotencyKey }),
  )
}

export function listVPSDomains(vpsId: string) {
  return requestJSON<AssetDomainRecord[]>(`/api/vps/${vpsId}/domains`)
}

export function buildVPSDomainCreateBody(
  input: CreateAssetDomainInput,
): Omit<CreateAssetDomainInput, 'vps_id'> {
  return {
    ...(input.service_id === undefined ? {} : { service_id: input.service_id }),
    ...(input.target_id === undefined ? {} : { target_id: input.target_id }),
    domain_name: input.domain_name,
    ...(input.purpose === undefined ? {} : { purpose: input.purpose }),
    ...(input.status === undefined ? {} : { status: input.status }),
    ...(input.registrar === undefined ? {} : { registrar: input.registrar }),
    ...(input.expires_at === undefined ? {} : { expires_at: input.expires_at }),
    ...(input.auto_renew === undefined ? {} : { auto_renew: input.auto_renew }),
    ...(input.https_enabled === undefined ? {} : { https_enabled: input.https_enabled }),
    ...(input.labels === undefined ? {} : { labels: input.labels }),
    ...(input.note === undefined ? {} : { note: input.note }),
  }
}

export function createVPSDomain(
  vpsId: string,
  input: CreateAssetDomainInput,
  idempotencyKey: string,
): Promise<AssetDomainRecord> {
  const body = buildVPSDomainCreateBody(input)
  return requestJSON<AssetDomainRecord>(
    `/api/vps/${vpsId}/domains`,
    jsonBodyInit('POST', body, { 'Idempotency-Key': idempotencyKey }),
  )
}

export function listVPSMonitoringInstances(vpsId: string, scope: 'current' | 'retired' | 'all' = 'current') {
  return requestJSON<VPSMonitoringInstanceSummary[]>(`/api/vps/${vpsId}/monitoring-instances?scope=${scope}`)
}

export function createVPSMonitoringInstance(
  vpsId: string,
  input: CreateVPSMonitoringInstanceInput,
  idempotencyKey: string,
): Promise<CreateVPSMonitoringInstanceResponse> {
  return requestJSON<CreateVPSMonitoringInstanceResponse>(
    `/api/vps/${vpsId}/monitoring-instances`,
    jsonBodyInit('POST', input, { 'Idempotency-Key': idempotencyKey }),
  )
}

export function listVPSForMonitoringInstance(monitoringInstanceId: string) {
  return requestJSON<VPSSummary[]>(`/api/monitoring-instances/${monitoringInstanceId}/vps`)
}

export function listTargetAssetContexts() {
  return requestJSON<AssetContextForTarget[]>('/api/asset-context/targets').then((contexts) =>
    Array.isArray(contexts) ? contexts : [],
  )
}

export function listSubscriptions(filter?: SubscriptionListFilter) {
  return requestJSON<SubscriptionRecord[]>(
    withQuery('/api/subscriptions', {
      vps_id: filter?.vps_id,
      status: filter?.status,
      renew_before: filter?.renew_before,
      renew_after: filter?.renew_after,
      renew_within_days: filter?.renew_within_days,
      currency: filter?.currency,
      provider_id: filter?.provider_id,
      budget_status: filter?.budget_status,
      auto_renew: filter?.auto_renew == null ? undefined : String(filter.auto_renew),
      payment_method: filter?.payment_method,
      label: filter?.label,
      renewal_decision: filter?.renewal_decision,
      sort: filter?.sort,
      order: filter?.order,
      asset_scope: filter?.asset_scope,
    }),
  )
}

export function getSubscriptionOverview() {
  return requestJSON<SubscriptionOverview>('/api/subscriptions/overview')
}

export function getSubscriptionStatistics(window: 'month' | 'quarter' | 'year' = 'month') {
  return requestJSON<SubscriptionStatistics>(withQuery('/api/subscriptions/statistics', { window }))
}

export function getSubscriptionCostSettings() {
  return requestJSON<SubscriptionCostSettings>('/api/subscriptions/settings')
}

export function updateSubscriptionCostSettings(input: SubscriptionCostSettingsUpdateInput) {
  return requestJSON<SubscriptionCostSettings>('/api/subscriptions/settings', jsonBodyInit('PUT', input))
}

export function getSubscriptionExchangeRateStatus(signal?: AbortSignal) {
  return requestJSON<ExchangeRateStatusSnapshot>(
    '/api/subscriptions/exchange-rates/status',
    signal ? { signal } : undefined,
  )
}

export function refreshSubscriptionExchangeRates(signal?: AbortSignal) {
  return requestJSON<ExchangeRateStatusSnapshot>('/api/subscriptions/exchange-rates/refresh', {
    method: 'POST',
    ...(signal ? { signal } : {}),
  })
}

export function listSubscriptionBudgets(filter?: { scope_type?: string; scope_id?: string; enabled?: boolean | null }) {
  return requestJSON<SubscriptionBudgetRecord[]>(
    withQuery('/api/subscription-budgets', {
      scope_type: filter?.scope_type,
      scope_id: filter?.scope_id,
      enabled: filter?.enabled == null ? undefined : String(filter.enabled),
    }),
  )
}

export function createSubscriptionBudget(input: CreateSubscriptionBudgetInput) {
  return postJSONBody<SubscriptionBudgetRecord>('/api/subscription-budgets', input)
}

export function updateSubscriptionBudget(input: PatchSubscriptionBudgetInput) {
  return patchJSONBody<SubscriptionBudgetRecord>('/api/subscription-budgets', input)
}

export function listSubscriptionMonthlyBudgets() {
  return requestJSON<SubscriptionMonthlyBudgetRecord[]>('/api/subscription-monthly-budgets')
}

export function upsertSubscriptionMonthlyBudget(month: string, input: UpsertSubscriptionMonthlyBudgetInput) {
  const normalizedMonth = month.trim().slice(0, 7)
  return requestJSON<SubscriptionMonthlyBudgetRecord>(
    `/api/subscription-monthly-budgets/${encodeURIComponent(normalizedMonth)}`,
    jsonBodyInit('PUT', input),
  )
}

export function bulkUpsertSubscriptionMonthlyBudgets(input: BulkUpsertSubscriptionMonthlyBudgetInput) {
  return postJSONBody<BulkUpsertSubscriptionMonthlyBudgetResult>('/api/subscription-monthly-budgets/bulk', input)
}

export function createSubscription(
  input: CreateSubscriptionInput,
  idempotencyKey: string,
): Promise<SubscriptionRecord> {
  return requestJSON<SubscriptionRecord>(
    '/api/subscriptions',
    jsonBodyInit('POST', input, { 'Idempotency-Key': idempotencyKey }),
  )
}

export function createVPSSubscription(
  vpsId: string,
  input: CreateVPSSubscriptionInput,
  idempotencyKey: string,
): Promise<SubscriptionRecord> {
  return requestJSON<SubscriptionRecord>(
    `/api/vps/${vpsId}/subscriptions`,
    jsonBodyInit('POST', input, { 'Idempotency-Key': idempotencyKey }),
  )
}

export function getSubscription(subscriptionId: string) {
  return requestJSON<SubscriptionRecord>(`/api/subscriptions/${subscriptionId}`)
}

export function updateSubscription(subscriptionId: string, input: UpdateSubscriptionInput): Promise<SubscriptionRecord> {
  return patchJSONBody<SubscriptionRecord>(`/api/subscriptions/${subscriptionId}`, input)
}

export function listVPSAssociations(vpsId: string, kind: 'service' | 'domain') {
  return requestJSON<VPSAssociationRecord[]>(`/api/vps/${encodeURIComponent(vpsId)}/${kind}-associations`)
}
export function linkVPSAssociation(vpsId: string, kind: 'service' | 'domain', input: { object_id: string; address: string; port?: number; target_id?: string; service_id?: string }) {
  return postAssetAction<VPSAssociationRecord>(`/api/vps/${encodeURIComponent(vpsId)}/${kind}-associations`, input)
}
export function endVPSAssociation(vpsId: string, kind: 'service' | 'domain', id: string, reason: string) {
  return requestJSON<VPSAssociationRecord>(`/api/vps/${encodeURIComponent(vpsId)}/${kind}-associations/${encodeURIComponent(id)}/end`, jsonBodyInit('PATCH', { reason }))
}
export function listVPSFollowups(vpsId: string) {
  return requestJSON<VPSFollowupRecord[]>(`/api/vps/${encodeURIComponent(vpsId)}/followups`)
}
export function createVPSFollowup(vpsId: string, input: { kind: string; summary: string; details: Record<string, unknown> }) {
  return postAssetAction<VPSFollowupRecord>(`/api/vps/${encodeURIComponent(vpsId)}/followups`, input)
}
export function resolveVPSFollowup(vpsId: string, id: string, status: 'resolved' | 'ignored', reason: string) {
  return requestJSON<VPSFollowupRecord>(`/api/vps/${encodeURIComponent(vpsId)}/followups/${encodeURIComponent(id)}`, jsonBodyInit('PATCH', { status, reason }))
}
