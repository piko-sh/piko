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
	"context"
	"runtime"
	"slices"
	"sync"
)

// Budget limits concurrent pipeline work across the process.
//
// Editor waiters take priority. Within each priority, waiters receive slots in arrival
// order. While editor work holds or awaits a slot, background work may hold at most
// capacity minus the editor reserve. A nil budget leaves each group its own GOMAXPROCS
// limit, grants live contexts a slot immediately and reports zero capacity and
// statistics.
//
// Concurrency: safe for concurrent use.
type Budget struct {
	// editorWaiters holds the editor-priority waiters in arrival order.
	editorWaiters []*waiter

	// backgroundWaiters holds the background-priority waiters in arrival order.
	backgroundWaiters []*waiter

	// stats holds the counters reported by Stats.
	stats statsCounters

	// capacity is the total number of slots.
	capacity int

	// editorReserve is the number of slots background work may not hold while editor work is
	// active.
	editorReserve int

	// inUse is the number of slots currently held.
	inUse int

	// editorInUse is the number of slots currently held by editor work.
	editorInUse int

	// mu guards every field above except the atomic counters in stats.
	mu sync.Mutex
}

// waiter is one blocked acquisition.
type waiter struct {
	// ready is closed when the slot is granted.
	ready chan struct{}

	// granted is set under the budget's lock when the slot is handed over.
	granted bool
}

// New creates a budget.
//
// Takes capacity (int) which is the total number of slots. Values below one become one.
// Takes editorReserve (int) which is the number of slots background work may not hold
// while editor work is active. It is clamped to between zero and capacity minus one.
//
// Returns *Budget which is ready for use.
func New(capacity int, editorReserve int) *Budget {
	capacity = max(1, capacity)
	return &Budget{
		editorWaiters:     nil,
		backgroundWaiters: nil,
		stats:             statsCounters{},
		capacity:          capacity,
		editorReserve:     min(max(0, editorReserve), capacity-1),
		inUse:             0,
		editorInUse:       0,
		mu:                sync.Mutex{},
	}
}

// DefaultCapacity returns the default number of slots, GOMAXPROCS.
//
// Returns int which is at least one.
func DefaultCapacity() int {
	return max(1, runtime.GOMAXPROCS(0))
}

// DefaultEditorReserve calculates the default number of slots reserved for editor work.
//
// Subtracting one from the minimum int wraps, so that input also reserves one slot.
//
// Takes capacity (int) which is the budget's capacity.
//
// Returns int which is one when capacity-1 is positive and zero otherwise.
func DefaultEditorReserve(capacity int) int {
	return max(0, min(1, capacity-1))
}

// Capacity returns the total number of slots.
//
// Returns int which is the capacity, or zero for a nil budget.
func (b *Budget) Capacity() int {
	if b == nil {
		return 0
	}
	return b.capacity
}

// acquire waits for a slot at the given priority or for cancellation.
//
// A nil budget grants a slot immediately to a live context. Use Group or AcquireSlot for
// nested work that already holds a slot.
//
// Takes priority (Priority) which selects the waiter queue.
//
// Returns error when the context ends before a slot is granted. No slot is then held.
//
// Concurrency: Waiters of equal priority are served in arrival order.
func (b *Budget) acquire(ctx context.Context, priority Priority) error {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if b == nil {
		return nil
	}

	b.mu.Lock()
	if b.noWaitersAheadLocked(priority) && b.canGrantLocked(priority) {
		b.grantLocked(priority)
		b.mu.Unlock()
		return nil
	}
	pending := &waiter{ready: make(chan struct{}), granted: false}
	b.enqueueLocked(priority, pending)
	b.stats.recordWaitLocked(priority)
	b.mu.Unlock()

	select {
	case <-pending.ready:
		return nil
	case <-ctx.Done():
		b.abandon(priority, pending)
		return context.Cause(ctx)
	}
}

