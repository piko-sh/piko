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
	"encoding/hex"
	"fmt"
	"io/fs"
	"sync"
	"testing"
	"time"

	"path/filepath"
	"strings"

	"github.com/cespare/xxhash/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
)

type mockFileHashCache struct {
	persistErr error
	entries    map[string]fileHashCacheEntry
	getCalls   int
	setCalls   int
	loadCalls  int
	mu         sync.Mutex
}

type fileHashCacheEntry struct {
	modTime time.Time
	hash    string
	size    int64
}

func newMockFileHashCache() *mockFileHashCache {
	return &mockFileHashCache{
		entries: make(map[string]fileHashCacheEntry),
	}
}

func (m *mockFileHashCache) Get(_ context.Context, path string, modTime time.Time, size int64) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.getCalls++
	entry, ok := m.entries[path]
	if !ok {
		return "", false
	}
	if !entry.modTime.Equal(modTime) || entry.size != size {
		return "", false
	}
	return entry.hash, true
}

func (m *mockFileHashCache) Set(_ context.Context, path string, modTime time.Time, size int64, hash string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.setCalls++
	m.entries[path] = fileHashCacheEntry{hash: hash, modTime: modTime, size: size}
}

func (m *mockFileHashCache) Load(_ context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.loadCalls++
	return nil
}

func (m *mockFileHashCache) Persist(_ context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.persistErr
}

func TestIsRelevantGoFile(t *testing.T) {
	testCases := []struct {
		name     string
		filename string
		expected bool
	}{
		{
			name:     "regular go file",
			filename: "main.go",
			expected: true,
		},
		{
			name:     "test file",
			filename: "main_test.go",
			expected: false,
		},
		{
			name:     "not a go file",
			filename: "readme.md",
			expected: false,
		},
		{
			name:     "go file in path",
			filename: "handler.go",
			expected: true,
		},
		{
			name:     "test file with prefix",
			filename: "something_test.go",
			expected: false,
		},
		{
			name:     "file ending in go but not go extension",
			filename: "mango",
			expected: false,
		},
		{
			name:     "empty string",
			filename: "",
			expected: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			result := isRelevantGoFile(tc.filename)
			assert.Equal(t, tc.expected, result)
		})
	}
}

func TestHandleDirEntry(t *testing.T) {
	s := &coordinatorService{}

	testCases := []struct {
		name        string
		dirname     string
		description string
		expectSkip  bool
	}{
		{
			name:        "regular directory",
			dirname:     "src",
			expectSkip:  false,
			description: "Regular directories should not be skipped",
		},
		{
			name:        "hidden directory (git)",
			dirname:     ".git",
			expectSkip:  true,
			description: "Hidden directories should be skipped",
		},
		{
			name:        "hidden directory (vscode)",
			dirname:     ".vscode",
			expectSkip:  true,
			description: "IDE directories should be skipped",
		},
		{
			name:        "vendor directory",
			dirname:     "vendor",
			expectSkip:  true,
			description: "Vendor directory should be skipped",
		},
		{
			name:        "dist directory",
			dirname:     "dist",
			expectSkip:  true,
			description: "Build output directory should be skipped",
		},
		{
			name:        "node_modules directory",
			dirname:     "node_modules",
			expectSkip:  true,
			description: "Node modules should be skipped",
		},
		{
			name:        "components directory",
			dirname:     "components",
			expectSkip:  false,
			description: "Source directories should not be skipped",
		},
		{
			name:        "hidden directory (idea)",
			dirname:     ".idea",
			expectSkip:  true,
			description: "IDE directories should be skipped",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			err := s.handleDirEntry(tc.dirname)
			if tc.expectSkip {
				assert.ErrorIs(t, err, fs.SkipDir, tc.description)
			} else {
				assert.NoError(t, err, tc.description)
			}
		})
	}
}

