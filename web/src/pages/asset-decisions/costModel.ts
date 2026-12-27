import type { AssetDecisionSuggestedAction } from '../../lib/types'

export function isRetiringAction(action: AssetDecisionSuggestedAction): boolean {
  return action === 'cancel' || action === 'open_archive_preview'
}
