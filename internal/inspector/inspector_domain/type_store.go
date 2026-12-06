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
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"

	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	// defaultMaxTypeStores limits the number of external type stores retained in memory.
	defaultMaxTypeStores = defaultMaxTypeSessions
)

// typeStore shares immutable external package encodings by store key. The first encoding
// for a path remains valid for existing views.
//
// The builder holds layerMu to access the maps and releases it for persistence.
type typeStore struct {
	// provider persists the store as segments, or nil to keep it in memory only.
	provider TypeStoreProvider

	// counters counts segments loaded and saved.
	counters *typeLayerCounters

	// memo receives module-layer encodings loaded from persisted module segments.
	memo *moduleEncodeMemo

	// shards maps store keys to their packages.
	shards map[string]*typeStoreShard

	// order lists store keys from least to most recently used.
	order []string

	// maxShards bounds the resident stores.
	maxShards int
}

// typeStoreShard holds one store key's packages.
type typeStoreShard struct {
	// packages maps import paths to encodings. A nil encoding records a package that encodes
	// to nothing (no type information), so it is not encoded again.
	packages map[string]*inspector_dto.Package

	// loaded is true once the store's persisted segments were admitted into the shard.
	loaded bool
}

// pendingSegment is a segment a locked store update produced, saved once layerMu is
// released.
type pendingSegment struct {
	// packages holds the new encodings by path.
	packages map[string]*inspector_dto.Package

	// moduleKeys maps module-layer paths to memo keys, or nil for an external segment.
	moduleKeys map[string]string

	// storeKey identifies the store.
	storeKey string

	// moduleRoot is recorded on the segment.
	moduleRoot string
}

// persistedStore is what a store's persisted segments hold once admitted.
type persistedStore struct {
	// external maps external package paths to their encodings.
	external map[string]*inspector_dto.Package

	// module maps module-layer package paths to their newest encodings.
	module map[string]moduleEncoding
}

// newTypeStore creates an empty store.
//
// Takes counters (*typeLayerCounters) which counts segment loads and saves.
// Takes memo (*moduleEncodeMemo) which receives persisted module-layer encodings.
//
// Returns *typeStore which holds no packages.
func newTypeStore(counters *typeLayerCounters, memo *moduleEncodeMemo) *typeStore {
	return &typeStore{
		provider:  nil,
		counters:  counters,
		memo:      memo,
		shards:    make(map[string]*typeStoreShard),
		order:     nil,
		maxShards: defaultMaxTypeStores,
	}
}

// lookup returns the encodings a store holds for the given paths.
//
// Callers must hold layerMu.
//
// Takes storeKey (string) which identifies the store.
// Takes paths ([]string) which lists the packages wanted.
//
// Returns found (map[string]*inspector_dto.Package) which maps each held path to its
// encoding. Nil encodings mark packages known to encode to nothing.
// Returns missing ([]string) which lists, in input order, the paths the store lacks.
func (s *typeStore) lookup(storeKey string, paths []string) (found map[string]*inspector_dto.Package, missing []string) {
	shard := s.shard(storeKey)
	found = make(map[string]*inspector_dto.Package, len(paths))
	for _, path := range paths {
		encoded, ok := shard.packages[path]
		if !ok {
			missing = append(missing, path)
			continue
		}
		found[path] = encoded
	}
	return found, missing
}

// add retains the first encoding for each package path and collects new encodings to
// persist.
//
// The caller holds layerMu. Paths without encodings are recorded only in memory.
//
// Takes storeKey (string) which identifies the store.
// Takes moduleRoot (string) which is recorded on the persisted segment.
// Takes encoded (map[string]*inspector_dto.Package) which holds validated encodings.
// Takes absent ([]string) which lists packages that encoded to nothing.
//
// Returns pendingSegment which holds the packages the store did not hold before.
func (s *typeStore) add(storeKey string, moduleRoot string, encoded map[string]*inspector_dto.Package, absent []string) pendingSegment {
	shard := s.shard(storeKey)
	added := make(map[string]*inspector_dto.Package, len(encoded))
	for path, pkg := range encoded {
		if _, exists := shard.packages[path]; exists {
			continue
		}
		shard.packages[path] = pkg
		added[path] = pkg
	}
	for _, path := range absent {
		if _, exists := shard.packages[path]; !exists {
			shard.packages[path] = nil
		}
	}
	return pendingSegment{packages: added, moduleKeys: nil, storeKey: storeKey, moduleRoot: moduleRoot}
}

