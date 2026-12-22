import { useEffect, useEffectEvent, useMemo, useState } from 'react'

import type { MonitoringInstanceRecord } from '../../lib/types'
import { heartbeatReconnectDeadline } from './heartbeatFreshness'

const RECHECK_MS = 5000

/** One timer per page. Expiry is independent of the last successful HTTP read. */
export function useHeartbeatReconnect(
  records: MonitoringInstanceRecord[] | MonitoringInstanceRecord | null,
  onRefresh: () => void,
  evidenceReadAt?: string,
) {
  const [expiredThrough, setExpiredThrough] = useState(0)
  const refresh = useEffectEvent(onRefresh)
  const { waiting, nextDeadline } = useMemo(() => {
    const now = Math.max(expiredThrough, new Date().getTime(), evidenceReadAt ? Date.parse(evidenceReadAt) : 0)
    const waiting = new Set<string>()
    let nextDeadline = Infinity
    for (const record of Array.isArray(records) ? records : records ? [records] : []) {
      const deadline = heartbeatReconnectDeadline(record)
      if (deadline <= now) continue
      waiting.add(record.monitoring_instance_id)
      nextDeadline = Math.min(nextDeadline, deadline)
    }
    return { waiting, nextDeadline }
  }, [records, expiredThrough, evidenceReadAt])

  useEffect(() => {
    if (!Number.isFinite(nextDeadline)) return
    let timer: number
    function schedule() {
      timer = window.setTimeout(check, Math.max(0, Math.min(RECHECK_MS, nextDeadline - Date.now())))
    }
    function check() {
      if (document.visibilityState !== 'visible') return
      const now = Date.now()
      if (now >= nextDeadline) setExpiredThrough(now)
      else schedule()
      refresh()
    }
    function wake() {
      window.clearTimeout(timer)
      check()
    }
    if (document.visibilityState === 'visible') schedule()
    document.addEventListener('visibilitychange', wake)
    return () => {
      window.clearTimeout(timer)
      document.removeEventListener('visibilitychange', wake)
    }
  }, [nextDeadline])

  return waiting
}
