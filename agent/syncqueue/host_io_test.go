package syncqueue

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"houfeng/internal/contracts/agentapi"
)

func ioRequest(values ...*agentapi.HostIODiagnostics) agentapi.SyncRequest {
	r := internalRequest()
	for _, value := range values {
		r.HostSamples = append(r.HostSamples, agentapi.HostSamplePayload{ObservedAt: r.Heartbeats[0].ObservedAt, Fingerprint: "fp", HostIO: value})
	}
	return r
}

func ioCrashReopen(t *testing.T, s *FileStore) *FileStore {
	t.Helper()
	path, opts := s.path, s.opts
	if err := s.releaseLock(); err != nil {
		t.Fatal(err)
	}
	next := NewFileStore(path, opts)
	if err := next.OpenSession(context.Background(), "session"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = next.Close() })
	return next
}

func ioList(t *testing.T, s *FileStore) []Entry {
	t.Helper()
	entries, err := s.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func TestHostIOOfflineReplayAndClone(t *testing.T) {
	for _, multi := range []bool{false, true} {
		t.Run(map[bool]string{false: "one", true: "multiple"}[multi], func(t *testing.T) {
			s := newInternalStore(t)
			value := &agentapi.HostIODiagnostics{DiskAwaitMS: new(0.0), IOPSISomePct: new(1.25)}
			r := ioRequest(value)
			if multi {
				r.HostSamples = append(r.HostSamples, agentapi.HostSamplePayload{Fingerprint: "fp"})
			}
			if _, err := s.EnqueueOffline(context.Background(), r); err != nil {
				t.Fatal(err)
			}
			*value.DiskAwaitMS = 99
			entries := ioList(t, s)
			io := entries[0].Request.HostSamples[0].HostIO
			if io == nil || io.DiskAwaitMS == nil || *io.DiskAwaitMS != 0 || io.DiskQueueDepth != nil || *io.IOPSISomePct != 1.25 {
				t.Fatalf("lost partial or zero diagnostics: %#v", io)
			}
			*io.DiskAwaitMS = 77
			backfilled := WithBackfilledFacts(entries[0].Request, true)
			*backfilled.HostSamples[0].HostIO.IOPSISomePct = 88
			s = ioCrashReopen(t, s)
			entries = ioList(t, s)
			io = entries[0].Request.HostSamples[0].HostIO
			if io == nil || *io.DiskAwaitMS != 0 || *io.IOPSISomePct != 1.25 || (multi && entries[0].Request.HostSamples[1].HostIO != nil) {
				t.Fatalf("wrong replay diagnostics: %#v", io)
			}
		})
	}
}

func TestHostIOGivesSpaceBackToCore(t *testing.T) {
	ctx := context.Background()
	for _, operation := range []string{"enqueue", "delete", "reserve"} {
		t.Run(operation, func(t *testing.T) {
			s := newInternalStore(t)
			id, err := s.EnqueueOffline(ctx, ioRequest(&agentapi.HostIODiagnostics{DiskQueueDepth: new(2.0)}))
			if err != nil {
				t.Fatal(err)
			}
			cache := s.path + ".host-io"
			if _, err := os.Stat(cache); err != nil {
				t.Fatal(err)
			}
			attempts := 0
			s.syncFile = func(f *os.File) error {
				attempts++
				if _, err := os.Stat(cache); err == nil {
					if operation == "reserve" {
						return syscall.EDQUOT
					}
					return syscall.ENOSPC
				}
				return f.Sync()
			}
			if err := internalMutations(s, id)[operation](); err != nil || attempts != 2 {
				t.Fatalf("attempts=%d err=%v", attempts, err)
			}
			s = ioCrashReopen(t, s)
			entries := ioList(t, s)
			want := map[string]int{"enqueue": 2, "delete": 0, "reserve": 1}[operation]
			if len(entries) != want || want > 0 && (entries[0].ID != id || entries[0].Request.HostSamples[0].HostIO != nil) {
				t.Fatalf("replay after space reclamation: %d entries", len(entries))
			}
			if operation == "reserve" {
				first, _, err := s.ReserveLiveSequences(ctx, agentapi.LiveSequenceReservation)
				if err != nil || first != agentapi.LiveSequenceReservation+1 {
					t.Fatalf("lost reservation: %d, %v", first, err)
				}
			}
		})
	}
}

func TestHostIOBudgetNeverEvictsCore(t *testing.T) {
	s := newInternalStore(t)
	ctx := context.Background()
	id, err := s.EnqueueOffline(ctx, ioRequest(&agentapi.HostIODiagnostics{DiskQueueDepth: new(2.0)}))
	if err != nil {
		t.Fatal(err)
	}
	s.opts.MaxBytes = len(internalBytes(t, s)) + 4
	if _, _, err := s.ReserveLiveSequences(ctx, 1024); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.path + ".host-io"); !os.IsNotExist(err) {
		t.Fatal("cache used reserved core space")
	}
	s = ioCrashReopen(t, s)
	if entries := ioList(t, s); len(entries) != 1 || entries[0].ID != id {
		t.Fatal("main batch was evicted")
	}
}

