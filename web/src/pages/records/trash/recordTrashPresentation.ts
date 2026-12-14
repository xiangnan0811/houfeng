import type { BadgeTone } from '../../../components/atoms'
import {
  RECORD_TRASH_BYTES_PER_MB,
  RECORD_TRASH_CAPACITY_MB_MAX,
  RECORD_TRASH_CAPACITY_MB_MIN,
  RECORD_TRASH_RETENTION_DAYS_MAX,
  RECORD_TRASH_RETENTION_DAYS_MIN,
} from '../../../lib/recordTrashPolicyApi'
import type { RecordTrashPolicyState, RecordTrashPolicyStatus, RecordTrashPolicyUpdateInput } from '../../../lib/types'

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
    description: '自动清理当前被阻止，暂不删除记录，也不承诺到期时间。',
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
