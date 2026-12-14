#!/usr/bin/env bash
set -euo pipefail

usage() {
  printf 'usage: %s --profile local|s3 --all\n' "$0" >&2
}

profile=""
run_all=0
while [ "$#" -gt 0 ]
do
  case "$1" in
    --profile)
      profile=${2-}
      shift 2
      ;;
    --all)
      run_all=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      usage
      exit 2
      ;;
  esac
done

case "$profile" in
  local|s3)
    ;;
  *)
    usage
    exit 2
    ;;
esac

if [ "$run_all" -ne 1 ]
then
  usage
  exit 2
fi

if ! command -v docker >/dev/null 2>&1
then
  printf 'docker is required for records recovery profiles\n' >&2
  exit 1
fi

root=$(cd "$(dirname "$0")/.." && pwd)
records_runner_kind=recovery
records_run_id=
workspace=
containers=()
volumes=()
source "$root/scripts/lib/records-runner-lifecycle.sh"
records_runner_install_cleanup
records_runner_validate_run_id_override
records_runner_require_signal_tools
workspace=$(mktemp -d "${TMPDIR:-/tmp}/houfeng-records-recovery.XXXXXX")
records_runner_prepare_run_id
selected_ports=()
picked_port=

random_password() {
  od -An -N18 -tx1 /dev/urandom | tr -d ' \n'
}

pick_free_port() {
  start_port=$1
  for candidate in $(seq "$start_port" 57999)
  do
    case " ${selected_ports[*]} " in
      *" ${candidate} "*)
        continue
        ;;
    esac
    if ! ss -ltn "sport = :${candidate}" | grep -q LISTEN
    then
      selected_ports+=("$candidate")
      picked_port=$candidate
      return 0
    fi
  done
  return 1
}

start_minio() {
  name=$1
  port=$2
  access=$3
  secret=$4
  containers+=("$name")
  docker run -d \
    --name "$name" \
    --label "com.houfeng.records.runner=$records_runner_kind" \
    --label "com.houfeng.records.run=$records_run_id" \
    --label "com.houfeng.records.owner=$records_owner_id" \
    --network=host \
    -e MINIO_ROOT_USER="$access" \
    -e MINIO_ROOT_PASSWORD="$secret" \
    --mount "type=volume,source=$minio_volume,target=/data" \
    minio/minio:RELEASE.2024-12-18T13-15-44Z \
    server /data --address "127.0.0.1:${port}" \
    --console-address "127.0.0.1:0" >/dev/null
}

wait_for_minio() {
  name=$1
  port=$2
  for attempt in $(seq 1 30)
  do
    if docker exec "$name" curl -fsS "http://127.0.0.1:${port}/minio/health/live" >/dev/null 2>&1
    then
      return 0
    fi
    sleep 1
  done
  docker logs "$name" >&2
  return 1
}

minio_args=()
if [ "$profile" = "s3" ]
then
  pick_free_port 57000
  minio_port=$picked_port
  minio_access=houfengminio
  minio_secret=$(random_password)
  minio_name="houfeng-records-recovery-minio-${records_run_id}-${RANDOM}${RANDOM}"
  minio_volume="houfeng-records-recovery-minio-${records_owner_id}"
  volumes+=("$minio_volume")
  docker volume create \
    --label "com.houfeng.records.runner=$records_runner_kind" \
    --label "com.houfeng.records.run=$records_run_id" \
    --label "com.houfeng.records.owner=$records_owner_id" \
    "$minio_volume" >/dev/null
  records_runner_verify_volume_ownership "$minio_volume"
  start_minio "$minio_name" "$minio_port" "$minio_access" "$minio_secret"
  wait_for_minio "$minio_name" "$minio_port"
  minio_args=(
    env
    HOUFENG_MINIO_INTEGRATION=1
    HOUFENG_MINIO_ENDPOINT="127.0.0.1:${minio_port}"
    HOUFENG_MINIO_ACCESS_KEY="$minio_access"
    HOUFENG_MINIO_SECRET_KEY="$minio_secret"
    HOUFENG_MINIO_BUCKET="houfeng-records"
    HOUFENG_MINIO_SECURE=false
    HOUFENG_RECORDS_MINIO_OWNER="$records_owner_id"
    HOUFENG_RECORDS_MINIO_RUNNER="$records_runner_kind"
  )
