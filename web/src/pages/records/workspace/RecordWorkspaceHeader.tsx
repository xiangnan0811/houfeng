import { useRef, type RefObject } from 'react'
import { Link, useLocation } from 'react-router-dom'

import { Badge, Button, Timestamp } from '../../../components/atoms'
import { capabilityFlagsForSession } from '../../../lib/auth-client'
import { useAuth } from '../../../lib/auth-context'
import { availableLifecycleActions, type RecordLifecycleAction, type RecordWorkspaceState } from '../hooks/useRecordDraft'
import { comparisonEntryHref, comparisonSubjectsFromSources } from '../compare/comparisonQueryState'
import { RECORD_LIFECYCLE_LABELS, RECORD_TYPE_LABELS } from '../recordLabels'
import { BUSINESS_STATUS_LABELS } from '../recordWorkspaceModel'
import { displaySubject, impactLevelLabel, impactTone, statusGroupTone, subjectLabel } from './recordPresentation'

type RecordWorkspaceHeaderProps = {
  state: RecordWorkspaceState
  recordId?: string | undefined
  revisionId?: string | undefined
  /** 已规范化的记录内链接生成器，负责携带主体返回参数。 */
  recordHref: (path: string) => string
  subjectReturnHref: string | null
  subjectReturnState: unknown
  ownerLabel: string
  /** 附件仍在上传或安全检查：发布要等它们进入草稿，否则会漏掉或被后端拒绝。 */
  uploading?: boolean
  publicationUnavailable?: boolean
  publicationBusy?: boolean
  publishButtonRef?: RefObject<HTMLButtonElement | null>
  onSave: () => void
  onPublish: () => void
  /** 放弃确认未决的新建发布（只清本地发布状态）。 */
  onDiscardPublication?: () => void
  onExport: () => void
  onImport: () => void
  /** 归档状态待重查：不再提供基于旧详情的编辑与生命周期动作。 */
  lifecycleBlocked?: boolean
  onLifecycle?: (action: RecordLifecycleAction) => void
  /** 打开手动永久删除；只在服务端给出 permanent_delete 能力的在用 / 回收站记录上显示。 */
  onPermanentDelete?: () => void
  lifecycleButtonRef?: RefObject<HTMLButtonElement | null>
  trashButtonRef?: RefObject<HTMLButtonElement | null>
  headingRef?: RefObject<HTMLHeadingElement | null>
}

function RecordMark() {
  return (
    <span className="record-identity__mark" aria-hidden="true">
      <svg viewBox="0 0 24 24" focusable="false">
        <path d="M7 3.5h7.5L19 8v12.5H7z" />
        <path d="M14.5 3.5V8H19M10 12h6M10 15.5h6" />
      </svg>
    </span>
  )
}

function syncText(state: RecordWorkspaceState, uploading: boolean): string {
  if (state.publicationPending) return state.publishing ? '正在确认发布结果' : '发布结果待确认'
  if (state.saving) return '正在保存草稿'
  if (uploading) return '附件上传中，完成后可发布'
  if (state.dirty) return '本地未同步'
  if (state.draft) return '草稿已同步'
  return '尚未创建草稿'
}

function syncTone(state: RecordWorkspaceState, uploading: boolean): string {
  if (state.saving || uploading || (state.publicationPending && state.publishing)) return 'record-identity__sync--saving'
  if (state.dirty || state.publicationPending) return 'record-identity__sync--dirty'
  return state.draft ? 'record-identity__sync--synced' : ''
}

