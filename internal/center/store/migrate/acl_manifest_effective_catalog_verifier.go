package migrate

import (
	"fmt"
	"reflect"
	"strings"
)

const appACLEffectiveCatalogPublicGranteeR1 = "PUBLIC"
const appACLEffectiveCatalogPublicSchemaDatabaseOwnerRoleR1 = "pg_database_owner"

// AppACLEffectiveCatalogExpectedFunctionR1 identifies one function whose
// identity comes from the compiled privilege contract and whose owner must be
// the scoped migrator role.
type AppACLEffectiveCatalogExpectedFunctionR1 struct {
	Identity  string
	OwnerRole string
}

// AppACLEffectiveCatalogVerifierInputR1 keeps every non-ACL verifier input
// typed. ExpectedFunctions are derived from Contract, never supplied as a
// second hand-maintained privilege list.
type AppACLEffectiveCatalogVerifierInputR1 struct {
	Contract          AppACLEffectiveCatalogContractR1
	MigratorRole      string
	ExpectedFunctions [2]AppACLEffectiveCatalogExpectedFunctionR1
}

type appACLEffectiveCatalogVerifierInput struct {
	Contract       appACLEffectiveCatalogContract
	MigratorRole   string
	bootstrapOwner string
}

func newAppACLEffectiveCatalogVerifierInput(
	contract appACLEffectiveCatalogContract,
	migratorRole string,
) (appACLEffectiveCatalogVerifierInput, error) {
	input := appACLEffectiveCatalogVerifierInput{Contract: contract, MigratorRole: migratorRole}
	if err := input.Validate(); err != nil {
		return appACLEffectiveCatalogVerifierInput{}, err
	}
	return input, nil
}