fi

# The postgres fixture runner fails the child on any `--- SKIP:`.
export HOUFENG_POSTGRES_INTEGRATION=1
stdout_file="$workspace/child-stdout.log"
stderr_file="$workspace/child-stderr.log"
report_file="$workspace/profile-report.json"

# Preserve the existing selector groups, and require evidence for every
# current parent they select. Local recovery adds the restored-client proof.
required_tests=(
  TestLocalProfileCreatePublishesReadableArtifacts
  TestLocalProfileBackupRestoreRoundTrip
  TestRestoreBlocksResurrectionWhenReplayLeavesPurgedArtifact
  TestRestoreBackupDeleteReplayLeavesZeroResurrection
  TestRecoveryKeepsPermanentDeleteDisabledWhenExactRowsMissing
  TestExternalCopyDisclosureIsContentSafe
  TestExternalCopyDisclosureRejectsInvalidCountStatus
  TestPostgresWitnessedRecordSubjectTombstoneSourceRejectsDigestOnlyLocalProjection
  TestPostgresWitnessedRecordSubjectTombstoneSourcePreparedUnenrolledHistory
  TestWitnessedRecordSubjectTombstoneReaderRequiresLocalHistory
  TestWitnessedRecordSubjectTombstoneReaderUnenrolledEligibility
  TestWitnessedRecordSubjectTombstoneReaderAcceptsExactW2Pin
  TestWitnessedRecordSubjectTombstoneReaderRejectsW2Drift
  TestWitnessedRecordSubjectTombstoneReaderPendingPrepareDoesNotRetire
  TestWitnessedRecordSubjectTombstoneReaderMatchingLegacyDigestDoesNotReplacePin
  TestRegistryEvaluateKeepsPermanentDeleteDisabledWhenIncompleteOrUnhealthy
)
required_subtests=()
selector='Resurrection|PermanentDeleteDisabled|ExternalCopy|LocalProfile|WitnessedRecordSubject'
packages=(./internal/center/recordbackup ./internal/center/recordrestore ./internal/center/store ./internal/center/recordreadiness)
if [ "$profile" = "local" ]
then
  required_tests+=(
    TestPostgresIntegrationRecordDeletionV2ClientRecovery
    TestBootstrapCenterUsesRuntimeAdmissionWhenRecordPlatformEnabled
    TestPostgresIntegrationComparisonDeletionContinuation
    TestRestoreFailureRetryUsesFreshTargetAndBoundedWorkspace
  )
  required_subtests+=(
    TestPostgresIntegrationRecordDeletionV2ClientRecovery/restored_populated_source
    TestPostgresIntegrationRecordDeletionV2ClientRecovery/missing_wiring
    TestPostgresIntegrationRecordDeletionV2ClientRecovery/wired_worker_offline
    TestPostgresIntegrationRecordDeletionV2ClientRecovery/live_worker_ready
    TestPostgresIntegrationRecordDeletionV2ClientRecovery/strict_comparison_blocks_continuation_only
    TestPostgresIntegrationRecordDeletionV2ClientRecovery/v2_effects_and_replay
    TestPostgresIntegrationRecordDeletionV2ClientRecovery/restored_terminal_no_resurrection
    TestBootstrapCenterUsesRuntimeAdmissionWhenRecordPlatformEnabled/deletion_preview_fails_closed_without_transaction_admission
    TestBootstrapCenterUsesRuntimeAdmissionWhenRecordPlatformEnabled/deletion_execute_fails_closed_without_transaction_admission
    TestPostgresIntegrationComparisonDeletionContinuation/receipt_backed_continuation_after_comparison_purge
    TestPostgresIntegrationComparisonDeletionContinuation/unrelated_uncertified_import_refuses_continuation
  )
  selector="${selector}|^($(IFS='|'; printf '%s' "${required_tests[*]}"))$"
  packages=(./cmd/houfeng-center "${packages[@]}")
