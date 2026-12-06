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

package resolver_adapters

import (
	"path/filepath"
	"strings"
	"sync"
)

const (
	// maxResolvedPKPaths sets the number of component paths the resolver caches before
	// clearing the cache.
	maxResolvedPKPaths = 16384
)

// resolvedPKPathKey identifies an import by its written path and, for an @ alias, the
// importing directory.
type resolvedPKPathKey struct {
	// importPath is the import path as written.
	importPath string

	// containingDirectory is the importing file's directory for an @ alias, and empty
	// otherwise.
	containingDirectory string
}

// resolvedPKPaths caches successful component resolutions between module scans. Failed
// lookups are retried.
type resolvedPKPaths struct {
	// paths maps a resolution to its absolute path, under mu.
	paths map[resolvedPKPathKey]string

	// mu guards paths.
	mu sync.RWMutex
}

// resolvedPKPathKeyOf returns the memo key of a resolution, or false for an import the
// chain must not remember, such as a remote component.
//
// Takes importPath (string) which is the import path as written.
// Takes containingFilePath (string) which is the importing file.
//
// Returns resolvedPKPathKey which is the key.
// Returns bool which is false when the resolution is not remembered.
func resolvedPKPathKeyOf(importPath, containingFilePath string) (resolvedPKPathKey, bool) {
	if strings.HasPrefix(importPath, "http://") || strings.HasPrefix(importPath, "https://") {
		return resolvedPKPathKey{}, false
	}
	if !hasModuleAliasPrefix(importPath) {
		return resolvedPKPathKey{importPath: importPath, containingDirectory: ""}, true
	}
	if containingFilePath == "" {
		return resolvedPKPathKey{}, false
	}
	return resolvedPKPathKey{importPath: importPath, containingDirectory: filepath.Dir(containingFilePath)}, true
}

// get returns a remembered resolution.
//
// Takes key (resolvedPKPathKey) which identifies the resolution.
//
// Returns string which is the absolute path on a hit.
// Returns bool which is true on a hit.
//
// Concurrency: Safe for concurrent use.
func (m *resolvedPKPaths) get(key resolvedPKPathKey) (string, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	path, ok := m.paths[key]
	return path, ok
}

// put remembers a resolution, emptying the memo first when it is full.
//
// Takes key (resolvedPKPathKey) which identifies the resolution.
// Takes path (string) which is the absolute path.
//
// Concurrency: Safe for concurrent use.
func (m *resolvedPKPaths) put(key resolvedPKPathKey, path string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.paths == nil || len(m.paths) >= maxResolvedPKPaths {
		m.paths = make(map[resolvedPKPathKey]string)
	}
	m.paths[key] = path
}

// reset forgets every resolution, as when the chain's modules are detected again.
//
// Concurrency: Safe for concurrent use.
func (m *resolvedPKPaths) reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.paths = nil
}
