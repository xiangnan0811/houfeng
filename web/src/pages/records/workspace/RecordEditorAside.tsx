import { useState } from 'react'

import { Button, Input, Modal, Select } from '../../../components/atoms'
import { RecordVisibilityFields } from './RecordVisibilityFields'
import { RecordRevisionCollaborationControls } from '../../../components/RecordRevisionCollaborationControls'
import type { RecordCollaborationMemberOption } from '../../../components/RecordRevisionCollaborationControls'
import type {
  RecordBusinessStatus,
  RecordDraftPayload,
  RecordRevision,
  RecordSubjectKind,
  RecordType,
} from '../../../lib/types'
import type { RecordMaterialItem } from '../editor/RecordMaterialDrawer'
import { RecordMaterialList } from '../editor/RecordMaterialList'
import { RecordOutline } from '../editor/RecordOutline'
import { RecordSaveImpact } from '../editor/RecordSaveImpact'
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
import { countClass, IMPACT_LEVEL_OPTIONS, primarySubject, subjectLabel } from './recordPresentation'

type RecordEditorAsideProps = {
  payload: RecordDraftPayload
  baseline: RecordRevision | null
  members: readonly RecordCollaborationMemberOption[]
  materials: readonly RecordMaterialItem[]
  onPatch: (patch: Partial<RecordDraftPayload>) => void
  onOpenMaterials: () => void
  subjectEditing: boolean
  onSubjectEditingChange: (editing: boolean) => void
}

