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

func sourceRestoreReconcile(ctx context.Context, app *pgx.Conn, p sourceRestorePrepared, witness, recovery *sourceretirement.Authority, generation uint64) error {
	inventory, err := witness.Inventory(ctx)
	if err != nil || inventory.State.RecoveryID != p.RecoveryID || inventory.State.Generation != generation || inventory.State.Mode != "recovering" {
		return errSourceRestore
	}
	for _, blocker := range inventory.LegacyBlockers {
		if blocker.Unlocatable {
			return errSourceRestore
		}
	}
	known := make(map[sourceretirement.SourceKey]sourceretirement.Terminal, len(inventory.Terminals))
	for _, terminal := range inventory.Terminals {
		known[terminal.Source] = terminal
	}
	bySource := make(map[sourceretirement.SourceKey][]sourceretirement.Prepare)
	var ordered []sourceretirement.SourceKey
	for _, prepare := range inventory.Prepares {
		if _, ok := bySource[prepare.Source]; !ok {
			ordered = append(ordered, prepare.Source)
		}
		bySource[prepare.Source] = append(bySource[prepare.Source], prepare)
	}
	var matched int
	for _, source := range ordered {
		var retirement string
		var origin uint64
		var fingerprint, barrier, lastLive, floor []byte
		err := app.QueryRow(ctx, `select retirement_id,origin_generation,request_fingerprint,barrier_digest,last_live,final_floor
			from public.source_retirement_barriers where deployment_id=$1 and project_id=$2 and source_kind=$3 and source_id=$4`,
			source.DeploymentID, string(source.ProjectID), string(source.Kind), source.ID,
		).Scan(&retirement, &origin, &fingerprint, &barrier, &lastLive, &floor)
		terminal, covered := known[source]
		prepares := bySource[source]
		if errors.Is(err, pgx.ErrNoRows) {
			if covered {
				return errSourceRestore
			}
			if err := sourceRestoreMarkUnknown(ctx, app, p.RecoveryID, generation, source, prepares, recovery); err != nil {
				return err
			}
			continue
		}
		if err != nil || len(barrier) != 32 || origin == 0 || origin >= generation {
			return errSourceRestore
		}
		belongs := slices.ContainsFunc(prepares, func(prepare sourceretirement.Prepare) bool {
			return prepare.ID == retirement && prepare.OriginGeneration == origin && bytes.Equal(prepare.Fingerprint[:], fingerprint)
		})
		if !belongs {
			return errSourceRestore
		}
		if !covered {
			lastScope, err := recordauth.ParseCanonicalVisibilityScope(lastLive)
			if err != nil {
				return errSourceRestore
			}
			floorScope, err := recordauth.ParseCanonicalVisibilityScope(floor)
			if err != nil {
				return errSourceRestore
			}
			terminal, err = recovery.Finalize(ctx, p.RecoveryID, retirement, [32]byte(barrier), lastScope, floorScope)
			if err != nil {
				return errSourceRestore
			}
		}
		if terminal.RetirementID != retirement || terminal.OriginGeneration != origin || terminal.BarrierDigest != [32]byte(barrier) ||
			!bytes.Equal(terminal.LastLive.CanonicalBytes(), lastLive) || !bytes.Equal(terminal.FinalFloor.CanonicalBytes(), floor) {
			return errSourceRestore
		}
		canonical, err := sourceretirement.EncodeTerminal(terminal)
		if err != nil {
			return errSourceRestore
		}
		digest := sha256.Sum256(canonical)
		if _, err := app.Exec(ctx, `select record_platform_internal.source_compose_recovery_install_pin($1,$2,$3,$4,$5,$6,$7)`,
			p.RecoveryID, retirement, int64(origin), barrier, canonical, digest[:], int64(terminal.Sequence)); err != nil {
			return errSourceRestore
		}
		matched++
	}
	var rows int
	if err := app.QueryRow(ctx, `select count(*) from public.source_retirement_barriers`).Scan(&rows); err != nil || rows != matched {
		return errSourceRestore
	}
	return nil
}

func sourceRestoreMarkUnknown(ctx context.Context, app *pgx.Conn, rid string, generation uint64, source sourceretirement.SourceKey, prepares []sourceretirement.Prepare, recovery *sourceretirement.Authority) error {
	ids := make([]string, 0, len(prepares))
	for _, prepare := range prepares {
		if err := recovery.MarkCoverageUnknown(ctx, rid, prepare.ID); err != nil {
			return errSourceRestore
		}
		ids = append(ids, prepare.ID)
	}
	slices.Sort(ids)
	if _, err := app.Exec(ctx, `insert into public.source_retirement_coverage_unknown(project_id,source_kind,source_id,recovery_id,installed_generation,prepare_ids)
		select $1,$2,$3,$4,$5,$6 where exists(select 1 from public.source_authority_admission
			where singleton and mode='closed' and recovery_id=$4 and generation=$5)
		on conflict (project_id,source_kind,source_id) do nothing`, string(source.ProjectID), string(source.Kind), source.ID, rid, int64(generation), ids); err != nil {
		return errSourceRestore
	}
	var ok bool
	if err := app.QueryRow(ctx, `select recovery_id=$4 and installed_generation=$5 and prepare_ids=$6
		from public.source_retirement_coverage_unknown where project_id=$1 and source_kind=$2 and source_id=$3`,
		string(source.ProjectID), string(source.Kind), source.ID, rid, int64(generation), ids).Scan(&ok); err != nil || !ok {
		return errSourceRestore
	}
	return nil
}
