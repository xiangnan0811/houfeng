package store

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jackc/pgx/v5"

	centersettings "houfeng/internal/center/settings"
)

func TestSettingsTriggerPersistenceAndStrictReaders(t *testing.T) {
	defaults := centersettings.DefaultIncidentTriggers()
	custom := defaults
	custom.Resource.SwapEnabled = false
	custom.HostTrend.Ratio = 2.5

	for _, tc := range []struct {
		name       string
		triggers   *centersettings.IncidentTriggers
		wantStored bool
		want       centersettings.IncidentTriggers
	}{
		{"legacy default", nil, false, defaults},
		{"explicit reset", &defaults, false, defaults},
		{"custom", &custom, true, custom},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := centersettings.FreshInstallDefaults()
			settings.IncidentDefaults.Triggers = tc.triggers
			normalized, err := centersettings.Validate(settings)
			if err != nil {
				t.Fatal(err)
			}
			args, err := settingsWriteArgs(normalized)
			if err != nil {
				t.Fatal(err)
			}
			raw := args[9].([]byte)
			var document map[string]json.RawMessage
			if err := json.Unmarshal(raw, &document); err != nil {
				t.Fatal(err)
			}
			if _, ok := document["triggers"]; ok != tc.wantStored {
				t.Fatalf("stored triggers presence = %t, want %t: %s", ok, tc.wantStored, raw)
			}
			if tc.wantStored {
				var groups map[string]json.RawMessage
				var resource map[string]json.RawMessage
				if err := json.Unmarshal(document["triggers"], &groups); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(groups["resource"], &resource); err != nil {
					t.Fatal(err)
				}
				if string(resource["swap_enabled"]) != "false" {
					t.Fatalf("explicit false was not stored: %s", groups["resource"])
				}
				var decoded centersettings.IncidentTriggers
				if err := decodeSettingsJSON(document["triggers"], &decoded); err != nil || decoded != tc.want {
					t.Fatalf("stored triggers = %#v, err=%v", decoded, err)
				}
			}

			repo := &PostgresSettingsRepository{db: fakeSettingsQueryer{queryRow: func(context.Context, string, ...any) pgx.Row {
				return fakeSettingsRow{scan: func(dest ...any) error {
					*(dest[0].(*[]byte)) = raw
					*(dest[1].(*bool)) = false
					return nil
				}}
			}}}
			got, exists, err := repo.GetEffectiveIncidentDefaults(context.Background())
			if err != nil || !exists || got.EffectiveTriggers() != tc.want {
				t.Fatalf("incident reader = %#v, exists=%t, err=%v", got, exists, err)
			}
			plan, err := resolveAgentPlanSettings(true, nil, settings.HostSampleFrequencyTier, args[10].([]byte), args[13].([]byte), args[8].([]byte), raw)
			if err != nil || plan.IncidentDefaults.EffectiveTriggers() != tc.want {
				t.Fatalf("sync plan reader = %#v, err=%v", plan.IncidentDefaults, err)
			}
		})
	}
}
