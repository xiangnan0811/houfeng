import { useState } from 'react'
import { Link } from 'react-router-dom'

import { Button, MonoDigits } from '../../components/atoms'
import { COMMAND_LABELS } from '../../config/commands'
import type { CommandAuditAction, CommandAuditEvent, CommandAuditOutcome } from '../../lib/types'
import { useCopyToClipboard } from '../../lib/useCopyToClipboard'
import { cx, Facts, Icon, State, type Tone } from '../../ui'
import {
  actorDisplayName,
  compareAuditEvents,
  formatClockSec,
  formatCompactDateTime,
  formatElapsed,
  formatFullDateTime,
  rowDurationMs,
  rowExitCode,
} from './commandAuditPresentation'

const EVENT_LABELS: Record<CommandAuditEvent['event_type'], string> = {
  queued: '已排队',
  dispatched: '已派发',
  completed: '已完成',
  rejected: '已拒绝',
  cancelled: '已取消',
}

const OUTCOME_META: Record<CommandAuditOutcome, { label: string; tone: Tone }> = {
  succeeded: { label: '已完成', tone: 'ok' },
  failed: { label: '失败', tone: 'critical' },
  rejected: { label: '已拒绝', tone: 'alert' },
  dispatched: { label: '已派发', tone: 'notice' },
  queued: { label: '已排队', tone: 'idle' },
  cancelled: { label: '已取消', tone: 'idle' },
}

