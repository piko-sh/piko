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

package search_adapters

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"

	"piko.sh/piko/internal/search/search_domain"
	"piko.sh/piko/internal/search/search_dto"
)

var (
	// searchIndexRegistry stores indexes by collection and mode for concurrent access.
	searchIndexRegistry = struct {
		// indexes groups entries by collection name and then by search mode.
		indexes map[string]map[string]*searchIndexEntry

		// readerOptions configures the readers opened for entries registered later.
		readerOptions searchIndexReaderSettings

		mu sync.RWMutex
	}{
		indexes:       make(map[string]map[string]*searchIndexEntry),
		readerOptions: defaultSearchIndexReaderSettings(),
	}

	// errInvalidSearchMode is returned when a mode name is not fast or smart.
	errInvalidSearchMode = errors.New("invalid search mode")

	// errSearchIndexNotFound is returned when no index is registered for a collection or
	// mode.
	errSearchIndexNotFound = errors.New("search index not found")
)

// searchIndexReaderSettings holds the settings used when registered indexes are opened.
type searchIndexReaderSettings struct {
	// maxPrefixTerms bounds the number of prefix matches a reader returns.
	maxPrefixTerms int
}

// searchIndexEntry caches the reader or load error on first access.
type searchIndexEntry struct {
	// openReader opens the blob once and returns the cached reader or load error.
	//
	// Returns search_domain.IndexReaderPort which serves the registered index.
	// Returns error which reports the cached load failure, if any.
	openReader func() (search_domain.IndexReaderPort, error)

	// blob retains the index bytes so the registry can reopen them under new limits.
	blob []byte
}

// newSearchIndexEntry retains a borrowed blob for opening on first use.
//
// Takes blob ([]byte) which holds the immutable index data.
// Takes settings (searchIndexReaderSettings) which configures the opened reader.
//
// Returns *searchIndexEntry which opens and caches its reader on first lookup.
func newSearchIndexEntry(blob []byte, settings searchIndexReaderSettings) *searchIndexEntry {
	return &searchIndexEntry{
		blob: blob,
		openReader: sync.OnceValues(func() (search_domain.IndexReaderPort, error) {
			return loadSearchIndexReader(blob, settings)
		}),
	}
}

// ConfigureFrameLimits sets search index limits and caps prefix matches.
//
// Readers and writers require a valid checksum and the exact schema fingerprint.
// Each registered index reopens under the new limits on its next lookup.
//
// Takes limits (FrameLimits) which overrides the defaults for positive fields.
//
// Concurrency: Lookups and registrations may run concurrently with this call.
// Readers already returned keep their original limits.
func ConfigureFrameLimits(limits FrameLimits) {
	searchIndexRegistry.mu.Lock()
	defer searchIndexRegistry.mu.Unlock()

	searchIndexDefault.Set(limits.verifyLimits())
	settings := searchIndexReaderSettings{maxPrefixTerms: limits.normalised().MaxPrefixTerms}
	searchIndexRegistry.readerOptions = settings

	for _, modes := range searchIndexRegistry.indexes {
		for mode, entry := range modes {
			modes[mode] = newSearchIndexEntry(entry.blob, settings)
		}
	}
}

// RegisterSearchIndex registers an index or replaces the entry for a collection and mode.
//
// Registration borrows data without parsing it. Keep the bytes unchanged while the entry
// or any reader uses them.
//
// Takes collectionName (string) which identifies the collection (e.g. "docs").
// Takes mode (string) which specifies the search mode ("fast" or "smart").
// Takes data ([]byte) which contains the encoded index blob.
//
// Returns error when the mode is not "fast" or "smart".
//
// Concurrency: Registration and lookup may run concurrently.
func RegisterSearchIndex(collectionName, mode string, data []byte) error {
	if _, known := search_dto.ParseSearchMode(mode); !known {
		return fmt.Errorf("%w %q (must be %q or %q)", errInvalidSearchMode, mode, search_dto.SearchModeNameFast, search_dto.SearchModeNameSmart)
	}

	searchIndexRegistry.mu.Lock()
	defer searchIndexRegistry.mu.Unlock()

	if searchIndexRegistry.indexes[collectionName] == nil {
		searchIndexRegistry.indexes[collectionName] = make(map[string]*searchIndexEntry)
	}

	searchIndexRegistry.indexes[collectionName][mode] = newSearchIndexEntry(data, searchIndexRegistry.readerOptions)

	return nil
}

// GetSearchIndex returns a shared reader for a collection and mode.
//
// All lookups, including concurrent ones, share the first reader or load error until
// the index is registered again or ConfigureFrameLimits changes the limits.
//
// Takes collectionName (string) which identifies the collection to search.
// Takes mode (string) which specifies the search mode ("fast" or "smart").
//
// Returns search_domain.IndexReaderPort which callers must treat as read-only.
// Returns error which wraps errSearchIndexNotFound for a missing collection or mode,
// or describes why the index failed to load.
func GetSearchIndex(collectionName, mode string) (search_domain.IndexReaderPort, error) {
	entry, err := lookupSearchIndexEntry(collectionName, mode)
	if err != nil {
		return nil, err
	}

	return entry.openReader()
}

