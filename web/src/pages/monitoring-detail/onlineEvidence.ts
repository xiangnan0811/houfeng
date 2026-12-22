import type { OnlineEvidenceStreamMessage } from '../../lib/types'

import { validHeartbeatTimestamp } from '../monitoring/heartbeatFreshness'

export function acceptOnlineEvidence(
  current: OnlineEvidenceStreamMessage | null,
  incoming: unknown,
  monitoringInstanceId: string,
): OnlineEvidenceStreamMessage | null {
  if (!incoming || typeof incoming !== 'object') return current
  const message = incoming as Partial<OnlineEvidenceStreamMessage>
  if (message.type !== 'online_evidence' || message.monitoring_instance_id !== monitoringInstanceId) return current
  if (!validHeartbeatTimestamp(message.read_at)) return current
  if (message.last_trusted_online_at !== null && !validHeartbeatTimestamp(message.last_trusted_online_at)) return current
  if (message.last_trusted_online_at !== null && Date.parse(message.last_trusted_online_at) > Date.parse(message.read_at)) return current
  if (current && Date.parse(message.read_at) <= Date.parse(current.read_at)) return current
  return message as OnlineEvidenceStreamMessage
}
