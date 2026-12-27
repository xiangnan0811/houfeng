import { Fragment, useEffect, useRef } from 'react'
import { Link } from 'react-router-dom'

import { cx, Icon } from '../../ui'
import { isInteractiveRowTarget } from '../../components/atoms'
import { formatMoney } from '../../lib/format'
import { IPQualityBadge } from '../assetPageBadges'
import { usageLabel } from '../assetPageUtils'
import { AssetFacts } from './AssetFacts'
import { cancellationAttentionReason, pricePeriod, vpsDetailHref, vpsPlaceParts, vpsPrimaryAddress, vpsSpecParts, type InventoryGroup, type InventoryRow, type VPSGroupBy, type VPSQuickView } from './inventoryModel'
import { Attention, DottedLine, MonitoringMark, Plate, RenewalDue, RenewalIntent } from './inventoryParts'

const COLUMNS = 6

type Shared = {
  view: VPSQuickView
  currentInventoryHref: string
  subscriptionsError: string | null
}

function Row({ row, groupBy, selected, expanded, onToggle, view, currentInventoryHref, subscriptionsError }: Shared & {
  row: InventoryRow
  groupBy: VPSGroupBy
  selected: boolean
  expanded: boolean
  onToggle: (vpsID: string) => void
}) {
  const { vps, subscription } = row
  const preview = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (expanded) preview.current?.scrollIntoView?.({ block: 'nearest' })
  }, [expanded])
  const href = vpsDetailHref(vps.vps_id, view)
  const panelID = `vps-accordion-${vps.vps_id}`
  const address = vpsPrimaryAddress(vps)
  const place = vpsPlaceParts(vps)
  const spec = vpsSpecParts(vps)
  const usage = usageLabel((vps.usage_tags ?? []).join('、'))
  const attention = cancellationAttentionReason(row)
  return (
    <Fragment>
      {/* a11y-allow-nonsemantic-click: primary-link-row-enhancement */}
      <tr
        className={cx('inv-row', expanded && 'is-open')}
        aria-selected={selected}
        onClick={(event) => {
          if (!isInteractiveRowTarget(event.target)) onToggle(vps.vps_id)
        }}
      >
        <td>
          <div className="inv-machine">
            <Plate vps={vps} />
            <div>
              <button
                type="button"
                className="inv-name"
                aria-label={`选择 ${vps.display_name}`}
                aria-pressed={selected}
                aria-expanded={expanded}
                aria-controls={expanded ? panelID : undefined}
                onClick={() => onToggle(vps.vps_id)}
              >
                <span className="inv-name__text">{vps.display_name}</span><Icon name="down" size={12} />
              </button>
              <div className="inv-sub">
                <span className={address === '—' ? 'mono inv-quiet' : 'mono'}>{address}</span>
                {groupBy !== 'provider' && vps.provider_name.trim() ? <> · {vps.provider_name}</> : null}
              </div>
            </div>
          </div>
        </td>
        <td>
          <div className="inv-line">{place[0] === '位置缺失' ? <span className="inv-quiet">位置缺失</span> : <><span className="sr-only">{vps.country} </span><DottedLine parts={place.length > 1 && vps.country.trim() ? place.slice(1) : place} /></>}</div>
          <div className="inv-sub">{spec[0] === '规格未填写' ? '规格未填写' : <DottedLine parts={spec} />}</div>
        </td>
        <td>
          <div className="inv-line">{usage === '未标注用途' ? <span className="inv-quiet">{usage}</span> : usage}</div>
          <div className="inv-sub"><RenewalIntent value={vps.renewal_decision} /></div>
        </td>
        <td>
          <div className="inv-line">
            {vps.current_monitoring ? <MonitoringMark monitoring={vps.current_monitoring} />
              : vps.active_monitoring_instance_link_count > 0 ? `监控 ${vps.active_monitoring_instance_link_count}`
                : <span className="inv-quiet">未关联监控</span>}
          </div>
          <div className="inv-sub"><IPQualityBadge appearance="text" {...(vps.ip_quality_summary === undefined ? {} : { summary: vps.ip_quality_summary })} /></div>
        </td>
        <td>
          <RenewalDue row={row} />
          <Attention row={row} short />
        </td>
        <td className="inv-row__end">
          <div className="inv-row__price">
            {subscription ? <><b>{formatMoney(subscription.price, subscription.currency)}</b><span><i className="sr-only"> · </i>{pricePeriod(subscription)}</span></> : <span className="inv-quiet">—</span>}
          </div>
          <Link className="inv-open" to={href} state={{ vpsInventoryHref: currentInventoryHref }} aria-label={`查看 ${vps.display_name} 详情`}>详情<Icon name="right" size={13} /></Link>
        </td>
      </tr>
      {expanded ? (
        <tr className="inv-peek">
          <td colSpan={COLUMNS}>
            <div ref={preview} className="inv-peek__panel" id={panelID} role="region" aria-label="VPS 快速查看">
              <AssetFacts row={row} subscriptionsError={subscriptionsError} idPrefix={panelID} titleHeading="h2" />
              <div className="inv-peek__foot">
                {attention ? <Attention row={row} /> : null}
                <Link className="btn sm secondary" to={href} state={{ vpsInventoryHref: currentInventoryHref }}>打开 VPS 详情<Icon name="arrowRight" size={13} /></Link>
              </div>
            </div>
          </td>
        </tr>
      ) : null}
    </Fragment>
  )
}

export function InventoryTable({ groups, groupBy, selectedID, open, onToggle, ...shared }: Shared & {
  groups: InventoryGroup[]
  groupBy: VPSGroupBy
  selectedID: string | null
  open: boolean
  onToggle: (vpsID: string) => void
}) {
  return (
    <div className="inv-table" role="region" aria-label="VPS 清单">
      <table>
        <colgroup><col className="inv-col-machine" /><col className="inv-col-place" /><col className="inv-col-usage" /><col className="inv-col-watch" /><col className="inv-col-due" /><col className="inv-col-end" /></colgroup>
        <thead>
          <tr><th scope="col">机器</th><th scope="col">位置与规格</th><th scope="col">用途与意向</th><th scope="col">监控与 IP 质量</th><th scope="col">续费</th><th scope="col" className="inv-row__end">账单</th></tr>
        </thead>
        {groups.map((group) => (
          <tbody key={group.key}>
            {groupBy === 'flat' ? null : (
              <tr className="inv-group-row"><th colSpan={COLUMNS} scope="rowgroup"><span>{group.label}</span><i>{group.rows.length} 台</i></th></tr>
            )}
            {group.rows.map((row) => (
              <Row key={row.vps.vps_id} row={row} groupBy={groupBy} selected={row.vps.vps_id === selectedID} expanded={open && row.vps.vps_id === selectedID} onToggle={onToggle} {...shared} />
            ))}
          </tbody>
        ))}
      </table>
    </div>
  )
}