// newModuleSegment returns newly encoded module-layer packages as one module segment to
// save, so a later process finds them in the encode memo by key.
//
// Takes storeKey (string) which identifies the store.
// Takes moduleRoot (string) which is recorded on the segment.
// Takes encoded (map[string]*inspector_dto.Package) which holds the new encodings by
// path.
// Takes keys (map[string]string) which maps each encoded path to its memo key.
//
// Returns pendingSegment which holds the encodings and their keys.
func newModuleSegment(storeKey string, moduleRoot string, encoded map[string]*inspector_dto.Package, keys map[string]string) pendingSegment {
	segmentKeys := make(map[string]string, len(encoded))
	for path := range encoded {
		segmentKeys[path] = keys[path]
	}
	return pendingSegment{packages: encoded, moduleKeys: segmentKeys, storeKey: storeKey, moduleRoot: moduleRoot}
}

// save writes a pending segment to the provider.
//
// Release layerMu before calling save because the provider can write to disk.
//
// Takes segment (pendingSegment) which is the segment.
//
// Returns bool which is true when the provider saved it.
func (s *typeStore) save(ctx context.Context, segment pendingSegment) bool {
	_, saved := s.persist(ctx, segment.storeKey, segment.moduleRoot, segment.packages, segment.moduleKeys)
	return saved
}

// persist hands packages to the provider as one segment.
//
// Takes storeKey (string) which identifies the store.
// Takes moduleRoot (string) which is recorded on the segment.
// Takes added (map[string]*inspector_dto.Package) which holds the new encodings.
// Takes moduleKeys (map[string]string) which maps module-layer paths to memo keys, or nil
// for an external segment.
//
// Returns string which names the saved segment.
// Returns bool which is true when the provider saved the segment.
func (s *typeStore) persist(ctx context.Context, storeKey string, moduleRoot string, added map[string]*inspector_dto.Package, moduleKeys map[string]string) (string, bool) {
	if s.provider == nil || len(added) == 0 {
		return "", false
	}
	ctx, l := logger_domain.From(ctx, log)
	entry := inspector_dto.TypeCacheEntry{
		TypeData:                   typeDataFromPackages(added),
		StoreKey:                   storeKey,
		ExternalPackages:           nil,
		ModulePackageKeys:          moduleKeys,
		ModuleRoot:                 moduleRoot,
		ReplaceDirectories:         nil,
		EncoderVersion:             encoderVersion,
		ReplaceDirectoriesRecorded: false,
	}
	name, err := s.provider.SaveStoreSegment(ctx, storeKey, entry)
	if err != nil {
		l.Warn(ctx, "Failed to persist external type store packages.", logger_domain.Error(err))
		return "", false
	}
	s.counters.segmentsSaved.Add(1)
	return name, true
}

// shard finds or creates a store shard and marks it most recently used without reading
// persisted segments. The caller holds layerMu.
//
// Takes storeKey (string) which identifies the store.
//
// Returns *typeStoreShard which holds the store's packages.
func (s *typeStore) shard(storeKey string) *typeStoreShard {
	if index := slices.Index(s.order, storeKey); index >= 0 {
		s.order = slices.Delete(s.order, index, index+1)
	}
	s.order = append(s.order, storeKey)
	if shard, ok := s.shards[storeKey]; ok {
		return shard
	}
	shard := &typeStoreShard{packages: make(map[string]*inspector_dto.Package), loaded: false}
	s.shards[storeKey] = shard
	for len(s.order) > max(s.maxShards, 1) {
		evicted := s.order[0]
		s.order = slices.Delete(s.order, 0, 1)
		delete(s.shards, evicted)
	}
	return shard
}

// needsPersisted reports whether a provider has been configured and the store's persisted
// segments have yet to be loaded.
//
// Takes storeKey (string) which identifies the store.
//
// Returns bool which is true when readPersisted should run.
func (s *typeStore) needsPersisted(storeKey string) bool {
	if s.provider == nil {
		return false
	}
	shard, ok := s.shards[storeKey]
	return !ok || !shard.loaded
}

// installPersisted admits what a store's persisted segments hold into its shard and the
// encode memo, keeping every encoding the shard already holds.
//
// Callers must hold layerMu.
//
// Takes storeKey (string) which identifies the store.
// Takes persisted (persistedStore) which is what readPersisted returned.
func (s *typeStore) installPersisted(storeKey string, persisted persistedStore) {
	shard := s.shard(storeKey)
	if shard.loaded {
		return
	}
	for path, pkg := range persisted.external {
		if _, exists := shard.packages[path]; !exists {
			shard.packages[path] = pkg
		}
	}
	for _, encoding := range persisted.module {
		if encoding.key != "" && s.memo != nil {
			s.memo.put(encoding.key, encoding.pkg)
		}
	}
	shard.loaded = true
}

