import type { BadgeTone } from '../../../components/atoms'
import {
  RECORD_TRASH_BYTES_PER_MB,
  RECORD_TRASH_CAPACITY_MB_MAX,
  RECORD_TRASH_CAPACITY_MB_MIN,
  RECORD_TRASH_RETENTION_DAYS_MAX,
  RECORD_TRASH_RETENTION_DAYS_MIN,
} from '../../../lib/recordTrashPolicyApi'
import type { RecordTrashItem, RecordTrashPolicyState, RecordTrashPolicyStatus, RecordTrashPolicyUpdateInput } from '../../../lib/types'
import type { RecordTrashFilter, RecordTrashSort } from './recordTrashRoutes'

export const RECORD_TRASH_STATE_COPY: Record<RecordTrashPolicyState, { label: string; tone: BadgeTone; description: string }> = {
  disabled: {
    label: '自动清理未启用',
    tone: 'neutral',
    description: '回收站记录不会按期限或容量自动删除。保存规则不会启用自动清理。',
  },
  active: {
    label: '自动清理运行中',
    tone: 'normal',
    description: '到期记录和超出容量时最早移入的记录会被永久删除，受保护数据除外。',
  },
  blocked: {
    label: '自动清理已暂停',
    tone: 'alert',
    description: '自动清理已启用，但运行条件当前不满足，暂不删除记录，也不承诺到期时间。条件恢复后按原有宽限期继续。',
  },
  unavailable: {
    label: '策略不可用',
    tone: 'offline',
    description: '暂时无法确认回收站策略与占用统计，未知数据不会显示为零。',
  },
}

const DECIMAL_UNITS = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'] as const
const DECIMAL_FORMAT = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 1 })
const INTEGER_FORMAT = new Intl.NumberFormat('zh-CN')

/** 十进制单位（1 KB = 1000 B），与容量设置的 MB 口径一致；未知显示“未知”，不显示为 0。 */
export function formatDecimalBytes(value: number | null): string {
  if (value === null) return '未知'
  let current = value
  let unit = 0
  while (current >= 1000 && unit < DECIMAL_UNITS.length - 1) {
    current /= 1000
    unit += 1
  }
  return `${unit === 0 ? INTEGER_FORMAT.format(current) : DECIMAL_FORMAT.format(current)} ${DECIMAL_UNITS[unit]}`
}

export function formatExactBytes(value: number): string {
  return `${INTEGER_FORMAT.format(value)} 字节`
}

/** 0–100 的占用比例；任一值未知时返回 null，不估算。 */
export function managedUsagePercent(status: RecordTrashPolicyStatus): number | null {
  if (status.managed_bytes === null || status.capacity_bytes <= 0) return null
  return Math.min(100, Math.round((status.managed_bytes / status.capacity_bytes) * 1000) / 10)
}

/**
 * 启用自动清理前回收站相对规则的位置：
 * empty 空回收站直接启用；within 未到期且未超容量，启用时内联说明完整宽限期；
 * attention 已有到期或超出容量的记录，必须先做出选择；unknown 统计未知，按 attention 处理，不当作空。
 */
export type RecordTrashBoundary = 'empty' | 'within' | 'attention' | 'unknown'

export function recordTrashBoundary(status: RecordTrashPolicyStatus): RecordTrashBoundary {
  if (status.total_count === null || status.overdue_count === null || status.over_capacity_bytes === null) return 'unknown'
  if (status.overdue_count > 0 || status.over_capacity_bytes > 0) return 'attention'
  return status.total_count === 0 ? 'empty' : 'within'
}

const HOUR_MS = 3_600_000
/** 距离自动清理不足 24 小时：紧急。 */
export const RECORD_TRASH_IMMINENT_MS = 24 * HOUR_MS
/** 距离自动清理不足 7 天：临近。 */
export const RECORD_TRASH_SOON_MS = 7 * 24 * HOUR_MS

export type RecordTrashUrgency = 'imminent' | 'soon'

/**
 * 只有 active 才会按时间自动清理：未启用、暂停或不可用时不展示任何预计清理时间或紧急程度，
 * 即使响应里仍带有日期也不采用。
 */
