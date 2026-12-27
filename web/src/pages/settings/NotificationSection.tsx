import type { ReactNode } from 'react'

import { Toggle } from '../../components/atoms'
import type { SettingsRecord } from '../../lib/types'
import { FeishuFields } from './FeishuSettingsSection'
import { Icon, Panel } from '../../ui'
import type { NotificationChannel } from './settingsForm'
import { sourceLabel } from './settingsText'
import { TelegramFields } from './TelegramSettingsSection'
import type { SettingsFormState, SettingsIncidentDefaultsForm } from './types'

const TRIGGERS: { key: 'notifyOnStarted' | 'notifyOnEscalated' | 'notifyOnRecovered'; label: string; note: string; tone: string }[] = [
  { key: 'notifyOnStarted', label: '开始', note: '指标越过阈值或判定失联', tone: 'notice' },
  { key: 'notifyOnEscalated', label: '升级', note: '关注变为告警或严重', tone: 'critical' },
  { key: 'notifyOnRecovered', label: '恢复', note: '异常结束，回到正常', tone: 'ok' },
]

type RouteState = 'live' | 'pending' | 'off'

function routeState(effective: boolean, draft: boolean): RouteState {
  if (effective !== draft) return 'pending'
  return effective ? 'live' : 'off'
}

function Channel({ mark, name, route, state, draft, aside, children }: {
  mark: string
  name: string
  route: RouteState
  state: string
  draft?: string | null
  aside?: ReactNode
  children: ReactNode
}) {
  const cls = route === 'live' ? 'st-channel is-live' : route === 'pending' ? 'st-channel is-pending' : 'st-channel'
  return (
    <section className={cls} aria-label={name}>
      <header>
        <span className="st-channel__mark" aria-hidden="true">{mark}</span>
        <span className="st-channel__head">
          <span className="st-channel__title">
            <h3>{name}</h3>
            {draft ? <span className="st-channel__draft">{draft}</span> : null}
          </span>
          <span className="st-channel__state">{state}</span>
        </span>
        {aside}
      </header>
      <div className="st-channel__body">{children}</div>
    </section>
  )
}

