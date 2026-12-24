package migrate

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5"
	"houfeng/internal/center/platformmigrate"
)

func TestPostgresIntegrationOrdinaryComposeC91ColdUpgrade(t *testing.T) {
	for _, start := range []string{"C84", "C85", "C87", "C88", "C89", "C90"} {
		t.Run(start, func(t *testing.T) {
			ctx := context.Background()
			fixture := newExactAppACLCurrentSuccessorPostgresFixture(t, ctx)
			db := fixture.openRolePool(t, ctx, fixture.migratorRole)
			roles := platformmigrate.AppRoleSetV2{CenterRuntime: fixture.runtimeRole, PlatformAdmin: fixture.adminRole, DeletionWorker: fixture.deletionWorkerRole, Migrator: fixture.migratorRole}
			activationValue, activation, rotation, _ := composeMembershipFixture(t)
			var predecessor AppACLManifestPersistedV1
			var receipt []byte
			var err error
			switch start {
			case "C84":
				predecessor, err = ConvergeAppACLCurrent(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker)
				if err == nil {
					receipt, err = ProjectComposeMembershipV2(ctx, db, roles, activation, rotation)
				}
			case "C85":
				predecessor, err = ConvergeOrdinaryComposeC85(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, [32]byte{})
				if err == nil {
					receipt, err = ProjectOrdinaryComposeC85MembershipV2(ctx, db, roles, activation, rotation, nil)
				}
			case "C87":
				predecessor, err = ConvergeOrdinaryComposeC87(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, [32]byte{})
				if err == nil {
					receipt, err = ProjectOrdinaryComposeC87MembershipV2(ctx, db, roles, activation, rotation, nil)
				}
			case "C88":
				predecessor, err = ConvergeOrdinaryComposeC88(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, [32]byte{})
				if err == nil {
					receipt, err = ProjectOrdinaryComposeC88MembershipV2(ctx, db, roles, activation, rotation, nil)
				}
			case "C89":
				predecessor, err = ConvergeOrdinaryComposeC89(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, [32]byte{})
				if err == nil {
					receipt, err = ProjectOrdinaryComposeC89MembershipV2(ctx, db, roles, activation, rotation, nil)
				}
			case "C90":
				predecessor, err = ConvergeOrdinaryComposeC90(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, [32]byte{})
				if err == nil {
					_, _, input := appACLCurrentPostgresContract(t, fixture.asConvergenceFixture(), ordinaryComposeC90MigrationFS{}, ordinaryComposeC90Fragments())
					actual := readAppACLCurrentPostgresDurableSnapshot(t, ctx, db, input)
					file, openErr := os.Open("testdata/app_acl_current_c90_catalog.json.gz")
					if openErr != nil {
						t.Fatal(openErr)
					}
					compressed, openErr := gzip.NewReader(file)
					if openErr != nil {
						t.Fatal(openErr)
					}
					captured, readErr := io.ReadAll(compressed)
					compressed.Close()
					file.Close()
					if readErr != nil || len(captured) != 500665 || fmt.Sprintf("%x", sha256.Sum256(captured)) != "c75f4a03a69bd1c297c79182be96643dada18c856fc122104ac5d846c6fa740e" {
						t.Fatalf("independent C90 catalog fixture differs: %v", readErr)
					}
					var oracle AppACLEffectiveCatalogSnapshotR1
					if err := json.Unmarshal(captured, &oracle); err != nil {
						t.Fatal(err)
					}
					if !reflect.DeepEqual(actual.Catalog, oracle) {
						t.Fatal("C90 catalog differs from independent PostgreSQL capture")
					}
					receipt, err = ProjectOrdinaryComposeC90MembershipV2(ctx, db, roles, activation, rotation, nil)
				}
			}
			if err != nil {
				t.Fatalf("predecessor: %v", err)
			}
			center, processor := birthLaunchFixturePair(activationValue.DeploymentID, activationValue.ActivationBundleDigest, nil)
			revision := birthLaunchStage(t, ctx, db, fixture.asConvergenceFixture(), birthLaunchEncode(t, center), birthLaunchEncode(t, processor), 0)
			birthLaunchOpen(t, ctx, db, revision)
			if _, err := ConvergeOrdinaryComposeC91(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, predecessor.ManifestDigest); err == nil {
				t.Fatal("accepted open predecessor")
			}
			birthLaunchClose(t, ctx, db, revision)
			wrong := predecessor.ManifestDigest
			wrong[0] ^= 1
			if _, err := ConvergeOrdinaryComposeC91(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, wrong); err == nil {
				t.Fatal("accepted wrong predecessor")
			}
			if start == "C90" {
				_, _, input := appACLCurrentPostgresContract(t, fixture.asConvergenceFixture(), ordinaryComposeC90MigrationFS{}, ordinaryComposeC90Fragments())
				before := readAppACLCurrentPostgresDurableSnapshot(t, ctx, db, input)
				for _, cut := range []string{"ddl", "dcl", "manifest"} {
					fault := errors.New("after " + cut)
					deps := defaultAppACLCurrentConvergenceDependencies()
					deps.ordinaryC91 = true
					deps.ordinaryPredecessor = &predecessor.ManifestDigest
					switch cut {
					case "ddl":
						apply := deps.applyPending
						deps.applyPending = func(ctx context.Context, tx pgx.Tx, sources migrationSourceSnapshot, applied []MigrationChecksumEntry) error {
							if err := apply(ctx, tx, sources, applied); err != nil {
								return err
							}
							return fault
						}
					case "dcl":
						apply := deps.applyDCL
						deps.applyDCL = func(ctx context.Context, tx pgx.Tx, contract appACLEffectiveCatalogContract) error {
							if err := apply(ctx, tx, contract); err != nil {
								return err
							}
							return fault
						}
					case "manifest":
						insert := deps.insertSuccessor
						deps.insertSuccessor = func(ctx context.Context, tx pgx.Tx, previous AppACLManifestPersistedV1, migrationsBody, privilegesBody []byte) (AppACLManifestPersistedV1, error) {
							manifest, err := insert(ctx, tx, previous, migrationsBody, privilegesBody)
							if err != nil {
								return manifest, err
							}
							return manifest, fault
						}
					}
					_, err := convergeAppACLCurrentWithDependencies(ctx, db.BeginTx, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, ordinaryComposeC91MigrationFS{}, ordinaryComposeC91Fragments(), deps)
					if !errors.Is(err, fault) {
						t.Fatalf("%s failure: %v", cut, err)
					}
					if actual := readAppACLCurrentPostgresDurableSnapshot(t, ctx, db, input); !reflect.DeepEqual(actual, before) {
						t.Fatalf("%s changed predecessor", cut)
					}
					var absent bool
					if err := db.QueryRow(ctx, `select pg_catalog.to_regclass('public.telemetry_windows') is null`).Scan(&absent); err != nil || !absent {
						t.Fatalf("%s left telemetry table: %v", cut, err)
					}
				}
			}
			read, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
			if err != nil {
				t.Fatal(err)
			}
			snapshot, err := ReadOrdinaryComposeC91SnapshotInTransaction(ctx, read)
			if err != nil || snapshot.LegacyC84 != (start == "C84") || snapshot.LegacyC85 != (start == "C85") || snapshot.LegacyC87 != (start == "C87") || snapshot.LegacyC88 != (start == "C88") || snapshot.LegacyC89 != (start == "C89") || snapshot.LegacyC90 != (start == "C90") {
				t.Fatalf("snapshot: %+v %v", snapshot, err)
			}
			if err := read.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			current, err := ConvergeOrdinaryComposeC91(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, predecessor.ManifestDigest)
			if err != nil || current.PreviousManifestDigest != predecessor.ManifestDigest {
				t.Fatalf("upgrade: %v", err)
			}
			if _, err := ProjectOrdinaryComposeC91MembershipV2(ctx, db, roles, activation, rotation, &wrong); err == nil {
				t.Fatal("accepted wrong projection pin")
			}
			got, err := ProjectOrdinaryComposeC91MembershipV2(ctx, db, roles, activation, rotation, &predecessor.ManifestDigest)
			if err != nil || !bytes.Equal(got, receipt) {
				t.Fatalf("projection: %v", err)
			}
			got, err = ProjectOrdinaryComposeC91MembershipV2(ctx, db, roles, activation, rotation, &predecessor.ManifestDigest)
			if err != nil || !bytes.Equal(got, receipt) {
				t.Fatalf("projection replay: %v", err)
			}
			runtime := fixture.openRolePool(t, ctx, roles.CenterRuntime)
			if err := AdmitOrdinaryComposeC91Runtime(ctx, runtime); err != nil {
				t.Fatalf("runtime admission: %v", err)
			}
		})
	}
}
