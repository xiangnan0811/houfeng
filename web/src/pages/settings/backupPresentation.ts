import type { BackupKind } from '../../lib/backupApi'

export const BACKUP_KIND_LABELS: Record<BackupKind, string> = {
  daily: '每日',
  identity: '身份变更',
  manual: '手动',
}

const BEIJING_TIME = new Intl.DateTimeFormat('zh-CN', {
  timeZone: 'Asia/Shanghai',
  year: 'numeric',
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
})

/** 备份计划按北京时间执行，时间统一以北京时间展示，不随浏览器时区变化。 */
export function formatBeijingTime(value: string): string {
  return BEIJING_TIME.format(new Date(value))
}
