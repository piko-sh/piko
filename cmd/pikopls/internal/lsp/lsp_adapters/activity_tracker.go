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

package lsp_adapters

import (
	"sync"
	"time"

	"piko.sh/piko/wdk/clock"
)

// activityTracker tracks running goroutines and supports timed waits for the group to
// become idle. The zero value is ready to use.
type activityTracker struct {
	// idle is closed while no tracked goroutine runs, or nil before the first one starts.
	idle chan struct{}

	// running counts the tracked goroutines that have not returned.
	running int

	// mu guards idle and running.
	mu sync.Mutex
}

// Go runs operation in a new goroutine.
//
// Takes operation (func()) which is the work to run.
//
// Concurrency: The tracker counts the goroutine until operation returns.
func (t *activityTracker) Go(operation func()) {
	t.mu.Lock()
	if t.running == 0 {
		t.idle = make(chan struct{})
	}
	t.running++
	t.mu.Unlock()
	go func() {
		defer t.finish()
		operation()
	}()
}

// wait blocks until no tracked goroutine runs or the timeout passes.
//
// A timeout leaves no waiter goroutine behind.
//
// Takes waitClock (clock.Clock) which times the deadline.
// Takes timeout (time.Duration) which bounds the wait.
//
// Returns bool which reports whether the tracker observed an idle group before timeout.
func (t *activityTracker) wait(waitClock clock.Clock, timeout time.Duration) bool {
	idle := t.idleSignal()
	if idle == nil {
		return true
	}
	timer := waitClock.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-idle:
		return true
	case <-timer.C():
		return false
	}
}

// idleSignal returns the channel that closes once no tracked goroutine runs.
//
// Returns <-chan struct{} which is nil when nothing is running.
//
// Concurrency: Takes mu to read the state.
func (t *activityTracker) idleSignal() <-chan struct{} {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.running == 0 {
		return nil
	}
	return t.idle
}

// finish records that a tracked goroutine returned.
//
// Concurrency: Takes mu and closes the idle channel when the last goroutine returns.
func (t *activityTracker) finish() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.running--
	if t.running == 0 {
		close(t.idle)
	}
}
