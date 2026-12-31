package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"houfeng/internal/center/telemetry"
)

// TelemetryWindow is one indivisible aggregate. Its payload describes only
// rows removed atomically when the window was written; raw rows and other
// windows can be combined even when their time ranges overlap.
type TelemetryWindow struct {
	Kind        string           `json:"kind"`
	BucketAt    time.Time        `json:"bucket_at"`
	SpanSeconds int              `json:"span_seconds"`
	Payload     telemetry.Window `json:"payload"`
	exactRange  bool
}

type telemetryWindowQueryer interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

// LoadTelemetryWindows returns windows intersecting [since, until]. Aggregate
// statistics cannot be clipped at the requested boundaries; callers must use
// only complete windows for counts and statistics, and may filter Points by At.
// Profiles predating the optional telemetry table have no archived windows.
func LoadTelemetryWindows(ctx context.Context, db telemetryWindowQueryer, instanceID, kind string, since, until time.Time) ([]TelemetryWindow, error) {
	// Migration 0091 caps every source span at 86400 seconds. Bound the
	// primary-key scan, then check the actual overlap for shorter windows.
	rows, err := db.Query(ctx, `select kind, bucket_at, span_seconds, payload
		from public.telemetry_windows
		where monitoring_instance_id = $1 and kind = $2
		  and bucket_at > $3::timestamptz - interval '86400 seconds'
		  and bucket_at <= $4 and bucket_at + span_seconds * interval '1 second' > $3
		order by bucket_at, span_seconds`, instanceID, kind, since, until)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "42P01" {
			return nil, nil
		}
		return nil, fmt.Errorf("query telemetry windows: %w", err)
	}
	defer rows.Close()
	var result []TelemetryWindow
	for rows.Next() {
		var window TelemetryWindow
		var payload []byte
		if err := rows.Scan(&window.Kind, &window.BucketAt, &window.SpanSeconds, &payload); err != nil {
			return nil, fmt.Errorf("scan telemetry window: %w", err)
		}
		if err := json.Unmarshal(payload, &window.Payload); err != nil {
			return nil, fmt.Errorf("decode telemetry window: %w", err)
		}
		result = append(result, window)
	}
	if err := rows.Err(); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "42P01" {
			return nil, nil
		}
		return nil, fmt.Errorf("iterate telemetry windows: %w", err)
	}
	return result, nil
}
