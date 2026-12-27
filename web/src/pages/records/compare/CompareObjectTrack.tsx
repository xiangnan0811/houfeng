import { visualAttrs } from '../../../ui/visualAttrs'
import { useState, type CSSProperties } from 'react'

import { Button } from '../../../components/atoms'
import { formatDateTime } from '../../../lib/format'
import type { ComparisonCandidateItem } from '../../../lib/types'
import { evidenceKindLabel, identityTypeLabel, QUALITY_BADGE_LABELS } from '../evidence/evidencePresentation'
import { ComparisonRevisionEvidenceDialog } from './ComparisonRevisionEvidenceDialog'
import { evidenceChoiceMeta } from './comparisonEvidenceCopy'
import {
  COMPARISON_FIXED_ITEM_LIMIT,
  COMPARISON_SELECTION_LIMIT_ERROR,
  comparisonFixedItemKey,
  type ComparisonURLFixedItem,
  type ComparisonURLState,
} from './comparisonQueryState'
import type { BasketIdentity } from './useComparisonBasketIdentity'
import { resolveSlotLabel, SLOT_COLORS } from './comparisonSlots'
import { cx, Icon, Menu, Notice, Panel } from '../../../ui'

type RevisionItem = Extract<ComparisonURLFixedItem, { record_id: string }>

type Props = {
  query: ComparisonURLState | null
  identities: ReadonlyMap<string, BasketIdentity>
  candidates: ComparisonCandidateItem[] | null
  loading: boolean
  selectionError: string | null
  onAdd: () => void
  onSetBaseline: (index: number) => void
  onRemove: (key: string) => void
  onConfirmCandidates: (items: ComparisonURLFixedItem[]) => void
  onReviseSnapshots: (item: RevisionItem, snapshotIds: string[]) => void
}

function dedupeCandidates(candidates: readonly ComparisonCandidateItem[]): ComparisonCandidateItem[] {
  const seen = new Set<string>()
  const unique: ComparisonCandidateItem[] = []
  for (const c of candidates) {
    if (seen.has(c.snapshot_id)) continue
    seen.add(c.snapshot_id)
    unique.push(c)
  }
  return unique
}

