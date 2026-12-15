package migrate

import (
	"bytes"
	"io/fs"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"houfeng/db/migrations"
)

func TestIPQualityHostAddressIdentityAppACLFragment(t *testing.T) {
	fragment := ipQualityHostAddressIdentityAppACLCurrentMigrationFragment()
	if fragment.Migration != "0068_normalize_ip_quality_host_address_identity.sql" {
		t.Fatalf("fragment migration = %q, want 0068", fragment.Migration)
	}
	wantObject := AppACLManagedObjectR1{
		ObjectClass:    AppACLObjectClassFunction,
		SchemaName:     "public",
		ObjectIdentity: "houfeng_parse_host_address(text)",
	}
	if !reflect.DeepEqual(fragment.Objects, []AppACLManagedObjectR1{wantObject}) {
		t.Fatalf("fragment managed objects = %#v, want %#v", fragment.Objects, []AppACLManagedObjectR1{wantObject})
	}
	wantPrivilege := AppACLPrivilege{
		Subject:        AppACLSubjectCenterRuntime,
		ObjectClass:    AppACLObjectClassFunction,
		ObjectIdentity: "public.houfeng_parse_host_address(text)",
		Privilege:      AppACLPrivilegeExecute,
	}
	if got := fragment.Privileges("houfeng"); !reflect.DeepEqual(got, []AppACLPrivilege{wantPrivilege}) {
		t.Fatalf("fragment privileges = %#v, want %#v", got, []AppACLPrivilege{wantPrivilege})
	}
	wantFunction := AppACLCurrentFunctionContract{
		SchemaName:      "public",
		Identity:        "houfeng_parse_host_address(text)",
		Kind:            "f",
		SecurityDefiner: false,
		Config:          []string{"search_path=pg_catalog"},
	}
	if !reflect.DeepEqual(fragment.Functions, []AppACLCurrentFunctionContract{wantFunction}) {
		t.Fatalf("fragment function hardening = %#v, want %#v", fragment.Functions, []AppACLCurrentFunctionContract{wantFunction})
	}
}
func TestAccessManagementAppACLFragmentHasExactRuntimeDelta(t *testing.T) {
	fragment := accessManagementAppACLCurrentMigrationFragment()
	if fragment.Migration != "0071_add_access_management.sql" {
		t.Fatalf("fragment migration = %q, want 0071", fragment.Migration)
	}
	if len(fragment.Objects) != 0 || len(fragment.Functions) != 0 {
		t.Fatalf("access-management fragment managed objects/functions = %#v/%#v, want none", fragment.Objects, fragment.Functions)
	}
	want := []AppACLPrivilege{
		{Subject: AppACLSubjectCenterRuntime, ObjectClass: AppACLObjectClassTable, SchemaName: "public", ObjectIdentity: "record_access_groups", Privilege: AppACLPrivilegeInsert},
		{Subject: AppACLSubjectCenterRuntime, ObjectClass: AppACLObjectClassTable, SchemaName: "public", ObjectIdentity: "record_access_groups", Privilege: AppACLPrivilegeUpdate},
		{Subject: AppACLSubjectCenterRuntime, ObjectClass: AppACLObjectClassTable, SchemaName: "public", ObjectIdentity: "record_access_group_members", Privilege: AppACLPrivilegeInsert},
		{Subject: AppACLSubjectCenterRuntime, ObjectClass: AppACLObjectClassTable, SchemaName: "public", ObjectIdentity: "record_access_group_members", Privilege: AppACLPrivilegeDelete},
	}
	if got := fragment.Privileges("houfeng"); !reflect.DeepEqual(got, want) {
		t.Fatalf("access-management fragment privileges = %#v, want exact four-tuple delta %#v", got, want)
	}
}
func TestSettingsDeploymentOverridesAppACLFragmentIsEmpty(t *testing.T) {
	fragment := settingsDeploymentOverridesAppACLCurrentMigrationFragment()
	if fragment.Migration != "0075_add_settings_deployment_overrides.sql" {
		t.Fatalf("fragment migration = %q, want 0075", fragment.Migration)
	}
	if len(fragment.Objects) != 0 || len(fragment.AuxiliaryPrivileges) != 0 || len(fragment.Functions) != 0 {
		t.Fatalf("settings-deployment-overrides fragment managed objects/auxiliary privileges/functions = %#v/%#v/%#v, want none", fragment.Objects, fragment.AuxiliaryPrivileges, fragment.Functions)
	}
	if got := fragment.Privileges("houfeng"); len(got) != 0 {
		t.Fatalf("settings-deployment-overrides fragment privileges = %#v, want empty", got)
	}
	if got := fragment.Privileges("other_database"); len(got) != 0 {
		t.Fatalf("settings-deployment-overrides fragment privileges for another database = %#v, want empty", got)
	}
}