export function CommandAuditDetail({ row }: { row: CommandAuditAction | null }) {
  const { copy, copied } = useCopyToClipboard()
  const { copy: copyId } = useCopyToClipboard()
  const [nowMs] = useState(() => Date.now())

  if (!row) {
    return (
      <aside className="ca-detail ca-detail--empty" aria-label="命令审计详情">
        <span className="hf-dim">选择左侧一条命令查看阶段脊线与元数据。</span>
      </aside>
    )
  }

  const commandText = COMMAND_LABELS[row.command_id] ?? row.command_id
  const sortedEvents = [...row.events].sort(compareAuditEvents)
  const exitCode = rowExitCode(row)
  const duration = rowDurationMs(row)
  const meta = OUTCOME_META[row.outcome]
  const rejectedSensitive = sortedEvents.some(
    (e) => e.event_type === 'rejected' && e.rejection_reason === 'sensitive_confirmation_required',
  )
  const hostName = row.monitoring_instance.name || row.monitoring_instance.id

  return (
    <aside className="ca-detail" aria-label="选中命令详情">
      {/* Terminal command card */}
      <div className="ca-cmd-card">
        <div className="ca-cmd-card__top">
          <State tone={meta.tone} mark="dot">
            {row.outcome === 'failed' && exitCode != null
              ? `退出码 ${exitCode}`
              : row.outcome === 'succeeded' && duration != null
                ? `已完成 · ${formatElapsed(duration)}`
                : meta.label}
          </State>
          <span className="mono hf-dim" title={formatFullDateTime(row.started_at)}>
            {formatCompactDateTime(row.started_at, nowMs)}
          </span>
        </div>
        <div className="ca-cmd-card__line">
          <code className="ca-cmd-card__code mono">
            <span className="ca-dollar">$</span> {commandText}
          </code>
          <Button
            variant="ghost"
            size="sm"
            aria-label="复制命令"
            onClick={() => void copy(commandText)}
          >
            <Icon name={copied ? 'check' : 'copy'} size={13} />
            {copied ? '已复制' : '复制'}
          </Button>
        </div>
      </div>

      {/* Stage spine with inter-step elapsed intervals */}
      <section className="ca-stage-sec" aria-label="执行阶段脊线">
        <h3 className="ca-sec-title">阶段脊线</h3>
        {sortedEvents.length === 0 ? (
          <p className="ca-no-events">没有事件记录</p>
        ) : (
          <ol className="ca-spine">
            {sortedEvents.map((ev, idx) => {
              const prev = idx > 0 ? sortedEvents[idx - 1]! : null
              const deltaMs = prev ? Date.parse(ev.occurred_at) - Date.parse(prev.occurred_at) : null
              const evTone: Tone =
                ev.event_type === 'rejected'
                  ? 'alert'
                  : ev.event_type === 'completed'
                    ? (ev.exit_code === 0 ? 'ok' : 'critical')
                    : ev.event_type === 'dispatched'
                      ? 'notice'
                      : 'idle'
              const isSolid = ev.event_type === 'completed' || ev.event_type === 'rejected' || ev.event_type === 'cancelled'
              return (
                <li key={ev.audit_id} className="ca-spine__item" data-tone={evTone}>
                  {deltaMs != null && Number.isFinite(deltaMs) ? (
                    <div className="ca-spine__gap mono">+{formatElapsed(deltaMs)}</div>
                  ) : null}
                  <div className="ca-spine__row">
                    <time className="ca-spine__time mono" title={formatFullDateTime(ev.occurred_at)}>
                      {formatClockSec(ev.occurred_at)}
                    </time>
                    <i className={cx('ca-spine__dot', isSolid && 'is-solid')} aria-hidden="true" />
                    <div className="ca-spine__body">
                      <div className="ca-spine__head">
                        <strong>{EVENT_LABELS[ev.event_type]}</strong>
                        <span className="hf-dim">{ev.source === 'web' ? 'Web' : 'Agent 同步'}</span>
                      </div>
                      <div className="ca-spine__sub mono" title={ev.audit_id}>
                        {ev.exit_code != null ? <span>退出码 {ev.exit_code} · </span> : null}
                        {ev.event_type === 'rejected' && ev.rejection_reason === 'sensitive_confirmation_required'
                          ? <span className="ca-warn-text">缺少敏感确认 · </span>
                          : null}
                        <span className="hf-dim">{ev.audit_id}</span>
                      </div>
                    </div>
                  </div>
                </li>
              )
            })}
          </ol>
        )}
      </section>

      {/* Structured Facts */}
      <section className="ca-facts-sec" aria-label="审计元数据">
        <h3 className="ca-sec-title">元数据</h3>
        <Facts
          columns={2}
          items={[
            {
              label: '主机',
              value: (
                <span className="ca-fact-stack">
                  {row.monitoring_instance.deleted ? (
                    <span>{hostName} <span className="hf-dim">（已删除）</span></span>
                  ) : (
                    <Link className="text-link" to={`/monitoring/${encodeURIComponent(row.monitoring_instance.id)}`}>
                      {hostName}
                    </Link>
                  )}
                  <span className="ca-copy-id mono">
                    {row.monitoring_instance.id}
                    <button type="button" className="btn sm ghost" aria-label="复制实例 ID" onClick={() => void copyId(row.monitoring_instance.id)}>
                      <Icon name="copy" size={11} />
                    </button>
                  </span>
                </span>
              ),
            },
            {
              label: '操作者',
              value: (
                <span className="ca-fact-stack">
                  <span>{actorDisplayName(row)}</span>
                  {row.actor ? (
                    <span className="ca-copy-id mono">
                      {row.actor.user_id}
                      <button type="button" className="btn sm ghost" aria-label="复制操作者 ID" onClick={() => void copyId(row.actor!.user_id)}>
                        <Icon name="copy" size={11} />
                      </button>
                    </span>
                  ) : null}
                </span>
              ),
            },
            {
              label: '命令 ID',
              value: (
                <span className="ca-copy-id mono">
                  {row.command_id}
                  <button type="button" className="btn sm ghost" aria-label="复制命令 ID" onClick={() => void copyId(row.command_id)}>
                    <Icon name="copy" size={11} />
                  </button>
                </span>
              ),
            },
            {
              label: '敏感级别',
              value: row.sensitivity === 'sensitive' ? (
                <span className="ca-sens-val">
                  <Icon name="shield" size={13} />
                  敏感
                </span>
              ) : '标准',
            },
            {
              label: '动作 ID',
              value: row.action_id ? (
                <span className="ca-copy-id mono">
                  {row.action_id}
                  <button type="button" className="btn sm ghost" aria-label="复制动作 ID" onClick={() => void copyId(row.action_id!)}>
                    <Icon name="copy" size={11} />
                  </button>
                </span>
              ) : '—',
            },
            {
              label: '退出码',
              value: exitCode != null ? (
                <span className={cx('mono', exitCode !== 0 && 'ca-err-text')}>
                  <MonoDigits>{exitCode}</MonoDigits>
                </span>
              ) : '—',
            },
            ...(rejectedSensitive
              ? [{
                  label: '拒绝原因',
                  wide: true,
                  value: <span className="ca-warn-text">缺少敏感命令确认</span>,
                }]
              : []),
          ]}
        />
      </section>
    </aside>
  )
}
