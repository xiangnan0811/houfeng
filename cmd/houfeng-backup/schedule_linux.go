package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"houfeng/internal/center/recoveryimages"
	"houfeng/internal/center/upgradebackup"
)

var beijing = time.FixedZone("Asia/Shanghai", 8*3600)

type policy struct {
	Enabled bool   `json:"enabled"`
	Time    string `json:"time"`
	Keep    int    `json:"keep"`
}

func (p policy) valid() bool {
	t, err := time.Parse("15:04", p.Time)
	return err == nil && t.Format("15:04") == p.Time && p.Keep >= 1 && p.Keep <= 30
}
func (p policy) today(now time.Time) time.Time {
	t, _ := time.Parse("15:04", p.Time)
	y, m, d := now.In(beijing).Date()
	return time.Date(y, m, d, t.Hour(), t.Minute(), 0, 0, beijing)
}

type archive struct {
	ID       string    `json:"id"`
	Kind     string    `json:"kind"`
	Created  time.Time `json:"created_at"`
	Bytes    int64     `json:"bytes"`
	SHA      string    `json:"sha256"`
	evidence upgradebackup.Evidence
}

type ledger struct {
	Policy          policy
	Daily           string
	Covered         string
	PendingSince    time.Time
	Manual          bool
	RetryAt         time.Time
	Error           string
	Archives        []archive
	UpgradeEvidence map[string]upgradebackup.Evidence `json:",omitempty"`
	Retiring        []string
	Publishing      string
}

// The slot belongs to the scheduled Beijing date, even if the host boots the
// following morning. Catching up at 03:00 must not consume today's 04:00 slot.
func (p policy) elapsedSlot(now time.Time) time.Time {
	slot := p.today(now)
	if now.Before(slot) {
		return slot.AddDate(0, 0, -1)
	}
	return slot
}

func (s ledger) next(now time.Time) time.Time {
	if !s.Policy.Enabled {
		return time.Time{}
	}
	daily := s.Policy.elapsedSlot(now)
	if s.Daily >= daily.Format(time.DateOnly) {
		daily = daily.AddDate(0, 0, 1)
	} else {
		daily = now
	}
	if !s.PendingSince.IsZero() && s.PendingSince.Add(5*time.Minute).Before(daily) {
		return s.PendingSince.Add(5 * time.Minute)
	}
	return daily
}

// A new daily cut also covers queued manual and identity requests. Always use
// the pre-cut revision, so a change during capture is detected on the next tick.
func (s *ledger) due(now time.Time, revision string) string {
	if revision == s.Covered {
		s.PendingSince = time.Time{}
	} else if s.PendingSince.IsZero() {
		s.PendingSince = now
	}
	if now.Before(s.RetryAt) {
		return ""
	}
	if s.Policy.Enabled {
		if s.Daily < s.Policy.elapsedSlot(now).Format(time.DateOnly) {
			return "daily"
		}
	}
	if s.Manual {
		return "manual"
	}
	if s.Policy.Enabled && !s.PendingSince.IsZero() && !now.Before(s.PendingSince.Add(5*time.Minute)) {
		return "identity"
	}
	return ""
}

func (s *ledger) complete(a archive, revision string) {
	s.Manual = false
	s.Covered = revision
	s.PendingSince = time.Time{}
	s.RetryAt = time.Time{}
	s.Error = ""
	if a.Kind == "daily" {
		s.Daily = s.Policy.elapsedSlot(a.Created).Format(time.DateOnly)
	}
	// Separate daily and supplemental pools. Never touch CLI-created special cuts.
	counts := map[bool]int{}
	kept := []archive{a}
	counts[a.Kind == "daily"]++
	for _, old := range s.Archives {
		day := old.Kind == "daily"
		counts[day]++
		if counts[day] <= s.Policy.Keep {
			kept = append(kept, old)
		} else {
			s.Retiring = append(s.Retiring, old.ID)
		}
	}
	s.Archives = kept
	evidence := make(map[string]upgradebackup.Evidence, len(kept))
	for _, item := range kept {
		if item.ID == a.ID && a.evidence.Identity.DeploymentID != "" {
			evidence[item.ID] = a.evidence
		} else if old, ok := s.UpgradeEvidence[item.ID]; ok {
			evidence[item.ID] = old
		}
	}
	s.UpgradeEvidence = evidence
}

type manager struct {
	project, root, export, recipient string
	mu                               sync.Mutex
	state                            ledger
	running                          bool
	wake                             chan struct{}
}

