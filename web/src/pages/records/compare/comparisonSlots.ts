import type { ComparisonURLFixedItem } from './comparisonQueryState'
import type { BasketIdentity } from './useComparisonBasketIdentity'

export const SLOT_COLORS = [
  'var(--chart-1)',
  'var(--chart-2)',
  'var(--chart-3)',
  'var(--chart-4)',
  'var(--chart-5)',
  'var(--chart-6)',
] as const

export function resolveSlotLabel(
  item: ComparisonURLFixedItem,
  identity: BasketIdentity | undefined,
  index: number,
): { title: string; meta: string } {
  if (identity?.status === 'ready') {
    const parts = identity.meta.split(' · ')
    const at = parts.findIndex((part) => /^\d{4}\/\d{2}\/\d{2} /.test(part))
    if (at < 0) return { title: identity.title, meta: identity.meta }
    const [time] = parts.splice(at, 1)
    const day = time!.replaceAll('/', '-')
    return { title: identity.title, meta: [...parts.reverse(), day.startsWith(`${new Date().getFullYear()}-`) ? day.slice(5) : day].join(' · ') }
  }
  if (identity?.status === 'unreadable') return { title: '不可读来源', meta: '无法读取该对象的身份信息' }
  return {
    title: 'snapshot_id' in item ? `证据 #${index + 1}` : `记录修订 #${index + 1}`,
    meta: '正在读取身份…',
  }
}