func TestIPQualityAddressFamiliesAppACLFragment(t *testing.T) {
	fragment := ipQualityAddressFamiliesAppACLCurrentMigrationFragment()
	if fragment.Migration != "0076_ip_quality_address_families.sql" {
		t.Fatalf("fragment migration = %q, want 0076", fragment.Migration)
	}
	wantObject := AppACLManagedObjectR1{
		ObjectClass: AppACLObjectClassView, SchemaName: "public",
		ObjectIdentity: "ip_quality_vps_family_state",
	}
	if !reflect.DeepEqual(fragment.Objects, []AppACLManagedObjectR1{wantObject}) ||
		len(fragment.Functions) != 0 || len(fragment.AuxiliaryPrivileges) != 0 {
		t.Fatalf("0076 must manage only the family-state view: %#v", fragment)
	}
	want := []AppACLPrivilege{{
		Subject: AppACLSubjectCenterRuntime, ObjectClass: AppACLObjectClassView,
		SchemaName: "public", ObjectIdentity: "ip_quality_vps_family_state", Privilege: AppACLPrivilegeSelect,
	}}
	for _, database := range []string{"houfeng", "other_database"} {
		if got := fragment.Privileges(database); !reflect.DeepEqual(got, want) {
			t.Fatalf("0076 privileges = %#v, want only runtime SELECT", got)
		}
	}
}

func TestIPQualityProductAppACLFragment(t *testing.T) {
	fragment := ipQualityProductAppACLCurrentMigrationFragment()
	wantObjects := []AppACLManagedObjectR1{
		{ObjectClass: AppACLObjectClassTable, SchemaName: "public", ObjectIdentity: "ip_quality_intelligence"},
		{ObjectClass: AppACLObjectClassTable, SchemaName: "public", ObjectIdentity: "ip_quality_source_cache"},
	}
	if fragment.Migration != "0077_ip_quality_product.sql" ||
		!reflect.DeepEqual(fragment.Objects, wantObjects) ||
		len(fragment.Functions) != 0 || len(fragment.AuxiliaryPrivileges) != 0 {
		t.Fatalf("0077 must manage only the product tables: %#v", fragment)
	}
	for _, database := range []string{"houfeng", "other_database"} {
		got, err := canonicalPrivileges(fragment.Privileges(database))
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, appACLCurrentProductExpectedPrivileges()) {
			t.Fatalf("0077 privileges = %#v, want only seven runtime table grants", got)
		}
	}
}