func (input appACLEffectiveCatalogVerifierInput) Validate() error {
	if !validCatalogRoleName(input.MigratorRole) {
		return fmt.Errorf("invalid app ACL migrator role")
	}
	canonicalBody, err := canonicalPrivilegeSetBodyForBindings(input.Contract.RoleBindings, input.Contract.Privileges)
	if err != nil {
		return fmt.Errorf("canonicalize app ACL catalog privileges: %w", err)
	}
	canonicalSet, _, err := parseCanonicalPrivilegeSetBodyAnyVersion(canonicalBody)
	if err != nil {
		return fmt.Errorf("parse app ACL catalog privileges: %w", err)
	}
	if input.Contract.DatabaseName == "" ||
		!reflect.DeepEqual(input.Contract.RoleBindings, canonicalSet.RoleBindings) ||
		!reflect.DeepEqual(input.Contract.Privileges, canonicalSet.Privileges) {
		return fmt.Errorf("app ACL catalog contract is not canonical")
	}
	canonicalAuxiliary, err := canonicalAppACLCurrentAuxiliaryPrivileges(input.Contract.AuxiliaryPrivileges)
	if err != nil {
		return fmt.Errorf("canonicalize app ACL catalog auxiliary privileges: %w", err)
	}
	if !reflect.DeepEqual(input.Contract.AuxiliaryPrivileges, canonicalAuxiliary) {
		return fmt.Errorf("app ACL catalog auxiliary privileges are not canonical")
	}
	for _, binding := range input.Contract.RoleBindings {
		if binding.CatalogRole == input.MigratorRole {
			return fmt.Errorf("app ACL migrator role reuses %s catalog role %q", binding.Subject, binding.CatalogRole)
		}
	}
	for _, privilege := range input.Contract.AuxiliaryPrivileges {
		if privilege.CatalogRole == input.MigratorRole {
			return fmt.Errorf("app ACL auxiliary role reuses migrator role")
		}
		for _, binding := range input.Contract.RoleBindings {
			if privilege.CatalogRole == binding.CatalogRole {
				return fmt.Errorf("app ACL auxiliary role reuses application role")
			}
		}
	}
	managedObjects, err := canonicalAppACLManagedObjects(input.Contract.ManagedObjects)
	if err != nil {
		return fmt.Errorf("canonicalize app ACL managed objects: %w", err)
	}
	if !reflect.DeepEqual(input.Contract.ManagedObjects, managedObjects) {
		return fmt.Errorf("app ACL managed objects are not canonical")
	}
	expectedFunctions, err := canonicalAppACLEffectiveCatalogFunctionContracts(input.Contract.ExpectedFunctions)
	if err != nil {
		return fmt.Errorf("canonicalize app ACL expected functions: %w", err)
	}
	if !reflect.DeepEqual(input.Contract.ExpectedFunctions, expectedFunctions) {
		return fmt.Errorf("app ACL expected functions are not canonical")
	}
	managed := make(map[AppACLManagedObjectR1]struct{}, len(input.Contract.ManagedObjects))
	for _, object := range input.Contract.ManagedObjects {
		managed[object] = struct{}{}
	}
	for _, privilege := range input.Contract.Privileges {
		object, err := appACLCurrentManagedObjectFromPrivilege(privilege)
		if err != nil {
			return fmt.Errorf("map app ACL privilege to managed object: %w", err)
		}
		if _, ok := managed[object]; !ok {
			return fmt.Errorf("app ACL privilege references unmanaged object %#v", object)
		}
	}
	for _, privilege := range input.Contract.AuxiliaryPrivileges {
		object, err := appACLCurrentAuxiliaryManagedObject(privilege)
		if err != nil {
			return fmt.Errorf("map app ACL auxiliary privilege to managed object: %w", err)
		}
		if _, ok := managed[object]; !ok {
			return fmt.Errorf("app ACL auxiliary privilege references unmanaged object %#v", object)
		}
	}
	for _, function := range input.Contract.ExpectedFunctions {
		if function.OwnerRole != input.MigratorRole {
			return fmt.Errorf("app ACL function %s.%s owner %q does not match migrator role %q", function.SchemaName, function.Identity, function.OwnerRole, input.MigratorRole)
		}
		object := AppACLManagedObjectR1{
			ObjectClass:    AppACLObjectClassFunction,
			SchemaName:     function.SchemaName,
			ObjectIdentity: function.Identity,
		}
		if _, ok := managed[object]; !ok {
			return fmt.Errorf("app ACL function hardening references unmanaged function %#v", object)
		}
	}
	return nil
}

// AppACLEffectiveCatalogRoleStateR1 is the catalog state relevant to one
// runtime, administrator, or migrator role.
type AppACLEffectiveCatalogRoleStateR1 struct {
	Name             string
	Login            bool
	Inherit          bool
	Superuser        bool
	CreateDatabase   bool
	CreateRole       bool
	Replication      bool
	BypassRLS        bool
	TemporaryObjects bool
	SchemaCreate     bool
}

// AppACLEffectiveCatalogMembershipR1 records one direct or recursive role
// membership path that touches an application role.
type AppACLEffectiveCatalogMembershipR1 struct {
	MemberRole string
	ParentRole string
}

// AppACLEffectiveCatalogObjectOwnerR1 records ownership of an application
// database, schema, relation, or function surface.
type AppACLEffectiveCatalogObjectOwnerR1 struct {
	ObjectClass    AppACLObjectClass
	SchemaName     string
	ObjectIdentity string
	OwnerRole      string
}

// AppACLEffectiveCatalogPrivilegeObservationR1 is one direct ACL grant or
// effective privilege observed for a tracked grantee.
type AppACLEffectiveCatalogPrivilegeObservationR1 struct {
	Grantee        string
	ObjectClass    AppACLObjectClass
	SchemaName     string
	ObjectIdentity string
	ColumnName     string
	Privilege      AppACLPrivilegeKind
	GrantOption    bool
}

// AppACLEffectiveCatalogColumnACLR1 records any positive public-schema column
// ACL. R1 allows none, regardless of its grantee.
type AppACLEffectiveCatalogColumnACLR1 struct {
	SchemaName   string
	RelationName string
	ColumnName   string
	Grantee      string
	Privilege    AppACLPrivilegeKind
	GrantOption  bool
}

