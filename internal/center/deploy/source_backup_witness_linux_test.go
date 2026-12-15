//go:build linux

package deploy

import (
	"errors"
	"testing"

	"houfeng/internal/center/sourceretirement"
)

func TestSourceBackupFinalWitnessBlockers(t *testing.T) {
	for _, test := range []struct {
		name      string
		purpose   string
		inventory sourceretirement.RecoveryInventory
		reject    bool
	}{
		{"final without blockers", "final_transfer", sourceretirement.RecoveryInventory{}, false},
		{"final with same deployment record history", "final_transfer", sourceretirement.RecoveryInventory{LegacyDeployments: map[string]struct{}{"deployment": {}}}, true},
		{"final with same deployment source history", "final_transfer", sourceretirement.RecoveryInventory{LegacyDeployments: map[string]struct{}{"deployment": {}}, LegacyBlockers: []sourceretirement.LegacyBlocker{{}}}, true},
		{"final with another deployment history", "final_transfer", sourceretirement.RecoveryInventory{LegacyDeployments: map[string]struct{}{"other": {}}}, false},
		{"final with locatable blocker", "final_transfer", sourceretirement.RecoveryInventory{LegacyBlockers: []sourceretirement.LegacyBlocker{{}}}, false},
		{"final with unlocatable blocker", "final_transfer", sourceretirement.RecoveryInventory{LegacyBlockers: []sourceretirement.LegacyBlocker{{Unlocatable: true}}}, true},
		{"backup rejects same deployment history", "backup", sourceretirement.RecoveryInventory{LegacyDeployments: map[string]struct{}{"deployment": {}}}, true},
		{"backup permits another deployment history", "backup", sourceretirement.RecoveryInventory{LegacyDeployments: map[string]struct{}{"other": {}}}, false},
		{"backup permits unrelated unlocatable blocker", "backup", sourceretirement.RecoveryInventory{LegacyBlockers: []sourceretirement.LegacyBlocker{{Unlocatable: true}}}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := sourceBackupCheckWitnessBlockers(test.purpose, "deployment", test.inventory)
			if errors.Is(err, ErrSourceBackupEligibilityBlocked) != test.reject || err != nil && !errors.Is(err, ErrSourceBackupEligibilityBlocked) {
				t.Fatalf("error = %v; want blocked = %v", err, test.reject)
			}
		})
	}
}