// readPersisted loads validated segments from the store and invalidates rejected
// segments.
//
// Call without layerMu because the provider can read and write files. Rejected packages
// are encoded again when needed.
//
// Takes storeKey (string) which identifies the store.
// Takes modulePaths ([]string) which lists the module packages of the build that reads
// the store, or empty when unknown.
//
// Returns persistedStore which holds the admitted encodings.
// Returns error when the segments cannot be listed.
func (s *typeStore) readPersisted(ctx context.Context, storeKey string, modulePaths []string) (persistedStore, error) {
	persisted := persistedStore{external: make(map[string]*inspector_dto.Package), module: nil}
	if s.provider == nil {
		return persisted, nil
	}
	ctx, l := logger_domain.From(ctx, log)
	segments, err := s.provider.LoadStoreSegments(ctx, storeKey)
	if err != nil {
		return persisted, fmt.Errorf("listing persisted external type store segments: %w", err)
	}
	var moduleSegments []TypeStoreSegment
	for _, segment := range segments {
		if err := admitStoreSegment(segment.Entry, storeKey); err != nil {
			l.Warn(ctx, "Rejected a persisted external type store segment.",
				logger_domain.String("segment", segment.Name), logger_domain.Error(err))
			if invalidateErr := s.provider.InvalidateStoreSegment(ctx, segment.Name); invalidateErr != nil {
				l.Warn(ctx, "Failed to delete a rejected store segment.", logger_domain.Error(invalidateErr))
			}
			continue
		}
		s.counters.segmentsLoaded.Add(1)
		if segment.Entry.ModulePackageKeys != nil {
			moduleSegments = append(moduleSegments, segment)
			continue
		}
		for path, pkg := range segment.Entry.TypeData.Packages {
			if _, exists := persisted.external[path]; !exists {
				persisted.external[path] = pkg
			}
		}
	}
	persisted.module = s.newestModuleEncodings(ctx, storeKey, moduleSegments, modulePaths)
	return persisted, nil
}

// ensureStoreLoaded shares one read of a store's segments across callers without holding
// layerMu.
//
// A cancelled waiter may leave while the read continues. A failed read leaves the store
// unloaded for another attempt.
//
// Takes storeKey (string) which identifies the store.
// Takes modulePaths ([]string) which lists the build's module packages, so a compaction
// drops encodings of packages no longer in the module, or empty when unknown.
//
// Returns error which is the context's cause when it ends before the read completes. A
// failed read is logged, not returned.
//
// Concurrency: takes layerMu only to check and install.
func (m *TypeBuilder) ensureStoreLoaded(ctx context.Context, storeKey string, modulePaths []string) error {
	ctx, l := logger_domain.From(ctx, log)
	m.layerMu.Lock()
	needed := m.store.needsPersisted(storeKey)
	m.layerMu.Unlock()
	if !needed {
		return nil
	}
	_, err := awaitFlight(ctx, &m.storeLoads, storeKey, func(readCtx context.Context) (struct{}, error) {
		persisted, err := m.store.readPersisted(readCtx, storeKey, modulePaths)
		if err != nil {
			return struct{}{}, err
		}
		m.layerMu.Lock()
		m.store.installPersisted(storeKey, persisted)
		m.layerMu.Unlock()
		return struct{}{}, nil
	})
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if err != nil {
		l.Warn(ctx, "Failed to read the persisted external type store.", logger_domain.Error(err))
	}
	return nil
}

// moduleEncoding is a module package's encoding as found in a persisted segment.
type moduleEncoding struct {
	// pkg is the encoded package.
	pkg *inspector_dto.Package

	// key is its encode memo key.
	key string

	// segment names the segment it came from.
	segment string
}

// newestModuleEncodings selects the newest encoding for each module package and compacts
// superseded segments. Compaction also discards packages that have left the module and
// reloads the compacted segment to release the old backing storage.
//
// Takes storeKey (string) which identifies the store.
// Takes segments ([]TypeStoreSegment) which are its admitted module segments.
// Takes modulePaths ([]string) which lists the module's current packages, or empty when
// unknown, which keeps every package.
//
// Returns map[string]moduleEncoding which maps each module package to its newest
// encoding.
func (s *typeStore) newestModuleEncodings(ctx context.Context, storeKey string, segments []TypeStoreSegment, modulePaths []string) map[string]moduleEncoding {
	slices.SortFunc(segments, func(left, right TypeStoreSegment) int {
		return cmp.Or(left.SavedAt.Compare(right.SavedAt), cmp.Compare(left.Name, right.Name))
	})
	newest := make(map[string]moduleEncoding)
	total := 0
	for _, segment := range segments {
		for path, pkg := range segment.Entry.TypeData.Packages {
			total++
			newest[path] = moduleEncoding{pkg: pkg, key: segment.Entry.ModulePackageKeys[path], segment: segment.Name}
		}
	}
	if len(segments) < 2 || total == len(newest) {
		return newest
	}
	if len(modulePaths) > 0 {
		current := make(map[string]struct{}, len(modulePaths))
		for _, path := range modulePaths {
			current[path] = struct{}{}
		}
		maps.DeleteFunc(newest, func(path string, _ moduleEncoding) bool {
			_, inModule := current[path]
			return !inModule
		})
	}
	written := s.compactModuleSegments(ctx, storeKey, segments, newest)
	if written == "" {
		return newest
	}
	return s.readCompactedSegment(ctx, storeKey, written, newest)
}