// lookupSearchIndexEntry finds the entry for a collection and mode.
//
// Takes collectionName (string) which identifies the collection to look up.
// Takes mode (string) which specifies the search mode ("fast" or "smart").
//
// Returns *searchIndexEntry which is the registered entry.
// Returns error when the collection or mode is not registered.
//
// Concurrency: The registry read lock protects the lookup.
func lookupSearchIndexEntry(collectionName, mode string) (*searchIndexEntry, error) {
	searchIndexRegistry.mu.RLock()
	defer searchIndexRegistry.mu.RUnlock()

	collectionIndexes, exists := searchIndexRegistry.indexes[collectionName]
	if !exists {
		return nil, fmt.Errorf("%w for collection %q (no indexes registered)", errSearchIndexNotFound, collectionName)
	}

	entry, exists := collectionIndexes[mode]
	if !exists {
		availableModes := slices.Collect(maps.Keys(collectionIndexes))
		return nil, fmt.Errorf("%w: mode %q for collection %q (available: %v)", errSearchIndexNotFound, mode, collectionName, availableModes)
	}

	return entry, nil
}

// loadSearchIndexReader verifies and opens a registered index.
//
// Takes indexBlob ([]byte) which is the registered index data.
// Takes settings (searchIndexReaderSettings) which configures the reader.
//
// Returns search_domain.IndexReaderPort which is the loaded reader.
// Returns error when the blob cannot be loaded.
func loadSearchIndexReader(indexBlob []byte, settings searchIndexReaderSettings) (search_domain.IndexReaderPort, error) {
	reader := NewPeriwinkleIndexReader(withMaxPrefixTerms(settings.maxPrefixTerms))
	if err := reader.LoadIndex(indexBlob); err != nil {
		return nil, fmt.Errorf("failed to load search index: %w", err)
	}
	return reader, nil
}

// HasSearchIndex checks whether a search index exists for a collection and mode.
//
// Takes collectionName (string) which identifies the collection to check.
// Takes mode (string) which specifies the index mode to look for.
//
// Returns bool which is true if the index exists, false otherwise.
//
// Safe for concurrent use by multiple goroutines.
func HasSearchIndex(collectionName, mode string) bool {
	searchIndexRegistry.mu.RLock()
	defer searchIndexRegistry.mu.RUnlock()

	collectionIndexes, exists := searchIndexRegistry.indexes[collectionName]
	if !exists {
		return false
	}

	_, exists = collectionIndexes[mode]
	return exists
}

// ListSearchIndexes returns all registered search indexes.
//
// Returns map[string][]string which maps collection names to their available search
// modes.
//
// Safe for concurrent use by multiple goroutines.
func ListSearchIndexes() map[string][]string {
	searchIndexRegistry.mu.RLock()
	defer searchIndexRegistry.mu.RUnlock()

	result := make(map[string][]string)

	for collectionName, modes := range searchIndexRegistry.indexes {
		modeList := slices.Collect(maps.Keys(modes))
		result[collectionName] = modeList
	}

	return result
}

// GetSearchIndexMetadata reports the settings and statistics of a registered index.
//
// Takes collectionName (string) which identifies the search index collection.
// Takes mode (string) which specifies the index mode to retrieve.
//
// Returns map[string]any which includes the mode, language, collection, document count,
// vocabulary size and average field length.
// Returns error when the search index cannot be retrieved.
func GetSearchIndexMetadata(collectionName, mode string) (map[string]any, error) {
	reader, err := GetSearchIndex(collectionName, mode)
	if err != nil {
		return nil, fmt.Errorf("retrieving search index for metadata: %w", err)
	}

	if periwinkleReader, ok := reader.(*PeriwinkleIndexReader); ok {
		return periwinkleReader.GetIndexMetadata(), nil
	}

	stats := reader.GetCorpusStats()
	return map[string]any{
		metadataKeyLoaded:             true,
		metadataKeyMode:               reader.GetMode().Name(),
		metadataKeyLanguage:           reader.GetLanguage(),
		metadataKeyCollection:         collectionName,
		metadataKeyTotalDocuments:     stats.TotalDocuments,
		metadataKeyVocabularySize:     stats.VocabSize,
		metadataKeyAverageFieldLength: stats.AverageFieldLength,
	}, nil
}

// defaultSearchIndexReaderSettings returns the reader settings used until
// ConfigureFrameLimits is called.
//
// Returns searchIndexReaderSettings which holds the default limits.
func defaultSearchIndexReaderSettings() searchIndexReaderSettings {
	return searchIndexReaderSettings{maxPrefixTerms: defaultMaxPrefixTerms}
}
