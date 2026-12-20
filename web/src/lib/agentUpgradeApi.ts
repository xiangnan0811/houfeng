import { ApiError, jsonBodyInit, requestJSON, withQuery } from './apiRequest'
import allowlistedApiError from './apiError'

export const AGENT_UPGRADE_BATCH_STATES = ['running', 'paused', 'failed', 'cancelled', 'succeeded'] as const
export const AGENT_UPGRADE_TARGET_STATES = [
  'pending',
  'authorized',
  'issued',
  'installed',
  'uncertain',
  'succeeded',
  'failed',
  'cancelled',
] as const

export type AgentUpgradeBatchState = (typeof AGENT_UPGRADE_BATCH_STATES)[number]
export type AgentUpgradeTargetState = (typeof AGENT_UPGRADE_TARGET_STATES)[number]
export type AgentUpgradeBatchAction = 'pause' | 'resume' | 'cancel' | 'release_wave'
export type AgentUpgradeTargetAction = 'retry' | 'rollback'
export type AgentUpgradeAction = AgentUpgradeBatchAction | AgentUpgradeTargetAction

export type AgentUpgradeAsset = { sha256: string; size: number }

export type AgentUpgradeRelease = {
  version: string
  revision: number
  queue_format: number
  compatibility: number
  min_updater: number
  assets: Partial<Record<'amd64' | 'arm64', AgentUpgradeAsset>>
}

export type AgentUpgradeReleases = {
  center_public_key: string
  releases: AgentUpgradeRelease[]
}

export type AgentUpgradeSelection = {
  instance_ids: string[]
  version: string
  canary_ids: string[]
  wave_size: number
}

export type AgentUpgradePreviewTarget = {
  instance_id: string
  name: string
  current_version: string
  arch: string
  target_digest: string
  rollback_version: string
  eligible: boolean
  reason: string
  wave: number
}

export type AgentUpgradePreview = {
  digest: string
  version: string
  canary_ids: string[]
  wave_size: number
  targets: AgentUpgradePreviewTarget[]
}

/**
 * Center decides which actions are available at this revision. `allowed_actions`
 * missing means the UI offers nothing; `action_reasons` explains blocked actions
 * with Center reason codes.
 */
export type AgentUpgradeActionAuthority = {
  allowed_actions: string[] | null
  action_requires_reason: string[]
  action_reasons: Record<string, string>
}

type AgentUpgradeAttempt = {
  id: string
  state: string
  outcome: string
  created_at: string
  completed_at: string | null
  live_sequence: number | null
  batch_sequence: number | null
  sampled_version: string
  reported_version: string
}

export type AgentUpgradeBatchTarget = AgentUpgradeActionAuthority & {
  instance_id: string
  name: string
  current_version: string
  /** Last version the host itself verifiably reported; "" when none. */
  observed_version: string
  arch: string
  target_digest: string
  rollback_version: string
  wave: number
  /** Server string; unknown future values are rendered verbatim and never treated as terminal. */
  state: string
  reason: string
  attempt_id: string
  /** Sequences belong to `attempt_id` only and are absent before an attempt reports. */
  live_sequence: number | null
  batch_sequence: number | null
  confirmed_at: string | null
  attempts: AgentUpgradeAttempt[]
  attempts_truncated: boolean
}

export type AgentUpgradeAudit = {
  at: string
  actor: string
  action: string
  instance_id?: string
  reason?: string
  attempt_id?: string
}

export type AgentUpgradeBatch = AgentUpgradeActionAuthority & {
  id: string
  version: string
  state: string
  revision: number
  wave: number
  wave_size: number
  created_at: string | null
  /** Source batch of an explicit rollback; "" for an ordinary rollout. */
  rollback_source_id: string
  targets: AgentUpgradeBatchTarget[]
  audit: AgentUpgradeAudit[]
}

export type AgentUpgradeActionInput = {
  action: AgentUpgradeAction
  revision: number
  instance_id?: string
  reason?: string
}

/** Fail-closed classification of every upgrade API failure the operator can act on. */
export type AgentUpgradeFailureKind =
  | 'unavailable'
  | 'forbidden'
  | 'catalog'
  | 'conflict'
  | 'not_found'
  | 'invalid'
  | 'network'
  | 'malformed'
  | 'other'

export type AgentUpgradeFailure = { kind: AgentUpgradeFailureKind; message: string }

export class AgentUpgradeResponseError extends Error {
  constructor(message: string) {
    super(message)
    this.name = 'AgentUpgradeResponseError'
  }
}

