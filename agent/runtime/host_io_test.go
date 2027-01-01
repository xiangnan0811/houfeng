package runtime

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	agentconfig "houfeng/agent/config"
	"houfeng/agent/enroll"
	"houfeng/agent/hostsample"
	"houfeng/agent/syncqueue"
	centerhttp "houfeng/internal/center/http"
	"houfeng/internal/center/http/handlers"
	"houfeng/internal/center/syncing"
	"houfeng/internal/contracts/agentapi"
)

type ioOfflineHost struct{ offlineHost }

func (h *ioOfflineHost) LastIODiagnostics() hostsample.IODiagnostics {
	return hostsample.IODiagnostics{DiskAwaitMS: new(float64(h.calls - 1)), IOPSISomePct: new(4.5)}
}

type ioReceiver struct {
	batches chan syncing.Batch
	mode    string
}

func (r ioReceiver) SyncBatch(_ context.Context, b syncing.Batch) (syncing.Result, error) {
	r.batches <- b
	disposition := syncing.ResultDispositionRecorded
	if r.mode == "duplicate" {
		disposition = syncing.ResultDispositionExactDuplicate
	}
	if r.mode == "deferred" {
		disposition = syncing.ResultDispositionDeferred
	}
	return syncing.Result{SessionID: b.SessionID, ProducerID: b.ProducerID, BatchSequence: b.BatchSequence, BatchDigest: hex.EncodeToString(b.PayloadDigest[:]), AcceptedAt: time.Now(), Disposition: disposition, HostIOPersisted: r.mode != "old schema" && b.Observations.HostSamples[0].DiskAwaitMS != nil}, nil
}

func TestHostIOOfflineReplayThroughProxy(t *testing.T) {
	for _, mode := range []string{"recorded", "unsupported", "old schema", "strip", "duplicate", "deferred", "wrong ack", "duplicate header", "tamper", "400", "431", "413", "403"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			path := filepath.Join(dir, "queue")
			open := func() *syncqueue.FileStore {
				q := syncqueue.NewFileStore(path, syncqueue.Options{})
				if err := q.OpenSession(ctx, "session-current"); err != nil {
					t.Fatal(err)
				}
				return q
			}
			q := open()
			base := time.Now().UTC().Add(-6 * time.Minute)
			var logs bytes.Buffer
			r := &Runtime{cfg: agentconfig.AgentConfig{BufferFile: path}, logger: slog.New(slog.NewTextHandler(&logs, nil)), now: time.Now, syncQueue: q, hostSampleProvider: &ioOfflineHost{}, currentPlan: &agentapi.SyncPlan{HostSampleFrequencyTier: agentapi.FrequencyTier5s}, offlineSince: base, lastOfflineCheckpoint: base}
			authority := syncAuthority{monitoringInstanceID: "mi_test", syncToken: "session-current.secret", fingerprint: "fp-current"}
			for i := range 10 {
				if err := r.collectOffline(ctx, authority, base.Add(time.Duration(i)*30*time.Second)); err != nil {
					t.Fatal(err)
				}
			}
			if err := q.Close(); err != nil {
				t.Fatal(err)
			}
			q = open()
			defer q.Close()
			r.syncQueue = q
			entry := func() syncqueue.Entry {
				entries, err := q.List(ctx)
				if err != nil || len(entries) != 1 || len(entries[0].Request.HostSamples) != 10 {
					t.Fatalf("lost coalesced batch: %d %v", len(entries), err)
				}
				return entries[0]
			}
			original := entry()
			digest, err := agentapi.CanonicalSyncBatchDigest(original.Request)
			if err != nil {
				t.Fatal(err)
			}
			received := make(chan syncing.Batch, 2)
			center := httptest.NewServer(centerhttp.New(centerhttp.RouterOptions{Version: "test", HostIOEnabled: mode != "unsupported", AgentSyncHandler: handlers.AgentSync(ioReceiver{received, mode})}))
			defer center.Close()
			origin, err := url.Parse(center.URL)
			if err != nil {
				t.Fatal(err)
			}
			proxy := httputil.NewSingleHostReverseProxy(origin)
			proxy.ModifyResponse = func(resp *http.Response) error {
				if mode == "wrong ack" {
					resp.Header.Set(agentapi.HostIOAckHeader, "mismatch")
				}
				return nil
			}
			var sent atomic.Int32
			edge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if header := req.Header.Get(agentapi.HostIOHeader); header != "" {
					sent.Add(1)
					switch mode {
					case "strip":
						req.Header.Del(agentapi.HostIOHeader)
					case "duplicate header":
						req.Header.Add(agentapi.HostIOHeader, header)
					case "tamper":
						req.Header.Set(agentapi.HostIOHeader, "invalid")
					case "400", "431", "413", "403":
						status := map[string]int{"400": 400, "431": 431, "413": 413, "403": 403}[mode]
						w.WriteHeader(status)
						fmt.Fprint(w, `{"code":"invalid_json","message":"proxy refused"}`)
						return
					}
				}
				proxy.ServeHTTP(w, req)
			}))
			defer edge.Close()
			r.client = enroll.NewClient(edge.URL)
			if err := r.client.CheckSyncProtocol(ctx); err != nil {
				t.Fatal(err)
			}
			_, err = r.flushSyncQueueEntry(ctx, original, false)
			refused := strings.HasPrefix(mode, "4")
			if refused || mode == "deferred" {
				if !errors.Is(err, errRemoteSync) {
					t.Fatalf("expected scheduled retry: %v", err)
				}
				if e := entry(); e.ID != original.ID || e.Request.HostSamples[0].HostIO == nil {
					t.Fatal("retry lost core or diagnostics")
				}
				if mode == "deferred" {
					return
				}
				_, err = r.flushSyncQueueEntry(ctx, entry(), false)
			}
			if err != nil {
				t.Fatal(err)
			}
			if got, err := q.List(ctx); err != nil || len(got) != 0 {
				t.Fatal("acknowledged core not deleted", err)
			}
			b := <-received
			if b.LiveSignal != nil || b.PayloadDigest != digest || len(b.Observations.HostSamples) != 10 {
				t.Fatal("backfill digest, live signal, or sample count changed")
			}
			if mode == "unsupported" && sent.Load() != 0 || mode != "unsupported" && sent.Load() != 1 {
				t.Fatalf("extension requests=%d", sent.Load())
			}
			wantValues := !refused && mode != "unsupported" && mode != "strip" && mode != "duplicate header" && mode != "tamper"
			for i, s := range b.Observations.HostSamples {
				if !s.IsBackfilled || s.DiskQueueDepth != nil || s.IOPSIFullPct != nil || (s.DiskAwaitMS != nil) != wantValues || wantValues && (*s.DiskAwaitMS != float64(i) || s.IOPSISomePct == nil || *s.IOPSISomePct != 4.5) {
					t.Fatalf("wrong sample mapping at %d", i)
				}
			}
			if strings.Contains(logs.String(), "unconfirmed") != (mode != "recorded" && mode != "unsupported") || strings.Contains(logs.String(), "secret") {
				t.Fatal("incorrect confirmation diagnostics")
			}
		})
	}
}