func TestCompileAppACLHistoricalCatalogWithCurrentRoleBindings(t *testing.T) {
	current, err := compileAppACLCurrentSourceContract(migrations.FS, appACLCurrentMigrationFragments)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name       string
		profile    appACLCurrentProfileID
		migrations []byte
		privileges []byte
		bindings   []AppACLRoleBinding
	}{
		{"C80", appACLCurrentProfileP80, appACLCurrentC80MigrationGolden, appACLCurrentC80PrivilegeGolden, []AppACLRoleBinding{
			{Subject: AppACLSubjectCenterRuntime, CatalogRole: "houfeng_runtime"},
			{Subject: AppACLSubjectPlatformAdmin, CatalogRole: "houfeng_platform_admin"},
		}},
		{"C81", appACLCurrentProfileP81, appACLCurrentC81MigrationGolden, appACLCurrentC81PrivilegeGolden, []AppACLRoleBinding{
			{Subject: AppACLSubjectCenterRuntime, CatalogRole: "houfeng_runtime"},
			{Subject: AppACLSubjectPlatformAdmin, CatalogRole: "houfeng_platform_admin"},
			{Subject: AppACLSubjectRecordDeletionWorker, CatalogRole: "houfeng_record_deletion_worker"},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := appACLCurrentSourceAtProfile(t, current, tc.profile)
			if !bytes.Equal(source.sources.canonicalSet, tc.migrations) {
				t.Fatal("historical source does not match the frozen migration set")
			}
			catalog, err := compileAppACLCurrentCatalogContract(source, "houfeng", appACLCurrentTransitionBindingsV2, "houfeng_migrator")
			if err != nil {
				t.Fatal(err)
			}
			body, err := canonicalPrivilegeSetBodyForBindings(catalog.RoleBindings, catalog.Privileges)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(body, tc.privileges) {
				t.Fatal("historical catalog does not match the complete frozen privilege set")
			}
			if !reflect.DeepEqual(catalog.RoleBindings, tc.bindings) {
				t.Fatalf("historical role bindings = %#v, want %#v", catalog.RoleBindings, tc.bindings)
			}
			if tc.profile == appACLCurrentProfileP81 {
				if _, err := compileAppACLCurrentCatalogContract(source, "houfeng", appACLCurrentTransitionBindings, "houfeng_migrator"); err == nil {
					t.Fatal("C81 accepted a missing deletion-worker binding")
				}
			}
		})
	}
}

func TestCompileAppACLCurrentSourceContractRejectsMissingFutureFragment(t *testing.T) {
	fsys := appACLCurrentTestMigrationFS(t)
	fsys["0052_future.sql"] = &fstest.MapFile{Data: []byte("select 'future';")}

	_, err := compileAppACLCurrentSourceContract(fsys, nil)
	if err == nil || !strings.Contains(err.Error(), `migration "0052_future.sql" has no current APP ACL fragment`) {
		t.Fatalf("compileAppACLCurrentSourceContract() error = %v, want missing-fragment rejection", err)
	}
}

func TestCompileAppACLCurrentSourceContractAcceptsRegisteredFutureMigration(t *testing.T) {
	fsys := appACLCurrentTestMigrationFS(t)
	fsys["0052_future.sql"] = &fstest.MapFile{Data: []byte("select 'future';")}

	contract, err := compileAppACLCurrentSourceContract(fsys, []AppACLCurrentMigrationFragment{{
		Migration: "0052_future.sql",
		Privileges: func(string) []AppACLPrivilege {
			return nil
		},
	}})
	if err != nil {
		t.Fatalf("compileAppACLCurrentSourceContract() error = %v", err)
	}
	if got := contract.sources.names[len(contract.sources.names)-1]; got != "0052_future.sql" {
		t.Fatalf("last current migration = %q, want 0052_future.sql", got)
	}
}

func TestCompileAppACLCurrentSourceContractMaterializesPrivilegesOnce(t *testing.T) {
	newTable, _, privilege, _ := appACLCurrentCatalogTestExtension()
	futureFS := appACLCurrentTestMigrationFS(t)
	futureFS["0052_future.sql"] = &fstest.MapFile{Data: []byte("select 'future';")}
	callbackCalls := 0

	source, err := compileAppACLCurrentSourceContract(futureFS, []AppACLCurrentMigrationFragment{{
		Migration: "0052_future.sql",
		Objects:   []AppACLManagedObjectR1{newTable},
		Privileges: func(string) []AppACLPrivilege {
			callbackCalls++
			result := privilege
			if callbackCalls > 1 {
				result.ObjectIdentity = "stateful_unmanaged_table"
			}
			return []AppACLPrivilege{result}
		},
	}})
	if err != nil {
		t.Fatalf("compileAppACLCurrentSourceContract() error = %v", err)
	}
	if callbackCalls != 1 {
		t.Fatalf("source privilege callback calls = %d, want 1", callbackCalls)
	}

	contract, err := compileAppACLCurrentCatalogContract(
		source,
		"houfeng",
		appACLCurrentCatalogTestBindings(),
		"houfeng_migrator",
	)
	if err != nil {
		t.Fatalf("compileAppACLCurrentCatalogContract() error = %v", err)
	}
	if callbackCalls != 1 {
		t.Fatalf("source privilege callback calls after catalog compile = %d, want 1", callbackCalls)
	}
	if !containsAppACLCurrentPrivilege(contract.Privileges, privilege) {
		t.Fatalf("current privileges = %#v, want first materialized privilege %#v", contract.Privileges, privilege)
	}
}

