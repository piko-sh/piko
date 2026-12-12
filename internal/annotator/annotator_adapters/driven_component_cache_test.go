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

package annotator_adapters

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
)

func TestNewComponentCache(t *testing.T) {
	t.Parallel()

	cache := NewComponentCache()
	require.NotNil(t, cache)
}

func TestOtterComponentCache_GetOrSet_CacheMissCallsLoader(t *testing.T) {
	t.Parallel()

	cache := NewComponentCache()
	expected := &annotator_dto.ParsedComponent{
		SourcePath:    "/test/component.pk",
		ComponentType: "page",
	}

	var loaderCallCount atomic.Int32
	loader := func(_ context.Context) (*annotator_dto.ParsedComponent, error) {
		loaderCallCount.Add(1)
		return expected, nil
	}

	result, err := cache.GetOrSet(t.Context(), "test-key", loader)
	require.NoError(t, err)
	assert.Equal(t, expected, result)
	assert.Equal(t, int32(1), loaderCallCount.Load())
}

func TestOtterComponentCache_GetOrSet_CacheHitSkipsLoader(t *testing.T) {
	t.Parallel()

	cache := NewComponentCache()
	expected := &annotator_dto.ParsedComponent{
		SourcePath:    "/test/component.pk",
		ComponentType: "partial",
	}

	var loaderCallCount atomic.Int32
	loader := func(_ context.Context) (*annotator_dto.ParsedComponent, error) {
		loaderCallCount.Add(1)
		return expected, nil
	}

	firstResult, err := cache.GetOrSet(t.Context(), "same-key", loader)
	require.NoError(t, err)
	assert.Equal(t, expected, firstResult)

	secondResult, err := cache.GetOrSet(t.Context(), "same-key", loader)
	require.NoError(t, err)
	assert.Equal(t, expected, secondResult)

	assert.Equal(t, int32(1), loaderCallCount.Load())
}

func TestOtterComponentCache_GetOrSet_LoaderErrorPropagates(t *testing.T) {
	t.Parallel()

	cache := NewComponentCache()
	loaderError := errors.New("failed to parse component")

	loader := func(_ context.Context) (*annotator_dto.ParsedComponent, error) {
		return nil, loaderError
	}

	result, err := cache.GetOrSet(t.Context(), "error-key", loader)
	require.Error(t, err)
	assert.Nil(t, result)
	assert.ErrorIs(t, err, loaderError)
}

func TestOtterComponentCache_GetOrSet_DifferentKeysCallLoaderSeparately(t *testing.T) {
	t.Parallel()

	cache := NewComponentCache()

	componentA := &annotator_dto.ParsedComponent{SourcePath: "/a.pk"}
	componentB := &annotator_dto.ParsedComponent{SourcePath: "/b.pk"}

	var loaderCallCount atomic.Int32

	resultA, err := cache.GetOrSet(t.Context(), "key-a", func(_ context.Context) (*annotator_dto.ParsedComponent, error) {
		loaderCallCount.Add(1)
		return componentA, nil
	})
	require.NoError(t, err)
	assert.Equal(t, componentA, resultA)

	resultB, err := cache.GetOrSet(t.Context(), "key-b", func(_ context.Context) (*annotator_dto.ParsedComponent, error) {
		loaderCallCount.Add(1)
		return componentB, nil
	})
	require.NoError(t, err)
	assert.Equal(t, componentB, resultB)

	assert.Equal(t, int32(2), loaderCallCount.Load())
}

func TestOtterComponentCache_Clear(t *testing.T) {
	t.Parallel()

	cache := NewComponentCache()
	expected := &annotator_dto.ParsedComponent{SourcePath: "/test.pk"}

	var loaderCallCount atomic.Int32
	loader := func(_ context.Context) (*annotator_dto.ParsedComponent, error) {
		loaderCallCount.Add(1)
		return expected, nil
	}

	_, err := cache.GetOrSet(t.Context(), "clear-key", loader)
	require.NoError(t, err)
	assert.Equal(t, int32(1), loaderCallCount.Load())

	cache.Clear(t.Context())

	_, err = cache.GetOrSet(t.Context(), "clear-key", loader)
	require.NoError(t, err)
	assert.Equal(t, int32(2), loaderCallCount.Load())
}

