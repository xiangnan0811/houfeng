alter table public.host_samples
  add column disk_await_ms double precision,
  add column disk_queue_depth double precision,
  add column io_psi_some_pct double precision,
  add column io_psi_full_pct double precision;
