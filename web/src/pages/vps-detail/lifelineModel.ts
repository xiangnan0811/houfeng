import type { IconName, Tone } from '../../ui'

import { formatMoney } from '../../lib/format'
import {
  VPS_EXPERIENCE_CATEGORY_LABELS, VPS_RENEWAL_DECISION_LABELS,
  type AssetDomainRecord, type SubscriptionRecord, type VPSAssetDetail, type VPSMonitoringInstanceSummary, type VPSOverview, type VPSTimeline,
} from '../../lib/types'
import { renewalModeFromLegacy } from '../../lib/assetOptions'

export const DAY = 86400000
/** “今天”在轴上的位置；左侧是已发生的历史，右侧是未来期限，两侧各用自己的刻度。 */
export const NOW_AT = 62
const LEAD = 9

export type LifeMark = {
  key: string
  at: number
  lane: number
  title: string
  icon: IconName
  tone?: Tone
  /** 超出右侧刻度，停在轴端。 */
  beyond?: boolean
  entries: Array<{ time: string; title: string; detail?: string | undefined }>
  panel?: 'decision' | 'validity-extension' | 'domains-detail'
}
type Entry = { time: string; title: string; detail?: string | undefined; icon: IconName }

const urgency = (days: number): Tone => (days < 0 ? 'critical' : days <= 7 ? 'alert' : days <= 30 ? 'notice' : 'ok')
export const dueTone = urgency

export function daysUntil(date: string | null | undefined, now: string): number | null {
  const due = Date.parse(`${date?.trim().slice(0, 10)}T00:00:00Z`)
  if (Number.isNaN(due)) return null
  const today = new Date(now)
  return Math.round((due - Date.UTC(today.getFullYear(), today.getMonth(), today.getDate())) / DAY)
}

export function nextDue(item: SubscriptionRecord | undefined, planned: boolean) {
  if (!item) return null
  const closing = renewalModeFromLegacy(item) === 'auto_cancelled' && Boolean(item.ends_at?.trim())
  const date = (closing ? item.ends_at : item.renew_at || item.ends_at)?.slice(0, 10)
  return date ? { date, word: closing || planned || !item.renew_at ? '账期到期' : '续费' } : null
}

function monitoringLinkDetail(link: VPSMonitoringInstanceSummary): string {
  const name = link.display_name?.trim() || link.monitoring_instance_id
  const connected = Boolean(
    link.ever_connected
    || (link.last_trusted_online_at && Number.isFinite(Date.parse(link.last_trusted_online_at)))
    || (link.last_heartbeat_at && Number.isFinite(Date.parse(link.last_heartbeat_at))),
  )
  if (link.lifecycle_status === '已退役') {
    return `${name} · ${connected ? '曾接入，已退役' : '未曾接入，已退役'}`
  }
  if (link.lifecycle_status === '已接入' && link.binding_status === '已绑定' && connected) {
    return link.monitoring_status && link.monitoring_status !== '启用'
      ? `${name} · 已接入（${link.monitoring_status}）`
      : `${name} · 已接入`
  }
  if (link.lifecycle_status === '待接入') {
    const state = connected ? '待重新接入' : '待接入'
    return link.binding_status ? `${name} · ${state}（${link.binding_status}）` : `${name} · ${state}`
  }
  const parts = [link.lifecycle_status, link.binding_status].filter(Boolean)
  return parts.length > 0 ? `${name} · ${parts.join(' / ')}` : name
}

