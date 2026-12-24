import type { ProbeFrequencyDefaults } from '../../lib/types'

import { FREQUENCY_TIER_OPTIONS, frequencyTierLabel } from './overrideRulesModel'

type FrequencyDefaultsSectionProps = {
  hostSampleFrequencyTier: string
  probeFrequencyDefaults: ProbeFrequencyDefaults
  onHostSampleFrequencyChange: (value: string) => void
  onProbeFrequencyDefaultsChange: (patch: Partial<ProbeFrequencyDefaults>) => void
}

export function FrequencyDefaultsSection({
  hostSampleFrequencyTier,
  probeFrequencyDefaults,
  onHostSampleFrequencyChange,
  onProbeFrequencyDefaultsChange,
}: FrequencyDefaultsSectionProps) {
  return (
    <>
      <div className="ss-title">采样频率</div>
      <div className="ss-desc">新版 Agent 正常每 3 秒同步一次，主机最快每 3 秒采样一次。旧版 Agent 最快每 5 秒采样一次。探测最快平均每 5 秒一次，实际间隔随同步轮次变化。</div>
      <div className="settings-row-group settings-row-group--4">
        <div className="settings-row">
          <span className="sr-label">主机采样间隔</span>
          <span className="sr-value">
            <select
              className="input input--compact"
              aria-label="当前监控实例主机样本频率"
              value={hostSampleFrequencyTier}
              onChange={(e) => onHostSampleFrequencyChange(e.target.value)}
            >
              {FREQUENCY_TIER_OPTIONS.map((o) => (
                <option key={o.value} value={o.value}>{frequencyTierLabel(o.value, 'host')}</option>
              ))}
            </select>
          </span>
        </div>
        <div className="settings-row">
          <span className="sr-label">TCP 默认频率</span>
          <span className="sr-value">
            <select
              className="input input--compact"
              aria-label="TCP 默认频率"
              value={probeFrequencyDefaults.tcp}
              onChange={(e) => onProbeFrequencyDefaultsChange({ tcp: e.target.value })}
            >
              {FREQUENCY_TIER_OPTIONS.map((o) => (
                <option key={o.value} value={o.value}>{o.label}</option>
              ))}
            </select>
          </span>
        </div>
        <div className="settings-row">
          <span className="sr-label">HTTP 默认频率</span>
          <span className="sr-value">
            <select
              className="input input--compact"
              aria-label="HTTP 默认频率"
              value={probeFrequencyDefaults.http}
              onChange={(e) => onProbeFrequencyDefaultsChange({ http: e.target.value })}
            >
              {FREQUENCY_TIER_OPTIONS.map((o) => (
                <option key={o.value} value={o.value}>{o.label}</option>
              ))}
            </select>
          </span>
        </div>
        <div className="settings-row">
          <span className="sr-label">TLS 默认频率</span>
          <span className="sr-value">
            <select
              className="input input--compact"
              aria-label="TLS 默认频率"
              value={probeFrequencyDefaults.tls}
              onChange={(e) => onProbeFrequencyDefaultsChange({ tls: e.target.value })}
            >
              {FREQUENCY_TIER_OPTIONS.map((o) => (
                <option key={o.value} value={o.value}>{o.label}</option>
              ))}
            </select>
          </span>
        </div>
      </div>
    </>
  )
}
