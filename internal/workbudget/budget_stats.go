// Copyright 2026 PolitePixels Limited
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// This project stands against fascism, authoritarianism, and all forms of
// oppression. We built this to empower people, not to enable those who would
// strip others of their rights and dignity.

package workbudget

import (
	"sync/atomic"
)

// Stats is a point-in-time copy of a budget's counters.
type Stats struct {
	// Capacity is the total number of slots.
	Capacity int

	// EditorReserve is the number of slots background work may not hold while editor work is
	// active.
	EditorReserve int

	// InUse is the number of slots held when the copy was taken.
	InUse int

	// PeakInUse is the largest number of slots held at once.
	PeakInUse int

	// EditorAcquired counts slots granted to editor work.
	EditorAcquired uint64

	// BackgroundAcquired counts slots granted to background work.
	BackgroundAcquired uint64

	// EditorWaits counts editor acquisitions that had to queue.
	EditorWaits uint64

	// BackgroundWaits counts background acquisitions that had to queue.
	BackgroundWaits uint64

	// TryFailures counts non-waiting acquisitions that found no free slot.
	TryFailures uint64

	// BorrowedRuns counts tasks that ran on a slot borrowed from the task that started them.
	BorrowedRuns uint64

	// OverReleases counts releases made while no slot was held, each a caller bug.
	OverReleases uint64
}

// statsCounters stores budget statistics under the budget lock, except for the atomic
// borrowedRuns counter.
type statsCounters struct {
	// borrowedRuns counts tasks run on a borrowed slot.
	borrowedRuns atomic.Uint64

	// editorAcquired counts slots granted to editor work.
	editorAcquired uint64

	// backgroundAcquired counts slots granted to background work.
	backgroundAcquired uint64

	// editorWaits counts editor acquisitions that queued.
	editorWaits uint64

	// backgroundWaits counts background acquisitions that queued.
	backgroundWaits uint64

	// tryFailures counts failed non-waiting acquisitions.
	tryFailures uint64

	// overReleases counts releases made while no slot was held.
	overReleases uint64

	// peakInUse is the largest number of slots held at once.
	peakInUse int
}

// Stats returns a copy of the budget's counters.
//
// Returns Stats which is the zero value for a nil budget.
//
// Concurrency: The budget lock protects the snapshot. BorrowedRuns is sampled atomically.
func (b *Budget) Stats() Stats {
	if b == nil {
		return Stats{}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return Stats{
		Capacity:           b.capacity,
		EditorReserve:      b.editorReserve,
		InUse:              b.inUse,
		PeakInUse:          b.stats.peakInUse,
		EditorAcquired:     b.stats.editorAcquired,
		BackgroundAcquired: b.stats.backgroundAcquired,
		EditorWaits:        b.stats.editorWaits,
		BackgroundWaits:    b.stats.backgroundWaits,
		TryFailures:        b.stats.tryFailures,
		BorrowedRuns:       b.stats.borrowedRuns.Load(),
		OverReleases:       b.stats.overReleases,
	}
}

// recordAcquireLocked counts a granted slot and updates the peak.
//
// Takes priority (Priority) which is the holder's priority.
// Takes inUse (int) which is the number of slots held after the grant.
func (s *statsCounters) recordAcquireLocked(priority Priority, inUse int) {
	if priority == PriorityEditor {
		s.editorAcquired++
	} else {
		s.backgroundAcquired++
	}
	s.peakInUse = max(s.peakInUse, inUse)
}

// recordWaitLocked counts an acquisition that had to queue.
//
// Takes priority (Priority) which is the waiter's priority.
func (s *statsCounters) recordWaitLocked(priority Priority) {
	if priority == PriorityEditor {
		s.editorWaits++
		return
	}
	s.backgroundWaits++
}
