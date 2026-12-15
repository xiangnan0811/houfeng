//go:build linux

package composerecovery

import (
	"testing"

	"houfeng/internal/center/sourceretirement"
)

func TestSourceRestoreLegacyInventory(t *testing.T) {
	for _, test := range []struct {
		name      string
		inventory sourceretirement.RecoveryInventory
		reject    bool
	}{
		{"empty", sourceretirement.RecoveryInventory{}, false},
		{"same deployment record history", sourceretirement.RecoveryInventory{LegacyDeployments: map[string]struct{}{"deployment": {}}}, true},
		{"same deployment source history", sourceretirement.RecoveryInventory{LegacyDeployments: map[string]struct{}{"deployment": {}}, LegacyBlockers: []sourceretirement.LegacyBlocker{{}}}, true},
		{"other deployment record history", sourceretirement.RecoveryInventory{LegacyDeployments: map[string]struct{}{"other": {}}}, false},
		{"other deployment locatable source history", sourceretirement.RecoveryInventory{LegacyDeployments: map[string]struct{}{"other": {}}, LegacyBlockers: []sourceretirement.LegacyBlocker{{}}}, false},
		{"unlocatable source obligation", sourceretirement.RecoveryInventory{LegacyBlockers: []sourceretirement.LegacyBlocker{{Unlocatable: true}}}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := sourceRestoreCheckLegacyInventory(test.inventory, "deployment")
			if (err != nil) != test.reject {
				t.Fatalf("error = %v; want rejected = %v", err, test.reject)
			}
		})
	}
}
