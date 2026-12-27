import type { ReactNode } from 'react'

import { renewalModeFromLegacy, renewalModeLabel } from '../../lib/assetOptions'
import { formatDate, formatMoney, formatOptional } from '../../lib/format'
import { overviewImportanceLabel } from '../../lib/vpsOverviewPresentation'
import { IPQualityBadge } from '../assetPageBadges'
import { lifecycleLabel, subscriptionStatusLabel, usageLabel } from '../assetPageUtils'
import { compactParts, pricePeriod, validityLabel, vpsPlaceParts, vpsSpecParts, type InventoryRow } from './inventoryModel'
import { DottedLine, MonitoringMark, RenewalIntent } from './inventoryParts'

function Fact({ label, children, mono = false }: { label: string; children: ReactNode; mono?: boolean }) {
  return <><dt>{label}</dt><dd className={mono ? 'mono' : undefined}>{children}</dd></>
}

function quiet(value: string, isQuiet: boolean) {
  return isQuiet ? <span className="inv-quiet">{value}</span> : value
}

/** The three fact groups shown by both the table's quick look and the directory's sheet. */
export function AssetFacts({ row, subscriptionsError, idPrefix, titleHeading: Heading }: {
  row: InventoryRow
  subscriptionsError: string | null
  idPrefix: string
  titleHeading: 'h2' | 'h3'
}) {
  const { vps } = row
  const sshHost = vps.ssh_host.trim()
  const sshUser = vps.ssh_user.trim()
  const usage = usageLabel((vps.usage_tags ?? []).join('、'))
  const place = vpsPlaceParts(vps)
  const spec = vpsSpecParts(vps)
  const provider = formatOptional(vps.provider_name)
  const ipv4 = vps.ipv4.trim()
  const validity = validityLabel(vps)
  const linked = vps.active_monitoring_instance_link_count
  const summary = vps.ip_quality_summary === undefined ? {} : { summary: vps.ip_quality_summary }
  return (
    <div className="inv-facts">
      <section aria-labelledby={`${idPrefix}-identity`}>
        <Heading id={`${idPrefix}-identity`}>资产身份</Heading>
        <dl>
          <Fact label="IPv4" mono>{quiet(ipv4 || '—', !ipv4)}</Fact>
          {vps.ipv6.trim() ? <Fact label="IPv6" mono>{vps.ipv6.trim()}</Fact> : null}
          {sshHost ? <Fact label="SSH" mono>{(sshUser ? `${sshUser}@${sshHost}` : sshHost) + (vps.ssh_port ? `:${vps.ssh_port}` : '')}</Fact> : null}
          <Fact label="服务商">{quiet(provider, provider === '—')}</Fact>
          <Fact label="位置">{place[0] === '位置缺失' ? quiet('位置缺失', true) : <DottedLine parts={place} />}</Fact>
          <Fact label="规格">{spec[0] === '规格未填写' ? quiet('规格未填写', true) : <DottedLine parts={spec} />}</Fact>
          <Fact label="生命周期">{lifecycleLabel(vps.lifecycle_status)}</Fact>
        </dl>
      </section>
      <section aria-labelledby={`${idPrefix}-business`}>
        <Heading id={`${idPrefix}-business`}>经营与续费</Heading>
        <dl>
          <Fact label="用途">{quiet(usage, usage === '未标注用途')}</Fact>
          <Fact label="续费意向"><RenewalIntent value={vps.renewal_decision} /></Fact>
          <Fact label="VPS 有效期">{quiet(validity, validity === '未知')}</Fact>
          {row.subscription ? (
            <>
              <Fact label="账单">{formatMoney(row.subscription.price, row.subscription.currency)} / {pricePeriod(row.subscription)}</Fact>
              <Fact label="续费日">{quiet(row.subscription.renew_at ? formatDate(row.subscription.renew_at) : '无续费日', !row.subscription.renew_at)}</Fact>
              <Fact label="订阅">{subscriptionStatusLabel(row.subscription.status)} · {renewalModeLabel(renewalModeFromLegacy(row.subscription))}</Fact>
            </>
          ) : <Fact label="订阅">{row.subscriptionEvidence === 'loading' ? '加载中…' : row.subscriptionEvidence === 'error' ? (subscriptionsError ? `加载失败：${subscriptionsError}` : '加载失败') : quiet('无订阅', true)}</Fact>}
          {vps.importance.trim() ? <Fact label="重要性">{overviewImportanceLabel(vps.importance)}</Fact> : null}
          {vps.labels.length > 0 ? <Fact label="标签">{vps.labels.join('、')}</Fact> : null}
        </dl>
      </section>
      <section aria-labelledby={`${idPrefix}-evidence`}>
        <Heading id={`${idPrefix}-evidence`}>监控与证据</Heading>
        <dl>
          {vps.current_monitoring ? <Fact label="监控状态"><MonitoringMark monitoring={vps.current_monitoring} /></Fact> : null}
          <Fact label="监控实例">{linked > 0
            ? <DottedLine parts={compactParts([`已关联 ${linked} 个`, typeof vps.running_monitoring_instance_count === 'number' ? `运行中 ${vps.running_monitoring_instance_count}` : ''])} />
            : quiet('未关联', true)}</Fact>
          {typeof vps.running_target_count === 'number' ? <Fact label="入口探测">{quiet(`运行中 ${vps.running_target_count}`, vps.running_target_count === 0)}</Fact> : null}
          <Fact label="IP 质量"><IPQualityBadge appearance="text" {...summary} /></Fact>
        </dl>
      </section>
      {vps.note.trim() ? (
        <section className="inv-facts__note" aria-labelledby={`${idPrefix}-note`}>
          <Heading id={`${idPrefix}-note`}>备注</Heading>
          <p>{vps.note}</p>
        </section>
      ) : null}
    </div>
  )
}
