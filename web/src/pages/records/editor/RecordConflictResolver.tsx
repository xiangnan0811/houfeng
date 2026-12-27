import { useState } from 'react'

import { Button, Modal } from '../../../components/atoms'
import type { RecordDraftPayload, RecordRevision } from '../../../lib/types'
import {
  differingRecordFields,
  mergeRecordFields,
  recordComparablePayload,
  recordFieldText,
  type RecordComparableField,
} from '../recordFields'
import { RECORD_TYPE_LABELS } from '../recordLabels'
import { BUSINESS_STATUS_LABELS } from '../recordWorkspaceModel'
import { impactLevelLabel } from '../workspace/recordPresentation'
import { cx, Icon } from '../../../ui'
import { RevisionDiff } from './RevisionDiff'

type RecordConflictResolverProps = {
  open: boolean
  local: RecordDraftPayload
  server: RecordDraftPayload | RecordRevision
  base?: RecordDraftPayload | RecordRevision | null
  onClose: () => void
  onResolve: (payload: RecordDraftPayload) => void
}

function displayConflictField(payload: RecordDraftPayload, field: RecordComparableField): string {
  if (field === 'record_type') return RECORD_TYPE_LABELS[payload.record_type] ?? payload.record_type
  if (field === 'business_status') return payload.business_status ? (BUSINESS_STATUS_LABELS[payload.business_status] ?? payload.business_status) : '（空）'
  if (field === 'impact_level') return payload.impact_level ? impactLevelLabel(payload.impact_level) : '（空）'
  const raw = recordFieldText(payload, field)
  if (!raw) return '（空）'
  if (/_at$/.test(field) && Number.isFinite(Date.parse(raw))) {
    return new Date(raw).toLocaleString('zh-CN')
  }
  return raw
}

/** 修订冲突解决：hf-sheet xl 三列（字段 | 本地 | 线上）逐项点击选择，保留全量合并/覆盖/基线恢复。 */
export function RecordConflictResolver({
  open,
  local,
  server,
  base,
  onClose,
  onResolve,
}: RecordConflictResolverProps) {
  const localPayload = recordComparablePayload(local)
  const serverPayload = recordComparablePayload(server)
  const basePayload = base ? recordComparablePayload(base) : null
  const changed = differingRecordFields(localPayload, serverPayload)
  const changedKey = changed.map(({ field }) => field).join(',')
  const [selection, setSelection] = useState<{ key: string; fields: readonly RecordComparableField[] }>({
    key: changedKey,
    fields: [],
  })

  const serverFields = selection.key === changedKey ? selection.fields : []

  const chooseServer = (field: RecordComparableField, useServer: boolean) => {
    const remaining = serverFields.filter((item) => item !== field)
    setSelection({ key: changedKey, fields: useServer ? [...remaining, field] : remaining })
  }

  return (
    <Modal
      open={open}
      onClose={onClose}
      title="修订冲突"
      size="xl"
      contentClassName="hf-sheet"
      dialogRole="alertdialog"
      footer={(
        <div className="re-conflict-actions">
          {basePayload ? (
            <Button variant="ghost" onClick={() => onResolve(basePayload)}>恢复基线</Button>
          ) : null}
          <Button variant="secondary" onClick={() => onResolve(localPayload)}>全部保留本地</Button>
          <Button variant="secondary" onClick={() => onResolve(serverPayload)}>全部采用线上</Button>
          <Button
            variant="primary"
            onClick={() => onResolve(mergeRecordFields(localPayload, serverPayload, serverFields))}
          >
            应用所选合并
          </Button>
        </div>
      )}
    >
      <div className="re-conflict">
        <p className="re-conflict__lead">
          服务端已推进到更新版本。请逐项点击要保留的来源（本地或线上），确认合并前不会写入正式修订。
        </p>

        {changed.length === 0 ? (
          <p className="hf-dim">两侧字段一致，可直接应用或保留本地内容。</p>
        ) : (
          <div className="re-conflict-grid" role="table" aria-label="冲突字段三列对照">
            <div className="re-conflict-head" role="row">
              <span role="columnheader">字段</span>
              <span role="columnheader">本地草稿</span>
              <span role="columnheader">线上最新</span>
            </div>
            {changed.map(({ field, label }) => {
              const useServer = serverFields.includes(field)
              const isBody = field === 'body_markdown'
              return (
                <div key={field} className="re-conflict-row" role="row">
                  <div className="re-conflict-field" role="rowheader">{label}</div>
                  <button
                    type="button"
                    role="radio"
                    aria-checked={!useServer}
                    className={cx('re-conflict-choice', !useServer && 'is-picked')}
                    onClick={() => chooseServer(field, false)}
                  >
                    <span className="re-conflict-choice__tag">
                      {!useServer ? <Icon name="check" size={12} /> : null}
                      {!useServer ? '已选本地' : '选用本地'}
                    </span>
                    <pre className={cx('re-conflict-choice__val', isBody && 'is-mono')}>
                      {displayConflictField(localPayload, field)}
                    </pre>
                  </button>
                  <button
                    type="button"
                    role="radio"
                    aria-checked={useServer}
                    className={cx('re-conflict-choice', useServer && 'is-picked')}
                    onClick={() => chooseServer(field, true)}
                  >
                    <span className="re-conflict-choice__tag">
                      {useServer ? <Icon name="check" size={12} /> : null}
                      {useServer ? '已选线上' : '选用线上'}
                    </span>
                    <pre className={cx('re-conflict-choice__val', isBody && 'is-mono')}>
                      {displayConflictField(serverPayload, field)}
                    </pre>
                  </button>
                </div>
              )
            })}
          </div>
        )}
        {changed.length > 0 ? (
          <section aria-label="字段差异">
            <RevisionDiff base={serverPayload} local={localPayload} title="字段与正文差异" />
          </section>
        ) : null}
      </div>
    </Modal>
  )
}
