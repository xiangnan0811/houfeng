package handlers_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"houfeng/internal/center/http/handlers"
	"houfeng/internal/center/store"
)

type fakeTargetSparklinesRepository struct {
	result store.TargetSparklines
	err    error
}

func (f *fakeTargetSparklinesRepository) GetTargetSparklines(_ context.Context, _ []string, _ time.Time, _ int) (store.TargetSparklines, error) {
	if f.err != nil {
		return store.TargetSparklines{}, f.err
	}
	return f.result, nil
}

func TestTargetSparklinesHandlerBasic(t *testing.T) {
	repo := &fakeTargetSparklinesRepository{
		result: store.TargetSparklines{
			Targets: map[string]map[string][]float64{
				"tg_001": {"latency": {20, 0, 0, 0}},
			},
			BucketPresence: map[string]map[string][]bool{
				"tg_001": {"latency": {true, false, true, false}},
			},
		},
	}

	handler := handlers.TargetSparklines(repo)
	req := httptest.NewRequest(http.MethodGet,
		"/api/targets/sparklines?metrics=latency&window=24h&downsample=4", nil)
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusOK, recorder.Body.String())
	}

	var body struct {
		Targets        map[string]map[string][]float64 `json:"targets"`
		BucketPresence map[string]map[string][]bool    `json:"bucket_presence"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}

	if got, want := body.Targets["tg_001"]["latency"], []float64{20, 0, 0, 0}; !reflect.DeepEqual(got, want) {
		t.Fatalf("latency = %v, want %v", got, want)
	}
	if got, want := body.BucketPresence["tg_001"]["latency"], []bool{true, false, true, false}; !reflect.DeepEqual(got, want) {
		t.Fatalf("bucket presence = %v, want %v", got, want)
	}
}

func TestTargetSparklinesHandlerEmpty(t *testing.T) {
	repo := &fakeTargetSparklinesRepository{}

	handler := handlers.TargetSparklines(repo)
	req := httptest.NewRequest(http.MethodGet,
		"/api/targets/sparklines?metrics=latency&window=24h&downsample=24", nil)
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusOK, recorder.Body.String())
	}

	if got := strings.TrimSpace(recorder.Body.String()); got != `{"targets":{}}` {
		t.Fatalf("response = %s, want empty targets object", got)
	}
}

func TestTargetSparklinesHandlerInvalidMetrics(t *testing.T) {
	repo := &fakeTargetSparklinesRepository{}

	tests := []struct {
		name    string
		metrics string
		wantErr string
	}{
		{
			name:    "empty metrics",
			metrics: "",
			wantErr: "metrics required",
		},
		{
			name:    "unknown metric",
			metrics: "latency,invalid_metric",
			wantErr: "unknown metric: invalid_metric",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			handler := handlers.TargetSparklines(repo)
			qs := "/api/targets/sparklines?window=24h&downsample=24"
			if tc.metrics != "" {
				qs += "&metrics=" + tc.metrics
			}
			req := httptest.NewRequest(http.MethodGet, qs, nil)
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, req)

			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusBadRequest, recorder.Body.String())
			}
			if !strings.Contains(recorder.Body.String(), tc.wantErr) {
				t.Fatalf("error message should contain %q, got: %s", tc.wantErr, recorder.Body.String())
			}
		})
	}
}
