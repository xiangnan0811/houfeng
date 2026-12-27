import type { CommandAuditAction, CommandAuditEvent } from '../../lib/types'

const pad2 = (n: number) => String(n).padStart(2, '0')

export function formatClockSec(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return '—'
  return `${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}`
}

export function formatFullDateTime(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return `${d.getFullYear()}/${pad2(d.getMonth() + 1)}/${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}`
}

export function formatCompactDateTime(iso: string, nowMs: number): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const now = new Date(nowMs)
  const prefix = d.getFullYear() === now.getFullYear() ? '' : `${d.getFullYear()}-`
  return `${prefix}${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}`
}

export function formatElapsed(ms: number): string {
  if (!Number.isFinite(ms) || ms < 0) return '—'
  if (ms < 1000) return `${Math.round(ms)} ms`
  const sec = ms / 1000
  if (sec < 60) return `${sec.toFixed(1)} s`
  const mins = Math.floor(sec / 60)
  const rem = Math.round(sec % 60)
  return rem ? `${mins}m ${rem}s` : `${mins}m`
}

export function compareAuditEvents(left: CommandAuditEvent, right: CommandAuditEvent): number {
  const timeOrder = Date.parse(left.occurred_at) - Date.parse(right.occurred_at)
  return timeOrder === 0 ? left.audit_id.localeCompare(right.audit_id) : timeOrder
}

export function rowExitCode(row: CommandAuditAction): number | null {
  for (const ev of row.events) {
    if (ev.event_type === 'completed' && ev.exit_code != null) return ev.exit_code
  }
  return null
}

export function rowDurationMs(row: CommandAuditAction): number | null {
  if (row.events.length < 2) return null
  const sorted = [...row.events].sort(compareAuditEvents)
  const first = Date.parse(sorted[0]!.occurred_at)
  const last = Date.parse(sorted.at(-1)!.occurred_at)
  if (!Number.isFinite(first) || !Number.isFinite(last) || last < first) return null
  return last - first
}

export function actorDisplayName(row: CommandAuditAction): string {
  return row.actor?.display_name || row.actor?.username || row.actor?.user_id || '系统'
}
