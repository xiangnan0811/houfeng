import { describe, expect, it } from 'vitest'

import { buildTriggersForm, buildTriggersUpdate, DEFAULT_INCIDENT_TRIGGERS, triggerIssues, triggerNumber } from './incidentTriggersModel'
import type { SettingsTriggersForm, TriggerNumberPath } from './types'

function draft(patch: Partial<SettingsTriggersForm> = {}): SettingsTriggersForm {
  return { ...buildTriggersForm(DEFAULT_INCIDENT_TRIGGERS)!, ...patch }
}

describe('incident trigger settings', () => {
  it.each<[TriggerNumberPath, string[], string[]]>([
    ['resource.swap_warning_pct', ['1', '100'], ['', '0', '101', '10.5', '-1', '10%']],
    ['resource.mem_critical_available_mib', ['1', '2147483647'], ['0', '2147483648', '1e3']],
    ['host_trend.iowait_floor_pct', ['0.1', '100'], ['0', '100.1', 'NaN']],
    ['host_trend.load5_floor', ['0.01', '1000'], ['0', '-1', '1e999', 'Infinity']],
    ['host_trend.ratio', ['1.01', '3'], ['1', '0.5', '1e999']],
    ['host_trend.alert_metric_count', ['1', '3'], ['0', '4', '1.5']],
    ['latency_trend.floor_ms', ['1', '2147483647'], ['0', '250.5', '2147483648']],
  ])('checks the accepted range of %s', (path, accepted, rejected) => {
    for (const text of accepted) expect(triggerNumber(draft({ [path]: text }), path), text).toBe(Number(text))
    for (const text of rejected) expect(triggerNumber(draft({ [path]: text }), path), text).toBeNull()
  })

  it.each<[Partial<SettingsTriggersForm>, string]>([
    [{ 'resource.steal_warning_pct': '10' }, 'Steal 阈值必须满足 关注 < 告警。'],
    [{ 'probe_failure.alert_count': '2' }, '探测连续失败次数必须满足 关注 < 告警 < 严重。'],
    [{ 'probe_failure.critical_count': '3' }, '探测连续失败次数必须满足 关注 < 告警 < 严重。'],
    [{ 'probe_failure.tcp_critical_count': '3' }, 'TCP 连续失败次数必须满足 告警 < 严重。'],
    [{ 'tls_expiry.alert_days': '30' }, 'TLS 剩余天数必须满足 关注 > 告警 > 严重。'],
    [{ 'tls_expiry.critical_days': '14' }, 'TLS 剩余天数必须满足 关注 > 告警 > 严重。'],
  ])('rejects equal neighbouring levels %o', (patch, message) => {
    const form = draft(patch)
    expect(triggerIssues(form).map((issue) => issue.message)).toEqual([message])
    expect(() => buildTriggersUpdate(form, DEFAULT_INCIDENT_TRIGGERS)).toThrow(message)
  })

  it('allows the TCP critical count to sit below the general critical count', () => {
    expect(triggerIssues(draft({ 'probe_failure.tcp_critical_count': '4' }))).toEqual([])
  })

  it('still validates the Swap threshold while Swap is disabled', () => {
    const form = draft({ 'resource.swap_enabled': false, 'resource.swap_warning_pct': '' })
    expect(() => buildTriggersUpdate(form, DEFAULT_INCIDENT_TRIGGERS)).toThrow('Swap 关注阈值须为 1–100 的整数。')
  })

  it('treats equivalent number text as unchanged and sends a full default object once customized values return to defaults', () => {
    expect(buildTriggersUpdate(draft({ 'host_trend.ratio': '1.80' }), DEFAULT_INCIDENT_TRIGGERS)).toBeUndefined()
    const saved = { ...DEFAULT_INCIDENT_TRIGGERS, latency_trend: { ...DEFAULT_INCIDENT_TRIGGERS.latency_trend, delta_ms: 80 } }
    expect(buildTriggersUpdate(draft(), saved)).toEqual(DEFAULT_INCIDENT_TRIGGERS)
  })
})