export function RecordEditorAside({ payload, baseline, members, materials, onPatch, onOpenMaterials, subjectEditing, onSubjectEditingChange }: RecordEditorAsideProps) {
  const subject = primarySubject(payload.subjects)
  const [tagDraft, setTagDraft] = useState('')
  const [tagError, setTagError] = useState<string | null>(null)
  const [subjectKind, setSubjectKind] = useState<RecordSubjectKind | ''>('')
  const [subjectId, setSubjectId] = useState('')
  const [catalog, setCatalog] = useState<RecordImportCatalog | null>(null)
  const duplicateSubject = payload.subjects.some((item) => item !== subject && item.kind === subjectKind && item.source_id === subjectId && item.role === subject?.role)
  const selectionValid = subjectKind !== '' && subjectId.trim() !== '' && !duplicateSubject && catalog?.kind === subjectKind && catalog.ids.includes(subjectId)

  function closeSubjectEditor() {
    setSubjectKind('')
    setSubjectId('')
    setCatalog(null)
    onSubjectEditingChange(false)
  }

  function addTag() {
    const error = tagValidationError(tagDraft, payload.tags)
    setTagError(error)
    if (error) return
    onPatch({ tags: [...payload.tags, tagDraft] })
    setTagDraft('')
  }

  return (
    <>
      <section className="record-section" aria-labelledby="record-attributes-title">
        <h2 className="record-section__title" id="record-attributes-title">属性</h2>
        <div className="record-form-grid">
          <Select
            label="记录类型"
            value={payload.record_type}
            onChange={(event) => onPatch(applyRecordTypeChange(event.target.value as RecordType))}
          >
            {labelOptions(RECORD_TYPE_LABELS).map((option) => (
              <option key={option.value} value={option.value}>{option.label}</option>
            ))}
          </Select>
          {typeSupportsBusinessStatus(payload.record_type) ? (
            <Select
              label="业务状态"
              value={payload.business_status}
              onChange={(event) => onPatch({ business_status: event.target.value as RecordBusinessStatus })}
            >
              {businessStatusesForType(payload.record_type).map((status) => (
                <option key={status} value={status}>{BUSINESS_STATUS_LABELS[status]}</option>
              ))}
            </Select>
          ) : null}
          <Select label="影响级别" value={payload.impact_level} onChange={(event) => onPatch({ impact_level: event.target.value })}>
            {IMPACT_LEVEL_OPTIONS.map((option) => (
              <option key={option.value} value={option.value}>{option.label}</option>
            ))}
            {/* 既有记录里的自定义级别保留为可选项，不在编辑时被静默改写。 */}
            {payload.impact_level && !IMPACT_LEVEL_OPTIONS.some((option) => option.value === payload.impact_level) ? (
              <option value={payload.impact_level}>{payload.impact_level}</option>
            ) : null}
          </Select>
          <RecordVisibilityFields
            visibility={payload.visibility}
            onChange={(visibility) => onPatch({ visibility })}
          />
          <div className="record-form-grid__wide">
            <p>主体：{subject?.source_id ? subjectLabel(subject) : '尚未选择'}</p>
            <Button size="sm" variant="secondary" onClick={() => onSubjectEditingChange(true)}>更换主体</Button>
          </div>
          <div className="record-form-grid__wide">
            <p>标签</p>
            <ul aria-label="已有标签">
              {payload.tags.map((tag, index) => (
                <li key={`${tag}-${index}`}>
                  <span>{tag}</span>{' '}
                  <Button size="sm" variant="ghost" aria-label={`移除标签 ${tag}`} onClick={() => onPatch({ tags: payload.tags.filter((_, position) => position !== index) })}>移除</Button>
                </li>
              ))}
            </ul>
            <Input label="新标签" {...(tagError ? { error: tagError } : {})} value={tagDraft} onChange={(event) => { setTagDraft(event.target.value); setTagError(null) }} />
            <Button size="sm" variant="secondary" onClick={addTag}>添加标签</Button>
          </div>
          <div className="record-form-grid__wide">
            <Input
              label="发生时间"
              type="datetime-local"
              value={toDateTimeLocal(payload.occurred_at)}
              onChange={(event) => {
                const value = event.target.value
                if (!value) {
                  onPatch({ occurred_at: null })
                  return
                }
                const parsed = new Date(value)
                if (!Number.isNaN(parsed.getTime())) {
                  onPatch({ occurred_at: parsed.toISOString() })
                }
              }}
            />
          </div>
        </div>
      </section>
      <Modal open={subjectEditing} onClose={closeSubjectEditor} title="更换主体" footer={(
        <>
          <Button variant="secondary" onClick={closeSubjectEditor}>取消</Button>
          <Button disabled={!selectionValid} onClick={() => {
            if (!selectionValid || !subjectKind) return
            onPatch({ subjects: patchPrimarySubject(payload.subjects, subjectKind, subjectId) })
            closeSubjectEditor()
          }}>确认更换主体</Button>
        </>
      )}>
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
        {duplicateSubject ? <p role="alert">该主体和关联角色已存在</p> : null}
      </Modal>

      <RecordRevisionCollaborationControls
        state="ready"
        members={members}
        ownerId={payload.owner_id}
        participantIds={payload.participant_ids}
        followUpAt={toDateTimeLocal(payload.follow_up_at)}
        onOwnerChange={(ownerId) => onPatch({ owner_id: ownerId })}
        onParticipantToggle={(participantId, selected) => onPatch({
          participant_ids: selected
            ? [...new Set([...payload.participant_ids, participantId])]
            : payload.participant_ids.filter((id) => id !== participantId),
        })}
        onFollowUpChange={(followUpAt) => onPatch({ follow_up_at: followUpAt ? new Date(followUpAt).toISOString() : null })}
      />

      <section className="record-section" aria-labelledby="record-publish-title">
        <h2 className="record-section__title" id="record-publish-title">发布</h2>
        <Input label="保存原因" value={payload.save_reason} onChange={(event) => onPatch({ save_reason: event.target.value })} />
        <RecordSaveImpact baseline={baseline} payload={payload} />
      </section>

      <section className="record-section" aria-labelledby="record-materials-title">
        <div className="record-section__head">
          <h2 className="record-section__title" id="record-materials-title">
            材料 <span className={countClass(materials.length)}>{materials.length}</span>
          </h2>
          <Button size="sm" variant="secondary" onClick={onOpenMaterials}>管理材料</Button>
        </div>
        {materials.length > 0 ? <RecordMaterialList items={materials} /> : null}
      </section>

      <RecordOutline source={payload.body_markdown} minHeadings={1} />
    </>
  )
}

function toDateTimeLocal(value?: string | null): string {
  if (!value) return ''
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return ''
  const pad = (part: number) => String(part).padStart(2, '0')
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`
}
