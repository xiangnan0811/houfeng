//go:build linux

package composerecovery

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Even pg_dump --snapshot reads PostgreSQL sequences outside MVCC. Capture
// their original values during the cut and reapply them before target workers
// or sessions can allocate values.
const recoverySequenceList = `
select format('select json_build_object(''schema'', %L, ''name'', %L, ''last'', last_value, ''called'', is_called) from %I.%I',
  n.nspname, c.relname, n.nspname, c.relname)
from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
where c.relkind='S' and n.nspname in ('public','record_platform_internal')
order by n.nspname collate "C", c.relname collate "C"
\gexec
`

var recoverySequenceName = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

type recoverySequence struct {
	Schema string `json:"schema"`
	Name   string `json:"name"`
	Last   int64  `json:"last"`
	Called bool   `json:"called"`
}

func sequenceState(ctx context.Context, dbID string) ([]recoverySequence, error) {
	var output bytes.Buffer
	if err := recoverySequenceSQL(ctx, dbID, strings.NewReader(recoverySequenceList), &output); err != nil {
		return nil, errors.New("read PostgreSQL sequence state")
	}
	sequences := make([]recoverySequence, 0)
	scanner := bufio.NewScanner(&output)
	for scanner.Scan() {
		var sequence recoverySequence
		if err := json.Unmarshal(scanner.Bytes(), &sequence); err != nil || !validRecoverySequence(sequence) {
			return nil, errors.New("invalid ordinary PostgreSQL sequence")
		}
		sequences = append(sequences, sequence)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return sequences, nil
}

func recoverySequenceSQL(ctx context.Context, dbID string, input io.Reader, output io.Writer) error {
	return dockerIO(ctx, input, output, "exec", "-i", "--user", "postgres", dbID, "psql", "-X", "-qAt", "-w", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "houfeng")
}

func captureSequences(ctx context.Context, dbID, stageRoot string) error {
	sequences, err := sequenceState(ctx, dbID)
	if err != nil {
		return err
	}
	data, err := json.Marshal(sequences)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(stageRoot, "sequences.json"), data, 0600)
}

func restoreSequences(ctx context.Context, dbID, stageRoot string) error {
	data, err := readPrivateRecoveryFile(filepath.Join(stageRoot, "sequences.json"), 128<<10)
	if err != nil {
		return errors.New("missing private PostgreSQL sequence state")
	}
	var expected []recoverySequence
	if err := json.Unmarshal(data, &expected); err != nil || expected == nil {
		return errors.New("invalid PostgreSQL sequence state")
	}
	actual, err := sequenceState(ctx, dbID)
	if err != nil || len(actual) != len(expected) {
		return errors.New("restored PostgreSQL sequence inventory differs from backup")
	}
	var commands strings.Builder
	for index, entry := range expected {
		if !validRecoverySequence(entry) || entry.Schema != actual[index].Schema || entry.Name != actual[index].Name {
			return errors.New("restored PostgreSQL sequence identity differs from backup")
		}
		fmt.Fprintf(&commands, "select pg_catalog.setval('%s.%s'::regclass, %d, %t);\n", entry.Schema, entry.Name, entry.Last, entry.Called)
	}
	if err := recoverySequenceSQL(ctx, dbID, strings.NewReader(commands.String()), io.Discard); err != nil {
		return errors.New("restore PostgreSQL sequence state")
	}
	actual, err = sequenceState(ctx, dbID)
	if err != nil || len(actual) != len(expected) {
		return errors.New("verify restored PostgreSQL sequence state")
	}
	for index := range actual {
		if actual[index] != expected[index] {
			return errors.New("restored PostgreSQL sequence state differs from backup")
		}
	}
	return nil
}

func validRecoverySequence(sequence recoverySequence) bool {
	return (sequence.Schema == "public" || sequence.Schema == "record_platform_internal") && recoverySequenceName.MatchString(sequence.Name)
}
