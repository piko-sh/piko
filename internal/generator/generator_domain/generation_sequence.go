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

package generator_domain

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"sync"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/generator/generator_schema/generation_state_pwk"
	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	// generationRecordPath holds the number of the last committed generation. Its leading
	// dot keeps it out of the Go package and embedded trees under dist.
	generationRecordPath = distDir + "/.piko-generation"

	// generationRecordLimit bounds the bytes of a generation record.
	generationRecordLimit = 4096
)

var (
	// errGenerationRecordInvalid reports a generation record that is truncated, corrupt or
	// of another schema.
	errGenerationRecordInvalid = errors.New("invalid generation record")

	// errNoGenerationStore reports a persisted sequence constructed without a file store.
	errNoGenerationStore = errors.New("a persisted generation sequence needs a file store")
)

// GenerationSequence assigns increasing generation numbers for a project.
//
// A persisted sequence accounts for the last committed generation under the commit lock.
// A process-local sequence numbers builds that do not commit.
//
// Safe for concurrent use.
type GenerationSequence struct {
	// files reads the committed generation, or nil for a process sequence.
	files GenerationFileStorePort

	// issued is the last number issued, under mu.
	issued uint64

	// mu guards issued and is never held while the committed number is read.
	mu sync.Mutex
}

// PersistedGenerationSequence issues numbers above the last generation committed to the
// project's dist directory by any process.
//
// Takes files (GenerationFileStorePort) which is the project's file store.
//
// Returns *GenerationSequence which issues numbers above the committed one.
// Returns error when files is nil.
func PersistedGenerationSequence(files GenerationFileStorePort) (*GenerationSequence, error) {
	if files == nil {
		return nil, errNoGenerationStore
	}
	return &GenerationSequence{files: files, issued: 0, mu: sync.Mutex{}}, nil
}

// processGenerationSequence numbers generations for builds that do not share a persistent
// commit record.
//
// Returns *GenerationSequence which numbers this process's builds from one.
func processGenerationSequence() *GenerationSequence {
	return &GenerationSequence{files: nil, issued: 0, mu: sync.Mutex{}}
}

// Issue returns one more than the last generation issued or, for a persisted sequence,
// the last generation committed, whichever is higher.
//
// Returns uint64 which is the new generation number.
// Returns error when the commit lock cannot be taken or the committed number cannot be
// read.
//
// Concurrency: Concurrent callers receive distinct generation numbers.
func (s *GenerationSequence) Issue(ctx context.Context) (uint64, error) {
	committed, err := s.committedGeneration(ctx)
	if err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.issued = max(s.issued, committed) + 1
	return s.issued, nil
}

// committedGeneration reads the committed generation under the commit lock.
//
// Returns uint64 which is the committed generation, zero for a process sequence.
// Returns error when the lock cannot be taken or the record cannot be read.
func (s *GenerationSequence) committedGeneration(ctx context.Context) (uint64, error) {
	if s.files == nil {
		return 0, nil
	}
	ctx, l := logger_domain.From(ctx, log)
	lock, err := s.files.LockCommits(ctx)
	if err != nil {
		return 0, fmt.Errorf("taking the commit lock to number a generation: %w", err)
	}
	defer func() {
		if err := lock.Close(); err != nil {
			l.Warn(ctx, "Could not release the generation commit lock", logger_domain.Error(err))
		}
	}()
	return readCommittedGeneration(ctx, s.files)
}

// encodeGenerationRecord serialises the committed generation number as a checksummed
// Periwinkle frame.
//
// Takes generation (uint64) which is the committed generation.
//
// Returns []byte which is the encoded record.
// Returns error when the record cannot be encoded.
func encodeGenerationRecord(generation uint64) ([]byte, error) {
	generationRecordDefault.Ensure()
	frame, err := generation_state_pwk.EncodeGenerationRecord(nil,
		&generation_state_pwk.GenerationRecord{Generation: generation}, wire.WithChecksum(true))
	if err != nil {
		return nil, fmt.Errorf("encoding the generation record: %w", err)
	}
	return frame, nil
}

// decodeGenerationRecord verifies a persisted record and returns the committed generation
// number.
//
// Takes data ([]byte) which is the persisted record.
//
// Returns uint64 which is the committed generation.
// Returns error when the record is not valid, wrapping errGenerationRecordInvalid.
func decodeGenerationRecord(data []byte) (uint64, error) {
	generationRecordDefault.Ensure()
	view, err := generation_state_pwk.OpenGenerationRecord(data, nil)
	if err != nil {
		return 0, fmt.Errorf("%w: %w", errGenerationRecordInvalid, err)
	}
	return view.Generation(), nil
}

// readCommittedGeneration reads the generation last committed to dist.
//
// A missing record is generation zero. A record that cannot be decoded is reported and
// read as zero. The next commit replaces it.
//
// Takes files (GenerationFileStorePort) which is the project's file store.
//
// Returns uint64 which is the committed generation.
// Returns error when the record exists but cannot be read.
func readCommittedGeneration(ctx context.Context, files GenerationFileStorePort) (uint64, error) {
	data, err := files.ReadFile(generationRecordPath, generationRecordLimit)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("reading the committed generation: %w", err)
	}
	generation, err := decodeGenerationRecord(data)
	if err != nil {
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "Ignoring an invalid generation record; the next commit replaces it", logger_domain.Error(err))
		return 0, nil
	}
	return generation, nil
}
