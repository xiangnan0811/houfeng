import type { SettingsRecord } from '../../lib/types'
import type { SettingsFormState } from './types'

type FeishuSettingsForm = Pick<SettingsFormState, 'feishuEnabled' | 'feishuWebhookPresent' | 'feishuWebhookUrl'>

/** Webhook 从不预填，只显示已保存地址的掩码；留空即保留。 */
export function FeishuFields({ settings, form, onChange }: {
  settings: SettingsRecord['feishu']
  form: FeishuSettingsForm
  onChange: (patch: Partial<FeishuSettingsForm>) => void
}) {
  const saved = settings.webhook_url_present && settings.webhook_url_masked_summary
  return (
    <label className="st-field">
      <span>Webhook URL</span>
      <input
        className="input"
        aria-label="Webhook URL"
        type="text"
        autoComplete="off"
        placeholder={saved ? '留空则保留当前地址' : 'https://open.feishu.cn/…'}
        value={form.feishuWebhookUrl}
        onChange={(event) => onChange({ feishuWebhookUrl: event.target.value })}
      />
      <small>{saved ? <>已配置飞书 Webhook：<code>{settings.webhook_url_masked_summary}</code></> : '尚未配置'}</small>
    </label>
  )
}