func TestCompileAppACLCurrentSourceContractCopiesMaterializedPrivilegeSlice(t *testing.T) {
	newTable, _, privilege, _ := appACLCurrentCatalogTestExtension()
	privileges := []AppACLPrivilege{privilege}
	futureFS := appACLCurrentTestMigrationFS(t)
	futureFS["0052_future.sql"] = &fstest.MapFile{Data: []byte("select 'future';")}

	source, err := compileAppACLCurrentSourceContract(futureFS, []AppACLCurrentMigrationFragment{{
		Migration: "0052_future.sql",
		Objects:   []AppACLManagedObjectR1{newTable},
		Privileges: func(string) []AppACLPrivilege {
			return privileges
		},
	}})
	if err != nil {
		t.Fatalf("compileAppACLCurrentSourceContract() error = %v", err)
	}
	privileges[0].ObjectIdentity = "mutated_unmanaged_table"

	contract, err := compileAppACLCurrentCatalogContract(
		source,
		"houfeng",
		appACLCurrentCatalogTestBindings(),
		"houfeng_migrator",
	)
	if err != nil {
		t.Fatalf("compileAppACLCurrentCatalogContract() error = %v", err)
	}
	if !containsAppACLCurrentPrivilege(contract.Privileges, privilege) {
		t.Fatalf("current privileges = %#v, want copied privilege %#v", contract.Privileges, privilege)
	}
}

func TestAppACLCurrentPrivilegesForDatabaseReplacesOnlyDatabasePlaceholder(t *testing.T) {
	template := []AppACLPrivilege{
		{
			Subject:        AppACLSubjectCenterRuntime,
			ObjectClass:    AppACLObjectClassDatabase,
			ObjectIdentity: appACLCurrentValidationDatabase,
			Privilege:      AppACLPrivilegeConnect,
		},
		{
			Subject:        AppACLSubjectCenterRuntime,
			ObjectClass:    AppACLObjectClassTable,
			SchemaName:     "public",
			ObjectIdentity: appACLCurrentValidationDatabase,
			Privilege:      AppACLPrivilegeSelect,
		},
	}

	got, err := appACLCurrentPrivilegesForDatabase(template, "houfeng")
	if err != nil {
		t.Fatalf("appACLCurrentPrivilegesForDatabase() error = %v", err)
	}
	if got[0].ObjectIdentity != "houfeng" {
		t.Fatalf("database privilege identity = %q, want houfeng", got[0].ObjectIdentity)
	}
	if got[1].ObjectIdentity != appACLCurrentValidationDatabase {
		t.Fatalf("non-database privilege identity = %q, want unchanged placeholder text", got[1].ObjectIdentity)
	}
	if template[0].ObjectIdentity != appACLCurrentValidationDatabase {
		t.Fatalf("input database privilege identity mutated to %q", template[0].ObjectIdentity)
	}
}

