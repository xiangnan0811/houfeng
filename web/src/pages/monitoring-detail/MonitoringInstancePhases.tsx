import { useEffect, useState } from 'react'

import { Button, Hostname, Timestamp } from '../../components/atoms'
import { listMonitoringInstancePhases } from '../../lib/api'
import type { MonitoringInstancePhase } from '../../lib/types'
import { Facts, Icon, State } from '../../ui'

export function MonitoringInstancePhases({
  monitoringInstanceId,
  refreshKey = '',
}: {
  monitoringInstanceId: string
  refreshKey?: string
}) {
  const [open, setOpen] = useState(false)
  const [revision, setRevision] = useState(0)
  const [state, setState] = useState<{
    id: string
    phases: MonitoringInstancePhase[] | null
    error: string | null
  }>({ id: '', phases: null, error: null })

  useEffect(() => {
    if (!open) return
    let current = true
    void listMonitoringInstancePhases(monitoringInstanceId)
      .then(phases => {
        if (current) setState({ id: monitoringInstanceId, phases, error: null })
      })
      .catch(() => {
        if (current) setState({ id: monitoringInstanceId, phases: null, error: '接入阶段历史暂不可用' })
      })
    return () => { current = false }
  }, [monitoringInstanceId, open, revision, refreshKey])

  const phases = state.id === monitoringInstanceId ? state.phases : null
  const error = state.id === monitoringInstanceId ? state.error : null

  return (
    <section className="md-phases" aria-label="接入阶段历史">
      <button
        type="button"
        className="md-phases__trigger"
        aria-expanded={open}
        onClick={() => setOpen(value => !value)}
      >
        <Icon name={open ? 'down' : 'right'} size={13} />
        <span>接入阶段历史</span>
      </button>

      {open ? (
        <div className="md-phases__body">
          {error ? (
            <p className="md-phases__msg" role="alert">
              {error}
              <Button variant="ghost" size="sm" onClick={() => setRevision(v => v + 1)}>重试</Button>
            </p>
          ) : phases === null ? (
            <p className="md-phases__msg" role="status">正在加载接入阶段…</p>
          ) : phases.length === 0 ? (
            <p className="md-phases__msg">尚无接入会话</p>
          ) : (
            <ul className="md-phases__list">
              {phases.map(phase => (
                <li key={phase.session_id} className="md-phases__item">
                  <div className="md-phases__head">
                    <Hostname>{phase.session_id}</Hostname>
                    <State tone={phase.ended_at ? 'idle' : 'ok'}>
                      {phase.ended_at ? '已结束' : '进行中'}
                    </State>
                  </div>
                  <Facts
                    columns={2}
                    items={[
                      {
                        label: '权限',
                        value:
                          phase.capability === 'evidence_only'
                            ? '仅在线证据'
                            : phase.capability === 'full'
                              ? '采集与命令'
                              : phase.capability,
                      },
                      { label: '曾接入', value: phase.ever_connected ? '是' : '否' },
                      { label: '指纹摘要', wide: true, value: <Hostname>{phase.fingerprint_hash || '尚未确认'}</Hostname> },
                      { label: '开始', value: <Timestamp value={phase.started_at} /> },
                      { label: '结束', value: phase.ended_at ? <Timestamp value={phase.ended_at} /> : '进行中' },
                      {
                        label: '最后可信在线',
                        wide: true,
                        value: phase.last_trusted_online_at ? <Timestamp value={phase.last_trusted_online_at} /> : '尚无',
                      },
                    ]}
                  />
                </li>
              ))}
            </ul>
          )}
        </div>
      ) : null}
    </section>
  )
}
