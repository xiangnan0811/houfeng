import { visualAttrs } from '../ui/visualAttrs'
import { useMemo, useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'

import { Button, Input, Modal, SegmentedControl, Select } from '../components/atoms'
import { useAuth } from '../lib/auth-context'
import type { ComparisonAlignment } from '../lib/types'
import { metricLabel } from './records/evidence/evidencePresentation'
import { comparisonEvidenceKindLabel, presentComparisonReason } from './records/compare/comparisonLabels'
import { ComparisonObjectDialog } from './records/compare/ComparisonObjectDialog'
import {
  comparisonFixedItemKey,
  comparisonKindKey,
  comparisonSeriesMetrics,
  defaultComparisonMetric,
  defaultComparisonWindow,
  isHostOrProbeKind,
  type ComparisonURLFixedItem,
} from './records/compare/comparisonQueryState'
import { CompareCompatStrip, CompareMatrixInstrument } from './records/compare/CompareMatrixInstrument'
import { CompareObjectTrack } from './records/compare/CompareObjectTrack'
import { resolveSlotLabel, SLOT_COLORS } from './records/compare/comparisonSlots'
import { useComparisonBasketIdentity } from './records/compare/useComparisonBasketIdentity'
import { useComparisonWorkbench } from './records/compare/useComparisonWorkbench'
import { Icon, Menu, Notice, PageHead, Panel } from '../ui'
import './records/RecordWorkspace.css'
import './records/compare/RecordCompare.css'

const pad2 = (n: number) => String(n).padStart(2, '0')

/** The query keeps UTC instants; the field shows and takes local time. */
const localInput = (iso: string) => {
  const d = new Date(iso)
  return Number.isNaN(d.getTime()) ? '' : `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}T${pad2(d.getHours())}:${pad2(d.getMinutes())}`
}
const utcInput = (value: string) => {
  const d = new Date(value)
  return Number.isNaN(d.getTime()) ? null : d.toISOString().replace(/\.\d{3}Z$/, 'Z')
}

function compactWindow(from: string, to: string): string {
  const s = new Date(from)
  const e = new Date(to)
  if (Number.isNaN(s.getTime()) || Number.isNaN(e.getTime())) return `${from} → ${to}`
  const sameDay = s.getFullYear() === e.getFullYear() && s.getMonth() === e.getMonth() && s.getDate() === e.getDate()
  const left = `${pad2(s.getMonth() + 1)}-${pad2(s.getDate())} ${pad2(s.getHours())}:${pad2(s.getMinutes())}`
  const right = sameDay
    ? `${pad2(e.getHours())}:${pad2(e.getMinutes())}`
    : `${pad2(e.getMonth() + 1)}-${pad2(e.getDate())} ${pad2(e.getHours())}:${pad2(e.getMinutes())}`
  return `${left} → ${right}`
}

const ALIGNMENT_ITEMS: ReadonlyArray<{ value: ComparisonAlignment; label: string }> = [
  { value: 'actual_coverage', label: '实际覆盖' },
  { value: 'common_overlap', label: '共同重叠' },
]

function revisionWithSnapshots(
  item: Extract<ComparisonURLFixedItem, { record_id: string }>,
  snapshotIds: string[],
): ComparisonURLFixedItem {
  return snapshotIds.length
    ? { record_id: item.record_id, revision_id: item.revision_id, snapshot_ids: snapshotIds }
    : { record_id: item.record_id, revision_id: item.revision_id }
}

/**
 * 记录横向比较工作台（/records/compare）：
 * - 顶栏：标题 + meta（N 份，同类型可比）+ primary「另存为记录」+ Menu「清空」
 * - 第一行：84px 水平对象轨道（色标 + 真实名 + 时间窗，空态双虚线槽位）
 * - 第二行：可比性 5 项细带（类型/单位/精度/覆盖/时间重叠），点开看完整审查
 * - 第三行：单行条件栏（类型/时间窗/对齐/指标 + 条件弹层收容桶宽、容差、起止时间）
 * - 第四行：偏差偏移条矩阵主仪表（点行展开基准加粗的重叠趋势图），未确认/撤销/损坏链接状态均在矩阵位展示
 */
export function RecordComparisonPage() {
  const navigate = useNavigate()
  const { user } = useAuth()
  const { state, commands } = useComparisonWorkbench({ userId: user?.user_id ?? '' })

  const [pickerOpen, setPickerOpen] = useState(false)
  const [condModalOpen, setCondModalOpen] = useState(false)
  const [saveModalOpen, setSaveModalOpen] = useState(false)

  const query = state.query.ok ? state.query.state : null
  const linkProblem = state.query.ok ? null : state.query.reason
  const items = useMemo(() => query?.mode === 'fixed' ? query.items ?? [] : [], [query])
  const baseline = query?.baseline ?? 0
  const identities = useComparisonBasketIdentity(items)

  const comparison = state.comparison
  const activeKind = query?.kind || (comparison?.available_kinds[0] ? comparisonKindKey(comparison.available_kinds[0]) : undefined)
  const seriesMetrics = useMemo(
    () => (comparison && isHostOrProbeKind(activeKind) ? comparisonSeriesMetrics(comparison.series) : []),
    [comparison, activeKind],
  )
  const activeMetric = query?.metric || seriesMetrics[0] || (activeKind ? defaultComparisonMetric(activeKind) : undefined)

  const slots = useMemo(
    () =>
      items.map((item, idx) => {
        const key = comparisonFixedItemKey(item)
        const resolved = resolveSlotLabel(item, identities.get(key), idx)
        return {
          index: idx,
          title: resolved.title,
          color: SLOT_COLORS[idx % SLOT_COLORS.length]!,
          isBase: idx === baseline,
        }
      }),
    [items, identities, baseline],
  )

  const fallbackWindow = defaultComparisonWindow()
  const evidenceFrom = query?.requested_from ?? fallbackWindow.requested_from
  const evidenceTo = query?.requested_to ?? fallbackWindow.requested_to
  const basketSnapshotIds = items.flatMap((it) => ('snapshot_id' in it ? [it.snapshot_id] : []))

  const metaText = (() => {
    if (linkProblem === 'invalid') return '链接已损坏'
    if (linkProblem === 'unknown_version') return '不支持的链接版本'
    if (query?.mode === 'candidate') return `候选模式 · ${state.candidates?.length ?? 0} 份候选`
    if (items.length === 0) return '选择 2–6 份证据进行对比'
    if (items.length === 1) return '已选 1 份 · 再选 1 份开始比较'
    if (!comparison) return `${items.length} 份`
    return comparison.review.length === 0
      ? `${items.length} 份，同类型可比`
      : `${items.length} 份，${comparison.review.length} 项可比性注意`
  })()

  const canSaveBtn = state.saveUnresolved || Boolean(comparison && !state.saveBlocked)

  return (
    <div className="hf-page rc-page">
      <PageHead
        title="横向比较"
        meta={<span>{metaText}</span>}
        actions={
          <>
            {canSaveBtn ? (
              <Button
                variant="primary"
                size="md"
                className="rc-touch-target"
                onClick={() => setSaveModalOpen(true)}
              >
                {state.saveUnresolved && !state.savedRecordId ? '确认另存为记录' : '另存为记录'}
              </Button>
            ) : null}
            <Menu
              icon="more"
              variant="secondary"
              ariaLabel="更多比较操作"
              groups={[
                {
                  items: [
                    { label: '添加比较对象', icon: 'plus', onSelect: () => setPickerOpen(true) },
                    ...(items.length > 0
                      ? [{ label: '清空比较篮', icon: 'trash' as const, danger: true, onSelect: commands.clearFixedItems }]
                      : []),
                    { label: '返回运维记录', icon: 'book', to: '/records' },
                  ],
                },
              ]}
            />
          </>
        }
      />

      {/* Unresolved save / saved banner directly visible if active */}
      {state.saveUnresolved && !state.savedRecordId ? (
        <Notice
          tone="alert"
          action={
            <Button size="sm" variant="secondary" onClick={() => setSaveModalOpen(true)}>
              处理未确认另存
            </Button>
          }
        >
          上次另存的结果尚未确认，原请求仍保留；点击查看并重试确认或放弃本地状态。
        </Notice>
      ) : null}
      {state.savedRecordId ? (
        <Notice
          tone="ok"
          action={<Link className="btn sm secondary" to={`/records/${encodeURIComponent(state.savedRecordId)}`}>查看比较记录</Link>}
        >
          比较记录已保存。
        </Notice>
      ) : null}

      {/* Row 1: Horizontal Object Track (84px) */}
      {linkProblem !== 'invalid' && linkProblem !== 'unknown_version' ? (
        <CompareObjectTrack
          key={query?.mode === 'candidate' ? JSON.stringify(query) : 'fixed'}
          query={query}
          identities={identities}
          candidates={state.candidates}
          loading={state.loading}
          selectionError={state.selectionError}
          onAdd={() => setPickerOpen(true)}
          onSetBaseline={commands.setBaseline}
          onRemove={commands.removeFixedItem}
          onConfirmCandidates={commands.confirmCandidates}
          onReviseSnapshots={(item, snapshotIds) => commands.addFixedItem(revisionWithSnapshots(item, snapshotIds))}
        />
      ) : null}

      {/* Row 2: Thin 5-check Comparability Strip */}
      {comparison && !state.loading ? (
        <CompareCompatStrip comparison={comparison} slots={slots} />
      ) : null}

      {/* Row 3: Single-line Conditions Toolbar */}
      {query ? (
        <div className="rc-cond-bar" aria-label="比较条件工具栏">
          {comparison && comparison.available_kinds.length > 1 ? (
            <SegmentedControl
              label="证据类型"
              items={comparison.available_kinds.map((k) => ({
                value: comparisonKindKey(k),
                label: comparisonEvidenceKindLabel(k.kind),
              }))}
              value={activeKind ?? comparisonKindKey(comparison.available_kinds[0]!)}
              onChange={(kind) => commands.selectKind(kind, defaultComparisonMetric(kind))}
            />
          ) : null}

          <button
            type="button"
            className="rc-cond-pill mono"
            title="修改时间窗口、桶宽与容差"
            onClick={() => setCondModalOpen(true)}
          >
            <Icon name="calendar" size={13} />
            <span>{compactWindow(query.requested_from, query.requested_to)}</span>
          </button>

          <SegmentedControl<ComparisonAlignment>
            label="对齐方式"
            items={ALIGNMENT_ITEMS}
            value={query.alignment ?? 'actual_coverage'}
            onChange={commands.setAlignment}
          />

          {seriesMetrics.length > 1 && activeKind ? (
            <Select
              label=""
              aria-label="比较指标"
              value={activeMetric ?? seriesMetrics[0]!}
              onChange={(e) => commands.selectKind(activeKind, e.target.value)}
            >
              {seriesMetrics.map((m) => (
                <option key={m} value={m}>{metricLabel(m)}</option>
              ))}
            </Select>
          ) : null}

          <div className="hf-spring" />

          <button
            type="button"
            className="rc-cond-pill"
            onClick={() => setCondModalOpen(true)}
          >
            <Icon name="filter" size={13} />
            <span>
              条件
              <small className="hf-dim mono" {...visualAttrs({ marginLeft: 5 })}>
                ±{query.tolerance_seconds ?? 60}s{query.bucket_seconds ? ` · ${query.bucket_seconds}s` : ''}
              </small>
            </span>
          </button>
        </div>
      ) : null}

      {/* Row 4: Main Matrix Instrument (all non-ready states occupy this exact position) */}
      {linkProblem === 'invalid' || linkProblem === 'unknown_version' ? (
        <Panel>
          <div className="rc-state-row" role="alert">
            <div className="rc-state-copy">
              <strong>{linkProblem === 'unknown_version' ? '不支持的比较链接版本' : '比较链接已损坏'}</strong>
              <span>{linkProblem === 'unknown_version' ? '当前客户端打不开这个版本的比较链接，可重新添加对象。' : '这条比较链接无法读取，可重新添加对象。'}</span>
            </div>
            <Button size="sm" variant="primary" onClick={() => setPickerOpen(true)}>添加对象</Button>
          </div>
        </Panel>
      ) : state.loading ? (
        <Panel>
          <div className="rc-state-row" role="status">
            <div className="rc-state-copy">
              <strong>正在对齐并计算差异…</strong>
              <span>条件更新后已作废旧结果，正在按当前参数重新计算。</span>
            </div>
            <Button size="sm" variant="secondary" className="rc-touch-target" onClick={commands.cancel}>取消比较</Button>
          </div>
        </Panel>
      ) : state.cancelled ? (
        <Panel>
          <div className="rc-state-row" role="status">
            <div className="rc-state-copy">
              <strong>已取消比较</strong>
              <span>
                {state.reevaluationRequired
                  ? '上次另存未被接受，需要重新比较成功后才能重试确认。'
                  : '条件已更新，旧结果已收起，不会继续展示。'}
              </span>
            </div>
            <Button size="sm" variant="primary" onClick={commands.reevaluate}>重新比较</Button>
          </div>
        </Panel>
      ) : state.error ? (
        <Panel>
          <div className="rc-state-row" role="alert">
            <div className="rc-state-copy">
              <strong>比较不可用</strong>
              <span>{state.error}{state.errorCode ? `（${state.errorCode}）` : ''}</span>
            </div>
            <div className="rc-state-actions">
              {state.reevaluationRequired ? (
                <Button size="sm" variant="primary" onClick={commands.reevaluate}>重新比较</Button>
              ) : null}
              <Button size="sm" variant="secondary" onClick={() => navigate('/records')}>返回记录列表</Button>
            </div>
          </div>
        </Panel>
      ) : comparison ? (
        <>
          {state.reevaluationRequired ? (
            <Notice
              tone="alert"
              action={<Button size="sm" variant="secondary" onClick={commands.reevaluate}>重新比较</Button>}
            >
              上次另存未被接受，原请求仍保留；需重新比较到可另存后才能重试确认。
            </Notice>
          ) : null}
          <CompareMatrixInstrument
            comparison={comparison}
            activeKind={activeKind}
            activeMetric={activeMetric}
            baseline={baseline}
            slots={slots}
            onSelectMetric={(metric) => {
              if (activeKind) commands.selectKind(activeKind, metric)
            }}
          />
        </>
      ) : query?.mode === 'fixed' && items.length < 2 ? (
        <Panel>
          <div className="rc-state-row" role="status">
            <div className="rc-state-copy">
              <strong>{items.length === 0 ? '先从上方轨道选择两份证据' : '再选择一份证据即可生成对比矩阵'}</strong>
              <span>支持 2–6 份主机监控、入口探测、IP 质量、订阅成本或记录修订。</span>
            </div>
            <Button size="sm" variant="secondary" onClick={() => setPickerOpen(true)}>添加对象</Button>
          </div>
        </Panel>
      ) : null}

      {/* Conditions Modal (桶宽 / 容差 / 证据起止 / 基准项) */}
      {query ? (
        <Modal
          open={condModalOpen}
          onClose={() => setCondModalOpen(false)}
          title="比较条件"
          size="md"
          footer={<Button variant="primary" onClick={() => setCondModalOpen(false)}>完成</Button>}
        >
          <div className="rc-modal-form">
            <p className="hf-dim" {...visualAttrs({ margin: 0, fontSize: 12.5 })}>
              修改任一条件会立即取消旧结果并按新参数重新计算。
            </p>
            <Input
              label="请求开始"
              type="datetime-local"
              value={localInput(query.requested_from)}
              onChange={(e) => { const at = utcInput(e.target.value); if (at) commands.setWindow(at, query.requested_to) }}
            />
            <Input
              label="请求结束"
              type="datetime-local"
              value={localInput(query.requested_to)}
              onChange={(e) => { const at = utcInput(e.target.value); if (at) commands.setWindow(query.requested_from, at) }}
            />
            <div className="rc-modal-pair">
              <Input
                label="容差（秒）"
                type="number"
                value={String(query.tolerance_seconds ?? 60)}
                onChange={(e) => commands.setToleranceSeconds(Number(e.target.value))}
              />
              <Input
                label="桶宽（秒，空为自动）"
                type="number"
                placeholder="自动"
                value={query.bucket_seconds == null ? '' : String(query.bucket_seconds)}
                onChange={(e) => {
                  const next = e.target.value.trim()
                  commands.setBucketSeconds(next === '' ? null : Number(next))
                }}
              />
            </div>
            {query.mode === 'fixed' && items.length > 0 ? (
              <Select
                label="基准项"
                value={String(baseline)}
                onChange={(e) => commands.setBaseline(Number(e.target.value))}
              >
                {slots.map((s) => (
                  <option key={s.index} value={s.index}>{s.title}</option>
                ))}
              </Select>
            ) : null}
          </div>
        </Modal>
      ) : null}

      {/* Save as Record Small Modal (标题 + 结论 + 摘要预览) */}
      <Modal
        open={saveModalOpen}
        onClose={() => setSaveModalOpen(false)}
        title="另存为记录"
        size="sm"
        footer={
          state.saveBlocked ? (
            <Button variant="secondary" onClick={() => setSaveModalOpen(false)}>关闭</Button>
          ) : (
            <>
              <Button variant="ghost" disabled={state.saving} onClick={() => setSaveModalOpen(false)}>取消</Button>
              {state.saveUnresolved && !state.savedRecordId ? (
                <Button
                  variant="secondary"
                  disabled={state.saving}
                  title="只清除本地的待确认状态，不会撤销已发出的请求"
                  onClick={commands.discardUnresolvedSave}
                >
                  放弃确认
                </Button>
              ) : null}
              <Button
                variant="primary"
                disabled={state.saving}
                onClick={() => { void commands.save() }}
              >
                {state.saving ? '正在另存…' : state.saveUnresolved && !state.savedRecordId ? '重试确认另存' : '保存为记录'}
              </Button>
            </>
          )
        }
      >
        <div className="rc-modal-form">
          {state.saveFeedback ? <Notice tone="alert">{state.saveFeedback}</Notice> : null}

          <div className="rc-save-preview">
            <strong>比较摘要</strong>
            <span>{slots.map((s) => s.title).join(' vs ') || `${items.length} 份对象`}</span>
            <span className="mono hf-dim">
              {compactWindow(evidenceFrom, evidenceTo)} · {query?.alignment === 'common_overlap' ? '共同重叠' : '实际覆盖'}
            </span>
          </div>

          {state.saveBlocked ? (
            <Notice tone="alert">
              当前结果暂不可另存：
              {(comparison?.save_eligibility.blockers ?? []).length > 0
                ? (comparison?.save_eligibility.blockers ?? []).map((b) => presentComparisonReason(b).label).join('、')
                : '缺少有效的比较意图，请重新比较后再保存。'}
            </Notice>
          ) : (
            <>
              <Input
                label="记录标题"
                placeholder="例如：Frankfurt-02 与 Tokyo-01 高负载对比"
                value={state.title}
                disabled={state.saveUnresolved}
                onChange={(e) => commands.setTitle(e.target.value)}
              />
              <label className="input-field">
                <span className="input-field__label">人工结论</span>
                <textarea
                  className="input rc-save-textarea"
                  rows={4}
                  placeholder="记录差异归因、是否可信及下一步动作…"
                  value={state.conclusion}
                  disabled={state.saveUnresolved}
                  onChange={(e) => commands.setConclusion(e.target.value)}
                />
              </label>
              {state.saveUnresolved && !state.savedRecordId ? (
                <p className="hf-dim" {...visualAttrs({ margin: 0, fontSize: 12 })} role="status">
                  上次另存的结果尚未确认。重试会原样重发那次请求，不会另建记录；确认前不能修改标题和结论。
                </p>
              ) : null}
              {state.savedRecordId ? (
                <Notice
                  tone="ok"
                  action={<Link className="btn sm secondary" to={`/records/${encodeURIComponent(state.savedRecordId)}`}>查看比较记录</Link>}
                >
                  比较记录已保存。
                </Notice>
              ) : null}
            </>
          )}
        </div>
      </Modal>

      {/* Object Picker Dialog (preserves 100% of subject/evidence/revision adding) */}
      <ComparisonObjectDialog
        open={pickerOpen}
        onClose={() => setPickerOpen(false)}
        from={evidenceFrom}
        to={evidenceTo}
        basketSnapshotIds={basketSnapshotIds}
        selectionError={state.selectionError}
        onAdd={commands.addFixedItem}
      />
    </div>
  )
}
