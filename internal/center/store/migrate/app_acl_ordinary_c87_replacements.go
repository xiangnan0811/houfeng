package migrate

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"
)

// Read the literal concatenations used by the embedded migration's guarded
// replacements. The expected body is reconstructed from pinned C81 bytes;
// the live function is used only as the value being checked.
func ordinaryC87ReplacementExpression(source string, anchor string) (string, int, error) {
	var result strings.Builder
	i := 0
	for {
		for i < len(source) && unicode.IsSpace(rune(source[i])) {
			i++
		}
		if i >= len(source) {
			return "", 0, fmt.Errorf("unterminated C87 replacement expression")
		}
		if strings.HasPrefix(source[i:], "anchor") {
			result.WriteString(anchor)
			i += len("anchor")
		} else {
			escape := false
			if strings.HasPrefix(source[i:], "E'") {
				escape = true
				i++
			}
			if source[i] != '\'' {
				return "", 0, fmt.Errorf("invalid C87 replacement expression")
			}
			i++
			closed := false
			for i < len(source) {
				if source[i] == '\'' {
					i++
					if i < len(source) && source[i] == '\'' {
						result.WriteByte('\'')
						i++
						continue
					}
					closed = true
					break
				}
				if escape && source[i] == '\\' {
					i++
					if i >= len(source) || source[i] != 'n' {
						return "", 0, fmt.Errorf("unsupported C87 replacement escape")
					}
					result.WriteByte('\n')
					i++
					continue
				}
				result.WriteByte(source[i])
				i++
			}
			if !closed {
				return "", 0, fmt.Errorf("unterminated C87 replacement literal")
			}
		}
		for i < len(source) && unicode.IsSpace(rune(source[i])) {
			i++
		}
		if i < len(source) && (source[i] == ';' || source[i] == ',' || source[i] == ')') {
			return result.String(), i + 1, nil
		}
		if !strings.HasPrefix(source[i:], "||") {
			return "", 0, fmt.Errorf("invalid C87 replacement concatenation")
		}
		i += 2
	}
}

func ordinaryC87ReplacedBody(migration, body, signature string) (string, error) {
	marker := "definition:=pg_get_functiondef('" + signature + "'::regprocedure);"
	start := strings.Index(migration, marker)
	if start < 0 || strings.Count(migration, marker) != 1 {
		return "", fmt.Errorf("missing unique C87 replacement for %s", signature)
	}
	segment := migration[start+len(marker):]
	if end := strings.Index(segment, "definition:=pg_get_functiondef("); end >= 0 {
		segment = segment[:end]
	}
	count := 0
	for {
		at := strings.Index(segment, "anchor:=")
		if at < 0 {
			break
		}
		segment = segment[at+len("anchor:="):]
		anchor, used, err := ordinaryC87ReplacementExpression(segment, "")
		if err != nil {
			return "", err
		}
		segment = segment[used:]
		at = strings.Index(segment, "replacement:=")
		if at < 0 {
			return "", fmt.Errorf("missing C87 replacement expression for %s", signature)
		}
		segment = segment[at+len("replacement:="):]
		replacement, used, err := ordinaryC87ReplacementExpression(segment, anchor)
		if err != nil {
			return "", err
		}
		segment = segment[used:]
		if anchor == "" || strings.Count(body, anchor) != 1 {
			return "", fmt.Errorf("C87 predecessor body mismatch for %s", signature)
		}
		body = strings.Replace(body, anchor, replacement, 1)
		count++
	}
	if count == 0 {
		return "", fmt.Errorf("missing C87 replacement anchors for %s", signature)
	}
	return body, nil
}

func verifyOrdinaryC87ReplacementBody(ctx context.Context, tx pgx.Tx, signature, owner, body string) error {
	qualified, args, _ := strings.Cut(signature, "(")
	schema, name, _ := strings.Cut(qualified, ".")
	args = strings.ReplaceAll(strings.TrimSuffix(args, ")"), ",", ", ")
	var valid bool
	err := tx.QueryRow(ctx, `select exists(select 1 from pg_catalog.pg_proc p join pg_catalog.pg_namespace n on n.oid=p.pronamespace
		where n.nspname=$1 and p.proname=$2 and pg_catalog.oidvectortypes(p.proargtypes)=$3
		and pg_catalog.pg_get_userbyid(p.proowner)=$4 and p.prosecdef
		and p.proconfig=array['search_path=pg_catalog']::text[]
		and pg_catalog.encode(pg_catalog.sha256(pg_catalog.convert_to(p.prosrc,'UTF8')),'hex')=$5)`, schema, name, args, owner, composeMembershipBodyHash(body)).Scan(&valid)
	if err != nil {
		return fmt.Errorf("read C87 replacement %s: %w", signature, err)
	}
	if !valid {
		return fmt.Errorf("C87 replacement %s differs from embedded source", signature)
	}
	return nil
}