func TestCompileAppACLCurrentSourceContractRejectsInvalidFragments(t *testing.T) {
	const futureMigration = "0052_future.sql"
	newTable := AppACLManagedObjectR1{
		ObjectClass:    AppACLObjectClassTable,
		SchemaName:     "public",
		ObjectIdentity: "future_records",
	}
	newFunction := AppACLManagedObjectR1{
		ObjectClass:    AppACLObjectClassFunction,
		SchemaName:     "public",
		ObjectIdentity: "future_function()",
	}
	newTablePrivilege := AppACLPrivilege{
		Subject:        AppACLSubjectCenterRuntime,
		ObjectClass:    AppACLObjectClassTable,
		SchemaName:     "public",
		ObjectIdentity: "future_records",
		Privilege:      AppACLPrivilegeSelect,
	}
	emptyPrivileges := func(string) []AppACLPrivilege { return nil }

	for _, tc := range []struct {
		name      string
		fragments []AppACLCurrentMigrationFragment
	}{
		{
			name: "duplicate_fragments",
			fragments: []AppACLCurrentMigrationFragment{
				{Migration: futureMigration, Privileges: emptyPrivileges},
				{Migration: futureMigration, Privileges: emptyPrivileges},
			},
		},
		{
			name: "fragment_for_absent_migration",
			fragments: []AppACLCurrentMigrationFragment{
				{Migration: futureMigration, Privileges: emptyPrivileges},
				{Migration: "0053_absent.sql", Privileges: emptyPrivileges},
			},
		},
		{
			name: "duplicate_objects",
			fragments: []AppACLCurrentMigrationFragment{{
				Migration:  futureMigration,
				Objects:    []AppACLManagedObjectR1{newTable, newTable},
				Privileges: emptyPrivileges,
			}},
		},
		{
			name: "duplicate_privileges",
			fragments: []AppACLCurrentMigrationFragment{{
				Migration: futureMigration,
				Objects:   []AppACLManagedObjectR1{newTable},
				Privileges: func(string) []AppACLPrivilege {
					return []AppACLPrivilege{newTablePrivilege, newTablePrivilege}
				},
			}},
		},
		{
			name: "unknown_subject",
			fragments: []AppACLCurrentMigrationFragment{{
				Migration: futureMigration,
				Objects:   []AppACLManagedObjectR1{newTable},
				Privileges: func(string) []AppACLPrivilege {
					privilege := newTablePrivilege
					privilege.Subject = AppACLSubject("unknown")
					return []AppACLPrivilege{privilege}
				},
			}},
		},
		{
			name: "privilege_for_unmanaged_object",
			fragments: []AppACLCurrentMigrationFragment{{
				Migration: futureMigration,
				Privileges: func(string) []AppACLPrivilege {
					return []AppACLPrivilege{newTablePrivilege}
				},
			}},
		},
		{
			name: "hardening_for_unmanaged_function",
			fragments: []AppACLCurrentMigrationFragment{{
				Migration:  futureMigration,
				Privileges: emptyPrivileges,
				Functions: []AppACLCurrentFunctionContract{{
					SchemaName: "public",
					Identity:   "future_function()",
					Kind:       "f",
				}},
			}},
		},
		{
			name: "managed_function_without_hardening",
			fragments: []AppACLCurrentMigrationFragment{{
				Migration:  futureMigration,
				Objects:    []AppACLManagedObjectR1{newFunction},
				Privileges: emptyPrivileges,
			}},
		},
		{
			name: "invalid_function_identity",
			fragments: []AppACLCurrentMigrationFragment{{
				Migration: futureMigration,
				Objects: []AppACLManagedObjectR1{{
					ObjectClass:    AppACLObjectClassFunction,
					SchemaName:     "public",
					ObjectIdentity: "future_function((text)",
				}},
				Privileges: emptyPrivileges,
				Functions: []AppACLCurrentFunctionContract{{
					SchemaName: "public",
					Identity:   "future_function((text)",
					Kind:       "f",
				}},
			}},
		},
		{
			name: "invalid_function_kind",
			fragments: []AppACLCurrentMigrationFragment{{
				Migration:  futureMigration,
				Objects:    []AppACLManagedObjectR1{newFunction},
				Privileges: emptyPrivileges,
				Functions: []AppACLCurrentFunctionContract{{
					SchemaName: "public",
					Identity:   "future_function()",
					Kind:       "p",
				}},
			}},
		},
		{
			name: "invalid_function_config",
			fragments: []AppACLCurrentMigrationFragment{{
				Migration:  futureMigration,
				Objects:    []AppACLManagedObjectR1{newFunction},
				Privileges: emptyPrivileges,
				Functions: []AppACLCurrentFunctionContract{{
					SchemaName: "public",
					Identity:   "future_function()",
					Kind:       "f",
					Config:     []string{"search_path=pg_catalog\x00public"},
				}},
			}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fsys := appACLCurrentTestMigrationFS(t)
			fsys[futureMigration] = &fstest.MapFile{Data: []byte("select 'future';")}

			_, err := compileAppACLCurrentSourceContract(fsys, tc.fragments)
			if err == nil {
				t.Fatal("invalid fragment was accepted")
			}
		})
	}
}