function history(detail: VPSAssetDetail, timeline: VPSTimeline | null | undefined): Entry[] {
  const rows: Entry[] = [{ time: detail.created_at, title: '录入候风', icon: 'plus' }]
  for (const link of detail.monitoring_instance_links) {
    rows.push({
      time: link.linked_at,
      title: '关联监控实例',
      detail: monitoringLinkDetail(link),
      icon: 'activity',
    })
    if (link.lifecycle_status === '已退役' && link.archived_at) {
      rows.push({
        time: link.archived_at,
        title: '监控实例退役',
        detail: link.display_name?.trim() || link.monitoring_instance_id,
        icon: 'archive',
      })
    }
  }
  if (!timeline) return rows
  const specs = [...timeline.spec_snapshots].sort((a, b) => a.captured_at.localeCompare(b.captured_at))
  specs.forEach((row, index) => {
    const previous = specs[index - 1]
    const system = row.os_name && (!previous || previous.os_name !== row.os_name)
    rows.push({ time: row.captured_at, title: system ? `系统 ${row.os_name}` : '更新规格', detail: [row.product_name, row.virtualization].filter(Boolean).join('，'), icon: 'disk' })
  })
  for (const row of timeline.ip_histories) {
    const v4 = row.from_ipv4 !== row.to_ipv4
    rows.push({ time: row.changed_at, title: v4 ? '更换 IPv4' : '更换 IPv6', detail: `${(v4 ? row.from_ipv4 : row.from_ipv6) || '未记录'} → ${(v4 ? row.to_ipv4 : row.to_ipv6) || '未记录'}`, icon: 'globe' })
  }
  for (const row of timeline.price_histories) {
    const changed = row.from_price !== row.to_price || row.from_currency !== row.to_currency
    rows.push({ time: row.changed_at, title: changed ? '价格变更' : '订阅变更', detail: changed ? `${formatMoney(row.from_price, row.from_currency)} → ${formatMoney(row.to_price, row.to_currency)}` : undefined, icon: 'card' })
  }
  for (const row of timeline.renewal_decisions) rows.push({ time: row.decided_at, title: VPS_RENEWAL_DECISION_LABELS[row.to_decision] ?? '续费决策', detail: row.reason, icon: 'scale' })
  for (const row of timeline.experience_logs) rows.push({ time: row.occurred_at, title: row.summary, detail: VPS_EXPERIENCE_CATEGORY_LABELS[row.category], icon: 'book' })
  return rows
}

export type Lifeline = {
  start: string
  /** 仅当存在已生效或历史起租日期时按在役计；否则按录入候风时间标注，不把录入当在役。 */
  startKind: 'lease' | 'recorded'
  /** 已发生区段高亮条在轴上的起点百分比。 */
  pastStart: number
  /** 起租早于录入很多时，轴线从录入开始，前段以断口表示。 */
  lead: boolean
  marks: LifeMark[]
  ticks: Array<{ at: number; label?: string }>
  horizon: number
}

function leaseDates(bills: readonly SubscriptionRecord[], now: number): { started: string | null; upcoming: string | null } {
  let started: string | null = null
  let upcoming: string | null = null
  for (const item of bills) {
    const raw = item.started_at?.trim().slice(0, 10)
    if (!raw) continue
    const ts = Date.parse(`${raw}T00:00:00Z`)
    if (!Number.isFinite(ts)) continue
    if (ts <= now) {
      if (!started || raw < started) started = raw
    } else if (!upcoming || raw < upcoming) {
      upcoming = raw
    }
  }
  return { started, upcoming }
}

