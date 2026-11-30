package store

import (
	"context"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

type targetSparklineTestRow struct {
	targetID   string
	observedAt time.Time
	latency    float64
}

type targetSparklineTestQueryer struct {
	rows []targetSparklineTestRow
}

func (q targetSparklineTestQueryer) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return &targetSparklineTestRows{rows: q.rows}, nil
}

type targetSparklineTestRows struct {
	pgx.Rows
	rows  []targetSparklineTestRow
	index int
}

func (r *targetSparklineTestRows) Close()     {}
func (r *targetSparklineTestRows) Err() error { return nil }
func (r *targetSparklineTestRows) Next() bool {
	if r.index >= len(r.rows) {
		return false
	}
	r.index++
	return true
}
func (r *targetSparklineTestRows) Scan(dest ...any) error {
	row := r.rows[r.index-1]
	*dest[0].(*string) = row.targetID
	*dest[1].(*time.Time) = row.observedAt
	*dest[2].(*float64) = row.latency
	return nil
}

func TestTargetSparklinesBucketPresence(t *testing.T) {
	since := time.Now().Add(-4 * time.Hour)
	repo := &PostgresTargetSparklinesRepository{db: targetSparklineTestQueryer{rows: []targetSparklineTestRow{
		{"tg_001", since.Add(10 * time.Minute), 10},
		{"tg_001", since.Add(20 * time.Minute), 30},
		{"tg_001", since.Add(90 * time.Minute), math.NaN()},
		{"tg_001", since.Add(150 * time.Minute), 0},
		{"tg_001", since.Add(210 * time.Minute), math.Inf(1)},
	}}}
	result, err := repo.GetTargetSparklines(context.Background(), []string{"latency"}, since, 4)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := result.Targets["tg_001"]["latency"], []float64{20, 0, 0, 0}; !reflect.DeepEqual(got, want) {
		t.Fatalf("latency = %v, want %v", got, want)
	}
	if got, want := result.BucketPresence["tg_001"]["latency"], []bool{true, false, true, false}; !reflect.DeepEqual(got, want) {
		t.Fatalf("presence = %v, want %v", got, want)
	}
}

func TestTargetSparklinesEmpty(t *testing.T) {
	repo := &PostgresTargetSparklinesRepository{db: targetSparklineTestQueryer{}}
	result, err := repo.GetTargetSparklines(context.Background(), []string{"latency"}, time.Now().Add(-time.Hour), 4)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Targets) != 0 || len(result.BucketPresence) != 0 {
		t.Fatalf("empty result = %#v", result)
	}
}
