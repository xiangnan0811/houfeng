import { dependencyClassificationLabel } from '../lib/assetLifecycle'
import type { DependencyImpact } from '../lib/types'
import './shared.css'

type SharedImpactPanelProps = {
  impacts: readonly DependencyImpact[]
  currentVPSID?: string
  confirmations?: ReadonlyArray<{ key: string; label: string; checked: boolean; disabled?: boolean }>
  onToggle?: (key: string, checked: boolean) => void
}
const words: Record<string, string> = {
  active: '管理中', archived: '已归档', retired: '已退役', paused: '已暂停', in_use: '使用中',
  monitoring_instance: '监控实例', target: '探测目标', service: '服务', domain: '域名',
  ended: '已结束', current: '当前', residual: '已取消残留',
}
const say = (value: string) => words[value] ?? value
const ATTENTION_CLASSIFICATIONS: Record<string, true> = { current: true, residual: true, needs_confirmation: true }

export function SharedImpactPanel({ impacts, currentVPSID, confirmations = [], onToggle }: SharedImpactPanelProps) {
  if (impacts.length === 0 && confirmations.length === 0) return null
  return (
    <section className="hf-impact" aria-label="共享影响">
      <h3>也会影响这些 VPS</h3>
      <p>仍在使用、残留或状态待确认的依赖需要逐项确认，历史关联只作展示。</p>
      {impacts.length > 0 ? <table><thead><tr><th>VPS</th><th>关联对象</th><th>判断</th></tr></thead><tbody>
        {impacts.map(impact => <tr key={`${impact.object_type}:${impact.object_id}:${impact.vps_id}:${impact.relation_id}`}>
          <td>{impact.vps_id === currentVPSID ? '本机' : <span className="mono">{impact.vps_id}</span>}<small>{say(impact.vps_lifecycle_status)}</small></td>
          <td>{say(impact.object_type)} <span className="mono">{impact.object_id}</span><small>{say(impact.relation_type)}，{say(impact.relation_status)}</small></td>
          <td className={ATTENTION_CLASSIFICATIONS[impact.classification] ? 'hf-impact__warn' : undefined}>{dependencyClassificationLabel(impact.classification)}</td>
        </tr>)}
      </tbody></table> : <p>没有需要展示的依赖影响。</p>}
      {confirmations.map(item => <label key={item.key} className="hf-check"><input type="checkbox" checked={item.checked} disabled={item.disabled} onChange={event => onToggle?.(item.key, event.target.checked)} /><span>确认 {item.label} 的跨 VPS 影响</span></label>)}
    </section>
  )
}
