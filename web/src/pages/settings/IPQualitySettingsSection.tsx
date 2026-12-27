import { type ReactNode, useState } from 'react'

import { Toggle } from '../../components/atoms'
import type { IPQualitySettings, IPQualitySourceCredential } from '../../lib/types'
import { Icon, Panel } from '../../ui'
import { UnitInput } from './parts'
import { durationText, wholeNumber } from './settingsText'
import type { SettingsIPQualityForm } from './types'

const SERVICES: Record<string, string> = {
  netflix: 'Netflix', chatgpt: 'ChatGPT', 'youtube-premium': 'YouTube Premium', 'amazon-prime-video': 'Prime Video', 'disney-plus': 'Disney+', tiktok: 'TikTok', reddit: 'Reddit',
}

/** 已保存的凭据只显示掩码；点“更换”才出现输入框，留空即保留。 */
function Credential({ name, note, credential, dirty, clear, onClear, clearLabel, children }: {
  name: string
  note: string
  credential: IPQualitySourceCredential
  dirty: boolean
  clear: boolean
  onClear: (clear: boolean) => void
  clearLabel: string
  children: ReactNode
}) {
  const [editing, setEditing] = useState(false)
  const [saved, setSaved] = useState(credential)
  if (saved !== credential) {
    // 保存成功后服务端返回新的凭据摘要，输入框随之收起。
    setSaved(credential)
    setEditing(false)
  }
  const open = !clear && (editing || dirty)
  return (
    <li className="st-credential">
      <span className={credential.configured && !clear ? 'st-credential__name is-set' : 'st-credential__name'}><b>{name}</b><small>{clear ? '保存后清除' : credential.configured ? `已配置 · ${credential.masked_summary}` : note}</small></span>
      <span className="st-credential__actions">
        {clear ? <button type="button" className="btn sm ghost" onClick={() => onClear(false)}>撤销</button> : (
          <>
            {open ? null : <button type="button" className="btn sm secondary" aria-label={`${credential.configured ? '更换' : '配置'} ${name}`} onClick={() => setEditing(true)}>{credential.configured ? '更换' : '配置'}</button>}
            {credential.configured ? <button type="button" className="btn sm ghost" aria-label={clearLabel} onClick={() => { setEditing(false); onClear(true) }}>清除</button> : null}
            {open && !credential.configured ? <button type="button" className="btn sm ghost" onClick={() => { setEditing(false); onClear(false) }}>取消</button> : null}
          </>
        )}
      </span>
      {open ? <span className="st-credential__inputs">{children}</span> : null}
    </li>
  )
}

