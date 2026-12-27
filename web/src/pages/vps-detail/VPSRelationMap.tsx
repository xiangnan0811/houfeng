import { useEffect, useMemo, useState } from 'react'
import { Link, useLocation } from 'react-router-dom'
import { Icon, Notice, toneOf } from '../../ui'

import { Button, Timestamp } from '../../components/atoms'
import { listTargets } from '../../lib/api'
import type { AssetDomainRecord, AssetServiceRecord, TargetRecord } from '../../lib/types'
import type { ResourceState } from './hooks/useVPSDetailResources'
import { VPSCopyValueButton } from './VPSCopyValueButton'
import { domainResourceName, domainResourceStatus, httpHref, serviceResourceName, serviceResourceStatus, serviceResourceType } from './vpsDetailResourcePresentation'

type Props = {
  services: ResourceState<AssetServiceRecord>
  domains: ResourceState<AssetDomainRecord>
  onRetry: (kind: 'services' | 'domains') => void
  onOpen: (kind: 'services' | 'domains') => void
  onAdd?: ((kind: 'service' | 'domain') => void) | undefined
}
type Path = { key: string; service: AssetServiceRecord | null; domains: AssetDomainRecord[]; targets: string[] }

function buildPaths(services: AssetServiceRecord[], domains: AssetDomainRecord[]): Path[] {
  const targetsOf = (rows: Array<{ target_id?: string | null }>) => [...new Set(rows.flatMap((row) => row.target_id?.trim() || []))]
  const paths = services.map((service): Path => {
    const own = domains.filter((domain) => domain.service_id === service.service_id)
    return { key: service.service_id, service, domains: own, targets: targetsOf([service, ...own]) }
  })
  const known = new Set(services.map((service) => service.service_id))
  for (const domain of domains) {
    if (!domain.service_id || !known.has(domain.service_id)) paths.push({ key: domain.domain_id, service: null, domains: [domain], targets: targetsOf([domain]) })
  }
  return paths
}

/** 从域名到服务再到入口探测的访问路径；一行就是一条对外入口。 */
export function VPSRelationMap({ services, domains, onRetry, onOpen, onAdd }: Props) {
  const paths = useMemo(() => buildPaths(services.items, domains.items), [services.items, domains.items])
  const needsTargets = paths.some((path) => path.targets.length > 0)
  const [targets, setTargets] = useState<ReadonlyMap<string, TargetRecord>>(new Map())
  useEffect(() => {
    if (!needsTargets) return
    let live = true
    // 目录不可用时仍以探测标识显示入口，不阻塞关联信息。
    listTargets().then((rows) => { if (live) setTargets(new Map(rows.map((row) => [row.target_id, row]))) }, () => {})
    return () => { live = false }
  }, [needsTargets, paths])

  const kinds = [
    { kind: 'services' as const, state: services, label: '服务' },
    { kind: 'domains' as const, state: domains, label: '域名' },
  ]
  const loading = kinds.some(({ state }) => state.status === 'loading')
  const ready = kinds.every(({ state }) => state.status === 'ready')

  return (
    <>
      <header className="hf-panel__head">
        <h2 id="vps-section-relations-title">服务与域名</h2>
        <div className="hf-panel__action">
          {kinds.map(({ kind, state, label }) => (
            <Button key={kind} size="sm" variant="ghost" aria-label={`查看${label}`} onClick={() => onOpen(kind)}>
              {label}{state.status !== 'ready' && state.items.length === 0 ? null : <b className="hf-count">{state.items.length}</b>}
            </Button>
          ))}
        </div>
      </header>
      {kinds.map(({ kind, state, label }) => state.status === 'error' ? (
        <Notice key={kind} tone="alert" action={<Button size="sm" variant="ghost" aria-label={`重试 ${label}`} onClick={() => onRetry(kind)}>重试</Button>}>
          {state.error || `${label}暂不可用，请稍后重试。`}
        </Notice>
      ) : state.status === 'loading' ? <p key={kind} className="as-empty" role="status">正在加载{label}…</p>
        : state.items.length === 0 && !ready ? <p key={kind} className="as-empty">暂无{label}</p> : null)}
      {paths.length > 0 ? (
        <div className="as-map">
          <div className="as-map__cols" aria-hidden="true"><span>域名</span><span>服务</span><span>入口探测</span></div>
          <ul>
            {paths.map((path) => (
              <li key={path.key} className="as-route">
                <div className="as-route__stop">
                  {path.domains.map((domain) => <DomainNode key={domain.domain_id} domain={domain} onOpen={() => onOpen('domains')} />)}
                  {path.domains.length === 0 ? <p className="as-node as-node--none">无域名</p> : null}
                </div>
                <div className="as-route__stop">
                  {path.service ? <ServiceNode service={path.service} onOpen={() => onOpen('services')} /> : <p className="as-node as-node--none">未关联服务</p>}
                </div>
                <div className="as-route__stop">
                  {path.targets.map((id) => <ProbeNode key={id} id={id} target={targets.get(id)} />)}
                  {path.targets.length === 0 ? <p className="as-node as-node--none">未探测</p> : null}
                </div>
              </li>
            ))}
          </ul>
        </div>
      ) : !loading && ready ? (
          <div className="as-connect">
            <Icon name="link" size={24} />
            <p><strong>还没有登记承载内容</strong>登记服务与域名后，可以看到对外入口与探测是否齐全。</p>
            {onAdd ? <><Button variant="secondary" onClick={() => onAdd('service')}>新增服务</Button><Button variant="ghost" onClick={() => onAdd('domain')}>新增域名</Button></> : null}
          </div>
        ) : null}
    </>
  )
}

