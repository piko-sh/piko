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

package inspector_domain

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

var (
	// errPrepareAbandoned reports a shared type build whose leader stopped without a result,
	// for example by panicking.
	errPrepareAbandoned = errors.New("shared type build ended without a result")
)

// preparedFlights shares a type build among concurrent callers for the same cache key.
//
// Each build runs under its leader's context. If the leader cancels, waiters with active
// contexts retry. Builds for different keys can run concurrently.
type preparedFlights struct {
	// calls maps cache keys to their running builds.
	calls map[string]*preparedFlight

	// mu guards calls.
	mu sync.Mutex
}

// preparedFlight is one running type build that requests for its key wait on.
type preparedFlight struct {
	// prepared holds the build's result once done is closed.
	prepared *PreparedTypes

	// err holds the build's error once done is closed.
	err error

	// done is closed when the build finishes.
	done chan struct{}

	// leaderCancelled records that the leader's context had ended when the build returned,
	// whatever cause it carried.
	leaderCancelled bool
}

// newPreparedFlights creates an empty flight table.
//
// Returns *preparedFlights which has no running builds.
func newPreparedFlights() *preparedFlights {
	return &preparedFlights{calls: make(map[string]*preparedFlight), mu: sync.Mutex{}}
}

// do runs one build per key and shares the result among concurrent callers. A waiter
// whose context is still active retries if the shared build failed after its leader was
// cancelled.
//
// Takes key (string) which is the cache key.
// Takes build (func(context.Context) (*PreparedTypes, error)) which builds the key.
//
// Returns *PreparedTypes which is the build's result.
// Returns error when the build fails, or the caller's context error and cause when its
// context ends while waiting.
//
// Concurrency: Registers each shared build under the mutex and waits outside the lock.
func (f *preparedFlights) do(
	ctx context.Context,
	key string,
	build func(context.Context) (*PreparedTypes, error),
) (*PreparedTypes, error) {
	for {
		f.mu.Lock()
		if running, ok := f.calls[key]; ok {
			f.mu.Unlock()
			select {
			case <-running.done:
			case <-ctx.Done():
				return nil, contextFailure(ctx)
			}
			if running.err != nil && (running.leaderCancelled || isContextError(running.err)) && ctx.Err() == nil {
				continue
			}
			return running.prepared, running.err
		}
		flight := &preparedFlight{prepared: nil, err: errPrepareAbandoned, done: make(chan struct{}), leaderCancelled: false}
		f.calls[key] = flight
		f.mu.Unlock()
		f.lead(ctx, key, flight, build)
		return flight.prepared, flight.err
	}
}

// lead runs a flight's build and releases its waiters, even when the build panics.
//
// Takes key (string) which is the flight's cache key.
// Takes flight (*preparedFlight) which receives the result.
// Takes build (func(context.Context) (*PreparedTypes, error)) which builds the key.
//
// Concurrency: Only the leader calls build. Waiters are released even if build panics.
func (f *preparedFlights) lead(
	ctx context.Context,
	key string,
	flight *preparedFlight,
	build func(context.Context) (*PreparedTypes, error),
) {
	defer func() {
		f.mu.Lock()
		delete(f.calls, key)
		f.mu.Unlock()
		close(flight.done)
	}()
	flight.prepared, flight.err = build(ctx)
	flight.leaderCancelled = ctx.Err() != nil
}

// contextFailure returns the error of an ended context, carrying its cause when the cause
// differs from the plain context error.
//
// Returns error which matches both the context error and its cause.
func contextFailure(ctx context.Context) error {
	cause := context.Cause(ctx)
	if cause == nil || errors.Is(cause, ctx.Err()) {
		return ctx.Err()
	}
	return fmt.Errorf("waiting for the shared type build: %w: %w", ctx.Err(), cause)
}

// isContextError reports whether an error is a context cancellation or deadline.
//
// Takes err (error) which is checked.
//
// Returns bool which is true for context.Canceled and context.DeadlineExceeded.
func isContextError(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}
