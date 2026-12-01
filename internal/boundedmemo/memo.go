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

package boundedmemo

import (
	"errors"
	"fmt"
	"sync"
)

const (
	// defaultMaxEntries caps the entry count when neither limit is set.
	defaultMaxEntries = 1024
)

var (
	// errEntryTooLarge reports a value that exceeds the entire byte limit.
	errEntryTooLarge = errors.New("memo entry is larger than the memo's byte bound")
)

// Memo stores entries by recency and evicts the least recently used entries first.
//
// Callers may use a memo concurrently. Get and Put share values with callers, who must
// treat stored values as read-only.
type Memo[K comparable, V any] struct {
	// entries maps each key to its node in the recency list.
	entries map[K]*memoNode[K, V]

	// sizeOf measures resident bytes per entry when the memo has a byte limit.
	sizeOf func(key K, value V) int64

	// recency links the newest entry at next and the oldest at previous.
	recency memoNode[K, V]

	// stats counts lookups, evictions and refusals.
	stats Stats

	// maxBytes bounds the total measured size when positive.
	maxBytes int64

	// maxEntries bounds the entry count when positive.
	maxEntries int

	// mu protects the memo's entries, recency list and counters.
	mu sync.Mutex
}

// Option configures a Memo when it is created.
type Option[K comparable, V any] func(*Memo[K, V])

// Stats is a snapshot of a memo's counters.
type Stats struct {
	// Hits counts lookups answered from the memo.
	Hits uint64

	// Misses counts lookups the memo could not answer.
	Misses uint64

	// Evictions counts entries dropped to stay within the bounds.
	Evictions uint64

	// Refused counts values not stored because they exceed the byte bound alone.
	Refused uint64

	// Bytes counts measured resident bytes and stays zero without a byte limit.
	Bytes int64

	// Entries is the number of stored entries.
	Entries int
}

// memoNode is one entry in the recency list.
type memoNode[K comparable, V any] struct {
	// value is the stored value.
	value V

	// key is the entry's key.
	key K

	// previous points towards the most recently used end of the list.
	previous *memoNode[K, V]

	// next points towards the least recently used end of the list.
	next *memoNode[K, V]

	// size holds the measured entry size in bytes, or zero without a byte limit.
	size int64
}

// Get returns the value stored under key and marks it the most recently used.
//
// Takes key (K) which identifies the entry.
//
// Returns V which is the stored value, or the zero value on a miss.
// Returns bool which is false on a miss.
//
// Concurrency: Callers may use the memo concurrently.
func (m *Memo[K, V]) Get(key K) (V, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	node, ok := m.entries[key]
	if !ok {
		m.stats.Misses++
		var zero V
		return zero, false
	}
	m.stats.Hits++
	m.moveToFront(node)
	return node.value, true
}

// Put stores value under key and marks that entry most recent, evicting older entries as
// needed.
//
// Takes key (K) which identifies the entry.
// Takes value (V) which must not be changed afterwards.
//
// Returns error which wraps errEntryTooLarge if the entry exceeds the byte limit. Refusal
// also removes any previous value for key.
//
// Concurrency: Callers may use the memo concurrently.
func (m *Memo[K, V]) Put(key K, value V) error {
	var size int64
	if m.sizeOf != nil {
		size = max(m.sizeOf(key, value), 0)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.entries[key]; ok {
		m.unlink(existing)
	}
	if m.maxBytes > 0 && size > m.maxBytes {
		m.stats.Refused++
		return fmt.Errorf("%w: %d bytes against a bound of %d", errEntryTooLarge, size, m.maxBytes)
	}
	node := &memoNode[K, V]{value: value, key: key, previous: nil, next: nil, size: size}
	m.entries[key] = node
	m.stats.Bytes += size
	m.linkFront(node)
	m.evictBeyondBounds()
	return nil
}

// Remove drops the entry stored under key, if any.
//
// Takes key (K) which identifies the entry.
//
// Concurrency: Callers may use the memo concurrently.
func (m *Memo[K, V]) Remove(key K) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if node, ok := m.entries[key]; ok {
		m.unlink(node)
	}
}

