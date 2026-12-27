import type { IPQualityProductView, VPSIPQualityReport } from '../../lib/types'
import {
  effectiveUnlockStatus,
  isAnonymousServiceProbeRevision,
  providerSucceeded,
  serviceLabel,
  serviceProbeRevision,
  serviceRowUsesAnonymousProbe,
  unlockStatusLabel,
} from './ipQualityPresentation'
import {
  agreedCountry,
  agreedValue,
  blacklistSourceLabel,
  blacklistStatus,
  locationRows,
  mailProviderLabel,
  mailStatus,
  vendorGroups,
} from './ipQualityProductPresentation'

// good 已知正常 · part 需留意 · bad 已知受限或命中 · info 有数值但来源未评级 · void 没有结论
export type CellState = 'good' | 'part' | 'bad' | 'info' | 'void'
export type GroupId = 'service' | 'risk' | 'location' | 'mail' | 'blacklist'
export type PaneId = GroupId | 'owner'
export type Cell = { id: string, label: string, text: string, state: CellState }
export type Group = {
  id: GroupId
  cells: Cell[]
  // 标题与页签读数；只复述已有计数，不合成总分。
  figure: string
  total?: string
  tone: CellState
}

const toneState = (tone: string): CellState => (
  tone === 'normal' ? 'good' : tone === 'notice' ? 'part' : tone === 'alert' || tone === 'critical' ? 'bad' : 'info'
)
const statusState = (tone: string): CellState => (tone === 'neutral' ? 'void' : toneState(tone))

export function serviceKey(row: { service: string, source?: string }): string {
  return `${row.service}:${row.source ?? ''}`
}

export function buildGroups(report: VPSIPQualityReport, product: IPQualityProductView | null): Group[] {
  const anonymous = isAnonymousServiceProbeRevision(serviceProbeRevision(report))
  const facts = product?.summary ?? null
  const rows = product ? product.providers : report.provider_results
  const primaries = vendorGroups(rows).map((group) => group.primary).filter(providerSucceeded)

  const services = report.service_unlocks.map((row): Cell => {
    const kind = effectiveUnlockStatus(row)
    return {
      id: serviceKey(row),
      label: serviceLabel(row.service),
      text: unlockStatusLabel(row, anonymous || serviceRowUsesAnonymousProbe(row)),
      state: kind === 'unlocked' ? 'good' : kind === 'partial' ? 'part' : kind === 'blocked' ? 'bad' : 'void',
    }
  })
  const available = facts ? facts.service_available_count : services.filter((cell) => cell.state === 'good').length

  const hits = facts ? facts.risk_flags.length + facts.high_risk_sources.length : 0

  const places = locationRows(rows)
  const country = agreedCountry(places)
  const city = agreedValue(places.map((row) => row.city))
  const split = country.discrepant || city.discrepant || agreedValue(places.map((row) => row.region)).discrepant
  const locations = places.map((row): Cell => {
    const text = [row.country, row.city].filter(Boolean).join(' · ')
    return { id: row.key, label: row.provider, text: text || '未知', state: !text ? 'void' : split ? 'part' : 'good' }
  })

  const mail = (product?.mail ?? []).map((row): Cell => {
    const status = mailStatus(row.status)
    return {
      id: `${row.provider}:${row.domain}`,
      label: mailProviderLabel(row.provider),
      text: row.status === 'reachable' && row.latency_ms != null ? `${status.label} · ${row.latency_ms} ms` : status.label,
      state: statusState(status.tone),
    }
  })
  const reachable = mail.filter((cell) => cell.state === 'good').length

  const blacklists = (product?.blacklists ?? []).map((row): Cell => {
    const status = blacklistStatus(row.status)
    return { id: `${row.source}:${row.query_method}`, label: blacklistSourceLabel(row.source), text: status.label, state: statusState(status.tone) }
  })
  const listed = facts?.blacklist_listed_count ?? 0

  return [
    { id: 'service', cells: services, tone: 'good',
      ...(services.length ? { figure: String(available), total: String(services.length) } : { figure: '—' }) },
    { id: 'risk', cells: primaries.map((row) => ({ id: row.provider, label: row.provider, text: '', state: 'info' })), tone: hits ? 'bad' : 'info',
      ...(hits ? { figure: String(hits) } : primaries.length ? { figure: String(primaries.length) } : { figure: '—' }) },
    { id: 'location', cells: locations, tone: split ? 'part' : 'info',
      figure: split ? '分歧' : country.value ?? '—' },
    { id: 'mail', cells: mail, tone: 'good',
      ...(mail.length ? { figure: String(reachable), total: String(mail.length) } : { figure: '—' }) },
    { id: 'blacklist', cells: blacklists, tone: listed ? 'bad' : 'info',
      ...(blacklists.length ? { figure: String(listed), total: String(facts?.blacklist_checked_count ?? 0) } : { figure: '—' }) },
  ]
}

// 列表首选需要处理的一项；没有异常则首项。
export function firstNotable(cells: Cell[]): string | null {
  return (cells.find((cell) => cell.state === 'bad') ?? cells.find((cell) => cell.state === 'part') ?? cells[0])?.id ?? null
}