// AppACLEffectiveCatalogDefaultACLR1 records a default ACL that can affect an
// application role or PUBLIC. R1 allows none.
type AppACLEffectiveCatalogDefaultACLR1 struct {
	OwnerRole   string
	SchemaName  string
	ObjectType  string
	Grantee     string
	Privilege   AppACLPrivilegeKind
	GrantOption bool
}

// AppACLEffectiveCatalogFunctionR1 holds the complete pg_proc identity and
// hardening state required for a manifest function.
type AppACLEffectiveCatalogFunctionR1 struct {
	SchemaName        string
	Name              string
	IdentityArguments string
	Identity          string
	OwnerRole         string
	Kind              string
	SecurityDefiner   bool
	Config            []string
}

// AppACLEffectiveCatalogExtensionR1 records one named PostgreSQL extension's
// placement. Extension-member procedures remain opaque to the APP function
// ACL surface, but their extension schema is still an admission invariant.
type AppACLEffectiveCatalogExtensionR1 struct {
	ExtensionName string
	SchemaName    string
}

// AppACLEffectiveCatalogSnapshotR1 is the catalog-only portion of one
// repeatable read-only PostgreSQL snapshot.
type AppACLEffectiveCatalogSnapshotR1 struct {
	DatabaseName           string
	SessionUser            string
	CurrentUser            string
	Roles                  []AppACLEffectiveCatalogRoleStateR1
	Memberships            []AppACLEffectiveCatalogMembershipR1
	Owners                 []AppACLEffectiveCatalogObjectOwnerR1
	DirectPrivileges       []AppACLEffectiveCatalogPrivilegeObservationR1
	EffectivePrivileges    []AppACLEffectiveCatalogPrivilegeObservationR1
	ColumnACLs             []AppACLEffectiveCatalogColumnACLR1
	DefaultACLs            []AppACLEffectiveCatalogDefaultACLR1
	Functions              []AppACLEffectiveCatalogFunctionR1
	RecoveryBootstrapOwner string
	PGCryptoExtension      AppACLEffectiveCatalogExtensionR1
}

// NewAppACLEffectiveCatalogVerifierInputR1 derives the fixed public projector
// inventory while proving the supplied compiler result grants no persistent
// functions, then binds both projectors to the explicit scoped migrator role.
func NewAppACLEffectiveCatalogVerifierInputR1(
	contract AppACLEffectiveCatalogContractR1,
	migratorRole string,
) (AppACLEffectiveCatalogVerifierInputR1, error) {
	input := AppACLEffectiveCatalogVerifierInputR1{
		Contract:     contract,
		MigratorRole: migratorRole,
	}
	if !validCatalogRoleName(migratorRole) {
		return AppACLEffectiveCatalogVerifierInputR1{}, fmt.Errorf("invalid app ACL migrator role")
	}
	functions, err := appACLEffectiveCatalogExpectedFunctionsR1(contract, migratorRole)
	if err != nil {
		return AppACLEffectiveCatalogVerifierInputR1{}, err
	}
	input.ExpectedFunctions = functions
	if err := input.Validate(); err != nil {
		return AppACLEffectiveCatalogVerifierInputR1{}, err
	}
	return input, nil
}

// Validate proves that Contract is exactly the r1 compiler output for its
// own database and bindings, preventing caller-provided ACL substitutions.
func (input AppACLEffectiveCatalogVerifierInputR1) Validate() error {
	if !validCatalogRoleName(input.MigratorRole) {
		return fmt.Errorf("invalid app ACL migrator role")
	}
	compiled, err := CompileAppACLEffectiveCatalogContractR1(input.Contract.DatabaseName, input.Contract.RoleBindings[:])
	if err != nil {
		return fmt.Errorf("compile expected app ACL catalog contract: %w", err)
	}
	if compiled != input.Contract {
		return fmt.Errorf("app ACL catalog contract does not match compiler output")
	}
	for _, binding := range input.Contract.RoleBindings {
		if binding.CatalogRole == input.MigratorRole {
			return fmt.Errorf("app ACL migrator role reuses %s catalog role %q", binding.Subject, binding.CatalogRole)
		}
	}
	expectedFunctions, err := appACLEffectiveCatalogExpectedFunctionsR1(input.Contract, input.MigratorRole)
	if err != nil {
		return err
	}
	if expectedFunctions != input.ExpectedFunctions {
		return fmt.Errorf("app ACL expected function input does not match static projector inventory")
	}
	return nil
}