const BASE = '/api/agent-upgrades'
const VERSION_PATTERN = /^v\d+\.\d+\.\d+$/

export function isAgentUpgradeVersion(value: string): boolean {
  return VERSION_PATTERN.test(value)
}

function record(value: unknown, label: string): Record<string, unknown> {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) {
    throw new AgentUpgradeResponseError(`${label} 响应格式无效`)
  }
  return value as Record<string, unknown>
}

function text(value: unknown, label: string, optional = false): string {
  if (typeof value === 'string') return value
  if (optional && (value === undefined || value === null)) return ''
  throw new AgentUpgradeResponseError(`${label} 缺少文本字段`)
}

function integer(value: unknown, label: string): number {
  if (typeof value === 'number' && Number.isInteger(value)) return value
  throw new AgentUpgradeResponseError(`${label} 缺少整数字段`)
}

function optionalInteger(value: unknown, label: string): number | null {
  if (value === undefined || value === null) return null
  return integer(value, label)
}

function list(value: unknown, label: string): unknown[] {
  if (value === undefined || value === null) return []
  if (!Array.isArray(value)) throw new AgentUpgradeResponseError(`${label} 不是列表`)
  return value
}

function stringList(value: unknown, label: string): string[] {
  return list(value, label).map((item) => text(item, label))
}

function decodeActionAuthority(item: Record<string, unknown>, label: string): AgentUpgradeActionAuthority {
  const reasons: Record<string, string> = {}
  if (item.action_reasons !== undefined && item.action_reasons !== null) {
    for (const [action, reason] of Object.entries(record(item.action_reasons, `${label} action_reasons`))) {
      reasons[action] = text(reason, 'action_reasons')
    }
  }
  return {
    allowed_actions: item.allowed_actions === undefined || item.allowed_actions === null
      ? null
      : stringList(item.allowed_actions, 'allowed_actions'),
    action_requires_reason: stringList(item.action_requires_reason, 'action_requires_reason'),
    action_reasons: reasons,
  }
}

function decodeRelease(value: unknown): AgentUpgradeRelease {
  const item = record(value, '版本')
  const assets: AgentUpgradeRelease['assets'] = {}
  const rawAssets = item.assets === undefined || item.assets === null ? {} : record(item.assets, '版本资产')
  for (const arch of ['amd64', 'arm64'] as const) {
    if (rawAssets[arch] === undefined || rawAssets[arch] === null) continue
    const asset = record(rawAssets[arch], '版本资产')
    assets[arch] = { sha256: text(asset.sha256, 'sha256'), size: integer(asset.size, 'size') }
  }
  const version = text(item.version, '版本')
  if (!isAgentUpgradeVersion(version)) throw new AgentUpgradeResponseError(`版本号无效：${version}`)
  return {
    version,
    revision: integer(item.revision, 'revision'),
    queue_format: integer(item.queue_format, 'queue_format'),
    compatibility: integer(item.compatibility, 'compatibility'),
    min_updater: integer(item.min_updater, 'min_updater'),
    assets,
  }
}

export function decodeAgentUpgradeReleases(value: unknown): AgentUpgradeReleases {
  const body = record(value, '版本列表')
  return {
    center_public_key: text(body.center_public_key, 'center_public_key', true),
    releases: list(body.releases, '版本列表').map(decodeRelease),
  }
}

function decodePreviewTarget(value: unknown): AgentUpgradePreviewTarget {
  const item = record(value, '预览主机')
  return {
    instance_id: text(item.instance_id, 'instance_id'),
    name: text(item.name, 'name', true),
    current_version: text(item.current_version, 'current_version', true),
    arch: text(item.arch, 'arch', true),
    target_digest: text(item.target_digest, 'target_digest', true),
    rollback_version: text(item.rollback_version, 'rollback_version', true),
    eligible: item.eligible === true,
    reason: text(item.reason, 'reason', true),
    wave: integer(item.wave, 'wave'),
  }
}

export function decodeAgentUpgradePreview(value: unknown): AgentUpgradePreview {
  const body = record(value, '升级预览')
  const digest = text(body.digest, 'digest')
  if (!digest) throw new AgentUpgradeResponseError('升级预览缺少摘要')
  return {
    digest,
    version: text(body.version, 'version'),
    canary_ids: stringList(body.canary_ids, 'canary_ids'),
    wave_size: integer(body.wave_size, 'wave_size'),
    targets: list(body.targets, '预览主机').map(decodePreviewTarget),
  }
}

