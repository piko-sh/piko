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

package coordinator_domain

import (
	"context"

	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/logger/logger_domain"
)

// recordStampedHit notes that a file's hash came from a hash recorded at its unchanged
// source index stamp.
//
// Takes path (string) which is the file.
//
// Concurrency: The snapshot lock protects access during concurrent builds.
func (s *sourceSnapshot) recordStampedHit(path string) {
	s.mu.Lock()
	s.stampedHits[path] = struct{}{}
	s.mu.Unlock()
}

// servedFromStampedHash reports whether a file's hash came from a hash recorded at its
// unchanged source index stamp, so the build neither read it nor served it from an editor
// buffer.
//
// Takes path (string) which is the file.
//
// Returns bool which is true for such a file.
//
// Concurrency: The snapshot lock protects access during concurrent builds.
func (s *sourceSnapshot) servedFromStampedHash(path string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.stampedHits[path]
	return ok
}

// contentBase returns the source index version only if it still matches the version
// recorded before source discovery.
//
// Call after hashing. Later reads are checked against the recorded hashes.
//
// Takes index (SourceIndexPort) which is the coordinator's source index, or nil.
//
// Returns uint64 which is the version, or zero without an index, before any change was
// reported, or when a change was reported since the snapshot started.
func (s *sourceSnapshot) contentBase(index SourceIndexPort) uint64 {
	if s == nil || !s.indexed || index == nil || index.Version() != s.indexVersion {
		return 0
	}
	return s.indexVersion
}

// unchangedSinceCached identifies components that need no content comparison on a
// fast-path build.
//
// The change set must span the cached and current source versions. A component can be
// skipped only if the change set omits it and its hash came from the same index stamp.
//
// Takes request (*coordinator_dto.BuildRequest) which may carry a change set.
// Takes entry (*IntrospectionCacheEntry) which is the cached entry being forked.
// Takes snapshot (*sourceSnapshot) which is the build's source snapshot.
// Takes contentBase (uint64) which is the version the snapshot reflects, or zero.
//
// Returns func(path string) bool which reports the files known unchanged, or nil when
// every component must be compared.
func unchangedSinceCached(
	ctx context.Context,
	request *coordinator_dto.BuildRequest,
	entry *IntrospectionCacheEntry,
	snapshot *sourceSnapshot,
	contentBase uint64,
) func(path string) bool {
	if request == nil || entry == nil || !request.ChangeSet.Trusted() {
		return nil
	}
	changeSet := request.ChangeSet
	if contentBase == 0 || entry.ContentBase != changeSet.Base || contentBase != changeSet.Head {
		_, l := logger_domain.From(ctx, log)
		l.Trace(ctx, "Change set does not describe the cached entry; comparing every component",
			logger_domain.Uint64("change_set_base", changeSet.Base),
			logger_domain.Uint64("change_set_head", changeSet.Head),
			logger_domain.Uint64("entry_base", entry.ContentBase),
			logger_domain.Uint64("snapshot_base", contentBase))
		return nil
	}
	changed := make(map[string]struct{}, len(changeSet.Paths))
	for _, path := range changeSet.Paths {
		changed[path] = struct{}{}
	}
	return func(path string) bool {
		if _, named := changed[path]; named {
			return false
		}
		return snapshot.servedFromStampedHash(path)
	}
}
