import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Icon, Notice, type Tone } from '../../ui'

import { Button, Input, Select } from '../../components/atoms'
import { createVPSFollowup, endVPSAssociation, linkVPSAssociation, listAssetDomains, listAssetServices, listTargets, listVPSAssociations, listVPSFollowups, resolveVPSFollowup } from '../../lib/api'
import { READ_ONLY_PREVIEW } from '../../lib/readOnlyPreview'
import type { VPSAssociationRecord, VPSFollowupRecord } from '../../lib/types'
import { VPSFormSection } from './VPSDetailDialog'
import { VPSObjectCard } from './VPSObjectCard'
import type { DossierSlots } from './VPSServicesSection'
import { When } from './VPSWhen'
import './VPSDialogs.css'

const FOLLOWUPS: Record<VPSFollowupRecord['status'], { label: string; tone: Tone }> = {
  pending: { label: '待核对', tone: 'notice' }, resolved: { label: '已解决', tone: 'ok' }, ignored: { label: '已忽略', tone: 'idle' },
}

type Props = {
  vpsId: string
  archived?: boolean
  kind: 'service' | 'domain' | 'followups'
  onChanged?: () => void
  /** 对象档案与关联合并显示；没有档案时退回名称与地址。 */
  objectIds?: string[]
  renderObject?: (objectId: string, slots: DossierSlots) => ReactNode
  toolbar?: ReactNode
}

/** Each mounted workspace owns one VPS; late responses cannot cross that boundary. */
export function VPSLifecycleWorkspace(props: Props) {
  return <OwnedWorkspace key={`${props.vpsId}:${props.kind}`} {...props} />
}