func TestGetEntrypointPaths(t *testing.T) {
	t.Run("empty entry points", func(t *testing.T) {
		result := getEntrypointPaths(nil)
		assert.Empty(t, result)
	})

	t.Run("single entry point", func(t *testing.T) {
		entryPoints := []annotator_dto.EntryPoint{
			{Path: "/project/pages/index.pk", IsPage: true},
		}
		result := getEntrypointPaths(entryPoints)
		require.Len(t, result, 1)
		assert.Equal(t, "/project/pages/index.pk", result[0])
	})

	t.Run("multiple entry points", func(t *testing.T) {
		entryPoints := []annotator_dto.EntryPoint{
			{Path: "/project/pages/index.pk", IsPage: true},
			{Path: "/project/pages/about.pk", IsPage: true},
			{Path: "/project/components/header.pk", IsPage: false},
		}
		result := getEntrypointPaths(entryPoints)
		require.Len(t, result, 3)
		assert.Equal(t, "/project/pages/index.pk", result[0])
		assert.Equal(t, "/project/pages/about.pk", result[1])
		assert.Equal(t, "/project/components/header.pk", result[2])
	})
}

func TestGetEffectiveResolver(t *testing.T) {
	defaultResolver := &resolver_domain.MockResolver{GetBaseDirFunc: func() string { return "/default" }}
	overrideResolver := &resolver_domain.MockResolver{GetBaseDirFunc: func() string { return "/override" }}

	s := &coordinatorService{
		resolver: defaultResolver,
	}

	t.Run("nil build options returns default resolver", func(t *testing.T) {
		result := s.getEffectiveResolver(nil)
		assert.Same(t, defaultResolver, result)
	})

	t.Run("build options without resolver returns default", func(t *testing.T) {
		result := s.getEffectiveResolver(&coordinator_dto.BuildRequest{})
		assert.Same(t, defaultResolver, result)
	})

	t.Run("build options with resolver override", func(t *testing.T) {
		result := s.getEffectiveResolver(&coordinator_dto.BuildRequest{Resolver: overrideResolver})
		assert.Same(t, overrideResolver, result)
	})
}

func TestHashDeterminism(t *testing.T) {
	t.Run("xxhash produces consistent results", func(t *testing.T) {
		content := []byte("test content for hashing")

		hasher1 := xxhash.New()
		_, _ = hasher1.Write(content)
		hash1 := hex.EncodeToString(hasher1.Sum(nil))

		hasher2 := xxhash.New()
		_, _ = hasher2.Write(content)
		hash2 := hex.EncodeToString(hasher2.Sum(nil))

		assert.Equal(t, hash1, hash2, "Same content should always produce same hash")
	})

	t.Run("order of writes affects hash", func(t *testing.T) {
		hasher1 := xxhash.New()
		_, _ = hasher1.WriteString("/a.go")
		_, _ = hasher1.WriteString("hash_a")
		_, _ = hasher1.WriteString("/b.go")
		_, _ = hasher1.WriteString("hash_b")
		hash1 := hex.EncodeToString(hasher1.Sum(nil))

		hasher2 := xxhash.New()
		_, _ = hasher2.WriteString("/b.go")
		_, _ = hasher2.WriteString("hash_b")
		_, _ = hasher2.WriteString("/a.go")
		_, _ = hasher2.WriteString("hash_a")
		hash2 := hex.EncodeToString(hasher2.Sum(nil))

		assert.NotEqual(t, hash1, hash2, "Different order should produce different hash")
	})
}

func TestFileHashCacheIntegration(t *testing.T) {
	t.Run("cache miss triggers file read", func(t *testing.T) {
		cache := newMockFileHashCache()
		ctx := t.Context()
		modTime := time.Now()

		hash, found := cache.Get(ctx, "/test.go", modTime, 0)
		assert.False(t, found)
		assert.Empty(t, hash)
		assert.Equal(t, 1, cache.getCalls)
	})

	t.Run("cache hit returns stored hash", func(t *testing.T) {
		cache := newMockFileHashCache()
		ctx := t.Context()
		modTime := time.Now()

		cache.Set(ctx, "/test.go", modTime, 0, "cached_hash")
		hash, found := cache.Get(ctx, "/test.go", modTime, 0)

		assert.True(t, found)
		assert.Equal(t, "cached_hash", hash)
	})

	t.Run("cache miss when modtime differs", func(t *testing.T) {
		cache := newMockFileHashCache()
		ctx := t.Context()
		originalTime := time.Now()
		newTime := originalTime.Add(time.Second)

		cache.Set(ctx, "/test.go", originalTime, 0, "cached_hash")
		hash, found := cache.Get(ctx, "/test.go", newTime, 0)

		assert.False(t, found)
		assert.Empty(t, hash)
	})
}

