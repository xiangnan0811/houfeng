-- Ordinary Compose telemetry summaries. Root and source-recovery profiles do not
-- install this table; callers must retain their existing fallback for those profiles.
create table public.telemetry_windows (
  monitoring_instance_id text not null references public.monitoring_instances(monitoring_instance_id) on delete cascade,
  kind text not null check (kind in ('host', 'heartbeat')),
  bucket_at timestamptz not null,
  span_seconds integer not null check (span_seconds in (300, 3600, 86400)),
  payload jsonb not null,
  primary key (monitoring_instance_id, kind, bucket_at, span_seconds)
);

create index idx_telemetry_windows_retention
  on public.telemetry_windows(kind, span_seconds, bucket_at, monitoring_instance_id);
