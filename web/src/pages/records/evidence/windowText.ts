const DAY = 86_400_000

/** A window cut on UTC midnights is a run of whole days; local clock times would shift it by the zone offset. */
export function wholeUtcDays(start?: string, end?: string): string | null {
  const from = Date.parse(start ?? ''), to = Date.parse(end ?? '')
  if (!Number.isFinite(from) || !Number.isFinite(to) || to - from < DAY || from % DAY || to % DAY) return null
  const day = (ms: number) => new Date(ms).toISOString().slice(5, 10)
  return `${day(from)} 至 ${day(to - DAY)}（UTC）`
}
