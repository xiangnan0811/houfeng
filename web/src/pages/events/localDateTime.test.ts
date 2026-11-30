import { afterEach, describe, expect, it, vi } from 'vitest'

import { formatWallWithOffset, localWallInstants } from './localDateTime'

describe('local wall times', () => {
  afterEach(() => vi.restoreAllMocks())

  it('preserves the exact instant for a historical offset with seconds', () => {
    // Model an offset of UTC+00:09:21 independently of the runner's time zone.
    const local = (date: Date) => new Date(date.getTime() + 561_000)
    vi.spyOn(Date.prototype, 'getFullYear').mockImplementation(function (this: Date) { return local(this).getUTCFullYear() })
    vi.spyOn(Date.prototype, 'getMonth').mockImplementation(function (this: Date) { return local(this).getUTCMonth() })
    vi.spyOn(Date.prototype, 'getDate').mockImplementation(function (this: Date) { return local(this).getUTCDate() })
    vi.spyOn(Date.prototype, 'getHours').mockImplementation(function (this: Date) { return local(this).getUTCHours() })
    vi.spyOn(Date.prototype, 'getMinutes').mockImplementation(function (this: Date) { return local(this).getUTCMinutes() })
    vi.spyOn(Date.prototype, 'getSeconds').mockImplementation(function (this: Date) { return local(this).getUTCSeconds() })
    vi.spyOn(Date.prototype, 'getMilliseconds').mockImplementation(function (this: Date) { return local(this).getUTCMilliseconds() })

    const instants = localWallInstants('1900-05-28T09:00:00.500')
    expect(instants.map((instant) => instant.toISOString())).toEqual(['1900-05-28T08:50:39.500Z'])
    expect(formatWallWithOffset('1900-05-28T09:00:00.500', instants[0]!)).toBe('1900-05-28T08:50:39.500Z')
  })
})
