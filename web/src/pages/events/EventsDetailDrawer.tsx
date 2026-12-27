import { Link } from 'react-router-dom'

import { Button, Modal } from '../../components/atoms'
import { incidentClassLabel } from '../../lib/observabilityLabels'
import { STATE_CHANGE_EVENT_TYPE_LABELS, type StateChangeEventRecord } from '../../lib/types'
import { useCopyToClipboard } from '../../lib/useCopyToClipboard'
import { Facts, Icon, State, toneOf, type Tone } from '../../ui'

const pad2 = (n: number) => String(n).padStart(2, '0')
function formatFullTime(iso: string): string {
  const ms = Date.parse(iso)
  if (!Number.isFinite(ms)) return iso
  const d = new Date(ms)
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}`
}

function eventTone(evt: StateChangeEventRecord): Tone {
  if (evt.event_type === 'incident_recovered') return 'ok'
  if (evt.event_type.includes('maintenance')) return 'maintenance'
  if (evt.severity === '严重') return 'critical'
  if (evt.severity === '告警') return 'alert'
  if (evt.severity === '关注') return 'notice'
  return toneOf(evt.severity)
}

export function EventsDetailDrawer({
  event,
  nameMap,
  durationText,
  onClose,
  onFilterByObject,
}: {
  event: StateChangeEventRecord | null
  nameMap: Map<string, string>
  durationText: string | null
  onClose: () => void
  onFilterByObject: (objectType: 'monitoring_instance' | 'target', objectId: string) => void
}) {
  const { copy, copied } = useCopyToClipboard()

  if (!event) return null

  const typeLabel = STATE_CHANGE_EVENT_TYPE_LABELS[event.event_type] ?? event.event_type
  const objName = nameMap.get(event.object_id) || event.object_id
  const objTypeLabel = event.object_type === 'monitoring_instance' ? '监控实例' : '入口目标'
  const objHref = event.object_type === 'monitoring_instance'
    ? `/monitoring/${encodeURIComponent(event.object_id)}`
    : `/targets/${encodeURIComponent(event.object_id)}`
  const tone = eventTone(event)
  const classLabel = incidentClassLabel(event.incident_class)
  const isBackfilledSummary = event.summary.includes('补传')

  return (
    <Modal
      open
      onClose={onClose}
      title={typeLabel}
      contentClassName="hf-sheet"
      size="md"
      footer={
        <>
          <Button
            variant="ghost"
            size="md"
            onClick={() => {
              onFilterByObject(event.object_type, event.object_id)
              onClose()
            }}
          >
            仅看此对象
          </Button>
          <Link className="btn md primary" to={objHref} onClick={onClose}>
            {event.object_type === 'monitoring_instance' ? '打开主机' : '打开入口'}
          </Link>
        </>
      }
    >
      <div className="ev-detail">
        <div className="ev-detail__head">
          <State tone={tone} mark={tone === 'maintenance' ? 'icon' : 'dot'}>
            {event.event_type === 'incident_recovered'
              ? '已恢复'
              : event.severity || (event.event_type.includes('maintenance') ? '维护' : '变更')}
          </State>
          <time className="mono hf-dim">{formatFullTime(event.created_at)}</time>
        </div>

        <p className="ev-detail__summary">{event.summary || '暂无摘要'}</p>

        <Facts
          columns={2}
          items={[
            { label: '对象名称', value: objName },
            { label: '对象类型', value: objTypeLabel },
            { label: '事件类型', value: typeLabel },
            { label: '异常类别', value: classLabel || '—' },
            durationText && { label: '异常持续', value: durationText },
            isBackfilledSummary && { label: '采集来源', value: '补传样本' },
            {
              label: '对象 ID',
              value: (
                <span className="ev-copy-val mono">
                  {event.object_id}
                  <Button variant="ghost" size="sm" aria-label="复制对象 ID" onClick={() => void copy(event.object_id)}>
                    <Icon name={copied ? 'check' : 'copy'} size={12} />
                  </Button>
                </span>
              ),
            },
            event.incident_id && {
              label: '异常 ID',
              value: (
                <span className="ev-copy-val mono">
                  {event.incident_id}
                  <Button variant="ghost" size="sm" aria-label="复制异常 ID" onClick={() => void copy(event.incident_id)}>
                    <Icon name="copy" size={12} />
                  </Button>
                </span>
              ),
            },
            event.event_id && {
              label: '事件 ID',
              wide: true,
              value: (
                <span className="ev-copy-val mono">
                  {event.event_id}
                  <Button variant="ghost" size="sm" aria-label="复制事件 ID" onClick={() => void copy(event.event_id!)}>
                    <Icon name="copy" size={12} />
                  </Button>
                </span>
              ),
            },
          ]}
        />
      </div>
    </Modal>
  )
}