func TestHostIOBacklogCompactsWithoutRewritingEveryAck(t *testing.T) {
	s := newInternalStore(t)
	ctx := context.Background()
	for i := range 16 {
		if _, err := s.EnqueueOffline(ctx, ioRequest(&agentapi.HostIODiagnostics{DiskAwaitMS: new(float64(i))})); err != nil {
			t.Fatal(err)
		}
	}
	path := s.path + ".host-io"
	prior, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	rewrites := 0
	for i, e := range ioList(t, s) {
		if err := s.Delete(ctx, e.ID); err != nil {
			t.Fatal(err)
		}
		next, err := os.Stat(path)
		if i == 15 && os.IsNotExist(err) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if !os.SameFile(prior, next) {
			rewrites++
		}
		prior = next
	}
	if rewrites > 4 {
		t.Fatalf("16 ACKs caused %d cache rewrites", rewrites)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("cache survived final ACK: %v", err)
	}
}

func TestHostIOOnlineWritesOnlyWhenRetained(t *testing.T) {
	s := newInternalStore(t)
	ctx := context.Background()
	id, err := s.Enqueue(ctx, ioRequest(&agentapi.HostIODiagnostics{DiskAwaitMS: new(3.0)}))
	if err != nil {
		t.Fatal(err)
	}
	path := s.path + ".host-io"
	for range 3 {
		if len(ioList(t, s)) != 1 {
			t.Fatal("missing queued request")
		}
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("fresh online request wrote a cache: %v", err)
		}
	}
	if err := s.Delete(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("acknowledged request wrote a cache: %v", err)
	}
	id, err = s.Enqueue(ctx, ioRequest(&agentapi.HostIODiagnostics{DiskAwaitMS: new(4.0)}))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.MarkAttempt(ctx, id); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		_ = ioList(t, s)
		if err := s.Prune(ctx); err != nil {
			t.Fatal(err)
		}
	}
	s.PersistHostIO(ctx, id)
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(info, after) {
		t.Fatal("already persisted diagnostics were rewritten", err)
	}
	s = ioCrashReopen(t, s)
	if got := ioList(t, s)[0].Request.HostSamples[0].HostIO; got == nil || *got.DiskAwaitMS != 4 {
		t.Fatal("failed request diagnostics not restored", got)
	}
}

func TestHostIOOptionalDoesNotChangeCoreJSON(t *testing.T) {
	r := ioRequest(&agentapi.HostIODiagnostics{DiskAwaitMS: new(0.0)})
	with, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	r.HostSamples[0].HostIO = nil
	without, err := json.Marshal(r)
	if err != nil || !bytes.Equal(with, without) {
		t.Fatal("diagnostics changed main request JSON", err)
	}
}

func TestHostIODeferredCheckpoint(t *testing.T) {
	s := newInternalStore(t)
	ctx := context.Background()
	id, err := s.Enqueue(ctx, ioRequest(&agentapi.HostIODiagnostics{IOPSIFullPct: new(0.0)}))
	if err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	s.PersistHostIO(canceled, id)
	s = ioCrashReopen(t, s)
	value := ioList(t, s)[0].Request.HostSamples[0].HostIO
	if value == nil || value.IOPSIFullPct == nil || *value.IOPSIFullPct != 0 {
		t.Fatal("deferred diagnostics lost", value)
	}
}

func TestHostIOFailedEnqueueDoesNotChangeCache(t *testing.T) {
	s := newInternalStore(t)
	ctx := context.Background()
	request := ioRequest(&agentapi.HostIODiagnostics{DiskAwaitMS: new(1.0)})
	if _, err := s.EnqueueOffline(ctx, request); err != nil {
		t.Fatal(err)
	}
	before := internalBytes(t, s)
	cache, err := os.ReadFile(s.path + ".host-io")
	if err != nil {
		t.Fatal(err)
	}
	s.rename = func(string, string) error { return errors.New("injected failure") }
	if _, err := s.EnqueueOffline(ctx, request); err == nil {
		t.Fatal("enqueue unexpectedly succeeded")
	}
	if !bytes.Equal(before, internalBytes(t, s)) {
		t.Fatal("failed enqueue changed core")
	}
	if after, err := os.ReadFile(s.path + ".host-io"); err != nil || !bytes.Equal(cache, after) {
		t.Fatal("failed enqueue changed cache", err)
	}
	s.rename = os.Rename
	s = ioCrashReopen(t, s)
	if entries := ioList(t, s); len(entries) != 1 || entries[0].Request.HostSamples[0].HostIO == nil {
		t.Fatal("failed enqueue damaged surviving diagnostics")
	}
}

