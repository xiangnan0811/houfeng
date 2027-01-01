package syncqueue

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"houfeng/internal/contracts/agentapi"
)

// The cache is disposable. Its records bind every sample position to the
// immutable queue payload and the queue entry's creation time.
type hostIORecord struct {
	ID        string                        `json:"id"`
	CreatedAt time.Time                     `json:"created_at"`
	Digest    [32]byte                      `json:"digest"`
	Samples   []*agentapi.HostIODiagnostics `json:"samples"`
	persist   bool
	saved     bool
}

type hostIOCache struct {
	Version int             `json:"version"`
	Records json.RawMessage `json:"records"`
	Digest  [32]byte        `json:"digest"`
}

func cloneHostIO(value *agentapi.HostIODiagnostics) *agentapi.HostIODiagnostics {
	if value == nil {
		return nil
	}
	copy := *value
	copy.DiskAwaitMS = clonePointer(value.DiskAwaitMS)
	copy.DiskQueueDepth = clonePointer(value.DiskQueueDepth)
	copy.IOPSISomePct = clonePointer(value.IOPSISomePct)
	copy.IOPSIFullPct = clonePointer(value.IOPSIFullPct)
	return &copy
}

func makeHostIORecord(entry Entry) (hostIORecord, bool) {
	var samples []*agentapi.HostIODiagnostics
	for i := range entry.Request.HostSamples {
		value := entry.Request.HostSamples[i].HostIO
		if value != nil {
			if samples == nil {
				samples = make([]*agentapi.HostIODiagnostics, len(entry.Request.HostSamples))
			}
			samples[i] = cloneHostIO(value)
		}
	}
	if samples == nil {
		return hostIORecord{}, false
	}
	digest, err := agentapi.CanonicalSyncBatchDigest(entry.Request)
	if err != nil {
		return hostIORecord{}, false
	}
	return hostIORecord{ID: entry.ID, CreatedAt: entry.CreatedAt, Digest: digest, Samples: samples}, true
}

func (s *FileStore) attachHostIO(entry *Entry) {
	record, ok := s.hostIO[entry.ID]
	if !ok || !record.CreatedAt.Equal(entry.CreatedAt) || len(record.Samples) != len(entry.Request.HostSamples) {
		return
	}
	// The queue lock excludes other writers. Immutable facts are bound on
	// enqueue and checked again on open, not rehashed for every List call.
	for i := range entry.Request.HostSamples {
		entry.Request.HostSamples[i].HostIO = cloneHostIO(record.Samples[i])
	}
}

func (s *FileStore) retainHostIO(state envelope) bool {
	if len(s.hostIO) == 0 {
		return false
	}
	live := make(map[string]struct{}, len(state.Entries))
	for _, entry := range state.Entries {
		live[entry.ID] = struct{}{}
	}
	remaining := 0
	for id, record := range s.hostIO {
		if _, ok := live[id]; !ok {
			delete(s.hostIO, id)
		} else if record.persist {
			remaining++
		}
	}
	// Removed records are unreachable immediately. Compact geometrically on
	// backlog drain instead of rewriting the entire cache for every ACK.
	return s.hostIOSaved > 0 && remaining <= s.hostIOSaved/2
}

func (s *FileStore) persistHostIO(id string) {
	record, ok := s.hostIO[id]
	if !ok || (record.persist && record.saved) {
		return
	}
	record.persist = true
	s.hostIO[id] = record
	s.saveHostIO()
}

func (s *FileStore) loadHostIO(state envelope) {
	s.hostIO = make(map[string]hostIORecord)
	path := s.path + ".host-io"
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	info, err := file.Stat()
	current, statErr := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || statErr != nil || !os.SameFile(info, current) {
		return
	}
	s.hostIOFile = info
	if info.Size() > int64(s.opts.MaxBytes-s.coreBytes) {
		s.removeHostIO()
		return
	}
	payload, err := io.ReadAll(io.LimitReader(file, int64(s.opts.MaxBytes)+1))
	current, statErr = os.Lstat(path)
	if err != nil || len(payload) > s.opts.MaxBytes || statErr != nil || !os.SameFile(info, current) {
		return
	}
	var cache hostIOCache
	if rejectDuplicateKeys(json.NewDecoder(bytes.NewReader(payload))) != nil || json.Unmarshal(payload, &cache) != nil || cache.Version != 1 || sha256.Sum256(cache.Records) != cache.Digest {
		s.removeHostIO()
		return
	}
	var records []hostIORecord
	if json.Unmarshal(cache.Records, &records) != nil || len(records) > s.opts.MaxEntries {
		s.removeHostIO()
		return
	}
	entries := make(map[string]Entry, len(state.Entries))
	for _, entry := range state.Entries {
		entries[entry.ID] = entry
	}
	seen := make(map[string]bool, len(records))
	stale := false
	for _, record := range records {
		entry, ok := entries[record.ID]
		if seen[record.ID] {
			// A duplicate makes the whole cache ambiguous.
			s.hostIO = make(map[string]hostIORecord)
			s.removeHostIO()
			return
		}
		seen[record.ID] = true
		if !ok || !record.CreatedAt.Equal(entry.CreatedAt) || len(record.Samples) != len(entry.Request.HostSamples) {
			stale = true
			continue
		}
		digest, err := agentapi.CanonicalSyncBatchDigest(entry.Request)
		if err != nil || digest != record.Digest {
			stale = true
			continue
		}
		record.persist = true
		record.saved = true
		s.hostIO[record.ID] = record
	}
	s.hostIOSaved = len(records)
	if stale {
		s.saveHostIO()
	}
}

// Cache operations never use the queue's durability hooks or poison its state.
func (s *FileStore) saveHostIO() {
	var records []hostIORecord
	for _, record := range s.hostIO {
		if record.persist {
			records = append(records, record)
		}
	}
	if len(records) == 0 {
		s.removeHostIO()
		return
	}
	data, err := json.Marshal(records)
	if err != nil {
		return
	}
	payload, err := json.Marshal(hostIOCache{Version: 1, Records: data, Digest: sha256.Sum256(data)})
	if err != nil || len(payload) > s.opts.MaxBytes-s.coreBytes {
		return
	}
	path := s.path + ".host-io"
	if !s.hostIOPathUnchanged() {
		return
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".host-io-*.tmp")
	if err != nil {
		return
	}
	tmp := file.Name()
	defer os.Remove(tmp)
	if _, err = file.Write(payload); err == nil && !s.opts.SkipFsync {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		return
	}
	if !s.hostIOPathUnchanged() {
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		return
	}
	s.hostIOFile, err = os.Lstat(path)
	if err != nil {
		return
	}
	if !s.opts.SkipFsync && syncDirectory(filepath.Dir(path)) != nil {
		return
	}
	s.hostIOSaved = len(records)
	for id, record := range s.hostIO {
		if record.persist {
			record.saved = true
			s.hostIO[id] = record
		}
	}
}

func (s *FileStore) hostIOPathUnchanged() bool {
	info, err := os.Lstat(s.path + ".host-io")
	if os.IsNotExist(err) {
		return s.hostIOFile == nil
	}
	return err == nil && s.hostIOFile != nil && info.Mode().IsRegular() && os.SameFile(info, s.hostIOFile)
}

func (s *FileStore) removeHostIO() {
	if s.hostIOFile != nil && s.hostIOPathUnchanged() {
		if os.Remove(s.path+".host-io") == nil {
			s.hostIOFile = nil
			s.hostIOSaved = 0
		}
	}
}