func appACLCurrentTestMigrationFS(t *testing.T) fstest.MapFS {
	t.Helper()
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		t.Fatalf("read embedded migrations: %v", err)
	}
	fsys := make(fstest.MapFS, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") || entry.Name() > appACLCurrentR1BoundaryMigration {
			continue
		}
		data, err := fs.ReadFile(migrations.FS, entry.Name())
		if err != nil {
			t.Fatalf("read embedded migration %q: %v", entry.Name(), err)
		}
		fsys[entry.Name()] = &fstest.MapFile{Data: append([]byte(nil), data...)}
	}
	return fsys
}

func TestCompileAppACLCurrentCatalogContractMergesFragment(t *testing.T) {
	newTable, newFunction, privilege, function := appACLCurrentCatalogTestExtension()
	source := appACLCurrentTestSourceContract(t, []AppACLCurrentMigrationFragment{{
		Migration: "0052_future.sql",
		Objects:   []AppACLManagedObjectR1{newTable, newFunction},
		Privileges: func(string) []AppACLPrivilege {
			return []AppACLPrivilege{privilege}
		},
		Functions: []AppACLCurrentFunctionContract{function},
	}})

	contract, err := compileAppACLCurrentCatalogContract(
		source,
		"houfeng",
		appACLCurrentCatalogTestBindings(),
		"houfeng_migrator",
	)
	if err != nil {
		t.Fatalf("compileAppACLCurrentCatalogContract() error = %v", err)
	}
	if len(contract.ManagedObjects) != 87 || !containsAppACLCurrentManagedObject(contract.ManagedObjects, newTable) || !containsAppACLCurrentManagedObject(contract.ManagedObjects, newFunction) {
		t.Fatalf("current managed objects = %d, want frozen 85 plus exact extension objects", len(contract.ManagedObjects))
	}
	if len(contract.Privileges) != appACLEffectiveCatalogR1PrivilegeCount+1 || !containsAppACLCurrentPrivilege(contract.Privileges, privilege) {
		t.Fatalf("current privileges = %d, want frozen %d plus exact extension privilege", len(contract.Privileges), appACLEffectiveCatalogR1PrivilegeCount)
	}
	wantFunction := appACLEffectiveCatalogFunctionContract{
		SchemaName:      function.SchemaName,
		Identity:        function.Identity,
		OwnerRole:       "houfeng_migrator",
		Kind:            function.Kind,
		SecurityDefiner: function.SecurityDefiner,
		Config:          function.Config,
	}
	if len(contract.ExpectedFunctions) != 3 || !containsAppACLCurrentFunction(contract.ExpectedFunctions, wantFunction) {
		t.Fatalf("current expected functions = %#v, want frozen projectors plus %#v", contract.ExpectedFunctions, wantFunction)
	}
}

func TestCompileAppACLCurrentCatalogContractDefensivelyCopiesInputs(t *testing.T) {
	newTable, newFunction, privilege, function := appACLCurrentCatalogTestExtension()
	objects := []AppACLManagedObjectR1{newTable, newFunction}
	privileges := []AppACLPrivilege{privilege}
	functions := []AppACLCurrentFunctionContract{function}
	source := appACLCurrentTestSourceContract(t, []AppACLCurrentMigrationFragment{{
		Migration: "0052_future.sql",
		Objects:   objects,
		Privileges: func(string) []AppACLPrivilege {
			return privileges
		},
		Functions: functions,
	}})
	bindings := appACLCurrentCatalogTestBindings()

	contract, err := compileAppACLCurrentCatalogContract(source, "houfeng", bindings, "houfeng_migrator")
	if err != nil {
		t.Fatal(err)
	}
	objects[0].ObjectIdentity = "mutated_input"
	privileges[0].ObjectIdentity = "mutated_input"
	functions[0].Identity = "mutated_input()"
	functions[0].Config[0] = "search_path=mutated_input"
	bindings[0].CatalogRole = "mutated_input"
	source.fragments[0].Objects[0].ObjectIdentity = "mutated_source"
	source.fragments[0].Functions[0].Config[0] = "search_path=mutated_source"

	if !containsAppACLCurrentManagedObject(contract.ManagedObjects, newTable) || !containsAppACLCurrentPrivilege(contract.Privileges, privilege) {
		t.Fatalf("compiled current contract changed after caller mutation")
	}
	wantFunction := appACLEffectiveCatalogFunctionContract{
		SchemaName:      function.SchemaName,
		Identity:        function.Identity,
		OwnerRole:       "houfeng_migrator",
		Kind:            function.Kind,
		SecurityDefiner: function.SecurityDefiner,
		Config:          []string{"search_path=pg_catalog"},
	}
	if !containsAppACLCurrentFunction(contract.ExpectedFunctions, wantFunction) {
		t.Fatalf("compiled current function hardening changed after caller mutation: %#v", contract.ExpectedFunctions)
	}
	if got := contract.RoleBindings[0].CatalogRole; got != "houfeng_center_runtime" {
		t.Fatalf("compiled current role binding changed to %q after caller mutation", got)
	}
}