func atomicFile(path string, b []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".pending-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	return syncFolder(dir)
}
func syncFolder(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
func (m *manager) save(s ledger) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if err = atomicFile(filepath.Join(m.root, "schedule.json"), data); err != nil {
		return err
	}
	m.state = s
	return nil
}
func (m *manager) load() error {
	data, err := os.ReadFile(filepath.Join(m.root, "schedule.json"))
	if errors.Is(err, os.ErrNotExist) {
		return m.save(ledger{Policy: policy{true, "04:00", 3}, Archives: []archive{}})
	}
	var s ledger
	if err != nil || json.Unmarshal(data, &s) != nil || !s.Policy.valid() || s.Archives == nil {
		return errors.New("invalid backup schedule")
	}
	for _, a := range s.Archives {
		if !offsiteName.MatchString(a.ID) || a.Bytes <= 0 || len(a.SHA) != 64 {
			return errors.New("invalid backup catalog")
		}
	}
	m.state = s
	if s.Publishing != "" {
		if err := m.rollbackPublication(s.Publishing); err != nil {
			return err
		}
		s.Publishing = ""
		return m.save(s)
	}
	return nil
}

func (m *manager) rollbackPublication(id string) error {
	if err := m.removePair(id); err != nil {
		return err
	}
	if err := os.RemoveAll(filepath.Join(m.root, ".cut-"+id)); err != nil {
		return err
	}
	return syncFolder(m.export)
}

func (m *manager) removePair(id string) error {
	if !offsiteName.MatchString(id) {
		return errors.New("invalid retirement record")
	}
	for _, a := range m.state.Archives {
		if id == a.ID {
			return errors.New("cannot retire live archive")
		}
	}
	for _, suffix := range []string{"", ".sha256", ".images"} {
		if err := os.Remove(filepath.Join(m.export, id+suffix)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func (m *manager) retire() error {
	if len(m.state.Retiring) == 0 {
		return nil
	}
	var remaining []string
	removed := false
	if err := upgradebackup.WithLock(m.root, func() error {
		for _, id := range m.state.Retiring {
			pinned, err := upgradebackup.IsPinned(m.root, id)
			if err != nil {
				return err
			}
			if pinned {
				remaining = append(remaining, id)
				continue
			}
			if err := m.removePair(id); err != nil {
				return err
			}
			removed = true
		}
		return nil
	}); err != nil {
		return err
	}
	if !removed {
		return nil
	}
	if err := recoveryimages.Prune(m.export); err != nil {
		return err
	}
	if err := syncFolder(m.export); err != nil {
		return err
	}
	s := m.state
	s.Retiring = remaining
	return m.save(s)
}
func (m *manager) notify() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}
func (m *manager) loop(ctx context.Context) error {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	m.notify()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-m.wake:
		case <-tick.C:
		}
		if err := m.step(ctx); err != nil {
			return err
		}
	}
}
func (m *manager) step(ctx context.Context) error {
	m.mu.Lock()
	if !m.state.Manual && !m.state.Policy.Enabled || time.Now().Before(m.state.RetryAt) {
		m.mu.Unlock()
		return nil
	}
	m.mu.Unlock()
	revision, err := m.revision(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.state
	now := time.Now().UTC()
	if err != nil {
		return m.failure(s, "无法读取 Agent 登记，请检查本机服务", err)
	}
	kind := s.due(now, revision)
	if s.PendingSince != m.state.PendingSince {
		if err := m.save(s); err != nil {
			return err
		}
	}
	if kind == "" {
		if err := m.retire(); err != nil {
			return m.failure(m.state, "归档已生成，清理旧副本失败", err)
		}
		if s.Error != "" {
			s = m.state
			s.Error = ""
			s.RetryAt = time.Time{}
			return m.save(s)
		}
		return nil
	}
	// Persist the only name we may clean before creating any staging or
	// exported files. The catalog replacement commits publication atomically.
	a := newArchive(now, kind)
	s.Publishing = a.ID
	if err := m.save(s); err != nil {
		return err
	}
	m.running = true
	m.mu.Unlock()
	a, err = m.create(ctx, a)
	m.mu.Lock()
	m.running = false
	if err != nil {
		if cleanupErr := m.rollbackPublication(s.Publishing); cleanupErr != nil {
			return cleanupErr
		}
		s.Publishing = ""
		return m.failure(s, "备份未完成，将自动重试。请检查启动状态、磁盘空间和主机日志", err)
	}
	s.Publishing = ""
	s.complete(a, revision)
	if err := m.save(s); err != nil {
		return err
	}
	if err := m.retire(); err != nil {
		return m.failure(m.state, "归档已生成，清理旧副本失败", err)
	}
	slog.Info("published backup", "archive", a.ID, "bytes", a.Bytes)
	return nil
}
func (m *manager) failure(s ledger, msg string, err error) error {
	slog.Error("backup automation failed", "stage", fmt.Sprint(err))
	s.Error = msg
	s.RetryAt = time.Now().UTC().Add(5 * time.Minute)
	return m.save(s)
}