func TestOtterComponentCache_ImplementsComponentCachePort(t *testing.T) {
	t.Parallel()

	cache := NewComponentCache()
	require.NotNil(t, cache)
}

func storeComponent(t *testing.T, cache *otterComponentCache, key string, component *annotator_dto.ParsedComponent) {
	t.Helper()
	_, err := cache.GetOrSet(t.Context(), key, func(context.Context) (*annotator_dto.ParsedComponent, error) { return component, nil })
	require.NoError(t, err)
}

func TestNewComponentCache_MaximumSize(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name    string
		options []ComponentCacheOption
		want    uint64
	}{
		{name: "default", options: nil, want: defaultComponentCacheMaximumSize},
		{name: "configured", options: []ComponentCacheOption{WithComponentCacheMaximumSize(10)}, want: 10},
		{name: "non-positive keeps the default", options: []ComponentCacheOption{WithComponentCacheMaximumSize(0)}, want: defaultComponentCacheMaximumSize},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			cache, ok := NewComponentCache(testCase.options...).(*otterComponentCache)
			require.True(t, ok)
			assert.Equal(t, testCase.want, cache.cache.GetMaximum())
		})
	}
}

func TestOtterComponentCache_Sweep(t *testing.T) {
	t.Parallel()

	kept := &annotator_dto.ParsedComponent{SourcePath: "/kept.pk"}
	dropped := &annotator_dto.ParsedComponent{SourcePath: "/dropped.pk"}
	released := &annotator_dto.ParsedComponent{SourcePath: "/released.pk"}
	releasedCopy := &annotator_dto.ParsedComponent{SourcePath: "/released.pk"}
	cache, ok := NewComponentCache().(*otterComponentCache)
	require.True(t, ok)
	storeComponent(t, cache, "kept", kept)
	storeComponent(t, cache, "dropped", dropped)
	storeComponent(t, cache, "released", released)

	cache.Sweep(t.Context(), func(key string, component *annotator_dto.ParsedComponent) *annotator_dto.ParsedComponent {
		switch key {
		case "dropped":
			return nil
		case "released":
			return releasedCopy
		default:
			return component
		}
	})

	testCases := []struct {
		want    *annotator_dto.ParsedComponent
		key     string
		present bool
	}{
		{key: "kept", want: kept, present: true},
		{key: "dropped", want: nil, present: false},
		{key: "released", want: releasedCopy, present: true},
	}
	for _, testCase := range testCases {
		component, found := cache.cache.GetIfPresent(testCase.key)
		assert.Equal(t, testCase.present, found, testCase.key)
		assert.Same(t, testCase.want, component, testCase.key)
	}
}

func TestOtterComponentCache_SweepKeepsAComponentStoredConcurrently(t *testing.T) {
	t.Parallel()

	older := &annotator_dto.ParsedComponent{SourcePath: "/page.pk"}
	newer := &annotator_dto.ParsedComponent{SourcePath: "/page.pk"}
	cache, ok := NewComponentCache().(*otterComponentCache)
	require.True(t, ok)
	storeComponent(t, cache, "page", older)

	cache.Sweep(t.Context(), func(key string, component *annotator_dto.ParsedComponent) *annotator_dto.ParsedComponent {
		cache.cache.Set(key, newer)
		return &annotator_dto.ParsedComponent{SourcePath: component.SourcePath}
	})

	component, found := cache.cache.GetIfPresent("page")
	require.True(t, found)
	assert.Same(t, newer, component, "a parse stored while the sweep ran is not replaced by a copy of the older one")
}

func TestOtterComponentCache_Close(t *testing.T) {
	t.Parallel()

	cache := NewComponentCache()
	closer, ok := cache.(interface{ Close() })
	require.True(t, ok, "component cache should support Close")

	assert.NotPanics(t, closer.Close)
	assert.NotPanics(t, closer.Close, "repeated Close must be idempotent")
}
