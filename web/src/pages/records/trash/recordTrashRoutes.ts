/** 回收站管理页的路由与查询参数。未知取值一律回到默认值，不报错。 */
export const RECORD_TRASH_PAGE_PATH = '/records/trash'

export type RecordTrashFilter = 'all' | 'overdue' | 'grace' | 'protected'
export type RecordTrashSort = 'trashed_asc' | 'trashed_desc' | 'size_desc' | 'size_asc'

export type RecordTrashPageQuery = {
  filter: RecordTrashFilter
  sort: RecordTrashSort
  /** 从启用自动清理的决定进入：显示审阅横幅，离开时在仍有待处理记录时提醒一次。 */
  review: 'activation' | null
  /** 预选服务端建议立即处理的记录（可修改）。 */
  select: 'suggested' | null
}

const FILTERS: Record<RecordTrashFilter, true> = { all: true, overdue: true, grace: true, protected: true }
const SORTS: Record<RecordTrashSort, true> = { trashed_asc: true, trashed_desc: true, size_desc: true, size_asc: true }

export function parseRecordTrashPageQuery(params: URLSearchParams): RecordTrashPageQuery {
  const filter = params.get('filter') ?? ''
  const sort = params.get('sort') ?? ''
  return {
    filter: Object.hasOwn(FILTERS, filter) ? filter as RecordTrashFilter : 'all',
    sort: Object.hasOwn(SORTS, sort) ? sort as RecordTrashSort : 'trashed_asc',
    review: params.get('review') === 'activation' ? 'activation' : null,
    select: params.get('select') === 'suggested' ? 'suggested' : null,
  }
}

/** 生成规范化的查询串；默认值不写入，便于分享与比较。 */
export function recordTrashPageSearch(query: Partial<RecordTrashPageQuery>): string {
  const params = new URLSearchParams()
  if (query.filter && query.filter !== 'all') params.set('filter', query.filter)
  if (query.sort && query.sort !== 'trashed_asc') params.set('sort', query.sort)
  if (query.review) params.set('review', query.review)
  if (query.select) params.set('select', query.select)
  const search = params.toString()
  return search ? `?${search}` : ''
}

/** 回收站管理页链接，供设置、工作台与记录列表共用。 */
export function recordTrashPagePath(query: Partial<RecordTrashPageQuery> = {}): string {
  return `${RECORD_TRASH_PAGE_PATH}${recordTrashPageSearch(query)}`
}

/**
 * 从回收站管理页查看记录时附在 location.state 上：path 是离开时的管理页地址（含筛选与审阅参数），
 * resume 标识离开时停放的选择与提醒决定。记录页只通过 recordTrashReturnFromState 读取。
 */
type RecordTrashInspectState = { recordTrashReturn: { path: string; resume: string } }
type RecordTrashResumeState = { recordTrashResume: string }

export function recordTrashInspectState(path: string, resume: string): RecordTrashInspectState {
  return { recordTrashReturn: { path, resume } }
}

function stateField(state: unknown, field: string): unknown {
  return typeof state === 'object' && state !== null ? (state as Record<string, unknown>)[field] : undefined
}

/** 记录页的“返回回收站审阅”入口；不是从回收站管理页进入时返回 null。 */
export function recordTrashReturnFromState(state: unknown): { to: string; state: RecordTrashResumeState } | null {
  const value = stateField(state, 'recordTrashReturn')
  const path = stateField(value, 'path')
  const resume = stateField(value, 'resume')
  if (typeof path !== 'string' || typeof resume !== 'string') return null
  if (path !== RECORD_TRASH_PAGE_PATH && !path.startsWith(`${RECORD_TRASH_PAGE_PATH}?`)) return null
  return { to: path, state: { recordTrashResume: resume } }
}

/** 经返回入口回到管理页时要恢复的停放标识。 */
export function recordTrashResumeFromState(state: unknown): string | null {
  const resume = stateField(state, 'recordTrashResume')
  return typeof resume === 'string' ? resume : null
}
