/** 同年只写月日，完整时刻放在提示里。 */
export function When({ value, time = true }: { value: string | null | undefined; time?: boolean }) {
  const date = value ? new Date(value) : null
  if (!date || Number.isNaN(date.getTime())) return <>—</>
  // 纯日期没有时区含义，直接取字面年月日。
  const plain = /^\d{4}-\d{2}-\d{2}$/.test(value!)
  const pad = (part: number) => String(part).padStart(2, '0')
  const [year, month, day] = plain ? value!.split('-') : [String(date.getFullYear()), pad(date.getMonth() + 1), pad(date.getDate())]
  const text = `${year === String(new Date().getFullYear()) ? '' : `${year}-`}${month}-${day}`
  const clock = `${pad(date.getHours())}:${pad(date.getMinutes())}`
  return <time dateTime={value!} title={plain ? value! : `${year}-${month}-${day} ${clock}`}>{text}{time && !plain ? ` ${clock}` : ''}</time>
}
