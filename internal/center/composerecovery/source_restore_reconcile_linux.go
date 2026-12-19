//go:build linux

package composerecovery

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/sourceretirement"
)

type sourceRestoreGroup struct {
	source                                sourceretirement.SourceKey
	prepares                              []sourceretirement.Prepare
	retirement                            string
	origin                                uint64
	fingerprint, barrier, lastLive, floor []byte
	lastScope, floorScope                 recordauth.VisibilityScope
	terminal                              *sourceretirement.Terminal
}

// sourceRestoreGroups validates all barriers and existing terminals before any
// witness mutation. Inventory itself is an authenticated chain snapshot.
func sourceRestoreGroups(ctx context.Context, app *pgx.Conn, p sourceRestorePrepared, capture sourceretirement.RecoveryCapture, inventory sourceretirement.RecoveryInventory, complete bool) ([]sourceRestoreGroup, error) {
	if capture.ValidateInventoryPrefix(inventory) != nil ||
		inventory.State.Mode != "recovering" || inventory.State.RecoveryID != p.RecoveryID ||
		inventory.State.Generation != capture.Generation+1 ||
		sourceRestoreCheckLegacyInventory(inventory, capture.DeploymentID) != nil {
		return nil, errSourceRestore
	}
	groups := make([]sourceRestoreGroup, 0)
	indexes := make(map[sourceretirement.SourceKey]int)
	for _, prepare := range inventory.Prepares {
		index, ok := indexes[prepare.Source]
		if !ok {
			index = len(groups)
			indexes[prepare.Source] = index
			groups = append(groups, sourceRestoreGroup{source: prepare.Source})
		}
		groups[index].prepares = append(groups[index].prepares, prepare)
	}
	for i := range inventory.Terminals {
		terminal := &inventory.Terminals[i]
		index, ok := indexes[terminal.Source]
		if !ok {
			return nil, errSourceRestore
		}
		groups[index].terminal = terminal
	}
	matched := 0
	for i := range groups {
		g := &groups[i]
		err := app.QueryRow(ctx, `select retirement_id, origin_generation, request_fingerprint, barrier_digest, last_live, final_floor
			from public.source_retirement_barriers
			where deployment_id=$1 and project_id=$2 and source_kind=$3 and source_id=$4`,
			g.source.DeploymentID, string(g.source.ProjectID), string(g.source.Kind), g.source.ID).Scan(&g.retirement, &g.origin, &g.fingerprint, &g.barrier, &g.lastLive, &g.floor)
		if errors.Is(err, pgx.ErrNoRows) {
			if g.terminal != nil {
				return nil, errSourceRestore
			}
			continue
		}
		if err != nil || len(g.barrier) != 32 || g.origin != capture.Generation ||
			!slices.ContainsFunc(g.prepares, func(prepare sourceretirement.Prepare) bool {
				return prepare.ID == g.retirement && prepare.OriginGeneration == g.origin &&
					bytes.Equal(prepare.Fingerprint[:], g.fingerprint)
			}) {
			return nil, errSourceRestore
		}
		g.lastScope, err = recordauth.ParseCanonicalVisibilityScope(g.lastLive)
		if err != nil {
			return nil, errSourceRestore
		}
		g.floorScope, err = recordauth.ParseCanonicalVisibilityScope(g.floor)
		if err != nil {
			return nil, errSourceRestore
		}
		if g.terminal != nil {
			t := g.terminal
			if t.RetirementID != g.retirement || t.OriginGeneration != g.origin ||
				t.BarrierDigest != [32]byte(g.barrier) ||
				!bytes.Equal(t.LastLive.CanonicalBytes(), g.lastLive) ||
				!bytes.Equal(t.FinalFloor.CanonicalBytes(), g.floor) {
				return nil, errSourceRestore
			}
		} else if complete {
			return nil, errSourceRestore
		}
		matched++
	}
	var count int
	if err := app.QueryRow(ctx, `select count(*) from public.source_retirement_barriers`).Scan(&count); err != nil || count != matched {
		return nil, errSourceRestore
	}
	expectedUnknown := make(map[string]struct{})
	for _, g := range groups {
		if g.retirement == "" {
			for _, prepare := range g.prepares {
				expectedUnknown[prepare.ID] = struct{}{}
			}
		}
	}
	for _, unknown := range inventory.Unknowns {
		if unknown.RecoveryID != p.RecoveryID || unknown.InstalledGeneration != capture.Generation+1 {
			return nil, errSourceRestore
		}
		if _, ok := expectedUnknown[unknown.RetirementID]; !ok {
			return nil, errSourceRestore
		}
		delete(expectedUnknown, unknown.RetirementID)
	}
	if complete && len(expectedUnknown) != 0 {
		return nil, errSourceRestore
	}
	return groups, nil
}

