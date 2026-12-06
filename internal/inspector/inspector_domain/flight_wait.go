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
	"fmt"
	"runtime/debug"

	"golang.org/x/sync/singleflight"
	"piko.sh/piko/internal/logger/logger_domain"
)

// awaitFlight shares work for a key among concurrent callers.
//
// Cancelling a caller stops its wait while the shared work continues. A panic is
// recovered and delivered as an error to callers still waiting.
//
// Takes group (*singleflight.Group) which shares the work by key.
// Takes key (string) which identifies the work.
// Takes work (func(ctx context.Context) (T, error)) which does the shared work.
//
// Returns T which is the work's result.
// Returns error when the work fails, panics or returns an unexpected type, or the
// cancellation cause if the caller stops waiting.
func awaitFlight[T any](ctx context.Context, group *singleflight.Group, key string, work func(ctx context.Context) (T, error)) (T, error) {
	var zero T
	select {
	case <-ctx.Done():
		return zero, context.Cause(ctx)
	case result := <-group.DoChan(key, func() (any, error) { return runFlightWork(context.WithoutCancel(ctx), key, work) }):
		if result.Err != nil {
			return zero, result.Err
		}
		value, ok := result.Val.(T)
		if !ok {
			return zero, fmt.Errorf("shared work %q returned %T, want %T", key, result.Val, zero)
		}
		return value, nil
	}
}

// runFlightWork runs shared work and turns a panic into a logged error.
//
// Takes key (string) which identifies the work.
// Takes work (func(ctx context.Context) (T, error)) which does the shared work.
//
// Returns value (any) which holds the result of work, or nil after a panic.
// Returns err (error) which reports a failure or panic in work.
func runFlightWork[T any](ctx context.Context, key string, work func(ctx context.Context) (T, error)) (value any, err error) {
	defer func() {
		recovered := recover()
		if recovered == nil {
			return
		}
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "Shared inspector work panicked",
			logger_domain.String("key", key),
			logger_domain.String("panic_info", fmt.Sprintf("%v", recovered)),
			logger_domain.String("stack_trace", string(debug.Stack())))
		value = nil
		err = fmt.Errorf("shared work %q panicked: %v", key, recovered)
	}()
	return work(ctx)
}
