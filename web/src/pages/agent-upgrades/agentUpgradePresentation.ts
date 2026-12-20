import type { BadgeTone } from '../../components/atoms'
import type {
  AgentUpgradeAction,
  AgentUpgradeActionAuthority,
  AgentUpgradeBatch,
  AgentUpgradeBatchAction,
  AgentUpgradeBatchTarget,
  AgentUpgradeTargetAction,
} from '../../lib/agentUpgradeApi'

type StateCopy = { label: string; tone: BadgeTone }

const BATCH_STATES: Record<string, StateCopy> = {
  running: { label: '进行中', tone: 'notice' },
  paused: { label: '已暂停', tone: 'maintenance' },
  failed: { label: '失败', tone: 'critical' },
  cancelled: { label: '已取消', tone: 'offline' },
  succeeded: { label: '已完成', tone: 'normal' },
  completed_with_exceptions: { label: '已完成（有例外）', tone: 'alert' },
}

const TARGET_STATES: Record<string, StateCopy> = {
  pending: { label: '等待', tone: 'neutral' },
  authorized: { label: '已授权', tone: 'notice' },
  issued: { label: '已下发', tone: 'notice' },
  installed: { label: '已安装待确认', tone: 'notice' },
  uncertain: { label: '待对账', tone: 'alert' },
  succeeded: { label: '成功', tone: 'normal' },
  failed: { label: '失败', tone: 'critical' },
  cancelled: { label: '已取消', tone: 'offline' },
}

export const ACTION_LABELS: Record<AgentUpgradeAction, string> = {
  pause: '暂停',
  resume: '继续',
  cancel: '取消批次',
  release_wave: '放行下一波',
  retry: '重试',
  rollback: '回滚',
}

const AUDIT_LABELS: Record<string, string> = {
  create: '创建批次',
  rollback_created: '创建回滚批次',
  register_host: '登记主机公钥',
  offer: '向主机提供升级',
  permit_issued: '签发许可',
  attempt_cancelled: '取消切换尝试',
  installed: '主机已安装，待确认',
  uncertain: '转入待对账',
  succeeded: '主机确认成功',
  failed: '主机回报失败',
  rollback_installed: '回滚已安装',
  rolled_back: '已回滚',
  source_observed: '主机回报下载来源',
  ...ACTION_LABELS,
}

/** Permits that Center has authorized or the host may still be applying; their outcome is not yet verified. */
const UNRESOLVED_TARGET_STATES: Record<string, true> = { authorized: true, issued: true, installed: true, uncertain: true }
export const BATCH_ACTIONS: readonly AgentUpgradeBatchAction[] = ['release_wave', 'pause', 'resume', 'cancel']
export const TARGET_ACTIONS: readonly AgentUpgradeTargetAction[] = ['retry', 'rollback']

export function agentUpgradeStateCopy(kind: 'batch' | 'target', state: string): StateCopy {
  const table = kind === 'batch' ? BATCH_STATES : TARGET_STATES
  return (Object.hasOwn(table, state) ? table[state] : undefined) ?? { label: `未知状态 ${state}`, tone: 'neutral' }
}

export function auditActionLabel(action: string): string {
  return (Object.hasOwn(AUDIT_LABELS, action) ? AUDIT_LABELS[action] : undefined) ?? `未识别事件（${action}）`
}

const REASON_LABELS: Record<string, string> = {
  instance_not_found: '监控实例不存在',
  instance_ineligible: '实例未接入、已暂停、未绑定或所属 VPS 非管理中',
  host_key_missing: '尚未准备在线升级：在实例详情的管理菜单中选择“准备在线升级…”，在主机上执行一次准备命令',
  host_offline: '主机在线证据或 updater 回报已超过 5 分钟',
  host_report_invalid: '主机 updater 回报与登记公钥不符或缺少版本',
  invalid_host_identity: '主机回报的版本或摘要无法识别',
  release_incompatible: '目标版本的队列格式或同步协议与 Center 不兼容',
  host_busy: '主机 updater 正在处理其他操作',
  unsupported_architecture: '目标版本没有该主机架构的已验证资产',
  updater_incompatible: '主机 updater 版本过低',
  already_installed: '主机已是目标版本',
  upgrade_in_progress: '所属 VPS 已在其他升级批次中',
  permit_expired: '许可已过期，等待主机签名终态回报后对账',
  awaiting_rollback_sample: '已回报回滚，等待原版本采样确认',
  recovery_blocked: '主机 updater 状态无法确定，需人工检查',
  rolled_back: '已回滚到原版本并确认采样',
  not_started: '已确认未切换版本',
  rejected: '主机在切换前拒绝了许可',
  reconciled_installed: '新会话已核实安装并恢复采样',
  batch_not_running: '当前批次未在运行',
  batch_not_paused: '当前批次未暂停',
  batch_terminal: '批次已结束',
  permit_unresolved: '已有切换许可尚未对账',
  target_failed: '有失败主机尚未获准继续',
  canary_failed: '试点主机必须全部确认成功',
  wave_not_settled: '上一波仍有主机等待结果',
  no_pending_wave: '没有后续波次',
  no_exception: '没有可人工确认的例外',
  target_not_retryable: '当前主机或批次状态不允许重试',
  target_authority_changed: '接入会话已变化，请重新预览并创建批次',
  target_not_succeeded: '需先确认该主机升级成功',
  batch_not_finished: '需等待原批次完成或取消',
  host_evidence_unavailable: '缺少有效的主机回报或已验证的回退版本',
  release_source_unsupported: '主机升级助手为旧版，只能直连 GitHub，不能使用当前的 Center 或代理下载来源：在实例管理菜单执行一次“准备在线升级…”，或将该主机下载来源改为直连',
  'source:direct': '实际来源：直连 GitHub',
  'source:center': '实际来源：经 Center 缓存',
  'source:proxy': '实际来源：经代理（回报不含代理地址）',
  'source:local': '实际来源：本地已验证的回滚镜像',
}

