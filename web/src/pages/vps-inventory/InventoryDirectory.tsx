import { visualAttrs } from '../../ui/visualAttrs'
import { useMemo, type KeyboardEvent } from 'react'
import { Link } from 'react-router-dom'

import { Icon, Readout, State, toneStyle } from '../../ui'
import { formatDate } from '../../lib/format'
import { daysUntilDate, usageLabel } from '../assetPageUtils'
import { AssetFacts } from './AssetFacts'
import { cancellationAttentionReason, compactLine, currentMonitoringState, pricePeriod, vpsDetailHref, vpsPlaceParts, vpsPrimaryAddress, type InventoryGroup, type InventoryRow, type SubscriptionEvidenceStatus, type VPSGroupBy, type VPSQuickView } from './inventoryModel'
import { buildInventoryOverview } from './inventoryOverview'
import { Attention, MonitoringMark, Plate } from './inventoryParts'
import { RenewalFuse } from './RenewalHorizon'
import { renewalTone } from './inventoryHorizonModel'
import { VPSInventoryOverview } from './VPSInventoryOverview'

/** Arrow keys move to the nearest slot in that direction, across cabinets too. */
function walk(event: KeyboardEvent<HTMLElement>) {
  const step = { ArrowDown: [0, 1], ArrowUp: [0, -1], ArrowRight: [1, 0], ArrowLeft: [-1, 0] }[event.key]
  const from = event.target as HTMLElement
  if (!step || !from.matches('.inv-slot__pick')) return
  event.preventDefault()
  const origin = from.getBoundingClientRect()
  let best: HTMLButtonElement | null = null
  let reach = Infinity
  for (const slot of event.currentTarget.querySelectorAll<HTMLButtonElement>('.inv-slot__pick')) {
    const box = slot.getBoundingClientRect()
    const dx = box.left - origin.left, dy = box.top - origin.top
    const along = dx * step[0]! + dy * step[1]!
    if (along < 4) continue
    const distance = along + Math.abs(step[0] ? dy : dx) * 3
    if (distance < reach) { reach = distance; best = slot }
  }
  best?.focus()
  best?.click()
}

/** One machine, one slot: what it does and where on the left, how long it is paid for on the right. */
function Slot({ row, groupBy, selected, href, currentInventoryHref, onSelect }: {
  row: InventoryRow
  groupBy: VPSGroupBy
  selected: boolean
  href: string
  currentInventoryHref: string
  onSelect: (vpsID: string) => void
}) {
  const { vps, subscription } = row
  const days = daysUntilDate(subscription?.renew_at)
  const tone = renewalTone(days)
  const usage = (vps.usage_tags ?? []).map((tag) => usageLabel(tag)).join('、')
  const place = groupBy === 'provider' ? vpsPlaceParts(vps).at(-1) : vps.provider_name.trim() || vpsPlaceParts(vps).at(-1)
  const calm = vps.current_monitoring && currentMonitoringState(vps.current_monitoring).label === '正常'
  return (
    <div className="inv-slot" data-selected={selected || undefined}>
      <button type="button" className="inv-slot__pick" aria-label={`选择 ${vps.display_name}`} aria-pressed={selected} onClick={() => onSelect(vps.vps_id)}>
        <Plate vps={vps} />
        <span className="inv-slot__main">
          <span className="inv-slot__name">
            <span>{vps.display_name}</span>
            {vps.current_monitoring ? calm ? <span className="sr-only">监控 正常</span> : <MonitoringMark monitoring={vps.current_monitoring} /> : <State tone="idle" mark="none">未关联</State>}
          </span>
          {cancellationAttentionReason(row) ? <Attention row={row} short /> : <span className="inv-sub">{compactLine([usage || vpsPrimaryAddress(vps).replace('—', ''), place])}</span>}
        </span>
        <span className="inv-slot__due" {...visualAttrs(tone && toneStyle(tone))} title={subscription?.renew_at ? `续费日 ${formatDate(subscription.renew_at)}` : undefined}>
          {days != null ? <><b>{days < 0 ? `逾期 ${-days}` : days}<small>天</small></b></>
            : <span className="inv-quiet">{row.subscriptionEvidence === 'loading' ? '加载中' : row.subscriptionEvidence === 'error' ? '续费未知' : subscription ? '无续费日' : '无订阅'}</span>}
        </span>
      </button>
      <Link className="inv-slot__open" to={href} state={{ vpsInventoryHref: currentInventoryHref }} aria-label={`查看 ${vps.display_name} 详情`}><Icon name="right" size={14} /></Link>
    </div>
  )
}

