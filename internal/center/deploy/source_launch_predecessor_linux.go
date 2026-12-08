//go:build linux

package deploy

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"path/filepath"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/recordauthority"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/sourceretirement"
	"houfeng/internal/center/store/migrate"
)

// sourceLaunchPredecessor is the immutable, secret-free observation sealed for
// the original enrollment. The launch gate's open/closed state is deliberately
// excluded: closing that same registration does not change its identity.
type sourceLaunchPredecessor struct {
	Revision                int64  `json:"revision"`
	ManifestSHA256          string `json:"manifest_sha256"`
	RuntimeRole             string `json:"runtime_role"`
	WorkerRole              string `json:"worker_role"`
	Activation              []byte `json:"activation"`
	ActivationReceiptSHA256 string `json:"activation_receipt_sha256"`
	CenterBinding           []byte `json:"center_binding"`
	ProcessorBinding        []byte `json:"processor_binding"`
}

// readSourceLaunchPredecessor observes the signed V1 authority, exact current
// APP catalog and its published registration without measuring host binaries.
// The caller holds the source guard; replay permits the already-installed
// source admission and the same registration after its gate has closed.
func readSourceLaunchPredecessor(ctx context.Context, app *pgxpool.Pool, work string, identity sourceretirement.DomainIdentity, deploymentID string, replay bool) (sourceLaunchPredecessor, bool, error) {
	var result sourceLaunchPredecessor
	fail := func() (sourceLaunchPredecessor, bool, error) {
		return sourceLaunchPredecessor{}, false, errSourceMaintenance
	}
	if ctx == nil || app == nil {
		return fail()
	}
	root := filepath.Join(work, "data", "records-authority")
	state, err := recordauthority.LoadComposeState(root)
	if errors.Is(err, recordauthority.ErrComposeStateAbsent) && !replay {
		return result, false, nil
	}
	if err != nil || string(state.DeploymentID) != deploymentID || recordauthority.VerifyActivationReceipt(root, state) != nil {
		return fail()
	}
	if state.MembershipVersion == 2 && state.MembershipRotation != nil {
		if replay || recordauthority.VerifyMembershipRotationReceipt(root, state) != nil {
			return fail()
		}
		return result, false, nil
	}
	if state.MembershipVersion != 1 || state.MembershipRotation != nil || len(state.Memberships) != 1 ||
		state.Memberships[0] != (recordauthority.ComposeMembership{InstanceID: "compose-center", InstanceKind: "api", Capability: "records.runtime", DeploymentEpoch: 1, FenceContractVersion: 1, LoadBalancerAdmitted: true}) {
		return fail()
	}
	activation, err := state.ActivationCommand.MarshalBinary()
	if err != nil {
		return fail()
	}
	receipt, err := ordinaryReadAuthorityComponent(root, "activation-receipt.json", 16<<10)
	if err != nil || recordauthority.VerifyActivationReceipt(root, state) != nil {
		return fail()
	}

	tx, err := app.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return fail()
	}
	defer tx.Rollback(context.Background())
	var version int
	if tx.QueryRow(ctx, `select current_setting('server_version_num')::int`).Scan(&version) != nil || version < 160000 || version >= 170000 ||
		ledgerAppIdentity(ctx, tx, RecordLedgerApplicationIdentity{ID: identity.ID, SystemIdentifier: identity.SystemIdentifier, DatabaseName: identity.DatabaseName, DatabaseOID: identity.DatabaseOID, Epoch: identity.Epoch}) != nil {
		return fail()
	}
	snapshot, err := migrate.ReadOrdinaryComposeAppACLSnapshotInTransaction(ctx, tx)
	if err != nil || snapshot.Manifest.Head == nil || len(snapshot.Manifest.Manifests) == 0 {
		return fail()
	}
	// The trusted snapshot reader has verified these catalog shapes. They can
	// continue through enrollment, but cannot acquire a stock launch seal.
	ineligible := func() (sourceLaunchPredecessor, bool, error) {
		if replay || tx.Commit(ctx) != nil {
			return fail()
		}
		return result, false, nil
	}
	if snapshot.LegacyC80 || snapshot.LegacyC81 || snapshot.LegacyC82 {
		return ineligible()
	}
	latest := snapshot.Manifest.Manifests[len(snapshot.Manifest.Manifests)-1]
	privileges, err := migrate.ParseCanonicalPrivilegeSetBodyV2(latest.CanonicalPrivilegeSet)
	if err != nil || len(privileges.RoleBindings) != 3 {
		return fail()
	}
	roles := make(map[migrate.AppACLSubject]string, len(privileges.RoleBindings))
	for _, binding := range privileges.RoleBindings {
		roles[binding.Subject] = binding.CatalogRole
	}
	if latest.MigratorCatalogRole != composeMigratorRole || roles[migrate.AppACLSubjectCenterRuntime] != composeRuntimeRole || roles[migrate.AppACLSubjectPlatformAdmin] != composeAdminRole || roles[migrate.AppACLSubjectRecordDeletionWorker] != composeDeletionWorkerRole {
		return ineligible()
	}
	var opened bool
	var manifest []byte
	if tx.QueryRow(ctx, `select revision,opened,runtime_principal::text,worker_principal::text,manifest_digest,center_binding,processor_binding from record_platform_internal.record_birth_launch_state where singleton`).Scan(
		&result.Revision, &opened, &result.RuntimeRole, &result.WorkerRole, &manifest, &result.CenterBinding, &result.ProcessorBinding) != nil || result.Revision <= 0 || (!replay && !opened) ||
		result.RuntimeRole != composeRuntimeRole || result.WorkerRole != composeDeletionWorkerRole || !bytes.Equal(manifest, snapshot.Manifest.Head.ManifestDigest[:]) {
		return fail()
	}
	var stockMembership bool
	if tx.QueryRow(ctx, `select count(*)=1 and coalesce(bool_and(deployment_id=$1 and project_id='default' and instance_id='compose-center'),false) from public.deployment_membership`, deploymentID).Scan(&stockMembership) != nil || !stockMembership {
		return fail()
	}
	p := ordinaryPredecessorIntent{RegistryRevision: result.Revision, RegistryOpened: true, CenterLaunch: result.CenterBinding, ProcessorLaunch: result.ProcessorBinding}
	if sourceLaunchVerifyV1Projection(ctx, tx, p, state.ActivationCommand, replay, replay) != nil {
		return fail()
	}
	launchDir := filepath.Join(work, "data", "center-config")
	center, centerDigest, err := recordbirth.ReadPublishedLaunchBinding(filepath.Join(launchDir, composeCenterBirthLaunchFile), "center")
	if err != nil {
		return fail()
	}
	processor, processorDigest, err := recordbirth.ReadPublishedLaunchBinding(filepath.Join(launchDir, composeProcessorBirthLaunchFile), "content-processor")
	if err != nil {
		return fail()
	}
	pair, err := encodeComposeBirthLaunchPair(center, processor)
	other := processor
	other.ProcessKind, other.BinaryDigest = center.ProcessKind, center.BinaryDigest
	if err != nil || pair.centerDigest != centerDigest || pair.processorDigest != processorDigest || !bytes.Equal(pair.centerBytes, result.CenterBinding) || !bytes.Equal(pair.processorBytes, result.ProcessorBinding) ||
		other != center || center.DeploymentID != deploymentID || center.ActivationBundleDigest != state.ActivationCommand.ActivationBundleDigest || center.SourceGeneration != 0 || center.Witness != (sourceretirement.DomainIdentity{}) || center.BirthInstalled {
		return fail()
	}
	// Recheck both names and the signed receipt after the APP observation.
	_, centerAgain, err := recordbirth.ReadPublishedLaunchBinding(filepath.Join(launchDir, composeCenterBirthLaunchFile), "center")
	if err != nil || centerAgain != centerDigest {
		return fail()
	}
	_, processorAgain, err := recordbirth.ReadPublishedLaunchBinding(filepath.Join(launchDir, composeProcessorBirthLaunchFile), "content-processor")
	if err != nil || processorAgain != processorDigest {
		return fail()
	}
	receiptAgain, err := ordinaryReadAuthorityComponent(root, "activation-receipt.json", 16<<10)
	if err != nil || !bytes.Equal(receipt, receiptAgain) || recordauthority.VerifyActivationReceipt(root, state) != nil || tx.Commit(ctx) != nil {
		return fail()
	}
	result.ManifestSHA256 = hex.EncodeToString(snapshot.Manifest.Head.ManifestDigest[:])
	result.Activation = activation
	result.ActivationReceiptSHA256 = ordinaryDigestHex(receipt)
	return result, true, nil
}
