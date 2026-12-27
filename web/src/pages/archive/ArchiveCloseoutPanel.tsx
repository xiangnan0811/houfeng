import { useEffect, useRef, useState } from 'react'

import { Button, Input } from '../../components/atoms'
import { createVPSFollowup, listVPSFollowups, resolveVPSFollowup, updateVPSAsset } from '../../lib/api'
import { READ_ONLY_PREVIEW } from '../../lib/readOnlyPreview'
import { VPS_AUTO_RENEW_CHECK_LABELS, type VPSAssetRecord, type VPSAutoRenewCheck, type VPSFollowupRecord } from '../../lib/types'
import { cx, Icon, Menu, Notice, Panel, State } from '../../ui'
import { archiveDayLabel } from './archivePageHelpers'

type Props = {
  vps: VPSAssetRecord
  onChanged: () => void
}

const CLOSED_AUTO_RENEW: Record<VPSAutoRenewCheck, boolean> = {
  disabled: true,
  never_enabled: true,
  unsupported: true,
  unchecked: false,
  enabled: false,
}

function formatFollowupDetails(item: VPSFollowupRecord): string {
  const details = item.details
  if (!details) return ''
  if (typeof details === 'string') return details
  if (typeof details === 'object') {
    const rec = details as Record<string, unknown>
    const parts: string[] = []
    if (rec.target_vps) parts.push(`迁往 ${String(rec.target_vps)}`)
    if (rec.result) parts.push(String(rec.result))
    if (parts.length > 0) return parts.join(' · ')
    return Object.entries(rec)
      .filter(([k, v]) => k !== 'source_vps_id' && v != null && String(v).trim() !== '')
      .map(([, v]) => String(v))
      .join(' · ')
  }
  return String(details)
}

export function ArchiveCloseoutPanel(props: Props) {
  return <ArchiveCloseoutDraft key={`${props.vps.vps_id}:${props.vps.updated_at}`} {...props} />
}