func appACLEffectiveCatalogExpectedFunctionsR1(
	contract AppACLEffectiveCatalogContractR1,
	migratorRole string,
) ([2]AppACLEffectiveCatalogExpectedFunctionR1, error) {
	for _, privilege := range contract.Privileges {
		if privilege.ObjectClass == AppACLObjectClassFunction {
			return [2]AppACLEffectiveCatalogExpectedFunctionR1{}, fmt.Errorf("compiled app ACL catalog contract must not grant persistent-function EXECUTE")
		}
	}
	projectors := appACLProjectorFunctionsR1()
	return [2]AppACLEffectiveCatalogExpectedFunctionR1{
		{Identity: projectors[0].schemaName + "." + projectors[0].identity, OwnerRole: migratorRole},
		{Identity: projectors[1].schemaName + "." + projectors[1].identity, OwnerRole: migratorRole},
	}, nil
}

func appACLEffectiveCatalogVerifierInputFromR1(
	input AppACLEffectiveCatalogVerifierInputR1,
) (appACLEffectiveCatalogVerifierInput, error) {
	if err := input.Validate(); err != nil {
		return appACLEffectiveCatalogVerifierInput{}, err
	}
	contract, err := appACLEffectiveCatalogContractFromR1(input.Contract, input.MigratorRole)
	if err != nil {
		return appACLEffectiveCatalogVerifierInput{}, err
	}
	return newAppACLEffectiveCatalogVerifierInput(contract, input.MigratorRole)
}

// VerifyAppACLEffectiveCatalogSnapshotR1 compares one PostgreSQL snapshot to
// the closed r1 compiled privilege contract and static projector inventory.
// Missing, duplicate, unknown, or malformed catalog facts are all rejected.
func VerifyAppACLEffectiveCatalogSnapshotR1(
	snapshot AppACLEffectiveCatalogSnapshotR1,
	input AppACLEffectiveCatalogVerifierInputR1,
) error {
	if err := input.Validate(); err != nil {
		return fmt.Errorf("validate app ACL effective catalog verifier input: %w", err)
	}
	generic, err := appACLEffectiveCatalogVerifierInputFromR1(input)
	if err != nil {
		return fmt.Errorf("adapt app ACL effective catalog verifier input: %w", err)
	}
	return verifyAppACLEffectiveCatalogSnapshot(snapshot, generic)
}

