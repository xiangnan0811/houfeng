//go:build linux

package deploy

import (
	"context"
	"testing"
)

func TestOrdinarySuccessorStorageChecksCurrentWorkerAndPredecessors(t *testing.T) {
	value := func(s string) *string { return &s }
	for _, backend := range []string{"local", "s3"} {
		for _, scenario := range []string{"matching worker", "new worker", "center changed", "processor changed", "worker changed", "target worker changed"} {
			t.Run(backend+"/"+scenario, func(t *testing.T) {
				makeRecipe := func() ordinaryNamespaceRecipe {
					recipe := ordinaryNamespaceRecipe{Environment: map[string]*string{"HOUFENG_ATTACHMENT_BLOB_BACKEND": value(backend)}}
					if backend == "local" {
						recipe.Environment["HOUFENG_ATTACHMENT_BLOB_ROOT"] = value(composeNamespaceRoot)
						recipe.Volumes = []ordinaryRecipeVolume{{Type: "bind", Source: "/srv/attachments", Target: composeNamespaceRoot}}
					} else {
						recipe.Environment["HOUFENG_ATTACHMENT_S3_ENDPOINT"] = value("minio:9000")
						recipe.Environment["HOUFENG_ATTACHMENT_S3_BUCKET"] = value("records")
						recipe.Environment["HOUFENG_ATTACHMENT_S3_SECURE"] = value("false")
						recipe.Environment["HOUFENG_ATTACHMENT_S3_ACCESS_KEY_FILE"] = value(ordinaryS3SecretMount + "/access-key")
						recipe.Environment["HOUFENG_ATTACHMENT_S3_SECRET_KEY_FILE"] = value(ordinaryS3SecretMount + "/secret-key")
						recipe.Volumes = []ordinaryRecipeVolume{{Type: "bind", Source: "/srv/secrets/s3", Target: ordinaryS3SecretMount, ReadOnly: true}}
					}
					return recipe
				}
				services := ordinaryUpgradeServiceRecipes{Center: makeRecipe(), Processor: makeRecipe(), Worker: makeRecipe(), Namespace: makeRecipe()}
				if backend == "local" {
					services.Namespace.Volumes = append(services.Namespace.Volumes, ordinaryRecipeVolume{Type: "bind", Source: "/srv/identity", Target: composeNamespaceIdentityDir})
				}
				inventory := fenceJournal{Containers: []fenceContainer{{ID: "center", Service: "houfeng"}, {ID: "processor", Service: "houfeng-content-processor"}}}
				if scenario != "new worker" {
					inventory.Containers = append(inventory.Containers, fenceContainer{ID: "worker", Service: "houfeng-record-deletion-worker"})
				}
				observed := map[string]ordinaryNamespaceRecipe{"center": makeRecipe(), "processor": makeRecipe(), "worker": makeRecipe()}
				change := func(recipe ordinaryNamespaceRecipe) {
					if backend == "local" {
						recipe.Volumes[0].Source = "/srv/other-attachments"
					} else {
						recipe.Environment["HOUFENG_ATTACHMENT_S3_BUCKET"] = value("other")
					}
				}
				switch scenario {
				case "center changed":
					change(observed["center"])
				case "processor changed":
					change(observed["processor"])
				case "worker changed":
					change(observed["worker"])
				case "target worker changed":
					change(services.Worker)
				}
				read := func(_ context.Context, id string) (ordinaryNamespaceRecipe, error) {
					recipe, ok := observed[id]
					if !ok {
						return ordinaryNamespaceRecipe{}, errOrdinaryUpgrade
					}
					return recipe, nil
				}
				err := ordinaryVerifySuccessorStorageWithReader(context.Background(), inventory, services, read, true, false)
				if wantOK := scenario == "matching worker" || scenario == "new worker"; (err == nil) != wantOK {
					t.Fatalf("storage check error = %v, want success %t", err, wantOK)
				}
			})
		}
	}
}
