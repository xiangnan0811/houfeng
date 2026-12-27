import { type FormEvent, type KeyboardEvent, useEffect, useId, useRef, useState } from 'react'
import { Link } from 'react-router-dom'

import { Icon } from '../../ui'
import { Button, Input, Modal, SegmentedControl } from '../../components/atoms'
import { listMonitoringInstances } from '../../lib/api'
import type { MonitoringInstanceRecord } from '../../lib/types'
import { ExecutorLabelAssign } from './ExecutorLabelAssign'
import { TARGET_RUN_STATUS_OPTIONS, TARGET_TYPE_OPTIONS, parseLabels } from './targetHelpers'
import type { CreateTargetFormState } from './types'

type CreateTargetPanelProps = {
  open: boolean
  form: CreateTargetFormState
  submitting: boolean
  error: string | null
  onCancel: () => void
  onSubmit: (event: FormEvent<HTMLFormElement>) => void
  onFieldChange: <K extends keyof CreateTargetFormState>(field: K, value: CreateTargetFormState[K]) => void
}

export function CreateTargetPanel(props: CreateTargetPanelProps) {
  const formId = useId()
  return (
    <Modal
      open={props.open}
      onClose={props.onCancel}
      title="新建入口"
      ariaLabel="创建目标"
      size="lg"
      contentClassName="tg-create"
      persistent
      footer={(
        <>
          {props.error
            ? <p className="tg-form-error" role="alert">{props.error}</p>
            : <span className="modal-footer__hint">创建后进入详情，继续添加探测项</span>}
          <Button variant="ghost" disabled={props.submitting} onClick={props.onCancel}>取消</Button>
          <Button type="submit" form={formId} disabled={props.submitting}>{props.submitting ? '正在创建…' : '创建目标'}</Button>
        </>
      )}
    >
      <CreateTargetForm {...props} formId={formId} />
    </Modal>
  )
}

function CreateTargetForm({ form, formId, onSubmit, onFieldChange }: CreateTargetPanelProps & { formId: string }) {
  const [instances, setInstances] = useState<MonitoringInstanceRecord[] | null>(null)
  const [unavailable, setUnavailable] = useState(false)
  const executionLabelsRef = useRef<HTMLInputElement>(null)
  const executionLabels = parseLabels(form.executionMonitoringInstanceLabels)

  useEffect(() => {
    let live = true
    listMonitoringInstances('active')
      .then((records) => { if (live) setInstances(records) })
      .catch(() => { if (live) setUnavailable(true) })
    return () => { live = false }
  }, [])

  // 标签框里按 Enter 只整理已输入的标签，不提交整张表单。
  function commitLabelsOnEnter(event: KeyboardEvent<HTMLInputElement>, field: 'executionMonitoringInstanceLabels' | 'labels') {
    if (event.key !== 'Enter' || event.nativeEvent.isComposing) return
    event.preventDefault()
    onFieldChange(field, parseLabels(event.currentTarget.value).join(', '))
  }

  function toggleExecutionLabel(label: string) {
    const next = executionLabels.includes(label) ? executionLabels.filter((item) => item !== label) : [...executionLabels, label]
    onFieldChange('executionMonitoringInstanceLabels', next.join(', '))
  }

  return (
    <form id={formId} className="tg-create__form" onSubmit={onSubmit}>
      <div className="tg-create__fields">
        <fieldset>
          <legend>入口</legend>
          <Input label="目标名称" name="name" value={form.name} required onChange={(event) => onFieldChange('name', event.target.value)} />
          <div className="tg-create__address">
            <Input label="主机地址" name="host" className="mono" placeholder="api.example.net" value={form.host} required onChange={(event) => onFieldChange('host', event.target.value)} />
            <Input label="基础端口" name="basePort" className="mono" placeholder="可不填" inputMode="numeric" value={form.basePort} onChange={(event) => onFieldChange('basePort', event.target.value)} />
          </div>
          <div className="tg-create__pair">
            <div className="input-field">
              <span className="input-field__label">目标类型</span>
              <SegmentedControl label="目标类型" items={TARGET_TYPE_OPTIONS} value={form.targetType} onChange={(value) => onFieldChange('targetType', value)} />
            </div>
            <div className="input-field">
              <span className="input-field__label">运行状态</span>
              <SegmentedControl label="运行状态" items={TARGET_RUN_STATUS_OPTIONS} value={form.runStatus} onChange={(value) => onFieldChange('runStatus', value)} />
            </div>
          </div>
        </fieldset>
        <fieldset>
          <legend>归类<i>可稍后补充</i></legend>
          <div className="tg-create__pair">
            <Input label="分组" name="group" value={form.group} onChange={(event) => onFieldChange('group', event.target.value)} />
            <Input label="目标标签" name="labels" placeholder="用逗号分隔" value={form.labels} onKeyDown={(event) => commitLabelsOnEnter(event, 'labels')} onChange={(event) => onFieldChange('labels', event.target.value)} />
          </div>
          <label className="input-field">
            <span className="input-field__label">备注</span>
            <textarea className="input" name="note" rows={2} value={form.note} onChange={(event) => onFieldChange('note', event.target.value)} />
          </label>
        </fieldset>
      </div>
      <section className="tg-create__who" aria-label="由谁探测">
        <Input
          ref={executionLabelsRef}
          label="执行监控实例标签"
          name="executionMonitoringInstanceLabels"
          aria-required="true"
          placeholder="例如 DE, 接口网关"
          value={form.executionMonitoringInstanceLabels}
          hint="带有任一同名标签的监控实例会执行这个目标的探测。"
          onKeyDown={(event) => commitLabelsOnEnter(event, 'executionMonitoringInstanceLabels')}
          onChange={(event) => onFieldChange('executionMonitoringInstanceLabels', event.target.value)}
        />
        {unavailable ? <p className="tg-create__verdict">监控实例列表暂不可用，可以直接填写标签。</p> : null}
        {instances ? (
          <Executors
            receivers={instances.filter(canReceiveProbes)}
            labels={executionLabels}
            runStatus={form.runStatus}
            onToggleLabel={toggleExecutionLabel}
            onAssigned={(updated) => {
              setInstances((current) => current?.map((instance) => (
                instance.monitoring_instance_id === updated.monitoring_instance_id ? updated : instance
              )) ?? current)
              // 加标签后这组按钮会消失，焦点回到执行标签输入框。
              executionLabelsRef.current?.focus()
            }}
            onUnavailable={(instanceId) => setInstances((current) => current?.filter((instance) => (
              instance.monitoring_instance_id !== instanceId
            )) ?? current)}
          />
        ) : null}
      </section>
    </form>
  )
}

