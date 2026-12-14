package migrate

import (
	"bytes"
	"io/fs"
	"testing"

	"houfeng/internal/center/platformmigrate"
)

func TestOrdinaryComposeC88PolicyPrivilegeIdentity(t *testing.T) {
	privilege := AppACLPrivilege{
		Subject: AppACLSubjectCenterRuntime, ObjectClass: AppACLObjectClassFunction,
		ObjectIdentity: "public.record_trash_policy(command jsonb)", Privilege: AppACLPrivilegeExecute,
	}
	body, err := CanonicalPrivilegeSetBodyV2(appACLCurrentTransitionBindingsV2, []AppACLPrivilege{privilege})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseCanonicalPrivilegeSetBodyV2(body)
	if err != nil || len(parsed.Privileges) != 1 || parsed.Privileges[0] != privilege {
		t.Fatalf("policy privilege round trip: %v", err)
	}
	if _, err := CanonicalPrivilegeSetBodyV1(appACLCurrentTransitionBindings, []AppACLPrivilege{privilege}); err == nil {
		t.Fatal("historical privilege grammar accepted C88 policy")
	}
	if _, err := ParseCanonicalPrivilegeSetBodyV1(rawCanonicalPrivilegeSetBody(appACLCurrentTransitionBindings, []AppACLPrivilege{privilege})); err == nil {
		t.Fatal("historical parser accepted C88 policy")
	}
	for _, identity := range []string{"public.record_trash_policy(jsonb)", "public.record_trash_policy(command text)", "public.other_policy(command jsonb)", "other.record_trash_policy(command jsonb)"} {
		invalid := privilege
		invalid.ObjectIdentity = identity
		if _, err := CanonicalPrivilegeSetBodyV2(appACLCurrentTransitionBindingsV2, []AppACLPrivilege{invalid}); err == nil {
			t.Fatalf("accepted policy identity %q", identity)
		}
	}
	object, err := appACLCurrentManagedObjectFromPrivilege(privilege)
	if err != nil || object.SchemaName != "public" || object.ObjectIdentity != "record_trash_policy(command jsonb)" {
		t.Fatalf("policy managed object: %#v: %v", object, err)
	}
	target, err := appACLConvergenceGrantTarget(privilege)
	if err != nil || target != `on function "public"."record_trash_policy"(command jsonb)` {
		t.Fatalf("policy grant target %q: %v", target, err)
	}
}

func TestOrdinaryComposeC88SourceAndShape(t *testing.T) {
	c87, err := compileAppACLCurrentSourceContract(ordinaryComposeC87MigrationFS{}, ordinaryComposeC87Fragments())
	if err != nil {
		t.Fatal(err)
	}
	c88, err := compileAppACLCurrentSourceContract(ordinaryComposeC88MigrationFS{}, ordinaryComposeC88Fragments())
	if err != nil {
		t.Fatal(err)
	}
	base, err := ordinaryComposeC88Base(c88)
	if err != nil || !bytes.Equal(base.sources.canonicalSet, c87.sources.canonicalSet) {
		t.Fatalf("C87 source changed: %v", err)
	}
	payload, err := fs.ReadFile(ordinaryComposeC88MigrationFS{}, ordinaryComposeC88Migration)
	if err != nil {
		t.Fatal(err)
	}
	want, err := ordinaryComposeC88Bytes()
	if err != nil || !bytes.Equal(payload, want) {
		t.Fatalf("policy source differs: %v", err)
	}
	privileges, err := appACLCurrentTransitionPrivilegeBody(c88)
	if err != nil {
		t.Fatal(err)
	}
	oldPrivileges, err := appACLCurrentTransitionPrivilegeBody(c87)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(oldPrivileges, privileges) {
		t.Fatal("policy runtime grants missing")
	}
	transitions, err := compileAppACLCurrentTransitions(c88, appACLCurrentTransitionDefinitions)
	if err != nil {
		t.Fatal(err)
	}
	old := appACLCurrentShapeManifest(t, 1, [32]byte{}, c87, oldPrivileges)
	current := appACLCurrentShapeManifest(t, 2, old.ManifestDigest, c88, privileges)
	for _, tc := range []struct {
		name      string
		applied   appACLCurrentSourceContract
		manifests []AppACLManifestPersistedV1
		want      appACLCurrentManifestShapeKind
	}{
		{"predecessor", c87, []AppACLManifestPersistedV1{old}, appACLCurrentManifestShapePredecessor},
		{"successor", c88, []AppACLManifestPersistedV1{old, current}, appACLCurrentManifestShapeSuccessor},
		{"missing successor ledger", c87, []AppACLManifestPersistedV1{old, current}, 0},
		{"genesis", c88, []AppACLManifestPersistedV1{appACLCurrentShapeManifest(t, 1, [32]byte{}, c88, privileges)}, appACLCurrentManifestShapeGenesis},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shape, err := appACLCurrentClassifyShape(t, c88, transitions, appACLCurrentShapeApplied(t, tc.applied), tc.manifests, "houfeng", appACLCurrentTransitionBindingsV2, privileges)
			if tc.want == 0 {
				if err == nil {
					t.Fatal("accepted invalid history")
				}
				return
			}
			if err != nil || shape.kind != tc.want {
				t.Fatalf("shape %#v: %v", shape, err)
			}
		})
	}
	roles := platformmigrate.AppRoleSetV2{CenterRuntime: appACLCurrentTransitionBindingsV2[0].CatalogRole, PlatformAdmin: appACLCurrentTransitionBindingsV2[1].CatalogRole, DeletionWorker: appACLCurrentTransitionBindingsV2[2].CatalogRole, Migrator: appACLCurrentTransitionMigrator}
	identity, err := CompileOrdinaryComposeC88SourceIdentity(appACLCurrentTransitionDatabase, roles)
	if err != nil || identity.SchemaVersion != 88 || !bytes.Equal(identity.CanonicalMigrationSet, c88.sources.canonicalSet) || !bytes.Equal(identity.CanonicalPrivilegeSet, privileges) {
		t.Fatalf("C88 identity differs: %v", err)
	}
}
