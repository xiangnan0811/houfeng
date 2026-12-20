import { ApiError, jsonBodyInit, requestJSON } from './apiRequest'

const STATUS_PATH = '/api/settings/backups'
const RUN_PATH = '/api/settings/backups/run'

export const BACKUP_KINDS = ['daily', 'identity', 'manual'] as const
export type BackupKind = (typeof BACKUP_KINDS)[number]

/** 每日池与补充池（手动 + 身份变更）各自最多保留 keep 份。 */
export const BACKUP_KEEP_MIN = 1
export const BACKUP_KEEP_MAX = 30
export const BACKUP_TIME_PATTERN = /^(?:[01]\d|2[0-3]):[0-5]\d$/
export const BACKUP_SERVICE_UNAVAILABLE = 'backup_service_unavailable'

export type BackupPolicy = {
  enabled: boolean
  /** 北京时间 HH:MM。 */
  time: string
  keep: number
}

export type BackupArchive = {
  /** 宿主机归档文件名（含 .age），同时是下载标识。 */
  id: string
  kind: BackupKind
  created_at: string
  bytes: number
  /** 密文文件的 SHA-256，只能证明传输完整，不代表已解密校验。 */
  sha256: string
}

export type BackupStatus = {
  policy: BackupPolicy
  running: boolean
  pending: boolean
  /** RFC3339，未计划时为 null。 */
  next_at: string | null
  /** 宿主机给出的安全中文错误，没有错误时为 null。 */
  error: string | null
  archives: BackupArchive[]
}

const KIND_SET = new Set<string>(BACKUP_KINDS)
const SHA256_PATTERN = /^[0-9a-f]{64}$/
const MAX_SERVER_TEXT = 240

function malformed(): ApiError {
  return new ApiError(503, '备份状态响应无效', { code: 'backup_malformed' })
}

function readObject(value: unknown): Record<string, unknown> {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw malformed()
  return value as Record<string, unknown>
}

function readBoolean(value: unknown): boolean {
  if (typeof value !== 'boolean') throw malformed()
  return value
}

function readCount(value: unknown, min: number): number {
  if (typeof value !== 'number' || !Number.isSafeInteger(value) || value < min) throw malformed()
  return value
}

function readTime(value: unknown): string {
  if (typeof value !== 'string' || value === '' || Number.isNaN(Date.parse(value))) throw malformed()
  return value
}

function readOptionalText(value: unknown): string | null {
  if (typeof value !== 'string') throw malformed()
  const text = value.trim()
  if (text === '') return null
  return text.length > MAX_SERVER_TEXT ? `${text.slice(0, MAX_SERVER_TEXT - 1)}…` : text
}

function parsePolicy(raw: unknown): BackupPolicy {
  const value = readObject(raw)
  const time = value.time
  if (typeof time !== 'string' || !BACKUP_TIME_PATTERN.test(time)) throw malformed()
  return { enabled: readBoolean(value.enabled), time, keep: readCount(value.keep, BACKUP_KEEP_MIN) }
}

function parseArchive(raw: unknown): BackupArchive {
  const value = readObject(raw)
  const { id, kind, sha256 } = value
  if (typeof id !== 'string' || id === '' || id.includes('/') || !id.endsWith('.age')) throw malformed()
  if (typeof kind !== 'string' || !KIND_SET.has(kind)) throw malformed()
  if (typeof sha256 !== 'string' || !SHA256_PATTERN.test(sha256)) throw malformed()
  return { id, kind: kind as BackupKind, created_at: readTime(value.created_at), bytes: readCount(value.bytes, 0), sha256 }
}

export function parseBackupStatus(raw: unknown): BackupStatus {
  const value = readObject(raw)
  if (!Array.isArray(value.archives)) throw malformed()
  const archives = value.archives.map(parseArchive)
  // 最新在前；宿主机顺序不作为契约。
  archives.sort((left, right) => Date.parse(right.created_at) - Date.parse(left.created_at))
  return {
    policy: parsePolicy(value.policy),
    running: readBoolean(value.running),
    pending: readBoolean(value.pending),
    next_at: value.next_at === '' ? null : readTime(value.next_at),
    error: readOptionalText(value.error),
    archives,
  }
}

export function getBackupStatus(signal?: AbortSignal): Promise<BackupStatus> {
  return requestJSON<unknown>(STATUS_PATH, { method: 'GET', ...(signal ? { signal } : {}) }).then(parseBackupStatus)
}

export function updateBackupPolicy(policy: BackupPolicy, signal?: AbortSignal): Promise<BackupStatus> {
  const body: BackupPolicy = { enabled: policy.enabled, time: policy.time, keep: policy.keep }
  const init = jsonBodyInit('PUT', body)
  return requestJSON<unknown>(STATUS_PATH, signal ? { ...init, signal } : init).then(parseBackupStatus)
}

/** 立即排队一次手动备份；宿主机接受后返回 202 与完整状态，不等待备份完成。 */
export function runBackupNow(signal?: AbortSignal): Promise<BackupStatus> {
  const init = jsonBodyInit('POST', {})
  return requestJSON<unknown>(RUN_PATH, signal ? { ...init, signal } : init).then(parseBackupStatus)
}

/** 同源下载地址；浏览器携带当前会话，归档以密文原样下载。 */
export function backupDownloadPath(id: string): string {
  return `${STATUS_PATH}/${encodeURIComponent(id)}/download`
}

export function backupServiceUnavailable(error: unknown): boolean {
  return error instanceof ApiError && error.status === 503 && error.code === BACKUP_SERVICE_UNAVAILABLE
}

export type BackupAction = 'read' | 'save' | 'run'

const FALLBACK_MESSAGES: Record<BackupAction, string> = {
  read: '备份状态暂时无法读取。',
  save: '保存备份策略失败，请重试。',
  run: '提交手动备份失败，请重试。',
}

/** 宿主机的 400/409 文案按契约为安全中文，限长后显示；其余情况只用固定文案。 */
function hostMessage(error: ApiError): string | null {
  const text = error.message.trim()
  if (text === '' || text.length > MAX_SERVER_TEXT || !/[\u4e00-\u9fff]/.test(text)) return null
  return text
}

export function backupErrorMessage(error: unknown, action: BackupAction): string {
  if (error instanceof ApiError) {
    if (error.status === 403) return '当前账号无权管理备份。'
    if (error.code === 'backup_malformed') return '备份服务响应无效，未采用。'
    if (backupServiceUnavailable(error)) return '宿主机备份服务不可用。'
    if (error.status === 409) return hostMessage(error) ?? (action === 'run' ? '已有备份在进行或排队。' : '备份状态已变化，请刷新后重试。')
    if (error.status === 400) {
      return hostMessage(error) ?? `备份时间须为 HH:MM，保留份数须为 ${BACKUP_KEEP_MIN}–${BACKUP_KEEP_MAX} 的整数。`
    }
  }
  return FALLBACK_MESSAGES[action]
}
