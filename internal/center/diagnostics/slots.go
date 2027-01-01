package diagnostics

import (
	"context"
	"time"
)

// SlotStage is a bounded phase of an admitted sync request or its task.
type SlotStage uint8

const (
	Receiving SlotStage = iota
	CommitWait
	Committing
	Responding
	PredecessorWait
	PermitWait
	Evaluating
	Notifying
	Recording
	slotStageCount
)

type SlotStageSnapshot struct {
	Count    int64 `json:"count"`
	OldestMS int64 `json:"oldest_ms"`
}

type SlotStages struct {
	Receiving       SlotStageSnapshot `json:"receiving"`
	CommitWait      SlotStageSnapshot `json:"commit_wait"`
	Committing      SlotStageSnapshot `json:"committing"`
	Responding      SlotStageSnapshot `json:"responding"`
	PredecessorWait SlotStageSnapshot `json:"predecessor_wait"`
	PermitWait      SlotStageSnapshot `json:"permit_wait"`
	Evaluating      SlotStageSnapshot `json:"evaluating"`
	Notifying       SlotStageSnapshot `json:"notifying"`
	Recording       SlotStageSnapshot `json:"recording"`
}

type SlotOwnership struct {
	HTTPOnly int64 `json:"http_only"`
	Overlap  int64 `json:"overlap"`
	TaskOnly int64 `json:"task_only"`
}

type CapacityExhaustion struct {
	At            time.Time     `json:"at"`
	SlotLimit     int           `json:"slot_limit"`
	Inflight      int64         `json:"inflight"`
	SlotStages    SlotStages    `json:"slot_stages"`
	SlotOwnership SlotOwnership `json:"slot_ownership"`
}

// Slot tracks the two owners of one actual shared admission lease.
type Slot struct {
	sync                 *Sync
	http, task           bool
	httpStage, taskStage SlotStage
	since                time.Time
}

func (s *Sync) AcquireSlot() *Slot {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if s.slots == nil {
		s.slots = make(map[*Slot]struct{})
	}
	slot := &Slot{sync: s, http: true, httpStage: Receiving, since: now}
	s.slots[slot] = struct{}{}
	s.inflight++
	b := s.bucket(now)
	if s.inflight > b.snapshot.PeakInflight {
		b.snapshot.PeakInflight = s.inflight
	}
	return slot
}

func (slot *Slot) SetHTTPStage(stage SlotStage) {
	if slot == nil {
		return
	}
	s := slot.sync
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slot.http || stage >= slotStageCount || slot.httpStage == stage {
		return
	}
	slot.httpStage = stage
	if !slot.task {
		slot.since = s.now()
	}
}

func (slot *Slot) StartTask(stage SlotStage) {
	if slot == nil {
		return
	}
	s := slot.sync
	s.mu.Lock()
	defer s.mu.Unlock()
	slot.task = true
	slot.taskStage = stage
	slot.since = s.now()
}

func (slot *Slot) SetTaskStage(stage SlotStage) {
	if slot == nil {
		return
	}
	s := slot.sync
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slot.task || stage >= slotStageCount || slot.taskStage == stage {
		return
	}
	slot.taskStage = stage
	slot.since = s.now()
}

func (slot *Slot) EndHTTP() { slot.end(false) }
func (slot *Slot) EndTask() { slot.end(true) }

func (slot *Slot) end(task bool) {
	if slot == nil {
		return
	}
	s := slot.sync
	s.mu.Lock()
	defer s.mu.Unlock()
	if task {
		slot.task = false
		if slot.http {
			slot.since = s.now()
		}
	} else {
		slot.http = false
	}
	if !slot.http && !slot.task {
		delete(s.slots, slot)
		s.inflight--
	}
}

type slotContextKey struct{}

// WithSlot attaches the task's shared lease to its service-owned context.
func WithSlot(ctx context.Context, slot *Slot) context.Context {
	if slot == nil {
		return ctx
	}
	return context.WithValue(ctx, slotContextKey{}, slot)
}

// EnterSlotStage sets a nested task stage and returns a function restoring it.
func EnterSlotStage(ctx context.Context, stage SlotStage) func() {
	slot, _ := ctx.Value(slotContextKey{}).(*Slot)
	if slot == nil || stage >= slotStageCount {
		return func() {}
	}
	s := slot.sync
	s.mu.Lock()
	if !slot.task {
		s.mu.Unlock()
		return func() {}
	}
	previous := slot.taskStage
	if previous != stage {
		slot.taskStage = stage
		slot.since = s.now()
	}
	s.mu.Unlock()
	return func() { slot.SetTaskStage(previous) }
}

func (s *Sync) slotSnapshot(now time.Time) (SlotStages, SlotOwnership) {
	var stages [slotStageCount]SlotStageSnapshot
	var ownership SlotOwnership
	for slot := range s.slots {
		stage := slot.httpStage
		if slot.task {
			stage = slot.taskStage
			if slot.http {
				ownership.Overlap++
			} else {
				ownership.TaskOnly++
			}
		} else {
			ownership.HTTPOnly++
		}
		v := &stages[stage]
		v.Count++
		age := now.Sub(slot.since).Milliseconds()
		if age > v.OldestMS {
			v.OldestMS = age
		}
	}
	return SlotStages{stages[Receiving], stages[CommitWait], stages[Committing], stages[Responding], stages[PredecessorWait], stages[PermitWait], stages[Evaluating], stages[Notifying], stages[Recording]}, ownership
}

// RecordCapacityExhaustion captures the live lease state while admission is locked.
func (s *Sync) RecordCapacityExhaustion() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	stages, ownership := s.slotSnapshot(now)
	s.capacityExhaustedTotal++
	s.lastCapacityExhaustion = &CapacityExhaustion{At: now.UTC(), SlotLimit: s.slotLimit, Inflight: s.inflight, SlotStages: stages, SlotOwnership: ownership}
}
