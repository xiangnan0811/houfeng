import { ApiError, jsonBodyInit, requestJSON, withQuery } from './apiRequest'
import type {
  RecordTrashActivationInput,
  RecordTrashItem,
  RecordTrashPolicyState,
  RecordTrashPolicyStatus,
  RecordTrashPolicyUpdateInput,
  RecordTrashRecordRetention,
} from './types'

const POLICY_PATH = '/api/settings/record-trash'
const ACTIVATION_PATH = '/api/settings/record-trash/activation'
const ITEMS_PATH = '/api/settings/record-trash/items'
const STATES: Record<RecordTrashPolicyState, true> = { disabled: true, active: true, blocked: true, unavailable: true }

/** 十进制 MB：1 MB = 1,000,000 bytes。 */
export const RECORD_TRASH_BYTES_PER_MB = 1_000_000
export const RECORD_TRASH_RETENTION_DAYS_MIN = 1
export const RECORD_TRASH_RETENTION_DAYS_MAX = 36_500
export const RECORD_TRASH_CAPACITY_MB_MIN = 1
export const RECORD_TRASH_CAPACITY_MB_MAX = 1_000_000_000

function malformed(): ApiError {
  return new ApiError(503, '回收站策略响应无效', { code: 'record_trash_malformed' })
}

function readCount(value: unknown, min: number): number {
  if (typeof value !== 'number' || !Number.isSafeInteger(value) || value < min) throw malformed()
  return value
}

function readNullableCount(value: unknown): number | null {
  return value === null ? null : readCount(value, 0)
}

function readTime(value: unknown): string {
  if (typeof value !== 'string' || Number.isNaN(Date.parse(value))) throw malformed()
  return value
}

function readNullableTime(value: unknown): string | null {
  return value === null ? null : readTime(value)
}

function readBoolean(value: unknown): boolean {
  if (typeof value !== 'boolean') throw malformed()
  return value
}

function readText(value: unknown): string {
  if (typeof value !== 'string' || value === '') throw malformed()
  return value
}

function parseRecordRetention(raw: unknown): RecordTrashRecordRetention {
  if (typeof raw !== 'object' || raw === null || Array.isArray(raw)) throw malformed()
  const value = raw as Partial<Record<keyof RecordTrashRecordRetention, unknown>>
  return {
    trashed_at: readTime(value.trashed_at),
    protected: readBoolean(value.protected),
    expected_expiry_at: readNullableTime(value.expected_expiry_at),
    grace_until: readNullableTime(value.grace_until),
    overdue: readBoolean(value.overdue),
    earliest_cleanup_at: readNullableTime(value.earliest_cleanup_at),
  }
}

function parseRecordTrashItem(raw: unknown): RecordTrashItem {
  if (typeof raw !== 'object' || raw === null || Array.isArray(raw)) throw malformed()
  const value = raw as Partial<Record<keyof RecordTrashItem, unknown>>
  if (typeof value.title !== 'string') throw malformed()
  const item: RecordTrashItem = {
    record_id: readText(value.record_id),
    title: value.title,
    current_revision_id: readText(value.current_revision_id),
    lock_version: readCount(value.lock_version, 0),
    authorization_epoch: readCount(value.authorization_epoch, 0),
    trashed_at: readTime(value.trashed_at),
    logical_bytes: readCount(value.logical_bytes, 0),
    protected: readBoolean(value.protected),
    overdue: readBoolean(value.overdue),
    grace_until: readNullableTime(value.grace_until),
    earliest_cleanup_at: readNullableTime(value.earliest_cleanup_at),
    suggested: readBoolean(value.suggested),
  }
  // 受保护记录永远不能被建议处理；服务端违背这一点时整体拒绝，而不是悄悄放进待删列表。
  if (item.protected && item.suggested) throw malformed()
  return item
}

/** 严格解析回收站清单；重复记录或任一行无效时整体拒绝。 */
export function parseRecordTrashItems(raw: unknown): RecordTrashItem[] {
  if (typeof raw !== 'object' || raw === null || !('items' in raw) || !Array.isArray(raw.items)) throw malformed()
  const parsed = raw.items.map(parseRecordTrashItem)
  if (new Set(parsed.map((item) => item.record_id)).size !== parsed.length) throw malformed()
  return parsed
}

