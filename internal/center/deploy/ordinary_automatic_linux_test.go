//go:build linux

package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func automaticTestContract(t *testing.T, version uint64, migration string) ([]byte, string) {
	t.Helper()
	contract := ordinaryTargetContract{Version: 1, NativeProtocolVersion: ordinaryNativeProtocolVersion, SchemaVersion: version, CanonicalMigrationSet: []byte(migration), CanonicalPrivilegeSet: []byte("privileges")}
	contract.SourceIdentitySHA256 = ordinaryContractDigest(contract.CanonicalMigrationSet, contract.CanonicalPrivilegeSet)
	body, err := json.Marshal(contract)
	if err != nil {
		t.Fatal(err)
	}
	return append(body, '\n'), contract.SourceIdentitySHA256
}

func TestOrdinaryReleaseMajor(t *testing.T) {
	for labels, want := range map[string]bool{
		"v1.46.3\nv1.47.0\n": true,
		"v1.46.3\nv2.0.0\n":  false,
		"\nv1.46.3\n":        false,
		"dev\nv1.46.3\n":     false,
	} {
		if ordinarySameReleaseMajor([]byte(labels)) != want {
			t.Errorf("unexpected recovery choice for %q", labels)
		}
	}
}

func TestOrdinaryAutomaticCompatibility(t *testing.T) {
	wire, identity := automaticTestContract(t, 91, "migration")
	oldWire, _ := automaticTestContract(t, 90, "migration")
	otherWire, otherIdentity := automaticTestContract(t, 91, "different")
	prior := ordinaryReadyPredecessor{link: ordinaryIntentLink{OperationID: "previous", IntentSHA256: strings.Repeat("a", 64)}, intent: ordinaryUpgradeIntent{Target: ordinaryTargetIntent{ContractWire: wire, C81Identity: identity}, Recipe: ordinaryComposeRecipe{Compose: ordinaryRecipeFile{Inode: 1}, Environment: ordinaryEnvironmentIdentity{Inode: 2}, ProxyName: "proxy", Proxy: ordinaryRecipeFile{Inode: 3}}}}
	captured := ordinaryUpgradeIntent{Previous: &prior.link, Target: ordinaryTargetIntent{ContractWire: wire, C81Identity: identity}, Predecessor: ordinaryPredecessorIntent{CatalogClass: ordinaryPredecessorC81}, Recipe: prior.intent.Recipe}
	cases := []struct {
		name   string
		change func(*ordinaryReadyPredecessor, *ordinaryUpgradeIntent)
		want   bool
	}{
		{"same current contract", func(*ordinaryReadyPredecessor, *ordinaryUpgradeIntent) {}, true},
		{"schema migration", func(_ *ordinaryReadyPredecessor, next *ordinaryUpgradeIntent) {
			next.Predecessor.CatalogClass = ordinaryPredecessorC90Exact
		}, false},
		{"old predecessor", func(p *ordinaryReadyPredecessor, _ *ordinaryUpgradeIntent) { p.intent.Target.ContractWire = oldWire }, false},
		{"changed migration identity", func(_ *ordinaryReadyPredecessor, next *ordinaryUpgradeIntent) {
			next.Target.ContractWire, next.Target.C81Identity = otherWire, otherIdentity
		}, false},
		{"changed compose topology", func(_ *ordinaryReadyPredecessor, next *ordinaryUpgradeIntent) { next.Recipe.Compose.SHA256 = "changed" }, false},
		{"new image and restaged identical assets", func(_ *ordinaryReadyPredecessor, next *ordinaryUpgradeIntent) {
			next.Recipe.Compose.Inode++
			next.Recipe.Environment = ordinaryEnvironmentIdentity{Inode: 12, SHA256: "new image"}
		}, true},
		{"changed continuity", func(_ *ordinaryReadyPredecessor, next *ordinaryUpgradeIntent) { next.ContinuityRoot = "/other" }, false},
		{"recovered boot", func(_ *ordinaryReadyPredecessor, next *ordinaryUpgradeIntent) {
			next.Request.AcceptRecoveredLocalBoot = true
		}, false},
		{"managed topology change", func(_ *ordinaryReadyPredecessor, next *ordinaryUpgradeIntent) {
			next.ManagedBoot = &ordinaryManagedBootBaseline{Root: "/other"}
		}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, next := prior, captured
			tc.change(&p, &next)
			if got := ordinaryAutomaticCompatible(&p, next); got != tc.want {
				t.Fatalf("compatible = %v, want %v", got, tc.want)
			}
		})
	}
	if ordinaryAutomaticCompatible(nil, captured) {
		t.Fatal("missing READY predecessor accepted")
	}
}