function decodeAttempt(value: unknown): AgentUpgradeAttempt {
  const item = record(value, '升级尝试')
  const evidence = item.evidence == null ? {} : record(item.evidence, '尝试证据')
  return {
    id: text(item.id, 'attempt id'),
    state: text(item.state, 'attempt state'),
    outcome: text(item.outcome, 'outcome', true),
    created_at: text(item.created_at, 'attempt created_at'),
    completed_at: text(item.completed_at, 'completed_at', true) || null,
    live_sequence: optionalInteger(evidence.live_sequence, 'live_sequence'),
    batch_sequence: optionalInteger(evidence.batch_sequence, 'batch_sequence'),
    sampled_version: evidence.recorded_sample === true ? text(evidence.sample_version, 'sample_version', true) : '',
    reported_version: text(evidence.report_version, 'report_version', true),
  }
}

function decodeBatchTarget(value: unknown): AgentUpgradeBatchTarget {
  const item = record(value, '批次主机')
  return {
    instance_id: text(item.instance_id, 'instance_id'),
    name: text(item.name, 'name', true),
    current_version: text(item.current_version, 'current_version', true),
    observed_version: text(item.observed_version, 'observed_version', true),
    arch: text(item.arch, 'arch', true),
    target_digest: text(item.target_digest, 'target_digest', true),
    rollback_version: text(item.rollback_version, 'rollback_version', true),
    wave: integer(item.wave, 'wave'),
    state: text(item.state, 'state'),
    reason: text(item.reason, 'reason', true),
    attempt_id: text(item.attempt_id, 'attempt_id', true),
    live_sequence: optionalInteger(item.live_sequence, 'live_sequence'),
    batch_sequence: optionalInteger(item.batch_sequence, 'batch_sequence'),
    confirmed_at: item.confirmed_at === undefined || item.confirmed_at === null ? null : text(item.confirmed_at, 'confirmed_at'),
    attempts: list(item.attempts, '升级尝试').map(decodeAttempt),
    attempts_truncated: item.attempts_truncated === true,
    ...decodeActionAuthority(item, '批次主机'),
  }
}

function decodeAudit(value: unknown): AgentUpgradeAudit {
  const item = record(value, '审计')
  const instanceId = text(item.instance_id, 'instance_id', true)
  const reason = text(item.reason, 'reason', true)
  const attemptId = text(item.attempt_id, 'attempt_id', true)
  return {
    at: text(item.at, 'at'),
    actor: text(item.actor, 'actor', true),
    action: text(item.action, 'action'),
    ...(instanceId ? { instance_id: instanceId } : {}),
    ...(reason ? { reason } : {}),
    ...(attemptId ? { attempt_id: attemptId } : {}),
  }
}

export function decodeAgentUpgradeBatch(value: unknown): AgentUpgradeBatch {
  const body = record(value, '升级批次')
  const id = text(body.id, 'id')
  if (!id) throw new AgentUpgradeResponseError('升级批次缺少 ID')
  const createdAt = text(body.created_at, 'created_at', true)
  return {
    id,
    version: text(body.version, 'version'),
    state: text(body.state, 'state'),
    revision: integer(body.revision, 'revision'),
    wave: integer(body.wave, 'wave'),
    wave_size: integer(body.wave_size, 'wave_size'),
    created_at: createdAt || null,
    rollback_source_id: text(body.rollback_source_id, 'rollback_source_id', true),
    targets: list(body.targets, '批次主机').map(decodeBatchTarget),
    audit: list(body.audit, '审计').map(decodeAudit),
    ...decodeActionAuthority(body, '升级批次'),
  }
}

function decodeJSON<T>(decode: (value: unknown) => T) {
  return (rawBody: string): T => {
    let parsed: unknown
    try {
      parsed = JSON.parse(rawBody)
    } catch {
      throw new AgentUpgradeResponseError('响应不是有效 JSON')
    }
    return decode(parsed)
  }
}

/** One-time host command that prepares an already-bound instance for online upgrades; the command carries a short-lived grant. */
export type AgentUpgradeSetupCommand = {
  command: string
  expires_at: string
  /** Release-source revision the command was built from; null when an older Center omits it. */
  release_source_revision: number | null
}