func TestCompileAppACLCurrentCatalogContractRejectsDuplicateBaseValues(t *testing.T) {
	base, err := compileAppACLCurrentSourceContract(appACLCurrentTestMigrationFS(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	basePrivilege := appACLPrivilegesR1("houfeng")[0]
	for _, tc := range []struct {
		name     string
		fragment AppACLCurrentMigrationFragment
		want     string
	}{
		{
			name: "managed_object",
			fragment: AppACLCurrentMigrationFragment{
				Migration: "0052_synthetic.sql",
				Objects: []AppACLManagedObjectR1{{
					ObjectClass:    AppACLObjectClassTable,
					SchemaName:     "public",
					ObjectIdentity: "schema_migrations",
				}},
				Privileges: func(string) []AppACLPrivilege { return nil },
			},
			want: "duplicate managed object",
		},
		{
			name: "privilege",
			fragment: AppACLCurrentMigrationFragment{
				Migration: "0052_synthetic.sql",
				Privileges: func(string) []AppACLPrivilege {
					return []AppACLPrivilege{basePrivilege}
				},
			},
			want: "duplicate canonical privilege tuple",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := base
			compiledFragment, err := compileAppACLCurrentMigrationFragment(tc.fragment)
			if err != nil {
				t.Fatalf("compile synthetic current fragment: %v", err)
			}
			source.fragments = []appACLCurrentCompiledMigrationFragment{compiledFragment}
			_, err = compileAppACLCurrentCatalogContract(
				source,
				"houfeng",
				appACLCurrentCatalogTestBindings(),
				"houfeng_migrator",
			)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("compileAppACLCurrentCatalogContract() error = %v, want %q rejection", err, tc.want)
			}
		})
	}
}

