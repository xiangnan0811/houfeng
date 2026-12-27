import { READ_ONLY_PREVIEW } from '../../lib/readOnlyPreview'
import { useEffect, useRef, useState } from 'react'
import { Icon, Notice, State, toneOf } from '../../ui'
import { Button, Input } from '../../components/atoms'
import { requestJSON } from '../../lib/apiRequest'
import './VPSDialogs.css'

type Review = { vps_id: string; active_action_id: string; preview_digest: string; resources: Array<{ kind: string; resource_id: string; name: string; control: string; shared: boolean; shared_vps_ids?: string[]; eligible: boolean }> }
export function VPSMaintenancePanel({ vpsId, onChanged, onClose }: { vpsId: string; onChanged: () => void; onClose?: () => void }) {
  if (READ_ONLY_PREVIEW) return null
  return <OwnedMaintenance key={vpsId} vpsId={vpsId} onChanged={onChanged} {...(onClose ? { onClose } : {})} />
}
function OwnedMaintenance({ vpsId, onChanged, onClose }: { vpsId: string; onChanged: () => void; onClose?: () => void }) {
  const [review, setReview] = useState<Review | null>(null)
  const [shared, setShared] = useState<string[]>([])
  const [reason, setReason] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [revision, setRevision] = useState(0)
  const mounted = useRef(true)
  const lock = useRef(false)
  useEffect(() => { mounted.current = true; return () => { mounted.current = false } }, [])
  useEffect(() => {
    let active = true
    void requestJSON<Review>(`/api/vps/${encodeURIComponent(vpsId)}/maintenance-review`).then((result) => {
      if (active) { setReview(result); setShared([]) }
    }).catch((err: unknown) => { if (active) setError(err instanceof Error ? err.message : '加载失败') })
    return () => { active = false }
  }, [vpsId, revision])
  async function submit() {
    if (!review || !reason.trim() || lock.current) return
    lock.current = true; setBusy(true); setError('')
    try {
      const result = await requestJSON<Review>(`/api/vps/${encodeURIComponent(vpsId)}/maintenance`, {
        method: review.active_action_id ? 'DELETE' : 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ reason: reason.trim(), ...(!review.active_action_id ? { preview_digest: review.preview_digest, confirmed_shared_target_ids: shared } : {}) }),
      })
      if (!mounted.current) return
      setReview(result); setReason(''); setShared([]); onChanged()
    } catch (err) { if (mounted.current) { setError(err instanceof Error ? err.message : '维护操作失败'); setReview(null); setRevision((value) => value + 1) } }
    finally { lock.current = false; if (mounted.current) setBusy(false) }
  }
  const active = Boolean(review?.active_action_id)
  return (
    <section className="as-work">
      {active ? <Notice tone="maintenance">维护进行中，相关告警已抑制，采集与心跳照常接收。</Notice> : null}
      {error ? <Notice tone="critical">{error}</Notice> : null}
      {!review ? (
        error ? <div className="as-inline__do">
          {onClose ? <Button size="sm" variant="ghost" onClick={onClose}>取消</Button> : null}
          <Button size="sm" variant="secondary" onClick={() => setRevision((value) => value + 1)}>重新加载维护范围</Button>
        </div> : <p className="as-empty" role="status">正在加载维护范围…</p>
      ) : (
        <>
          <h4 className="as-work__title">{active ? '本次涉及' : '将进入维护'}</h4>
          <ul className="as-scope">
            {review.resources.map((resource) => {
              const optional = resource.shared && resource.eligible && !active
              const chosen = shared.includes(resource.resource_id)
              const included = resource.eligible && (!resource.shared || chosen)
              const row = (
                <>
                  {optional ? <input aria-label={`同时维护共享探测 ${resource.name}`} type="checkbox" checked={chosen} disabled={busy} onChange={(event) => setShared((values) => (event.target.checked ? [...values, resource.resource_id] : values.filter((value) => value !== resource.resource_id)))} />
                    : <Icon name={resource.kind === 'target' ? 'target' : 'activity'} size={16} />}
                  <span>{resource.name}<small>{resource.shared ? `共享，涉及 ${(resource.shared_vps_ids ?? []).join('、')}` : '专属'}</small></span>
                  <State tone={toneOf(resource.control)}>{resource.control}</State>
                </>
              )
              return <li key={`${resource.kind}:${resource.resource_id}`} className={active || included ? undefined : 'is-out'}>{optional ? <label>{row}</label> : <div>{row}</div>}</li>
            })}
          </ul>
          <Input label="维护原因" value={reason} disabled={busy} onChange={(event) => setReason(event.target.value)} />
          <div className="as-inline__do">
            <span>{active ? '只解除本次维护，其他暂停和维护设置保留。' : ''}</span>
            {onClose ? <Button variant="secondary" disabled={busy} onClick={onClose}>取消</Button> : null}
            <Button disabled={busy || !reason.trim()} onClick={() => void submit()}>{active ? '结束本次维护' : '开始维护'}</Button>
          </div>
        </>
      )}
    </section>
  )
}
