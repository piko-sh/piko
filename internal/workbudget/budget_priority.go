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

package workbudget

import (
	"context"
)

// Priority orders work competing for budget slots.
type Priority uint8

const (
	// PriorityBackground is the priority of dev and production builds.
	PriorityBackground Priority = iota

	// PriorityEditor is the priority of editor analyses, served before background work.
	PriorityEditor
)

// priorityKey is the context key under which the priority travels.
type priorityKey struct{}

// String returns the priority's name.
//
// Returns string which is "editor" or "background".
func (p Priority) String() string {
	if p == PriorityEditor {
		return "editor"
	}
	return "background"
}

// WithPriority returns a context whose budgeted work runs at the given priority.
//
// Takes priority (Priority) which applies to every group and slot acquired under the
// returned context.
//
// Returns context.Context which carries the priority.
func WithPriority(ctx context.Context, priority Priority) context.Context {
	return context.WithValue(ctx, priorityKey{}, priority)
}

// priorityFrom returns the priority carried by a context.
//
// Returns Priority which is PriorityBackground when the context carries none.
func priorityFrom(ctx context.Context) Priority {
	if priority, ok := ctx.Value(priorityKey{}).(Priority); ok {
		return priority
	}
	return PriorityBackground
}

// canGrantLocked reports whether a slot is free for work of the given priority.
//
// Editor work may take any free slot. Background work may not take a slot while an editor
// waiter is queued, and while editor work holds or waits for a slot it may hold at most
// capacity minus the editor reserve.
//
// Takes priority (Priority) which is the requesting priority.
//
// Returns bool which is true when a slot may be granted.
func (b *Budget) canGrantLocked(priority Priority) bool {
	if b.inUse >= b.capacity {
		return false
	}
	if priority == PriorityEditor {
		return true
	}
	if len(b.editorWaiters) > 0 {
		return false
	}
	if b.editorInUse == 0 {
		return true
	}
	return b.inUse-b.editorInUse < b.capacity-b.editorReserve
}

// noWaitersAheadLocked reports whether no queued waiter must be served before new work of
// the given priority.
//
// Takes priority (Priority) which is the requesting priority.
//
// Returns bool which is true when the request may be granted without queueing.
func (b *Budget) noWaitersAheadLocked(priority Priority) bool {
	if priority == PriorityEditor {
		return len(b.editorWaiters) == 0
	}
	return len(b.editorWaiters) == 0 && len(b.backgroundWaiters) == 0
}
