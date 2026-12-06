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

package collection_domain

import (
	"context"
	"fmt"
	"sync"

	"piko.sh/piko/internal/workbudget"
)

// ConcurrencySafeProvider reports whether a collection provider accepts concurrent calls.
//
// The service serialises expansions when the provider omits ConcurrencySafeProvider or
// returns false.
type ConcurrencySafeProvider interface {
	// ConcurrencySafe reports whether the provider's methods may run concurrently.
	//
	// Returns bool which is true when concurrent calls are safe.
	ConcurrencySafe() bool
}

// providerLocks serialises calls to each provider that requires exclusive access. Callers
// may cancel while waiting for a lock.
type providerLocks struct {
	// locks maps each provider name to its lock.
	locks map[string]chan struct{}

	// mu guards locks.
	mu sync.Mutex
}

// serialise acquires a lock for providers that require exclusive access.
//
// A waiting caller releases its work budget slot and reacquires a slot after taking the
// lock.
//
// Takes provider (CollectionProvider) which is about to be called.
//
// Returns func() which releases the lock or does nothing for a concurrency-safe provider.
// Returns error when cancellation interrupts either wait. No lock remains held on error.
func (p *providerLocks) serialise(ctx context.Context, provider CollectionProvider) (func(), error) {
	if safe, ok := provider.(ConcurrencySafeProvider); ok && safe.ConcurrencySafe() {
		return func() {}, nil
	}
	lock := p.lockFor(provider.Name())
	unlock := func() { <-lock }
	select {
	case lock <- struct{}{}:
		return unlock, nil
	default:
	}
	locked := false
	err := workbudget.WaitWithoutSlot(ctx, func() error {
		select {
		case lock <- struct{}{}:
			locked = true
			return nil
		case <-ctx.Done():
			return fmt.Errorf("waiting for collection provider %q: %w", provider.Name(), context.Cause(ctx))
		}
	})
	if err != nil {
		if locked {
			unlock()
		}
		return nil, err
	}
	return unlock, nil
}

// lockFor returns the lock of one provider name, creating it on first use.
//
// Takes name (string) which is the provider name.
//
// Returns chan struct{} which is the provider's lock, held while it carries a token.
//
// Concurrency: Concurrent callers receive the same lock for a given name.
func (p *providerLocks) lockFor(name string) chan struct{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.locks == nil {
		p.locks = make(map[string]chan struct{})
	}
	lock, ok := p.locks[name]
	if !ok {
		lock = make(chan struct{}, 1)
		p.locks[name] = lock
	}
	return lock
}
