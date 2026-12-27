import type { KeyboardEvent, ReactNode } from 'react'
import type { RecordSubjectKind, RecordType } from '../../lib/types'
import type { IconName } from '../../ui'

export const RECORD_TYPE_ICONS: Record<RecordType, IconName> = {
  note: 'book', troubleshooting: 'activity', maintenance: 'wrench', migration: 'arrowRight',
  provider_communication: 'message', billing: 'card', important_finding: 'flag',
}
const SUBJECT_ROUTES: Record<RecordSubjectKind, [string, IconName]> = {
  vps: ['/vps/', 'cpu'], monitoring_instance: ['/monitoring/', 'server'], target: ['/targets/', 'target'],
}
export const subjectIcon = (kind: RecordSubjectKind) => SUBJECT_ROUTES[kind][1]
export const subjectHref = (kind: RecordSubjectKind, id: string) => SUBJECT_ROUTES[kind][0] + encodeURIComponent(id)

const two = (n: number) => String(n).padStart(2, '0')
const dayStart = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime()
export const clockOf = (iso: string) => { const d = new Date(iso); return `${two(d.getHours())}:${two(d.getMinutes())}` }
export const shortDay = (iso: string) => { const d = new Date(iso), tail = `${two(d.getMonth() + 1)}-${two(d.getDate())}`; return d.getFullYear() === new Date().getFullYear() ? tail : `${d.getFullYear()}-${tail}` }
export const fullTime = (iso: string) => new Date(iso).toLocaleString('zh-CN', { hour12: false })
export function dayLabel(iso: string): [string, string] {
  const d = new Date(iso), ago = Math.round((dayStart(new Date()) - dayStart(d)) / 86_400_000)
  const date = `${d.getFullYear() === new Date().getFullYear() ? '' : `${d.getFullYear()} 年 `}${d.getMonth() + 1} 月 ${d.getDate()} 日`
  const week = `周${'日一二三四五六'[d.getDay()]}`
  return ago === 0 ? ['今天', `${date} ${week}`] : ago === 1 ? ['昨天', `${date} ${week}`] : [date, week]
}
export function groupByDay<T>(rows: readonly T[], at: (row: T) => string): { key: number; label: [string, string]; rows: T[] }[] {
  const groups: { key: number; label: [string, string]; rows: T[] }[] = []
  for (const row of rows) {
    const key = dayStart(new Date(at(row)))
    if (groups.at(-1)?.key !== key) groups.push({ key, label: dayLabel(at(row)), rows: [] })
    groups.at(-1)!.rows.push(row)
  }
  return groups
}
export function spanOf(ms: number): string {
  const min = Math.max(1, Math.round(Math.abs(ms) / 60_000))
  if (min < 60) return `${min} 分钟`
  const hours = Math.round(min / 60)
  return hours < 48 ? `${hours} 小时` : `${Math.round(hours / 24)} 天`
}

export function mark(text: string, q?: string): ReactNode {
  const needle = q?.trim().toLowerCase()
  if (!needle) return text
  const low = text.toLowerCase(), parts: ReactNode[] = []
  if (low.length !== text.length) return text
  let from = 0
  for (let at = low.indexOf(needle); at >= 0; at = low.indexOf(needle, from)) {
    parts.push(text.slice(from, at), <mark key={at}>{text.slice(at, at + needle.length)}</mark>)
    from = at + needle.length
  }
  return parts.length ? <>{parts}{text.slice(from)}</> : text
}

export function walkRows(event: KeyboardEvent<HTMLElement>) {
  const step = { ArrowDown: 1, ArrowUp: -1 }[event.key]
  if (!step || !(event.target as HTMLElement).matches('[data-row-link]')) return
  const links = [...event.currentTarget.querySelectorAll<HTMLElement>('[data-row-link]')]
  const next = links[links.indexOf(event.target as HTMLElement) + step]
  if (!next) return
  event.preventDefault()
  next.focus()
}
