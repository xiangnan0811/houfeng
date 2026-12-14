import { useCallback, useEffect, useState } from 'react'

import { ApiError } from '../../../lib/apiRequest'
import { getRecordTrashPolicy, recordTrashPolicyErrorMessage } from '../../../lib/recordTrashPolicyApi'
import type { RecordTrashPolicyStatus } from '../../../lib/types'

export type RecordTrashPolicyLoad =
  | { phase: 'loading'; status: RecordTrashPolicyStatus | null }
  | { phase: 'ready'; status: RecordTrashPolicyStatus }
  | { phase: 'forbidden' }
  | { phase: 'error'; message: string; status: RecordTrashPolicyStatus | null }

type LoadSlot = { key: string; load: RecordTrashPolicyLoad }

function retained(load: RecordTrashPolicyLoad): RecordTrashPolicyStatus | null {
  return load.phase === 'forbidden' ? null : load.status
}

/**
 * 读取回收站策略。调用方只在当前账号可管理时挂载。recordId、refreshKey 变化或 reload 都会重新读取；
 * 读取期间保留上一次结果（例如保存冲突后的重读），过期请求的结果一律丢弃。
 */
export function useRecordTrashPolicy({ recordId, refreshKey = '' }: { recordId?: string; refreshKey?: string } = {}) {
  const [seq, setSeq] = useState(0)
  const key = `${recordId ?? ''}|${refreshKey}|${seq}`
  const [slot, setSlot] = useState<LoadSlot>({ key, load: { phase: 'loading', status: null } })

  useEffect(() => {
    const controller = new AbortController()
    getRecordTrashPolicy({ ...(recordId ? { recordId } : {}), signal: controller.signal })
      .then((status) => setSlot({ key, load: { phase: 'ready', status } }))
      .catch((error: unknown) => {
        if (controller.signal.aborted) return
        if (error instanceof ApiError && error.status === 403) {
          setSlot({ key, load: { phase: 'forbidden' } })
          return
        }
        setSlot((current) => ({
          key,
          load: { phase: 'error', message: recordTrashPolicyErrorMessage(error, 'read'), status: retained(current.load) },
        }))
      })
    return () => controller.abort()
  }, [recordId, key])

  const reload = useCallback(() => setSeq((value) => value + 1), [])
  // 保存成功后直接采用响应，不再额外读取。
  const replace = useCallback((status: RecordTrashPolicyStatus) => {
    setSlot((current) => ({ key: current.key, load: { phase: 'ready', status } }))
  }, [])

  const load: RecordTrashPolicyLoad = slot.key === key ? slot.load : { phase: 'loading', status: retained(slot.load) }
  return { load, reload, replace }
}