func sourceRestoreReconcile(ctx context.Context, app *pgx.Conn, p sourceRestorePrepared, witness, recovery *sourceretirement.Authority, capture sourceretirement.RecoveryCapture, begin []byte) (sourceretirement.Observation, error) {
	inventory, err := witness.Inventory(ctx)
	if err != nil {
		return sourceretirement.Observation{}, errSourceRestore
	}
	groups, err := sourceRestoreGroups(ctx, app, p, capture, inventory, false)
	if err != nil {
		return sourceretirement.Observation{}, err
	}
	if err := sourceRestoreClosedBoundary(ctx, app, p, capture, begin); err != nil {
		return sourceretirement.Observation{}, err
	}
	changed := false
	for _, g := range groups {
		if g.retirement == "" {
			if err := sourceRestoreMarkUnknown(ctx, app, p.RecoveryID, capture.Generation+1, g.source, g.prepares, recovery); err != nil {
				return sourceretirement.Observation{}, err
			}
			changed = true
		} else if g.terminal == nil {
			if _, err := recovery.Finalize(ctx, p.RecoveryID, g.retirement, [32]byte(g.barrier), g.lastScope, g.floorScope); err != nil {
				return sourceretirement.Observation{}, err
			}
			changed = true
		}
	}
	if changed {
		inventory, err = witness.Inventory(ctx)
		if err != nil {
			return sourceretirement.Observation{}, errSourceRestore
		}
		groups, err = sourceRestoreGroups(ctx, app, p, capture, inventory, true)
		if err != nil {
			return sourceretirement.Observation{}, err
		}
	}
	if err := sourceRestorePins(ctx, app, p, capture, begin, inventory, groups, true); err != nil {
		return sourceretirement.Observation{}, err
	}
	return inventory.State, nil
}

func sourceRestoreMarkUnknown(ctx context.Context, app *pgx.Conn, rid string, generation uint64, source sourceretirement.SourceKey, prepares []sourceretirement.Prepare, recovery *sourceretirement.Authority) error {
	ids := make([]string, 0, len(prepares))
	for _, prepare := range prepares {
		if err := recovery.MarkCoverageUnknown(ctx, rid, prepare.ID); err != nil {
			return err
		}
		ids = append(ids, prepare.ID)
	}
	slices.Sort(ids)
	if _, err := app.Exec(ctx, `insert into public.source_retirement_coverage_unknown
			(project_id, source_kind, source_id, recovery_id, installed_generation, prepare_ids)
		select $1,$2,$3,$4,$5,$6 where exists (
			select 1 from public.source_authority_admission
			where singleton and mode='closed' and recovery_id=$4 and generation=$5)
		on conflict (project_id,source_kind,source_id) do nothing`,
		string(source.ProjectID), string(source.Kind), source.ID, rid, int64(generation), ids); err != nil {
		return errSourceRestore
	}
	var ok bool
	if err := app.QueryRow(ctx, `select recovery_id=$4 and installed_generation=$5 and prepare_ids=$6 from public.source_retirement_coverage_unknown where project_id=$1 and source_kind=$2 and source_id=$3`, string(source.ProjectID), string(source.Kind), source.ID, rid, int64(generation), ids).Scan(&ok); err != nil || !ok {
		return errSourceRestore
	}
	return nil
}

type sourceRestoreQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func sourceRestoreClosedBoundary(ctx context.Context, db sourceRestoreQuerier, p sourceRestorePrepared, capture sourceretirement.RecoveryCapture, begin []byte) error {
	var ok bool
	err := db.QueryRow(ctx, `select a.request=$1::jsonb and s.mode='closed' and s.recovery_id=$2
		and s.generation=$3 and s.deployment_id=$4
		and s.coverage_seal is null and s.credential_manifest_digest is null and s.namespace_handoff_digest is null
		and (s.witness_domain_id,s.witness_system_identifier,s.witness_database_oid::text,s.witness_database_name,s.witness_identity_epoch::text)
		  =(a.request->'witness'->>'id',a.request->'witness'->>'system_identifier',a.request->'witness'->>'database_oid',a.request->'witness'->>'database_name',a.request->'witness'->>'epoch')
		and not l.opened and not exists(select 1 from record_platform_internal.source_compose_recovery_stage)
		and not exists(select 1 from record_platform_internal.source_compose_recovery_receipt)
		from record_platform_internal.source_compose_recovery_anchor a
		cross join public.source_authority_admission s
		cross join record_platform_internal.record_birth_launch_state l
		where a.singleton and s.singleton and l.singleton`,
		string(begin), p.RecoveryID, int64(capture.Generation+1), capture.DeploymentID).Scan(&ok)
	if err != nil || !ok {
		return errSourceRestore
	}
	return nil
}

