//go:build linux

package composerecovery

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// pg_dumpall's globals contain executable SQL. Only the ordinary Compose
// principals and their password verifiers are needed to restore this cluster.
// Parse its narrow output and generate our own SQL rather than forwarding it.
var restoreRoleLine = regexp.MustCompile(`^ALTER ROLE (postgres|houfeng_runtime|houfeng_platform_admin|houfeng_record_deletion_worker|houfeng_migrator|houfeng_records_authority) WITH (.+);$`)
var restoreVerifier = regexp.MustCompile(`^SCRAM-SHA-256\$[0-9]+:[A-Za-z0-9+/=]+\$[A-Za-z0-9+/=]+:[A-Za-z0-9+/=]+$`)
var restoreRestrict = regexp.MustCompile(`^\\(unrestrict|restrict) ([A-Za-z0-9]+)$`)

func restoreGlobals(r io.Reader) ([]byte, error) {
	roles := map[string]bool{
		"postgres": false, "houfeng_runtime": false, "houfeng_platform_admin": false,
		"houfeng_record_deletion_worker": false, "houfeng_migrator": false,
		"houfeng_records_authority": false,
	}
	created := make(map[string]bool, len(roles))
	verifiers := make(map[string]string, len(roles))
	body, err := io.ReadAll(io.LimitReader(r, (1<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(body) > 1<<20 {
		return nil, errors.New("globals exceed the supported size")
	}
	scanner := bufio.NewScanner(bytes.NewReader(body))
	scanner.Buffer(make([]byte, 4096), 128<<10)
	var restriction string
	closedRestriction := false
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "--") {
			continue
		}
		if marker := restoreRestrict.FindStringSubmatch(line); marker != nil {
			if marker[1] == "restrict" && restriction == "" && !closedRestriction {
				restriction = marker[2]
			} else if marker[1] == "unrestrict" && restriction == marker[2] && !closedRestriction {
				closedRestriction = true
			} else {
				return nil, errors.New("invalid globals restriction marker")
			}
			continue
		}
		switch line {
		case "SET default_transaction_read_only = off;", "SET client_encoding = 'UTF8';",
			"SET standard_conforming_strings = on;", "SELECT pg_catalog.set_config('search_path', '', false);",
			"SET check_function_bodies = false;", "SET xmloption = content;",
			"SET client_min_messages = warning;", "SET row_security = off;":
			continue
		}
		if strings.HasPrefix(line, "CREATE ROLE ") && strings.HasSuffix(line, ";") {
			name := strings.TrimSuffix(strings.TrimPrefix(line, "CREATE ROLE "), ";")
			if _, ok := roles[name]; !ok || created[name] {
				return nil, errors.New("globals contain an unexpected or duplicate role")
			}
			created[name] = true
			continue
		}
		match := restoreRoleLine.FindStringSubmatch(line)
		if match == nil || verifiers[match[1]] != "" {
			return nil, errors.New("globals contain an unsupported statement")
		}
		name, attrs := match[1], match[2]
		want := "NOSUPERUSER NOINHERIT NOCREATEROLE NOCREATEDB LOGIN NOREPLICATION NOBYPASSRLS"
		if name == "postgres" {
			want = "SUPERUSER INHERIT CREATEROLE CREATEDB LOGIN REPLICATION BYPASSRLS"
		}
		attrs = strings.TrimSuffix(attrs, " VALID UNTIL 'infinity'")
		if !strings.HasPrefix(attrs, want+" PASSWORD '") || !strings.HasSuffix(attrs, "'") {
			return nil, fmt.Errorf("unsupported attributes for role %s", name)
		}
		verifier := strings.TrimSuffix(strings.TrimPrefix(attrs, want+" PASSWORD '"), "'")
		if !restoreVerifier.MatchString(verifier) {
			return nil, fmt.Errorf("invalid password verifier for role %s", name)
		}
		verifiers[name] = verifier
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if restriction != "" && !closedRestriction {
		return nil, errors.New("incomplete globals restriction marker")
	}
	var sql bytes.Buffer
	for _, name := range []string{"postgres", "houfeng_runtime", "houfeng_platform_admin", "houfeng_record_deletion_worker", "houfeng_migrator", "houfeng_records_authority"} {
		if !created[name] || verifiers[name] == "" {
			return nil, fmt.Errorf("globals missing role %s", name)
		}
		if name != "postgres" {
			fmt.Fprintf(&sql, "CREATE ROLE %s WITH LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;\n", name)
		}
		fmt.Fprintf(&sql, "ALTER ROLE %s PASSWORD '%s';\n", name, verifiers[name])
	}
	return sql.Bytes(), nil
}
