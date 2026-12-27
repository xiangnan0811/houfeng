import { type KeyboardEvent, type ReactNode, useCallback, useRef, useState } from 'react'

import { Modal, SegmentedControl } from '../../components/atoms'
import { listMonitoringInstances, listTargets } from '../../lib/api'
import type { IncidentDefaults, ProbeFrequencyDefaults } from '../../lib/types'
import { useCopyToClipboard } from '../../lib/useCopyToClipboard'
import { distinctSorted, TARGET_TYPE_OPTIONS, targetTypeLabel } from '../targets/targetHelpers'
import {
  compileOverrideRules,
  createOverrideRule,
  FREQUENCY_TIER_OPTIONS,
  type FrequencyPreview,
  frequencyTierLabel,
  INCIDENT_NUMBER_FIELDS,
  type IncidentNumberField,
  isFrequencyTier,
  moveOverrideRule,
  NOTIFY_FIELDS,
  type OverrideDraftError,
  overrideGroupApplied,
  overrideRulesJson,
  type PreviewSourceKind,
  previewHostFrequency,
  previewProbeFrequency,
  PROBE_KIND_OPTIONS,
  type ProbeKind,
  removeOverrideRule,
  ruleHeading,
  scopeHeading,
  setHostMode,
  setHostValue,
  setIncidentNumberMode,
  setIncidentNumberText,
  setNotifyMode,
  setProbeMode,
  setProbeValue,
  setRuleSelector,
  splitLabelTokens,
} from './overrideRulesModel'
import { Icon, Panel } from '../../ui'
import { Message, TierPicker } from './parts'
import type { OverrideRuleDraft, OverrideScope, SettingsFormState, TriBoolean } from './types'

type RulesPatch = Partial<Pick<SettingsFormState, 'monitoringInstanceLabelOverrides' | 'targetTypeOverrides' | 'targetLabelOverrides'>>
type Lists = Record<OverrideScope, OverrideRuleDraft[]>

const SCOPES: { scope: OverrideScope; field: keyof RulesPatch; source: PreviewSourceKind; decides: string }[] = [
  { scope: 'monitoring_instance_labels', field: 'monitoringInstanceLabelOverrides', source: 'monitoring_instance_label', decides: '决定主机采样' },
  { scope: 'target_types', field: 'targetTypeOverrides', source: 'target_type', decides: '决定探测频率' },
  { scope: 'target_labels', field: 'targetLabelOverrides', source: 'target_label', decides: '决定探测频率，优先于目标类型' },
]
const NOTIFY_CHOICES: { value: TriBoolean; label: string }[] = [
  { value: 'inherit', label: '继承' }, { value: 'on', label: '开启' }, { value: 'off', label: '关闭' },
]
const METRIC_ROWS = [['cpu', 'CPU'], ['mem', '内存'], ['disk', '磁盘'], ['inode', 'Inode'], ['iowait', 'IOWait'], ['load', 'Load5']] as const

function blockEnter(event: KeyboardEvent<HTMLInputElement>) {
  if (event.key === 'Enter') event.preventDefault()
}

function sourceText({ source, ruleNumber }: { source: PreviewSourceKind; ruleNumber: number | null }): string {
  switch (source) {
    case 'global': return '全局设置'
    case 'persisted_probe': return '探测项已存频率'
    case 'monitoring_instance_label': return `监控实例标签规则 ${ruleNumber ?? ''}`
    case 'target_type': return `目标类型规则 ${ruleNumber ?? ''}`
    case 'target_label': return `目标标签规则 ${ruleNumber ?? ''}`
  }
}

function ruleSummary(rule: OverrideRuleDraft): { text: string; applied: boolean }[] {
  const items: { text: string; applied: boolean }[] = []
  const host = rule.leaves.hostSampleFrequencyTier
  if (host.mode === 'override') items.push({ text: `主机 ${frequencyTierLabel(host.value, 'host')}`, applied: overrideGroupApplied(rule.scope, 'host') })
  for (const { value, label } of PROBE_KIND_OPTIONS) {
    const probe = rule.leaves.probe[value]
    if (probe.mode === 'override') items.push({ text: `${label} ${frequencyTierLabel(probe.value, 'probe')}`, applied: overrideGroupApplied(rule.scope, 'probe') })
  }
  const incident = Object.values(rule.leaves.incidentNumbers).filter((leaf) => leaf.mode === 'override').length
    + NOTIFY_FIELDS.filter((field) => rule.leaves[field.leaf] !== 'inherit').length
  if (incident > 0) items.push({ text: `异常判定 ${incident} 项`, applied: false })
  return items
}