function decodeSetupCommand(value: unknown): AgentUpgradeSetupCommand {
  const item = record(value, '准备命令')
  const command = text(item.command, 'command')
  if (!command.trim()) throw new AgentUpgradeResponseError('准备命令为空')
  const expiresAt = text(item.expires_at, 'expires_at')
  if (!Number.isFinite(Date.parse(expiresAt))) throw new AgentUpgradeResponseError('expires_at 不是有效时间')
  return { command, expires_at: expiresAt, release_source_revision: optionalInteger(item.release_source_revision, 'release_source_revision') }
}

export function issueAgentUpgradeSetupCommand(instanceId: string): Promise<AgentUpgradeSetupCommand> {
  return requestJSON(
    `${BASE}/hosts/${encodeURIComponent(instanceId)}/setup-command`,
    { method: 'POST' },
    allowlistedApiError,
    decodeJSON(decodeSetupCommand),
  )
}

export const AGENT_RELEASE_SOURCE_MODES = ['direct', 'center', 'proxy'] as const
export type AgentReleaseSourceMode = (typeof AGENT_RELEASE_SOURCE_MODES)[number]

/** Where a host downloads verified release assets: GitHub directly, through Center's cache, or an HTTPS mirror. */
export type AgentReleaseSource = { mode: 'direct' } | { mode: 'center' } | { mode: 'proxy'; proxy: string }

export type AgentReleaseSourceCapability = 'unknown' | 'direct_only' | 'supported'
export type AgentReleaseSourceObserved = '' | 'center' | 'direct' | 'proxy' | 'local'

export type AgentReleaseSourceCache = {
  /** false: Center cannot read its cache directory, so `bytes` is not a measurement. null: not reported. */
  available: boolean | null
  bytes: number
  limit_bytes: number
  hits: number
  misses: number
  /** Center error code; '' when the last cache operation succeeded. */
  last_error: string
}

/** One saved policy event; `policy` null is a host override cleared back to inheritance. */
export type AgentReleaseSourceHistoryEntry = {
  revision: number
  actor: string
  at: string
  policy: AgentReleaseSource | null
}

/**
 * Saved release-source policy for Center (global) or one host. Revision 0 means Center has
 * no policy event at all: hosts keep their own local selection and new commands fall back to
 * direct. `policy` null at a later revision is a host inheriting the global policy. Observation
 * is the host's own report, not the policy.
 */
export type AgentReleaseSourceState = {
  revision: number
  policy: AgentReleaseSource | null
  effective: AgentReleaseSource
  capability: AgentReleaseSourceCapability
  observed_source: AgentReleaseSourceObserved
  observed_at: string | null
  cache: AgentReleaseSourceCache
  /** Most recent policy events, newest first; empty when Center does not report them. */
  history: AgentReleaseSourceHistoryEntry[]
}

const SOURCE_CAPABILITIES: readonly AgentReleaseSourceCapability[] = ['unknown', 'direct_only', 'supported']
const SOURCE_OBSERVED: readonly AgentReleaseSourceObserved[] = ['', 'center', 'direct', 'proxy', 'local']

function oneOf<T extends string>(value: unknown, allowed: readonly T[], label: string): T {
  if (typeof value === 'string' && (allowed as readonly string[]).includes(value)) return value as T
  throw new AgentUpgradeResponseError(`${label} 取值无法识别`)
}

function nonNegative(value: unknown, label: string): number {
  const result = integer(value, label)
  if (result < 0) throw new AgentUpgradeResponseError(`${label} 不能为负数`)
  return result
}

function decodeReleaseSource(value: unknown, label: string): AgentReleaseSource {
  const item = record(value, label)
  const mode = oneOf(item.mode, AGENT_RELEASE_SOURCE_MODES, `${label} mode`)
  const proxy = text(item.proxy, `${label} proxy`, true)
  if (mode === 'proxy') {
    if (!proxy.startsWith('https://')) throw new AgentUpgradeResponseError(`${label} 代理地址不是 HTTPS`)
    return { mode, proxy }
  }
  if (proxy) throw new AgentUpgradeResponseError(`${label} 非代理模式不应携带代理地址`)
  return { mode }
}

