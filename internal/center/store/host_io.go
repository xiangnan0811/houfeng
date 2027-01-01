package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// C91 has telemetry windows but no I/O columns. A single catalog snapshot
// must cover the entire group before any statement names the new columns.
const hostIOColumnsSQL = `(select count(*) = 4 from pg_catalog.pg_attribute
	where attrelid = 'public.host_samples'::regclass and attnum > 0 and not attisdropped
	and attname in ('disk_await_ms','disk_queue_depth','io_psi_some_pct','io_psi_full_pct'))`

type hostIOSchemaQueryer interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// HostIOColumnsAvailable reports whether a write transaction can store all four
// optional host I/O readings. Runtime admission owns the exact schema checks.
func HostIOColumnsAvailable(ctx context.Context, q hostIOSchemaQueryer) (bool, error) {
	var available bool
	if err := q.QueryRow(ctx, `select `+hostIOColumnsSQL).Scan(&available); err != nil {
		return false, fmt.Errorf("detect host I/O columns: %w", err)
	}
	return available, nil
}

func telemetryCapabilities(ctx context.Context, q hostIOSchemaQueryer) (windows, hostIO bool, err error) {
	err = q.QueryRow(ctx, `select to_regclass('public.telemetry_windows') is not null, `+hostIOColumnsSQL).Scan(&windows, &hostIO)
	return
}