export function OverrideRulesSection({ monitoringInstanceLabelOverrides, targetTypeOverrides, targetLabelOverrides, globalHostFrequency, globalProbeDefaults, globalIncident, onChange }: {
  monitoringInstanceLabelOverrides: OverrideRuleDraft[]
  targetTypeOverrides: OverrideRuleDraft[]
  targetLabelOverrides: OverrideRuleDraft[]
  globalHostFrequency: string
  globalProbeDefaults: ProbeFrequencyDefaults
  globalIncident: IncidentDefaults | null
  onChange: (patch: RulesPatch) => void
}) {
  const lists: Lists = { monitoring_instance_labels: monitoringInstanceLabelOverrides, target_types: targetTypeOverrides, target_labels: targetLabelOverrides }
  const { rules: compiled, errors } = compileOverrideRules({
    monitoring: monitoringInstanceLabelOverrides, targetTypes: targetTypeOverrides, targetLabels: targetLabelOverrides, globalIncident,
  })
  const [editing, setEditing] = useState<string | null>(null)
  const [jsonOpen, setJsonOpen] = useState(false)
  const [probeKind, setProbeKind] = useState<ProbeKind>('http')
  const [storedOverride, setStoredOverride] = useState<string | null>(null)
  const [monitoringLabels, setMonitoringLabels] = useState('')
  const [previewType, setPreviewType] = useState('service')
  const [targetLabels, setTargetLabels] = useState('')
  const monitoringSuggestions = useLazyLabels(useCallback(() => listMonitoringInstances('active').then((rows) => distinctSorted(rows.flatMap((row) => row.labels))), []))
  const targetSuggestions = useLazyLabels(useCallback(() => listTargets().then((rows) => distinctSorted(rows.flatMap((row) => row.labels))), []))
  const { copy, copied } = useCopyToClipboard()
  const storedFrequency = storedOverride ?? globalProbeDefaults[probeKind]

  const host = previewHostFrequency({ rules: monitoringInstanceLabelOverrides, monitoringLabels: splitLabelTokens(monitoringLabels), globalHostFrequency })
  const probe = previewProbeFrequency({
    targetTypeRules: targetTypeOverrides, targetLabelRules: targetLabelOverrides, targetType: previewType, targetLabels: splitLabelTokens(targetLabels), probeKind, storedProbeFrequency: storedFrequency,
  })

  const all = SCOPES.flatMap(({ scope }) => lists[scope])
  const current = all.find((rule) => rule.key === editing) ?? null
  const currentIndex = current ? lists[current.scope].indexOf(current) : -1
  const json = overrideRulesJson(compiled)

  function setList(scope: OverrideScope, rules: OverrideRuleDraft[]) {
    onChange({ [SCOPES.find((item) => item.scope === scope)!.field]: rules })
  }
  function add(scope: OverrideScope) {
    const rule = createOverrideRule(scope)
    setList(scope, [...lists[scope], rule])
    setEditing(rule.key)
  }

  return (
    <div className="st-overrides">
      <div className="st-overrides__rules">
        {SCOPES.map(({ scope, source, decides }) => {
          const heading = scopeHeading(scope)
          const rules = lists[scope]
          return (
            <Panel
              key={scope}
              title={heading}
              meta={decides}
              action={<button type="button" className="btn sm secondary" aria-label={`新增${heading}规则`} onClick={() => add(scope)}><Icon name="plus" size={13} />新增</button>}
            >
              {rules.length === 0 ? <p className="st-foot">没有规则，全部使用全局设置。</p> : (
                <ol className="st-rules">
                  {rules.map((rule, index) => {
                    const name = ruleHeading(scope, index)
                    const problem = errors.find((error) => error.ruleKey === rule.key)
                    const hit = [host, probe].some((preview) => preview.source === source && preview.ruleNumber === index + 1)
                    const summary = ruleSummary(rule)
                    return (
                      <li key={rule.key} className={['st-rule', hit && 'is-hit', problem && 'is-invalid'].filter(Boolean).join(' ')}>
                        <button type="button" className="st-rule__open" aria-label={`编辑${name}`} onClick={() => setEditing(rule.key)}>
                          <span className="st-rule__order">{index + 1}</span>
                          <span className="st-rule__match">{(scope === 'target_types' ? targetTypeLabel(rule.selector) : rule.selector.trim()) || '未填写'}</span>
                          <span className="st-rule__sets">
                            {problem ? <span className="st-rule__problem">{problem.message}</span> : summary.map((item) => (
                              <span key={item.text} className={item.applied ? 'st-tag' : 'st-tag is-unapplied'} title={item.applied ? undefined : '已保存，当前运行链路未应用'}>{item.text}</span>
                            ))}
                          </span>
                        </button>
                        <span className="st-rule__actions">
                          {rules.length > 1 ? (
                            <>
                              <button type="button" className="st-iconbtn" aria-label={`上移${name}`} title="上移" disabled={index === 0} onClick={() => setList(scope, moveOverrideRule(rules, index, -1))}><Icon name="arrowUp" size={14} /></button>
                              <button type="button" className="st-iconbtn" aria-label={`下移${name}`} title="下移" disabled={index === rules.length - 1} onClick={() => setList(scope, moveOverrideRule(rules, index, 1))}><Icon name="arrowDown" size={14} /></button>
                            </>
                          ) : null}
                          <button type="button" className="st-iconbtn" aria-label={`删除${name}`} title="删除" onClick={() => setList(scope, removeOverrideRule(rules, index))}><Icon name="x" size={14} /></button>
                        </span>
                      </li>
                    )
                  })}
                </ol>
              )}
            </Panel>
          )
        })}
        <p className="st-overrides__note">同一组内从上往下匹配，先命中的规则生效。虚线标签表示已保存、但当前运行链路未应用。<button type="button" className="btn-text" onClick={() => setJsonOpen(true)}>查看规则 JSON</button></p>
      </div>

      <aside className="st-trial" aria-label="覆盖预览">
        <Panel title="试算" meta="不会保存">
          <Trial title="主机采样预览" caption="主机采样" kind="host" preview={host}>
            <label><span>实例标签</span><input className="input" aria-label="预览监控实例标签" placeholder="多个用逗号分隔" value={monitoringLabels} onKeyDown={blockEnter} onChange={(event) => setMonitoringLabels(event.target.value)} /></label>
          </Trial>
          <Trial title="探测频率预览" caption={`${probeKind.toUpperCase()} 探测`} kind="probe" preview={probe}>
            <SegmentedControl label="预览探测类型" value={probeKind} onChange={setProbeKind} items={PROBE_KIND_OPTIONS} />
            <label><span>目标类型</span>
              <select className="input" aria-label="预览目标类型" value={previewType} onChange={(event) => setPreviewType(event.target.value)}>
                {TARGET_TYPE_OPTIONS.map((option) => <option key={option.value} value={option.value}>{option.label}</option>)}
              </select>
            </label>
            <label><span>目标标签</span><input className="input" aria-label="预览目标标签" placeholder="多个用逗号分隔" value={targetLabels} onKeyDown={blockEnter} onChange={(event) => setTargetLabels(event.target.value)} /></label>
            <label title="默认填入全局频率，代表新建的探测项。已有探测项请改成它保存的频率，不会自动改用全局默认。"><span>已存频率</span>
              <select className="input" aria-label="预览探测项已存频率" value={storedFrequency} onChange={(event) => setStoredOverride(event.target.value)}>
                {FREQUENCY_TIER_OPTIONS.map((option) => <option key={option.value} value={option.value}>{option.label}</option>)}
                {isFrequencyTier(storedFrequency) ? null : <option value={storedFrequency}>{storedFrequency}</option>}
              </select>
            </label>
          </Trial>
        </Panel>
      </aside>

      {current ? (
        <RuleSheet
          rule={current}
          index={currentIndex}
          errors={errors.filter((error) => error.ruleKey === current.key)}
          globalHostFrequency={globalHostFrequency}
          globalProbeDefaults={globalProbeDefaults}
          globalIncident={globalIncident}
          suggestions={current.scope === 'target_labels' ? targetSuggestions : monitoringSuggestions}
          onChange={(next) => setList(current.scope, lists[current.scope].map((item) => (item.key === current.key ? next : item)))}
          onDelete={() => { setEditing(null); setList(current.scope, removeOverrideRule(lists[current.scope], currentIndex)) }}
          onClose={() => setEditing(null)}
        />
      ) : null}
      <Modal
        open={jsonOpen}
        onClose={() => setJsonOpen(false)}
        title="规则 JSON"
        contentClassName="hf-sheet"
        footer={<button type="button" className="btn secondary" onClick={() => void copy(json)}>{copied ? '已复制' : '复制'}</button>}
      >
        <pre className="st-code" tabIndex={0} aria-label="覆盖规则 JSON">{json}</pre>
      </Modal>
    </div>
  )
}

