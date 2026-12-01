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

package lifecycle_domain

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"piko.sh/piko/internal/registry/registry_dto"
)

type recordingSeedSink struct {
	upsertErr   error
	seedDelay   time.Duration
	content     map[string]string
	files       []SeedFile
	walkErrors  []string
	prepared    []string
	inFlight    atomic.Int32
	maxInFlight atomic.Int32
	mu          sync.Mutex
}

func newRecordingSeedSink() *recordingSeedSink {
	return &recordingSeedSink{content: map[string]string{}}
}

func (s *recordingSeedSink) UpsertContent(_ context.Context, artefactID string, content []byte, _ []registry_dto.NamedProfile) error {
	if s.upsertErr != nil {
		return s.upsertErr
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.content[artefactID] = string(content)
	return nil
}

func (s *recordingSeedSink) PrepareExternalRoots(_ context.Context, roots []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prepared = append(s.prepared, roots...)
}

func (s *recordingSeedSink) SeedFile(_ context.Context, file SeedFile) {
	current := s.inFlight.Add(1)
	for {
		seen := s.maxInFlight.Load()
		if current <= seen || s.maxInFlight.CompareAndSwap(seen, current) {
			break
		}
	}
	if s.seedDelay > 0 {
		time.Sleep(s.seedDelay)
	}
	s.mu.Lock()
	s.files = append(s.files, file)
	s.mu.Unlock()
	s.inFlight.Add(-1)
}

func (s *recordingSeedSink) WalkFailed(_ context.Context, path string, _ error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.walkErrors = append(s.walkErrors, path)
}

func (s *recordingSeedSink) artefactIDs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]string, 0, len(s.files))
	for _, file := range s.files {
		ids = append(ids, file.ArtefactID)
	}
	slices.Sort(ids)
	return ids
}

var (
	errSeedTest = errors.New("seed test failure")
)
