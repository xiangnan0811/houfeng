package store

import (
	"context"
	stdsql "database/sql"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type fakeSparklineQueryer struct {
	rows []fakeSparklineRow
}

func (f fakeSparklineQueryer) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return &fakeSparklineRows{rows: f.rows}, nil
}

type fakeSparklineRow struct {
	monitoringInstanceID string
	observedAt           time.Time
	values               [19]float64
	cpuRatesValid        *bool
	networkRatesValid    *bool
	networkUplink        *bool
}

type fakeSparklineRows struct {
	rows []fakeSparklineRow
	idx  int
}

func (f *fakeSparklineRows) Close()                                       {}
func (f *fakeSparklineRows) Err() error                                   { return nil }
func (f *fakeSparklineRows) CommandTag() pgconn.CommandTag                { return pgconn.CommandTag{} }
func (f *fakeSparklineRows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (f *fakeSparklineRows) RawValues() [][]byte                          { return nil }
func (f *fakeSparklineRows) Values() ([]any, error)                       { return nil, nil }
func (f *fakeSparklineRows) Conn() *pgx.Conn                              { return nil }
func (f *fakeSparklineRows) Next() bool {
	if f.idx >= len(f.rows) {
		return false
	}
	f.idx++
	return true
}
func (f *fakeSparklineRows) Scan(dest ...any) error {
	row := f.rows[f.idx-1]
	*(dest[0].(*string)) = row.monitoringInstanceID
	*(dest[1].(*time.Time)) = row.observedAt
	for index := range row.values {
		*(dest[index+2].(*float64)) = row.values[index]
	}
	marker := dest[21].(*stdsql.NullBool)
	if row.cpuRatesValid != nil {
		marker.Valid = true
		marker.Bool = *row.cpuRatesValid
	}
	if row.networkRatesValid != nil {
		*(dest[22].(*stdsql.NullBool)) = stdsql.NullBool{Bool: *row.networkRatesValid, Valid: true}
	}
	if row.networkUplink != nil {
		*(dest[23].(*stdsql.NullBool)) = stdsql.NullBool{Bool: *row.networkUplink, Valid: true}
	}
	return nil
}

func TestMonitoringInstanceSparklinesSkipUnusableCPUButKeepOtherMetrics(t *testing.T) {
	t.Parallel()

	since := time.Now().UTC().Add(-2 * time.Hour)
	result, err := (&PostgresMonitoringInstanceSparklinesRepository{db: fakeSparklineQueryer{rows: []fakeSparklineRow{
		{
			monitoringInstanceID: "mi_001",
			observedAt:           since.Add(10 * time.Minute),
			values:               [19]float64{0, 0, 0, 0, 1},
			cpuRatesValid:        new(false),
		},
		{
			monitoringInstanceID: "mi_001",
			observedAt:           since.Add(20 * time.Minute),
			values:               [19]float64{40, 0, 0, 0, 3},
			cpuRatesValid:        new(true),
		},
		{
			monitoringInstanceID: "mi_001",
			observedAt:           since.Add(30 * time.Minute),
			values:               [19]float64{20, 0, 0, 0, 5},
		},
	}}}).GetMonitoringInstanceSparklines(context.Background(), []string{"cpu_usage_pct", "mem_used_pct"}, since, 1)
	if err != nil {
		t.Fatalf("GetMonitoringInstanceSparklines() error = %v", err)
	}
	cpu := result["mi_001"]["cpu_usage_pct"][0]
	if cpu == nil || *cpu != 30 {
		t.Fatalf("CPU sparkline = %#v, want average 30 from usable rows", cpu)
	}
	memory := result["mi_001"]["mem_used_pct"][0]
	if memory == nil || *memory != 3 {
		t.Fatalf("memory sparkline = %#v, want average 3 from all rows", memory)
	}
}

func TestMonitoringInstanceSparklinesNetworkScopes(t *testing.T) {
	t.Parallel()

	valid, invalid := true, false
	uplink, legacy := true, false
	since := time.Now().UTC().Add(-time.Hour)
	tests := []struct {
		name string
		rows []fakeSparklineRow
		want *float64
	}{
		{"legacy average", []fakeSparklineRow{{networkRatesValid: &valid, networkUplink: &legacy, values: [19]float64{11: 10}}, {networkRatesValid: &valid, networkUplink: &legacy, values: [19]float64{11: 30}}}, new(float64(20))},
		{"uplink average", []fakeSparklineRow{{networkRatesValid: &valid, networkUplink: &uplink, values: [19]float64{11: 10}}, {networkRatesValid: &valid, networkUplink: &uplink, values: [19]float64{11: 30}}}, new(float64(20))},
		{"mixed scopes", []fakeSparklineRow{{networkRatesValid: &valid, networkUplink: &uplink, values: [19]float64{11: 10}}, {networkRatesValid: &valid, networkUplink: &legacy, values: [19]float64{11: 30}}}, nil},
		{"invalid other scope", []fakeSparklineRow{{networkRatesValid: &valid, networkUplink: &uplink, values: [19]float64{11: 10}}, {networkRatesValid: &invalid, networkUplink: &legacy, values: [19]float64{11: 30}}}, new(float64(10))},
		{"missing validity", []fakeSparklineRow{{networkUplink: &legacy, values: [19]float64{11: 30}}}, nil},
		{"valid zero", []fakeSparklineRow{{networkRatesValid: &valid, networkUplink: &legacy}}, new(float64(0))},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for index := range test.rows {
				test.rows[index].monitoringInstanceID = "mi_001"
				test.rows[index].observedAt = since.Add(time.Minute)
				test.rows[index].values[4] = 42
			}
			result, err := (&PostgresMonitoringInstanceSparklinesRepository{db: fakeSparklineQueryer{rows: test.rows}}).
				GetMonitoringInstanceSparklines(context.Background(), []string{"net_in_bytes_per_sec", "mem_used_pct"}, since, 1)
			if err != nil {
				t.Fatal(err)
			}
			got := result["mi_001"]["net_in_bytes_per_sec"][0]
			if (got == nil) != (test.want == nil) || got != nil && *got != *test.want {
				t.Errorf("network bucket = %v, want %v", got, test.want)
			}
			if memory := result["mi_001"]["mem_used_pct"][0]; memory == nil || *memory != 42 {
				t.Errorf("memory bucket = %v, want 42", memory)
			}
		})
	}
}

