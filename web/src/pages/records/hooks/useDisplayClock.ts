import { useSyncExternalStore } from 'react'

const listeners = new Set<() => void>()
let currentTime = Date.now()
let timer: number | undefined

function subscribe(listener: () => void) {
  listeners.add(listener)
  if (timer === undefined) {
    currentTime = Date.now()
    timer = window.setInterval(() => {
      currentTime = Date.now()
      for (const notify of listeners) notify()
    }, 60_000)
  }
  return () => {
    listeners.delete(listener)
    if (listeners.size === 0 && timer !== undefined) {
      window.clearInterval(timer)
      timer = undefined
    }
  }
}

const snapshot = () => currentTime

/** One shared minute clock keeps relative dates current without a timer per row. */
export function useDisplayClock(): number {
  return useSyncExternalStore(subscribe, snapshot, snapshot)
}