func verifyAppACLEffectiveCatalogSnapshot(
	snapshot AppACLEffectiveCatalogSnapshotR1,
	input appACLEffectiveCatalogVerifierInput,
) error {
	if err := input.Validate(); err != nil {
		return fmt.Errorf("validate app ACL effective catalog verifier input: %w", err)
	}
	if snapshot.DatabaseName != input.Contract.DatabaseName {
		return fmt.Errorf("app ACL catalog snapshot database %q does not match expected database %q", snapshot.DatabaseName, input.Contract.DatabaseName)
	}
	if sourceRecoveryContractPresent(input.Contract) {
		if snapshot.RecoveryBootstrapOwner == "" {
			return fmt.Errorf("source recovery bootstrap owner is unavailable")
		}
		input.bootstrapOwner = snapshot.RecoveryBootstrapOwner
		var err error
		snapshot.DirectPrivileges, err = sourceRecoveryRemoveMigratorGrant(snapshot.DirectPrivileges, input.MigratorRole)
		if err != nil {
			return err
		}
		input.Contract.ExpectedFunctions = sourceRecoveryExpectedFunctionOwners(input.Contract.ExpectedFunctions, input.bootstrapOwner)
	}
	if err := verifyAppACLEffectiveCatalogPGCryptoExtensionR1(snapshot.PGCryptoExtension); err != nil {
		return err
	}

	roleStates := make(map[string]AppACLEffectiveCatalogRoleStateR1, 3+len(input.Contract.AuxiliaryPrivileges))
	for _, role := range snapshot.Roles {
		if _, exists := roleStates[role.Name]; exists {
			return fmt.Errorf("app ACL catalog snapshot has duplicate role %q", role.Name)
		}
		roleStates[role.Name] = role
	}
	for _, binding := range input.Contract.RoleBindings {
		role, ok := roleStates[binding.CatalogRole]
		if !ok {
			return fmt.Errorf("app ACL catalog snapshot is missing %s role %q", binding.Subject, binding.CatalogRole)
		}
		if !role.Login || role.Inherit || role.Superuser || role.CreateDatabase || role.CreateRole || role.Replication || role.BypassRLS {
			return fmt.Errorf("app ACL role %q must be LOGIN, NOINHERIT, NOSUPERUSER, NOCREATEDB, NOCREATEROLE, NOREPLICATION, and NOBYPASSRLS", role.Name)
		}
	}
	if _, ok := roleStates[input.MigratorRole]; !ok {
		return fmt.Errorf("app ACL catalog snapshot is missing migrator role %q", input.MigratorRole)
	}
	// Every bound application role was checked above; the migrator shares the
	// same direct-login constraints.
	if role := roleStates[input.MigratorRole]; !role.Login || role.Inherit || role.Superuser || role.CreateDatabase || role.CreateRole || role.Replication || role.BypassRLS {
		return fmt.Errorf("app ACL role %q must be LOGIN, NOINHERIT, NOSUPERUSER, NOCREATEDB, NOCREATEROLE, NOREPLICATION, and NOBYPASSRLS", role.Name)
	}
	presentAuxiliaryRoles := make(map[string]struct{})
	for _, privilege := range input.Contract.AuxiliaryPrivileges {
		role, present := roleStates[privilege.CatalogRole]
		if !present {
			continue
		}
		presentAuxiliaryRoles[role.Name] = struct{}{}
		if !role.Login || role.Inherit || role.Superuser || role.CreateDatabase || role.CreateRole || role.Replication || role.BypassRLS {
			return fmt.Errorf("app ACL auxiliary role %q must be LOGIN, NOINHERIT, NOSUPERUSER, NOCREATEDB, NOCREATEROLE, NOREPLICATION, and NOBYPASSRLS", role.Name)
		}
		if role.TemporaryObjects {
			return fmt.Errorf("app ACL auxiliary role %q has TEMP privilege", role.Name)
		}
		if role.SchemaCreate {
			return fmt.Errorf("app ACL auxiliary role %q has public schema CREATE privilege", role.Name)
		}
	}
	if len(snapshot.Memberships) != 0 {
		membership := snapshot.Memberships[0]
		return fmt.Errorf("app ACL role membership is forbidden: %q -> %q", membership.MemberRole, membership.ParentRole)
	}

	if err := verifyAppACLManagedObjectOwners(snapshot.Owners, input); err != nil {
		return err
	}
	for _, binding := range input.Contract.RoleBindings {
		role := roleStates[binding.CatalogRole]
		if role.TemporaryObjects {
			return fmt.Errorf("app ACL role %q has TEMP privilege", role.Name)
		}
		if role.SchemaCreate {
			return fmt.Errorf("app ACL role %q has public schema CREATE privilege", role.Name)
		}
	}

	for _, privilege := range snapshot.DirectPrivileges {
		if privilege.Grantee == appACLEffectiveCatalogPublicGranteeR1 {
			return fmt.Errorf("PUBLIC has direct %s privilege on %s", privilege.Privilege, appACLEffectiveCatalogObjectLabel(privilege.SchemaName, privilege.ObjectIdentity))
		}
	}
	if len(snapshot.ColumnACLs) != 0 {
		columnACL := snapshot.ColumnACLs[0]
		return fmt.Errorf("column ACL drift on %s.%s(%s)", columnACL.SchemaName, columnACL.RelationName, columnACL.ColumnName)
	}
	scope, err := newAppACLManagedSurfaceScope(input.Contract)
	if err != nil {
		return fmt.Errorf("compile app ACL managed surface scope: %w", err)
	}
	managedSchemas := make(map[string]struct{}, len(scope.schemaNames))
	for _, schemaName := range scope.schemaNames {
		managedSchemas[schemaName] = struct{}{}
	}
	for _, defaultACL := range snapshot.DefaultACLs {
		_, managedSchema := managedSchemas[defaultACL.SchemaName]
		if defaultACL.OwnerRole == input.MigratorRole && (defaultACL.SchemaName == "" || managedSchema) {
			return fmt.Errorf("default ACL drift for migrator owner %q and grantee %q", defaultACL.OwnerRole, defaultACL.Grantee)
		}
	}
	if err := verifyAppACLEffectiveCatalogFunctions(snapshot.Functions, input.Contract.ExpectedFunctions); err != nil {
		return err
	}
	if err := verifyAppACLEffectiveCatalogPrivileges("direct", snapshot.DirectPrivileges, input.Contract, presentAuxiliaryRoles); err != nil {
		return err
	}
	if err := verifyAppACLEffectiveCatalogPrivileges("effective", snapshot.EffectivePrivileges, input.Contract, presentAuxiliaryRoles); err != nil {
		return err
	}
	return nil
}