export function recordTrashCleanupActive(status: RecordTrashPolicyStatus | null): boolean {
  return status?.status === 'active'
}

/** 自动清理运行中、记录未受保护但服务端无法给出清理时间时显示的文案；不改用保留期限推测。 */
export const RECORD_TRASH_CLEANUP_UNKNOWN = '时间无法确定'

/**
 * 自动清理运行中且回收站超出容量上限（或超出量未知）：容量清理每次只处理最早移入的记录，
 * 较早的记录被清理后，后面的记录可能接着被清理，单条记录的时间因此可能提前或无法确定。
 */
export function recordTrashCapacityPressure(status: RecordTrashPolicyStatus | null): boolean {
  return status !== null && recordTrashCleanupActive(status) && status.over_capacity_bytes !== 0
}

export type RecordTrashCleanupEstimate =
  | { kind: 'inactive' }
  | { kind: 'protected' }
  | { kind: 'known'; at: string }
  | { kind: 'unknown' }

/**
 * 单条记录的自动清理时间：只采用服务端给出的 earliest_cleanup_at。自动清理未运行时不给时间；
 * 运行中但没有时间时明确为未知，不回退到保留期满时间（容量清理可能更早）。
 */
export function recordTrashCleanupEstimate(
  status: RecordTrashPolicyStatus | null,
  entry: { protected: boolean; earliest_cleanup_at: string | null },
): RecordTrashCleanupEstimate {
  if (entry.protected) return { kind: 'protected' }
  if (!recordTrashCleanupActive(status)) return { kind: 'inactive' }
  return entry.earliest_cleanup_at ? { kind: 'known', at: entry.earliest_cleanup_at } : { kind: 'unknown' }
}

/** 紧急程度只按已知的清理时间判断；时间未知或自动清理未运行时不给紧急提示。 */
export function recordTrashEstimateUrgency(estimate: RecordTrashCleanupEstimate, nowMs: number): RecordTrashUrgency | null {
  return estimate.kind === 'known' ? recordTrashCleanupUrgency(estimate.at, nowMs) : null
}

/** 按服务端给出的最早清理时间判断紧急程度；时间未知时不推测。已过时间仍算紧急（等待下一轮处理）。 */
export function recordTrashCleanupUrgency(at: string | null, nowMs: number): RecordTrashUrgency | null {
  if (at === null) return null
  const remaining = Date.parse(at) - nowMs
  if (remaining <= RECORD_TRASH_IMMINENT_MS) return 'imminent'
  return remaining <= RECORD_TRASH_SOON_MS ? 'soon' : null
}

export type RecordTrashDashboardAttention = {
  /** false 表示已启用但当前暂停或不可用：只提示数量，不给时间。 */
  active: boolean
  urgency: RecordTrashUrgency | null
  /** 这些需关注记录中最早可能被清理的时间（attention_cleanup_at），不是整个回收站的最早时间。 */
  cleanup_at: string | null
  attention_count: number
}

/**
 * 工作台提醒：只在已启用、仍有宽限期内的记录且其中有到期或超容量问题时出现，不阻断任何操作。
 * 时间与紧急程度只按需关注记录自己的 attention_cleanup_at 计算，且只在 active 时给出。
 */
export function recordTrashDashboardAttention(status: RecordTrashPolicyStatus, nowMs: number): RecordTrashDashboardAttention | null {
  if (!status.supported || !status.enabled || !status.grace_count || !status.attention_count) return null
  const active = recordTrashCleanupActive(status)
  const cleanupAt = active ? status.attention_cleanup_at : null
  return {
    active,
    urgency: recordTrashCleanupUrgency(cleanupAt, nowMs),
    cleanup_at: cleanupAt,
    attention_count: status.attention_count,
  }
}

export const RECORD_TRASH_FILTER_LABELS: Record<RecordTrashFilter, string> = {
  all: '全部',
  overdue: '已到期',
  grace: '宽限期内',
  protected: '受保护',
}