func TestHostIOSequenceReuseRequiresMatchingCore(t *testing.T) {
	s := newInternalStore(t)
	ctx := context.Background()
	empty := internalBytes(t, s)
	if _, err := s.EnqueueOffline(ctx, ioRequest(&agentapi.HostIODiagnostics{DiskAwaitMS: new(1.0)})); err != nil {
		t.Fatal(err)
	}
	cache, err := os.ReadFile(s.path + ".host-io")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.path, empty, 0o600); err != nil {
		t.Fatal(err)
	}
	// Simulate restoring an older core snapshot while stale cache bytes remain.
	s = ioCrashReopen(t, s)
	if len(ioList(t, s)) != 0 {
		t.Fatal("restored empty queue was altered")
	}
	r := ioRequest(nil)
	r.HostSamples[0].CPUUsagePct = 42
	if _, err := s.Enqueue(ctx, r); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.path+".host-io", cache, 0o600); err != nil {
		t.Fatal(err)
	}
	s = ioCrashReopen(t, s)
	if ioList(t, s)[0].Request.HostSamples[0].HostIO != nil {
		t.Fatal("stale cache attached to reused sequence")
	}
}

func TestHostIOCloseAndMultiSampleCheckpoint(t *testing.T) {
	for _, closeFirst := range []bool{false, true} {
		s := newInternalStore(t)
		r := ioRequest(&agentapi.HostIODiagnostics{DiskQueueDepth: new(2.0)})
		if !closeFirst {
			r.HostSamples = append(r.HostSamples, agentapi.HostSamplePayload{Fingerprint: "fp"})
		}
		if _, err := s.Enqueue(context.Background(), r); err != nil {
			t.Fatal(err)
		}
		if closeFirst {
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			if err := s.OpenSession(context.Background(), "session"); err != nil {
				t.Fatal(err)
			}
		} else {
			s = ioCrashReopen(t, s)
		}
		if got := ioList(t, s)[0].Request.HostSamples[0].HostIO; got == nil || *got.DiskQueueDepth != 2 {
			t.Fatal("missing retained diagnostics", got)
		}
	}
}

func TestHostIOAckPruneAndFailedCommit(t *testing.T) {
	s := newInternalStore(t)
	ctx := context.Background()
	id, err := s.EnqueueOffline(ctx, ioRequest(&agentapi.HostIODiagnostics{DiskAwaitMS: new(1.0)}))
	if err != nil {
		t.Fatal(err)
	}
	core := internalBytes(t, s)
	cache, err := os.ReadFile(s.path + ".host-io")
	if err != nil {
		t.Fatal(err)
	}
	fault := errors.New("rename failed")
	s.rename = func(string, string) error { return fault }
	if err := s.Delete(ctx, id); !errors.Is(err, fault) {
		t.Fatal("delete did not fail", err)
	}
	if !bytes.Equal(core, internalBytes(t, s)) {
		t.Fatal("failed delete changed core queue")
	}
	if current, err := os.ReadFile(s.path + ".host-io"); err != nil || !bytes.Equal(cache, current) {
		t.Fatal("failed delete changed diagnostics", err)
	}
	s.rename = os.Rename
	if err := s.DeleteMany(ctx, []string{id}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.path + ".host-io"); !os.IsNotExist(err) {
		t.Fatal("ack left cached diagnostics", err)
	}
	if _, err := s.EnqueueOffline(ctx, ioRequest(&agentapi.HostIODiagnostics{DiskAwaitMS: new(2.0)})); err != nil {
		t.Fatal(err)
	}
	s.SetNowForTest(func() time.Time { return time.Now().Add(100 * time.Hour) })
	if err := s.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	if len(ioList(t, s)) != 0 {
		t.Fatal("expired entry survived prune")
	}
	if _, err := os.Stat(s.path + ".host-io"); !os.IsNotExist(err) {
		t.Fatal("prune left cached diagnostics", err)
	}
}

func TestHostIOAmbiguousCommitDoesNotWriteCache(t *testing.T) {
	s := newInternalStore(t)
	ctx := context.Background()
	r := ioRequest(&agentapi.HostIODiagnostics{DiskAwaitMS: new(1.0)})
	if _, err := s.EnqueueOffline(ctx, r); err != nil {
		t.Fatal(err)
	}
	cache, err := os.ReadFile(s.path + ".host-io")
	if err != nil {
		t.Fatal(err)
	}
	s.syncDir = func(string) error { return errors.New("injected sync failure") }
	if _, err := s.EnqueueOffline(ctx, r); !errors.Is(err, ErrAmbiguousDurability) {
		t.Fatal("missing ambiguous result", err)
	}
	if current, err := os.ReadFile(s.path + ".host-io"); err != nil || !bytes.Equal(cache, current) {
		t.Fatal("ambiguous commit wrote optional cache", err)
	}
	s = ioCrashReopen(t, s)
	entries := ioList(t, s)
	if len(entries) != 2 || entries[0].Request.HostSamples[0].HostIO == nil || entries[1].Request.HostSamples[0].HostIO != nil {
		t.Fatal("ambiguous commit restored wrong diagnostics")
	}
}

