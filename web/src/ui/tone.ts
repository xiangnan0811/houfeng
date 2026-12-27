import { createContext, type CSSProperties } from 'react'
export const cx = (...parts: Array<string | false | null | undefined>) => parts.filter(Boolean).join(' ')

export const HeadSlot = createContext<HTMLElement | null>(null)
export type Tone = 'ok' | 'notice' | 'alert' | 'critical' | 'stale' | 'maintenance' | 'idle'
const labels: Record<string, Tone> = {
  正常: 'ok', 启用: 'ok', 已接入: 'ok', 成功: 'ok', 已完成: 'ok', 已恢复: 'ok', 已解决: 'ok',
  关注: 'notice', 待核对: 'notice', 待确认: 'notice', 待接入: 'notice', 未绑定: 'notice', 进行中: 'notice',
  告警: 'alert', 警告: 'alert', 严重: 'critical', 失败: 'critical', 异常: 'alert', 绑定待确认: 'alert', 指纹变更待确认: 'alert',
  未知: 'stale', 心跳过期: 'stale', 观测过期: 'stale', 数据陈旧: 'stale', 尚无观测: 'stale', 数据不可用: 'stale',
  维护中: 'maintenance', 维护: 'maintenance', 暂停: 'idle', 已暂停: 'idle', 已退役: 'idle', 已归档: 'idle', 已取消: 'idle',
  normal: 'ok', notice: 'notice', alert: 'alert', critical: 'critical', maintenance: 'maintenance', offline: 'idle', neutral: 'idle',
}
export const toneOf = (label?: string | null): Tone => labels[label ?? ''] ?? 'idle'
export const toneVar = (tone: Tone) => `var(--t-${tone})`
export const toneStyle = (tone: Tone, more?: CSSProperties) => ({ '--tone': toneVar(tone), ...more }) as CSSProperties
