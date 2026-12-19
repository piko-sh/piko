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
	"sync/atomic"
)

var (
	// errLazyBuildPanicked identifies a panic in another caller's build.
	errLazyBuildPanicked = errors.New("building lazy value panicked")

	// errLazyBuildExited reports that the build goroutine exited without returning a result.
	errLazyBuildExited = errors.New("building lazy value exited without a result")
)

// lazyValue caches the first successful build and allows retries after failure.
//
// Concurrency: Only one build runs at a time. Do not copy a lazyValue after first use.
type lazyValue[T any] struct {
	// ready holds the built value once a build has succeeded.
	ready atomic.Pointer[T]

	// call is the build in progress, or nil when none is running.
	call *lazyCall[T]

	// mu guards call and is released before the build runs.
	mu sync.Mutex
}

// lazyCall records one build so that callers waiting for it can read its result.
type lazyCall[T any] struct {
	// value holds the built value after done is closed and err is nil.
	value T

	// err holds the build error after done is closed.
	err error

	// done is closed when the build has finished.
	done chan struct{}

	// waiters counts the callers waiting on done.
	waiters atomic.Int32

	// cancelled tells waiting callers to retry when a build fails after its caller's context
	// ends.
	cancelled bool
}

// get returns the cached result or shares a build with concurrent callers.
//
// Only one caller runs build. Others may stop waiting when their own context ends. If a
// build fails after the leading caller's context ends, waiting callers retry.
//
// A panic propagates to the caller running build. Waiting callers receive an error
// wrapping errLazyBuildPanicked, or errLazyBuildExited if the goroutine exits without
// returning.
//
// Takes build (func(context.Context) (T, error)) which computes the result.
//
// Returns T which is the built value, or the zero value on error.
// Returns error which reports a build failure or the cause of cancellation while waiting.
func (l *lazyValue[T]) get(ctx context.Context, build func(context.Context) (T, error)) (T, error) {
	for {
		if value := l.ready.Load(); value != nil {
			return *value, nil
		}
		call, leader, value := l.join()
		if value != nil {
			return *value, nil
		}
		if leader {
			return l.lead(ctx, call, build)
		}
		call.waiters.Add(1)
		select {
		case <-call.done:
			if call.cancelled {
				continue
			}
			return call.value, call.err
		case <-ctx.Done():
			var zero T
			return zero, context.Cause(ctx)
		}
	}
}

// preset stores a value built elsewhere before the lazyValue is shared.
//
// Takes value (T) which is the complete value.
func (l *lazyValue[T]) preset(value T) {
	l.ready.Store(&value)
}

// join selects one caller to run a build unless a result is already available.
//
// Returns *lazyCall[T] which identifies the shared build, or nil for a cached result.
// Returns bool which reports whether the caller must run the build.
// Returns *T which points to the cached result, or nil while a build is pending.
//
// Concurrency: The mutex serialises selection of the caller that runs the build.
func (l *lazyValue[T]) join() (*lazyCall[T], bool, *T) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if value := l.ready.Load(); value != nil {
		return nil, false, value
	}
	if l.call != nil {
		return l.call, false, nil
	}
	var zero T
	l.call = &lazyCall[T]{value: zero, err: nil, done: make(chan struct{}), waiters: atomic.Int32{}, cancelled: false}
	return l.call, true, nil
}

// lead runs the shared build and propagates any panic after releasing waiting callers.
//
// A panic gives waiting callers an error wrapping errLazyBuildPanicked. If build calls
// runtime.Goexit, they receive errLazyBuildExited.
//
// Takes call (*lazyCall[T]) which holds the shared result.
// Takes build (func(context.Context) (T, error)) which computes the result.
//
// Returns T which is the built value, or the zero value on error.
// Returns error which reports a build failure.
func (l *lazyValue[T]) lead(ctx context.Context, call *lazyCall[T], build func(context.Context) (T, error)) (T, error) {
	finished := false
	defer func() {
		if finished {
			return
		}
		recovered := recover()
		if recovered == nil {
			l.finish(call, nil, errLazyBuildExited, false)
			return
		}
		l.finish(call, nil, fmt.Errorf("%w: %v", errLazyBuildPanicked, recovered), false)
		panic(recovered)
	}()
	value, err := build(ctx)
	finished = true
	l.finish(call, &value, err, err != nil && ctx.Err() != nil)
	if err != nil {
		var zero T
		return zero, err
	}
	return value, nil
}

// finish publishes the build result and wakes waiting callers.
//
// Takes call (*lazyCall[T]) which identifies the completed build.
// Takes value (*T) which points to the result, or nil if the build never returned.
// Takes err (error) which reports a build failure, or nil on success.
// Takes cancelled (bool) which tells waiting callers to retry after cancellation.
//
// Concurrency: Closing call.done makes the result visible to all waiting callers.
func (l *lazyValue[T]) finish(call *lazyCall[T], value *T, err error, cancelled bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err == nil && value != nil {
		l.ready.Store(value)
		call.value = *value
	}
	call.err = err
	call.cancelled = cancelled
	l.call = nil
	close(call.done)
}
