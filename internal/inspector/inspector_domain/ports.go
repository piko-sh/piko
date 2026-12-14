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
	"time"

	"piko.sh/piko/internal/inspector/inspector_dto"
)

// TypeDataProvider defines the contract for caching the querier's encoded type data.
// Implementations can use in-memory, file system, or Redis storage.
type TypeDataProvider interface {
	// GetTypeData retrieves the stored entry for a key. The builder validates the encoder
	// version, module root and package data before use.
	//
	// Takes cacheKey (string) which identifies the cached entry.
	//
	// Returns *inspector_dto.TypeCacheEntry which holds the type data and the facts it was
	// stored with.
	// Returns error when the entry for the given key is not found (a cache miss), cannot be
	// decoded, or when reading the underlying storage fails.
	GetTypeData(ctx context.Context, cacheKey string) (*inspector_dto.TypeCacheEntry, error)

	// SaveTypeData persists a type build. Implementations overwrite an existing entry for
	// the key, write atomically so a reader never sees a partial entry, and may prune older
	// entries to stay within their retention budget.
	//
	// Takes cacheKey (string) which identifies the cache entry.
	// Takes entry (inspector_dto.TypeCacheEntry) which holds the type data and the facts to
	// store with it.
	//
	// Returns error when the save operation fails.
	SaveTypeData(ctx context.Context, cacheKey string, entry inspector_dto.TypeCacheEntry) error

	// InvalidateCache removes a specific entry from the cache. It should not return an error
	// if the key does not exist.
	//
	// Takes cacheKey (string) which identifies the entry to remove.
	//
	// Returns error when the cache operation fails.
	InvalidateCache(ctx context.Context, cacheKey string) error

	// ClearCache removes all entries from the cache.
	//
	// Returns error when the cache cannot be cleared.
	ClearCache(ctx context.Context) error
}

// TypeStoreSegment holds a batch of persisted module or dependency packages.
type TypeStoreSegment struct {
	// SavedAt is when the segment was saved, as the provider recorded it at save time. A
	// later segment's encoding of a package supersedes an earlier one's.
	SavedAt time.Time

	// Entry supplies the store key, encoder version and other metadata, plus decoded
	// packages when Packages is nil.
	Entry *inspector_dto.TypeCacheEntry

	// Name identifies the segment to the provider, for invalidation.
	Name string

	// Packages holds prevalidated encodings for lazy access and takes precedence over
	// Entry.TypeData when set.
	//
	// The provider must apply the ValidateTypeData rules before handing over the encodings.
	Packages []EncodedPackage
}

// TypeStoreProvider persists encoded packages in segments shared by builds with the same
// store key.
type TypeStoreProvider interface {
	// LoadStoreSegments returns the store's persisted segments. The builder checks the
	// encoder version, store key and package data before use and invalidates rejected
	// segments.
	//
	// Takes storeKey (string) which identifies the store.
	//
	// Returns []TypeStoreSegment which holds the store's segments, empty when none exist.
	// Returns error when the segments cannot be listed.
	LoadStoreSegments(ctx context.Context, storeKey string) ([]TypeStoreSegment, error)

	// SaveStoreSegment persists a batch of newly encoded external packages as one segment.
	// Implementations write atomically and may prune segments by last use to stay within
	// their retention budget.
	//
	// Takes storeKey (string) which identifies the store.
	// Takes entry (inspector_dto.TypeCacheEntry) which holds the packages.
	//
	// Returns string which names the written segment, as LoadStoreSegments names it.
	// Returns error when the segment cannot be written.
	SaveStoreSegment(ctx context.Context, storeKey string, entry inspector_dto.TypeCacheEntry) (string, error)

	// LoadStoreSegment reads one segment by name.
	//
	// Takes name (string) which identifies the segment.
	//
	// Returns TypeStoreSegment which holds the segment, not yet admitted.
	// Returns error when the segment cannot be read.
	LoadStoreSegment(ctx context.Context, name string) (TypeStoreSegment, error)

	// RemoveSupersededStoreSegment removes the loaded version of a segment, preserving later
	// rewrites under the same name.
	//
	// Takes segment (TypeStoreSegment) which is the segment as it was loaded.
	//
	// Returns error when the segment cannot be removed.
	RemoveSupersededStoreSegment(ctx context.Context, segment TypeStoreSegment) error

	// InvalidateStoreSegment removes a segment that failed admission. It does not return an
	// error when the segment does not exist.
	//
	// Takes name (string) which identifies the segment.
	//
	// Returns error when the segment cannot be removed.
	InvalidateStoreSegment(ctx context.Context, name string) error
}
