import { useState } from 'react'
import { Link, useLocation } from 'react-router-dom'
import { Facts } from '../../ui'

import { Button } from '../../components/atoms'
import { DependencyStatusCorrection } from '../../components/DependencyStatusCorrection'
import type { AssetDomainRecord, AssetServiceRecord } from '../../lib/types'
import { domainResourceName, domainResourceStatus, serviceResourceName } from './vpsDetailResourcePresentation'
import { VPSCopyValueButton } from './VPSCopyValueButton'
import { VPSObjectCard } from './VPSObjectCard'
import type { DossierSlots } from './VPSServicesSection'

export function DomainDossier({ domain, services, readOnly = false, parentLifecycle = 'active', onChanged, slots = {} }: {
  domain: AssetDomainRecord
  services: AssetServiceRecord[]
  readOnly?: boolean
  parentLifecycle?: string
  onChanged?: (() => void) | undefined
  slots?: DossierSlots
}) {
  const [open, setOpen] = useState(false)
  const location = useLocation()
  const name = domainResourceName(domain)
  const serviceId = domain.service_id?.trim() ?? ''
  const probe = domain.target_id?.trim() ?? ''
  const service = services.find((item) => item.service_id === serviceId)
  const address = (slots.address ?? (domain as AssetDomainRecord & { address?: string }).address ?? '').trim()
  return (
    <VPSObjectCard
      icon={domain.https_enabled ? 'lock' : 'globe'}
      name={name}
      mono
      id={domain.domain_id}
      tone={domain.status === 'active' ? 'ok' : 'idle'}
      status={domainResourceStatus(domain)}
      sub={domain.purpose.trim() || '未记录用途'}
      actions={!readOnly ? <><Button variant="ghost" size="sm" onClick={() => setOpen(true)}>更正状态</Button>{slots.actions}</> : null}
    >
      {address ? (
        <div className="as-entry">
          <span className="as-entry__label">承载地址</span>
          <code>{address}</code>
          <VPSCopyValueButton value={address} label="承载地址" />
        </div>
      ) : null}
      <Facts columns={3} items={[
        !address && slots.since && { label: '承载地址', value: '未记录' },
        { label: '关联服务', value: serviceId ? <span>{service ? <>{serviceResourceName(service)} <span className="mono">{serviceId}</span></> : serviceId}</span> : '未关联' },
        { label: '关联入口探测', value: probe ? <Link className="text-link" to={`/targets/${encodeURIComponent(probe)}`} state={location.state}>{probe}</Link> : '未关联' },
        { label: 'HTTPS', value: domain.https_enabled ? '已启用' : '未记录' },
        { label: '注册商', value: domain.registrar.trim() || '未记录' },
        { label: '过期日期', value: domain.expires_at?.slice(0, 10) || '未记录' },
        { label: '续费', value: domain.auto_renew ? '自动续费' : '手工续费' },
        { label: '记录 ID', value: <span className="mono">{domain.domain_id}</span> },
        slots.since && { label: '开始承载', value: <span className="mono">{slots.since}</span> },
        domain.labels.length > 0 && { label: '标签', value: domain.labels.join('、') },
        domain.note.trim() && { label: '备注', value: domain.note, wide: true },
      ]} />
      {slots.footer}
      {open ? (
        <DependencyStatusCorrection open kind="domain" objectId={domain.domain_id} displayName={name} currentStatus={domain.status} parentLifecycle={parentLifecycle}
          onClose={() => setOpen(false)} onCompleted={() => { setOpen(false); onChanged?.() }} />
      ) : null}
    </VPSObjectCard>
  )
}
