package agentapi

import (
	"encoding/base64"
	"encoding/binary"
	"math"
	"reflect"
	"strings"
	"testing"
)

func TestHostIOBatchBinding(t *testing.T) {
	r := digestTestRequest()
	r.HostSamples = make([]HostSamplePayload, 10)
	before, err := CanonicalSyncBatchDigest(r)
	if err != nil {
		t.Fatal(err)
	}
	r.HostSamples[0].HostIO = &HostIODiagnostics{DiskAwaitMS: new(0.0), DiskQueueDepth: new(2.25)}
	r.HostSamples[9].HostIO = &HostIODiagnostics{IOPSISomePct: new(100.0), IOPSIFullPct: new(0.0)}
	for i := range r.HostSamples {
		r.HostSamples[i].IsBackfilled = true
	}
	digest, err := CanonicalSyncBatchDigest(r)
	if err != nil || before != digest {
		t.Fatalf("main digest changed: %v", err)
	}
	header, ack := EncodeHostIO(r.HostSamples, digest)
	got, confirmed := DecodeHostIO(header, digest, 10)
	if ack == "" || confirmed != ack || len(header) > 512 || len(got) != 10 || !reflect.DeepEqual(got[0], *r.HostSamples[0].HostIO) || got[1] != (HostIODiagnostics{}) || !reflect.DeepEqual(got[9], *r.HostSamples[9].HostIO) {
		t.Fatal("lost positional diagnostics or valid zeros")
	}
	if _, other := DecodeHostIO(header, digest, 9); other != "" {
		t.Fatal("accepted wrong host count")
	}
	r.HostSamples[0].CPUUsagePct++
	other, err := CanonicalSyncBatchDigest(r)
	if err != nil {
		t.Fatal(err)
	}
	if _, a := DecodeHostIO(header, other, 10); a != "" {
		t.Fatal("accepted detached batch")
	}
	if h, _ := EncodeHostIO(append(r.HostSamples, HostSamplePayload{}), digest); h != "" {
		t.Fatal("oversized extension")
	}
	for _, bad := range []string{header[:len(header)-1], "A" + "A" + header[2:], strings.Repeat("A", 10000), header[:40] + "!" + header[41:]} {
		if rows, a := DecodeHostIO(bad, digest, 10); rows != nil || a != "" {
			t.Fatal("accepted damaged frame")
		}
	}
}

func TestHostIORejectsInvalidValuesWithMatchingChecksum(t *testing.T) {
	var digest [32]byte
	for _, value := range []float64{-1, 101, math.NaN(), math.Inf(1)} {
		payload := make([]byte, 2+hostIORowSize)
		payload[0], payload[1], payload[2] = 1, 1, 8
		binary.BigEndian.PutUint64(payload[27:], math.Float64bits(value))
		header := base64.RawURLEncoding.EncodeToString(append(payload, hostIOChecksum(digest, payload)...))
		if rows, ack := DecodeHostIO(header, digest, 1); rows != nil || ack != "" {
			t.Fatalf("accepted invalid full PSI %v", value)
		}
	}
}