func TestCompileAppACLCurrentCatalogContractExplicitEmptyFragmentChangesOnlySources(t *testing.T) {
	baseSource, err := compileAppACLCurrentSourceContract(appACLCurrentTestMigrationFS(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	futureSource := appACLCurrentTestSourceContract(t, []AppACLCurrentMigrationFragment{{
		Migration:  "0052_future.sql",
		Privileges: func(string) []AppACLPrivilege { return nil },
	}})
	if reflect.DeepEqual(baseSource.sources.canonicalSet, futureSource.sources.canonicalSet) {
		t.Fatal("explicit empty future fragment did not change the canonical migration source set")
	}

	baseCatalog, err := compileAppACLCurrentCatalogContract(baseSource, "houfeng", appACLCurrentCatalogTestBindings(), "houfeng_migrator")
	if err != nil {
		t.Fatal(err)
	}
	futureCatalog, err := compileAppACLCurrentCatalogContract(futureSource, "houfeng", appACLCurrentCatalogTestBindings(), "houfeng_migrator")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(baseCatalog, futureCatalog) {
		t.Fatalf("explicit empty fragment changed catalog contract\nbase: %#v\nfuture: %#v", baseCatalog, futureCatalog)
	}
}

func appACLCurrentCatalogTestExtension() (
	AppACLManagedObjectR1,
	AppACLManagedObjectR1,
	AppACLPrivilege,
	AppACLCurrentFunctionContract,
) {
	return AppACLManagedObjectR1{
			ObjectClass:    AppACLObjectClassTable,
			SchemaName:     "public",
			ObjectIdentity: "future_records",
		}, AppACLManagedObjectR1{
			ObjectClass:    AppACLObjectClassFunction,
			SchemaName:     "public",
			ObjectIdentity: "future_function()",
		}, AppACLPrivilege{
			Subject:        AppACLSubjectCenterRuntime,
			ObjectClass:    AppACLObjectClassTable,
			SchemaName:     "public",
			ObjectIdentity: "future_records",
			Privilege:      AppACLPrivilegeSelect,
		}, AppACLCurrentFunctionContract{
			SchemaName:      "public",
			Identity:        "future_function()",
			Kind:            "f",
			SecurityDefiner: true,
			Config:          []string{"search_path=pg_catalog"},
		}
}

func appACLCurrentTestSourceContract(t *testing.T, fragments []AppACLCurrentMigrationFragment) appACLCurrentSourceContract {
	t.Helper()
	fsys := appACLCurrentTestMigrationFS(t)
	fsys["0052_future.sql"] = &fstest.MapFile{Data: []byte("select 'future';")}
	contract, err := compileAppACLCurrentSourceContract(fsys, fragments)
	if err != nil {
		t.Fatalf("compile current test source contract: %v", err)
	}
	return contract
}

func appACLCurrentCatalogTestBindings() []AppACLRoleBinding {
	return []AppACLRoleBinding{
		{Subject: AppACLSubjectCenterRuntime, CatalogRole: "houfeng_center_runtime"},
		{Subject: AppACLSubjectPlatformAdmin, CatalogRole: "houfeng_platform_admin"},
	}
}

func appACLCurrentCatalogTestBindingsV2() []AppACLRoleBinding {
	return []AppACLRoleBinding{
		{Subject: AppACLSubjectCenterRuntime, CatalogRole: "houfeng_center_runtime"},
		{Subject: AppACLSubjectPlatformAdmin, CatalogRole: "houfeng_platform_admin"},
		{Subject: AppACLSubjectRecordDeletionWorker, CatalogRole: "houfeng_record_deletion_worker"},
	}
}

func appACLCurrentCatalogTestContract(t *testing.T) appACLEffectiveCatalogContract {
	t.Helper()
	newTable, newFunction, privilege, function := appACLCurrentCatalogTestExtension()
	source := appACLCurrentTestSourceContract(t, []AppACLCurrentMigrationFragment{{
		Migration: "0052_future.sql",
		Objects:   []AppACLManagedObjectR1{newTable, newFunction},
		Privileges: func(string) []AppACLPrivilege {
			return []AppACLPrivilege{privilege}
		},
		Functions: []AppACLCurrentFunctionContract{function},
	}})
	contract, err := compileAppACLCurrentCatalogContract(
		source,
		"houfeng",
		appACLCurrentCatalogTestBindings(),
		"houfeng_migrator",
	)
	if err != nil {
		t.Fatalf("compile current catalog test contract: %v", err)
	}
	return contract
}

func containsAppACLCurrentManagedObject(objects []AppACLManagedObjectR1, want AppACLManagedObjectR1) bool {
	for _, object := range objects {
		if object == want {
			return true
		}
	}
	return false
}

func containsAppACLCurrentPrivilege(privileges []AppACLPrivilege, want AppACLPrivilege) bool {
	for _, privilege := range privileges {
		if privilege == want {
			return true
		}
	}
	return false
}

func containsAppACLCurrentFunction(functions []appACLEffectiveCatalogFunctionContract, want appACLEffectiveCatalogFunctionContract) bool {
	for _, function := range functions {
		if function.SchemaName == want.SchemaName &&
			function.Identity == want.Identity &&
			function.OwnerRole == want.OwnerRole &&
			function.Kind == want.Kind &&
			function.SecurityDefiner == want.SecurityDefiner &&
			reflect.DeepEqual(function.Config, want.Config) {
			return true
		}
	}
	return false
}