// 与 agent plan 同口径：已归档、已退役或暂停监控的实例不接收探测任务。
function canReceiveProbes(instance: MonitoringInstanceRecord): boolean {
  return !instance.archived_at && instance.lifecycle_status !== '已退役' && instance.monitoring_status !== '暂停'
}

// 与 agent plan 的标签交集（任一标签重合）同口径，提前告诉用户谁会执行，避免建出没人探测的目标。
function Executors({ receivers, labels, runStatus, onToggleLabel, onAssigned, onUnavailable }: {
  receivers: MonitoringInstanceRecord[]
  labels: string[]
  runStatus: CreateTargetFormState['runStatus']
  onToggleLabel: (label: string) => void
  onAssigned: (updated: MonitoringInstanceRecord) => void
  onUnavailable: (instanceId: string) => void
}) {
  const paused = runStatus === '暂停'
  const matches = (instance: MonitoringInstanceRecord) => instance.labels.some((label) => labels.includes(label))
  const matched = receivers.filter(matches).length
  const warn = !paused && receivers.length > 0 && labels.length > 0 && matched === 0

  function verdict() {
    // 只有启用与维护中的目标会分配给实例；暂停目标不点名执行者。
    if (paused) return '运行状态为暂停，创建后暂时不会被探测。'
    if (receivers.length === 0) {
      return <>还没有可执行探测的监控实例（暂停、已归档或已退役的不算）。先<Link to="/monitoring">接入 agent</Link>，目标创建后才会被探测。</>
    }
    if (receivers.every((instance) => instance.labels.length === 0)) {
      return <>现有 {receivers.length} 台监控实例都还没有标签。先填一个标签，再给其中一台加上同名标签，或到<Link to="/monitoring">监控实例</Link>上补。</>
    }
    if (labels.length === 0) return '点选下面实例的标签，决定由谁发起探测。'
    if (matched === 0) return '目前没有监控实例带这些标签，创建后暂时不会被探测。'
    return <>将由 <b>{matched}</b> 台实例执行。</>
  }

  return (
    <>
      <p className={`tg-create__verdict${warn ? ' is-warn' : ''}`} role="status">{verdict()}</p>
      <ExecutorLabelAssign
        active={warn}
        contextKey={`${labels.join(',')}|${runStatus}`}
        label={labels[0] ?? ''}
        candidates={receivers}
        onAssigned={onAssigned}
        onUnavailable={onUnavailable}
      />
      <ul className="tg-create__instances" aria-label="已有监控实例标签">
        {receivers.map((instance) => {
          const on = !paused && matches(instance)
          return (
            <li key={instance.monitoring_instance_id} className={on ? 'is-on' : undefined}>
              <span className="tg-create__instance">{on ? <Icon name="check" size={14} /> : null}{instance.display_name || instance.monitoring_instance_id}</span>
              <span className="tg-create__labels">
                {instance.labels.length === 0 ? <i>无标签</i> : instance.labels.map((label) => (
                  <button key={label} type="button" aria-pressed={labels.includes(label)} onClick={() => onToggleLabel(label)}>{label}</button>
                ))}
              </span>
            </li>
          )
        })}
      </ul>
    </>
  )
}