export function RecordWorkspaceHeader({
  state,
  recordId,
  revisionId,
  recordHref,
  subjectReturnHref,
  subjectReturnState,
  ownerLabel,
  uploading = false,
  publicationUnavailable = false,
  publicationBusy = false,
  publishButtonRef,
  onSave,
  onPublish,
  onDiscardPublication,
  onExport,
  onImport,
  lifecycleBlocked = false,
  onLifecycle,
  onPermanentDelete,
  lifecycleButtonRef,
  trashButtonRef,
  headingRef,
}: RecordWorkspaceHeaderProps) {
  const auth = useAuth()
  const { comparison, portability } = capabilityFlagsForSession(auth)
  const location = useLocation()
  const fallbackPublishRef = useRef<HTMLButtonElement>(null)
  const publishRef = publishButtonRef ?? fallbackPublishRef
  const publishDisabled = state.publishing || uploading || publicationUnavailable
  const { mode, payload } = state
  const editable = mode === 'new' || mode === 'edit'
  const published = mode === 'revision' ? state.revision : state.record?.current
  const subject = displaySubject(published, payload)
  const title = state.publicationPending && payload.title
    ? payload.title
    : editable ? (mode === 'new' ? '新建运维记录' : '编辑运维记录') : payload.title || '运维记录'
  const businessStatus = payload.business_status ? BUSINESS_STATUS_LABELS[payload.business_status] : ''
  const inactive = (mode === 'read' || mode === 'revision') && state.record?.lifecycle !== 'active'
  const currentActions = mode === 'read' && Boolean(recordId) && !lifecycleBlocked
  const lifecycleActions = currentActions && onLifecycle ? availableLifecycleActions(state.record) : []
  const permanentDelete = currentActions && onPermanentDelete && state.record?.capabilities.permanent_delete === true
    && (state.record.lifecycle === 'active' || state.record.lifecycle === 'trashed')
  const subjectReturn = subjectReturnHref ? (
    <Link className="text-link" to={subjectReturnHref} state={subjectReturnState}>返回主体</Link>
  ) : (
    <Link className="text-link" to="/records">返回记录列表</Link>
  )

  return (
    <header className="page__head record-identity">
      <div className="record-identity__lead">
        <RecordMark />
        <div className="record-identity__copy">
          <div className="record-identity__title-row">
            <h1 className="page__title" ref={headingRef} tabIndex={headingRef ? -1 : undefined}>{title}</h1>
            {editable && !state.publicationPending ? null : (
              <div className="record-identity__badges">
                {mode === 'revision' && published ? (
                  <Badge variant="info" tone="notice">历史修订 #{published.revision_no}</Badge>
                ) : null}
                <Badge variant="info">{RECORD_TYPE_LABELS[payload.record_type]}</Badge>
                {businessStatus ? (
                  <Badge variant="info" tone={statusGroupTone(published?.status_group)}>{businessStatus}</Badge>
                ) : null}
                {payload.impact_level ? (
                  <Badge variant="info" tone={impactTone(payload.impact_level)}>影响 {impactLevelLabel(payload.impact_level)}</Badge>
                ) : null}
                {inactive && state.record ? (
                  <Badge variant="info" tone="maintenance">{RECORD_LIFECYCLE_LABELS[state.record.lifecycle]}</Badge>
                ) : null}
              </div>
            )}
          </div>
          {editable ? (
            <>
              <p className="record-identity__meta record-identity__meta--sync">
                <span className={['record-identity__sync', syncTone(state, uploading)].filter(Boolean).join(' ')} role="status">
                  {syncText(state, uploading)}{state.message ? ` · ${state.message}` : ''}
                </span>
                {mode === 'edit' && !state.publicationPending && payload.title ? <span className="record-identity__editing">{payload.title}</span> : null}
                {subjectReturn}
              </p>
              {state.publicationPending ? (
                <dl className="record-identity__facts" aria-label="待确认记录属性">
                  {subject?.source_id.trim() ? <div className="record-identity__meta-item"><dt>主体</dt><dd>{subjectLabel(subject)}</dd></div> : null}
                  <div className="record-identity__meta-item"><dt>可见性</dt><dd>{payload.visibility.kind === 'project' ? '项目内' : '受限'}</dd></div>
                  {ownerLabel ? <div className="record-identity__meta-item"><dt>负责人</dt><dd>{ownerLabel}</dd></div> : null}
                </dl>
              ) : null}
            </>
          ) : (
            <div className="record-identity__meta">
              <dl className="record-identity__facts" aria-label="记录身份">
                {subject ? (
                  <div className="record-identity__meta-item"><dt>主体</dt><dd>{subjectLabel(subject)}</dd></div>
                ) : null}
                {published ? (
                  <div className="record-identity__meta-item">
                    <dt>{mode === 'revision' ? '修订于' : '修订'}</dt>
                    <dd>
                      {mode === 'revision'
                        ? <Timestamp value={published.created_at} mode="both" />
                        : <span className="mono">#{published.revision_no}</span>}
                    </dd>
                  </div>
                ) : null}
                {ownerLabel ? (
                  <div className="record-identity__meta-item"><dt>负责人</dt><dd>{ownerLabel}</dd></div>
                ) : null}
                {mode === 'read' && state.record ? (
                  <div className="record-identity__meta-item">
                    <dt>更新</dt>
                    <dd><Timestamp value={state.record.updated_at} mode="both" /></dd>
                  </div>
                ) : null}
              </dl>
              {state.message ? <span role="status">{state.message}</span> : null}
              {subjectReturn}
            </div>
          )}
        </div>
      </div>
      <div className="page__actions">
        {mode === 'edit' && recordId ? (
          <Link className="btn md secondary" to={recordHref(`/records/${recordId}`)} state={location.state}>阅读</Link>
        ) : null}
        {mode === 'revision' && recordId ? (
          <Link className="btn md secondary" to={recordHref(`/records/${recordId}`)} state={location.state}>当前版本</Link>
        ) : null}
        {comparison && mode === 'revision' && recordId && revisionId ? (
          <Link
            className="btn md secondary"
            to={comparisonEntryHref({
              subjects: comparisonSubjectsFromSources(payload.subjects),
              items: [{ record_id: recordId, revision_id: revisionId }],
            })}
            state={location.state}
          >
            横向比较
          </Link>
        ) : null}
        {portability && (mode === 'read' || mode === 'revision') && recordId ? (
          <Button size="md" variant="secondary" onClick={onExport}>导出</Button>
        ) : null}
        {portability && (mode === 'read' || mode === 'revision' || mode === 'new') ? (
          <Button size="md" variant="secondary" onClick={onImport}>导入</Button>
        ) : null}
        {lifecycleActions.map((action, index) => (
          <Button key={action} size="md" variant="secondary" ref={action === 'trash' && trashButtonRef ? trashButtonRef : index === 0 ? lifecycleButtonRef : undefined} onClick={() => onLifecycle?.(action)}>
            {{ archive: '归档', restore: '取消归档', trash: '移入回收站', restore_from_trash: '从回收站恢复' }[action]}
          </Button>
        ))}
        {permanentDelete ? (
          <Button size="md" variant="danger" onClick={onPermanentDelete}>永久删除…</Button>
        ) : null}
        {currentActions && state.record?.lifecycle === 'active' && state.record.capabilities.update ? (
          <Link className="btn md primary" to={recordHref(`/records/${recordId}/edit`)} state={location.state}>编辑</Link>
        ) : null}
        {editable ? (
          <>
            {state.publicationPending && onDiscardPublication ? (
              <Button
                size="md"
                variant="secondary"
                disabled={state.publishing || publicationUnavailable}
                title="只清除本地的待确认状态，不会撤销已发出的请求"
                onClick={() => { publishRef.current?.focus(); onDiscardPublication() }}
              >
                放弃确认
              </Button>
            ) : null}
            <Button size="md" variant="secondary" disabled={state.saving || state.publishing || state.publicationPending} onClick={onSave}>保存草稿</Button>
            <Button size="md" ref={publishRef} aria-disabled={publishDisabled} onClick={() => { if (!publishDisabled) onPublish() }}>
              {publicationBusy && !state.publishing ? '正在确认预留' : state.publicationPending ? '重试确认发布' : '发布修订'}
            </Button>
          </>
        ) : null}
      </div>
    </header>
  )
}
