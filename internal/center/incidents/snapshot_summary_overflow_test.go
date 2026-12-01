package incidents

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestHostTrendSummaryOnlyRetriesNumericOverflow(t *testing.T) {
	other := &pgconn.PgError{Code: "57014", Message: "canceling statement"}
	fallback := errors.New("fallback query failed")
	for _, tc := range []struct {
		name   string
		first  error
		second error
		want   error
		calls  int
	}{
		{name: "other SQL error", first: other, want: other, calls: 1},
		{name: "overflow then error", first: &pgconn.PgError{Code: "22003"}, second: fallback, want: fallback, calls: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			reader := &PostgresSnapshotReader{db: fakeIncidentSnapshotDB{queryRow: func(_ context.Context, query string, _ ...any) pgx.Row {
				calls++
				if calls == 1 && query != incidentHostTrendSummarySQL || calls == 2 && query != incidentHostTrendSummaryOverflowSQL {
					t.Fatalf("unexpected query on call %d", calls)
				}
				return fakeIncidentSnapshotRow{scan: func(...any) error {
					if calls == 1 {
						return tc.first
					}
					return tc.second
				}}
			}}}
			_, err := reader.GetHostTrendSummary(context.Background(), "host", time.Time{})
			if !errors.Is(err, tc.want) || calls != tc.calls {
				t.Fatalf("error = %v, calls = %d; want %v and %d calls", err, calls, tc.want, tc.calls)
			}
		})
	}
}