export function decodeAgentReleaseSourceState(value: unknown): AgentReleaseSourceState {
  const body = record(value, '下载来源')
  const observedAt = body.observed_at === undefined || body.observed_at === null ? null : text(body.observed_at, 'observed_at')
  if (observedAt !== null && !Number.isFinite(Date.parse(observedAt))) {
    throw new AgentUpgradeResponseError('observed_at 不是有效时间')
  }
  const cache = record(body.cache, '缓存')
  if (cache.available !== undefined && cache.available !== null && typeof cache.available !== 'boolean') {
    throw new AgentUpgradeResponseError('cache.available 不是布尔值')
  }
  return {
    revision: nonNegative(body.revision, 'revision'),
    policy: body.policy === null ? null : decodeReleaseSource(body.policy, '已保存策略'),
    effective: decodeReleaseSource(body.effective, '生效策略'),
    capability: oneOf(body.capability, SOURCE_CAPABILITIES, 'capability'),
    observed_source: oneOf(body.observed_source, SOURCE_OBSERVED, 'observed_source'),
    observed_at: observedAt,
    cache: {
      available: typeof cache.available === 'boolean' ? cache.available : null,
      bytes: nonNegative(cache.bytes, 'cache.bytes'),
      limit_bytes: nonNegative(cache.limit_bytes, 'cache.limit_bytes'),
      hits: nonNegative(cache.hits, 'cache.hits'),
      misses: nonNegative(cache.misses, 'cache.misses'),
      last_error: text(cache.last_error, 'cache.last_error'),
    },
    history: list(body.history, '变更记录')
      .map((value) => {
        const entry = record(value, '变更记录')
        const at = text(entry.at, 'history at')
        if (!Number.isFinite(Date.parse(at))) throw new AgentUpgradeResponseError('history at 不是有效时间')
        return {
          revision: nonNegative(entry.revision, 'history revision'),
          actor: text(entry.actor, 'history actor', true),
          at,
          policy: entry.policy === null || entry.policy === undefined ? null : decodeReleaseSource(entry.policy, '历史策略'),
        }
      })
      .sort((left, right) => right.revision - left.revision),
  }
}

function releaseSourcePath(instanceId?: string): string {
  return instanceId
    ? `${BASE}/hosts/${encodeURIComponent(instanceId)}/release-source`
    : `${BASE}/release-source`
}

/** Reads the global policy, or one host's override and its observed source when `instanceId` is given. */
export function getAgentReleaseSource(instanceId?: string): Promise<AgentReleaseSourceState> {
  return requestJSON(releaseSourcePath(instanceId), undefined, allowlistedApiError, decodeJSON(decodeAgentReleaseSourceState))
}

/**
 * Saves a policy at the revision the operator saw. `policy` null clears a host override
 * (back to inheriting the global policy) and is never valid for the global scope.
 */
export function saveAgentReleaseSource(
  instanceId: string | undefined,
  revision: number,
  policy: AgentReleaseSource | null,
): Promise<AgentReleaseSourceState> {
  if (policy === null && !instanceId) throw new AgentUpgradeResponseError('全局下载来源不能清空')
  return requestJSON(
    releaseSourcePath(instanceId),
    jsonBodyInit('PUT', { revision, policy }),
    allowlistedApiError,
    decodeJSON(decodeAgentReleaseSourceState),
  )
}

export function getAgentUpgradeReleases(version?: string): Promise<AgentUpgradeReleases> {
  return requestJSON(
    withQuery(`${BASE}/releases`, { version }),
    undefined,
    allowlistedApiError,
    decodeJSON(decodeAgentUpgradeReleases),
  )
}

export function previewAgentUpgrade(selection: AgentUpgradeSelection): Promise<AgentUpgradePreview> {
  return requestJSON(
    `${BASE}/preview`,
    jsonBodyInit('POST', selection),
    allowlistedApiError,
    decodeJSON(decodeAgentUpgradePreview),
  )
}

export function createAgentUpgradeBatch(
  selection: AgentUpgradeSelection,
  previewDigest: string,
  idempotencyKey: string,
): Promise<AgentUpgradeBatch> {
  return requestJSON(
    `${BASE}/batches`,
    jsonBodyInit('POST', { ...selection, preview_digest: previewDigest }, { 'Idempotency-Key': idempotencyKey }),
    allowlistedApiError,
    decodeJSON(decodeAgentUpgradeBatch),
  )
}

export function listAgentUpgradeBatches(instanceId?: string): Promise<AgentUpgradeBatch[]> {
  return requestJSON(
    withQuery(`${BASE}/batches`, { instance_id: instanceId }),
    undefined,
    allowlistedApiError,
    decodeJSON((value) => list(record(value, '批次列表').batches, '批次列表').map(decodeAgentUpgradeBatch)),
  )
}

