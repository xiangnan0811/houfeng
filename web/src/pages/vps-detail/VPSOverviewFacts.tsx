import { Facts } from '../../ui'

import type { VPSOverviewFact, VPSOverviewIdentity } from '../../lib/types'
import { VPSCopyValueButton } from './VPSCopyValueButton'
import { When } from './VPSWhen'
import { modernOverviewFactRows } from './vpsFactPresentation'

const CONNECT = new Set(['ipv4', 'ipv6', 'ssh'])
// 续费相关事实与账单同处一栏，这里不再重复。
const ELSEWHERE = new Set(['validity_mode', 'auto_renew_check', 'auto_renew_checked_at', 'renewal_reason', 'renewal_review_at', 'note', 'labels'])

export function VPSOverviewFacts({ facts, identity }: { facts: VPSOverviewFact[]; identity: VPSOverviewIdentity }) {
  const rows = modernOverviewFactRows(facts, identity)
  const connect = rows.filter((row) => CONNECT.has(row.key))
  const note = rows.find((row) => row.key === 'note')?.value
  return (
    <>
      {connect.length > 0 ? (
        <dl className="as-wires">
          {connect.map((row) => (
            <div key={row.key}>
              <dt>{row.label}</dt>
              <dd className="mono">{row.value}</dd>
              {row.copyValue ? <dd className="as-wires__copy"><VPSCopyValueButton value={row.copyValue} label={row.label} /></dd> : null}
            </div>
          ))}
        </dl>
      ) : null}
      <Facts items={[
        ...rows.filter((row) => !CONNECT.has(row.key) && !ELSEWHERE.has(row.key)).map((row) => ({ label: row.label, value: row.value || '—' })),
        { label: '标签', value: identity.labels.length > 0 ? <span className="as-tags">{identity.labels.map((label) => <i key={label}>{label}</i>)}</span> : '无标签' },
        { label: '资产 ID', value: <span className="mono">{identity.vps_id}</span> },
        note && { label: '备注', value: note, wide: true },
        identity.updated_at && { label: '资料更新', value: <When value={identity.updated_at} /> },
      ]} />
    </>
  )
}
