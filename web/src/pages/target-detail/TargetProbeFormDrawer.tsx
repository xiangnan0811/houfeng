import { useId, type FormEvent, type ReactNode } from 'react'

import { Button, Input, Modal, SegmentedControl, Toggle } from '../../components/atoms'
import type { ProbeCreateFormState, ProbeFormMode } from '../../components/target-detail'
import type { FrequencyTier, ProbeKind, TargetRecord } from '../../lib/types'

type TargetProbeFormDrawerProps = {
  target: TargetRecord
  open: boolean
  mode: ProbeFormMode
  form: ProbeCreateFormState
  submitting: boolean
  error: string | null
  onClose: () => void
  onSubmit: (event: FormEvent<HTMLFormElement>) => void
  onProbeKindChange: (probeKind: ProbeKind) => void
  onFieldChange: <K extends keyof ProbeCreateFormState>(field: K, value: ProbeCreateFormState[K]) => void
}

const KINDS: ReadonlyArray<{ value: ProbeKind; label: string; asks: string }> = [
  { value: 'tcp', label: 'TCP', asks: '端口能否连上' },
  { value: 'http', label: 'HTTP', asks: '返回的状态码' },
  { value: 'tls', label: 'TLS', asks: '证书剩余天数' },
]
const TIERS: ReadonlyArray<{ value: FrequencyTier; label: string }> = [
  { value: '5s', label: '5 秒' }, { value: '1m', label: '1 分钟' }, { value: '5m', label: '5 分钟' }, { value: '15m', label: '15 分钟' }, { value: '6h', label: '6 小时' },
]
const SCHEMES = [{ value: 'https', label: 'https' }, { value: 'http', label: 'http' }] as const
const METHODS = [{ value: 'GET', label: 'GET' }, { value: 'HEAD', label: 'HEAD' }] as const

/** Same resolution as the agent: an explicit base port wins, otherwise the scheme decides. */
function subject(form: ProbeCreateFormState, target: TargetRecord): string {
  if (form.probeKind !== 'http') return `${target.host}:${form.port.trim() || '端口'}`
  const path = form.httpPath.trim() || '/'
  return `${form.httpScheme}://${target.host}${target.base_port ? `:${target.base_port}` : ''}${path.startsWith('/') ? '' : '/'}${path}`
}

function Choice({ label, children }: { label: string; children: ReactNode }) {
  return <div className="input-field"><span className="input-field__label">{label}</span>{children}</div>
}

export function TargetProbeFormDrawer({ target, open, mode, form, submitting, error, onClose, onSubmit, onProbeKindChange, onFieldChange }: TargetProbeFormDrawerProps) {
  const formId = useId()
  const editing = mode.kind === 'edit'
  const text = (field: 'timeoutSeconds' | 'port' | 'httpPath' | 'expectedStatusStart' | 'expectedStatusEnd' | 'tlsExpiryWarningDays') => ({
    name: field,
    className: 'mono',
    value: form[field],
    onChange: (event: { target: { value: string } }) => onFieldChange(field, event.target.value),
    ...(field === 'httpPath' ? {} : { inputMode: 'numeric' as const }),
  })
  return (
    <Modal
      open={open}
      onClose={onClose}
      closeDisabled={submitting}
      title={editing ? '编辑探测项' : '添加探测项'}
      ariaLabel="探测项表单"
      contentClassName="hf-sheet td-sheet"
      footer={(
        <>
          <label className="td-enable"><Toggle checked={form.enabled} label="启用探测项" onChange={(next) => onFieldChange('enabled', next)} />{form.enabled ? '保存后启用' : '保存后停用'}</label>
          <Button variant="ghost" disabled={submitting} onClick={onClose}>取消</Button>
          <Button type="submit" form={formId} disabled={submitting}>
            {editing ? (submitting ? '正在保存…' : '保存探测项') : submitting ? '正在创建…' : '创建探测项'}
          </Button>
        </>
      )}
    >
      <form id={formId} className="td-form" onSubmit={onSubmit}>
        <div className="td-kinds" role="group" aria-label="探测项类型">
          {KINDS.map((kind) => (
            <button key={kind.value} type="button" aria-label={kind.label} aria-pressed={form.probeKind === kind.value} onClick={() => onProbeKindChange(kind.value)}>
              <b>{kind.label}</b><span>{kind.asks}</span>
            </button>
          ))}
        </div>
        <output className="td-subject" aria-label="探测对象">{form.probeKind === 'http' ? <b>{form.httpMethod}</b> : null}{subject(form, target)}</output>
        {form.probeKind === 'http' ? (
          <>
            <div className="td-pair">
              <Choice label="HTTP 协议"><SegmentedControl label="HTTP 协议" items={SCHEMES} value={form.httpScheme as 'http' | 'https'} onChange={(value) => onFieldChange('httpScheme', value)} /></Choice>
              <Choice label="HTTP 方法"><SegmentedControl label="HTTP 方法" items={METHODS} value={form.httpMethod} onChange={(value) => onFieldChange('httpMethod', value)} /></Choice>
            </div>
            <Input label="HTTP 路径" {...text('httpPath')} />
            <Choice label="期望状态码">
              <div className="td-range-input">
                <Input aria-label="期望状态码起点" {...text('expectedStatusStart')} /><span>至</span><Input aria-label="期望状态码终点" {...text('expectedStatusEnd')} />
              </div>
            </Choice>
          </>
        ) : (
          <div className="td-pair">
            <Input label="端口" {...text('port')} />
            {form.probeKind === 'tls' ? <Input label="证书预警天数" trailingIcon="天" {...text('tlsExpiryWarningDays')} /> : null}
          </div>
        )}
        <hr />
        <Choice label="频率档位"><SegmentedControl label="频率档位" items={TIERS} value={form.frequencyTier} onChange={(value) => onFieldChange('frequencyTier', value)} /></Choice>
        <div className="td-pair"><Input label="超时秒数" trailingIcon="秒" {...text('timeoutSeconds')} /></div>
        {error ? <p className="td-form__error" role="alert">{error}</p> : null}
      </form>
    </Modal>
  )
}
