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
	"errors"
	"fmt"
	"io/fs"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"
	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

const (
	// racyWindow defines how far before the snapshot a modification time can still hide a
	// same-size rewrite.
	racyWindow = 2 * time.Second
)

// sourceSnapshot shares one build's source bytes and hashes across discovery and
// annotation.
//
// Reads use the configured reader, which can supply unsaved editor buffers.
type sourceSnapshot struct {
	// recent holds bytes earlier builds read, reused when this build vouches for the same
	// hash, or nil to read every file.
	recent *recentContents

	// reader reads sources the snapshot has not read yet.
	reader annotator_domain.FSReaderPort

	// contents holds the bytes read so far, by path under mu.
	contents map[string][]byte

	// hashes stores computed and trusted file hashes by path under mu.
	hashes map[string]string

	// inMemory holds the files the reader serves from memory, such as editor buffers, filled
	// on first use.
	inMemory map[string]struct{}

	// stampedHits holds the files whose hash came from a hash recorded at their unchanged
	// source index stamp, without reading them, under mu.
	stampedHits map[string]struct{}

	// universe is the request's type universe key once computed, under mu.
	universe *inspector_dto.UniverseKey

	// contentVersion is the request's collection content digest once computed, under mu.
	contentVersion *string

	// sources holds the request's discovered Go sources and components once walked, under
	// mu.
	sources *projectSourcePaths

	// takenAt is when the snapshot started, for the racy window.
	takenAt time.Time

	// indexVersion records the source index version before discovery or hashing when indexed
	// is true.
	indexVersion uint64

	// stats counts the build's work.
	stats buildStatsCounters

	// mu guards contents, hashes and universe.
	mu sync.Mutex

	// inMemoryOnce guards the single DirtyFiles query.
	inMemoryOnce sync.Once

	// indexed is true when the snapshot was taken with a source index.
	indexed bool
}

var (
	_ annotator_domain.FSReaderPort = (*sourceSnapshot)(nil)

	// errSourceChangedDuringBuild reports a mismatch between source bytes and the hash used
	// for the build key.
	errSourceChangedDuringBuild = errors.New("a source changed while the build was running")
)

// ReadFile retrieves the shared bytes for a snapshot path.
//
// The first stored read verifies any hash previously trusted from file metadata. Callers
// must treat the returned slice as read-only.
//
// Takes path (string) which is the file to read.
//
// Returns []byte which holds the shared file contents.
// Returns error when the read fails or the bytes differ from a trusted hash. A mismatch
// wraps errSourceChangedDuringBuild.
//
// Concurrency: Concurrent first reads may both reach the reader. The first stored result
// wins.
func (s *sourceSnapshot) ReadFile(ctx context.Context, path string) ([]byte, error) {
	s.mu.Lock()
	content, ok := s.contents[path]
	s.mu.Unlock()
	if ok {
		return content, nil
	}

	if trusted, known := s.hashOf(path); known {
		if remembered, ok := s.recent.get(path, trusted); ok {
			s.mu.Lock()
			defer s.mu.Unlock()
			if existing, ok := s.contents[path]; ok {
				return existing, nil
			}
			s.contents[path] = remembered
			return remembered, nil
		}
	}

	content, err := s.reader.ReadFile(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("reading %s for the build snapshot: %w", path, err)
	}
	s.stats.reads.Add(1)
	s.recent.put(path, hashBytes(content), content)

	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.contents[path]; ok {
		return existing, nil
	}
	if trusted, ok := s.hashes[path]; ok && trusted != hashBytes(content) {
		return nil, fmt.Errorf("%s: %w", path, errSourceChangedDuringBuild)
	}
	s.contents[path] = content
	return content, nil
}

// StatFile describes a path through the snapshot's reader without reading or storing its
// contents.
//
// Takes path (string) which is the file to describe.
//
// Returns fs.FileInfo which describes the file.
// Returns error which wraps fs.ErrNotExist when the file does not exist.
func (s *sourceSnapshot) StatFile(ctx context.Context, path string) (fs.FileInfo, error) {
	info, err := s.reader.StatFile(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("describing %s for the build snapshot: %w", path, err)
	}
	return info, nil
}