func TestHostIOSessionChangeDiscardsCache(t *testing.T) {
	s := newInternalStore(t)
	ctx := context.Background()
	if _, err := s.EnqueueOffline(ctx, ioRequest(&agentapi.HostIODiagnostics{DiskAwaitMS: new(1.0)})); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.OpenSession(ctx, "new-session"); err != nil {
		t.Fatal(err)
	}
	if len(ioList(t, s)) != 0 {
		t.Fatal("old session survived")
	}
	if _, err := os.Lstat(s.path + ".host-io"); !os.IsNotExist(err) {
		t.Fatal("old session cache survived", err)
	}
}

func TestHostIOPruneRetainsProtectedPayload(t *testing.T) {
	s := newInternalStore(t)
	ctx := context.Background()
	r := ioRequest(&agentapi.HostIODiagnostics{DiskAwaitMS: new(1.0)})
	r.CommandResults = []agentapi.CommandResult{{ActionID: "protected"}}
	if _, err := s.EnqueueOffline(ctx, r); err != nil {
		t.Fatal(err)
	}
	s.SetNowForTest(func() time.Time { return time.Now().Add(100 * time.Hour) })
	if err := s.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	s = ioCrashReopen(t, s)
	entries := ioList(t, s)
	if len(entries) != 1 || len(entries[0].Request.CommandResults) != 1 || entries[0].Request.HostSamples[0].HostIO == nil {
		t.Fatal("protected payload or diagnostics lost")
	}
}

func TestHostIOStaleCorruptAndUnsafeCache(t *testing.T) {
	for _, mode := range []string{"corrupt", "oversized", "symlink", "replaced", "old-core", "duplicate"} {
		t.Run(mode, func(t *testing.T) {
			s := newInternalStore(t)
			ctx := context.Background()
			if _, err := s.EnqueueOffline(ctx, ioRequest(&agentapi.HostIODiagnostics{DiskAwaitMS: new(1.0)})); err != nil {
				t.Fatal(err)
			}
			path := s.path + ".host-io"
			core := internalBytes(t, s)
			protected := filepath.Join(filepath.Dir(path), "protected")
			if err := os.WriteFile(protected, []byte("keep"), 0o600); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "corrupt":
				if err := os.WriteFile(path, []byte("broken"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "oversized":
				if err := os.Truncate(path, int64(s.opts.MaxBytes)+1); err != nil {
					t.Fatal(err)
				}
			case "duplicate":
				payload, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				var cache hostIOCache
				if err := json.Unmarshal(payload, &cache); err != nil {
					t.Fatal(err)
				}
				var records []hostIORecord
				if err := json.Unmarshal(cache.Records, &records); err != nil {
					t.Fatal(err)
				}
				records = append(records, records[0])
				cache.Records, err = json.Marshal(records)
				if err != nil {
					t.Fatal(err)
				}
				cache.Digest = sha256.Sum256(cache.Records)
				payload, err = json.Marshal(cache)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, payload, 0o600); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(protected, path); err != nil {
					t.Fatal(err)
				}
			case "replaced":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(protected, path); err != nil {
					t.Fatal(err)
				}
				if err := s.Delete(ctx, ioList(t, s)[0].ID); err != nil {
					t.Fatal(err)
				}
				data, err := os.ReadFile(path)
				if err != nil || string(data) != "keep" {
					t.Fatal("replaced file changed", err)
				}
				return
			case "old-core":
				state, err := decodeEnvelope(core)
				if err != nil {
					t.Fatal(err)
				}
				state.Entries[0].CreatedAt = state.Entries[0].CreatedAt.Add(time.Nanosecond)
				if err := s.writeEnvelope(ctx, state); err != nil {
					t.Fatal(err)
				}
				core = internalBytes(t, s)
			}
			s = ioCrashReopen(t, s)
			entries := ioList(t, s)
			if len(entries) != 1 || entries[0].Request.HostSamples[0].HostIO != nil {
				t.Fatal("invalid or stale cache attached diagnostics")
			}
			if !bytes.Equal(core, internalBytes(t, s)) {
				t.Fatal("cache affected core queue")
			}
			if data, err := os.ReadFile(protected); err != nil || string(data) != "keep" {
				t.Fatal("protected file changed", err)
			}
		})
	}
}