func TestMonitoringInstanceSparklinesBreakAtAdjacentNetworkScopeChanges(t *testing.T) {
	t.Parallel()

	valid, uplink, legacy := true, true, false
	since := time.Now().UTC().Add(-9 * time.Hour)
	var rows []fakeSparklineRow
	add := func(bucket int, scope *bool, value float64) {
		rows = append(rows, fakeSparklineRow{
			monitoringInstanceID: "mi_001",
			observedAt:           since.Add(time.Duration(bucket)*time.Hour + 30*time.Minute),
			values:               [19]float64{4: 42, 11: value, 12: value},
			networkRatesValid:    &valid,
			networkUplink:        scope,
		})
	}
	add(0, &legacy, 10)
	add(1, &uplink, 20)
	add(2, &uplink, 0)
	// Bucket 3 is empty, so bucket 4 need not break at its scope change.
	add(4, &legacy, 40)
	add(5, &legacy, 50)
	add(5, &uplink, 50)
	// The mixed bucket 5 already breaks the line before bucket 6.
	add(6, &uplink, 60)
	add(7, &legacy, 70)
	add(8, &legacy, 80)

	result, err := (&PostgresMonitoringInstanceSparklinesRepository{db: fakeSparklineQueryer{rows: rows}}).
		GetMonitoringInstanceSparklines(context.Background(), []string{"net_in_bytes_per_sec", "net_out_bytes_per_sec", "mem_used_pct"}, since, 9)
	if err != nil {
		t.Fatal(err)
	}
	want := []*float64{new(float64(10)), nil, new(float64(0)), nil, new(float64(40)), nil, new(float64(60)), nil, new(float64(80))}
	for _, metric := range []string{"net_in_bytes_per_sec", "net_out_bytes_per_sec"} {
		got := result["mi_001"][metric]
		if len(got) != len(want) {
			t.Fatalf("%s bucket count = %d, want %d", metric, len(got), len(want))
		}
		for i := range want {
			if (got[i] == nil) != (want[i] == nil) || got[i] != nil && *got[i] != *want[i] {
				t.Errorf("%s bucket %d = %v, want %v", metric, i, got[i], want[i])
			}
		}
	}
	for _, i := range []int{0, 1, 2, 4, 5, 6, 7, 8} {
		if memory := result["mi_001"]["mem_used_pct"][i]; memory == nil || *memory != 42 {
			t.Errorf("memory bucket %d = %v, want 42", i, memory)
		}
	}
}