// sourceRestorePins applies the authenticated suffix under the same bootstrap
// boundary as the shipped prefix installer, then checks the complete projection.
func sourceRestorePins(ctx context.Context, app *pgx.Conn, p sourceRestorePrepared, capture sourceretirement.RecoveryCapture, begin []byte, inventory sourceretirement.RecoveryInventory, groups []sourceRestoreGroup, install bool) error {
	opts := pgx.TxOptions{}
	if !install {
		opts.AccessMode = pgx.ReadOnly
	}
	tx, err := app.BeginTx(ctx, opts)
	if err != nil {
		return errSourceRestore
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, `set local search_path=pg_catalog`); err != nil {
		return errSourceRestore
	}
	if install {
		if _, err = tx.Exec(ctx, `select record_platform_internal.source_compose_recovery_bootstrap()`); err != nil {
			return errSourceRestore
		}
		if _, err = tx.Exec(ctx, `select 1 from public.source_authority_admission where singleton for update`); err != nil {
			return errSourceRestore
		}
		if _, err = tx.Exec(ctx, `select pg_advisory_xact_lock(1213154899,1)`); err != nil {
			return errSourceRestore
		}
	}
	if err := sourceRestoreClosedBoundary(ctx, tx, p, capture, begin); err != nil {
		return err
	}
	var ok bool
	bySource := make(map[sourceretirement.SourceKey]*sourceRestoreGroup, len(groups))
	unknownCount := 0
	for i := range groups {
		g := &groups[i]
		bySource[g.source] = g
		if g.retirement == "" {
			unknownCount++
			ids := make([]string, 0, len(g.prepares))
			for _, prepare := range g.prepares {
				ids = append(ids, prepare.ID)
			}
			slices.Sort(ids)
			err = tx.QueryRow(ctx, `select recovery_id=$4 and installed_generation=$5 and prepare_ids=$6 from public.source_retirement_coverage_unknown where project_id=$1 and source_kind=$2 and source_id=$3`, string(g.source.ProjectID), string(g.source.Kind), g.source.ID, p.RecoveryID, int64(capture.Generation+1), ids).Scan(&ok)
			if err != nil || !ok {
				return errSourceRestore
			}
		}
	}
	var count int
	if err = tx.QueryRow(ctx, `select count(*) from public.source_retirement_coverage_unknown`).Scan(&count); err != nil || count != unknownCount {
		return errSourceRestore
	}
	for _, terminal := range inventory.Terminals {
		g := bySource[terminal.Source]
		canonical, err := sourceretirement.EncodeTerminal(terminal)
		if err != nil {
			return errSourceRestore
		}
		hash := sha256.Sum256(canonical)
		args := []any{p.RecoveryID, terminal.RetirementID, int64(terminal.OriginGeneration), terminal.BarrierDigest[:], canonical, hash[:], int64(terminal.Sequence), string(terminal.Source.ProjectID), string(terminal.Source.Kind), terminal.Source.ID, g.fingerprint}
		if install && terminal.Sequence <= capture.TerminalSequence {
			if _, err = tx.Exec(ctx, `select record_platform_internal.source_compose_recovery_install_pin($1,$2,$3,$4,$5,$6,$7)`, args[:7]...); err != nil {
				return errSourceRestore
			}
		} else if terminal.Sequence > capture.TerminalSequence {
			// Eligibility is checked even on conflict and sealed replay, so an existing
			// pin cannot mask a failed barrier, canonical encoding, or unknown guard.
			err = tx.QueryRow(ctx, sourceRestoreSuffixEligibleSQL, args...).Scan(&ok)
			if err != nil || !ok {
				return errSourceRestore
			}
			if install {
				if _, err = tx.Exec(ctx, `insert into public.source_retirement_pins
						(project_id,source_kind,source_id,installed_generation,retirement_id,origin_generation,barrier_digest,canonical_terminal,terminal_hash,terminal_sequence)
					select b.project_id,b.source_kind,b.source_id,s.generation,b.retirement_id,b.origin_generation,b.barrier_digest,$2,$3,$4
					from public.source_retirement_barriers b cross join public.source_authority_admission s
					where b.retirement_id=$1 and s.singleton on conflict do nothing`,
					terminal.RetirementID, canonical, hash[:], int64(terminal.Sequence)); err != nil {
					return errSourceRestore
				}
			}
		}
		err = tx.QueryRow(ctx, `select retirement_id=$2 and origin_generation=$3 and barrier_digest=$4 and canonical_terminal=$5 and terminal_hash=$6 and terminal_sequence=$7 from public.source_retirement_pins where project_id=$8 and source_kind=$9 and source_id=$10 and installed_generation=(select generation from public.source_authority_admission where singleton and recovery_id=$1)`, args[:10]...).Scan(&ok)
		if err != nil || !ok {
			return errSourceRestore
		}
	}
	if err = tx.QueryRow(ctx, `select count(*) from public.source_retirement_pins where installed_generation=$1`, int64(capture.Generation+1)).Scan(&count); err != nil || count != len(inventory.Terminals) {
		return errSourceRestore
	}
	if err = tx.Commit(ctx); err != nil {
		return errSourceRestore
	}
	return nil
}