export const RECORD_TRASH_SORT_LABELS: Record<RecordTrashSort, string> = {
  trashed_asc: '移入时间：最早优先',
  trashed_desc: '移入时间：最近优先',
  size_desc: '占用：最大优先',
  size_asc: '占用：最小优先',
}

export function recordTrashItemInGrace(item: RecordTrashItem, nowMs: number): boolean {
  return item.grace_until !== null && Date.parse(item.grace_until) > nowMs
}

export function recordTrashItemMatches(item: RecordTrashItem, filter: RecordTrashFilter, nowMs: number): boolean {
  if (filter === 'overdue') return item.overdue && !item.protected
  if (filter === 'grace') return recordTrashItemInGrace(item, nowMs)
  if (filter === 'protected') return item.protected
  return true
}

export function recordTrashFilterCounts(items: readonly RecordTrashItem[], nowMs: number): Record<RecordTrashFilter, number> {
  const counts: Record<RecordTrashFilter, number> = { all: items.length, overdue: 0, grace: 0, protected: 0 }
  for (const item of items) {
    if (item.overdue && !item.protected) counts.overdue += 1
    if (recordTrashItemInGrace(item, nowMs)) counts.grace += 1
    if (item.protected) counts.protected += 1
  }
  return counts
}

/** 稳定排序：并列时按记录 ID 排，保证分页不会漏行或重复。 */
export function sortRecordTrashItems(items: readonly RecordTrashItem[], sort: RecordTrashSort): RecordTrashItem[] {
  const direction = sort === 'trashed_desc' || sort === 'size_desc' ? -1 : 1
  const bySize = sort === 'size_desc' || sort === 'size_asc'
  return [...items].sort((left, right) => {
    const primary = bySize
      ? left.logical_bytes - right.logical_bytes
      : Date.parse(left.trashed_at) - Date.parse(right.trashed_at)
    if (primary !== 0) return primary * direction
    return left.record_id < right.record_id ? -1 : left.record_id > right.record_id ? 1 : 0
  })
}

export type RecordTrashDraft = { retentionDays: string; capacityMb: string }

export function recordTrashDraft(status: RecordTrashPolicyStatus): RecordTrashDraft {
  return {
    retentionDays: String(status.retention_days),
    capacityMb: String(status.capacity_bytes / RECORD_TRASH_BYTES_PER_MB),
  }
}

function wholeNumberInRange(text: string, min: number, max: number): number | null {
  const trimmed = text.trim()
  if (!/^\d+$/.test(trimmed)) return null
  const value = Number(trimmed)
  return Number.isSafeInteger(value) && value >= min && value <= max ? value : null
}

export type RecordTrashDraftErrors = { retentionDays?: string; capacityMb?: string }

/** 校验草稿并生成带 version 的 PUT 请求体；容量以十进制 MB 换算为字节。 */
export function buildRecordTrashUpdate(
  draft: RecordTrashDraft,
  version: number,
): { input: RecordTrashPolicyUpdateInput; errors: null } | { input: null; errors: RecordTrashDraftErrors } {
  const days = wholeNumberInRange(draft.retentionDays, RECORD_TRASH_RETENTION_DAYS_MIN, RECORD_TRASH_RETENTION_DAYS_MAX)
  const megabytes = wholeNumberInRange(draft.capacityMb, RECORD_TRASH_CAPACITY_MB_MIN, RECORD_TRASH_CAPACITY_MB_MAX)
  if (days === null || megabytes === null) {
    return {
      input: null,
      errors: {
        ...(days === null ? { retentionDays: `请输入 ${RECORD_TRASH_RETENTION_DAYS_MIN}–${INTEGER_FORMAT.format(RECORD_TRASH_RETENTION_DAYS_MAX)} 的整数天` } : {}),
        ...(megabytes === null ? { capacityMb: `请输入 ${RECORD_TRASH_CAPACITY_MB_MIN}–${INTEGER_FORMAT.format(RECORD_TRASH_CAPACITY_MB_MAX)} 的整数 MB` } : {}),
      },
    }
  }
  return {
    input: { version, retention_days: days, capacity_bytes: megabytes * RECORD_TRASH_BYTES_PER_MB },
    errors: null,
  }
}
