import { type FormEvent } from 'react'

import { Input } from '../../components/atoms'
import type { VPSAssetDetail } from '../../lib/types'
import type { MonitoringInstanceCreateDraftState } from './types'
import { VPSFormSection } from './VPSDetailDialog'
import { updateMonitoringInstanceCreateDraft } from './vpsDetailHelpers'

type VPSMonitoringInstanceCreateFormProps = {
  formId: string
  detail: VPSAssetDetail
  draft: MonitoringInstanceCreateDraftState
  submitting: boolean
  onDraftChange: (draft: MonitoringInstanceCreateDraftState) => void
  onFeedbackClear: () => void
  onSubmit: (event: FormEvent<HTMLFormElement>) => void
}

export function VPSMonitoringInstanceCreateForm({
  formId,
  detail,
  draft,
  submitting,
  onDraftChange,
  onFeedbackClear,
  onSubmit,
}: VPSMonitoringInstanceCreateFormProps) {
  function update(key: Exclude<keyof MonitoringInstanceCreateDraftState, 'clearedFields'>, value: string) {
    onDraftChange(updateMonitoringInstanceCreateDraft(draft, key, value))
    onFeedbackClear()
  }

  return (
    <form id={formId} className="as-form" onSubmit={onSubmit} aria-busy={submitting}>
      <VPSFormSection title="实例">
        <Input
          label="监控实例名称"
          value={draft.displayName}
          onChange={(event) => update('displayName', event.target.value)}
          required
        />
        <Input
          label="分组"
          value={draft.group}
          onChange={(event) => update('group', event.target.value)}
          placeholder="可选"
        />
        <Input
          label="标签"
          value={draft.labels}
          onChange={(event) => update('labels', event.target.value)}
          placeholder="用逗号分隔"
        />
      </VPSFormSection>
      <VPSFormSection title="位置">
        <p className="as-form__note is-wide">已从 {detail.display_name} 复制，之后修改 VPS 不会同步到这里。</p>
        <Input
          label="服务商"
          value={draft.provider}
          onChange={(event) => update('provider', event.target.value)}
          placeholder="未知"
        />
        <Input
          label="区域"
          value={draft.region}
          onChange={(event) => update('region', event.target.value)}
          placeholder="未知"
        />
        <Input
          label="城市"
          value={draft.city}
          onChange={(event) => update('city', event.target.value)}
          placeholder="未知"
        />
      </VPSFormSection>
      <VPSFormSection title="说明">
      <div className="is-wide"><Input
        label="关联备注"
        value={draft.linkNote}
        onChange={(event) => update('linkNote', event.target.value)}
      /></div>
      <div className="is-wide"><Input
        label="监控备注"
        value={draft.note}
        onChange={(event) => update('note', event.target.value)}
      /></div>
      </VPSFormSection>
    </form>
  )
}
