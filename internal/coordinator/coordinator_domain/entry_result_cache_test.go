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
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

func TestEntryResultCache_EvictsTheLeastRecentlyUsed(t *testing.T) {
	t.Parallel()

	cache := newEntryResultCache(2, 0)
	for index := range 3 {
		cache.put(fmt.Sprintf("key-%d", index), &entryResult{})
		if index == 1 {
			_, hit := cache.get("key-0")
			require.True(t, hit)
		}
	}

	assert.Equal(t, 2, cache.size())
	_, hit := cache.get("key-1")
	assert.False(t, hit, "key-1 was least recently used")
	_, hit = cache.get("key-0")
	assert.True(t, hit)
}

func TestEntryResultCache_Clear(t *testing.T) {
	t.Parallel()

	cache := newEntryResultCache(4, 0)
	cache.put("a", &entryResult{})
	cache.put("b", &entryResult{})
	cache.clear()

	assert.Equal(t, 0, cache.size())
	assert.NotPanics(t, func() { (*entryResultCache)(nil).clear() })
}

func TestEntryResultCache_FitToProjectKeepsTwoVersionsOfEachComponent(t *testing.T) {
	t.Parallel()

	const components = 3
	cache := newEntryResultCache(defaultEntryResultCacheLimit, 0)
	for version := range 5 {
		for component := range components {
			cache.put(fmt.Sprintf("v%d-c%d", version, component), &entryResult{})
		}
		cache.fitToProject("/project", components)
	}

	assert.Equal(t, entryResultVersionsKept*components, cache.size())
	for component := range components {
		_, hit := cache.get(fmt.Sprintf("v4-c%d", component))
		assert.True(t, hit, "the current version is kept")
		_, hit = cache.get(fmt.Sprintf("v3-c%d", component))
		assert.True(t, hit, "the previous version is kept for an undo")
		_, hit = cache.get(fmt.Sprintf("v2-c%d", component))
		assert.False(t, hit, "older versions are evicted")
	}
}

func TestEntryResultCache_FitToProjectSumsProjectsAndNeverExceedsTheCeiling(t *testing.T) {
	t.Parallel()

	cache := newEntryResultCache(10, 0)
	cache.fitToProject("/a", 2)
	cache.fitToProject("/b", 1)
	assert.Equal(t, 6, cache.limit)

	cache.fitToProject("/b", 100)
	assert.Equal(t, 10, cache.limit)

	cache.fitToProject("/c", 0)
	assert.Equal(t, 10, cache.limit)

	cache.clear()
	assert.Equal(t, 10, cache.limit)
	assert.Empty(t, cache.projectComponents)
	assert.NotPanics(t, func() { (*entryResultCache)(nil).fitToProject("/a", 1) })
}

func TestEntryResultCache_EvictsTheLeastRecentlyUsedBeyondTheByteLimit(t *testing.T) {
	t.Parallel()

	entrySize := entryResultBytes("key-0", &entryResult{})
	cache := newEntryResultCache(10, 2*entrySize)
	cache.put("key-0", &entryResult{})
	cache.put("key-1", &entryResult{})
	_, hit := cache.get("key-0")
	require.True(t, hit)
	cache.put("key-2", &entryResult{})

	assert.Equal(t, 2, cache.size())
	assert.Equal(t, 2*entrySize, cache.totalBytes)
	assert.False(t, cache.contains("key-1"), "key-1 was least recently used")
	assert.True(t, cache.contains("key-0"))
	assert.True(t, cache.contains("key-2"))
}

func TestEntryResultCache_RefusesAnEntryLargerThanTheByteLimit(t *testing.T) {
	t.Parallel()

	small := &entryResult{}
	large := &entryResult{result: &annotator_dto.AnnotationResult{StyleBlock: strings.Repeat("a", 4096)}}
	cache := newEntryResultCache(10, entryResultBytes("key", small))
	cache.put("key", small)
	require.True(t, cache.contains("key"))

	cache.put("key", large)

	assert.False(t, cache.contains("key"), "the oversized entry replaces nothing and is not kept")
	assert.Zero(t, cache.totalBytes)
}

func TestEntryResultCache_ClearResetsTheByteCount(t *testing.T) {
	t.Parallel()

	cache := newEntryResultCache(4, 0)
	cache.put("a", &entryResult{})
	require.Positive(t, cache.totalBytes)

	cache.clear()

	assert.Zero(t, cache.totalBytes)
	assert.Equal(t, int64(DefaultEntryResultCacheBytes), cache.maxBytes)
}

func TestEntryResultBytes_CountsTheAnnotatedTemplateByNode(t *testing.T) {
	t.Parallel()

	empty := entryResultBytes("key", &entryResult{result: &annotator_dto.AnnotationResult{}})
	tree := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{
		{Children: []*ast_domain.TemplateNode{{}, {}}},
	}}
	annotated := entryResultBytes("key", &entryResult{
		result:          &annotator_dto.AnnotationResult{AnnotatedAST: tree},
		styleDigests:    map[string]string{"a.css": "1"},
		assetIdentities: map[string]string{"b.png": "2"},
		diagnostics:     []*ast_domain.Diagnostic{{}},
	})

	assert.Equal(t, empty+3*templateNodeBytes+int64(len("a.css1b.png2"))+diagnosticBytes, annotated)
	assert.Equal(t, int64(entryResultBaseBytes+len("key")), entryResultBytes("key", nil))
}

func TestWithEntryResultCacheBytes(t *testing.T) {
	t.Parallel()

	assert.Equal(t, int64(DefaultEntryResultCacheBytes), applyCoordinatorOptions().entryResultCacheBytes)
	assert.Equal(t, int64(512), applyCoordinatorOptions(WithEntryResultCacheBytes(512)).entryResultCacheBytes)
	assert.Equal(t, int64(DefaultEntryResultCacheBytes), applyCoordinatorOptions(WithEntryResultCacheBytes(0)).entryResultCacheBytes)
}