func verifyOrdinaryComposeC87BarrierBodies(ctx context.Context, tx pgx.Tx, migration, predecessor, owner string) error {
	for _, entry := range []struct{ name, signature string }{
		{"record_platform_internal.record_portability_v1_gc_barrier_impl", "record_platform_internal.record_portability_v1_gc_barrier_impl(text,uuid,uuid,text,text,text,bytea)"},
		{"record_platform_internal.record_portability_v1_gc_barrier", "record_platform_internal.record_portability_v1_gc_barrier(text,uuid,uuid,text,text,text)"},
	} {
		body, err := composeMembershipSQLBody(predecessor, entry.name)
		if err != nil {
			return err
		}
		marker := "definition:=pg_get_functiondef('" + entry.signature + "'::regprocedure);"
		at := strings.Index(migration, marker)
		if at < 0 || strings.Count(migration, marker) != 1 {
			return fmt.Errorf("missing C87 barrier compiler for %s", entry.signature)
		}
		segment := migration[at+len(marker):]
		if end := strings.Index(segment, "definition:=pg_get_functiondef("); end >= 0 {
			segment = segment[:end]
		}
		const replacement = "changed:=replace(definition,E'"
		at = strings.Index(segment, replacement)
		if at < 0 {
			return fmt.Errorf("missing C87 barrier replacement for %s", entry.signature)
		}
		segment = segment[at+len("changed:=replace(definition,"):]
		old, used, err := ordinaryC87ReplacementExpression(segment, "")
		if err != nil {
			return err
		}
		next, _, err := ordinaryC87ReplacementExpression(segment[used:], "")
		if err != nil {
			return err
		}
		if strings.Count(body, old) != 1 {
			return fmt.Errorf("C87 barrier predecessor mismatch for %s", entry.signature)
		}
		body = strings.Replace(body, old, next, 1)
		if err := verifyOrdinaryC87ReplacementBody(ctx, tx, entry.signature, owner, body); err != nil {
			return err
		}
	}
	return nil
}

func verifyOrdinaryComposeC87TerminalBodies(ctx context.Context, tx pgx.Tx, migration, owner string) error {
	return verifyOrdinaryComposeC87TerminalBodiesWithPolicy(ctx, tx, migration, owner, false)
}

func verifyOrdinaryComposeC87TerminalBodiesWithPolicy(ctx context.Context, tx pgx.Tx, migration, owner string, policy bool) error {
	predecessor, err := composeMembershipMigrationText(recordDeletionSuccessorMigration)
	if err != nil {
		return err
	}
	for _, entry := range []struct{ name, signature string }{
		{"record_platform_internal.record_deletion_responsibilities_v2", "record_platform_internal.record_deletion_responsibilities_v2(text,text,text)"},
		{"record_platform_internal.record_deletion_verify_online_receipts", "record_platform_internal.record_deletion_verify_online_receipts(text,bytea,bigint)"},
		{"record_platform_internal.record_core_purge", "record_platform_internal.record_core_purge(bytea,bigint,boolean)"},
		{"public.record_deletion_finish_v2", "public.record_deletion_finish_v2(bytea)"},
		{"public.record_deletion_issue", "public.record_deletion_issue(bytea)"},
		{"public.record_deletion_inventory_lock", "public.record_deletion_inventory_lock(bytea)"},
		{"record_platform_internal.local_blob_adapter_purge_authority", "record_platform_internal.local_blob_adapter_purge_authority(bytea)"},
	} {
		body, err := composeMembershipSQLBody(predecessor, entry.name)
		if err != nil {
			return err
		}
		body, err = ordinaryC87ReplacedBody(migration, body, entry.signature)
		if err != nil {
			return err
		}
		if policy && entry.signature == "public.record_deletion_issue(bytea)" {
			body, err = ordinaryC88ManualIssuerBody(body)
			if err != nil {
				return err
			}
		}
		if err := verifyOrdinaryC87ReplacementBody(ctx, tx, entry.signature, owner, body); err != nil {
			return err
		}
	}
	return verifyOrdinaryComposeC87BarrierBodies(ctx, tx, migration, predecessor, owner)
}
