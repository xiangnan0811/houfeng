import { reconcileRecordList } from '../../../lib/recordClientCleanupConsumer'
import { captureRecordInvalidationVersion, createRecordSecurityController, recordInvalidatedAfter, retainReconciledRecord, type RecordSecurityController } from '../../../lib/recordSecurity'
import { DraftWriteInvalidatedError, openIndexedDBDraftBuffer } from '../draftBuffer'

export type RecordListReadFence = {
  include: (ids: readonly (string | undefined)[]) => Promise<void>
  allows: (recordId?: string) => boolean
  dispose: () => void
}

/** Keep each authorized row independently revocable, including rows arriving after cleanup. */
export function createRecordListReadFence(userId: string, onInvalidate: (recordId: string) => void): RecordListReadFence {
  const store = openIndexedDBDraftBuffer()
  const controllers = new Map<string, RecordSecurityController>()
  const blocked = new Set<string>()
  const approved = new Set<string>()
  const version = captureRecordInvalidationVersion()
  const captured = store.captureScope(userId)
  // An earlier network error may leave the scope promise otherwise unobserved.
  void captured.catch(() => undefined)
  let disposed = false
  let standaloneAllowed = false

  function dispose() {
    disposed = true
    for (const controller of controllers.values()) controller.dispose()
    controllers.clear()
  }

  async function prepare(recordId?: string): Promise<boolean> {
    if (disposed) return false
    try {
      const userScope = await captured
      if (!recordId) {
        standaloneAllowed = false
        await store.validateScopes([userScope])
        standaloneAllowed = !disposed
        return standaloneAllowed
      }
      if (blocked.has(recordId) || recordInvalidatedAfter(userId, recordId, version)) return false
      let controller = controllers.get(recordId)
      if (!controller) {
        controller = createRecordSecurityController('new', userId, 0, () => {
          blocked.add(recordId)
          onInvalidate(recordId)
        })
        controllers.set(recordId, controller)
        if (!controller.bindRecordId(recordId)) return false
      }
      const recordScope = await store.captureScope(userId, recordId)
      await store.validateScopes([userScope, recordScope])
      if (disposed || controller.lease.revoked || blocked.has(recordId) || recordInvalidatedAfter(userId, recordId, version)) return false
      return true
    } catch (error) {
      if (error instanceof DraftWriteInvalidatedError) {
        if (recordId) blocked.add(recordId)
        return false
      }
      throw error
    }
  }

  function current(recordId?: string): boolean {
    if (disposed) return false
    if (!recordId) return standaloneAllowed
    const controller = controllers.get(recordId)
    return Boolean(controller && !controller.lease.revoked && !blocked.has(recordId) && !recordInvalidatedAfter(userId, recordId, version))
  }

  function allows(recordId?: string): boolean {
    return current(recordId) && (!recordId || approved.has(recordId))
  }

  async function include(ids: readonly (string | undefined)[]) {
    const unique = [...new Set(ids)]
    const ready = await Promise.all(unique.map(prepare))
    const records = unique.filter((id, index): id is string => Boolean(id && ready[index] && current(id)))
    if (!records.length || disposed) return
    const allowed = await reconcileRecordList(userId, records)
    if (disposed) return
    for (const id of records) {
      if (!allowed.has(id)) blocked.add(id)
      else if (current(id)) {
        approved.add(id)
        retainReconciledRecord(controllers.get(id)!)
      }
    }
  }

  return { include, allows, dispose }
}

export async function authorizeRecordList<T>(rows: readonly T[], fence: RecordListReadFence, recordIdOf: (row: T) => string | undefined): Promise<T[]> {
  await fence.include(rows.map(recordIdOf))
  return rows.filter(row => fence.allows(recordIdOf(row)))
}
