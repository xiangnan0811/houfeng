import { useId } from 'react'

import { SegmentedControl } from '../../components/atoms'
import type { SettingsRecord, TelegramSettingsMode } from '../../lib/types'
import type { SettingsFormState } from './types'

type TelegramSettingsForm = Pick<SettingsFormState, 'telegramBotToken' | 'telegramChatId' | 'telegramMode'>

const MODE_ITEMS = [
  { value: 'inherit' as const, label: '继承部署配置' },
  { value: 'override' as const, label: '页面覆盖' },
  { value: 'disabled' as const, label: '停用' },
]

export function TelegramFields({ settings, form, onChange, onRequestRestore }: {
  settings: SettingsRecord['telegram']
  form: TelegramSettingsForm
  onChange: (patch: Partial<TelegramSettingsForm>) => void
  onRequestRestore: () => void
}) {
  const tokenHintId = useId()
  const { deployment } = settings
  // 继承且一致时只有一组值，不重复列出基线。
  const same = settings.mode === 'inherit' && form.telegramMode === 'inherit' && deployment.configured && settings.chat_id === deployment.chat_id && settings.token_masked_summary === deployment.token_masked_summary

  function chooseMode(next: TelegramSettingsMode) {
    if (next === form.telegramMode) return
    // 恢复部署配置会清除页面覆盖，先经过确认。
    if (next === 'inherit') onRequestRestore()
    else onChange({ telegramMode: next, telegramBotToken: '' })
  }

  return (
    <>
      <SegmentedControl label="Telegram 配置方式" value={form.telegramMode} onChange={chooseMode} items={MODE_ITEMS} />
      {form.telegramMode === 'override' ? (
        <div className="st-fields">
          <label className="st-field">
            <span>Bot Token</span>
            <input
              className="input"
              aria-label="新的 Telegram Bot Token"
              aria-describedby={tokenHintId}
              type="password"
              autoComplete="off"
              value={form.telegramBotToken}
              onChange={(event) => onChange({ telegramBotToken: event.target.value })}
            />
            <small id={tokenHintId}>{settings.token_present ? '留空保留当前有效 Token' : '当前没有可保留的 Token，需要填写新的 Bot Token'}</small>
          </label>
          <label className="st-field">
            <span>Chat ID</span>
            <input className="input" aria-label="Telegram Chat ID" value={form.telegramChatId} onChange={(event) => onChange({ telegramChatId: event.target.value })} />
          </label>
        </div>
      ) : null}
      {form.telegramMode === 'disabled' ? (
        <p className="st-foot">
          {settings.mode === 'disabled'
            ? '已停用，当前不会通过 Telegram 推送，也不会使用部署配置。随时可以恢复。'
            : '保存后停用此渠道，不再通过 Telegram 推送，也不会使用部署配置。随时可以恢复。'}
        </p>
      ) : null}
      <table className="st-compare">
        <thead><tr><td /><th scope="col">Chat ID</th><th scope="col">Token</th></tr></thead>
        <tbody>
          <tr>
            <th scope="row">当前生效</th>
            <td data-label="Chat ID">{settings.chat_id || '—'}</td>
            <td data-label="Token">{(settings.token_present && settings.token_masked_summary) || '—'}</td>
          </tr>
          {same ? null : <tr>
            <th scope="row">部署基线</th>
            <td data-label="Chat ID">{(deployment.configured && deployment.chat_id) || (deployment.configured ? '—' : '未配置')}</td>
            <td data-label="Token">{(deployment.configured && deployment.token_present && deployment.token_masked_summary) || '—'}</td>
          </tr>}
        </tbody>
      </table>
    </>
  )
}