/** 左侧是监控异常的触发时机，右侧是通知渠道；实线表示当前已生效的异常送达路径，琥珀虚线表示草稿待保存变更。 */
export function NotificationSection({ settings, form, channels, onChange, onIncident, onRequestRestore, onAdd }: {
  settings: SettingsRecord
  form: SettingsFormState
  channels: ReadonlySet<NotificationChannel>
  onChange: (patch: Partial<SettingsFormState>) => void
  onIncident: (patch: Partial<SettingsIncidentDefaultsForm>) => void
  onRequestRestore: () => void
  onAdd: () => void
}) {
  const savedTriggered = settings.incident_defaults.notify_on_started
    || settings.incident_defaults.notify_on_escalated
    || settings.incident_defaults.notify_on_recovered
  const draftTriggered = TRIGGERS.some((item) => form.incidentDefaults[item.key])
  const triggersDirty = form.incidentDefaults.notifyOnStarted !== settings.incident_defaults.notify_on_started
    || form.incidentDefaults.notifyOnEscalated !== settings.incident_defaults.notify_on_escalated
    || form.incidentDefaults.notifyOnRecovered !== settings.incident_defaults.notify_on_recovered

  const telegramDraftLive = form.telegramMode === 'inherit'
    ? settings.telegram.deployment.configured
    : form.telegramMode === 'override' && (settings.telegram.token_present || form.telegramBotToken.trim() !== '') && form.telegramChatId.trim() !== ''
  const telegramDirty = form.telegramMode !== settings.telegram.mode
    || (form.telegramMode === 'override'
      && (form.telegramBotToken.trim() !== '' || form.telegramChatId.trim() !== settings.telegram.chat_id))
  const telegramDraftNote = !telegramDirty ? null
    : form.telegramMode === 'disabled' ? '草稿：保存后停用'
      : form.telegramMode === 'inherit' ? '草稿：保存后继承部署'
        : !telegramDraftLive ? '草稿：需补全凭据'
          : settings.telegram.mode === 'override' ? '草稿：保存后更新配置' : '草稿：保存后页面覆盖'

  const feishuSavedLive = settings.feishu.enabled && settings.feishu.webhook_url_present
  const feishuDraftHasWebhook = settings.feishu.webhook_url_present || form.feishuWebhookUrl.trim() !== ''
  const feishuDraftLive = form.feishuEnabled && feishuDraftHasWebhook
  const feishuDirty = form.feishuEnabled !== settings.feishu.enabled || form.feishuWebhookUrl.trim() !== ''
  const feishuSavedState = feishuSavedLive ? '当前生效：已启用' : settings.feishu.enabled ? '当前生效：缺少 Webhook' : '当前生效：未启用'
  const feishuDraftNote = !feishuDirty ? null
    : !form.feishuEnabled ? '草稿：保存后停用'
      : !feishuDraftHasWebhook ? '草稿：缺少 Webhook'
        : feishuSavedLive ? '草稿：保存后更新 Webhook' : '草稿：保存后启用'

  const triggerNote = !draftTriggered && !savedTriggered
    ? '已关闭全部异常触发，当前不发送异常通知；订阅续费提醒与记录协作通知不受此影响。'
    : !draftTriggered && savedTriggered
      ? '草稿已关闭全部异常触发，保存后不再发送异常通知（当前仍按已生效配置触发）；订阅续费提醒与记录协作通知不受此影响。'
      : draftTriggered && !savedTriggered
        ? '当前已生效配置已关闭全部异常通知，保存后按草稿恢复；订阅续费提醒与记录协作通知不受此影响。'
        : triggersDirty
          ? '异常触发草稿有改动，保存后生效；仅控制监控异常通知，不影响订阅续费提醒与记录协作通知。'
          : '仅控制监控异常通知；订阅续费提醒与记录协作通知不受此开关影响。'

  return (
    <div className="st-route">
      <Panel title="异常何时通知" className="st-route__from">
        <ul className="st-triggers">
          {TRIGGERS.map((item) => (
            <li key={item.key} className={`tone-${item.tone}`}>
              <span><b>{item.label}</b><small>{item.note}</small></span>
              <Toggle label={item.label} checked={form.incidentDefaults[item.key]} onChange={(checked) => onIncident({ [item.key]: checked })} />
            </li>
          ))}
        </ul>
        <p className="st-foot">{triggerNote}</p>
      </Panel>
      <div className="st-route__to">
        {channels.has('telegram') ? (
          <Channel
            mark="TG"
            name="Telegram"
            route={routeState(savedTriggered && settings.telegram.active, draftTriggered && telegramDraftLive)}
            state={`当前生效：${sourceLabel(settings.telegram.source)}，${settings.telegram.active ? '已启用' : '未启用'}`}
            draft={telegramDraftNote}
          >
            <TelegramFields settings={settings.telegram} form={form} onChange={onChange} onRequestRestore={onRequestRestore} />
          </Channel>
        ) : null}
        {channels.has('feishu') ? (
          <Channel
            mark="飞"
            name="飞书"
            route={routeState(savedTriggered && feishuSavedLive, draftTriggered && feishuDraftLive)}
            state={feishuSavedState}
            draft={feishuDraftNote}
            aside={<Toggle label="启用飞书通知" checked={form.feishuEnabled} onChange={(feishuEnabled) => onChange({ feishuEnabled })} />}
          >
            <FeishuFields settings={settings.feishu} form={form} onChange={onChange} />
          </Channel>
        ) : null}
        {channels.size < 2 ? (
          <button type="button" className="st-channel-add" onClick={onAdd}><Icon name="plus" size={13} />新增通知渠道</button>
        ) : null}
      </div>
    </div>
  )
}
