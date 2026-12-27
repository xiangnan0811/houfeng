import { visualAttrs } from '../../ui/visualAttrs'
import { State, toneStyle, type Tone } from '../../ui'
import { formatDate } from '../../lib/format'
import type { VPSAssetRecord, VPSCurrentMonitoringSummary } from '../../lib/types'
import { daysUntilDate, renewalLabel, renewalTimingLabel } from '../assetPageUtils'
import { cancellationAttentionReason, compactParts, currentMonitoringState, type InventoryRow } from './inventoryModel'
import { RenewalFuse } from './RenewalHorizon'
import { renewalTone } from './inventoryHorizonModel'

/** Country code as the machine's plate; it lets the eye run down a list by place. */
export function Plate({ vps, large = false }: { vps: VPSAssetRecord; large?: boolean }) {
  const code = vps.country.trim().toUpperCase()
  return <span className={large ? 'inv-plate inv-plate--lg' : 'inv-plate'} data-blank={!code || undefined} aria-hidden="true">{code.slice(0, 3) || '–'}</span>
}

export function DottedLine({ parts }: { parts: Array<string | null | undefined> }) {
  const items = compactParts(parts)
  return (
    <span className="inv-dotted">
      {items.map((item, index) => (
        <span key={index}>{item}{index < items.length - 1 ? <i aria-hidden="true"> · </i> : null}</span>
      ))}
    </span>
  )
}

const glyphTone: Record<string, Tone> = { normal: 'ok', notice: 'notice', alert: 'alert', critical: 'critical', maintenance: 'maintenance', offline: 'idle' }
const SILENT = new Set(['心跳过期', '未收到心跳', '未知'])

/** 图标仅作装饰，文字说明状态。 */
export function MonitoringMark({ monitoring }: { monitoring: VPSCurrentMonitoringSummary }) {
  const state = currentMonitoringState(monitoring)
  const tone = SILENT.has(state.label) ? 'stale' : state.label === '维护中' ? 'maintenance' : glyphTone[state.glyph] ?? 'idle'
  return <State tone={tone} mark="icon"><span className="sr-only">监控 </span>{state.label}</State>
}

export function RenewalIntent({ value }: { value: string }) {
  return <span className="inv-intent" data-value={value}>{renewalLabel(value)}</span>
}

export function Attention({ row, short = false }: { row: InventoryRow; short?: boolean }) {
  const reason = cancellationAttentionReason(row)
  if (!reason) return null
  return (
    <span className="inv-attention" title={short ? reason : undefined}>
      <State tone="alert" mark="icon"><span>{short ? '自动续费待核对' : reason}</span></State>
    </span>
  )
}

/** 逾期直接写在屏幕上，不只放在悬停提示里；天数与后端同按 UTC 日历日。 */
export function RenewalDue({ row }: { row: InventoryRow }) {
  if (row.subscriptionEvidence === 'loading') return <span className="inv-quiet">订阅加载中</span>
  if (row.subscriptionEvidence === 'error') return <span className="inv-quiet">订阅加载失败</span>
  if (!row.subscription) return <span className="inv-quiet">无订阅</span>
  const days = daysUntilDate(row.subscription.renew_at)
  if (!row.subscription.renew_at || days == null) return <span className="inv-quiet">{row.subscription.renew_at ? formatDate(row.subscription.renew_at) : '无续费日'}</span>
  const tone = renewalTone(days)
  return (
    <span className="inv-due" {...visualAttrs(tone && toneStyle(tone))}>
      <span className="inv-due__line"><b>{renewalTimingLabel(days)}</b><time title={row.subscription.renew_at}>{shortDate(row.subscription.renew_at)}</time></span>
      <RenewalFuse days={days} />
    </span>
  )
}

/** The year is written only when it is not this one; the full date stays in the title. */
function shortDate(value: string): string {
  return value.startsWith(`${new Date().getUTCFullYear()}-`) ? value.slice(5) : value
}

