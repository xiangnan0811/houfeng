//go:build linux

package store_test

import (
	"net"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/attachments"
	"houfeng/internal/center/store"
)

func TestPostgresMinIOIntegrationS3UploadDispatchCommitLoss(t *testing.T) {
	for _, test := range []struct {
		name           string
		rejectReadback bool
	}{
		{"exact_readback_sends_one_put", false},
		{"unavailable_readback_sends_no_put", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, _, _, fixture, transport := newS3PhysicalHarnessWithTransport(t)
			config := fixture.Data.Runtime.Config().Copy()
			if config.ConnConfig.TLSConfig != nil {
				t.Fatal("commit-loss proxy requires an unencrypted PostgreSQL connection")
			}
			network, address := pgconn.NetworkAddress(config.ConnConfig.Host, config.ConnConfig.Port)
			proxy := newCommitLossProxy(t, ctx, network, address, "record_write_dispatch", test.rejectReadback)
			config.ConnConfig.Host = "127.0.0.1"
			config.ConnConfig.Port = uint16(proxy.listener.Addr().(*net.TCPAddr).Port)
			config.ConnConfig.TLSConfig = nil
			config.ConnConfig.Fallbacks = nil
			config.MaxConns = 1
			config.MinConns = 0
			pool, err := pgxpool.NewWithConfig(ctx, config)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(pool.Close)
			repository := store.NewPostgresLocalBlobRepository(pool, nil, nil)
			writer, err := attachments.NewManagedBlobWriter(fixture.Data.Blobs, attachments.BackendKindS3, repository)
			if err != nil {
				t.Fatal(err)
			}
			store.ExerciseS3UploadCommitLoss(t, ctx, fixture, writer, !test.rejectReadback, func() (uint64, uint64) { return transport.canonicalPuts.Load(), transport.temporaryPuts.Load() })
			observed := proxy.snapshot()
			if !observed.dropped || observed.droppedID == 0 {
				t.Fatal("proxy did not suppress the committed dispatch acknowledgment")
			}
			if ids := observed.queries["record_write_dispatch"]; len(ids) != 1 || ids[0] != observed.droppedID {
				t.Fatalf("dispatch calls = %v", ids)
			}
			if ids := observed.queries["record_write_resolve"]; len(ids) != 1 || ids[0] == observed.droppedID {
				t.Fatalf("readback calls = %v", ids)
			}
			if test.rejectReadback && len(observed.resolveDenied) != 1 {
				t.Fatalf("denied readbacks = %v", observed.resolveDenied)
			}
		})
	}
}
