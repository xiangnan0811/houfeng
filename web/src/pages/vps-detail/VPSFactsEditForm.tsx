import { useEffect, useId, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { Link } from 'react-router-dom'

import { trimHostAddress } from '../../lib/hostAddress'
import { REVEAL_FIELD_EVENT } from './factFieldFocus'
import type { ProviderRecord } from '../../lib/types'
import { When } from './VPSWhen'
import './VPSFactsEditForm.css'
import { CountryCombo } from './CountryCombo'
import type { FactEditFormState } from './types'
import { AUTO_RENEW_CHECK_OPTIONS, USAGE_SUGGESTIONS } from './vpsDetailOptions'

const IMPORTANCE_OPTIONS: Array<[string, string]> = [
  ['low', '低'],
  ['normal', '普通'],
  ['high', '高'],
]

type VPSFactsEditFormProps = {
  formId: string
  draft: FactEditFormState
  providers: ProviderRecord[]
  providersLoading: boolean
  providersError: string | null
  submitting: boolean
  onDraftChange: (draft: FactEditFormState) => void
  onSubmit: (event: FormEvent<HTMLFormElement>) => void
  providerExtras?: ReactNode
  usageSuggestions?: string[]
}

// 服务商选项只显示名称与地区；内部 ID 仅在同名服务商需要区分时附上。
function providerOptionLabel(provider: ProviderRecord, providers: ProviderRecord[]): string {
  const parts = [provider.name]
  if (provider.country) parts.push(provider.country)
  if (providers.some((other) => other.provider_id !== provider.provider_id && other.name === provider.name)) {
    parts.push(provider.provider_id)
  }
  return parts.join(' · ')
}

function parseUsageTags(value: string): string[] {
  return [...new Set(value.split(/[,，]/).map((tag) => tag.trim()).filter(Boolean))]
}

// 快捷用途可再次点击取消，避免只能手动删文字。
function toggleUsageTag(tags: string[], tag: string): string[] {
  return tags.includes(tag) ? tags.filter((value) => value !== tag) : [...tags, tag]
}

function hasCustomSSH(draft: FactEditFormState) {
  const host = trimHostAddress(draft.sshHost)
  const port = draft.sshPort.trim()
  const ipv4 = trimHostAddress(draft.ipv4)
  return (Boolean(host) && host !== ipv4) || (Boolean(port) && port !== '22')
}

function scrollIntoPanelBody(el: HTMLElement | null) {
  if (!el || el.hidden) return
  const body = el.closest('.modal-body')
  if (!(body instanceof HTMLElement)) return
  const bodyRect = body.getBoundingClientRect()
  const rect = el.getBoundingClientRect()
  if (rect.height >= bodyRect.height - 16) {
    body.scrollTop += rect.top - bodyRect.top - 8
    return
  }
  if (rect.top < bodyRect.top + 4) {
    body.scrollTop += rect.top - bodyRect.top - 8
  } else if (rect.bottom > bodyRect.bottom - 4) {
    body.scrollTop += rect.bottom - bodyRect.bottom + 12
  }
}

export function VPSFactsEditForm({
  formId,
  draft,
  providers,
  providersLoading,
  providersError,
  submitting,
  onDraftChange,
  onSubmit,
  providerExtras,
  usageSuggestions = [],
}: VPSFactsEditFormProps) {
  const providerSelectId = useId()
  const countryId = useId()
  const usageId = useId()
  const importanceId = useId()
  const noteId = useId()
  const ipv6EnabledId = useId()
  const sshDiffersId = useId()
  const ipv6FieldRef = useRef<HTMLLabelElement>(null)
  const sshFieldsRef = useRef<HTMLDivElement>(null)
  const [ipv6Enabled, setIPv6Enabled] = useState(() => Boolean(draft.ipv6.trim()))
  const [sshHostDiffers, setSSHHostDiffers] = useState(() => hasCustomSSH(draft))
  const [scrollTarget, setScrollTarget] = useState<'ipv6' | 'ssh' | null>(null)

  const knownImportance = IMPORTANCE_OPTIONS.some(([value]) => value === draft.importance)
  const importanceValue = knownImportance ? draft.importance : (draft.importance || 'normal')

  useEffect(() => {
    if (!scrollTarget) return
    const el = scrollTarget === 'ipv6' ? ipv6FieldRef.current : sshFieldsRef.current
    const frame = window.requestAnimationFrame(() => {
      scrollIntoPanelBody(el)
      setScrollTarget(null)
    })
    return () => window.cancelAnimationFrame(frame)
  }, [scrollTarget])

  // 校验失败需要聚焦被隐藏的字段时，只切换可见性，不走开关的默认值逻辑，草稿与错误提示保持不变。
  function handleRevealRequest(event: Event) {
    const target = (event as CustomEvent<string>).detail
    if (target === 'ipv6') setIPv6Enabled(true)
    if (target === 'ssh') setSSHHostDiffers(true)
  }

  function handleProviderChange(providerID: string) {
    const provider = providers.find((item) => item.provider_id === providerID)
    onDraftChange({
      ...draft,
      providerID,
      providerName: provider ? provider.name : draft.providerName,
    })
  }

  const currentUsageTags = parseUsageTags(draft.usageTags)

  function updateIPv4(value: string) {
    onDraftChange({
      ...draft,
      ipv4: value,
      sshHost: sshHostDiffers || hasCustomSSH(draft) ? draft.sshHost : value,
    })
  }

  function updateIPv6Enabled(checked: boolean) {
    setIPv6Enabled(checked)
    if (checked) setScrollTarget('ipv6')
  }

  function updateSSHHostDiffers(checked: boolean) {
    setSSHHostDiffers(checked)
    if (!checked) return
    const host = trimHostAddress(draft.sshHost)
    const port = String(draft.sshPort).trim()
    if (!host || !port) {
      onDraftChange({
        ...draft,
        sshHost: host ? draft.sshHost : trimHostAddress(draft.ipv4),
        sshPort: port ? draft.sshPort : '22',
      })
    }
    setScrollTarget('ssh')
  }

  const filled = ([
    ['IPv6', draft.ipv6], ['单独 SSH', hasCustomSSH(draft)], ['产品名', draft.productName], ['系统', draft.osName], ['虚拟化', draft.virtualization],
    ['数据中心', draft.datacenter], ['区域', draft.region], ['来源', draft.acquisitionSource], ['订单号', draft.orderRef],
  ] as const).filter(([, value]) => value).map(([name]) => name)

  const providerHint = providersLoading
    ? '正在读取服务商…'
    : providersError
      ? `服务商不可用：${providersError}`
      : providers.length === 0
        ? '还没有服务商，可先创建或直接填写名称。'
        : '选择服务商会同步更新名称，仍可手动修改。'

  return (
    <form
      id={formId}
      className="vps-facts-form"
      autoComplete="off"
      onSubmit={onSubmit}
      ref={(form) => {
        if (!form) return undefined
        form.addEventListener(REVEAL_FIELD_EVENT, handleRevealRequest)
        return () => form.removeEventListener(REVEAL_FIELD_EVENT, handleRevealRequest)
      }}
    >
      <Group title="身份">
        <label className="field is-wide">
          <span className="field__label">VPS 名称</span>
          <input
            className="input input--name"
            value={draft.displayName}
            disabled={submitting}
            onChange={(event) => onDraftChange({ ...draft, displayName: event.target.value })}
          />
        </label>
        <label className="field is-wide">
          <span className="field__label">资产服务商</span>
          <select
            id={providerSelectId}
            className="input"
            aria-label="资产服务商"
            title={draft.providerID || undefined}
            value={draft.providerID}
            disabled={providersLoading || submitting}
            onChange={(event) => handleProviderChange(event.target.value)}
          >
            <option value="">未关联服务商</option>
            {providers.map((provider) => (
              <option key={provider.provider_id} value={provider.provider_id}>
                {providerOptionLabel(provider, providers)}
              </option>
            ))}
          </select>
          <span className={providersError ? 'field__hint is-error' : 'field__hint'}>
            {providerHint}
            {' '}
            <Link className="text-link" to="/providers">服务商列表</Link>
          </span>
        </label>
        {providerExtras ? <div className="is-wide">{providerExtras}</div> : null}
        <div className="field is-wide">
          <label className="field__label" htmlFor={usageId}>用途</label>
          <input
            id={usageId}
            className="input"
            aria-label="用途"
            value={draft.usageTags}
            disabled={submitting}
            placeholder="多个用途用逗号分隔"
            onChange={(event) => onDraftChange({ ...draft, usageTags: event.target.value })}
          />
          <div className="vps-facts-form__chips" role="group" aria-label="快捷选项">
            {[...new Set([...USAGE_SUGGESTIONS, ...usageSuggestions, ...currentUsageTags])].map((tag) => (
              <button
                key={tag}
                type="button"
                className="vps-facts-form__usage-chip"
                aria-pressed={currentUsageTags.includes(tag)}
                disabled={submitting}
                onClick={() => onDraftChange({ ...draft, usageTags: toggleUsageTag(currentUsageTags, tag).join(', ') })}
              >
                {tag}
              </button>
            ))}
          </div>
        </div>
        <div className="field">
          <label className="field__label" htmlFor={importanceId}>重要性</label>
          <select
            id={importanceId}
            className="input"
            aria-label="重要性"
            value={importanceValue}
            disabled={submitting}
            onChange={(event) => onDraftChange({ ...draft, importance: event.target.value })}
          >
            {IMPORTANCE_OPTIONS.map(([value, label]) => <option key={value} value={value}>{label}</option>)}
            {draft.importance && !knownImportance ? <option value={draft.importance}>{draft.importance}</option> : null}
          </select>
        </div>
        <Text label="标签" value={draft.labels} disabled={submitting} placeholder="用逗号分隔，例如 prod, edge" onChange={(labels) => onDraftChange({ ...draft, labels })} />
      </Group>

      <Group title="地址与位置">
        <Text label="IPv4" mono value={draft.ipv4} disabled={submitting} onChange={updateIPv4} />
        <CountryCombo id={countryId} value={draft.country} disabled={submitting} onChange={(country) => onDraftChange({ ...draft, country })} />
        <Text label="城市" value={draft.city} disabled={submitting} onChange={(city) => onDraftChange({ ...draft, city })} />
      </Group>

      <Group title="期限">
        <label className="field">
          <span className="field__label">有效期类型</span>
          <select className="input" value={draft.validityMode} disabled={submitting} onChange={(event) => onDraftChange({ ...draft, validityMode: event.target.value as FactEditFormState['validityMode'] })}>
            <option value="unknown">暂不确定</option>
            <option value="fixed">固定到期日</option>
            <option value="unlimited">无固定期限</option>
          </select>
        </label>
        {draft.validityMode === 'fixed' ? (
          <label className="field">
            <span className="field__label">VPS 到期日</span>
            <input className="input" type="date" value={draft.expiresAt} required disabled={submitting} onChange={(event) => onDraftChange({ ...draft, expiresAt: event.target.value })} />
          </label>
        ) : null}
        <label className="field is-wide">
          <span className="field__label">服务商自动续费</span>
          <select className="input" value={draft.autoRenewCheck} disabled={submitting} onChange={(event) => onDraftChange({ ...draft, autoRenewCheck: event.target.value as FactEditFormState['autoRenewCheck'], autoRenewCheckedAt: event.target.value === 'unchecked' ? '' : new Date().toISOString() })}>
            {AUTO_RENEW_CHECK_OPTIONS.map(([value, label]) => <option key={value} value={value}>{label}</option>)}
          </select>
          <span className="field__hint">按服务商控制台的实际设置填写，与续费意向分开保存。{draft.autoRenewCheckedAt ? <>核对于 <When value={draft.autoRenewCheckedAt} /></> : null}</span>
        </label>
      </Group>

      <Group title="备注">
        <label className="field is-wide">
          <span className="field__label">备注</span>
          <textarea id={noteId} className="input" rows={3} value={draft.note} disabled={submitting} onChange={(event) => onDraftChange({ ...draft, note: event.target.value })} />
        </label>
      </Group>

      <details className="opt">
        <summary>
          <span>可选设置</span>
          <small>{filled.length > 0 ? `已填：${filled.join('、')}` : 'IPv6、单独 SSH、规格、来源等'}</small>
        </summary>
        <Group title="网络与 SSH">
          <label className="tg is-wide" htmlFor={ipv6EnabledId}>
            <input id={ipv6EnabledId} type="checkbox" checked={ipv6Enabled} disabled={submitting} onChange={(event) => updateIPv6Enabled(event.target.checked)} />
            <span>启用 IPv6</span>
          </label>
          <label className="field is-wide" ref={ipv6FieldRef} hidden={!ipv6Enabled} data-revealed-by="ipv6">
            <span className="field__label">IPv6 地址</span>
            <input className="input mono" value={draft.ipv6} disabled={submitting} spellCheck={false} onChange={(event) => onDraftChange({ ...draft, ipv6: event.target.value })} />
          </label>
          <label className="tg is-wide" htmlFor={sshDiffersId}>
            <input id={sshDiffersId} type="checkbox" checked={sshHostDiffers} disabled={submitting} onChange={(event) => updateSSHHostDiffers(event.target.checked)} />
            <span>单独填写 SSH</span>
          </label>
          <div className="vps-facts-form__fields is-wide" ref={sshFieldsRef} hidden={!sshHostDiffers} data-revealed-by="ssh">
            <Text label="SSH Host" mono value={draft.sshHost} disabled={submitting} onChange={(sshHost) => onDraftChange({ ...draft, sshHost })} />
            <label className="field">
              <span className="field__label">SSH 端口</span>
              <input className="input mono" type="number" min={1} max={65535} value={draft.sshPort} disabled={submitting} onChange={(event) => onDraftChange({ ...draft, sshPort: event.target.value })} />
            </label>
          </div>
          <Text label="SSH 用户" mono value={draft.sshUser} disabled={submitting} onChange={(sshUser) => onDraftChange({ ...draft, sshUser })} />
        </Group>
        <Group title="规格与机房">
          <Text label="产品名" value={draft.productName} disabled={submitting} onChange={(productName) => onDraftChange({ ...draft, productName })} />
          <Text label="操作系统" value={draft.osName} disabled={submitting} onChange={(osName) => onDraftChange({ ...draft, osName })} />
          <Text label="虚拟化" value={draft.virtualization} disabled={submitting} onChange={(virtualization) => onDraftChange({ ...draft, virtualization })} />
          <Text label="数据中心" value={draft.datacenter} disabled={submitting} onChange={(datacenter) => onDraftChange({ ...draft, datacenter })} />
          <Text label="区域" value={draft.region} disabled={submitting} onChange={(region) => onDraftChange({ ...draft, region })} />
        </Group>
        <Group title="来源">
          <Text label="获取来源" value={draft.acquisitionSource} disabled={submitting} placeholder="购买、赠送、抽奖等" onChange={(acquisitionSource) => onDraftChange({ ...draft, acquisitionSource })} />
          <Text label="订单号" mono value={draft.orderRef} disabled={submitting} onChange={(orderRef) => onDraftChange({ ...draft, orderRef })} />
          <Text label="VPS 上的服务商名称" value={draft.providerName} disabled={submitting} onChange={(providerName) => onDraftChange({ ...draft, providerName })} />
        </Group>
      </details>
    </form>
  )
}

function Group({ title, children }: { title: string; children: ReactNode }) {
  return <section className="vps-facts-form__group"><h4>{title}</h4><div className="vps-facts-form__fields">{children}</div></section>
}

function Text({ label, value, onChange, disabled, mono, placeholder }: {
  label: string
  value: string
  onChange: (value: string) => void
  disabled: boolean
  mono?: boolean
  placeholder?: string
}) {
  return (
    <label className="field">
      <span className="field__label">{label}</span>
      <input className={mono ? 'input mono' : 'input'} value={value} disabled={disabled} placeholder={placeholder} {...(mono ? { spellCheck: false } : {})} onChange={(event) => onChange(event.target.value)} />
    </label>
  )
}