// compactModuleSegments replaces superseded segments with one containing the surviving
// encodings. It preserves the compacted segment and any segment another process has
// rewritten since loading.
//
// Takes storeKey (string) which identifies the store.
// Takes segments ([]TypeStoreSegment) which are the module segments, oldest first.
// Takes survivors (map[string]moduleEncoding) which holds the encodings to keep.
//
// Returns string which names the segment compaction wrote, or empty when it wrote none,
// because one loaded segment holds exactly the survivors, none survive, or the save
// failed.
func (s *typeStore) compactModuleSegments(ctx context.Context, storeKey string, segments []TypeStoreSegment, survivors map[string]moduleEncoding) string {
	sources := make(map[string]struct{})
	packages := make(map[string]*inspector_dto.Package, len(survivors))
	keys := make(map[string]string, len(survivors))
	for path, encoding := range survivors {
		sources[encoding.segment] = struct{}{}
		packages[path] = encoding.pkg
		keys[path] = encoding.key
	}
	keep := ""
	written := ""
	if source, whole := soleWholeSource(segments, sources, len(survivors)); whole {
		keep = source
	} else if len(survivors) > 0 {
		name, saved := s.persist(ctx, storeKey, segments[len(segments)-1].Entry.ModuleRoot, packages, keys)
		if !saved {
			return ""
		}
		keep = name
		written = name
	}
	ctx, l := logger_domain.From(ctx, log)
	for _, segment := range segments {
		if segment.Name == keep {
			continue
		}
		if err := s.provider.RemoveSupersededStoreSegment(ctx, segment); err != nil {
			l.Warn(ctx, "Failed to delete a superseded module segment.", logger_domain.Error(err))
		}
	}
	s.counters.segmentsCompacted.Add(1)
	return written
}

// soleWholeSource reports whether every survivor comes from one loaded segment that holds
// nothing else, so that segment can be kept as the compacted one.
//
// Takes segments ([]TypeStoreSegment) which are the loaded module segments.
// Takes sources (map[string]struct{}) which names the segments the survivors come from.
// Takes survivors (int) which counts the survivors.
//
// Returns string which names that segment.
// Returns bool which is true when it can be kept.
func soleWholeSource(segments []TypeStoreSegment, sources map[string]struct{}, survivors int) (string, bool) {
	if len(sources) != 1 {
		return "", false
	}
	for _, segment := range segments {
		if _, ok := sources[segment.Name]; ok {
			return segment.Name, len(segment.Entry.TypeData.Packages) == survivors
		}
	}
	return "", false
}

// readCompactedSegment reads back the segment a compaction wrote and returns its
// encodings in place of the ones decoded from the segments it replaced, so nothing those
// segments held stays reachable from this process.
//
// Takes storeKey (string) which identifies the store.
// Takes name (string) which names the compacted segment.
// Takes survivors (map[string]moduleEncoding) which holds the surviving encodings as
// decoded from the replaced segments.
//
// Returns map[string]moduleEncoding which holds the compacted segment's encodings, or
// survivors when the segment cannot be read back or does not hold exactly the surviving
// encodings.
func (s *typeStore) readCompactedSegment(ctx context.Context, storeKey string, name string, survivors map[string]moduleEncoding) map[string]moduleEncoding {
	ctx, l := logger_domain.From(ctx, log)
	segment, err := s.provider.LoadStoreSegment(ctx, name)
	if err == nil {
		err = admitStoreSegment(segment.Entry, storeKey)
	}
	if err != nil {
		l.Warn(ctx, "Kept the superseded module segments' encodings: the compacted segment could not be read back.",
			logger_domain.String("segment", name), logger_domain.Error(err))
		return survivors
	}
	if len(segment.Entry.TypeData.Packages) != len(survivors) {
		return survivors
	}
	compacted := make(map[string]moduleEncoding, len(survivors))
	for path, pkg := range segment.Entry.TypeData.Packages {
		key := segment.Entry.ModulePackageKeys[path]
		if survivor, held := survivors[path]; !held || survivor.key != key {
			return survivors
		}
		compacted[path] = moduleEncoding{pkg: pkg, key: key, segment: name}
	}
	s.counters.segmentsLoaded.Add(1)
	return compacted
}

// packageCount counts the encodings held across every resident store.
//
// Returns int which is the count, excluding packages recorded as encoding to nothing.
func (s *typeStore) packageCount() int {
	count := 0
	for _, shard := range s.shards {
		for pkg := range maps.Values(shard.packages) {
			if pkg != nil {
				count++
			}
		}
	}
	return count
}