func TestHasherDependencyDiscoverer(t *testing.T) {
	t.Run("discovers entry points", func(t *testing.T) {

		fsReader := &mockFSReader{
			Files: map[string][]byte{
				"/project/pages/index.pk": []byte(`<script lang="go">
package pages
</script>`),
			},
		}
		resolver := &resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		}

		discoverer := &hasherDependencyDiscoverer{
			resolver:  resolver,
			importsOf: importsFromReader(fsReader),
		}

		paths, err := discoverer.Discover(t.Context(), []string{"test-module/pages/index.pk"})
		require.NoError(t, err)
		assert.Len(t, paths, 1)
	})

	t.Run("discovers imports from pk files", func(t *testing.T) {

		fsReader := &mockFSReader{
			Files: map[string][]byte{
				"/project/pages/index.pk": []byte(`<script lang="go">
package pages

import "test-module/components/header.pk"
</script>`),
				"/project/components/header.pk": []byte(`<script lang="go">
package components
</script>`),
			},
		}
		resolver := &resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		}

		discoverer := &hasherDependencyDiscoverer{
			resolver:  resolver,
			importsOf: importsFromReader(fsReader),
		}

		paths, err := discoverer.Discover(t.Context(), []string{"test-module/pages/index.pk"})
		require.NoError(t, err)
		assert.Len(t, paths, 2)
	})

	t.Run("ignores non-pk imports", func(t *testing.T) {
		fsReader := &mockFSReader{
			Files: map[string][]byte{
				"/project/pages/index.pk": []byte(`<script lang="go">
package pages

import "fmt"
import "github.com/some/package"
</script>`),
			},
		}
		resolver := &resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		}

		discoverer := &hasherDependencyDiscoverer{
			resolver:  resolver,
			importsOf: importsFromReader(fsReader),
		}

		paths, err := discoverer.Discover(t.Context(), []string{"test-module/pages/index.pk"})
		require.NoError(t, err)
		assert.Len(t, paths, 1, "Should only include the entry point, not non-pk imports")
	})

	t.Run("handles pk file without script block", func(t *testing.T) {
		fsReader := &mockFSReader{
			Files: map[string][]byte{
				"/project/pages/index.pk": []byte(`<template>
<div>No script</div>
</template>`),
			},
		}
		resolver := &resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				const moduleName = "test-module"
				if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
					relPath := after
					return filepath.Join("/project", relPath), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		}

		discoverer := &hasherDependencyDiscoverer{
			resolver:  resolver,
			importsOf: importsFromReader(fsReader),
		}

		paths, err := discoverer.Discover(t.Context(), []string{"test-module/pages/index.pk"})
		require.NoError(t, err)
		assert.Len(t, paths, 1)
	})
}

func importsFromReader(reader annotator_domain.FSReaderPort) func(ctx context.Context, path string) ([]string, error) {
	return func(ctx context.Context, path string) ([]string, error) {
		content, err := reader.ReadFile(ctx, path)
		if err != nil {
			return nil, fmt.Errorf("failed to read file during hash discovery '%s': %w", path, err)
		}
		facts, err := computeScriptFacts(ctx, path, content)
		if err != nil {
			return nil, err
		}
		return facts.pkImports, nil
	}
}

func requestWithEntryPoints(request *coordinator_dto.BuildRequest, entryPoints []annotator_dto.EntryPoint) *coordinator_dto.BuildRequest {
	request.EntryPoints = entryPoints
	return request
}

func TestRelativeToBase(t *testing.T) {
	t.Parallel()

	relPath, inside := relativeToBase("/project", "/project/pages/index.pk")
	assert.True(t, inside)
	assert.Equal(t, "pages/index.pk", relPath)

	_, inside = relativeToBase("/project", "/project-other/pages/index.pk")
	assert.False(t, inside, "a sibling sharing the prefix is outside the base")

	_, inside = relativeToBase("/project", "/project")
	assert.False(t, inside)

	relPath, inside = relativeToBase("/project/", "/project/a.go")
	assert.True(t, inside)
	assert.Equal(t, "a.go", relPath)
}

func TestHexDigest_MatchesTheHasherSum(t *testing.T) {
	t.Parallel()

	content := []byte("<template><p>hello</p></template>")
	hasher := xxhash.New()
	_, _ = hasher.Write(content)

	assert.Equal(t, hex.EncodeToString(hasher.Sum(nil)), hashBytes(content), "cache keys are unchanged")
}
