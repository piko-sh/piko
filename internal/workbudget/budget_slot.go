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
	"sync"
)

// heldSlotKey is the context key under which a task's held slot travels.
type heldSlotKey struct{}

// heldSlot lets nested tasks borrow the slot their parent already holds.
type heldSlot struct {
	// budget is the budget the slot belongs to.
	budget *Budget

	// lendable holds one token while the slot is free for nested work.
	lendable chan struct{}

	// lease holds a group task's releasable slot, or is nil for a slot that cannot be handed
	// back.
	lease *slotLease
}

// newHeldSlot creates a held slot whose token is available for borrowing.
//
// Takes budget (*Budget) which owns the slot.
//
// Returns *heldSlot which is ready to lend.
func newHeldSlot(budget *Budget) *heldSlot {
	slot := &heldSlot{budget: budget, lendable: make(chan struct{}, 1), lease: nil}
	slot.lendable <- struct{}{}
	return slot
}

// HeldBudget returns the budget whose slot the context holds.
//
// Returns *Budget which is nil when the context holds no slot.
func HeldBudget(ctx context.Context) *Budget {
	slot, ok := ctx.Value(heldSlotKey{}).(*heldSlot)
	if !ok {
		return nil
	}
	return slot.budget
}

// heldSlotFrom returns the slot of the given budget carried by a context.
//
// Takes budget (*Budget) which the slot must belong to.
//
// Returns *heldSlot which is nil when the context holds no slot of this budget.
func heldSlotFrom(ctx context.Context, budget *Budget) *heldSlot {
	slot, ok := ctx.Value(heldSlotKey{}).(*heldSlot)
	if !ok || slot.budget != budget {
		return nil
	}
	return slot
}

// holdsSlot reports whether a context holds a slot of the budget.
//
// Takes budget (*Budget) which the slot must belong to.
//
// Returns bool which is true when work under ctx already holds a slot.
func holdsSlot(ctx context.Context, budget *Budget) bool {
	return heldSlotFrom(ctx, budget) != nil
}

// AcquireSlot acquires a slot for work run by the caller.
//
// A nested call first borrows the parent's slot, then tries a free slot before waiting
// for the parent's slot to become available. Other calls wait at the context's priority.
// A nil budget grants a slot immediately to a live context.
//
// Returns release (func()) which releases the slot once, even if called repeatedly.
// Returns err (error) which reports cancellation when no slot was acquired.
func (b *Budget) AcquireSlot(ctx context.Context) (release func(), err error) {
	release, err = b.acquireLease(ctx)
	if err != nil {
		return nil, err
	}
	return sync.OnceFunc(release), nil
}

// acquireLease takes one slot under the nested acquisition rule.
//
// Returns func() which returns the slot to where it came from.
// Returns error when the context ends first.
func (b *Budget) acquireLease(ctx context.Context) (func(), error) {
	if ctx.Err() != nil {
		return nil, context.Cause(ctx)
	}
	priority := priorityFrom(ctx)
	parent := heldSlotFrom(ctx, b)
	if parent == nil {
		if err := b.acquire(ctx, priority); err != nil {
			return nil, err
		}
		return func() { b.release(priority) }, nil
	}

	select {
	case <-parent.lendable:
		return b.borrow(parent), nil
	default:
	}
	if b.tryAcquire(priority) {
		return func() { b.release(priority) }, nil
	}

	select {
	case <-parent.lendable:
		return b.borrow(parent), nil
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	}
}

// borrow records a run on a borrowed slot and returns the function that gives the slot
// back.
//
// Takes parent (*heldSlot) which is the slot being borrowed.
//
// Returns func() which returns the token to the parent.
func (b *Budget) borrow(parent *heldSlot) func() {
	b.stats.borrowedRuns.Add(1)
	return func() { parent.lendable <- struct{}{} }
}
