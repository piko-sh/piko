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
	"fmt"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/cespare/xxhash/v2"

	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/pathutil"
	"piko.sh/piko/internal/sfcparser"
)

const (
	// defaultScriptFactsMemoLimit bounds how many .pk contents the memo remembers unless
	// WithScriptFactsMemoLimit sets another bound.
	defaultScriptFactsMemoLimit = 4096

	// unparsablePhase1Prefix marks a template whose parse errors require hashing its full
	// contents.
	unparsablePhase1Prefix = "unparsable:"
)

// scriptFacts stores a component's script hash, imported templates and digest of template
// inputs to introspection.
type scriptFacts struct {
	// scriptHash is the xxhash of the path and Go script, or empty without a script.
	scriptHash string

	// phase1Digest identifies the template inputs used by type introspection.
	phase1Digest string

	// pkImports lists the .pk import paths of the Go script.
	pkImports []string
}

// scriptFactsKey identifies a component by path and content hash.
type scriptFactsKey struct {
	// path is the .pk file.
	path string

	// hash is the file's content hash.
	hash string
}

// scriptFactsMemo caches parsed script facts by path and content hash.
//
// When the cache is full, the oldest entry is evicted.
type scriptFactsMemo struct {
	// entries stores script facts by path and content hash under mu.
	entries map[scriptFactsKey]scriptFacts

	// order records insertion order under mu, oldest first.
	order []scriptFactsKey

	// limit sets the maximum entry count, with nonpositive values selecting the default.
	limit int

	// mu guards entries and order.
	mu sync.Mutex
}

// get looks up the script facts for a path and content hash.
//
// Takes key (scriptFactsKey) which identifies the path and content.
//
// Returns scriptFacts which holds the cached script facts on a hit.
// Returns bool which reports whether the key was found.
//
// Concurrency: The memo lock protects lookups during insertions and eviction.
func (m *scriptFactsMemo) get(key scriptFactsKey) (scriptFacts, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	facts, ok := m.entries[key]
	return facts, ok
}

// put remembers facts, evicting the oldest entry when full.
//
// Takes key (scriptFactsKey) which identifies the path and content.
// Takes facts (scriptFacts) which supplies the parsed facts for this source version.
//
// Concurrency: Insertion and eviction happen under the same lock.
func (m *scriptFactsMemo) put(key scriptFactsKey, facts scriptFacts) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entries == nil {
		m.entries = make(map[scriptFactsKey]scriptFacts)
	}
	if _, ok := m.entries[key]; ok {
		return
	}
	limit := m.limit
	if limit <= 0 {
		limit = defaultScriptFactsMemoLimit
	}
	for len(m.order) >= limit {
		delete(m.entries, m.order[0])
		m.order = slices.Delete(m.order, 0, 1)
	}
	m.entries[key] = facts
	m.order = append(m.order, key)
}

// scriptFactsOf returns a .pk file's facts, parsing it only when its content is new.
//
// Takes snapshot (*sourceSnapshot) which provides the file hash and, on a memo miss, the
// content.
// Takes path (string) which is the .pk file.
//
// Returns scriptFacts which are the file's facts.
// Returns error when the file cannot be hashed, read or parsed.
func (s *coordinatorService) scriptFactsOf(ctx context.Context, snapshot *sourceSnapshot, path string) (scriptFacts, error) {
	fileHash, hashed := snapshot.hashOf(path)
	if !hashed {
		hash, err := s.hashSnapshotPath(ctx, snapshot, path)
		if err != nil {
			return scriptFacts{}, fmt.Errorf("processing file for hash %s: %w", path, err)
		}
		snapshot.recordHash(path, hash)
		fileHash = hash
	}
	key := scriptFactsKey{path: path, hash: fileHash}
	if facts, ok := s.scriptFacts.get(key); ok {
		return facts, nil
	}

	content, err := snapshot.ReadFile(ctx, path)
	if err != nil {
		return scriptFacts{}, err
	}
	facts, err := computeScriptFacts(ctx, path, content)
	if err != nil {
		return scriptFacts{}, err
	}
	s.scriptFacts.put(key, facts)
	return facts, nil
}

// computeScriptFacts parses a .pk file's content into its facts.
//
// Takes path (string) which identifies the file.
// Takes content ([]byte) which is the file content.
//
// Returns scriptFacts which holds the script hash, template imports and introspection
// digest.
// Returns error when the component source or its Go imports cannot be parsed.
func computeScriptFacts(ctx context.Context, path string, content []byte) (scriptFacts, error) {
	sfcResult, err := sfcparser.Parse(content)
	if err != nil {
		return scriptFacts{}, fmt.Errorf("failed to parse SFC for '%s': %w", path, err)
	}

	var facts scriptFacts
	if goScript, ok := sfcResult.GoScript(); ok {
		scriptHasher := xxhash.New()
		_, _ = scriptHasher.WriteString(path)
		_, _ = scriptHasher.WriteString(goScript.Content)
		facts.scriptHash = hexDigest(scriptHasher.Sum64())

		if strings.TrimSpace(goScript.Content) != "" {
			imports, importErr := pkImportsOf(goScript.Content)
			if importErr != nil {
				return scriptFacts{}, fmt.Errorf("failed to parse imports for '%s': %w", path, importErr)
			}
			facts.pkImports = imports
		}
	}

	component, _, parseErr := annotator_domain.ParsePK(ctx, content, path)
	switch {
	case parseErr == nil && component != nil:
		facts.phase1Digest = annotator_domain.Phase1ProjectionOf(component).Digest()
	default:
		_, l := logger_domain.From(ctx, log)
		l.Trace("Component has parse errors; keying it by its content",
			logger_domain.String("path", path), logger_domain.Error(parseErr))
		facts.phase1Digest = unparsablePhase1Prefix + hashBytes(content)
	}
	return facts, nil
}

// pkImportsOf returns the .pk import paths of a Go script.
//
// Takes script (string) which is the Go script source.
//
// Returns []string which lists the .pk imports.
// Returns error when the imports cannot be parsed.
func pkImportsOf(script string) ([]string, error) {
	file, err := parser.ParseFile(token.NewFileSet(), "", script, parser.ImportsOnly)
	if err != nil {
		return nil, err
	}
	var imports []string
	for _, spec := range file.Imports {
		pathValue, unquoteErr := strconv.Unquote(spec.Path.Value)
		if unquoteErr != nil {
			return nil, fmt.Errorf("unquoting import path %s: %w", spec.Path.Value, unquoteErr)
		}
		if pathutil.HasSuffixFold(pathValue, ".pk") {
			imports = append(imports, pathValue)
		}
	}
	return imports, nil
}
