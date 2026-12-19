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
	"container/list"

	"piko.sh/piko/internal/inspector/inspector_dto"
)

const (
	// defaultModuleEncodeMemoEntries bounds the module-layer encodings kept for reuse.
	defaultModuleEncodeMemoEntries = 4096
)

// moduleEncodeMemo caches immutable module package encodings by key in a bounded LRU.
// Callers must hold the builder's layerMu.
type moduleEncodeMemo struct {
	// entries maps memo keys to their list elements.
	entries map[string]*list.Element

	// order holds entries from most to least recently used.
	order *list.List

	// maxEntries bounds the resident entries.
	maxEntries int
}

// moduleEncodeMemoEntry is one memoised encoding.
type moduleEncodeMemoEntry struct {
	// encoded is the handle over the package's encoding, or nil when the package encodes to
	// nothing.
	encoded *PackageHandle

	// key is the memo key.
	key string
}

// newModuleEncodeMemo creates an empty memo.
//
// Takes maxEntries (int) which bounds the resident entries.
//
// Returns *moduleEncodeMemo which holds no entries.
func newModuleEncodeMemo(maxEntries int) *moduleEncodeMemo {
	return &moduleEncodeMemo{entries: make(map[string]*list.Element), order: list.New(), maxEntries: maxEntries}
}

// get returns a memoised encoding and marks it most recently used.
//
// Takes key (string) which is the memo key.
//
// Returns *PackageHandle which serves the encoding, nil when the package encodes to
// nothing.
// Returns bool which is false when the key is not memoised.
func (m *moduleEncodeMemo) get(key string) (*PackageHandle, bool) {
	element, ok := m.entries[key]
	if !ok {
		return nil, false
	}
	m.order.MoveToFront(element)
	entry, ok := element.Value.(moduleEncodeMemoEntry)
	if !ok {
		return nil, false
	}
	return entry.encoded, true
}

// put memoises an encoding and evicts the least recently used entries beyond the bound.
//
// Takes key (string) which is the memo key.
// Takes encoded (*PackageHandle) which serves the encoding, nil for a package that
// encodes to nothing.
func (m *moduleEncodeMemo) put(key string, encoded *PackageHandle) {
	if element, ok := m.entries[key]; ok {
		m.order.MoveToFront(element)
		return
	}
	m.entries[key] = m.order.PushFront(moduleEncodeMemoEntry{encoded: encoded, key: key})
	for m.order.Len() > max(m.maxEntries, 1) {
		oldest := m.order.Back()
		m.order.Remove(oldest)
		if entry, ok := oldest.Value.(moduleEncodeMemoEntry); ok {
			delete(m.entries, entry.key)
		}
	}
}

// getOrPut caches an encoding unless another build has already stored one for the key.
//
// Takes key (string) which is the memo key.
// Takes encoded (*inspector_dto.Package) which is the new encoding, nil for a package
// that encodes to nothing.
//
// Returns *PackageHandle which serves the memoised encoding, or nil when the package
// encodes to nothing.
func (m *moduleEncodeMemo) getOrPut(key string, encoded *inspector_dto.Package) *PackageHandle {
	if memoised, ok := m.get(key); ok {
		return memoised
	}
	var handle *PackageHandle
	if encoded != nil {
		handle = newEagerPackageHandle(encoded)
	}
	m.put(key, handle)
	return handle
}

// len counts the resident entries.
//
// Returns int which is the count.
func (m *moduleEncodeMemo) len() int {
	return m.order.Len()
}
