//go:build linux

package composerecovery

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSourceRestoreNamespaceIntentReopensParticipantWire(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires a root-owned recovery input")
	}
	const name = "source-namespace-expectation.json"
	const deployment = `"deployment_id":"dp-0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"`
	const request = `"recovery_request":{"recovery_id":"34527f19-973a-42ec-83b8-85e835ab3959","archive_manifest_digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","archive_ciphertext_digest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","inventory_digest":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc","generation":2}`
	const tail = `,"namespace_id":"a94f402e-0146-43af-b2a0-d6266efaed3a","previous_incarnation_id":"7f804d23-11ef-4fed-9f4c-71fe62a8f175","previous_request_id":"89ddd56d-154e-4758-8d22-45cdd362062f","incarnation_id":"28de213d-1388-4b2b-8faf-2a07757d157f","request_id":"77fd1313-6fc3-4ec6-a22d-7ff748079609"}` + "\n"
	for _, tc := range []struct {
		name string
		wire string
		ok   bool
	}{
		{"participant canonical", `{"version":1,` + deployment + "," + request + tail, true},
		{"different field order", `{"version":1,` + request + "," + deployment + tail, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := sourceRestorePrepared{Target: filepath.Join(t.TempDir(), "target")}
			if err := os.Mkdir(p.directory(), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(p.directory(), name), []byte(tc.wire), 0400); err != nil {
				t.Fatal(err)
			}
			intent, err := sourceRestoreReadNamespaceIntent(context.Background(), nil, p, nil, name)
			if (err == nil) != tc.ok {
				t.Fatalf("read namespace expectation = %v, want acceptance %v", err, tc.ok)
			}
			if tc.ok && (string(intent.RecoveryRequest) != strings.TrimPrefix(request, `"recovery_request":`) || intent.RequestID != "77fd1313-6fc3-4ec6-a22d-7ff748079609") {
				t.Fatalf("namespace expectation did not retain the original request and successor identity: %+v", intent)
			}
		})
	}
}