/** 第一行对象轨道（84px 高槽位）：色标 + 真实名 + 时间窗，基准格左上“基准”，其余格进 Menu；空态为两格虚线占位“选第一份/选第二份”。 */
export function CompareObjectTrack({
  query,
  identities,
  candidates,
  loading,
  selectionError,
  onAdd,
  onSetBaseline,
  onRemove,
  onConfirmCandidates,
  onReviseSnapshots,
}: Props) {
  const [revisionItem, setRevisionItem] = useState<RevisionItem | null>(null)
  const [checked, setChecked] = useState<string[]>([])
  const [limitError, setLimitError] = useState<string | null>(null)

  const items = query?.mode === 'fixed' ? query.items ?? [] : []
  const baseline = query?.baseline ?? 0
  const candidateMode = query?.mode === 'candidate'
  const deduped = candidateMode && candidates ? dedupeCandidates(candidates) : []
  const availableIds = new Set(deduped.map((candidate) => candidate.snapshot_id))
  const selected = checked.filter((id) => availableIds.has(id))

  function toggleCandidate(snapshotId: string) {
    setChecked((previous) => {
      const curr = previous.filter((id) => availableIds.has(id))
      if (curr.includes(snapshotId)) {
        setLimitError(null)
        return curr.filter((x) => x !== snapshotId)
      }
      if (curr.length >= COMPARISON_FIXED_ITEM_LIMIT) {
        setLimitError(COMPARISON_SELECTION_LIMIT_ERROR)
        return curr
      }
      setLimitError(null)
      return [...curr, snapshotId]
    })
  }

  return (
    <>
      {selectionError ? <Notice tone="alert">{selectionError}</Notice> : null}
      {limitError ? <Notice tone="alert">{limitError}</Notice> : null}

      {/* Candidate selection panel when entering with subjects in candidate mode */}
      {candidateMode ? (
        <Panel flush aria-label="候选证据选择">
          <div className="rc-candidates">
            <div className="rc-cand-head">
              <div>
                <strong>从候选中勾选 2–{COMPARISON_FIXED_ITEM_LIMIT} 份证据</strong>
                <span className="hf-dim" {...visualAttrs({ marginLeft: 8, fontSize: 12.5 })}>
                  共 {deduped.length} 份候选，已选 {selected.length} 份
                </span>
              </div>
              <div className="rc-state-actions">
                <Button size="sm" variant="secondary" onClick={onAdd}>添加其他对象</Button>
                <Button
                  size="sm"
                  variant="primary"
                  disabled={loading || selected.length < 2}
                  onClick={() => onConfirmCandidates(selected.map((snapshot_id) => ({ snapshot_id })))}
                >
                  确认比较 ({selected.length})
                </Button>
              </div>
            </div>
            {loading ? (
              <p className="hf-dim" {...visualAttrs({ margin: 0, fontSize: 13 })}>正在加载候选证据…</p>
            ) : deduped.length === 0 ? (
              <p className="hf-dim" {...visualAttrs({ margin: 0, fontSize: 13 })}>当前时间窗内暂无候选证据，可调整条件或手动添加对象。</p>
            ) : (
              <div className="rc-cand-list">
                {deduped.map((c, idx) => {
                  const on = selected.includes(c.snapshot_id)
                  const meta = evidenceChoiceMeta({
                    timeLabel: formatDateTime(c.captured_at),
                    kindLabel: identityTypeLabel(c.subject.kind),
                    qualityLabel: QUALITY_BADGE_LABELS[c.quality_status] ?? null,
                  })
                  return (
                    <label key={c.snapshot_id} className={cx('rc-cand-item', on && 'is-on')}>
                      <input type="checkbox" checked={on} onChange={() => toggleCandidate(c.snapshot_id)} />
                      <span className="rc-cand-copy">
                        <strong>{evidenceKindLabel(c.kind)} · 候选 #{idx + 1}</strong>
                        <span className="mono">{meta}</span>
                      </span>
                    </label>
                  )
                })}
              </div>
            )}
          </div>
        </Panel>
      ) : (
        <div className="rc-track" aria-label="比较对象轨道">
          {items.length === 0 ? (
            <>
              <button type="button" className="rc-slot-add" onClick={onAdd}>
                <span><Icon name="plus" size={14} /> 选第一份</span>
                <small>作为对照基准</small>
              </button>
              <button type="button" className="rc-slot-add" onClick={onAdd}>
                <span><Icon name="plus" size={14} /> 选第二份</span>
                <small>与基准对比差异</small>
              </button>
            </>
          ) : (
            <>
              {items.map((item, idx) => {
                const key = comparisonFixedItemKey(item)
                const isBase = idx === baseline
                const color = SLOT_COLORS[idx % SLOT_COLORS.length]
                const slot = resolveSlotLabel(item, identities.get(key), idx)
                const menuItems = [
                  ...(!isBase ? [{ label: '设为基准', icon: 'flag' as const, onSelect: () => onSetBaseline(idx) }] : []),
                  ...('record_id' in item
                    ? [{ label: '选择修订内证据', icon: 'stack' as const, onSelect: () => setRevisionItem(item) }]
                    : []),
                  { label: '移出', icon: 'trash' as const, danger: true, onSelect: () => onRemove(key) },
                ]

                return (
                  <div
                    key={key}
                    className={cx('rc-slot', isBase && 'is-base')}
                    {...visualAttrs({ '--slot-color': color } as CSSProperties)}
                  >
                    <div className="rc-slot__top">
                      <span className="rc-swatch" aria-hidden="true" />
                      {isBase ? <span className="rc-base-tag">基准</span> : null}
                      <span className="rc-slot__name" title={slot.title}>{slot.title}</span>
                      <span className="rc-slot__menu">
                        <Menu
                          icon="more"
                          variant="ghost"
                          size="sm"
                          ariaLabel={`操作 ${slot.title}`}
                          groups={[{ items: menuItems }]}
                        />
                      </span>
                    </div>
                    <span className="rc-slot__meta mono" title={slot.meta}>{slot.meta || '—'}</span>
                  </div>
                )
              })}

              {items.length === 1 ? (
                <button type="button" className="rc-slot-add" onClick={onAdd}>
                  <span><Icon name="plus" size={14} /> 选第二份</span>
                  <small>至少 2 份开始比较</small>
                </button>
              ) : items.length < COMPARISON_FIXED_ITEM_LIMIT ? (
                <button type="button" className="rc-slot-add" onClick={onAdd} aria-label="添加比较对象">
                  <span><Icon name="plus" size={14} /> 添加</span>
                  <small>最多 {COMPARISON_FIXED_ITEM_LIMIT} 份</small>
                </button>
              ) : null}
            </>
          )}
        </div>
      )}

      <ComparisonRevisionEvidenceDialog
        item={revisionItem}
        onClose={() => setRevisionItem(null)}
        onApply={(item, snapshotIds) => {
          onReviseSnapshots(item, snapshotIds)
          setRevisionItem(null)
        }}
      />
    </>
  )
}
