#!/usr/bin/env bash
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"

anchors=(
  TestPostgresIntegrationAuthPasswordRotationAtomicBoundary
  TestPostgresIntegrationEffectiveSettingsDeploymentOverrides
  TestPostgresIntegrationEffectiveSettingsRuntimeRole
  TestPostgresIntegrationSettingsMutationSerializesConcurrentInitializersAndPartitions
  TestArchiveSafetyPostgresWaitsForConcurrentHeartbeat
  TestArchiveSafetyPostgresConcurrentRetryAndRollback
  TestArchiveSafetyPostgresFinalHealthRecheck
  TestArchiveSafetyPostgresRuntimeRoleEndToEnd
  TestVPSMaintenancePostgresSharedOverlapAndManualOverride
  TestVPSMaintenancePostgresArchiveNeverResumes
  TestVPSMaintenancePostgresFailureRollsBackControlsAndAudit
  TestPostgresIntegrationAttachmentDirectCompletionAtomicallyPersistsPartAndJob
  TestPostgresIntegrationAttachmentFinalIdentityCompletionAndProcessorReplay
  TestPostgresIntegrationAttachmentDeletionPreservesSharedAndPurgesExclusiveBlob
  TestPostgresIntegrationRecordPlatformServingLeaseUsesDatabaseState
  TestPostgresIntegrationRecordPlatformReservationFenceCancelsServingRenewal
  TestPostgresIntegrationRecordPlatformRenewalRejectsPreRenewExpiryTokens
  TestPostgresIntegrationRecordTrashConcurrencyReplayAndSearch
  TestPostgresIntegrationIPQualitySyncMetadataRoundTrip
  TestPostgresIntegrationIPQualitySyncRollbackAndReplay
  TestPostgresIntegrationIPQualityAddressIdentity
  TestPostgresIntegrationIPQualityReadSnapshot
  TestPostgresIntegrationRuntimeStreamSessionRevocation
  TestPostgresIntegrationSubscriptionCostHF17HF18
  TestPostgresIntegrationSubscriptionCostHF19
  TestPostgresIntegrationCPUSamplingValidity
  TestPostgresIntegrationResourcePressureWindows
  TestVPSAddressValidationPostgres
  TestVPSClearLegacyInvalidAddressRecordsIPHistoryPostgres
  TestPostgresIntegrationSubscriptionCostBackfilledStartMonth
  TestPostgresIntegrationSubscriptionCostEstimatesPreRateMonths
  TestPostgresIntegrationSubscriptionMonthEndRatesFeedOnlyTheTrend
  TestCreateSubscriptionIdempotentReplayAfterLostResponseKeepsOneRow
  TestCreateSubscriptionIdempotentDisplayNameIsPartOfTheRequest
  TestPostgresIntegrationMonitoringMetadataVersionIgnoresSyncAdvances
  TestPostgresIntegrationIncidentProjectionHeartbeatSweep
  TestPostgresIntegrationIncidentProjectionCASConcurrentStaleWriter
  TestPostgresIntegrationIncidentProjectionDoubleConflict
  TestPostgresIntegrationAgentReplayWindow
  TestPostgresIntegrationRetentionConcurrentSync
  TestPostgresIntegrationRetentionConcurrentIncidentProjection
  TestPostgresIntegrationRetentionPreservesHistoryAndFinalizedBuckets
  TestPostgresIntegrationRetentionLiveHeartbeatWindow
  TestPostgresIntegrationRetentionRollingLiveHeartbeatLoad
  TestPostgresIntegrationTelemetryRetention
  TestPostgresIntegrationTelemetryRetentionBoundedBatches
  TestPostgresIntegrationTelemetryRetentionConcurrentSync
  TestPostgresIntegrationCenterDiagnostics
)
selector="^($(IFS='|'; printf '%s' "${anchors[*]}"))$"
anchors_json=$(printf '%s\n' "${anchors[@]}" | jq -R . | jq -s .)

# Keep runner state and captured events in the checkout, never a system temp dir.
scratch_root=${TMPDIR:-"$root/.tmp/agent"}
case "$scratch_root" in
  "$root"/*) ;;
  *) printf 'TMPDIR must be an absolute directory inside %s\n' "$root" >&2; exit 2 ;;
esac
umask 077
mkdir -p "$scratch_root"
scratch_root=$(realpath "$scratch_root")
case "$scratch_root" in
  "$root"/*) ;;
  *) printf 'TMPDIR resolves outside the checkout\n' >&2; exit 2 ;;
esac
workspace=$(mktemp -d "$scratch_root/business-postgres.XXXXXX")
trap 'rm -rf -- "$workspace"' EXIT
events="$workspace/events.json"

TMPDIR="$workspace" scripts/test-record-platform-integration.sh postgres -- \
  go test -json -race -count=1 ./internal/center/store -run "$selector" | tee "$events"

# Reuse the same event stream for the negative checks. A jq execution error
# must not be mistaken for the predicate rejecting an incomplete stream.
check_events() {
  jq -se --argjson anchors "$anchors_json" -f scripts/check-business-postgres.jq "$1" >/dev/null
}
check_events "$events"
for child in TestPostgresIntegrationIncidentProjectionDoubleConflict/{persistent,transient} \
             TestPostgresIntegrationIncidentProjectionCASConcurrentStaleWriter/{monitoring_instance,target}; do
  for action in all run pass; do
    jq -c --arg child "$child" --arg action "$action" \
      'select(.Test != $child or ($action != "all" and .Action != $action))' "$events" > "$workspace/incomplete.json"
    if check_events "$workspace/incomplete.json"; then
      echo "accepted missing $action evidence for $child" >&2
      exit 1
    else
      status=$?
      if ((status != 1)); then exit "$status"; fi
    fi
  done
done