function ArchiveCloseoutDraft({ vps, onChanged }: Props) {
  const savedCheck = vps.auto_renew_check ?? 'unchecked'
  const [check, setCheck] = useState<VPSAutoRenewCheck>(savedCheck)
  const [note, setNote] = useState(vps.note)
  const [saving, setSaving] = useState(false)
  const [saveError, setSaveError] = useState('')

  const [followups, setFollowups] = useState<VPSFollowupRecord[]>([])
  const [fuLoading, setFuLoading] = useState(true)
  const [fuError, setFuError] = useState('')
  const [fuBusy, setFuBusy] = useState(false)
  const [addingFu, setAddingFu] = useState(false)
  const [fuDraft, setFuDraft] = useState({ summary: '', target: '', result: '' })
  const [resolvingId, setResolvingId] = useState<string | null>(null)
  const [resolveReason, setResolveReason] = useState('')
  const [fuRevision, setFuRevision] = useState(0)

  const mountedRef = useRef(true)
  const lockRef = useRef(false)

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
    }
  }, [])

  useEffect(() => {
    let active = true
    listVPSFollowups(vps.vps_id)
      .then((rows) => {
        if (!active) return
        setFollowups(rows)
        setFuError('')
      })
      .catch((err: unknown) => {
        if (active) setFuError(err instanceof Error ? err.message : '加载收尾事项失败')
      })
      .finally(() => {
        if (active) setFuLoading(false)
      })
    return () => {
      active = false
    }
  }, [vps.vps_id, fuRevision])

  const dirty = check !== savedCheck || note !== vps.note
  const autoRenewDone = CLOSED_AUTO_RENEW[check]

  async function saveAmendment() {
    if (READ_ONLY_PREVIEW || lockRef.current || !dirty) return
    lockRef.current = true
    setSaving(true)
    setSaveError('')
    try {
      await updateVPSAsset(
        vps.vps_id,
        {
          auto_renew_check: check,
          auto_renew_checked_at: check === 'unchecked' ? null : new Date().toISOString(),
          note,
        },
        { expectedUpdatedAt: vps.updated_at },
      )
      if (mountedRef.current) onChanged()
    } catch (err: unknown) {
      if (mountedRef.current) setSaveError(err instanceof Error ? err.message : '保存收尾修订失败')
    } finally {
      lockRef.current = false
      if (mountedRef.current) setSaving(false)
    }
  }

  async function handleResolveFollowup(followup: VPSFollowupRecord, status: 'resolved' | 'ignored', reasonText: string) {
    if (READ_ONLY_PREVIEW || fuBusy) return
    setFuBusy(true)
    setFuError('')
    try {
      await resolveVPSFollowup(
        vps.vps_id,
        followup.followup_id,
        status,
        reasonText.trim() || (status === 'resolved' ? '已核对完成' : '已忽略'),
      )
      if (mountedRef.current) {
        setResolvingId(null)
        setResolveReason('')
        setFuRevision((r) => r + 1)
      }
    } catch (err: unknown) {
      if (mountedRef.current) setFuError(err instanceof Error ? err.message : '更新事项失败')
    } finally {
      if (mountedRef.current) setFuBusy(false)
    }
  }

  async function handleCreateFollowup() {
    if (READ_ONLY_PREVIEW || fuBusy || !fuDraft.summary.trim()) return
    setFuBusy(true)
    setFuError('')
    try {
      await createVPSFollowup(vps.vps_id, {
        kind: 'migration',
        summary: fuDraft.summary.trim(),
        details: {
          source_vps_id: vps.vps_id,
          target_vps: fuDraft.target.trim(),
          result: fuDraft.result.trim(),
        },
      })
      if (mountedRef.current) {
        setFuDraft({ summary: '', target: '', result: '' })
        setAddingFu(false)
        setFuRevision((r) => r + 1)
      }
    } catch (err: unknown) {
      if (mountedRef.current) setFuError(err instanceof Error ? err.message : '添加事项失败')
    } finally {
      if (mountedRef.current) setFuBusy(false)
    }
  }

  const pendingFollowups = followups.filter((f) => f.status === 'pending').length
  const totalPending = (autoRenewDone ? 0 : 1) + pendingFollowups
  const billingHref = `/subscriptions?vps_id=${encodeURIComponent(vps.vps_id)}&view=details`

  return (
    <Panel
      flush
      title="收尾"
      count={totalPending > 0 ? totalPending : undefined}
      action={
        <Menu
          icon="more"
          variant="ghost"
          size="sm"
          ariaLabel="收尾与账单操作"
          groups={[
            {
              label: '账单修订',
              items: [
                { label: '补录账单', icon: 'plus', to: `${billingHref}&create=1` },
                { label: '修订账单 / 退款', icon: 'card', to: billingHref },
              ],
            },
            !READ_ONLY_PREVIEW ? {
              label: '跟进清单',
              items: [
                { label: '新增收尾事项', icon: 'check', onSelect: () => setAddingFu(true) },
              ],
            } : { items: [] },
          ]}
        />
      }
      aria-label="归档收尾清单"
    >
      <div className="ar-closeout">
        {/* 1. Provider auto-renew check row */}
        <div className="ar-check-row">
          <span className={cx('ar-circle', autoRenewDone && 'is-done')} aria-hidden="true">
            {autoRenewDone ? <Icon name="check" size={11} /> : null}
          </span>
          <div className="ar-check-row__body">
            <div className="ar-check-row__head">
              <label htmlFor="ar-auto-renew-select">服务商自动续费</label>
              <span className="hf-dim">
                {vps.auto_renew_checked_at ? `核于 ${archiveDayLabel(vps.auto_renew_checked_at).slice(5)}` : '未核对'}
              </span>
            </div>
            <select
              id="ar-auto-renew-select"
              className="input ar-check-select"
              value={check}
              disabled={saving || READ_ONLY_PREVIEW}
              onChange={(e) => setCheck(e.target.value as VPSAutoRenewCheck)}
            >
              {Object.entries(VPS_AUTO_RENEW_CHECK_LABELS).map(([val, lbl]) => (
                <option key={val} value={val}>{lbl}</option>
              ))}
            </select>
          </div>
        </div>

        {/* 2. Followup items (old volume release, migration checks, etc.) */}
        {fuLoading ? (
          <div className="ar-check-row hf-dim">正在读取跟进事项…</div>
        ) : followups.map((item) => {
          const done = item.status === 'resolved'
          const ignored = item.status === 'ignored'
          const editing = resolvingId === item.followup_id
          return (
            <div key={item.followup_id} className="ar-check-row">
              <button
                type="button"
                className={cx('ar-circle is-btn', done && 'is-done', ignored && 'is-ignored')}
                disabled={fuBusy || done || ignored || READ_ONLY_PREVIEW}
                aria-label={done ? `${item.summary} 已完成` : `完成 ${item.summary}`}
                onClick={() => {
                  if (item.status === 'pending') {
                    setResolvingId(editing ? null : item.followup_id)
                    setResolveReason('')
                  }
                }}
              >
                {done ? <Icon name="check" size={11} /> : ignored ? <Icon name="minus" size={11} /> : null}
              </button>
              <div className="ar-check-row__body">
                <div className="ar-check-row__head">
                  <span className={cx('ar-check-title', (done || ignored) && 'is-done')}>{item.summary}</span>
                  <State tone={item.status === 'pending' ? 'notice' : done ? 'ok' : 'idle'} mark="dot">
                    {item.status === 'pending' ? '待核对' : done ? '已解决' : '已忽略'}
                  </State>
                </div>
                {formatFollowupDetails(item) ? <span className="ar-check-sub">{formatFollowupDetails(item)}</span> : null}
                {item.resolution_reason ? <span className="ar-check-sub">结论：{item.resolution_reason}</span> : null}
                {editing ? (
                  <div className="ar-check-inline">
                    <input
                      className="input"
                      placeholder="核对结果（如：旧卷已释放）"
                      value={resolveReason}
                      disabled={fuBusy}
                      onChange={(e) => setResolveReason(e.target.value)}
                    />
                    <div className="hf-row">
                      <Button variant="primary" size="sm" disabled={fuBusy} onClick={() => void handleResolveFollowup(item, 'resolved', resolveReason)}>
                        标记完成
                      </Button>
                      <Button variant="ghost" size="sm" disabled={fuBusy} onClick={() => void handleResolveFollowup(item, 'ignored', resolveReason)}>
                        忽略
                      </Button>
                      <Button variant="ghost" size="sm" disabled={fuBusy} onClick={() => setResolvingId(null)}>
                        取消
                      </Button>
                    </div>
                  </div>
                ) : null}
              </div>
            </div>
          )
        })}

        {addingFu ? (
          <div className="ar-check-row">
            <div className="ar-check-row__body">
              <Input
                label="新增收尾事项"
                placeholder="例如：核对快照保留期并释放旧卷"
                value={fuDraft.summary}
                disabled={fuBusy}
                onChange={(e) => setFuDraft((c) => ({ ...c, summary: e.target.value }))}
              />
              <Input
                label="迁移目标 / 说明（可选）"
                placeholder="例如：Tokyo-01"
                value={fuDraft.target}
                disabled={fuBusy}
                onChange={(e) => setFuDraft((c) => ({ ...c, target: e.target.value }))}
              />
              <div className="hf-row">
                <Button variant="primary" size="sm" disabled={fuBusy || !fuDraft.summary.trim()} onClick={() => void handleCreateFollowup()}>
                  添加
                </Button>
                <Button variant="ghost" size="sm" disabled={fuBusy} onClick={() => setAddingFu(false)}>
                  取消
                </Button>
              </div>
            </div>
          </div>
        ) : null}

        {/* 3. Post-archive note */}
        <div className="ar-check-row ar-check-row--note">
          <div className="ar-check-row__body">
            <label className="ar-check-note-label" htmlFor="ar-note-input">归档后备注</label>
            <textarea
              id="ar-note-input"
              className="input ar-check-textarea"
              rows={2}
              placeholder="账单结清、退款或旧卷释放备注…"
              value={note}
              disabled={saving || READ_ONLY_PREVIEW}
              onChange={(e) => setNote(e.target.value)}
            />
          </div>
        </div>

        {saveError ? <div className="ar-closeout__err"><Notice tone="critical">{saveError}</Notice></div> : null}
        {fuError ? <div className="ar-closeout__err"><Notice tone="critical">{fuError}</Notice></div> : null}

        {/* Save bar appears ONLY when modified */}
        {dirty ? (
          <div className="ar-closeout__save">
            <span className="hf-dim">有未保存修改</span>
            <div className="hf-row">
              <Button
                variant="ghost"
                size="sm"
                disabled={saving}
                onClick={() => {
                  setCheck(savedCheck)
                  setNote(vps.note)
                  setSaveError('')
                }}
              >
                撤销
              </Button>
              <Button variant="primary" size="sm" disabled={saving} onClick={() => void saveAmendment()}>
                {saving ? '保存中…' : '保存'}
              </Button>
            </div>
          </div>
        ) : null}
      </div>
    </Panel>
  )
}