func TestOrdinaryAutomaticDoesNotFallbackOnOperationalError(t *testing.T) {
	failure := errors.New("backup access denied")
	err := ordinaryAutomaticSelect(context.Background(), nil, ordinaryUpgradeIntent{}, ordinaryAutomaticPin{err: failure})
	if !errors.Is(err, failure) || errors.Is(err, ErrOrdinaryColdRequired) {
		t.Fatalf("backup access failure was not propagated: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err = ordinaryAutomaticSelect(ctx, nil, ordinaryUpgradeIntent{}, ordinaryAutomaticPin{})
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrOrdinaryColdRequired) {
		t.Fatalf("cancellation was not propagated: %v", err)
	}
}

func TestOrdinaryAutomaticRefusalPreservesSentinel(t *testing.T) {
	err := ordinaryUpgradePhase("controller-lock", ordinaryUpgradePhase("automatic-selection", ErrOrdinaryColdRequired))
	if !errors.Is(err, ErrOrdinaryColdRequired) {
		t.Fatalf("cold refusal lost through phase wrapping: %v", err)
	}
	if errors.Is(ordinaryUpgradePhase("intent", errors.New("failure")), ErrOrdinaryColdRequired) {
		t.Fatal("ordinary failure became a cold refusal")
	}
}

func TestOrdinaryAutomaticReleaseOnlyBeforeIntent(t *testing.T) {
	work := ordinaryBootstrapFixture(t)
	request := ordinaryUpgradeRequest{Project: "fixture", OperationID: "automatic-pin", WorkingDirectory: work}
	backupRoot := work + ".backups"
	t.Cleanup(func() { _ = os.RemoveAll(backupRoot) })
	pinDir := filepath.Join(backupRoot, "upgrade-pins")
	if err := os.MkdirAll(pinDir, 0o700); err != nil {
		t.Fatal(err)
	}
	pinPath := filepath.Join(pinDir, request.OperationID+".json")
	putPin := func() {
		t.Helper()
		if err := os.WriteFile(pinPath, []byte("pin"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	putPin()
	err := ordinaryWithControllerLock(context.Background(), work, func() error {
		if err := ordinaryBootstrapGuard(work); err != nil {
			return err
		}
		if err := ordinaryPrepareControllerRoots(request, true); err != nil {
			return err
		}
		dirs, err := ordinaryOpenOperationDirectories(work, request.OperationID, true)
		if err != nil {
			return err
		}
		defer dirs.Close()
		if err := ordinaryAutomaticReleaseUnpublished(request); err != nil {
			return err
		}
		if _, err := os.Stat(pinPath); !os.IsNotExist(err) {
			t.Fatalf("unpublished pin retained: %v", err)
		}
		putPin()
		if err := ordinaryPublishOperationFile(dirs.dirs[len(dirs.dirs)-1].fd, "intent.json", []byte("published")); err != nil {
			return err
		}
		if err := ordinaryAutomaticReleaseUnpublished(request); err != nil {
			return err
		}
		if _, err := os.Stat(pinPath); err != nil {
			t.Fatalf("published pin released: %v", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestOrdinaryAutomaticMigrationRequiresColdCopy(t *testing.T) {
	if err := ordinaryAutomaticSelect(t.Context(), nil, ordinaryUpgradeIntent{}, ordinaryAutomaticPin{}); !errors.Is(err, ErrOrdinaryColdRequired) {
		t.Fatalf("unclassified predecessor must take a cold copy: %v", err)
	}
}