export function buildLifeline(
  overview: VPSOverview,
  detail: VPSAssetDetail,
  timeline: VPSTimeline | null | undefined,
  bills: readonly SubscriptionRecord[],
  domains: AssetDomainRecord[],
): Lifeline {
  const { identity, generated_at: today } = overview
  const now = Date.parse(today)
  const bill = bills[0]
  const { started: bought, upcoming: futureLease } = leaseDates(bills, now)
  const startKind: Lifeline['startKind'] = bought ? 'lease' : 'recorded'
  const start = bought ?? detail.created_at

  const entries = history(detail, timeline)
    .filter((row) => Date.parse(row.time) <= now)
    .sort((a, b) => Date.parse(a.time) - Date.parse(b.time))
  const firstRecord = Date.parse(entries[0]?.time ?? detail.created_at)
  const boughtMs = bought ? Date.parse(`${bought}T00:00:00Z`) : NaN
  const recordedSpan = now - firstRecord
  const lead = Boolean(bought && boughtMs < firstRecord && recordedSpan >= DAY && (firstRecord - boughtMs) > recordedSpan * .35)
  if (bought && !lead) {
    entries.push({ time: bought, title: '起租', icon: 'card' })
    entries.sort((a, b) => Date.parse(a.time) - Date.parse(b.time))
  }
  const from = lead ? firstRecord : Math.min(Date.parse(entries[0]?.time ?? start), Number.isFinite(boughtMs) ? boughtMs : Infinity)
  const left = lead ? LEAD : 0
  const hasPastSpan = now - from >= DAY
  const span = Math.max(DAY, now - from)
  const past = (time: number) => (hasPastSpan ? left + (time - from) / span * (NOW_AT - left) : NOW_AT)
  const pastStart = hasPastSpan ? left : NOW_AT

  // 位置过近的历史合并成一个标记，名称取最早一条。
  const marks: LifeMark[] = []
  for (const entry of entries) {
    const at = past(Date.parse(entry.time))
    const last = marks.at(-1)
    if (last && at - last.at < 1.6) { last.entries.push(entry); last.title = `${last.entries[0]!.title} 等 ${last.entries.length} 项` }
    else marks.push({ key: `${entry.time}-${entry.title}`, at, lane: 0, title: entry.title, icon: entry.icon, entries: [entry] })
  }

  const planned = identity.renewal_decision === 'cancel'
  const due = nextDue(bill, planned)
  const deadlines = [
    due && { date: due.date, title: due.word, icon: 'card', panel: 'decision' },
    !bought && futureLease && { date: futureLease, title: '起租', icon: 'card', panel: 'decision' },
    identity.validity_mode === 'fixed' && { date: identity.expires_at, title: '资源到期', icon: 'server', panel: 'validity-extension' },
    { date: identity.renewal_review_at, title: '意向复核', icon: 'scale', panel: 'decision' },
    { date: bill?.trial_ends_at, title: '试用到期', icon: 'clock', panel: 'decision' },
    ...domains.map((domain) => ({ date: domain.expires_at, title: domain.domain_name, icon: 'globe', panel: 'domains-detail' })),
  ].flatMap((row) => {
    const days = row ? daysUntil(row.date, today) : null
    return row && days !== null && days >= 0 ? [{ ...row, days, date: row.date!.slice(0, 10) }] : []
  }).sort((a, b) => a.days - b.days)
  // 刻度由机器自身的期限决定；更远的域名到期收在轴端。
  const own = Math.max(0, ...deadlines.filter((row) => row.panel !== 'domains-detail').map((row) => row.days))
  const horizon = [30, 60, 90, 180, 360].find((size) => size >= own) ?? 720
  const future = (days: number) => NOW_AT + Math.min(1, days / horizon) * (100 - NOW_AT)
  for (const row of deadlines) {
    marks.push({ key: `due-${row.title}`, at: future(row.days), lane: 0, title: row.title, icon: row.icon as IconName, tone: urgency(row.days), beyond: row.days > horizon, entries: [{ time: row.date, title: row.title, detail: row.days === 0 ? '今天' : `${row.days} 天后` }], panel: row.panel as NonNullable<LifeMark['panel']> })
  }

  // 名称按估算宽度错开三层，排不下时只留标记，悬停查看。
  const ends = [-1, -1, -1]
  for (const mark of marks) {
    const width = ([...mark.title].reduce((sum, char) => sum + (char.charCodeAt(0) > 255 ? 12 : 7), 0) + 26) / 7.6
    const lane = ends.findIndex((end) => mark.at >= end)
    const fits = lane >= 0 && mark.at + width <= 103
    mark.lane = fits ? lane : -1
    if (fits) ends[lane] = mark.at + width + 1
  }

  const ticks: Lifeline['ticks'] = []
  const months = span / DAY / 30
  const step = Math.max(1, Math.ceil(months / 7))
  const cursor = new Date(from)
  cursor.setDate(1); cursor.setHours(0, 0, 0, 0); cursor.setMonth(cursor.getMonth() + 1)
  for (let index = 0; cursor.getTime() < now && index < 240; index += 1, cursor.setMonth(cursor.getMonth() + 1)) {
    const at = past(cursor.getTime())
    const month = cursor.getMonth()
    ticks.push({ at, ...(month % step === 0 && at < NOW_AT - 4 ? { label: month === 0 ? `${cursor.getFullYear()} 年` : `${month + 1} 月` } : {}) })
  }
  const pace = horizon / 6
  for (let index = 1; index <= 6; index += 1) ticks.push({ at: future(pace * index), ...(index % 2 === 0 ? { label: `${Math.round(pace * index)} 天` } : {}) })
  return { start, startKind, pastStart, lead, marks, ticks, horizon }
}