else
  required_tests+=(
    TestPostgresMinIOIntegrationRecordDeletionV2ClientRecovery
    TestPostgresMinIOIntegrationRecordDeletionV2Physical
    TestPostgresMinIOIntegrationRecordDeletionV2UnresolvedUpload
    TestPostgresMinIOIntegrationRecordDeletionV2CenterUpload
    TestPostgresMinIOIntegrationRecordDeletionV2UploadRecovery
    TestPostgresMinIOIntegrationRecordDeletionV2SharedHandoff
    TestS3WorkerRequiresBoundConfiguration
    TestPostgresMinIOIntegrationProductionS3Worker
    TestDeletionWorkerWiredOnlyForOrdinaryLaunch
    TestBootstrapCenterUsesRuntimeAdmissionWhenRecordPlatformEnabled
    TestPostgresIntegrationComparisonDeletionContinuation
    TestRestoreFailureRetryUsesFreshTargetAndBoundedWorkspace
  )
  required_subtests+=(
    TestPostgresMinIOIntegrationRecordDeletionV2ClientRecovery/restored_populated_source
    TestPostgresMinIOIntegrationRecordDeletionV2ClientRecovery/restored_populated_source/minio_version_readback
    TestPostgresMinIOIntegrationRecordDeletionV2Physical/wrong_role_and_route
    TestPostgresMinIOIntegrationRecordDeletionV2Physical/post_delete_rollback
    TestPostgresMinIOIntegrationRecordDeletionV2Physical/takeover_and_replay
    TestPostgresMinIOIntegrationRecordDeletionV2CenterUpload/concurrent_same_body_process_publish_delete_replay
    TestPostgresMinIOIntegrationRecordDeletionV2CenterUpload/concurrent_different_body_process_publish_delete_replay
    TestPostgresMinIOIntegrationRecordDeletionV2CenterUpload/preflight_failure_retry_process_publish_delete_replay
    TestPostgresMinIOIntegrationRecordDeletionV2CenterUpload/shared_digest_preflight_failure_has_no_publication
    TestPostgresMinIOIntegrationRecordDeletionV2CenterUpload/already_issued_legacy_refuses_worker
    TestPostgresMinIOIntegrationRecordDeletionV2CenterUpload/slow_body_crosses_expiry
    TestPostgresMinIOIntegrationRecordDeletionV2CenterUpload/slow_body_crosses_record_fence
    TestPostgresMinIOIntegrationRecordDeletionV2UploadRecovery/overlap_after_empty_part_read
    TestPostgresMinIOIntegrationRecordDeletionV2UploadRecovery/center_lost_response_restart
    TestPostgresMinIOIntegrationRecordDeletionV2UploadRecovery/center_live_retry_after_recovery
    TestPostgresMinIOIntegrationRecordDeletionV2UploadRecovery/center_live_retry_after_recovery/draft_before_blob_fence
    TestPostgresMinIOIntegrationRecordDeletionV2SharedHandoff/source_first
    TestPostgresMinIOIntegrationRecordDeletionV2SharedHandoff/copy_first
    TestPostgresMinIOIntegrationRecordDeletionV2ClientRecovery/missing_wiring
    TestPostgresMinIOIntegrationRecordDeletionV2ClientRecovery/wired_worker_offline
    TestPostgresMinIOIntegrationRecordDeletionV2ClientRecovery/live_worker_ready
    TestPostgresMinIOIntegrationRecordDeletionV2ClientRecovery/strict_comparison_blocks_continuation_only
    TestPostgresMinIOIntegrationRecordDeletionV2ClientRecovery/v2_effects_and_replay
    TestPostgresMinIOIntegrationRecordDeletionV2ClientRecovery/restored_terminal_no_resurrection
    TestPostgresMinIOIntegrationRecordDeletionV2ClientRecovery/restored_terminal_no_resurrection/minio_version_readback
    TestPostgresMinIOIntegrationRecordDeletionV2ClientRecovery/restored_terminal_no_resurrection/historical_version_preserved
    TestPostgresMinIOIntegrationRecordDeletionV2ClientRecovery/restored_terminal_no_resurrection/stale_version_rejected
    TestPostgresMinIOIntegrationProductionS3Worker/invalid_s3_credentials
    TestDeletionWorkerWiredOnlyForOrdinaryLaunch/s3
    TestBootstrapCenterUsesRuntimeAdmissionWhenRecordPlatformEnabled/deletion_preview_fails_closed_without_transaction_admission
    TestBootstrapCenterUsesRuntimeAdmissionWhenRecordPlatformEnabled/deletion_execute_fails_closed_without_transaction_admission
    TestPostgresIntegrationComparisonDeletionContinuation/receipt_backed_continuation_after_comparison_purge
    TestPostgresIntegrationComparisonDeletionContinuation/unrelated_uncertified_import_refuses_continuation
  )
  selector="${selector}|^($(IFS='|'; printf '%s' "${required_tests[*]}"))$"
  packages=(./cmd/houfeng-center ./cmd/houfeng-record-deletion-worker "${packages[@]}")