function Trial({ title, caption, kind, preview, children }: { title: string; caption: string; kind: 'host' | 'probe'; preview: FrequencyPreview; children: ReactNode }) {
  const overridden = preview.ruleNumber !== null
  return (
    <section className={overridden ? 'st-trial__case is-hit' : 'st-trial__case'} aria-label={title}>
      <div className="st-trial__result" aria-live="polite">
        <span>{caption}</span>
        <b>{frequencyTierLabel(preview.value, kind)}</b>
        <small>{sourceText(preview)}{overridden ? `，否则 ${frequencyTierLabel(preview.fallbackValue, kind)}（${sourceText({ source: preview.fallbackSource, ruleNumber: preview.fallbackRuleNumber })}）` : ''}</small>
      </div>
      {children}
    </section>
  )
}

function RuleSheet({ rule, index, errors, globalHostFrequency, globalProbeDefaults, globalIncident, suggestions, onChange, onDelete, onClose }: {
  rule: OverrideRuleDraft
  index: number
  errors: OverrideDraftError[]
  globalHostFrequency: string
  globalProbeDefaults: ProbeFrequencyDefaults
  globalIncident: IncidentDefaults | null
  suggestions: { labels: string[]; load: () => void }
  onChange: (rule: OverrideRuleDraft) => void
  onDelete: () => void
  onClose: () => void
}) {
  const heading = ruleHeading(rule.scope, index)
  const selectorError = errors.find((error) => error.path === 'selector')
  const others = errors.filter((error) => error !== selectorError)
  const hostLeaf = rule.leaves.hostSampleFrequencyTier

  const hostGroup = (
    <Group key="host" title="主机采样" applied={overrideGroupApplied(rule.scope, 'host')}>
      <TierPicker
        label={`${heading} 主机采样`}
        kind="host"
        inherit="继承"
        value={hostLeaf.mode === 'override' ? hostLeaf.value : null}
        onChange={(value) => onChange(value === null ? setHostMode(rule, 'inherit', globalHostFrequency) : setHostValue(rule, value))}
      />
    </Group>
  )
  const probeGroup = (
    <Group key="probe" title="探测频率" applied={overrideGroupApplied(rule.scope, 'probe')}>
      {PROBE_KIND_OPTIONS.map(({ value: kind, label }) => {
        const leaf = rule.leaves.probe[kind]
        return (
          <div className="st-sheet__line" key={kind}>
            <span>{label}</span>
            <TierPicker
              label={`${heading} ${label}`}
              kind="probe"
              inherit="继承"
              value={leaf.mode === 'override' ? leaf.value : null}
              onChange={(value) => onChange(value === null ? setProbeMode(rule, kind, 'inherit', globalProbeDefaults[kind]) : setProbeValue(rule, kind, value))}
            />
          </div>
        )
      })}
    </Group>
  )

  // 留空就是继承，占位符显示将继承的全局值；填写即覆盖。
  function numberInput(field: IncidentNumberField) {
    const leaf = rule.leaves.incidentNumbers[field.key]
    const problem = errors.find((error) => error.path === `incident_defaults.${field.key}`)
    return (
      <span key={field.key} className={['st-unit', leaf.mode === 'override' && 'is-set', problem && 'is-invalid'].filter(Boolean).join(' ')}>
        <input
          aria-label={`${heading} ${field.label}`}
          aria-invalid={problem ? true : undefined}
          autoComplete="off"
          inputMode={field.kind === 'load' ? 'decimal' : 'numeric'}
          placeholder={globalIncident ? String(globalIncident[field.key]) : '继承'}
          value={leaf.mode === 'override' ? leaf.text : ''}
          onKeyDown={blockEnter}
          onChange={(event) => {
            const text = event.target.value
            const next = setIncidentNumberText(rule, field.key, text)
            onChange(text === '' ? setIncidentNumberMode(next, field.key, 'inherit') : next)
          }}
        />
        <span aria-hidden="true">{field.unit}</span>
      </span>
    )
  }

  return (
    <Modal
      open
      onClose={onClose}
      title={heading}
      size="lg"
      contentClassName="hf-sheet"
      footer={(
        <>
          <button type="button" className="btn danger st-push" onClick={onDelete}>删除规则</button>
          <button type="button" className="btn primary" onClick={onClose}>完成</button>
        </>
      )}
    >
      <div className="st-sheet">
        <section className="st-sheet__match">
          <h3>匹配</h3>
          {rule.scope === 'target_types' ? (
            <SegmentedControl
              label={`${heading} 类型`}
              value={rule.selector}
              onChange={(value) => onChange(setRuleSelector(rule, value))}
              items={[
                ...TARGET_TYPE_OPTIONS.map((option) => ({ value: option.value as string, label: option.label })),
                ...(TARGET_TYPE_OPTIONS.some((option) => option.value === rule.selector) || rule.selector === '' ? [] : [{ value: rule.selector, label: targetTypeLabel(rule.selector) }]),
              ]}
            />
          ) : (
            <>
              <input
                className={selectorError ? 'input input--error' : 'input'}
                aria-label={`${heading} 标签`}
                aria-invalid={selectorError ? true : undefined}
                autoComplete="off"
                placeholder="填写一个标签，须完全一致"
                value={rule.selector}
                onFocus={suggestions.load}
                onKeyDown={blockEnter}
                onChange={(event) => onChange(setRuleSelector(rule, event.target.value))}
              />
              {suggestions.labels.length > 0 ? (
                <div className="st-chips" role="group" aria-label={rule.scope === 'target_labels' ? '已有目标标签' : '已有监控实例标签'}>
                  {suggestions.labels.map((item) => <button key={item} type="button" className="st-chip" aria-pressed={item === rule.selector.trim()} onClick={() => onChange(setRuleSelector(rule, item))}>{item}</button>)}
                </div>
              ) : null}
            </>
          )}
          {selectorError ? <Message tone="error">{selectorError.message}</Message> : null}
        </section>
        {rule.scope === 'monitoring_instance_labels' ? [hostGroup, probeGroup] : [probeGroup, hostGroup]}
        <Group title="异常判定" applied={false}>
          <div className="st-sheet__grid">
            <div className="st-sheet__cells st-sheet__cells--timing">
              {INCIDENT_NUMBER_FIELDS.filter((field) => field.group === 'timing').map((field) => <label key={field.key}><span>{field.label}</span>{numberInput(field)}</label>)}
            </div>
            <div className="st-sheet__cells st-sheet__cells--head"><span /><span className="tone-notice">关注</span><span className="tone-alert">告警</span><span className="tone-critical">严重</span></div>
            {METRIC_ROWS.map(([group, label]) => (
              <div className="st-sheet__cells" key={group}>
                <span>{label}</span>
                {(['warning', 'alert', 'critical'] as const).map((level) => {
                  const field = INCIDENT_NUMBER_FIELDS.find((item) => item.group === group && item.level === level)
                  return field ? numberInput(field) : <span key={level} />
                })}
              </div>
            ))}
            {NOTIFY_FIELDS.map((field) => (
              <div className="st-sheet__line" key={field.key}>
                <span>{field.label}通知</span>
                <SegmentedControl label={`${heading} ${field.label}通知`} value={rule.leaves[field.leaf]} items={NOTIFY_CHOICES} onChange={(mode) => onChange(setNotifyMode(rule, field.key, mode))} />
              </div>
            ))}
          </div>
        </Group>
        {others.length > 0 ? <div className="st-sheet__errors" role="alert">{others.map((error) => <p key={`${error.path}:${error.message}`}>{error.message}</p>)}</div> : null}
      </div>
    </Modal>
  )
}

function Group({ title, applied, children }: { title: string; applied: boolean; children: ReactNode }) {
  return (
    <section className={applied ? 'st-sheet__group' : 'st-sheet__group is-unapplied'} aria-label={title}>
      <h3>{title}{applied ? null : <small>会保存，当前运行链路未应用</small>}</h3>
      {children}
    </section>
  )
}

function useLazyLabels(loader: () => Promise<string[]>) {
  const [labels, setLabels] = useState<string[]>([])
  const started = useRef(false)
  const load = useCallback(() => {
    if (started.current) return
    started.current = true
    void loader().then(setLabels).catch(() => setLabels([]))
  }, [loader])
  return { labels, load }
}