function Sheet({ row, href, currentInventoryHref, subscriptionsError }: { row: InventoryRow; href: string; currentInventoryHref: string; subscriptionsError: string | null }) {
  const { vps, subscription } = row
  const days = daysUntilDate(subscription?.renew_at)
  const tone = renewalTone(days)
  return (
    <article className="inv-sheet" key={vps.vps_id}>
      <header className="inv-sheet__head">
        <Plate vps={vps} large />
        <div>
          <h2>{vps.display_name}</h2>
          <p className="mono">{vpsPrimaryAddress(vps)}</p>
        </div>
        <Link className="btn sm secondary" to={href} state={{ vpsInventoryHref: currentInventoryHref }}>打开 VPS 详情<Icon name="arrowRight" size={14} /></Link>
      </header>
      <Attention row={row} />
      <div className="inv-readout">
        <div>
          <span>下次续费</span>
          {row.subscriptionEvidence !== 'ready' ? <Readout size="s" value={row.subscriptionEvidence === 'loading' ? '加载中' : '未知'} />
            : days == null ? <Readout size="s" value={subscription ? '未设定' : '无订阅'} />
              : <><Readout value={Math.abs(days)} unit={days < 0 ? '天 · 已逾期' : '天后'} {...(tone ? { tone } : {})} /><RenewalFuse days={days} /></>}
        </div>
        <div>
          <span>账单{subscription ? ` · ${pricePeriod(subscription)}` : ''}</span>
          {subscription ? <Readout value={subscription.price.toFixed(2)} unit={subscription.currency} /> : <Readout size="s" value="—" />}
        </div>
      </div>
      <AssetFacts row={row} subscriptionsError={subscriptionsError} idPrefix="vps-inspector" titleHeading="h3" />
    </article>
  )
}

export function InventoryDirectory({ groups, groupBy, rows, selectedRow, notice, evidence, emptyMessage, view, currentInventoryHref, subscriptionsError, onSelect }: {
  groups: InventoryGroup[]
  groupBy: VPSGroupBy
  rows: InventoryRow[]
  selectedRow: InventoryRow | null
  notice: string | null
  evidence: SubscriptionEvidenceStatus
  emptyMessage: { title: string; detail: string }
  view: VPSQuickView
  currentInventoryHref: string
  subscriptionsError: string | null
  onSelect: (vpsID: string) => void
}) {
  const overview = useMemo(() => buildInventoryOverview(rows, evidence), [rows, evidence])
  return (
    <div className="inv-directory">
      {/* a11y-allow-nonsemantic-click: arrow keys are an addition to the buttons inside */}
      <div className="inv-racks" data-group={groupBy} role="region" aria-label="VPS 目录" onKeyDown={walk}>
        {rows.length === 0 ? <p className="inv-empty"><strong>{emptyMessage.title}</strong>{emptyMessage.detail}</p> : groups.map((group) => (
          <div key={group.key} className="inv-rack">
            {groupBy === 'flat' ? null : <div className="inv-rack__head"><span>{group.label}</span><i>{group.rows.length} 台</i></div>}
            <div className="inv-rack__slots">
              {group.rows.map((row) => (
                <Slot key={row.vps.vps_id} row={row} groupBy={groupBy} selected={row === selectedRow} href={vpsDetailHref(row.vps.vps_id, view)} currentInventoryHref={currentInventoryHref} onSelect={onSelect} />
              ))}
            </div>
          </div>
        ))}
      </div>
      <section className="inv-inspector" aria-label="VPS 检查器">
        {selectedRow ? <Sheet key={selectedRow.vps.vps_id} row={selectedRow} href={vpsDetailHref(selectedRow.vps.vps_id, view)} currentInventoryHref={currentInventoryHref} subscriptionsError={subscriptionsError} />
          : rows.length === 0 ? <p className="inv-empty">{notice ? <strong>{notice}</strong> : null}暂无匹配的 VPS</p>
            : <VPSInventoryOverview overview={overview} notice={notice} />}
      </section>
    </div>
  )
}