func verifyAppACLEffectiveCatalogPGCryptoExtensionR1(extension AppACLEffectiveCatalogExtensionR1) error {
	if extension.ExtensionName != "pgcrypto" {
		return fmt.Errorf("pgcrypto extension is missing")
	}
	if extension.SchemaName != appACLManagedInternalSchemaR1 {
		return fmt.Errorf("pgcrypto extension schema %q does not match required schema %q", extension.SchemaName, appACLManagedInternalSchemaR1)
	}
	return nil
}

func verifyAppACLManagedObjectOwners(
	owners []AppACLEffectiveCatalogObjectOwnerR1,
	input appACLEffectiveCatalogVerifierInput,
) error {
	expected := make(map[AppACLManagedObjectR1]struct{}, len(input.Contract.ManagedObjects))
	for _, object := range input.Contract.ManagedObjects {
		expected[object] = struct{}{}
	}
	actual := make(map[AppACLManagedObjectR1]AppACLEffectiveCatalogObjectOwnerR1, len(owners))
	for _, owner := range owners {
		object := AppACLManagedObjectR1{
			ObjectClass:    owner.ObjectClass,
			SchemaName:     owner.SchemaName,
			ObjectIdentity: owner.ObjectIdentity,
		}
		if _, wanted := expected[object]; !wanted {
			return fmt.Errorf("unexpected managed object owner for %s", appACLEffectiveCatalogObjectLabel(owner.SchemaName, owner.ObjectIdentity))
		}
		if _, duplicate := actual[object]; duplicate {
			return fmt.Errorf("duplicate managed object owner for %s", appACLEffectiveCatalogObjectLabel(owner.SchemaName, owner.ObjectIdentity))
		}
		actual[object] = owner
	}
	for object := range expected {
		if _, found := actual[object]; !found {
			return fmt.Errorf("managed object owner is missing for %s", appACLEffectiveCatalogObjectLabel(object.SchemaName, object.ObjectIdentity))
		}
	}

	databaseObject := AppACLManagedObjectR1{ObjectClass: AppACLObjectClassDatabase, ObjectIdentity: input.Contract.DatabaseName}
	databaseOwner := actual[databaseObject]
	if databaseOwner.OwnerRole != input.MigratorRole {
		return fmt.Errorf("managed database owner %q for %s does not match migrator role %q", databaseOwner.OwnerRole, databaseObject.ObjectIdentity, input.MigratorRole)
	}
	for _, object := range input.Contract.ManagedObjects {
		owner := actual[object]
		if input.bootstrapOwner != "" && sourceRecoveryManagedObject(object) {
			if owner.OwnerRole != input.bootstrapOwner {
				return fmt.Errorf("source recovery object %s has unexpected owner %q", appACLEffectiveCatalogObjectLabel(object.SchemaName, object.ObjectIdentity), owner.OwnerRole)
			}
			continue
		}
		if object.ObjectClass == AppACLObjectClassSchema && object.SchemaName == appACLManagedPublicSchemaR1 && object.ObjectIdentity == appACLManagedPublicSchemaR1 && owner.OwnerRole == appACLEffectiveCatalogPublicSchemaDatabaseOwnerRoleR1 {
			// PostgreSQL's bootstrap public schema is commonly owned by the
			// predefined pg_database_owner role. The exact database owner check
			// above binds that dynamic owner to this direct migrator snapshot.
			continue
		}
		if owner.OwnerRole != input.MigratorRole {
			if object.ObjectClass == AppACLObjectClassSchema && object.SchemaName == appACLManagedPublicSchemaR1 && object.ObjectIdentity == appACLManagedPublicSchemaR1 {
				return fmt.Errorf("managed public schema owner %q does not match migrator role %q or pg_database_owner", owner.OwnerRole, input.MigratorRole)
			}
			return fmt.Errorf("managed object owner %q for %s does not match migrator role %q", owner.OwnerRole, appACLEffectiveCatalogObjectLabel(object.SchemaName, object.ObjectIdentity), input.MigratorRole)
		}
	}
	return nil
}