// Stats returns a snapshot of the memo's counters.
//
// Returns Stats which holds the counts so far and the current occupancy.
//
// Concurrency: Callers may use the memo concurrently.
func (m *Memo[K, V]) Stats() Stats {
	m.mu.Lock()
	defer m.mu.Unlock()
	snapshot := m.stats
	snapshot.Entries = len(m.entries)
	return snapshot
}

// evictBeyondBounds drops least recently used entries until both bounds hold.
//
// Callers must hold mu.
func (m *Memo[K, V]) evictBeyondBounds() {
	for m.overBounds() {
		m.unlink(m.recency.previous)
		m.stats.Evictions++
	}
}

// overBounds reports whether the memo holds more than its bounds allow.
//
// Callers must hold mu.
//
// Returns bool which is true when an entry must be evicted.
func (m *Memo[K, V]) overBounds() bool {
	if len(m.entries) == 0 {
		return false
	}
	if m.maxEntries > 0 && len(m.entries) > m.maxEntries {
		return true
	}
	return m.maxBytes > 0 && m.stats.Bytes > m.maxBytes
}

// moveToFront marks a node the most recently used.
//
// Callers must hold mu.
//
// Takes node (*memoNode[K, V]) which is a stored node.
func (m *Memo[K, V]) moveToFront(node *memoNode[K, V]) {
	node.previous.next = node.next
	node.next.previous = node.previous
	m.linkFront(node)
}

// linkFront inserts a node as the most recently used.
//
// Callers must hold mu.
//
// Takes node (*memoNode[K, V]) which is not in the list.
func (m *Memo[K, V]) linkFront(node *memoNode[K, V]) {
	node.previous = &m.recency
	node.next = m.recency.next
	m.recency.next.previous = node
	m.recency.next = node
}

// unlink removes a stored node from the list, the map and the byte count.
//
// Callers must hold mu.
//
// Takes node (*memoNode[K, V]) which is a stored node.
func (m *Memo[K, V]) unlink(node *memoNode[K, V]) {
	node.previous.next = node.next
	node.next.previous = node.previous
	node.previous = nil
	node.next = nil
	delete(m.entries, node.key)
	m.stats.Bytes -= node.size
}

// New creates an empty memo.
//
// The memo holds up to 1,024 entries when neither limit is set.
//
// Takes options (...Option[K, V]) which set the bounds.
//
// Returns *Memo[K, V] which is empty and ready for use.
func New[K comparable, V any](options ...Option[K, V]) *Memo[K, V] {
	memo := &Memo[K, V]{
		entries:    make(map[K]*memoNode[K, V]),
		sizeOf:     nil,
		recency:    memoNode[K, V]{},
		stats:      Stats{},
		maxBytes:   0,
		maxEntries: 0,
		mu:         sync.Mutex{},
	}
	memo.recency.next = &memo.recency
	memo.recency.previous = &memo.recency
	for _, option := range options {
		option(memo)
	}
	if memo.maxEntries <= 0 && memo.maxBytes <= 0 {
		memo.maxEntries = defaultMaxEntries
	}
	return memo
}

// WithMaxEntries bounds the number of stored entries.
//
// Takes limit (int) which caps the entry count. Below one, only the byte limit or the
// default entry limit applies.
//
// Returns Option[K, V] which sets the bound.
func WithMaxEntries[K comparable, V any](limit int) Option[K, V] {
	return func(memo *Memo[K, V]) {
		memo.maxEntries = max(limit, 0)
	}
}

// WithMaxBytes limits the measured size of stored entries.
//
// The size function runs outside the memo's lock and must not call the memo. Negative
// sizes count as zero.
//
// Takes limit (int64) which sets the byte limit. Values below one leave the current limit
// unchanged.
// Takes sizeOf (func(key K, value V) int64) which measures an entry in bytes. A nil
// function leaves the current limit unchanged.
//
// Returns Option[K, V] which sets the bound.
func WithMaxBytes[K comparable, V any](limit int64, sizeOf func(key K, value V) int64) Option[K, V] {
	return func(memo *Memo[K, V]) {
		if limit <= 0 || sizeOf == nil {
			return
		}
		memo.maxBytes = limit
		memo.sizeOf = sizeOf
	}
}