// tryAcquire takes an available slot unless a waiter of equal or higher priority is
// queued.
//
// A nil budget grants the slot immediately.
//
// Takes priority (Priority) which selects the admission rule.
//
// Returns bool which is true when a slot was taken.
//
// Concurrency: A concurrent caller cannot take a slot already granted to a queued waiter.
func (b *Budget) tryAcquire(priority Priority) bool {
	if b == nil {
		return true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.noWaitersAheadLocked(priority) && b.canGrantLocked(priority) {
		b.grantLocked(priority)
		return true
	}
	b.stats.tryFailures++
	return false
}

// release returns a slot taken with acquire or tryAcquire and ignores a nil budget.
//
// Takes priority (Priority) which must match the priority the slot was taken with.
//
// Concurrency: Releasing a slot may wake a queued waiter.
func (b *Budget) release(priority Priority) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.releaseLocked(priority)
}

// abandon withdraws a waiter whose context ended, returning the slot when it was granted
// in the meantime.
//
// Takes priority (Priority) which is the waiter's queue.
// Takes pending (*waiter) which is the waiter to withdraw.
//
// Concurrency: A grant racing with cancellation returns its slot to the budget.
func (b *Budget) abandon(priority Priority, pending *waiter) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if pending.granted {
		b.releaseLocked(priority)
		return
	}
	if priority == PriorityEditor {
		b.editorWaiters = removeWaiter(b.editorWaiters, pending)
	} else {
		b.backgroundWaiters = removeWaiter(b.backgroundWaiters, pending)
	}
	b.dispatchLocked()
}

// releaseLocked returns a slot and wakes eligible waiters.
//
// Releasing when no slots are held increments Stats.OverReleases and leaves the count at
// zero.
//
// Takes priority (Priority) which is the priority the slot was held with.
func (b *Budget) releaseLocked(priority Priority) {
	if b.inUse == 0 {
		b.stats.overReleases++
		return
	}
	b.inUse--
	if priority == PriorityEditor && b.editorInUse > 0 {
		b.editorInUse--
	}
	b.dispatchLocked()
}

// dispatchLocked grants free slots to queued editor waiters first, then to background
// waiters when no editor waiter remains.
func (b *Budget) dispatchLocked() {
	for len(b.editorWaiters) > 0 && b.canGrantLocked(PriorityEditor) {
		next := b.editorWaiters[0]
		b.editorWaiters = b.editorWaiters[1:]
		b.handOverLocked(PriorityEditor, next)
	}
	for len(b.editorWaiters) == 0 && len(b.backgroundWaiters) > 0 && b.canGrantLocked(PriorityBackground) {
		next := b.backgroundWaiters[0]
		b.backgroundWaiters = b.backgroundWaiters[1:]
		b.handOverLocked(PriorityBackground, next)
	}
}

// handOverLocked grants a slot to a queued waiter and wakes it.
//
// Takes priority (Priority) which is the waiter's priority.
// Takes next (*waiter) which receives the slot.
func (b *Budget) handOverLocked(priority Priority, next *waiter) {
	next.granted = true
	b.grantLocked(priority)
	close(next.ready)
}

// grantLocked records a newly held slot.
//
// Takes priority (Priority) which is the holder's priority.
func (b *Budget) grantLocked(priority Priority) {
	b.inUse++
	if priority == PriorityEditor {
		b.editorInUse++
	}
	b.stats.recordAcquireLocked(priority, b.inUse)
}

// enqueueLocked appends a waiter to its priority's queue.
//
// Takes priority (Priority) which selects the queue.
// Takes pending (*waiter) which is the waiter to queue.
func (b *Budget) enqueueLocked(priority Priority, pending *waiter) {
	if priority == PriorityEditor {
		b.editorWaiters = append(b.editorWaiters, pending)
		return
	}
	b.backgroundWaiters = append(b.backgroundWaiters, pending)
}

// removeWaiter deletes one waiter from a queue, keeping the order of the rest.
//
// Takes queue ([]*waiter) which is the queue to edit.
// Takes target (*waiter) which is the waiter to remove.
//
// Returns []*waiter which is the queue without the target.
func removeWaiter(queue []*waiter, target *waiter) []*waiter {
	if index := slices.Index(queue, target); index >= 0 {
		return slices.Delete(queue, index, index+1)
	}
	return queue
}