/**
 * A shown command is superseded once Center reports a newer release-source revision than the one
 * it was issued under. Revisions only grow, so an older read never invalidates a newer command.
 * Without a command revision (older Center) only a local save proves the policy changed.
 */
export function isCommandSuperseded(commandRevision: number | null, policyRevision: number, cause: 'read' | 'save'): boolean {
  return commandRevision === null ? cause === 'save' : commandRevision < policyRevision
}

/** Center reason codes map to stable operator copy; an unrecognised code stays visible but labelled as such. */
export function agentUpgradeReasonLabel(reason: string): string {
  return (Object.hasOwn(REASON_LABELS, reason) ? REASON_LABELS[reason] : undefined) ?? `未识别原因（${reason}）`
}

export type BatchCounts = {
  total: number
  pending: number
  unresolved: number
  uncertain: number
  succeeded: number
  failed: number
  cancelled: number
}

export function countBatchTargets(targets: readonly AgentUpgradeBatchTarget[]): BatchCounts {
  const counts: BatchCounts = { total: targets.length, pending: 0, unresolved: 0, uncertain: 0, succeeded: 0, failed: 0, cancelled: 0 }
  for (const target of targets) {
    if (Object.hasOwn(UNRESOLVED_TARGET_STATES, target.state)) {
      counts.unresolved += 1
      if (target.state === 'uncertain') counts.uncertain += 1
    } else if (target.state === 'pending') counts.pending += 1
    else if (target.state === 'succeeded') counts.succeeded += 1
    else if (target.state === 'failed') counts.failed += 1
    else if (target.state === 'cancelled') counts.cancelled += 1
  }
  return counts
}

export function totalWaves(targets: readonly { wave: number }[]): number {
  return targets.reduce((max, target) => Math.max(max, target.wave), 0)
}

export function groupByWave<T extends { wave: number }>(targets: readonly T[]): Array<{ wave: number; targets: T[] }> {
  const waves = new Map<number, T[]>()
  for (const target of targets) {
    const bucket = waves.get(target.wave)
    if (bucket) bucket.push(target)
    else waves.set(target.wave, [target])
  }
  return [...waves.entries()].sort(([a], [b]) => a - b).map(([wave, items]) => ({ wave, targets: items }))
}

export function waveLabel(wave: number): string {
  return wave === 1 ? '第 1 波 · 金丝雀' : `第 ${wave} 波`
}

/**
 * Failed hosts in an ordinary released wave. Only Center decides whether they
 * may be released past; the canary wave never yields an exception.
 */
export function releaseExceptions(batch: AgentUpgradeBatch): AgentUpgradeBatchTarget[] {
  return batch.targets.filter((target) => target.wave > 1 && target.wave <= batch.wave && target.state === 'failed')
}

/** Batch actions Center allows at this revision; nothing when Center did not say. */
export function batchActions(batch: AgentUpgradeBatch): AgentUpgradeBatchAction[] {
  return BATCH_ACTIONS.filter((action) => batch.allowed_actions?.includes(action) === true)
}

/** Host actions Center allows at this revision; nothing when Center did not say. */
export function targetActions(target: AgentUpgradeBatchTarget): AgentUpgradeTargetAction[] {
  return TARGET_ACTIONS.filter((action) => target.allowed_actions?.includes(action) === true)
}

/** Known actions Center reports as blocked, with its reason code. */
export function blockedActions<A extends AgentUpgradeAction>(
  authority: AgentUpgradeActionAuthority,
  candidates: readonly A[],
): Array<{ action: A; reason: string }> {
  return candidates
    .filter((action) => Object.hasOwn(authority.action_reasons, action) && authority.allowed_actions?.includes(action) !== true)
    .map((action) => ({ action, reason: authority.action_reasons[action] ?? '' }))
}

export function shortDigest(value: string): string {
  return value.length > 12 ? `${value.slice(0, 12)}…` : value
}
