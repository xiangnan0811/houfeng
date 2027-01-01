export type SlotStage = 'receiving' | 'commit_wait' | 'committing' | 'responding' | 'predecessor_wait' | 'permit_wait' | 'evaluating' | 'notifying' | 'recording'
/** Every slot is in exactly one stage; the background task's stage wins while both owners hold it. */
export type SlotStages = Record<SlotStage, { count: number; oldest_ms: number }>
export type SlotOwnership = { http_only: number; overlap: number; task_only: number }
export type CapacityExhaustion = { at: string; slot_limit: number; inflight: number; slot_stages: SlotStages; slot_ownership: SlotOwnership }
export type ConflictCounts = { conflicts: number; retries: number; exhausted: number; last_exhausted_at: string | null }
type ObjectConflicts = { monitoring_instance: ConflictCounts; target: ConflictCounts }

export type CenterDiagnostics = {
  version: string
  started_at: string
  observed_at: string
  uptime_seconds: number
  receiver: {
    status: 'healthy' | 'unhealthy' | 'unknown' | 'stale'
    checked_at: string | null
    healthy_since: string | null
    last_fault: string
    last_fault_at: string | null
  }
  pool: { max: number; total: number; acquired: number; idle: number; waits: number; wait_ms: number; canceled: number }
  sync: {
    window_seconds: number; requests: number; success: number; avg_ms: number; p95_ms: number; max_ms: number
    backfill: number; upload_bytes: number; backfill_bytes: number; response_bytes: number
    inflight: number; peak_inflight: number; slot_limit: number; global_limit: number; ip_limit: number
    budget_seconds: number; admitted: number; active_agents: number; active_truncated: boolean
    recorded: number; exact_duplicate: number; suppressed: number; deferred: number; rate_limited: number
    capacity_exhausted: number; frozen: number; database_errors: number; internal_errors: number
    invalid: number; unauthorized: number; conflicts: number; stopping: number; write_errors: number
    release_requests: number; release_bytes: number; release_write_errors: number
    // Absent from an older Center. A null exhaustion means none since this start.
    slot_stages?: SlotStages; slot_ownership?: SlotOwnership
    capacity_exhausted_total?: number; last_capacity_exhaustion?: CapacityExhaustion | null
  }
  alerts: {
    queued: number; running: number; enqueued: number; completed: number; failed: number; timed_out: number
    canceled: number; run_measurements: number; avg_queue_ms: number; max_queue_ms: number; avg_run_ms: number; max_run_ms: number
    evaluation_errors: number; conflicts: number; retries: number; exhausted: number
    notification_failures: number; record_failures: number; queue_timeouts: number
    /** Absent from an older Center. Grouped by the evaluation that lost, not by the competing writer. */
    projection_conflicts?: { post_sync: ObjectConflicts; periodic: ObjectConflicts }
  }
  retention: {
    status: 'idle' | 'running' | 'success' | 'failed' | 'skipped' | 'canceled'
    mode: 'unknown' | 'legacy' | 'telemetry'
    last_started_at: string | null; last_success_at: string | null; duration_ms: number; failure: string
    raw_days: number | null; live_days: number | null; aggregate_days: number | null
    compact_only: boolean | null; more: boolean | null; deleted_heartbeats: number | null; deleted_hosts: number | null
    deleted_probes: number | null; deleted_buckets: number | null; aggregated_hosts: number | null; aggregated_probes: number | null
    cleared_outputs: number | null; cleanup_status: 'unknown' | 'success' | 'failed' | 'canceled'
  }
  storage: {
    sampled_at: string | null; status: 'pending' | 'ok' | 'partial' | 'unavailable'; error: string
    database_bytes: number | null; wal_bytes: number | null; attachment_bytes: number | null
    wal_generated_bytes: number | null; wal_stats_reset_at: string | null
    tables: { name: string; table_bytes: number; index_bytes: number; dead_rows: number | null; last_autovacuum: string | null }[]
    history: { at: string; database_bytes: number }[]
  }
  network: {
    status: 'pending' | 'ok' | 'unavailable'; sampled_at: string | null; interval_seconds: number; partial: boolean
    interfaces: { name: string; rx_bytes: number; tx_bytes: number }[]
  }
  cache: {
    available: boolean; status: 'pending' | 'ok' | 'unavailable' | 'busy'; bytes: number | null; limit_bytes: number
    hits: number | null; misses: number | null; last_error: string
  }
  filesystem: { total_bytes: number; available_bytes: number } | null
}
