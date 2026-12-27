import { READ_ONLY_PREVIEW } from '../../lib/readOnlyPreview'
import { Link } from 'react-router-dom'
import { useEffect, useRef, useState } from 'react'
import { Button } from '../../components/atoms'
import { updateVPSAsset } from '../../lib/api'
import { VPS_AUTO_RENEW_CHECK_LABELS, type VPSAssetRecord, type VPSAutoRenewCheck } from '../../lib/types'
import { When } from './VPSWhen'
import './VPSDialogs.css'

export function VPSArchivedAmendment({ vps, onChanged }: { vps: VPSAssetRecord; onChanged: () => void }) {
  if (READ_ONLY_PREVIEW) return null
  return <OwnedAmendment key={`${vps.vps_id}:${vps.updated_at}`} vps={vps} onChanged={onChanged} />
}

function OwnedAmendment({ vps, onChanged }: { vps: VPSAssetRecord; onChanged: () => void }) {
  const savedCheck = vps.auto_renew_check ?? 'unchecked'
  const [check, setCheck] = useState<VPSAutoRenewCheck>(savedCheck)
  const [note, setNote] = useState(vps.note)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const live = useRef(true)
  const lock = useRef(false)
  useEffect(() => { live.current = true; return () => { live.current = false } }, [])
  const dirty = check !== savedCheck || note !== vps.note
  async function save() {
    if (lock.current) return
    lock.current = true; setBusy(true); setError('')
    try {
      await updateVPSAsset(vps.vps_id, { auto_renew_check: check, auto_renew_checked_at: check === 'unchecked' ? null : new Date().toISOString(), note }, { expectedUpdatedAt: vps.updated_at })
      if (live.current) onChanged()
    } catch (err) { if (live.current) setError(err instanceof Error ? err.message : '保存修订失败') }
    finally { lock.current = false; if (live.current) setBusy(false) }
  }
  const billingHref = `/subscriptions?vps_id=${encodeURIComponent(vps.vps_id)}&view=details`
  return (
    <section className="as-amend" aria-label="归档后核对与补充">
      <label className="input-field">
        <span className="input-field__label">服务商自动续费核对</span>
        <select className="input" aria-label="服务商自动续费核对" value={check} disabled={busy} onChange={(event) => setCheck(event.target.value as VPSAutoRenewCheck)}>
          {Object.entries(VPS_AUTO_RENEW_CHECK_LABELS).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
        </select>
        <span className="input-field__hint">{vps.auto_renew_checked_at ? <>上次核对 <When value={vps.auto_renew_checked_at} /></> : '归档不代表服务商已停止扣费，请登录服务商后台确认。'}</span>
      </label>
      <label className="input-field">
        <span className="input-field__label">归档后备注</span>
        <textarea className="input" rows={2} value={note} disabled={busy} placeholder="账单、退款与证据说明" onChange={(event) => setNote(event.target.value)} />
      </label>
      {error ? <p className="input-field__error" role="alert">{error}</p> : null}
      <div className="as-inline__do">
        <span className="as-amend__links"><Link className="text-link" to={`${billingHref}&create=1`}>补录账单</Link><Link className="text-link" to={billingHref}>修订账单 / 退款</Link></span>
        <Button size="sm" disabled={busy || (!dirty && check === 'unchecked')} onClick={() => void save()}>{busy ? '保存中…' : dirty ? '保存修订' : '确认仍为此结果'}</Button>
      </div>
    </section>
  )
}
