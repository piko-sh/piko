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

// slotLease holds a group task's slot so the task can release it temporarily while it
// waits.
type slotLease struct {
	// release returns the slot or is nil while the lease holds no slot.
	release func()

	// reacquire takes a slot again under the group's context.
	reacquire func() (func(), error)

	// mu guards release.
	mu sync.Mutex
}

// newSlotLease creates a lease over a slot just taken.
//
// Takes release (func()) which returns the slot.
// Takes reacquire (func() (func(), error)) which takes a slot again.
//
// Returns *slotLease which holds the slot.
func newSlotLease(release func(), reacquire func() (func(), error)) *slotLease {
	return &slotLease{release: release, reacquire: reacquire, mu: sync.Mutex{}}
}

// giveBack returns the slot when the lease holds one.
//
// Returns bool which is true when this call returned the slot.
//
// Concurrency: Concurrent calls release the same slot at most once.
func (l *slotLease) giveBack() bool {
	l.mu.Lock()
	release := l.release
	l.release = nil
	l.mu.Unlock()
	if release == nil {
		return false
	}
	release()
	return true
}

// takeAgain takes a slot after giveBack returned the previous one.
//
// Returns error when the group's context ends first. The lease then holds no slot.
//
// Concurrency: The lease lock protects the release callback. Reacquisition can block
// outside the lock.
func (l *slotLease) takeAgain() error {
	release, err := l.reacquire()
	if err != nil {
		return err
	}
	l.mu.Lock()
	l.release = release
	l.mu.Unlock()
	return nil
}

// WaitWithoutSlot releases a group task's slot for a blocking wait and tries to reacquire
// it afterward.
//
// Outside a group lease, wait runs directly. The callback must not start nested work
// under the task's context while its slot is released.
//
// Takes wait (func() error) which blocks until the awaited resource is held or fails.
//
// Returns error which reports the wait failure first, then any failure to reacquire a
// slot. A task that cannot reacquire its slot should return.
func WaitWithoutSlot(ctx context.Context, wait func() error) error {
	slot, ok := ctx.Value(heldSlotKey{}).(*heldSlot)
	if !ok || slot.lease == nil || !slot.lease.giveBack() {
		return wait()
	}
	waitErr := wait()
	if err := slot.lease.takeAgain(); err != nil {
		if waitErr != nil {
			return waitErr
		}
		return err
	}
	return waitErr
}
