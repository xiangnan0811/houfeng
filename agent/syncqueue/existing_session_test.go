package syncqueue

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestExistingSessionOnlyRequiresMatchingDurableAuthority(t *testing.T) {
	ctx := context.Background()
	store := newInternalStore(t)
	internalEnqueue(t, store)
	state, err := store.ReplayState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	path := store.path
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	original := internalBytes(t, store)
	for _, tc := range []struct{ name, session, producer string }{
		{"wrong session", "other", state.ProducerID},
		{"wrong producer", "session", "different-producer"},
		{"missing producer", "session", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate := NewFileStore(path, Options{})
			if err := candidate.OpenSession(ExistingSessionOnly(ctx, tc.producer), tc.session); err == nil {
				t.Fatal("mismatched authority accepted")
			}
			if !bytes.Equal(original, internalBytes(t, candidate)) {
				t.Fatal("rejection changed queue")
			}
		})
	}
	candidate := NewFileStore(path, Options{})
	if err := candidate.OpenSession(ExistingSessionOnly(ctx, state.ProducerID), "session"); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(original, internalBytes(t, candidate)) {
		t.Fatal("matching open rewrote queue")
	}
	competitor := NewFileStore(path, Options{})
	if err := competitor.OpenSession(ExistingSessionOnly(ctx, state.ProducerID), "session"); err == nil {
		t.Fatal("existing-only open bypassed flock")
	}
	if err := candidate.OpenSession(ExistingSessionOnly(ctx, "different-producer"), "session"); err == nil {
		t.Fatal("open store accepted different producer")
	}
	if err := candidate.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestExistingSessionOnlyRejectsMissingAndLegacyWithoutWriting(t *testing.T) {
	ctx := ExistingSessionOnly(context.Background(), "producer")
	root := t.TempDir()
	missing := filepath.Join(root, "missing", "queue.json")
	store := NewFileStore(missing, Options{})
	if err := store.OpenSession(ctx, "session"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing queue: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(missing)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("created missing directory: %v", err)
	}
	for _, content := range []string{"[]", `[{}]`, `{"version":2}`} {
		path := filepath.Join(root, "queue.json")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		store := NewFileStore(path, Options{})
		if err := store.OpenSession(ctx, "session"); err == nil {
			t.Fatal("legacy or corrupt queue accepted")
		}
		got, err := os.ReadFile(path)
		if err != nil || string(got) != content {
			t.Fatalf("rejection changed queue: %q %v", got, err)
		}
		if _, err := os.Stat(path + ".lock"); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("created lock for invalid queue: %v", err)
		}
	}
}