export function getAgentUpgradeBatch(batchId: string): Promise<AgentUpgradeBatch> {
  return requestJSON(
    `${BASE}/batches/${encodeURIComponent(batchId)}`,
    undefined,
    allowlistedApiError,
    decodeJSON(decodeAgentUpgradeBatch),
  )
}

export function postAgentUpgradeAction(
  batchId: string,
  input: AgentUpgradeActionInput,
  idempotencyKey: string,
): Promise<AgentUpgradeBatch> {
  return requestJSON(
    `${BASE}/batches/${encodeURIComponent(batchId)}/actions`,
    jsonBodyInit('POST', input, { 'Idempotency-Key': idempotencyKey }),
    allowlistedApiError,
    decodeJSON(decodeAgentUpgradeBatch),
  )
}

/**
 * Release-source reads and saves: a 409 always means the policy revision moved under the operator.
 * `attempted` is the mode being saved, so a rejection explains the field the operator actually chose.
 */
export function classifyAgentReleaseSourceError(
  error: unknown,
  scope: 'global' | 'host',
  attempted?: AgentReleaseSourceMode | 'inherit',
): AgentUpgradeFailure {
  if (error instanceof ApiError && error.code === 'upgrade_setup_https_required') {
    return {
      kind: 'invalid',
      message: 'Center 公开地址不是 HTTPS，主机不能经 Center 下载，未保存。请改用直连或 HTTPS 代理，或先为 Center 配置 HTTPS 公开地址。',
    }
  }
  if (error instanceof ApiError && error.code !== 'release_lookup_failed' && error.code !== 'upgrade_unavailable') {
    if (error.status === 409) {
      return { kind: 'conflict', message: '下载来源已在别处修改（修订已变化），本次未保存。请读取最新策略后再确认。' }
    }
    if (error.status === 404) {
      return {
        kind: 'not_found',
        message: scope === 'host' ? '监控实例不存在，无法读取下载来源。' : '当前 Center 不提供下载来源策略。',
      }
    }
    if (error.status === 400) {
      return {
        kind: 'invalid',
        message: attempted === 'proxy'
          ? 'Center 未接受该代理地址，未保存。代理须为 https:// 开头，不含账号、查询参数、片段或 github.com 路径段。'
          : 'Center 未接受该下载来源，未保存。请重新读取后再试。',
      }
    }
  }
  if (error instanceof TypeError) {
    return { kind: 'network', message: '网络请求未完成，无法确认是否已保存。请读取最新策略后再判断。' }
  }
  return classifyAgentUpgradeError(error)
}

export function classifyAgentUpgradeError(error: unknown): AgentUpgradeFailure {
  if (error instanceof ApiError) {
    const detail = error.message && !/^Request failed: \d+$/.test(error.message) ? error.message : ''
    if (error.code === 'release_lookup_failed') {
      return { kind: 'catalog', message: 'Center 暂时无法读取或校验发布信息，未改变任何升级状态。可稍后重试，或按版本号查询。' }
    }
    if (error.status === 503 || error.code === 'upgrade_unavailable') {
      return { kind: 'unavailable', message: 'Center 未启用 Agent 升级（未配置签名密钥或服务不可用），不会创建或推进任何升级。' }
    }
    if (error.status === 403 || error.code === 'upgrade_forbidden') {
      return { kind: 'forbidden', message: '当前账号没有 Agent 升级权限。' }
    }
    if (error.status === 409 || error.code === 'upgrade_conflict') {
      return {
        kind: 'conflict',
        message: `批次或预览已变化，或另一请求仍在处理。已停止本次提交，请以最新读取结果重新确认。${detail ? `（${detail}）` : ''}`,
      }
    }
    if (error.status === 404 || error.code === 'upgrade_not_found') {
      return { kind: 'not_found', message: '升级批次或主机不存在。' }
    }
    if (error.status === 400 || error.code === 'invalid_request') {
      return { kind: 'invalid', message: detail ? `请求无效：${detail}` : '请求无效。' }
    }
    return { kind: 'other', message: detail || `请求失败（HTTP ${error.status}）` }
  }
  if (error instanceof AgentUpgradeResponseError) {
    return { kind: 'malformed', message: `Center 返回的升级数据无法识别，已按不可用处理：${error.message}` }
  }
  if (error instanceof TypeError) {
    return { kind: 'network', message: '网络请求未完成，结果未知。重试会沿用同一请求键，不会重复创建意图。' }
  }
  return { kind: 'other', message: error instanceof Error ? error.message : '请求失败' }
}
