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

	"piko.sh/piko/internal/boundedmemo"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/resolver/resolver_domain"
)

const (
	// defaultScriptFactsMemoLimit bounds how many .pk contents the memo remembers unless
	// WithScriptFactsMemoLimit sets another bound.
	defaultScriptFactsMemoLimit = 4096
)

// scriptFacts stores a component's script hash, imported templates and digest of template
// inputs to introspection.
type scriptFacts struct {
	// scriptHash is the xxhash of the path and Go script, or empty without a script.
	scriptHash string

	// phase1Digest identifies the template inputs used by type introspection.
	phase1Digest string

	// interfaceDigest identifies a script's interface independently of its function bodies.
	// It is empty when there is no script or parsing fails.
	interfaceDigest string

	// contentModulePath is the module a collection component sources its content from, or
	// empty otherwise.
	contentModulePath string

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

// scriptFactsOf returns a .pk file's facts, reading and handing it to the component facts
// source only when its content is new to the memo.
//
// Takes snapshot (*sourceSnapshot) which provides the file hash and, on a memo miss, the
// content.
// Takes resolver (resolver_domain.ResolverPort) which identifies the module, so the facts
// source shares the graph builder's component cache entry.
// Takes path (string) which is the .pk file.
//
// Returns scriptFacts which are the file's facts.
// Returns error when the file cannot be hashed, read or parsed.
func (s *coordinatorService) scriptFactsOf(
	ctx context.Context,
	snapshot *sourceSnapshot,
	resolver resolver_domain.ResolverPort,
	path string,
) (scriptFacts, error) {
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
	if facts, ok := s.scriptFacts.Get(key); ok {
		return facts, nil
	}

	content, err := snapshot.ReadFile(ctx, path)
	if err != nil {
		return scriptFacts{}, err
	}
	componentFacts, err := s.componentFactsSource().ComponentFacts(ctx, resolver, path, content)
	if err != nil {
		return scriptFacts{}, err
	}
	facts := scriptFactsFrom(componentFacts)
	if err := s.scriptFacts.Put(key, facts); err != nil {
		_, l := logger_domain.From(ctx, log)
		l.Trace(ctx, "Script facts were not memoised", logger_domain.String("path", path), logger_domain.Error(err))
	}
	return facts, nil
}

// newScriptFactsMemo creates a bounded cache of parsed script facts keyed by path and
// content hash.
//
// Takes limit (int) which bounds the entry count. A nonpositive limit uses
// defaultScriptFactsMemoLimit.
//
// Returns *boundedmemo.Memo[scriptFactsKey, scriptFacts] which is empty.
func newScriptFactsMemo(limit int) *boundedmemo.Memo[scriptFactsKey, scriptFacts] {
	if limit <= 0 {
		limit = defaultScriptFactsMemoLimit
	}
	return boundedmemo.New(boundedmemo.WithMaxEntries[scriptFactsKey, scriptFacts](limit))
}
