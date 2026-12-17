import { ApiError } from '../../../lib/apiRequest'
import { getRecordDeletionOperation } from '../../../lib/recordsApi'
import type { RecordDeletionOperation } from '../../../lib/types'

/**
 * 永久删除失败后的下一步：
 * same 原样重试（同一预览令牌与 reservation）；review 需要重新获取预览并再次明确确认；
 * status 删除已受理，只需重新读取任务状态；none 不可在此重试。
 */
export type RecordDeletionRetry = 'same' | 'review' | 'status' | 'none'

export type RecordDeletionFailure = {
  /** 用于分组展示与选择器。 */
  kind: 'changed' | 'protected' | 'archived' | 'denied' | 'busy' | 'unavailable' | 'malformed' | 'failed'
  message: string
  retry: RecordDeletionRetry
}

/** 预览请求失败：没有任何删除被受理，用户可以再次获取预览。 */
export function classifyRecordDeletionPreviewError(error: unknown): RecordDeletionFailure {
  if (error instanceof ApiError) {
    if (error.code === 'deletion_record_archived') return { kind: 'archived', message: '已归档记录需先取消归档才能永久删除。', retry: 'none' }
    if (error.code === 'deletion_record_protected') return { kind: 'protected', message: '这条记录含受保护的历史数据，不能永久删除。', retry: 'none' }
    if (error.status === 403 || error.status === 404 || error.status === 410) return { kind: 'denied', message: '记录不存在或当前账号无权删除。', retry: 'none' }
    if (error.code === 'deletion_lease_live') return { kind: 'busy', message: '这条记录正在被处理，请稍后重新获取预览。', retry: 'review' }
    // 选中时的回收站状态（修订、锁版本、授权或移入时间）已变化，例如已在其他页面恢复：需重新选择，不能沿用旧标题确认。
    if (error.code === 'deletion_preview_stale') return { kind: 'changed', message: '记录已在其他地方恢复或修改，请刷新后重新选择。', retry: 'none' }
    if (error.status === 409) return { kind: 'changed', message: '记录状态已变化，请刷新后重新选择。', retry: 'none' }
    if (error.code === 'record_deletion_malformed') return { kind: 'malformed', message: '删除预览响应无效，未采用。', retry: 'review' }
    if (error.status === 503) return { kind: 'unavailable', message: '永久删除暂不可用（安全检查未通过或服务暂不可用），没有删除任何数据。', retry: 'review' }
  }
  return { kind: 'failed', message: '获取删除预览失败，没有删除任何数据。', retry: 'review' }
}

/**
 * 确认请求失败。响应丢失或服务端暂时失败时请求可能已受理，必须原样重试同一令牌：服务端先按令牌找回已受理的任务，
 * 再检查预览是否过期，所以不能按本机时钟推断预览已过期而改走重新预览。只有服务端明确拒绝（预览失效、令牌已用于
 * 其他请求、状态冲突）时才需要重新预览并再次确认，绝不自动重新预览后提交。
 */
export function classifyRecordDeletionExecuteError(error: unknown): RecordDeletionFailure {
  if (error instanceof ApiError) {
    if (error.code === 'deletion_preview_stale' || error.code === 'deletion_request_token_reused') {
      return { kind: 'changed', message: '删除预览已失效，请重新获取预览并确认。', retry: 'review' }
    }
    if (error.code === 'deletion_record_archived') return { kind: 'archived', message: '记录已被归档，需先取消归档才能永久删除。', retry: 'none' }
    if (error.code === 'deletion_record_protected') return { kind: 'protected', message: '记录含受保护的历史数据，未删除。', retry: 'none' }
    if (error.status === 403 || error.status === 404 || error.status === 410) return { kind: 'denied', message: '记录不存在或当前账号无权删除。', retry: 'none' }
    if (error.code === 'deletion_lease_live') {
      return { kind: 'busy', message: '记录正在被处理，请稍后原样重试（不会重复删除）。', retry: 'same' }
    }
    if (error.status === 409 || error.status === 400 || error.status === 422) {
      return { kind: 'changed', message: '记录状态已变化，请重新获取预览并确认。', retry: 'review' }
    }
    if (error.code === 'record_deletion_malformed') {
      return { kind: 'malformed', message: '删除响应无效，结果未确认，可原样重试（不会重复删除）。', retry: 'same' }
    }
  }
  return {
    kind: error instanceof ApiError && error.status === 503 ? 'unavailable' : 'failed',
    message: '删除结果未确认，可原样重试（不会重复删除）；如预览已失效，服务端会要求重新获取预览。',
    retry: 'same',
  }
}

/** 已受理任务的状态读取失败：任务仍在服务端继续，只需重新读取。 */
export function classifyRecordDeletionStatusError(error: unknown): RecordDeletionFailure {
  if (error instanceof ApiError && (error.status === 403 || error.status === 404)) {
    return { kind: 'denied', message: '删除已受理，但当前账号无法读取任务状态。', retry: 'none' }
  }
  return { kind: 'unavailable', message: '删除已受理，暂时无法读取任务状态；服务端会继续处理。', retry: 'status' }
}

const POLL_INITIAL_MS = 1_500
const POLL_MAX_MS = 15_000

/**
 * 轮询删除任务直到 online_purged。关闭页面不影响服务端继续处理；signal 中止时静默停止。
 * 读取失败直接抛出，由调用方决定展示与重试。
 */
export async function waitForRecordDeletion(
  operation: RecordDeletionOperation,
  signal: AbortSignal,
  onUpdate: (operation: RecordDeletionOperation) => void,
): Promise<RecordDeletionOperation | null> {
  let current = operation
  let delay = POLL_INITIAL_MS
  while (current.state !== 'online_purged') {
    await new Promise<void>((resolve) => {
      const timer = setTimeout(resolve, delay)
      signal.addEventListener('abort', () => { clearTimeout(timer); resolve() }, { once: true })
    })
    if (signal.aborted) return null
    current = await getRecordDeletionOperation(operation.operation_id, signal)
    if (signal.aborted) return null
    onUpdate(current)
    delay = Math.min(POLL_MAX_MS, Math.round(delay * 1.5))
  }
  return current
}
