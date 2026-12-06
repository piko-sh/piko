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

package annotator_domain

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"sync"

	"piko.sh/piko/internal/logger/logger_domain"
)

var (
	// errMemoisedComputationPanicked identifies a panic in a shared computation.
	errMemoisedComputationPanicked = errors.New("memoised computation panicked")
)

// onceMemo computes one shared value per key for an annotation run.
//
// Concurrency: Concurrent callers share the first computation for their key. Different
// keys can be computed in parallel.
type onceMemo[K comparable, V any] struct {
	// entries maps each key to its computation under mu.
	entries map[K]*onceMemoEntry[V]

	// mu guards entries.
	mu sync.Mutex
}

// onceMemoEntry holds one key's value once its computation has finished.
type onceMemoEntry[V any] struct {
	// value is the computed value, valid after once has run.
	value V

	// err holds the recovered panic error after the computation finishes.
	err error

	// once runs the computation.
	once sync.Once
}

// get computes a value once per key and shares the result.
//
// If compute panics, get logs the panic once and caches the error for that key.
//
// Takes key (K) which identifies the value.
// Takes compute (func() V) which computes the value at most once per key.
//
// Returns V which is the computed value, or its zero value after a panic.
// Returns bool which is true when this call ran the computation.
// Returns error which wraps errMemoisedComputationPanicked if compute panics.
//
// Concurrency: Calls with the same key wait for the same computation.
func (m *onceMemo[K, V]) get(ctx context.Context, key K, compute func() V) (V, bool, error) {
	m.mu.Lock()
	if m.entries == nil {
		m.entries = make(map[K]*onceMemoEntry[V])
	}
	entry, ok := m.entries[key]
	if !ok {
		entry = &onceMemoEntry[V]{}
		m.entries[key] = entry
	}
	m.mu.Unlock()

	computed := false
	entry.once.Do(func() {
		computed = true
		defer func() {
			if recovered := recover(); recovered != nil {
				_, l := logger_domain.From(ctx, log)
				l.Warn(ctx, "Recovered from a panic in a memoised computation",
					logger_domain.String("recovered", fmt.Sprint(recovered)),
					logger_domain.String("stack", string(debug.Stack())))
				entry.err = fmt.Errorf("%w: %v", errMemoisedComputationPanicked, recovered)
			}
		}()
		entry.value = compute()
	})
	return entry.value, computed, entry.err
}
