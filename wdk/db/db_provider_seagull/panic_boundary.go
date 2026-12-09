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

package db_provider_seagull

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
)

// panicError turns a panic recovered from Seagull into an error.
//
// Call panicError just after recovering a non-nil panic. It logs the stack at warning
// level once. The returned error omits the stack.
//
// Takes operation (string) which names what was running, for the error and the log.
// Takes recovered (any) which is the value recover returned.
//
// Returns error which describes the panic.
func panicError(ctx context.Context, operation string, recovered any) error {
	slog.Default().WarnContext(ctx, "recovered a panic from the SQL toolchain",
		slog.String("operation", operation),
		slog.Any("panic", recovered),
		slog.String("stack", string(debug.Stack())),
	)
	return fmt.Errorf("%s: SQL toolchain panicked: %v", operation, recovered)
}

// guard runs an operation and turns a panic in it into an error.
//
// The stack is logged once at warning level, and the error carries none.
//
// Takes operation (string) which names what was running, for the error and the log.
// Takes run (func() (T, error)) which is the operation.
//
// Returns T which is the operation's result, or the zero value when it panicked.
// Returns error which is the operation's error, or describes its panic.
func guard[T any](ctx context.Context, operation string, run func() (T, error)) (result T, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			var zero T
			result, err = zero, panicError(ctx, operation, recovered)
		}
	}()
	return run()
}

// guardError runs an error-only operation and recovers panics as errors.
//
// Takes operation (string) which names what was running, for the error and the log.
// Takes run (func() error) which is the operation.
//
// Returns error which is the operation's error, or describes its panic.
func guardError(ctx context.Context, operation string, run func() error) error {
	_, err := guard(ctx, operation, func() (struct{}, error) { return struct{}{}, run() })
	return err
}
