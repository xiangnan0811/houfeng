import type { ProbeFrequencyDefaults } from '../../lib/types'
import { PROBE_KIND_OPTIONS } from './overrideRulesModel'
import { Panel } from '../../ui'
import { TierPicker } from './parts'

export function FrequencyDefaultsSection({ hostSampleFrequencyTier, probeFrequencyDefaults, onHostSampleFrequencyChange, onProbeFrequencyDefaultsChange }: {
  hostSampleFrequencyTier: string
  probeFrequencyDefaults: ProbeFrequencyDefaults
  onHostSampleFrequencyChange: (value: string) => void
  onProbeFrequencyDefaultsChange: (patch: Partial<ProbeFrequencyDefaults>) => void
}) {
  return (
    <Panel id="st-frequency" title="采样频率" meta="实际间隔随 Agent 同步轮次变化；旧版 Agent 的主机采样最快 5 秒">
      <div className="st-lines">
        <div className="st-line">
          <b>主机采样</b>
          <TierPicker label="主机样本频率" kind="host" value={hostSampleFrequencyTier} onChange={(value) => onHostSampleFrequencyChange(value!)} />
        </div>
        {PROBE_KIND_OPTIONS.map(({ value: kind, label }) => (
          <div className="st-line" key={kind}>
            <b>{label} 探测</b>
            <TierPicker label={`${label} 默认频率`} kind="probe" value={probeFrequencyDefaults[kind]} onChange={(value) => onProbeFrequencyDefaultsChange({ [kind]: value! })} />
          </div>
        ))}
      </div>
    </Panel>
  )
}
