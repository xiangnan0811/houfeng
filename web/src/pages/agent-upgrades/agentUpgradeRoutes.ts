export const AGENT_UPGRADE_HISTORY_PATH = '/monitoring/upgrades'

/** Navigation state carried into a batch so its return link restores the filtered history view. */
export type AgentUpgradeNavigationState = { agentUpgradeHistory: string }

export function agentUpgradeBatchPath(batchId: string): string {
  return `${AGENT_UPGRADE_HISTORY_PATH}/${encodeURIComponent(batchId)}`
}

export function agentUpgradeInstanceHistoryPath(instanceId: string): string {
  return `${AGENT_UPGRADE_HISTORY_PATH}?instance_id=${encodeURIComponent(instanceId)}`
}

/** Only a same-app history URL is honoured; anything else falls back to the unfiltered history. */
export function agentUpgradeHistoryHref(state: unknown): string {
  if (typeof state === 'object' && state !== null && 'agentUpgradeHistory' in state) {
    const value = state.agentUpgradeHistory
    if (typeof value === 'string' && (value === AGENT_UPGRADE_HISTORY_PATH || value.startsWith(`${AGENT_UPGRADE_HISTORY_PATH}?`))) {
      return value
    }
  }
  return AGENT_UPGRADE_HISTORY_PATH
}
