package syncqueue

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"houfeng/internal/contracts/agentapi"
)

func TestFailedAttemptsAndNoopPrunesDoNotWrite(t *testing.T) {
	store := newInternalStore(t)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	store.SetNowForTest(func() time.Time { return now })
	request := internalRequest()
	request.Heartbeats[0].ObservedAt = now
	id, err := store.Enqueue(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	before := internalBytes(t, store)
	var writes, writtenBytes int
	store.rename = func(from, to string) error {
		info, err := os.Stat(from)
		if err != nil {
			return err
		}
		writes++
		writtenBytes += int(info.Size())
		return os.Rename(from, to)
	}
	ctx := context.Background()
	for range 100 {
		if err := store.MarkAttempt(ctx, id); err != nil {
			t.Fatal(err)
		}
		if err := store.Prune(ctx); err != nil {
			t.Fatal(err)
		}
		if err := store.Delete(ctx, "missing"); err != nil {
			t.Fatal(err)
		}
	}
	if writes != 0 || writtenBytes != 0 || !bytes.Equal(before, internalBytes(t, store)) {
		t.Fatalf("100 retries and no-op mutations wrote %d snapshots, %d bytes", writes, writtenBytes)
	}
	entries, err := store.List(ctx)
	if err != nil || entries[0].Attempts != 100 {
		t.Fatalf("attempts: %+v, %v", entries, err)
	}
	if _, err := store.Enqueue(ctx, request); err != nil {
		t.Fatal(err)
	}
	if writes != 1 || writtenBytes > store.opts.MaxBytes {
		t.Fatalf("checkpoint wrote %d snapshots, %d bytes", writes, writtenBytes)
	}
	t.Logf("100 failed attempts and no-op maintenance: 0 writes; next checkpoint: %d bytes", writtenBytes)
	state, err := decodeEnvelope(internalBytes(t, store))
	if err != nil || state.Entries[0].Attempts != 100 {
		t.Fatalf("checkpoint lost attempts: %v", err)
	}
}

func TestAttemptAccountingCannotBlockLiveReservationAtByteLimit(t *testing.T) {
	store := newInternalStore(t)
	ctx := context.Background()
	id := internalEnqueue(t, store)
	before := internalBytes(t, store)
	store.opts.MaxBytes = len(before) + 3 // live reservation changes 0 to 1024
	for range 10 {
		if err := store.MarkAttempt(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := store.ReserveLiveSequences(ctx, 1024); err != nil {
		t.Fatalf("diagnostic count blocked reservation: %v", err)
	}
	entries, err := store.List(ctx)
	if err != nil || len(entries) != 1 || entries[0].Attempts != 10 {
		t.Fatalf("attempts lost before next checkpoint: %+v, %v", entries, err)
	}
	if len(internalBytes(t, store)) > store.opts.MaxBytes {
		t.Fatal("reservation exceeded byte bound")
	}
}

func TestAttemptCountsCheckpointOnClose(t *testing.T) {
	store := newInternalStore(t)
	id := internalEnqueue(t, store)
	if err := store.MarkAttempt(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	fresh := NewFileStore(store.path, Options{})
	if err := fresh.OpenSession(context.Background(), "session"); err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	entries, err := fresh.List(context.Background())
	if err != nil || len(entries) != 1 || entries[0].Attempts != 1 {
		t.Fatalf("orderly close lost attempt count: %+v, %v", entries, err)
	}
}

func TestDefaultEntryCapacityOnPersistedEnvelope(t *testing.T) {
	store := newInternalStore(t)
	ctx := context.Background()
	state, err := store.readEnvelope()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	store.SetNowForTest(func() time.Time { return now })
	state.Entries = make([]Entry, defaultMaxEntries)
	for i := range state.Entries {
		request := internalRequest()
		request.Heartbeats[0].ObservedAt = now
		request.ProtocolRevision = agentapi.SyncProtocolRevision
		request.ProducerID = state.ProducerID
		request.BatchSequence = int64(i + 1)
		request.AllocatedThrough = int64(i + 1)
		id := state.ProducerID + ":" + strconv.Itoa(i+1)
		setBatchIdentity(&request, id)
		state.Entries[i] = Entry{ID: id, CreatedAt: now.Add(time.Duration(i)), Request: request}
	}
	state.LastAllocatedBatchSeq = defaultMaxEntries
	if err := store.writeEnvelope(ctx, state); err != nil {
		t.Fatal(err)
	}
	request := internalRequest()
	request.Heartbeats[0].ObservedAt = now
	id, err := store.Enqueue(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := store.List(ctx)
	if err != nil || len(entries) != defaultMaxEntries || entries[0].Request.BatchSequence != 2 || entries[len(entries)-1].ID != id {
		t.Fatalf("default count capacity or FIFO incorrect: %d entries, %v", len(entries), err)
	}
	payload := internalBytes(t, store)
	if len(payload) > defaultMaxBytes {
		t.Fatalf("envelope is %d bytes, limit %d", len(payload), defaultMaxBytes)
	}
	if _, _, _, err := DecodeRecoverySnapshot(payload); err != nil {
		t.Fatalf("recovery cannot decode bounded snapshot: %v", err)
	}
	t.Logf("4096 retained entries occupy %d of %d bytes", len(payload), defaultMaxBytes)
}

func TestProtectedResultsRemainBoundedAndDurable(t *testing.T) {
	store := newInternalStore(t)
	ctx := context.Background()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	store.SetNowForTest(func() time.Time { return base })
	store.opts.MaxEntries = 2
	result := internalRequest()
	result.CommandResults = []agentapi.CommandResult{{ActionID: "action", CommandID: "uptime", Stdout: "done"}}
	protected, err := store.Enqueue(ctx, result)
	if err != nil {
		t.Fatal(err)
	}
	internalEnqueue(t, store)
	store.SetNowForTest(func() time.Time { return base.Add(73 * time.Hour) })
	if err := store.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	entries, err := store.List(ctx)
	if err != nil || len(entries) != 1 || entries[0].ID != protected {
		t.Fatalf("result lost to age: %+v %v", entries, err)
	}
	internalEnqueue(t, store)
	internalEnqueue(t, store)
	entries, err = store.List(ctx)
	if err != nil || len(entries) != 2 || entries[0].ID != protected {
		t.Fatalf("result lost to count: %+v %v", entries, err)
	}
	before := internalBytes(t, store)
	store.opts.MaxBytes = len(before) - 1
	if err := store.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	entries, err = store.List(ctx)
	if err != nil || len(entries) != 1 || entries[0].ID != protected {
		t.Fatalf("result lost to bytes: %+v %v", entries, err)
	}
	before = internalBytes(t, store)
	store.opts.MaxBytes = len(before) - 1
	if err := store.Prune(ctx); !errors.Is(err, errEntryExceedsCapacity) {
		t.Fatalf("protected capacity: %v", err)
	}
	if !bytes.Equal(before, internalBytes(t, store)) {
		t.Fatal("failed capacity changed durable queue")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	fresh := NewFileStore(store.path, Options{})
	if err := fresh.OpenSession(ctx, "session"); err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	entries, err = fresh.List(ctx)
	if err != nil || len(entries) != 1 || entries[0].ID != protected {
		t.Fatalf("result lost on restart: %+v %v", entries, err)
	}
}

func TestProtectedCapacityRejectsNewResultWithoutRetiring(t *testing.T) {
	store := newInternalStore(t)
	store.opts.MaxEntries = 1
	request := internalRequest()
	request.CommandResults = []agentapi.CommandResult{{ActionID: "a", CommandID: "uptime"}}
	id, err := store.Enqueue(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	before := internalBytes(t, store)
	if _, err := store.Enqueue(context.Background(), request); !errors.Is(err, errEntryExceedsCapacity) {
		t.Fatalf("capacity error: %v", err)
	}
	if !bytes.Equal(before, internalBytes(t, store)) {
		t.Fatal("rejection changed replay authority")
	}
	entries, err := store.List(context.Background())
	if err != nil || len(entries) != 1 || entries[0].ID != id {
		t.Fatalf("existing result lost: %+v %v", entries, err)
	}
}