function OwnedWorkspace({ vpsId, archived = false, kind, onChanged, objectIds = [], renderObject, toolbar }: Props) {
  const [rows, setRows] = useState<VPSAssociationRecord[]>([])
  const [followups, setFollowups] = useState<VPSFollowupRecord[]>([])
  const [options, setOptions] = useState<Array<{ id: string; name: string }>>([])
  const [targets, setTargets] = useState<Array<{ id: string; name: string }>>([])
  const [services, setServices] = useState<Array<{ id: string; name: string }>>([])
  const [link, setLink] = useState({ selected: '', targetId: '', serviceId: '', address: '', port: '' })
  const [migration, setMigration] = useState({ summary: '', target: '', result: '' })
  const [adding, setAdding] = useState(false)
  const [handlingId, setHandlingId] = useState('')
  const [reason, setReason] = useState('')
  const [error, setError] = useState('')
  const [catalogWarning, setCatalogWarning] = useState('')
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState(false)
  const [revision, setRevision] = useState(0)
  const live = useRef(true)
  const writeLock = useRef(false)
  const writable = (!archived || kind === 'followups') && !READ_ONLY_PREVIEW
  const noun = kind === 'service' ? '服务' : '域名'

  useEffect(() => { live.current = true; return () => { live.current = false } }, [])
  useEffect(() => {
    let active = true
    const load = async () => {
      try {
        if (kind === 'followups') {
          const result = await listVPSFollowups(vpsId)
          if (active) setFollowups(result)
        } else {
          const [associationResult, objectResult, targetResult, serviceResult] = await Promise.allSettled([
            listVPSAssociations(vpsId, kind),
            kind === 'service' ? listAssetServices() : listAssetDomains(),
            archived ? Promise.resolve([]) : listTargets(),
            !archived && kind === 'domain' ? listAssetServices({ vps_id: vpsId }) : Promise.resolve([]),
          ])
          if (!active) return
          if (associationResult.status === 'rejected') throw associationResult.reason
          setRows(associationResult.value)
          setCatalogWarning([objectResult, targetResult, serviceResult].some((result) => result.status === 'rejected') ? '部分对象或探测目录暂不可用；关联历史已保留，可重试补全。' : '')
          setTargets(targetResult.status === 'fulfilled' ? targetResult.value.map((item) => ({ id: item.target_id, name: item.name })) : [])
          setServices(serviceResult.status === 'fulfilled' ? serviceResult.value.map((item) => ({ id: item.service_id, name: item.name })) : [])
          setOptions(objectResult.status === 'fulfilled'
            ? objectResult.value.map((item) => ('domain_id' in item ? { id: item.domain_id, name: item.domain_name } : { id: item.service_id, name: item.name }))
            : [])
        }
        if (active) setError('')
      } catch (err) { if (active) setError(err instanceof Error ? err.message : '加载失败') }
      finally { if (active) setLoading(false) }
    }
    void load()
    return () => { active = false }
  }, [archived, kind, revision, vpsId])

  const reload = () => setRevision((value) => value + 1)
  async function mutate(action: () => Promise<unknown>) {
    if (READ_ONLY_PREVIEW || writeLock.current) return
    writeLock.current = true
    setBusy(true)
    setError('')
    try {
      await action()
      if (!live.current) return
      setReason(''); setHandlingId(''); setAdding(false)
      setLink({ selected: '', targetId: '', serviceId: '', address: '', port: '' })
      setMigration({ summary: '', target: '', result: '' })
      reload()
      onChanged?.()
    } catch (err) { if (live.current) setError(err instanceof Error ? err.message : '操作失败') }
    finally { writeLock.current = false; if (live.current) setBusy(false) }
  }
  const handle = (id: string) => { setHandlingId(id); setReason('') }

  if (loading && kind === 'followups') return <p className="as-empty" role="status">正在加载关联与跟进记录…</p>

  const alerts = (
    <>
      {error ? <Notice tone="critical" action={<Button size="sm" variant="ghost" onClick={reload}>重试</Button>}>{error}</Notice> : null}
      {catalogWarning ? <Notice tone="alert" action={<Button size="sm" variant="ghost" onClick={reload}>重试目录</Button>}>{catalogWarning}</Notice> : null}
    </>
  )

  if (kind === 'followups') {
    const pending = followups.filter((item) => item.status === 'pending')
    return (
      <section className="as-work" aria-label="跟进事项">
        {alerts}
        {writable ? (
          <div className="as-tools">
            <p>{pending.length > 0 ? `${pending.length} 项待核对` : '没有待核对事项'}</p>
            {adding ? null : <Button size="sm" variant="secondary" onClick={() => setAdding(true)}><Icon name="plus" size={14} />新增迁移跟进</Button>}
          </div>
        ) : followups.length === 0 ? <p className="as-empty">暂无跟进事项。</p> : null}
        {adding ? (
          <div className="as-inline">
            <Input label="新增跟进事项" value={migration.summary} disabled={busy} autoFocus onChange={(event) => setMigration({ ...migration, summary: event.target.value })} />
            <div className="as-inline__pair">
              <Input label="迁移目标 VPS（名称或标识）" value={migration.target} disabled={busy} onChange={(event) => setMigration({ ...migration, target: event.target.value })} />
              <Input label="迁移结果" value={migration.result} disabled={busy} onChange={(event) => setMigration({ ...migration, result: event.target.value })} />
            </div>
            <div className="as-inline__do">
              <span>只记录计划，不会自动执行迁移。</span>
              <Button size="sm" variant="ghost" disabled={busy} onClick={() => setAdding(false)}>取消</Button>
              <Button size="sm" disabled={busy || !migration.summary.trim()} onClick={() => void mutate(() => createVPSFollowup(vpsId, { kind: 'migration', summary: migration.summary.trim(), details: { source_vps_id: vpsId, target_vps: migration.target.trim(), result: migration.result.trim() } }))}>记录迁移跟进</Button>
            </div>
          </div>
        ) : null}
        <ul className="as-objects">
          {[...pending, ...followups.filter((item) => item.status !== 'pending')].map((item) => (
            <VPSObjectCard
              key={item.followup_id}
              icon={item.status === 'pending' ? 'flag' : 'check'}
              name={item.summary}
              tone={FOLLOWUPS[item.status]?.tone ?? 'idle'}
              status={FOLLOWUPS[item.status]?.label ?? item.status}
              sub={<When value={item.created_at} />}
              actions={item.status === 'pending' && writable && handlingId !== item.followup_id ? <Button size="sm" variant="secondary" disabled={busy} onClick={() => handle(item.followup_id)}>处理</Button> : null}
            >
              {item.kind === 'migration' ? (
                <div className="as-move">
                  <span>{String(item.details.source_vps_id ?? vpsId)}</span><Icon name="arrowRight" size={15} /><span>{String(item.details.target_vps || '目标待记录')}</span>
                  <small>{String(item.details.result || '结果待跟进')}</small>
                </div>
              ) : null}
              {item.resolution_reason ? <p className="as-object__note">{item.resolution_reason}<small>{item.resolved_by} {item.resolved_at ? <When value={item.resolved_at} /> : null}</small></p> : null}
              {handlingId === item.followup_id ? (
                <div className="as-inline">
                  <Input label="处理原因" value={reason} disabled={busy} autoFocus onChange={(event) => setReason(event.target.value)} />
                  <div className="as-inline__do">
                    <Button size="sm" variant="ghost" disabled={busy} onClick={() => handle('')}>取消</Button>
                    <Button size="sm" variant="secondary" disabled={busy || !reason.trim()} onClick={() => void mutate(() => resolveVPSFollowup(vpsId, item.followup_id, 'ignored', reason.trim()))}>忽略</Button>
                    <Button size="sm" disabled={busy || !reason.trim()} onClick={() => void mutate(() => resolveVPSFollowup(vpsId, item.followup_id, 'resolved', reason.trim()))}>解决</Button>
                  </div>
                </div>
              ) : null}
            </VPSObjectCard>
          ))}
        </ul>
      </section>
    )
  }

  const current = rows.filter((row) => !row.ended_at)
  const past = rows.filter((row) => row.ended_at)
  const linked = new Set(current.map((row) => row.object_id))
  const nameOf = (id: string) => options.find((option) => option.id === id)?.name ?? id
  const place = (row: VPSAssociationRecord) => [row.address, row.port].filter(Boolean).join(':')
  const badPort = Boolean(link.port && (!Number.isInteger(Number(link.port)) || Number(link.port) < 1 || Number(link.port) > 65535))
  const picker = (label: string, value: string, empty: string, items: Array<{ id: string; name: string }>, onPick: (id: string) => void) => (
    <Select label={label} value={value} disabled={busy} onChange={(event) => onPick(event.target.value)}>
      <option value="">{empty}</option>
      {items.map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}
    </Select>
  )

  return (
    <section className="as-work" aria-label="当前及历史关联">
      {loading ? <p className="as-empty" role="status">正在加载关联与跟进记录…</p> : alerts}
      {writable && !loading ? (
        <div className="as-tools">
          <p>{current.length > 0 ? `${current.length} 项正在这台 VPS 上` : `这台 VPS 上还没有${noun}`}</p>
          {adding ? null : <Button size="sm" variant="ghost" onClick={() => setAdding(true)}><Icon name="link" size={14} />关联已有{noun}</Button>}
          {toolbar}
        </div>
      ) : null}
      {adding && writable ? (
        <div className="as-inline as-form">
          <VPSFormSection title={`关联已有${noun}`}>
            <div className="is-wide">{picker(`已有${noun}`, link.selected, '请选择对象', options.filter((option) => !linked.has(option.id)), (selected) => setLink({ ...link, selected }))}</div>
            <Input label="此 VPS 上的承载地址" value={link.address} disabled={busy} onChange={(event) => setLink({ ...link, address: event.target.value })} />
            {kind === 'service'
              ? <Input label="端口" type="number" min={1} max={65535} value={link.port} disabled={busy} {...(badPort ? { error: '端口必须为 1 到 65535' } : {})} onChange={(event) => setLink({ ...link, port: event.target.value })} />
              : picker('此 VPS 上的服务', link.serviceId, '不关联服务', services, (serviceId) => setLink({ ...link, serviceId }))}
            {picker('此关联的入口探测', link.targetId, '不关联探测', targets, (targetId) => setLink({ ...link, targetId }))}
          </VPSFormSection>
          <div className="as-inline__do">
            <Button size="sm" variant="ghost" disabled={busy} onClick={() => setAdding(false)}>取消</Button>
            <Button size="sm" disabled={busy || !link.selected || badPort} onClick={() => void mutate(() => linkVPSAssociation(vpsId, kind, { object_id: link.selected, address: link.address.trim(), ...(link.port ? { port: Number(link.port) } : {}), ...(link.targetId ? { target_id: link.targetId } : {}), ...(link.serviceId ? { service_id: link.serviceId } : {}) }))}>关联到此 VPS</Button>
          </div>
        </div>
      ) : null}
      {!loading && rows.length === 0 && objectIds.length === 0 && !writable ? <p className="as-empty">暂无关联。</p> : null}
      {current.length + objectIds.length > 0 ? (
        <ul className="as-objects">
          {current.map((row) => {
            const ending = handlingId === row.association_id
            const actions = writable && !ending ? <Button size="sm" variant="ghost" disabled={busy} onClick={() => handle(row.association_id)}>结束关联</Button> : null
            const footer = ending ? (
              <div className="as-inline">
                <Input label="结束关联原因" value={reason} disabled={busy} autoFocus onChange={(event) => setReason(event.target.value)} />
                <div className="as-inline__do">
                  <span>{noun}本身和其他 VPS 上的关联不受影响。</span>
                  <Button size="sm" variant="ghost" disabled={busy} onClick={() => handle('')}>取消</Button>
                  <Button size="sm" variant="danger" disabled={busy || !reason.trim()} onClick={() => void mutate(() => endVPSAssociation(vpsId, kind, row.association_id, reason.trim()))}>结束此关联</Button>
                </div>
              </div>
            ) : null
            const since = <When value={row.started_at} />
            const dossier = renderObject?.(row.object_id, { actions, footer, since, address: row.address, port: row.port ?? null })
            return dossier ?? (
              <VPSObjectCard key={row.association_id} icon={kind === 'service' ? 'server' : 'globe'} name={nameOf(row.object_id)} id={row.object_id} tone="ok" status="当前" sub={place(row)} actions={actions}>
                <p className="as-object__note"><small>自 <span className="mono">{since}</span></small></p>
                {footer}
              </VPSObjectCard>
            )
          })}
          {objectIds.filter((id) => !linked.has(id)).map((id) => renderObject?.(id, {}))}
        </ul>
      ) : null}
      {past.length > 0 ? (
        <details className="as-past" open={!writable}>
          <summary>历史关联 <b className="hf-count">{past.length}</b></summary>
          <ul>
            {past.map((row) => (
              <li key={row.association_id}>
                <span title={row.object_id}>{nameOf(row.object_id)}<small className="mono">{place(row)}</small></span>
                <span><span className="mono"><When value={row.started_at} /></span> 至 <span className="mono"><When value={row.ended_at} /></span></span>
                <p>{row.end_reason}<small>{row.ended_by}</small></p>
                {Object.keys(row.snapshot ?? {}).length > 0 ? (
                  <details>
                    <summary>关联结束时的事实</summary>
                    <dl>{Object.entries(row.snapshot).map(([key, value]) => <div key={key}><dt className="mono">{key}</dt><dd>{typeof value === 'string' || typeof value === 'number' || typeof value === 'boolean' ? String(value) : JSON.stringify(value)}</dd></div>)}</dl>
                  </details>
                ) : null}
              </li>
            ))}
          </ul>
        </details>
      ) : null}
    </section>
  )
}
