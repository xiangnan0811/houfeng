import { useRef, useState, type DragEvent } from 'react'

import { Button, Modal } from '../../../components/atoms'
import type { RecordCollaborationMemberOption } from '../../../components/RecordRevisionCollaborationControls'
import { formatBytes } from '../../../lib/format'
import type {
  RecordBusinessStatus,
  RecordDraftPayload,
  RecordRevision,
  RecordSubjectKind,
  RecordType,
} from '../../../lib/types'
import { ATTACHMENT_ACCEPT } from '../attachments/attachmentFiles'
import { isActiveUpload } from '../attachments/useRecordAttachmentUploads'
import type { RecordMaterialItem, RecordMaterialUploads } from '../editor/RecordMaterialDrawer'
import { describeSaveImpact } from '../editor/RecordSaveImpact'
import { RecordImportDestinationPicker, type RecordImportCatalog } from '../RecordImportDestinationPicker'
import { labelOptions, RECORD_TYPE_LABELS } from '../recordLabels'
import {
  applyRecordTypeChange,
  BUSINESS_STATUS_LABELS,
  businessStatusesForType,
  patchPrimarySubject,
  tagValidationError,
  typeSupportsBusinessStatus,
} from '../recordWorkspaceModel'
import { IMPACT_LEVEL_OPTIONS, impactLevelLabel, primarySubject, subjectLabel } from './recordPresentation'
import { RecordVisibilityFields } from './RecordVisibilityFields'
import { cx, Icon, Notice, Panel } from '../../../ui'

const COMPLETED_STATUSES: ReadonlySet<string> = new Set(['resolved', 'closed', 'completed'])

const pad2 = (n: number) => String(n).padStart(2, '0')

function toDateTimeLocal(value?: string | null): string {
  if (!value) return ''
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return ''
  return `${date.getFullYear()}-${pad2(date.getMonth() + 1)}-${pad2(date.getDate())}T${pad2(date.getHours())}:${pad2(date.getMinutes())}`
}

function formatCompactDate(iso?: string | null): string {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  return `${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}`
}

/** 日期控件：常态仅展示“12-24 21:40”或“未设置”，点开后才展示原生 datetime-local，避免英文占位 mm/dd/yyyy。 */
function CompactDateField({
  id,
  label,
  value,
  onChange,
}: {
  id: string
  label: string
  value: string | null | undefined
  onChange: (iso: string | null) => void
}) {
  const [editing, setEditing] = useState(false)
  const display = formatCompactDate(value)

  if (!editing) {
    return (
      <button
        id={id}
        type="button"
        className={cx('re-val-btn', !display && 'is-empty')}
        aria-label={`${label}：${display || '未设置'}，点击编辑`}
        onClick={() => setEditing(true)}
      >
        <span className={display ? 'mono' : undefined}>{display || '未设置'}</span>
        <Icon name="calendar" size={13} />
      </button>
    )
  }

  return (
    <div className="re-date-edit">
      <input
        id={id}
        type="datetime-local"
        className="re-inline-input mono"
        aria-label={label}
        autoFocus
        value={toDateTimeLocal(value)}
        onChange={(e) => {
          const raw = e.target.value
          if (!raw) {
            onChange(null)
            return
          }
          const parsed = new Date(raw)
          if (!Number.isNaN(parsed.getTime())) onChange(parsed.toISOString())
        }}
        onBlur={(e) => {
          if (!e.currentTarget.parentElement?.contains(e.relatedTarget as Node | null)) setEditing(false)
        }}
      />
      {value ? (
        <button
          type="button"
          className="btn sm ghost is-icon"
          title={`清除${label}`}
          aria-label={`清除${label}`}
          onClick={() => { onChange(null); setEditing(false) }}
        >
          <Icon name="x" size={12} />
        </button>
      ) : null}
    </div>
  )
}

