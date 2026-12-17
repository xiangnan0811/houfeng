package store

import (
	"context"
	"encoding/hex"
	"errors"
	"testing"

	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recordplatform"
)

// These observations use each signed fixture's restricted Center login.
// Mutations use only its isolated bootstrap connection.
func TestPostgresIntegrationC88OrdinaryAuthority(t *testing.T) {
	ctx := context.Background()
	testOrdinaryAuthority(t, ctx, newC88RecordTrashFixture(t, ctx))
}

func TestPostgresIntegrationC89OrdinaryAuthority(t *testing.T) {
	ctx := context.Background()
	testOrdinaryAuthority(t, ctx, newC89RecordTrashFixture(t, ctx))
}

func testOrdinaryAuthority(t *testing.T, ctx context.Context, fixture *ClientCapabilityFixture) {
	t.Helper()
	deployment := fixture.Binding.DeploymentID
	reader, err := NewWitnessedRecordSubjectTombstoneReader(recordplatform.DeploymentID(deployment), recordauth.ProjectIDDefault, nil, fixture.Data.Runtime)
	if err != nil {
		t.Fatal(err)
	}
	observe := func() ([32]byte, bool, bool) {
		return ObserveOrdinaryAuthority(ctx, fixture.Data.Runtime, fixture.Data.Gate, reader, deployment, fixture.Binding.LaunchSHA256)
	}
	want, membership, witness := observe()
	if want == ([32]byte{}) || !membership || !witness {
		t.Fatalf("ordinary authority: identity=%x membership=%t witness=%t", want, membership, witness)
	}
	if _, err := reader.ResolveWitnessedRecordSubjectTombstone(ctx, recordauth.ProjectIDDefault, recordauth.SourceKindVPS, "vps_ffffffffffffffff"); !errors.Is(err, ErrWitnessedRecordSubjectTombstoneNotFound) {
		t.Fatalf("unenrolled source should be eligible: %v", err)
	}
	checkRecovered := func() {
		t.Helper()
		identity, membership, witness := observe()
		if identity != want || !membership || !witness {
			t.Fatalf("recovered authority: identity=%x membership=%t witness=%t", identity, membership, witness)
		}
	}
	fixture.Data.RefreshHeartbeat()
	checkRecovered()
	// The probe's rejected digest must not contaminate a pooled connection.
	var setting string
	var generation int64
	if err := fixture.Data.Runtime.QueryRow(ctx, `select current_setting('houfeng.birth_launch_digest'), public.source_application_admit()`).Scan(&setting, &generation); err != nil || setting != hex.EncodeToString(fixture.Binding.LaunchSHA256[:]) || generation != 0 {
		t.Fatalf("launch setting after observation: setting=%q generation=%d error=%v", setting, generation, err)
	}
	checkRecovered()
	if _, membership, witness := ObserveOrdinaryAuthority(ctx, fixture.Data.Runtime, fixture.Data.Gate, &WitnessedRecordSubjectTombstoneReader{}, deployment, fixture.Binding.LaunchSHA256); membership || witness {
		t.Fatal("uninitialized witness reader was accepted")
	}
	if _, membership, _ := ObserveOrdinaryAuthority(ctx, fixture.Data.Runtime, fixture.WorkerGate, reader, deployment, fixture.Binding.LaunchSHA256); membership {
		t.Fatal("processor gate was accepted as Center")
	}

	owner := fixture.Data.platform.db
	if _, err := owner.Exec(ctx, `update public.deployment_membership set heartbeat_expires_at=created_at+interval '1 microsecond' where instance_id='compose-processor'`); err != nil {
		t.Fatal(err)
	}
	if _, membership, _ := observe(); membership {
		t.Fatal("expired processor membership was accepted")
	}
	fixture.Data.RefreshHeartbeat()
	checkRecovered()

	// The legacy admission path accepts an unregistered login, even for a wrong
	// digest. The observation must distinguish it from registered admission.
	if _, err := owner.Exec(ctx, `update record_platform_internal.record_birth_launch_state set runtime_principal='unregistered_fixture' where singleton`); err != nil {
		t.Fatal(err)
	}
	if _, membership, _ := observe(); membership {
		t.Fatal("missing login registration was accepted")
	}
	if _, err := owner.Exec(ctx, `update record_platform_internal.record_birth_launch_state set runtime_principal=$1::name where singleton`, fixture.Data.platform.runtime); err != nil {
		t.Fatal(err)
	}
	checkRecovered()

	cases := []struct {
		name, insert, table, trigger string
	}{
		{"enrollment", `insert into public.source_authority_admission(singleton,deployment_id,witness_domain_id,witness_system_identifier,witness_database_oid,witness_database_name,witness_identity_epoch,generation,mode) values(true,$1,'rd-'||repeat('a',64),'1',1,'fixture',1,1,'active')`, "public.source_authority_admission", ""},
		{"barrier", `insert into public.source_retirement_barriers(project_id,source_kind,source_id,deployment_id,retirement_id,origin_generation,request_fingerprint,actor_id,expected_source_revision,last_live,final_floor,barrier_digest) values('default','vps','vps_ffffffffffffffff',$1,'fixture',1,decode(repeat('01',32),'hex'),'usr_fixture','x'::bytea,'x'::bytea,'x'::bytea,decode(repeat('02',32),'hex'))`, "public.source_retirement_barriers", "source_retirement_barriers_immutable"},
		{"old_generation_pin", `insert into public.source_retirement_pins(project_id,source_kind,source_id,installed_generation,retirement_id,origin_generation,barrier_digest,canonical_terminal,terminal_hash,terminal_sequence) values('default','vps','vps_ffffffffffffffff',1,'fixture',1,decode(repeat('02',32),'hex'),'x'::bytea,decode(repeat('03',32),'hex'),1)`, "public.source_retirement_pins", "source_retirement_pins_immutable"},
		{"unknown_coverage", `insert into public.source_retirement_coverage_unknown(project_id,source_kind,source_id,recovery_id,installed_generation,prepare_ids) values('default','vps','vps_ffffffffffffffff','fixture',1,array['fixture'])`, "public.source_retirement_coverage_unknown", "source_retirement_coverage_unknown_immutable"},
		{"legacy_tombstone", `insert into public.source_deletion_tombstones(project_id,source_kind,source_id,authorization_floor_digest) values('default','vps','vps_ffffffffffffffff',decode(repeat('04',32),'hex'))`, "public.source_deletion_tombstones", ""},
		{"birth_lineage", `insert into record_platform_internal.record_birth_lineage(authority_id,lineage_id) values('rd-'||repeat('a',64),'bl-'||repeat('b',64))`, "record_platform_internal.record_birth_lineage", "record_birth_lineage_immutable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := []any{}
			if tc.name == "enrollment" || tc.name == "barrier" {
				args = append(args, deployment)
			}
			if _, err := owner.Exec(ctx, tc.insert, args...); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				tx, err := owner.Begin(ctx)
				if err != nil {
					t.Error(err)
					return
				}
				defer tx.Rollback(ctx)
				if tc.trigger != "" {
					if _, err = tx.Exec(ctx, `alter table `+tc.table+` disable trigger `+tc.trigger); err != nil {
						t.Error(err)
						return
					}
				}
				if _, err = tx.Exec(ctx, `delete from `+tc.table); err != nil {
					t.Error(err)
					return
				}
				if tc.trigger != "" {
					if _, err = tx.Exec(ctx, `alter table `+tc.table+` enable trigger `+tc.trigger); err != nil {
						t.Error(err)
						return
					}
				}
				if err = tx.Commit(ctx); err != nil {
					t.Error(err)
				}
			})
			if _, _, witness := observe(); witness {
				t.Fatal("contradictory source or birth history was accepted")
			}
			if tc.name == "legacy_tombstone" {
				if _, err := reader.ResolveWitnessedRecordSubjectTombstone(ctx, recordauth.ProjectIDDefault, recordauth.SourceKindVPS, "vps_ffffffffffffffff"); !errors.Is(err, ErrRecordSubjectUnavailable) {
					t.Fatalf("legacy source must remain unavailable: %v", err)
				}
				if _, err := reader.ResolveWitnessedRecordSubjectTombstone(ctx, recordauth.ProjectIDDefault, recordauth.SourceKindVPS, "vps_eeeeeeeeeeeeeeee"); !errors.Is(err, ErrWitnessedRecordSubjectTombstoneNotFound) {
					t.Fatalf("unrelated source should retain per-source eligibility: %v", err)
				}
			}
		})
		checkRecovered()
	}
}