func verifyAppACLEffectiveCatalogFunctions(
	functions []AppACLEffectiveCatalogFunctionR1,
	expected []appACLEffectiveCatalogFunctionContract,
) error {
	for _, want := range expected {
		name, arguments, found := strings.Cut(want.Identity, "(")
		if !found || !strings.HasSuffix(arguments, ")") {
			return fmt.Errorf("invalid expected function identity %q.%q", want.SchemaName, want.Identity)
		}
		arguments = strings.TrimSuffix(arguments, ")")
		qualifiedIdentity := want.SchemaName + "." + want.Identity
		matches := make([]AppACLEffectiveCatalogFunctionR1, 0, 1)
		for _, function := range functions {
			if function.SchemaName == want.SchemaName && function.Name == name {
				matches = append(matches, function)
			}
		}
		if len(matches) != 1 {
			return fmt.Errorf("function %q has %d overloads, want exactly one", qualifiedIdentity, len(matches))
		}
		function := matches[0]
		if function.Identity != qualifiedIdentity || function.IdentityArguments != arguments {
			return fmt.Errorf("function %q does not have the exact identity", qualifiedIdentity)
		}
		if function.OwnerRole != want.OwnerRole {
			return fmt.Errorf("function %q owner %q does not match migrator role %q", qualifiedIdentity, function.OwnerRole, want.OwnerRole)
		}
		if function.Kind != want.Kind {
			return fmt.Errorf("function %q has prokind %q, want %s", qualifiedIdentity, function.Kind, want.Kind)
		}
		if function.SecurityDefiner != want.SecurityDefiner {
			if want.SecurityDefiner {
				return fmt.Errorf("function %q must be SECURITY DEFINER", qualifiedIdentity)
			}
			return fmt.Errorf("function %q must be SECURITY INVOKER", qualifiedIdentity)
		}
		if !reflect.DeepEqual(function.Config, want.Config) {
			return fmt.Errorf("function %q configuration %#v does not match expected %#v", qualifiedIdentity, function.Config, want.Config)
		}
	}
	return nil
}