type RecordEditorAsideProps = {
  payload: RecordDraftPayload
  baseline: RecordRevision | null
  members: readonly RecordCollaborationMemberOption[]
  materials: readonly RecordMaterialItem[]
  uploads?: RecordMaterialUploads | undefined
  onPatch: (patch: Partial<RecordDraftPayload>) => void
  onOpenMaterials: (initialTool?: 'upload' | 'capture') => void
  onInsertMaterial?: ((item: RecordMaterialItem) => void) | undefined
  onRemoveMaterial?: ((item: RecordMaterialItem) => void) | undefined
  captureDisabled?: boolean
  subjectEditing: boolean
  onSubjectEditingChange: (editing: boolean) => void
}

type EditField = 'type' | 'status' | 'impact' | 'owner' | 'participants' | 'visibility' | null

/**
 * 300px 右侧属性与材料单面板：
 * 1. 属性顺序：类型 / 状态(+完成时间) / 影响 / 主体 / 标签 / 发生时间 / 负责人 / 跟进 / 参与人 / 可见性；点击值才变控件。
 * 2. 材料与证据：段头“采集证据”按钮 + 一行虚线拖放上传区 + 紧凑材料列表。
 * 类型和业务状态改变时同步更新完成时间。
 */
export function RecordEditorAside({
  payload,
  baseline,
  members,
  materials,
  uploads,
  onPatch,
  onOpenMaterials,
  onInsertMaterial,
  onRemoveMaterial,
  captureDisabled = false,
  subjectEditing,
  onSubjectEditingChange,
}: RecordEditorAsideProps) {
  const [activeField, setActiveField] = useState<EditField>(null)
  const [tagDraft, setTagDraft] = useState('')
  const [tagError, setTagError] = useState<string | null>(null)
  const [subjectKind, setSubjectKind] = useState<RecordSubjectKind | ''>('')
  const [subjectId, setSubjectId] = useState('')
  const [catalog, setCatalog] = useState<RecordImportCatalog | null>(null)
  const [dragging, setDragging] = useState(false)
  const fileInputRef = useRef<HTMLInputElement>(null)

  const subject = primarySubject(payload.subjects)
  const publishedSubject = baseline?.subjects.find((s) => s.kind === subject?.kind && s.source_id === subject?.source_id)
  const subjectText = publishedSubject
    ? subjectLabel(publishedSubject)
    : subject?.source_id
      ? subjectLabel(subject)
      : ''

  const duplicateSubject = payload.subjects.some(
    (item) => item !== subject && item.kind === subjectKind && item.source_id === subjectId && item.role === subject?.role,
  )
  const selectionValid = subjectKind !== '' && subjectId.trim() !== '' && !duplicateSubject
    && catalog?.kind === subjectKind && catalog.ids.includes(subjectId)

  const memberName = (id: string) => members.find((m) => m.id === id)?.label ?? id
  const showCompletedAt = typeSupportsBusinessStatus(payload.record_type) && COMPLETED_STATUSES.has(payload.business_status)
  const impactChanges = describeSaveImpact(baseline, payload)

  function closeSubjectEditor() {
    setSubjectKind('')
    setSubjectId('')
    setCatalog(null)
    onSubjectEditingChange(false)
  }

  function commitTag() {
    const clean = tagDraft.trim()
    const err = tagValidationError(clean, payload.tags)
    setTagError(err)
    if (err) return
    onPatch({ tags: [...payload.tags, clean] })
    setTagDraft('')
  }

  function handleDrop(event: DragEvent<HTMLButtonElement>) {
    event.preventDefault()
    setDragging(false)
    if (!uploads || uploads.disabled) return
    const files = Array.from(event.dataTransfer.files)
    if (files.length > 0) uploads.onFiles(files)
  }

  const participantNames = payload.participant_ids.map(memberName)
  const visLabel = payload.visibility.kind === 'project'
    ? '项目内'
    : `受限（${payload.visibility.allowed_roles.length + payload.visibility.allowed_group_ids.length} 项）`

  return (
    <aside className="re-aside" aria-label="记录属性与材料">
      <Panel flush>
        {/* Section 1: Attributes */}
        <section className="re-aside__sec" aria-labelledby="record-attributes-title">
          <div className="re-aside__head">
            <h2 id="record-attributes-title">属性</h2>
          </div>

          <div className="re-attrs">
            {/* 1. 类型 变更时清空完成时间 */}
            <div className="re-attr">
              <label className="re-attr__label" htmlFor="re-field-type">类型</label>
              <div className="re-attr__val">
                {activeField === 'type' ? (
                  <select
                    id="re-field-type"
                    className="re-inline-select"
                    autoFocus
                    value={payload.record_type}
                    onChange={(e) => {
                      onPatch({ ...applyRecordTypeChange(e.target.value as RecordType), completed_at: null })
                      setActiveField(null)
                    }}
                    onBlur={() => setActiveField(null)}
                  >
                    {labelOptions(RECORD_TYPE_LABELS).map((opt) => (
                      <option key={opt.value} value={opt.value}>{opt.label}</option>
                    ))}
                  </select>
                ) : (
                  <button
                    id="re-field-type"
                    type="button"
                    className="re-val-btn"
                    onClick={() => setActiveField('type')}
                  >
                    <span>{RECORD_TYPE_LABELS[payload.record_type] ?? payload.record_type}</span>
                    <Icon name="down" size={12} />
                  </button>
                )}
              </div>
            </div>

            {/* 2. 状态 进入或退出终态时同步完成时间 */}
            {typeSupportsBusinessStatus(payload.record_type) ? (
              <div className="re-attr">
                <label className="re-attr__label" htmlFor="re-field-status">状态</label>
                <div className="re-attr__val">
                  {activeField === 'status' ? (
                    <select
                      id="re-field-status"
                      className="re-inline-select"
                      autoFocus
                      value={payload.business_status}
                      onChange={(e) => {
                        const next = e.target.value as RecordBusinessStatus
                        onPatch({
                          business_status: next,
                          completed_at: COMPLETED_STATUSES.has(next)
                            ? (payload.completed_at || new Date().toISOString())
                            : null,
                        })
                        setActiveField(null)
                      }}
                      onBlur={() => setActiveField(null)}
                    >
                      {businessStatusesForType(payload.record_type).map((st) => (
                        <option key={st} value={st}>{BUSINESS_STATUS_LABELS[st]}</option>
                      ))}
                    </select>
                  ) : (
                    <button
                      id="re-field-status"
                      type="button"
                      className="re-val-btn"
                      onClick={() => setActiveField('status')}
                    >
                      <span>{payload.business_status ? BUSINESS_STATUS_LABELS[payload.business_status] : '未设置'}</span>
                      <Icon name="down" size={12} />
                    </button>
                  )}
                </div>
              </div>
            ) : null}

            {/* 仅终态可编辑完成时间 */}
            {showCompletedAt ? (
              <div className="re-attr">
                <label className="re-attr__label" htmlFor="re-field-completed">完成时间</label>
                <div className="re-attr__val">
                  <CompactDateField
                    id="re-field-completed"
                    label="完成时间"
                    value={payload.completed_at}
                    onChange={(iso) => onPatch({ completed_at: iso })}
                  />
                </div>
              </div>
            ) : null}

            {/* 3. 影响 */}
            <div className="re-attr">
              <label className="re-attr__label" htmlFor="re-field-impact">影响</label>
              <div className="re-attr__val">
                {activeField === 'impact' ? (
                  <select
                    id="re-field-impact"
                    className="re-inline-select"
                    autoFocus
                    value={payload.impact_level}
                    onChange={(e) => { onPatch({ impact_level: e.target.value }); setActiveField(null) }}
                    onBlur={() => setActiveField(null)}
                  >
                    {IMPACT_LEVEL_OPTIONS.map((opt) => (
                      <option key={opt.value} value={opt.value}>{opt.label}</option>
                    ))}
                    {payload.impact_level && !IMPACT_LEVEL_OPTIONS.some((o) => o.value === payload.impact_level) ? (
                      <option value={payload.impact_level}>{payload.impact_level}</option>
                    ) : null}
                  </select>
                ) : (
                  <button
                    id="re-field-impact"
                    type="button"
                    className={cx('re-val-btn', !payload.impact_level && 'is-empty')}
                    onClick={() => setActiveField('impact')}
                  >
                    <span>{payload.impact_level ? impactLevelLabel(payload.impact_level) : '未设置'}</span>
                    <Icon name="down" size={12} />
                  </button>
                )}
              </div>
            </div>

            {/* 4. 主体 */}
            <div className="re-attr">
              <label className="re-attr__label" htmlFor="re-field-subject">主体</label>
              <div className="re-attr__val">
                <button
                  id="re-field-subject"
                  type="button"
                  className={cx('re-val-btn', !subjectText && 'is-empty')}
                  onClick={() => onSubjectEditingChange(true)}
                >
                  <span title={subjectText || '选择主体'}>{subjectText || '选择主体…'}</span>
                  <Icon name="edit" size={12} />
                </button>
              </div>
            </div>

            {/* 5. 标签 (Enter to add, x to remove, no separate button) */}
            <div className="re-attr">
              <label className="re-attr__label" htmlFor="re-field-tags">标签</label>
              <div className="re-attr__val">
                <div className="re-tags-box" aria-label="已有标签">
                  {payload.tags.map((tag, index) => (
                    <span key={`${tag}-${index}`} className="re-tag-chip">
                      <span>#{tag}</span>
                      <button
                        type="button"
                        aria-label={`移除标签 ${tag}`}
                        onClick={() => onPatch({ tags: payload.tags.filter((_, pos) => pos !== index) })}
                      >
                        <Icon name="x" size={10} />
                      </button>
                    </span>
                  ))}
                  <input
                    id="re-field-tags"
                    type="text"
                    className="re-tag-input"
                    aria-label="添加标签"
                    placeholder={payload.tags.length ? '+ 标签' : '输入回车添加'}
                    value={tagDraft}
                    onChange={(e) => { setTagDraft(e.target.value); setTagError(null) }}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                        e.preventDefault()
                        commitTag()
                      }
                    }}
                  />
                </div>
                {tagError ? <p className="re-field-err" role="alert">{tagError}</p> : null}
              </div>
            </div>

            {/* 6. 发生时间 */}
            <div className="re-attr">
              <label className="re-attr__label" htmlFor="re-field-occurred">发生时间</label>
              <div className="re-attr__val">
                <CompactDateField
                  id="re-field-occurred"
                  label="发生时间"
                  value={payload.occurred_at}
                  onChange={(iso) => onPatch({ occurred_at: iso })}
                />
              </div>
            </div>

            {/* 7. 负责人 */}
            <div className="re-attr">
              <label className="re-attr__label" htmlFor="re-field-owner">负责人</label>
              <div className="re-attr__val">
                {activeField === 'owner' ? (
                  <select
                    id="re-field-owner"
                    className="re-inline-select"
                    autoFocus
                    value={payload.owner_id}
                    onChange={(e) => { onPatch({ owner_id: e.target.value }); setActiveField(null) }}
                    onBlur={() => setActiveField(null)}
                  >
                    <option value="">暂不指派</option>
                    {members.map((m) => <option key={m.id} value={m.id}>{m.label}</option>)}
                  </select>
                ) : (
                  <button
                    id="re-field-owner"
                    type="button"
                    className={cx('re-val-btn', !payload.owner_id && 'is-empty')}
                    onClick={() => setActiveField('owner')}
                  >
                    <span>{payload.owner_id ? memberName(payload.owner_id) : '暂不指派'}</span>
                    <Icon name="down" size={12} />
                  </button>
                )}
              </div>
            </div>

            {/* 8. 跟进 */}
            <div className="re-attr">
              <label className="re-attr__label" htmlFor="re-field-followup">跟进</label>
              <div className="re-attr__val">
                <CompactDateField
                  id="re-field-followup"
                  label="跟进时间"
                  value={payload.follow_up_at}
                  onChange={(iso) => onPatch({ follow_up_at: iso })}
                />
              </div>
            </div>

            {/* 9. 参与人 */}
            <div className="re-attr">
              <label className="re-attr__label" htmlFor="re-field-participants">参与人</label>
              <div className="re-attr__val">
                <button
                  id="re-field-participants"
                  type="button"
                  className={cx('re-val-btn', participantNames.length === 0 && 'is-empty')}
                  aria-expanded={activeField === 'participants'}
                  onClick={() => setActiveField(activeField === 'participants' ? null : 'participants')}
                >
                  <span>{participantNames.length ? participantNames.join('、') : '无参与人'}</span>
                  <Icon name="down" size={12} />
                </button>
                {activeField === 'participants' ? (
                  <div className="re-part-list" role="group" aria-label="选择参与人">
                    {members.length === 0 ? (
                      <span className="hf-dim">暂无可选成员</span>
                    ) : members.map((m) => {
                      const checked = payload.participant_ids.includes(m.id)
                      return (
                        <label key={m.id} className="re-part-opt">
                          <input
                            type="checkbox"
                            checked={checked}
                            onChange={(e) => onPatch({
                              participant_ids: e.target.checked
                                ? [...new Set([...payload.participant_ids, m.id])]
                                : payload.participant_ids.filter((id) => id !== m.id),
                            })}
                          />
                          <span>{m.label}</span>
                        </label>
                      )
                    })}
                  </div>
                ) : null}
              </div>
            </div>

            {/* 10. 可见性 */}
            <div className="re-attr">
              <label className="re-attr__label" htmlFor="re-field-visibility">可见性</label>
              <div className="re-attr__val">
                <button
                  id="re-field-visibility"
                  type="button"
                  className="re-val-btn"
                  aria-expanded={activeField === 'visibility'}
                  onClick={() => setActiveField(activeField === 'visibility' ? null : 'visibility')}
                >
                  <span>{visLabel}</span>
                  <Icon name="down" size={12} />
                </button>
                {activeField === 'visibility' ? (
                  <div className="re-vis-extra">
                    <RecordVisibilityFields
                      visibility={payload.visibility}
                      onChange={(visibility) => onPatch({ visibility })}
                    />
                  </div>
                ) : null}
              </div>
            </div>
          </div>
        </section>

        {/* Section 2: Materials & Evidence */}
        <section className="re-aside__sec" aria-labelledby="record-materials-title">
          <div className="re-aside__head">
            <h2 id="record-materials-title">
              材料与证据
              <span className="hf-count">{materials.length}</span>
            </h2>
            <Button
              size="sm"
              variant="secondary"
              disabled={captureDisabled}
              onClick={() => onOpenMaterials('capture')}
            >
              采集证据
            </Button>
          </div>

          {/* Single-line dashed dropzone */}
          {uploads ? (
            <>
              <button
                type="button"
                className={cx('re-dropzone', dragging && 'is-drag', uploads.disabled && 'is-disabled')}
                disabled={uploads.disabled}
                aria-label="拖入或选择附件上传"
                onClick={() => fileInputRef.current?.click()}
                onDragOver={(e) => { e.preventDefault(); setDragging(true) }}
                onDragLeave={() => setDragging(false)}
                onDrop={handleDrop}
              >
                <Icon name="upload" size={13} />
                <span>拖入附件或点击上传</span>
              </button>
                <input
                  ref={fileInputRef}
                  type="file"
                  multiple
                  hidden
                  accept={ATTACHMENT_ACCEPT}
                  aria-label="选择附件文件"
                  onChange={(e) => {
                    const files = e.currentTarget.files ? Array.from(e.currentTarget.files) : []
                    if (files.length > 0 && !uploads.disabled) uploads.onFiles(files)
                    e.currentTarget.value = ''
                  }}
                />
              {uploads.notice ? <Notice tone="alert">{uploads.notice}</Notice> : null}
              {uploads.rows.length > 0 ? (
                <ul className="re-mat-list" aria-label="上传队列">
                  {uploads.rows.map((row) => (
                    <li key={row.client_id} className="re-mat-row">
                      <div className="re-mat-info">
                        <span className="re-mat-name hf-clip">{row.display_name}</span>
                        <span className="re-mat-meta">
                          {formatBytes(row.size_bytes)}{row.error ? ` · ${row.error}` : ` · ${row.status}`}
                        </span>
                      </div>
                      <div className="re-mat-actions">
                        {isActiveUpload(row.status) ? (
                          <Button size="sm" variant="ghost" onClick={() => uploads.onCancel(row.client_id)}>取消</Button>
                        ) : (
                          <>
                            {(row.status === 'failed' || row.status === 'cancelled' || row.status === 'expired') ? (
                              <Button size="sm" variant="ghost" disabled={uploads.disabled} onClick={() => uploads.onRetry(row.client_id)}>重试</Button>
                            ) : null}
                            <Button size="sm" variant="ghost" onClick={() => uploads.onRemove(row.client_id)}>移除</Button>
                          </>
                        )}
                      </div>
                    </li>
                  ))}
                </ul>
              ) : null}
            </>
          ) : null}

          {materials.length > 0 ? (
            <ul className="re-mat-list" aria-label="材料清单">
              {materials.map((item) => (
                <li key={`${item.kind}:${item.id}`} className="re-mat-row">
                  <div className="re-mat-info">
                    <span className="re-mat-name hf-clip" title={item.attachment?.display_name ?? item.label}>
                      {item.attachment?.display_name ?? item.label}
                    </span>
                    <span className="re-mat-meta">
                      {item.kind === 'evidence' ? (item.unsaved ? '待随发布保存' : '系统证据') : '附件'}
                    </span>
                  </div>
                  <div className="re-mat-actions">
                    {onInsertMaterial && item.available ? (
                      <button
                        type="button"
                        className="btn sm ghost is-icon"
                        title="插入正文引用"
                        aria-label={`插入${item.attachment?.display_name ?? item.label}`}
                        onClick={() => onInsertMaterial(item)}
                      >
                        <Icon name="plus" size={13} />
                      </button>
                    ) : null}
                    {onRemoveMaterial && (item.kind === 'attachment' || item.unsaved) ? (
                      <button
                        type="button"
                        className="btn sm ghost is-icon"
                        title="移除材料"
                        aria-label={`移除${item.attachment?.display_name ?? item.label}`}
                        disabled={item.unsaved === true && captureDisabled}
                        onClick={() => onRemoveMaterial(item)}
                      >
                        <Icon name="x" size={13} />
                      </button>
                    ) : null}
                  </div>
                </li>
              ))}
            </ul>
          ) : null}
        </section>

        {/* Subtle save-impact footer line */}
        <div className="re-impact-foot" aria-label="保存影响摘要">
          <span>待发布变更</span>
          <strong>{impactChanges.length === 0 ? '无字段变化' : `${impactChanges.length} 项`}</strong>
        </div>
      </Panel>

      {/* Subject picker modal */}
      <Modal
        open={subjectEditing}
        onClose={closeSubjectEditor}
        title="更换主体"
        size="md"
        footer={(
          <>
            <Button variant="ghost" onClick={closeSubjectEditor}>取消</Button>
            <Button
              variant="primary"
              disabled={!selectionValid}
              onClick={() => {
                if (!selectionValid || !subjectKind) return
                onPatch({ subjects: patchPrimarySubject(payload.subjects, subjectKind, subjectId) })
                closeSubjectEditor()
              }}
            >
              确认更换主体
            </Button>
          </>
        )}
      >
        {subjectEditing ? (
          <RecordImportDestinationPicker
            disabled={false}
            kind={subjectKind}
            subjectId={subjectId}
            notice="选择此记录的新主体。"
            onKindChange={(kind) => { setSubjectKind(kind); setSubjectId(''); setCatalog(null) }}
            onSubjectChange={(selection) => setSubjectId(selection?.id ?? '')}
            onCatalogChange={setCatalog}
          />
        ) : null}
        {duplicateSubject ? <Notice tone="alert">该主体和关联角色已存在。</Notice> : null}
      </Modal>
    </aside>
  )
}
