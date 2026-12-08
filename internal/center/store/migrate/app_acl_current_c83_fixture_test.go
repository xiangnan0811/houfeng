package migrate

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Compile the released C83 endpoint with the same predecessor definitions it
// had before C84 was registered. The source and privilege goldens stay fixed.
func historicalC83Transitions() []appACLCurrentTransitionDefinition {
	definitions := cloneAppACLCurrentTransitionDefinitions(appACLCurrentTransitionDefinitions[:len(appACLCurrentTransitionDefinitions)-1])
	for i := range definitions {
		definitions[i].successorMigrations = definitions[i].successorMigrations[:len(definitions[i].successorMigrations)-1]
	}
	return definitions
}

func convergeHistoricalC83(ctx context.Context, db *pgxpool.Pool, fixture exactAppACLCurrentSuccessorPostgresFixture, c83 appACLCurrentReleasedPostgresProfileData) (AppACLManifestPersistedV1, error) {
	deps := defaultAppACLCurrentConvergenceDependencies()
	deps.transitionDefinitions = historicalC83Transitions()
	return convergeAppACLCurrentWithDependencies(ctx, db.BeginTx, fixture.runtimeRole, fixture.adminRole, fixture.deletionWorkerRole, c83.fs, c83.fragments, deps)
}

func admitHistoricalC83(ctx context.Context, db *pgxpool.Pool, c83 appACLCurrentReleasedPostgresProfileData, subject AppACLSubject) error {
	deps := defaultAppACLCurrentAdmissionDependencies(db)
	deps.transitionDefinitions = historicalC83Transitions()
	return admitAppACLCurrentWithDependencies(ctx, c83.fs, c83.fragments, deps, subject)
}
