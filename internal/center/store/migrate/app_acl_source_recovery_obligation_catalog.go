package migrate

import (
	"fmt"
	"strings"

	"houfeng/db/migrations"
)

// Derive both changed bodies from the frozen 0081/0083 sources and the exact
// 0085 replacement literals, never from the observed PostgreSQL catalog.
func sourceRecoveryObligationReplacementHashes() (string, string, error) {
	c81, err := composeMembershipMigrationText(recordDeletionSuccessorMigration)
	if err != nil {
		return "", "", err
	}
	c83, err := composeMembershipMigrationText(composeLocalRestoreMigration)
	if err != nil {
		return "", "", err
	}
	c85Bytes, err := migrations.SourceRecoveryFS.ReadFile(protectedComposeRecoveryMigrationPath)
	if err != nil {
		return "", "", err
	}
	c85 := string(c85Bytes)
	gc, err := composeMembershipSQLBody(c81, "record_platform_internal.local_blob_gc_snapshot")
	if err != nil {
		return "", "", err
	}
	gc, err = sourceRecoveryApplyNamedReplacement(gc, c83, "record_platform_internal.local_blob_gc_snapshot(text)")
	if err != nil {
		return "", "", err
	}
	gc, err = sourceRecoveryApplyNamedReplacement(gc, c85, "record_platform_internal.local_blob_gc_snapshot(text)")
	if err != nil {
		return "", "", err
	}
	restore, err := composeMembershipSQLBody(c83, "record_platform_internal.local_blob_restore_matches")
	if err != nil {
		return "", "", err
	}
	restore, err = sourceRecoveryApplyNamedReplacement(restore, c85, "record_platform_internal.local_blob_restore_matches(uuid,uuid,text)")
	if err != nil {
		return "", "", err
	}
	return composeMembershipBodyHash(gc), composeMembershipBodyHash(restore), nil
}

func sourceRecoveryApplyNamedReplacement(body, sql, identity string) (string, error) {
	marker := "definition:=pg_get_functiondef('" + identity + "'::regprocedure);"
	i := strings.Index(sql, marker)
	if i < 0 {
		return "", fmt.Errorf("source recovery replacement for %s is missing", identity)
	}
	rest := sql[i+len(marker):]
	const replace = "changed:=replace(definition,"
	i = strings.Index(rest, replace)
	if i < 0 {
		return "", fmt.Errorf("source recovery replacement for %s has no expression", identity)
	}
	old, rest, err := composeMembershipReplacementLiteral(rest[i+len(replace):])
	if err != nil {
		return "", err
	}
	rest = strings.TrimLeft(rest, " \t\r\n")
	if !strings.HasPrefix(rest, ",") {
		return "", fmt.Errorf("source recovery replacement for %s has no separator", identity)
	}
	next, _, err := composeMembershipReplacementLiteral(rest[1:])
	if err != nil {
		return "", err
	}
	if strings.Count(body, old) != 1 {
		return "", fmt.Errorf("source recovery replacement for %s has a different predecessor", identity)
	}
	return strings.Replace(body, old, next, 1), nil
}
