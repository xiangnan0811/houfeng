/**
 * Browser-local wall-clock helpers for the Events custom time range inputs.
 *
 * A `datetime-local` value carries no offset. During a daylight-saving fall-back the same wall time
 * occurs twice, and `new Date(wall)` always picks the earlier instant. These helpers find every
 * instant behind a wall time so the drawer can store the operator's chosen occurrence as an explicit
 * RFC3339 offset instead of silently shifting the cutoff by an hour.
 */

const NAIVE_LOCAL_RE = /^(\d{4,})-(\d{2})-(\d{2})T(\d{2}):(\d{2})(?::(\d{2})(?:\.(\d{1,3}))?)?$/
const DAY_MS = 24 * 60 * 60 * 1000

type LocalWall = {
  head: string
  year: number
  month: number
  day: number
  hour: number
  minute: number
  second: number
  millisecond: number
  fraction: string
}

function parseLocalWall(value: string): LocalWall | null {
  const match = NAIVE_LOCAL_RE.exec(value.trim())
  if (!match) return null
  const [, year = '', month = '', day = '', hour = '', minute = '', second = '00', fraction = ''] = match
  return {
    head: `${year}-${month}-${day}T${hour}:${minute}`,
    year: Number(year),
    month: Number(month),
    day: Number(day),
    hour: Number(hour),
    minute: Number(minute),
    second: Number(second),
    millisecond: Number(fraction.padEnd(3, '0') || '0'),
    fraction: fraction ? fraction.padEnd(3, '0') : '',
  }
}

function pad2(value: number): string {
  return value < 10 ? `0${value}` : `${value}`
}

/** Formats a stored filter value (naive local, RFC3339, or legacy date-only) for a `datetime-local` input. */
export function toDatetimeLocalValue(value: string): string {
  const trimmed = value.trim()
  if (!trimmed) return ''
  const wall = parseLocalWall(trimmed)
  if (wall && !Number.isNaN(Date.parse(trimmed))) {
    if (wall.head.startsWith('0000-')) return ''
    const secondText = /T\d{2}:\d{2}:\d{2}/.test(trimmed) ? `:${pad2(wall.second)}` : ''
    if (wall.fraction && secondText) return `${wall.head}${secondText}.${wall.fraction}`
    return `${wall.head}${secondText}`
  }
  const parsed = new Date(trimmed)
  if (Number.isNaN(parsed.getTime())) return ''
  const year = parsed.getFullYear()
  if (year < 1) return ''
  const base = `${String(year).padStart(4, '0')}-${pad2(parsed.getMonth() + 1)}-${pad2(parsed.getDate())}T${pad2(parsed.getHours())}:${pad2(parsed.getMinutes())}`
  const sec = parsed.getSeconds()
  const ms = parsed.getMilliseconds()
  if (ms > 0) return `${base}:${pad2(sec)}.${String(ms).padStart(3, '0')}`
  if (sec > 0) return `${base}:${pad2(sec)}`
  return base
}

/** Local wall time expressed as a UTC timestamp, including historical offset seconds. */
function localWallTimestamp(instant: Date): number {
  const wall = new Date(0)
  wall.setUTCFullYear(instant.getFullYear(), instant.getMonth(), instant.getDate())
  wall.setUTCHours(instant.getHours(), instant.getMinutes(), instant.getSeconds(), instant.getMilliseconds())
  return wall.getTime()
}

/**
 * Every instant whose browser-local wall time equals `localValue`, ascending.
 * Two entries mean a daylight-saving overlap; none means the wall time falls in a spring-forward gap.
 */
export function localWallInstants(localValue: string): Date[] {
  const wall = parseLocalWall(localValue)
  if (!wall) return []
  const asUtc = new Date(0)
  asUtc.setUTCFullYear(wall.year, wall.month - 1, wall.day)
  asUtc.setUTCHours(wall.hour, wall.minute, wall.second, wall.millisecond)
  const base = asUtc.getTime()
  if (Number.isNaN(base)) return []
  const offsets = new Set([base - DAY_MS, base, base + DAY_MS].map((probe) => localWallTimestamp(new Date(probe)) - probe))
  const instants = new Set<number>()
  for (const offset of offsets) {
    const candidate = base - offset
    if (localWallTimestamp(new Date(candidate)) === base) instants.add(candidate)
  }
  return Array.from(instants).sort((a, b) => a - b).map((ms) => new Date(ms))
}

/** `±HH:MM` for an instant's browser-local offset, or null when the offset is not a whole minute. */
function offsetSuffix(instant: Date): string | null {
  const offsetMs = localWallTimestamp(instant) - instant.getTime()
  if (offsetMs % 60_000 !== 0) return null
  const offsetMinutes = offsetMs / 60_000
  const abs = Math.abs(offsetMinutes)
  return `${offsetMinutes >= 0 ? '+' : '-'}${pad2(Math.floor(abs / 60))}:${pad2(abs % 60)}`
}

/** Operator-facing offset name, e.g. `UTC-05:00`. */
export function offsetLabel(instant: Date): string {
  const suffix = offsetSuffix(instant)
  return suffix ? `UTC${suffix}` : instant.toISOString()
}

/** The wall time pinned to one of its instants as an RFC3339 timestamp with an explicit offset. */
export function formatWallWithOffset(localValue: string, instant: Date): string {
  const wall = parseLocalWall(localValue)
  const suffix = offsetSuffix(instant)
  if (!wall || !suffix || wall.year > 9999) return instant.toISOString()
  const fraction = wall.fraction && wall.fraction !== '000' ? `.${wall.fraction}` : ''
  return `${wall.head}:${pad2(wall.second)}${fraction}${suffix}`
}

/**
 * Value to store after the operator edits a `datetime-local` input.
 * An unambiguous wall time stays offset-free and is serialized with its only offset later. An ambiguous
 * one keeps the occurrence the previous value pinned (so editing a saved later-offset cutoff stays on
 * the later occurrence), otherwise starts on the earlier occurrence; the drawer offers the choice.
 */
export function resolveEditedLocalValue(nextLocal: string, previousValue: string): string {
  const instants = localWallInstants(nextLocal)
  if (instants.length < 2) return nextLocal
  const previous = new Date(previousValue)
  const previousOffset = Number.isNaN(previous.getTime()) ? null : localWallTimestamp(previous) - previous.getTime()
  const kept = previousOffset === null
    ? undefined
    : instants.find((instant) => localWallTimestamp(instant) - instant.getTime() === previousOffset)
  return formatWallWithOffset(nextLocal, kept ?? instants[0]!)
}