/** 严格解析：未知状态、类型错误或容量不是整 MB 时整体拒绝，不展示猜测的数据。 */
export function parseRecordTrashPolicyStatus(raw: unknown): RecordTrashPolicyStatus {
  if (typeof raw !== 'object' || raw === null || Array.isArray(raw)) throw malformed()
  const value = raw as Partial<Record<keyof RecordTrashPolicyStatus, unknown>>
  if (typeof value.status !== 'string' || !Object.hasOwn(STATES, value.status)) throw malformed()
  const capacity = readCount(value.capacity_bytes, RECORD_TRASH_BYTES_PER_MB)
  if (capacity % RECORD_TRASH_BYTES_PER_MB !== 0) throw malformed()
  const status: RecordTrashPolicyStatus = {
    version: readCount(value.version, 0),
    retention_days: readCount(value.retention_days, RECORD_TRASH_RETENTION_DAYS_MIN),
    capacity_bytes: capacity,
    status: value.status as RecordTrashPolicyState,
    first_enabled_at: readNullableTime(value.first_enabled_at),
    managed_bytes: readNullableCount(value.managed_bytes),
    protected_bytes: readNullableCount(value.protected_bytes),
    total_bytes: readNullableCount(value.total_bytes),
    protected_count: readNullableCount(value.protected_count),
    pending_count: readNullableCount(value.pending_count),
    physical_released_bytes: readNullableCount(value.physical_released_bytes),
    next_expiry_at: readNullableTime(value.next_expiry_at),
    supported: readBoolean(value.supported),
    enabled: readBoolean(value.enabled),
    enabled_at: readNullableTime(value.enabled_at),
    observed_at: readNullableTime(value.observed_at),
    earliest_cleanup_at: readNullableTime(value.earliest_cleanup_at),
    attention_cleanup_at: readNullableTime(value.attention_cleanup_at),
    total_count: readNullableCount(value.total_count),
    overdue_count: readNullableCount(value.overdue_count),
    over_capacity_bytes: readNullableCount(value.over_capacity_bytes),
    grace_count: readNullableCount(value.grace_count),
    attention_count: readNullableCount(value.attention_count),
  }
  // 未启用时不会运行，active 必须对应已启用。
  if (status.status === 'active' && !status.enabled) throw malformed()
  if (value.record !== undefined && value.record !== null) status.record = parseRecordRetention(value.record)
  return status
}

/** 读取策略与统计；带 recordId 时服务端按当前记录授权决定是否附带单条保留详情。 */
export function getRecordTrashPolicy(options: { recordId?: string; signal?: AbortSignal } = {}): Promise<RecordTrashPolicyStatus> {
  const init: RequestInit = { method: 'GET', ...(options.signal ? { signal: options.signal } : {}) }
  return requestJSON<unknown>(withQuery(POLICY_PATH, { record_id: options.recordId }), init)
    .then(parseRecordTrashPolicyStatus)
}

/** 以读取到的 version 做 CAS；过期版本返回 409。 */
export function updateRecordTrashPolicy(input: RecordTrashPolicyUpdateInput, signal?: AbortSignal): Promise<RecordTrashPolicyStatus> {
  const body: RecordTrashPolicyUpdateInput = {
    version: input.version,
    retention_days: input.retention_days,
    capacity_bytes: input.capacity_bytes,
  }
  const init = jsonBodyInit('PUT', body)
  return requestJSON<unknown>(POLICY_PATH, signal ? { ...init, signal } : init).then(parseRecordTrashPolicyStatus)
}

/**
 * 切换自动清理。启用时 acknowledged 表示用户已看过回收站当前的到期/超容量情况；
 * 版本过期或服务端看到用户未确认的新边界时返回 409，调用方应重读后重新决定。
 */
export function setRecordTrashActivation(input: RecordTrashActivationInput, signal?: AbortSignal): Promise<RecordTrashPolicyStatus> {
  const body: RecordTrashActivationInput = {
    version: input.version,
    enabled: input.enabled,
    acknowledged: input.acknowledged,
  }
  const init = jsonBodyInit('PUT', body)
  return requestJSON<unknown>(ACTIVATION_PATH, signal ? { ...init, signal } : init).then(parseRecordTrashPolicyStatus)
}

/** 读取当前账号有权查看的全部回收站记录（不分页），由界面在本地筛选、排序与分页。 */
export function listRecordTrashItems(signal?: AbortSignal): Promise<RecordTrashItem[]> {
  return requestJSON<unknown>(ITEMS_PATH, { method: 'GET', ...(signal ? { signal } : {}) }).then(parseRecordTrashItems)
}

export type RecordTrashPolicyAction = 'read' | 'save' | 'activate' | 'items'

const FALLBACK_MESSAGES: Record<RecordTrashPolicyAction, string> = {
  read: '回收站策略暂时无法读取。',
  save: '保存回收站规则失败，请重试。',
  activate: '切换自动清理失败，请重试。',
  items: '回收站记录暂时无法读取。',
}

/**
 * 切换请求失败后结果是否不确定：响应丢失、网关或服务端错误、响应无效都可能发生在提交之后，
 * 只有服务端明确拒绝（4xx）才能确认未生效。不确定时必须重读已保存的状态，不能把开关当作仍为旧值。
 * 响应无效同样按 503 处理（见 malformed）。
 */
export function recordTrashActivationOutcomeUnknown(error: unknown): boolean {
  return !(error instanceof ApiError) || error.status >= 500
}

/** 只显示固定中文文案，不回显服务端原始错误。 */
export function recordTrashPolicyErrorMessage(error: unknown, action: RecordTrashPolicyAction): string {
  if (error instanceof ApiError) {
    if (error.status === 403) return '当前账号无权管理回收站策略。'
    if (error.status === 409) return action === 'activate' ? '回收站状态已变化，请重新确认。' : '规则已被其他会话修改。'
    if (action === 'save' && (error.status === 400 || error.status === 422)) {
      return `保留天数须为 ${RECORD_TRASH_RETENTION_DAYS_MIN}–${RECORD_TRASH_RETENTION_DAYS_MAX} 的整数，容量须为 ${RECORD_TRASH_CAPACITY_MB_MIN}–${RECORD_TRASH_CAPACITY_MB_MAX} 的整数 MB。`
    }
    if (error.code === 'record_trash_malformed') return action === 'items' ? '回收站记录响应无效，未采用。' : '回收站策略响应无效，未采用。'
    if (error.status === 503) return action === 'items' ? '回收站记录暂不可用。' : '回收站策略暂不可用。'
  }
  return FALLBACK_MESSAGES[action]
}
