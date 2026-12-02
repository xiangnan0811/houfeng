import { Badge } from '../../components/atoms'
import { agentUpgradeStateCopy } from './agentUpgradePresentation'

export function AgentUpgradeStateBadge({ kind, state }: { kind: 'batch' | 'target'; state: string }) {
  const copy = agentUpgradeStateCopy(kind, state)
  return <Badge variant="state" tone={copy.tone} withDot>{copy.label}</Badge>
}
