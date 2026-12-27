import { useState, type ReactNode } from 'react'
import { Link, useLocation } from 'react-router-dom'
import { Facts, Icon } from '../../ui'

import { Button } from '../../components/atoms'
import { DependencyStatusCorrection } from '../../components/DependencyStatusCorrection'
import type { AssetServiceRecord } from '../../lib/types'
import { httpHref, serviceResourceName, serviceResourceStatus, serviceResourceType } from './vpsDetailResourcePresentation'
import { VPSCopyValueButton } from './VPSCopyValueButton'
import { VPSObjectCard } from './VPSObjectCard'

export type DossierSlots = {
  actions?: ReactNode
  since?: ReactNode
  footer?: ReactNode
  address?: string
  port?: number | null
}

export function ServiceDossier({ service, readOnly = false, parentLifecycle = 'active', onChanged, slots = {} }: {
  service: AssetServiceRecord
  readOnly?: boolean
  parentLifecycle?: string
  onChanged?: (() => void) | undefined
  slots?: DossierSlots
}) {
  const [open, setOpen] = useState(false)
  const location = useLocation()
  const url = service.url.trim() || slots.address?.trim() || ''
  const port = service.port ?? slots.port ?? null
  const href = httpHref(url)
  const probe = service.target_id?.trim() ?? ''
  const name = serviceResourceName(service)
  return (
    <VPSObjectCard
      icon="server"
      name={name}
      id={service.service_id}
      tone={service.status === 'active' ? 'ok' : 'idle'}
      status={serviceResourceStatus(service)}
      sub={serviceResourceType(service)}
      actions={!readOnly ? <><Button variant="ghost" size="sm" onClick={() => setOpen(true)}>更正状态</Button>{slots.actions}</> : null}
    >
      {url ? (
        <div className="as-entry">
          <code>{url}</code>
          <VPSCopyValueButton value={url} label="入口" />
          {href ? <a className="as-copy" href={href} target="_blank" rel="noreferrer" aria-label="打开入口" title="打开入口"><Icon name="external" size={14} /></a> : null}
        </div>
      ) : null}
      <Facts columns={3} items={[
        !url && { label: '访问入口', value: '未记录' },
        { label: '端口', value: port ?? '未记录' },
        { label: '入口探测', value: probe ? <Link className="text-link" to={`/targets/${encodeURIComponent(probe)}`} state={location.state}>{probe}</Link> : '未关联' },
        { label: '记录 ID', value: <span className="mono">{service.service_id}</span> },
        slots.since && { label: '开始承载', value: <span className="mono">{slots.since}</span> },
        service.labels.length > 0 && { label: '标签', value: service.labels.join('、') },
        service.note.trim() && { label: '备注', value: service.note, wide: true },
      ]} />
      {slots.footer}
      {open ? (
        <DependencyStatusCorrection open kind="service" objectId={service.service_id} displayName={name} currentStatus={service.status} parentLifecycle={parentLifecycle}
          onClose={() => setOpen(false)} onCompleted={() => { setOpen(false); onChanged?.() }} />
      ) : null}
    </VPSObjectCard>
  )
}
