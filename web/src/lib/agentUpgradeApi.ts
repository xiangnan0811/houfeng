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
const HOST_KEY_PATTERN = /^[A-Za-z0-9_-]{43}$/

export function isAgentUpgradeVersion(value: string): boolean {
  return VERSION_PATTERN.test(value)
}

/** Raw-URL base64 of a 32-byte Ed25519 public key: 43 unpadded characters whose final symbol carries no stray bits. */
export function isAgentUpgradeHostKey(value: string): boolean {
  if (!HOST_KEY_PATTERN.test(value)) return false
  const last = value.charCodeAt(value.length - 1)
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_'
  const index = alphabet.indexOf(String.fromCharCode(last))
  return index >= 0 && (index & 0b11) === 0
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

/** Center signing public key, readable even when no GitHub release can be verified. */
export function getAgentUpgradeCenterKey(): Promise<{ center_public_key: string }> {
  return requestJSON(
    `${BASE}/center-key`,
    undefined,
    allowlistedApiError,
    decodeJSON((value) => ({ center_public_key: text(record(value, 'Center 公钥').center_public_key, 'center_public_key') })),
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

export function registerAgentUpgradeHostKey(instanceId: string, publicKey: string): Promise<{ center_public_key: string }> {
  return requestJSON(
    `${BASE}/hosts/${encodeURIComponent(instanceId)}`,
    jsonBodyInit('PUT', { public_key: publicKey }),
    allowlistedApiError,
    decodeJSON((value) => ({ center_public_key: text(record(value, '主机登记').center_public_key, 'center_public_key') })),
  )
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
