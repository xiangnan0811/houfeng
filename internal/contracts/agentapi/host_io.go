package agentapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"math"
	"strings"
)

const (
	HostIORevision       = 1
	HostIORevisionHeader = "X-Houfeng-Host-IO-Revision"
	HostIOHeader         = "X-Houfeng-Host-IO"
	HostIOAckHeader      = "X-Houfeng-Host-IO-Ack"
	// Offline collection checkpoints at ten heartbeats. This limit applies
	// only to the optional header, never to v2 batch admission.
	maxHostIOSamples = 10
	hostIORowSize    = 1 + 4*8
)

// HostIODiagnostics is ordered exactly like the batch's host samples. A nil
// field is missing, while a non-nil zero is an observation.
type HostIODiagnostics struct {
	DiskAwaitMS    *float64 `json:"disk_await_ms,omitempty"`
	DiskQueueDepth *float64 `json:"disk_queue_depth,omitempty"`
	IOPSISomePct   *float64 `json:"io_psi_some_pct,omitempty"`
	IOPSIFullPct   *float64 `json:"io_psi_full_pct,omitempty"`
}

func validHostIOValue(i int, v float64) bool {
	return v >= 0 && !math.IsInf(v, 1) && (i < 2 || v <= 100)
}

// The independent checksum binds every position and presence bit to the
// canonical main batch. Authentication still belongs to the sync transport.
func hostIOChecksum(digest [32]byte, payload []byte) []byte {
	h := sha256.New()
	h.Write([]byte("houfeng/host-io/v1\x00"))
	h.Write(digest[:])
	h.Write(payload)
	return h.Sum(nil)
}

// EncodeHostIO returns the request header and expected confirmation. Missing
// positions use a clear bit and eight zero bytes, including entirely empty rows.
func EncodeHostIO(samples []HostSamplePayload, digest [32]byte) (header string, ack string) {
	if len(samples) == 0 || len(samples) > maxHostIOSamples {
		return "", ""
	}
	var buf [2 + maxHostIOSamples*hostIORowSize + sha256.Size]byte
	payload := buf[:2+len(samples)*hostIORowSize]
	payload[0], payload[1] = HostIORevision, byte(len(samples))
	present := false
	for i := range samples {
		d := samples[i].HostIO
		if d == nil {
			continue
		}
		row := payload[2+i*hostIORowSize:]
		for j, value := range [...]*float64{d.DiskAwaitMS, d.DiskQueueDepth, d.IOPSISomePct, d.IOPSIFullPct} {
			if value != nil && validHostIOValue(j, *value) {
				row[0] |= 1 << j
				binary.BigEndian.PutUint64(row[1+j*8:], math.Float64bits(*value))
				present = true
			}
		}
	}
	if !present {
		return "", ""
	}
	sum := hostIOChecksum(digest, payload)
	return base64.RawURLEncoding.EncodeToString(append(payload, sum...)), base64.RawURLEncoding.EncodeToString(sum)
}

// DecodeHostIO rejects only the optional extension on malformed or unrelated input.
func DecodeHostIO(header string, digest [32]byte, count int) ([]HostIODiagnostics, string) {
	if count <= 0 || count > maxHostIOSamples {
		return nil, ""
	}
	size := 2 + count*hostIORowSize
	if len(header) != base64.RawURLEncoding.EncodedLen(size+sha256.Size) || strings.ContainsAny(header, "\r\n") {
		return nil, ""
	}
	frame, err := base64.RawURLEncoding.Strict().DecodeString(header)
	if err != nil || len(frame) != size+sha256.Size || frame[0] != HostIORevision || int(frame[1]) != count ||
		!bytes.Equal(hostIOChecksum(digest, frame[:size]), frame[size:]) {
		return nil, ""
	}
	out := make([]HostIODiagnostics, count)
	present := false
	for i := range out {
		row := frame[2+i*hostIORowSize:]
		if row[0] > 15 {
			return nil, ""
		}
		d := &out[i]
		for j, dest := range [...]**float64{&d.DiskAwaitMS, &d.DiskQueueDepth, &d.IOPSISomePct, &d.IOPSIFullPct} {
			bits := binary.BigEndian.Uint64(row[1+j*8:])
			if row[0]&(1<<j) == 0 {
				if bits != 0 {
					return nil, ""
				}
				continue
			}
			v := math.Float64frombits(bits)
			if !validHostIOValue(j, v) {
				return nil, ""
			}
			*dest = &v
			present = true
		}
	}
	if !present {
		return nil, ""
	}
	return out, base64.RawURLEncoding.EncodeToString(frame[size:])
}