export function IPQualitySettingsSection({ value, sources, onChange }: {
  value: SettingsIPQualityForm
  sources: IPQualitySettings['sources']
  onChange: (patch: Partial<SettingsIPQualityForm>) => void
}) {
  const selected = value.servicesText.split(',').map((item) => item.trim().toLowerCase()).filter(Boolean)
  const services = [...Object.keys(SERVICES), ...selected.filter((item) => !Object.hasOwn(SERVICES, item))]
  const frequency = wholeNumber(value.frequencySeconds)
  const stale = wholeNumber(value.staleAfterSeconds)
  const timeout = wholeNumber(value.timeoutSeconds)
  const cadence = !frequency || frequency < 60 ? '采集周期至少 60 秒'
    : !stale || stale < frequency ? '过期窗口不能短于采集周期'
      : `可连续错过 ${Math.floor(stale / frequency) - 1} 次采集，之后报告标为过期`

  function toggleService(name: string) {
    const next = selected.includes(name) ? selected.filter((item) => item !== name) : services.filter((item) => item === name || selected.includes(item))
    onChange({ servicesText: next.join(', ') })
  }

  return (
    <Panel
      id="st-ip-quality"
      title="IP 质量采集"
      meta="归属、风险、服务解锁与邮件连通性"
      action={<Toggle label="启用 IP 质量采集" checked={value.enabled} onChange={(enabled) => onChange({ enabled })} />}
    >
      <div className={value.enabled ? 'st-quality' : 'st-quality is-off'}>
        <div className="st-quality__cadence">
          <label className="st-field"><span>采集周期</span><UnitInput wide unit="秒" aria-label="IP 质量采集周期秒数" invalid={!frequency || frequency < 60} value={value.frequencySeconds} onChange={(e) => onChange({ frequencySeconds: e.target.value })} /><small>{frequency ? `每 ${durationText(frequency)}` : '—'}</small></label>
          <label className="st-field"><span>过期窗口</span><UnitInput wide unit="秒" aria-label="IP 质量过期窗口秒数" invalid={!stale || !frequency || stale < frequency} value={value.staleAfterSeconds} onChange={(e) => onChange({ staleAfterSeconds: e.target.value })} /><small>{stale ? durationText(stale) : '—'}</small></label>
          <label className="st-field"><span>请求超时</span><UnitInput wide unit="秒" aria-label="IP 质量请求超时秒数" invalid={!timeout || timeout > 300} value={value.timeoutSeconds} onChange={(e) => onChange({ timeoutSeconds: e.target.value })} /><small>最多 300 秒</small></label>
          <p className="st-dim">{cadence}</p>
        </div>
        <div className="st-quality__block">
          <h3>检测项目</h3>
          <div className="st-chips" role="group" aria-label="IP 质量采集服务集合">
            {services.map((name) => (
              <button key={name} type="button" className="st-chip" aria-pressed={selected.includes(name)} onClick={() => toggleService(name)}>{SERVICES[name] ?? name}</button>
            ))}
            <button type="button" className="st-chip" aria-pressed={value.mailEnabled} aria-label="检测邮局 25 端口连通性" onClick={() => onChange({ mailEnabled: !value.mailEnabled })}>邮局 25 端口</button>
          </div>
          {selected.length === 0 ? <p className="st-msg st-msg--error">至少选择一项服务。</p> : null}
        </div>
        <div className="st-quality__block">
          <h3>数据源凭据</h3>
          <ul className="st-credentials">
            <Credential name="ipapi.is" note="未配置" credential={sources.ipapi_is} dirty={value.ipapiKey !== ''} clear={value.ipapiClear} clearLabel="清除 ipapi.is Key" onClear={(ipapiClear) => onChange({ ipapiClear, ipapiKey: '' })}>
              <input className="input" aria-label="ipapi.is API Key" type="password" autoComplete="off" autoFocus={value.ipapiKey === ''} placeholder="API Key" value={value.ipapiKey} onChange={(e) => onChange({ ipapiKey: e.target.value, ipapiClear: false })} />
            </Credential>
            <Credential name="AbuseIPDB" note="未配置" credential={sources.abuseipdb} dirty={value.abuseipdbKey !== ''} clear={value.abuseipdbClear} clearLabel="清除 AbuseIPDB Key" onClear={(abuseipdbClear) => onChange({ abuseipdbClear, abuseipdbKey: '' })}>
              <input className="input" aria-label="AbuseIPDB API Key" type="password" autoComplete="off" autoFocus={value.abuseipdbKey === ''} placeholder="API Key" value={value.abuseipdbKey} onChange={(e) => onChange({ abuseipdbKey: e.target.value, abuseipdbClear: false })} />
            </Credential>
            <Credential
              name="MaxMind GeoLite"
              note="未配置 · 不配置也有默认检测"
              credential={sources.maxmind}
              dirty={value.maxmindAccountId !== '' || value.maxmindLicenseKey !== ''}
              clear={value.maxmindClear}
              clearLabel="清除 MaxMind GeoLite 账号 ID 与 License Key"
              onClear={(maxmindClear) => onChange({ maxmindClear, maxmindAccountId: '', maxmindLicenseKey: '' })}
            >
              <input className="input" aria-label="MaxMind GeoLite 账号 ID" inputMode="numeric" autoComplete="off" autoFocus={value.maxmindAccountId === '' && value.maxmindLicenseKey === ''} placeholder="账号 ID" value={value.maxmindAccountId} onChange={(e) => onChange({ maxmindAccountId: e.target.value, maxmindClear: false })} />
              <input className="input" aria-label="MaxMind GeoLite License Key" type="password" autoComplete="off" placeholder="License Key" value={value.maxmindLicenseKey} onChange={(e) => onChange({ maxmindLicenseKey: e.target.value, maxmindClear: false })} />
            </Credential>
          </ul>
        </div>
      </div>
      <p className="st-foot"><Icon name="lock" size={13} />保存后只显示掩码。检测报告与脱敏后的原始结果长期保留。</p>
    </Panel>
  )
}