function DomainNode({ domain, onOpen }: { domain: AssetDomainRecord; onOpen: () => void }) {
  const name = domainResourceName(domain)
  const notes = [domain.status === 'active' ? '' : domainResourceStatus(domain), domain.purpose.trim()]
  return (
    <div className={domain.status === 'active' ? 'as-node' : 'as-node is-quiet'}>
      <Icon name={domain.https_enabled ? 'lock' : 'globe'} />
      <div>
        <button type="button" className="mono" aria-label={`查看关联域名：${name}`} onClick={onOpen}>{name}</button>
        <small>{notes.filter(Boolean).join(' · ') || '未记录用途'}</small>
      </div>
      <VPSCopyValueButton value={name} label="域名" />
    </div>
  )
}

function ServiceNode({ service, onOpen }: { service: AssetServiceRecord; onOpen: () => void }) {
  const name = serviceResourceName(service)
  const url = service.url.trim()
  const href = httpHref(url)
  return (
    <div className={service.status === 'active' ? 'as-node' : 'as-node is-quiet'}>
      <Icon name="server" />
      <div>
        <button type="button" aria-label={`查看关联服务：${name}`} title={url} onClick={onOpen}>{name}</button>
        <small>{[serviceResourceStatus(service), serviceResourceType(service), service.port == null ? '' : `端口 ${service.port}`].filter(Boolean).join(' · ')}</small>
      </div>
      {url ? <VPSCopyValueButton value={url} label="入口" /> : null}
      {href ? <a className="as-copy" href={href} target="_blank" rel="noreferrer" aria-label={`打开入口 ${url}`} title={url}><Icon name="external" size={14} /></a> : null}
    </div>
  )
}

function ProbeNode({ id, target }: { id: string; target: TargetRecord | undefined }) {
  const location = useLocation()
  const tone = toneOf(target && (target.run_status === '启用' ? target.current_health_status : target.run_status))
  return (
    <Link className="as-node as-node--probe" data-tone={tone} to={`/targets/${encodeURIComponent(id)}`} state={location.state} title={target?.current_primary_issue_summary || undefined}>
      <i aria-hidden="true" />
      <div>
        <span>{target?.name ?? id}</span>
        {target ? <small>{target.run_status === '启用' ? target.current_health_status : target.run_status}{target.last_success_at ? <> · <Timestamp value={target.last_success_at} mode="relative" /></> : null}</small> : null}
      </div>
      <Icon name="right" size={14} />
    </Link>
  )
}
