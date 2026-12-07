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

package logger_domain

import (
	"context"
	"sync"

	"piko.sh/piko/internal/daemon/daemon_dto"
)

// loggerCtxKey is the context key for storing enriched loggers. Using a private struct
// type prevents key clashes with other packages.
type loggerCtxKey struct{}

var (
	// defaultContextLogger lazily initialises the fallback logger once on first use in a
	// race-free way, avoiding init-order issues while providing a sensible fallback.
	defaultContextLogger = sync.OnceValue(func() *Logger {
		return GetLogger("piko/context")
	})
)

// WithLogger stores a logger for lookup through the context.
//
// Takes l (*Logger) which is the logger to store. A nil logger hides the inherited
// context value but does not clear a request carrier's cached logger.
//
// Returns context.Context which contains the stored logger.
func WithLogger(ctx context.Context, l *Logger) context.Context {
	if ctx != nil {
		if requestCarrier := daemon_dto.PikoRequestCtxFromContext(ctx); requestCarrier != nil {
			requestCarrier.MarkLoggerOverride()
		}
	}
	if l == nil {
		return context.WithValue(ctx, loggerCtxKey{}, nil)
	}
	return context.WithValue(ctx, loggerCtxKey{}, l)
}

// From finds or installs a logger for the current request or context.
//
// A logger set by WithLogger takes precedence over the request's cached logger.
// Concurrent lookups on an empty request carrier share the first fallback stored. Without
// a carrier or an existing logger, From returns a derived context.
//
// Takes fallback (*Logger) which supplies a missing logger. A nil fallback selects the
// process default.
//
// Returns context.Context which carries the selected logger.
// Returns *Logger which is the selected logger.
func From(ctx context.Context, fallback *Logger) (context.Context, *Logger) {
	if ctx == nil {
		ctx = context.Background()
	}

	if requestCarrier := daemon_dto.PikoRequestCtxFromContext(ctx); requestCarrier != nil {
		if requestCarrier.HasLoggerOverride() {
			if l, ok := ctx.Value(loggerCtxKey{}).(*Logger); ok {
				return ctx, l
			}
		}
		if l, ok := requestCarrier.CachedLoggerValue().(*Logger); ok {
			return ctx, l
		}

		return ctx, cacheOnCarrier(requestCarrier, resolveFallback(fallback))
	}

	if l, ok := ctx.Value(loggerCtxKey{}).(*Logger); ok {
		return ctx, l
	}

	resolved := resolveFallback(fallback)
	return context.WithValue(ctx, loggerCtxKey{}, resolved), resolved
}

// MustFrom returns the context or request logger and panics if neither is available.
//
// A logger set by WithLogger takes precedence. A nil context also causes a panic.
//
// Returns *Logger which is the selected logger.
func MustFrom(ctx context.Context) *Logger {
	if l, ok := ctx.Value(loggerCtxKey{}).(*Logger); ok {
		return l
	}
	if requestCarrier := daemon_dto.PikoRequestCtxFromContext(ctx); requestCarrier != nil {
		if l, ok := requestCarrier.CachedLoggerValue().(*Logger); ok {
			return l
		}
	}
	panic("logger: no logger in context - ensure middleware calls WithLogger")
}

// HasLogger reports whether a logger is stored in the context.
//
// Checks the logger cached on the PikoRequestCtx first (request paths), then falls back
// to loggerCtxKey{}.
//
// Returns bool which is true when a logger is present, false otherwise.
func HasLogger(ctx context.Context) bool {
	if requestCarrier := daemon_dto.PikoRequestCtxFromContext(ctx); requestCarrier != nil {
		if _, ok := requestCarrier.CachedLoggerValue().(*Logger); ok {
			return true
		}
	}
	_, ok := ctx.Value(loggerCtxKey{}).(*Logger)
	return ok
}

// cacheOnCarrier caches candidate on the request carrier unless another goroutine cached
// a logger first.
//
// Takes requestCarrier (*daemon_dto.PikoRequestCtx) which is the request carrier.
// Takes candidate (*Logger) which is the logger to cache.
//
// Returns *Logger which is the logger now cached on the carrier.
func cacheOnCarrier(requestCarrier *daemon_dto.PikoRequestCtx, candidate *Logger) *Logger {
	if stored, ok := requestCarrier.StoreCachedLogger(candidate).(*Logger); ok {
		return stored
	}
	return candidate
}

// resolveFallback returns the fallback logger if non-nil, otherwise lazily initialises
// and returns the global default context logger.
//
// Takes fallback (*Logger) which is the preferred logger, or nil.
//
// Returns *Logger which is the fallback or the global default.
func resolveFallback(fallback *Logger) *Logger {
	if fallback != nil {
		return fallback
	}
	return defaultContextLogger()
}
