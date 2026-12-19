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
	"reflect"
	"slices"
	"sync"

	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	// defaultMaxOpenedHybridBlobs limits the number of cached hybrid blobs.
	defaultMaxOpenedHybridBlobs = 1024

	// maxSkippedItemExamples bounds the number of skipped item positions logged for one
	// decode failure summary.
	maxSkippedItemExamples = 5
)

var (
	// openedHybridBlobs caches verification results for hybrid collections.
	openedHybridBlobs = openedBlobCache{
		entries:    nil,
		order:      nil,
		maxEntries: defaultMaxOpenedHybridBlobs,
		mu:         sync.Mutex{},
	}
)

// openedBlobKey identifies a blob by the address of its first byte and its length.
type openedBlobKey struct {
	// first is the address of the blob's first byte.
	first *byte

	// length counts the bytes in the blob.
	length int
}

// openedBlob holds the outcome of verifying one blob.
type openedBlob struct {
	// err is the verification failure, or nil.
	err error

	// items reads the verified collection in place.
	items collection_dto.EncodedCollection

	// reportedTypes records the target types whose skipped items were already logged.
	reportedTypes sync.Map

	// openOnce guards the single verification of the blob.
	openOnce sync.Once
}

// open verifies the blob once and caches the result.
//
// All callers share the first verification result, even when calls overlap or
// verification fails.
//
// Takes encoder (CollectionEncoderPort) which verifies and reads the blob.
// Takes blob ([]byte) which is the blob this entry identifies.
//
// Returns collection_dto.EncodedCollection which reads the items.
// Returns error when the blob cannot be verified.
func (entry *openedBlob) open(encoder CollectionEncoderPort, blob []byte) (collection_dto.EncodedCollection, error) {
	entry.openOnce.Do(func() {
		entry.items, entry.err = encoder.OpenCollection(blob)
	})
	return entry.items, entry.err
}

// openedBlobCache holds a bounded set of verified blobs and evicts the oldest first.
type openedBlobCache struct {
	// entries maps each cached blob to its entry.
	entries map[openedBlobKey]*openedBlob

	// order holds the cached blobs in insertion order.
	order []openedBlobKey

	// maxEntries bounds the number of cached blobs.
	maxEntries int

	// mu guards entries and order.
	mu sync.Mutex
}

// entryFor finds or creates a blob's cache entry, evicting the oldest if full.
//
// An empty blob or a cache with no capacity causes a panic.
//
// Takes blob ([]byte) which identifies the entry by its starting address and length.
//
// Returns *openedBlob which is the shared entry for blob.
//
// Concurrency: Concurrent lookups share the entry until removal or eviction.
func (c *openedBlobCache) entryFor(blob []byte) *openedBlob {
	key := openedBlobKey{first: &blob[0], length: len(blob)}

	c.mu.Lock()
	defer c.mu.Unlock()

	if entry, found := c.entries[key]; found {
		return entry
	}
	if c.entries == nil {
		c.entries = make(map[openedBlobKey]*openedBlob)
	}
	if len(c.order) >= c.maxEntries {
		delete(c.entries, c.order[0])
		c.order = slices.Delete(c.order, 0, 1)
	}
	entry := &openedBlob{
		err:           nil,
		items:         nil,
		reportedTypes: sync.Map{},
		openOnce:      sync.Once{},
	}
	c.entries[key] = entry
	c.order = append(c.order, key)
	return entry
}

// forget removes a blob's entry from the cache.
//
// Takes blob ([]byte) which identifies the entry to remove. Empty blobs are ignored.
//
// Concurrency: Removal leaves entries already held by readers usable.
func (c *openedBlobCache) forget(blob []byte) {
	if len(blob) == 0 {
		return
	}
	key := openedBlobKey{first: &blob[0], length: len(blob)}

	c.mu.Lock()
	defer c.mu.Unlock()

	if _, found := c.entries[key]; !found {
		return
	}
	delete(c.entries, key)
	c.order = slices.DeleteFunc(c.order, func(cached openedBlobKey) bool {
		return cached == key
	})
}

// clear removes every cached entry.
//
// Concurrency: Readers can finish using entries they obtained before the reset.
func (c *openedBlobCache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.entries = nil
	c.order = nil
}

