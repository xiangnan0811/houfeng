import { ApiError, jsonBodyInit, requestJSON, withQuery } from './apiRequest'
import type {
  RecordTrashPolicyState,
  RecordTrashPolicyStatus,
  RecordTrashPolicyUpdateInput,
  RecordTrashRecordRetention,
} from './types'

const POLICY_PATH = '/api/settings/record-trash'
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

function parseRecordRetention(raw: unknown): RecordTrashRecordRetention {
  if (typeof raw !== 'object' || raw === null || Array.isArray(raw)) throw malformed()
  const value = raw as Partial<Record<keyof RecordTrashRecordRetention, unknown>>
  if (typeof value.protected !== 'boolean') throw malformed()
  return {
    trashed_at: readTime(value.trashed_at),
    protected: value.protected,
    expected_expiry_at: readNullableTime(value.expected_expiry_at),
  }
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
  }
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

/** 只显示固定中文文案，不回显服务端原始错误。 */
export function recordTrashPolicyErrorMessage(error: unknown, action: 'read' | 'save'): string {
  if (error instanceof ApiError) {
    if (error.status === 403) return '当前账号无权管理回收站策略。'
    if (error.status === 409) return '规则已被其他会话修改。'
    if (error.status === 400 || error.status === 422) {
      return `保留天数须为 ${RECORD_TRASH_RETENTION_DAYS_MIN}–${RECORD_TRASH_RETENTION_DAYS_MAX} 的整数，容量须为 ${RECORD_TRASH_CAPACITY_MB_MIN}–${RECORD_TRASH_CAPACITY_MB_MAX} 的整数 MB。`
    }
    if (error.code === 'record_trash_malformed') return '回收站策略响应无效，未采用。'
    if (error.status === 503) return '回收站策略暂不可用。'
  }
  return action === 'read' ? '回收站策略暂时无法读取。' : '保存回收站规则失败，请重试。'
}