fi

set +e
(
  cd "$root"
  if [ "$profile" = "s3" ]
  then
    exec setsid env \
      --default-signal=INT \
      --default-signal=TERM \
      HOUFENG_RECORDS_KEEP_WORKSPACE=0 \
      "$root/scripts/test-record-platform-integration.sh" postgres -- \
      "${minio_args[@]}" \
      go test -v -p 1 -timeout=60m "${packages[@]}" \
      -run "$selector" \
      -count=1
  else
    exec setsid env \
      --default-signal=INT \
      --default-signal=TERM \
      HOUFENG_RECORDS_KEEP_WORKSPACE=0 \
      "$root/scripts/test-record-platform-integration.sh" postgres -- \
      go test -v -p 1 -timeout=60m "${packages[@]}" \
      -run "$selector" \
      -count=1
  fi
) >"$stdout_file" 2>"$stderr_file" &
records_runner_body_pid=$!
wait "$records_runner_body_pid"
command_status=$?
records_runner_body_pid=
set -e

if records_runner_finish_evidence \
  "$command_status" \
  0 \
  "$stdout_file" \
  "$stderr_file" \
  'records recovery command skipped a test'
then
  final_status=0
else
  final_status=$?
fi

cat "$stdout_file" >&2
cat "$stderr_file" >&2
if [ "$final_status" -ne 0 ]
then
  exit "$final_status"
fi

commit=$(git -C "$root" rev-parse HEAD)
config_material="profile=${profile};postgres=postgres:16-alpine;suites=Resurrection,PermanentDeleteDisabled,ExternalCopy,LocalProfile,WitnessedRecordSubject"
if [ "$profile" = "s3" ]
then
  config_material="${config_material};object=s3"
else
  config_material="${config_material};object=local"
fi
config_material="${config_material};selector=${selector};required=${required_tests[*]};subtests=${required_subtests[*]}"
config_digest=$(printf '%s' "$config_material" | sha256sum | awk '{print $1}')

python3 - "$report_file" "$profile" "$commit" "$config_digest" "$stdout_file" "${required_tests[@]}" "${required_subtests[@]}" <<'PY'
import json
import re
import sys

path, profile, commit, digest, stdout_path = sys.argv[1:6]
required = sorted(set(sys.argv[6:]))
with open(stdout_path, encoding="utf-8") as handle:
    evidence = handle.read()
runs = set(re.findall(r"^=== RUN\s+(\S+)\s*$", evidence, re.MULTILINE))
passes = set(re.findall(r"^\s*--- PASS: (\S+) \(", evidence, re.MULTILINE))
missing = [name for name in required if name not in runs or name not in passes]
if missing:
    raise SystemExit("required recovery RUN/PASS evidence missing: " + ", ".join(missing))
payload = {
    "format": "houfeng-record-profile-report/v1",
    "profile": profile,
    "commit": commit,
    "config_digest": digest,
    "suites": [
        "recordrestore.Resurrection",
        "recordreadiness.PermanentDeleteDisabled",
        "recordrestore.ExternalCopy",
        "recordbackup.local",
        "store.WitnessedRecordSubject",
    ] + required,
    "permanent_delete": "disabled",
    "missing": [],
}
with open(path, "w", encoding="utf-8") as handle:
    json.dump(payload, handle, separators=(",", ":"), sort_keys=False)
    handle.write("\n")
PY

# Publish the report only after every owned resource has been cleaned up.
exec {report_fd}<"$report_file"
records_runner_arm_cleanup_signals
trap - EXIT
(records_runner_cleanup 0)
if [ "${HOUFENG_RECORDS_KEEP_WORKSPACE-}" != 1 ]; then
  cat <&"$report_fd"
fi