// DecodeCollectionBlob decodes each collection item's metadata into T.
//
// Missing metadata yields the zero value of T. The decoder skips items whose metadata
// cannot be converted and logs a summary once per cache entry and target type.
//
// Calls with the same starting address and length share the verification result
// even when they overlap. Keep the bytes unchanged because the cache retains the blob.
//
// Takes blob ([]byte) which holds the encoded collection.
//
// Returns []T which contains the decoded items in slug order, or nil for an empty blob.
// Returns error when a non-empty blob fails verification.
func DecodeCollectionBlob[T any](ctx context.Context, blob []byte) ([]T, error) {
	if len(blob) == 0 {
		return nil, nil
	}

	entry := openedHybridBlobs.entryFor(blob)
	items, err := entry.open(collectionEncoder(), blob)
	if err != nil {
		return nil, fmt.Errorf("decoding collection blob: %w", err)
	}

	result := make([]T, 0, items.Len())
	var skipped skippedItems
	for index := range items.Len() {
		value, err := decodeItemInto[T](items, index)
		if err != nil {
			skipped.record(index, err)
			continue
		}

		result = append(result, value)
	}

	if skipped.count > 0 {
		reportSkippedItems[T](ctx, entry, &skipped)
	}

	return result, nil
}

// ReportHybridDecodeFailure logs why a generated getter returned an empty collection.
//
// Takes providerName (string) which identifies the provider that owns the collection.
// Takes collectionName (string) which identifies the collection whose blob failed.
// Takes err (error) which is the decode error returned by DecodeCollectionBlob.
func ReportHybridDecodeFailure(ctx context.Context, providerName, collectionName string, err error) {
	_, l := logger_domain.From(ctx, log)
	l.Error(ctx, "Hybrid collection blob could not be decoded; rendering an empty collection",
		logger_domain.String(logKeyHybridProvider, providerName),
		logger_domain.String(logKeyHybridCollection, collectionName),
		logger_domain.Error(err))
}

// skippedItems records the items left out of a decoded collection.
type skippedItems struct {
	// firstErr is the first metadata decode failure, or nil.
	firstErr error

	// positions lists the indices of the first skipped items.
	positions []int

	// count is the number of skipped items.
	count int
}

// record notes one skipped item.
//
// Takes index (int) which is the item's position.
// Takes err (error) which is the decode failure.
func (s *skippedItems) record(index int, err error) {
	s.count++
	if s.firstErr == nil {
		s.firstErr = err
	}
	if len(s.positions) < maxSkippedItemExamples {
		s.positions = append(s.positions, index)
	}
}

// reportSkippedItems logs skipped items once per cache entry and target type.
//
// Takes entry (*openedBlob) which remembers the types already reported.
// Takes skipped (*skippedItems) which records the skipped items.
func reportSkippedItems[T any](ctx context.Context, entry *openedBlob, skipped *skippedItems) {
	targetType := reflect.TypeFor[T]()
	if _, reported := entry.reportedTypes.LoadOrStore(targetType, struct{}{}); reported {
		return
	}
	ctx, l := logger_domain.From(ctx, log)
	l.Warn(ctx, "Skipped collection items whose metadata could not be decoded",
		logger_domain.String("target_type", targetType.String()),
		logger_domain.Int("skipped_count", skipped.count),
		logger_domain.Field("positions", skipped.positions),
		logger_domain.Error(skipped.firstErr))
}

// decodeItemInto converts one item's stored metadata to T.
//
// Takes items (collection_dto.EncodedCollection) which reads the verified items.
// Takes index (int) which is the item's position.
//
// Returns T which holds the metadata, or the zero value when the item has none.
// Returns error when the metadata could not be read or does not fit T.
func decodeItemInto[T any](items collection_dto.EncodedCollection, index int) (T, error) {
	var value T
	metadata, err := items.ItemMetadata(index)
	if err != nil {
		return value, fmt.Errorf("decoding item metadata: %w", err)
	}
	if err := metadata.Into(reflect.ValueOf(&value).Elem()); err != nil {
		return value, fmt.Errorf("converting item metadata: %w", err)
	}
	return value, nil
}