func verifyAppACLEffectiveCatalogPrivileges(
	kind string,
	observed []AppACLEffectiveCatalogPrivilegeObservationR1,
	contract appACLEffectiveCatalogContract,
	presentAuxiliaryRoles map[string]struct{},
) error {
	bindings := make(map[string]AppACLSubject, len(contract.RoleBindings))
	for _, binding := range contract.RoleBindings {
		bindings[binding.CatalogRole] = binding.Subject
	}
	knownRoles := make(map[string]struct{}, len(bindings)+len(contract.AuxiliaryPrivileges))
	for role := range bindings {
		knownRoles[role] = struct{}{}
	}
	for _, privilege := range contract.AuxiliaryPrivileges {
		knownRoles[privilege.CatalogRole] = struct{}{}
	}
	expected := make(map[AppACLEffectiveCatalogPrivilegeObservationR1]struct{}, len(contract.Privileges)+len(contract.AuxiliaryPrivileges))
	for _, privilege := range contract.Privileges {
		role := ""
		for candidate, subject := range bindings {
			if subject == privilege.Subject {
				role = candidate
				break
			}
		}
		expected[AppACLEffectiveCatalogPrivilegeObservationR1{
			Grantee:        role,
			ObjectClass:    privilege.ObjectClass,
			SchemaName:     privilege.SchemaName,
			ObjectIdentity: privilege.ObjectIdentity,
			ColumnName:     privilege.ColumnName,
			Privilege:      privilege.Privilege,
			GrantOption:    privilege.GrantOption,
		}] = struct{}{}
	}
	for _, privilege := range contract.AuxiliaryPrivileges {
		if _, present := presentAuxiliaryRoles[privilege.CatalogRole]; !present {
			continue
		}
		expected[AppACLEffectiveCatalogPrivilegeObservationR1{
			Grantee:        privilege.CatalogRole,
			ObjectClass:    privilege.ObjectClass,
			SchemaName:     privilege.SchemaName,
			ObjectIdentity: privilege.ObjectIdentity,
			Privilege:      privilege.Privilege,
			GrantOption:    privilege.GrantOption,
		}] = struct{}{}
	}
	actual := make(map[AppACLEffectiveCatalogPrivilegeObservationR1]struct{}, len(observed))
	for _, observation := range observed {
		if observation.Grantee == appACLEffectiveCatalogPublicGranteeR1 {
			return fmt.Errorf("PUBLIC has %s %s privilege on %s", kind, observation.Privilege, appACLEffectiveCatalogObjectLabel(observation.SchemaName, observation.ObjectIdentity))
		}
		if _, knownRole := knownRoles[observation.Grantee]; !knownRole {
			return fmt.Errorf("%s app ACL privilege has unknown grantee %q", kind, observation.Grantee)
		}
		if observation.GrantOption {
			return fmt.Errorf("%s app ACL privilege has grant option for %q", kind, observation.Grantee)
		}
		if _, wanted := expected[observation]; !wanted {
			return fmt.Errorf("unexpected %s app ACL privilege for %q on %s", kind, observation.Grantee, appACLEffectiveCatalogObjectLabel(observation.SchemaName, observation.ObjectIdentity))
		}
		if _, duplicate := actual[observation]; duplicate {
			return fmt.Errorf("duplicate %s app ACL privilege for %q on %s", kind, observation.Grantee, appACLEffectiveCatalogObjectLabel(observation.SchemaName, observation.ObjectIdentity))
		}
		actual[observation] = struct{}{}
	}
	for privilege := range expected {
		if _, found := actual[privilege]; !found {
			return fmt.Errorf("missing %s app ACL privilege for %q on %s", kind, privilege.Grantee, appACLEffectiveCatalogObjectLabel(privilege.SchemaName, privilege.ObjectIdentity))
		}
	}
	return nil
}

func appACLEffectiveCatalogObjectLabel(schemaName, objectIdentity string) string {
	if schemaName == "" {
		return objectIdentity
	}
	return schemaName + "." + objectIdentity
}