// DirtyFiles reports the files the snapshot's reader serves with content that differs
// from disk.
//
// Returns map[string]struct{} which holds the paths.
// Returns bool which is false when the reader cannot tell.
func (s *sourceSnapshot) DirtyFiles() (map[string]struct{}, bool) {
	if dirtyReader, ok := s.reader.(annotator_domain.DirtyFilesReader); ok {
		return dirtyReader.DirtyFiles()
	}
	return nil, false
}

// ContentUnchanged reports whether a path's content, as hashed for this build, equals
// previous, without reading the file.
//
// Takes path (string) which is the file.
// Takes previous ([]byte) which is the content to compare with.
//
// Returns bool which is false when the snapshot holds no hash for the path or the content
// differs.
func (s *sourceSnapshot) ContentUnchanged(_ context.Context, path string, previous []byte) bool {
	s.stats.compared.Add(1)
	hash, ok := s.hashOf(path)
	return ok && hash == hashBytes(previous)
}

// diskKeyedCachesApply reports whether caches keyed on the file on disk, its stat or its
// index stamp, describe what the reader returns for path. They do not for a file the
// reader serves from an editor buffer, whose content changes without the disk file
// changing.
//
// Takes path (string) which is the file.
//
// Returns bool which is true when disk-keyed hash caches apply.
func (s *sourceSnapshot) diskKeyedCachesApply(path string) bool {
	s.inMemoryOnce.Do(func() {
		if dirtyReader, ok := s.reader.(annotator_domain.DirtyFilesReader); ok {
			s.inMemory, _ = dirtyReader.DirtyFiles()
		}
	})
	_, served := s.inMemory[path]
	return !served
}

// contentsFor loads the requested paths from the snapshot.
//
// Takes paths ([]string) which lists the files.
//
// Returns map[string][]byte which maps each path to its content.
// Returns error when a file cannot be read, changed since it was hashed, or ctx ends.
//
// Concurrency: A bounded worker group reads paths in parallel and finishes before return.
func (s *sourceSnapshot) contentsFor(ctx context.Context, paths []string) (map[string][]byte, error) {
	contents := make(map[string][]byte, len(paths))
	var contentsMu sync.Mutex
	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(hashingFileReadWorkers)
	for _, path := range paths {
		group.Go(func() error {
			content, err := s.ReadFile(groupCtx, path)
			if err != nil {
				return err
			}
			contentsMu.Lock()
			contents[path] = content
			contentsMu.Unlock()
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return nil, fmt.Errorf("reading build sources: %w", err)
	}
	return contents, nil
}

// recordHash stores a file's hash.
//
// Takes path (string) which identifies the hashed file.
// Takes hash (string) which is its hash.
//
// Concurrency: The snapshot lock protects hash updates.
func (s *sourceSnapshot) recordHash(path, hash string) {
	s.mu.Lock()
	s.hashes[path] = hash
	s.mu.Unlock()
}

// hashOf returns a recorded hash.
//
// Takes path (string) which identifies the file to look up.
//
// Returns string which holds the hash on a hit.
// Returns bool which reports whether a hash was recorded for the path.
//
// Concurrency: The snapshot lock protects hash lookups.
func (s *sourceSnapshot) hashOf(path string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	hash, ok := s.hashes[path]
	return hash, ok
}

// isRacy reports whether a modification time is too close to the snapshot for a cached
// hash keyed on it to be trusted.
//
// Takes modTime (time.Time) which is the file's modification time.
//
// Returns bool which is true inside the racy window.
func (s *sourceSnapshot) isRacy(modTime time.Time) bool {
	return !modTime.Before(s.takenAt.Add(-racyWindow))
}

// newSourceSnapshot starts a snapshot over a reader.
//
// Takes reader (annotator_domain.FSReaderPort) which reads the sources.
// Takes takenAt (time.Time) which is when the build started.
//
// Returns *sourceSnapshot which is empty.
func newSourceSnapshot(reader annotator_domain.FSReaderPort, takenAt time.Time) *sourceSnapshot {
	return &sourceSnapshot{
		reader:         reader,
		contents:       make(map[string][]byte),
		hashes:         make(map[string]string),
		recent:         nil,
		universe:       nil,
		contentVersion: nil,
		sources:        nil,
		takenAt:        takenAt,
		stats:          buildStatsCounters{},
		mu:             sync.Mutex{},
		inMemory:       nil,
		inMemoryOnce:   sync.Once{},
		stampedHits:    make(map[string]struct{}),
		indexVersion:   0,
		indexed:        false,
	}
}
