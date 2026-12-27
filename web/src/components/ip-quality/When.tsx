import { cx } from '../../ui'

const two = (value: number) => String(value).padStart(2, '0')
// 同年只写月日；完整时刻留在 title。
export function When({ value, relative = false, className }: { value: string | null | undefined, relative?: boolean, className?: string }) {
  const date = value ? new Date(value) : null
  if (!date || Number.isNaN(date.getTime())) return <span className="q-gap">—</span>
  const now = new Date()
  const day = `${two(date.getMonth() + 1)}-${two(date.getDate())}`
  const clock = `${two(date.getHours())}:${two(date.getMinutes())}`
  const text = date.getFullYear() === now.getFullYear() ? `${day} ${clock}` : `${date.getFullYear()}-${day}`
  const minutes = Math.round((now.getTime() - date.getTime()) / 60000)
  const ago = minutes < 1 ? '刚刚' : minutes < 60 ? `${minutes} 分钟前` : minutes < 1440 ? `${Math.round(minutes / 60)} 小时前` : minutes < 43200 ? `${Math.round(minutes / 1440)} 天前` : null
  return (
    <time className={cx('q-when', className)} dateTime={date.toISOString()} title={`${date.getFullYear()}-${day} ${clock}`}>
      {relative && ago ? <>{ago}{' '}<small>{text}</small></> : text}
    </time>
  )
}