const sourceRestoreSuffixEligibleSQL = `select exists (
	select 1 from public.source_retirement_barriers b
	cross join record_platform_internal.source_compose_recovery_anchor a
	where a.singleton and a.request->>'recovery_id'=$1 and b.retirement_id=$2
		and b.origin_generation=$3 and b.barrier_digest=$4 and b.request_fingerprint=$11
		and b.project_id=$8 and b.source_kind=$9 and b.source_id=$10 and b.deployment_id=a.request->>'deployment_id'
		and not exists(select 1 from public.source_retirement_coverage_unknown u
			where (u.project_id,u.source_kind,u.source_id)=(b.project_id,b.source_kind,b.source_id))
		and $5::bytea = record_platform_internal.source_retirement_field(convert_to('HOUFENG-SOURCE-TERMINAL-V2','UTF8'))
			||int4send(2)||record_platform_internal.source_retirement_field(convert_to(a.request->'witness'->>'id','UTF8'))
			||record_platform_internal.source_retirement_field(convert_to(a.request->'witness'->>'system_identifier','UTF8'))
			||oidsend((a.request->'witness'->>'database_oid')::oid)||record_platform_internal.source_retirement_field(convert_to(a.request->'witness'->>'database_name','UTF8'))
			||int8send((a.request->'witness'->>'epoch')::bigint)||record_platform_internal.source_retirement_field(convert_to(b.deployment_id,'UTF8'))
			||record_platform_internal.source_retirement_field(convert_to(b.project_id,'UTF8'))||record_platform_internal.source_retirement_field(convert_to(b.source_kind,'UTF8'))
			||record_platform_internal.source_retirement_field(convert_to(b.source_id,'UTF8'))||record_platform_internal.source_retirement_field(convert_to(b.retirement_id,'UTF8'))
			||int8send(b.origin_generation)||record_platform_internal.source_retirement_field(b.barrier_digest)||record_platform_internal.source_retirement_field(b.last_live)
			||record_platform_internal.source_retirement_field(b.final_floor)||int8send($7::bigint)||record_platform_internal.source_retirement_field(substring($5::bytea from octet_length($5::bytea)-31 for 32))
		and record_platform_internal.digest($5::bytea,'sha256')=$6)`

func sourceRestoreVerifyCoverage(ctx context.Context, app *pgx.Conn, p sourceRestorePrepared, witness *sourceretirement.Authority, capture sourceretirement.RecoveryCapture, begin []byte, status sourceretirement.RecoveryStatus) error {
	inventory, err := witness.Inventory(ctx)
	if err != nil {
		return errSourceRestore
	}
	groups, err := sourceRestoreGroups(ctx, app, p, capture, inventory, true)
	if err != nil {
		return err
	}
	if err := sourceRestoreCompareSeal(p, capture, inventory.State, status); err != nil {
		return err
	}
	var ok bool
	if err := app.QueryRow(ctx, `select recovery_id=$1 and handoff_digest=$2 from record_platform_internal.source_compose_recovery_namespace where singleton`, p.RecoveryID, status.NamespaceHandoffDigest[:]).Scan(&ok); err != nil || !ok {
		return errSourceRestore
	}
	return sourceRestorePins(ctx, app, p, capture, begin, inventory, groups, false)
}

func sourceRestoreCompareSeal(p sourceRestorePrepared, capture sourceretirement.RecoveryCapture, head sourceretirement.Observation, status sourceretirement.RecoveryStatus) error {
	if status.ID != p.RecoveryID || status.Generation != capture.Generation+1 ||
		status.Phase != "coverage_sealed" || status.CoverageSeal == nil ||
		status.GuardDigest == nil || status.NamespaceHandoffDigest == nil ||
		status.PrepareHighWater == nil || *status.PrepareHighWater != capture.PrepareHighWater ||
		status.PrepareCount == nil || *status.PrepareCount != capture.PrepareCount ||
		status.PrepareDigest == nil || *status.PrepareDigest != capture.PrepareDigest ||
		status.TerminalSequence == nil || *status.TerminalSequence != head.HeadSequence ||
		status.TerminalHash == nil || *status.TerminalHash != head.HeadHash {
		return errSourceRestore
	}
	return nil
}
