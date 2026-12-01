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
	goast "go/ast"
	"go/parser"
	"go/token"
	"sync"
	"sync/atomic"
)

// localFileSource supplies parsed Go files from the current overlay. Fresh builds reuse
// their parsed files and cached builds parse individual files on demand.
type localFileSource struct {
	// files holds parsed files by path, filled eagerly or on first use, under mu.
	files map[string]*goast.File

	// overlay holds the unparsed contents for lazy parsing, or nil when eager.
	overlay map[string][]byte

	// parsed counts lazy parses, for tests.
	parsed atomic.Int64

	// mu guards files.
	mu sync.Mutex
}

// newEagerLocalFiles wraps already parsed files.
//
// Takes files (map[string]*goast.File) which are the parsed files by path.
//
// Returns *localFileSource which serves them.
func newEagerLocalFiles(files map[string]*goast.File) *localFileSource {
	if files == nil {
		files = make(map[string]*goast.File)
	}
	return &localFileSource{files: files, overlay: nil, parsed: atomic.Int64{}, mu: sync.Mutex{}}
}

// newLazyLocalFiles wraps overlay contents to parse on first use.
//
// Takes overlay (map[string][]byte) which is the build's overlay. It must not change.
//
// Returns *localFileSource which parses files on demand.
func newLazyLocalFiles(overlay map[string][]byte) *localFileSource {
	return &localFileSource{files: make(map[string]*goast.File), overlay: overlay, parsed: atomic.Int64{}, mu: sync.Mutex{}}
}

// file returns a file's syntax tree, parsing it on first use in lazy mode. Concurrent
// readers may parse the same file outside the lock and share the first stored result.
//
// Takes path (string) which is the file path.
//
// Returns *goast.File which is the syntax tree.
// Returns bool which is false when the file is not in the overlay or does not parse, or
// the source is nil.
//
// Concurrency: Parsing runs outside the lock. When readers race, the first stored result
// wins.
func (s *localFileSource) file(path string) (*goast.File, bool) {
	if s == nil {
		return nil, false
	}
	s.mu.Lock()
	if file, ok := s.files[path]; ok {
		s.mu.Unlock()
		return file, file != nil
	}
	content, ok := s.overlay[path]
	s.mu.Unlock()
	if !ok {
		return nil, false
	}
	s.parsed.Add(1)
	file, err := parser.ParseFile(token.NewFileSet(), path, content, parser.AllErrors)
	if err != nil {
		file = nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if stored, ok := s.files[path]; ok {
		return stored, stored != nil
	}
	s.files[path] = file
	return file, file != nil
}
