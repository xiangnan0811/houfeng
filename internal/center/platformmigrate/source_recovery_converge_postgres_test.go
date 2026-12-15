package platformmigrate

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestPostgresIntegrationSourceRecoveryAuthorityConvergence(t *testing.T) {
	ctx := context.Background()
	t.Run("exact_predecessor_and_repeat", func(t *testing.T) {
		f := newSourceAuthorityFixture(t)
		// Establish and observe the real 0003 predecessor before installing 0004.
		before, err := ProvisionSourceAuthority(ctx, f.db, f.roles)
		if err != nil {
			t.Fatal(err)
		}
		var count int
		var exists, oldExecute bool
		if err := f.db.QueryRow(ctx, `select (select count(*) from public.schema_migrations),
			to_regclass('public.source_recovery_captures') is not null,
			has_function_privilege($1,'public.source_recovery_begin(text,bytea,name)','EXECUTE')`, f.roles.Provisioner).Scan(&count, &exists, &oldExecute); err != nil || count != 3 || exists || !oldExecute {
			t.Fatalf("predecessor ledger=%d recovery objects=%v old execute=%v error=%v", count, exists, oldExecute, err)
		}
		identity, err := ConvergeSourceRecoveryAuthority(ctx, f.db, f.roles)
		if err != nil || identity != before {
			t.Fatalf("converge identity=%+v error=%v", identity, err)
		}
		again, err := ConvergeSourceRecoveryAuthority(ctx, f.db, f.roles)
		if err != nil || again != before {
			t.Fatalf("repeat identity=%+v error=%v", again, err)
		}
		if err := f.db.QueryRow(ctx, `select (select count(*) from public.schema_migrations),
			to_regclass('public.source_recovery_captures') is not null,
			has_function_privilege($1,'public.source_recovery_begin(text,bytea,name)','EXECUTE')`, f.roles.Provisioner).Scan(&count, &exists, &oldExecute); err != nil || count != 4 || !exists || oldExecute {
			t.Fatalf("successor ledger=%d recovery objects=%v old execute=%v error=%v", count, exists, oldExecute, err)
		}
		if _, err := ProvisionSourceAuthority(ctx, f.db, f.roles); err == nil {
			t.Fatal("ordinary provisioning accepted recovery successor")
		}
		for _, tc := range []struct {
			role, function string
			allowed        bool
		}{
			{f.roles.Provisioner, sourceRecoveryFunctions[0], true},
			{f.roles.Reader, sourceRecoveryFunctions[0], false},
			{f.roles.Producer, sourceRecoveryFunctions[0], false},
			{f.roles.Provisioner, sourceRecoveryFunctions[1], true},
			{f.roles.Reader, sourceRecoveryFunctions[1], false},
			{f.roles.Producer, sourceRecoveryFunctions[1], false},
			{f.roles.Provisioner, sourceRecoveryFunctions[2], true},
			{f.roles.Reader, sourceRecoveryFunctions[2], true},
			{f.roles.Producer, sourceRecoveryFunctions[2], false},
			{f.roles.Provisioner, sourceRecoveryFunctions[3], true},
			{f.roles.Reader, sourceRecoveryFunctions[3], true},
			{f.roles.Producer, sourceRecoveryFunctions[3], false},
		} {
			var allowed bool
			if err := f.db.QueryRow(ctx, `select has_function_privilege($1,$2,'EXECUTE')`, tc.role, tc.function).Scan(&allowed); err != nil || allowed != tc.allowed {
				t.Errorf("role %s function %s execute=%v want=%v error=%v", tc.role, tc.function, allowed, tc.allowed, err)
			}
		}
		// Drift must be rejected, never repaired on retry.
		f.exec(t, "grant execute on function "+sourceRecoveryFunctions[3]+" to "+pgx.Identifier{f.roles.Producer}.Sanitize())
		if _, err := ConvergeSourceRecoveryAuthority(ctx, f.db, f.roles); err == nil {
			t.Fatal("accepted unexpected successor ACL")
		}
		var retained bool
		if err := f.db.QueryRow(ctx, `select has_function_privilege($1,$2,'EXECUTE')`, f.roles.Producer, sourceRecoveryFunctions[3]).Scan(&retained); err != nil || !retained {
			t.Fatalf("ACL drift was repaired: retained=%v error=%v", retained, err)
		}
	})
	t.Run("mixed_predecessor", func(t *testing.T) {
		f := newSourceAuthorityFixture(t)
		f.provision(t)
		f.exec(t, `create table public.source_recovery_captures(id bigint)`)
		if _, err := ConvergeSourceRecoveryAuthority(ctx, f.db, f.roles); err == nil {
			t.Fatal("accepted recovery object on predecessor ledger")
		}
		var count int
		if err := f.db.QueryRow(ctx, `select count(*) from public.schema_migrations`).Scan(&count); err != nil || count != 3 {
			t.Fatalf("mixed predecessor ledger=%d error=%v", count, err)
		}
	})
	t.Run("successor_index_drift", func(t *testing.T) {
		f := newSourceAuthorityFixture(t)
		f.provision(t)
		if _, err := ConvergeSourceRecoveryAuthority(ctx, f.db, f.roles); err != nil {
			t.Fatal(err)
		}
		f.exec(t, `drop index public.source_recovery_captures_final_generation`)
		if _, err := ConvergeSourceRecoveryAuthority(ctx, f.db, f.roles); err == nil {
			t.Fatal("accepted missing final-capture uniqueness index")
		}
	})
	t.Run("fresh_is_not_provisioned", func(t *testing.T) {
		f := newSourceAuthorityFixtureWithPredecessor(t, false)
		if _, err := ConvergeSourceRecoveryAuthority(ctx, f.db, f.roles); err == nil {
			t.Fatal("accepted fresh witness")
		}
		var present bool
		if err := f.db.QueryRow(ctx, `select to_regclass('public.schema_migrations') is not null`).Scan(&present); err != nil || present {
			t.Fatalf("fresh witness ledger=%v error=%v", present, err)
		}
	})
	t.Run("predecessor_checksum_drift", func(t *testing.T) {
		f := newSourceAuthorityFixture(t)
		f.provision(t)
		f.exec(t, `update public.schema_migrations set checksum=repeat('0',64) where name='0003_record_birth_authority.sql'`)
		if _, err := ConvergeSourceRecoveryAuthority(ctx, f.db, f.roles); err == nil || !strings.Contains(err.Error(), "checksum") {
			t.Fatalf("checksum drift error=%v", err)
		}
		var present bool
		if err := f.db.QueryRow(ctx, `select to_regclass('public.source_recovery_captures') is not null`).Scan(&present); err != nil || present {
			t.Fatalf("checksum drift created recovery schema=%v error=%v", present, err)
		}
	})
}
