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

package coordinator_adapters

import (
	"cmp"
	"container/heap"
)

// entryRecency orders eviction candidates by last use, breaking ties by the smallest key.
//
// Callers must hold the store mutex when accessing the index.
type entryRecency struct {
	// items maps each key to its place in the queue.
	items map[string]*recencyItem

	// queue is the min-heap of items.
	queue recencyQueue
}

// recencyItem is one key's place in the recency queue.
type recencyItem struct {
	// key is the entry's key.
	key string

	// usedNanos is when the entry was last used, in Unix nanoseconds.
	usedNanos int64

	// position is the item's index in the queue.
	position int
}

// recencyQueue is a min-heap of recency items by use time, then key.
type recencyQueue []*recencyItem

// newEntryRecency creates an empty recency order.
//
// Takes capacity (int) which sizes it for the entries expected.
//
// Returns entryRecency which orders nothing yet.
func newEntryRecency(capacity int) entryRecency {
	return entryRecency{items: make(map[string]*recencyItem, capacity), queue: make(recencyQueue, 0, capacity)}
}

// touch records when an entry was last used, adding it when it is not ordered yet.
//
// Takes key (string) which is the entry's key.
// Takes usedNanos (int64) which is when it was used.
func (r *entryRecency) touch(key string, usedNanos int64) {
	if item, ok := r.items[key]; ok {
		item.usedNanos = usedNanos
		heap.Fix(&r.queue, item.position)
		return
	}
	item := &recencyItem{key: key, usedNanos: usedNanos, position: 0}
	r.items[key] = item
	heap.Push(&r.queue, item)
}

// popOldest removes and returns the least recently used key. The order must not be empty.
//
// Returns string which is the key.
func (r *entryRecency) popOldest() string {
	item, ok := heap.Pop(&r.queue).(*recencyItem)
	if !ok {
		return ""
	}
	delete(r.items, item.key)
	return item.key
}

// Len reports the number of items, for heap.Interface.
//
// Returns int which is the count.
func (q recencyQueue) Len() int {
	return len(q)
}

// Less orders items by use time, then key, for heap.Interface.
//
// Takes i (int) which is one item's index.
// Takes j (int) which is the other's.
//
// Returns bool which is true when item i was used before item j.
func (q recencyQueue) Less(i, j int) bool {
	if q[i].usedNanos != q[j].usedNanos {
		return q[i].usedNanos < q[j].usedNanos
	}
	return cmp.Less(q[i].key, q[j].key)
}

// Swap exchanges two items, for heap.Interface.
//
// Takes i (int) which is one item's index.
// Takes j (int) which is the other's.
func (q recencyQueue) Swap(i, j int) {
	q[i], q[j] = q[j], q[i]
	q[i].position = i
	q[j].position = j
}

// Push appends an item, for heap.Interface.
//
// Takes value (any) which is the *recencyItem to append.
func (q *recencyQueue) Push(value any) {
	item, ok := value.(*recencyItem)
	if !ok {
		return
	}
	item.position = len(*q)
	*q = append(*q, item)
}

// Pop removes the last item, for heap.Interface.
//
// Returns any which is the removed *recencyItem.
func (q *recencyQueue) Pop() any {
	old := *q
	last := len(old) - 1
	item := old[last]
	old[last] = nil
	*q = old[:last]
	return item
}
