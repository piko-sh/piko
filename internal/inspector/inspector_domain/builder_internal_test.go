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
	"context"
	"errors"
	"fmt"
	goast "go/ast"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/tools/go/packages"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/wdk/clock"
)

const (
	boundTestSourceFile = "main.go"
)

type boundTestKeyGenerator struct{}

func (boundTestKeyGenerator) Generate(_ context.Context, request *inspector_dto.TypeBuildRequest) (string, error) {
	return string(request.Overlay[boundTestSourceFile]), nil
}

type boundTestParser struct{}

func (boundTestParser) Parse(context.Context, map[string][]byte, int) (map[string]*goast.File, error) {
	return map[string]*goast.File{}, nil
}

type boundTestLoader struct{}

func (boundTestLoader) Load(_ context.Context, _ inspector_dto.Config, overlay map[string][]byte) ([]*packages.Package, error) {
	return []*packages.Package{{ID: string(overlay[boundTestSourceFile])}}, nil
}

type boundTestEncoder struct {
	byKey  map[string]*inspector_dto.TypeData
	mu     sync.Mutex
	builds atomic.Int64
}

func (e *boundTestEncoder) Encode(_ context.Context, loadedPackages []*packages.Package, _ string) (*inspector_dto.TypeData, error) {
	e.builds.Add(1)
	typeData := &inspector_dto.TypeData{Packages: map[string]*inspector_dto.Package{}}
	e.mu.Lock()
	e.byKey[loadedPackages[0].ID] = typeData
	e.mu.Unlock()
	return typeData, nil
}

func (e *boundTestEncoder) typeDataFor(key string) *inspector_dto.TypeData {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.byKey[key]
}

type failingBoundTestLoader struct{}

func (failingBoundTestLoader) Load(context.Context, inspector_dto.Config, map[string][]byte) ([]*packages.Package, error) {
	return nil, errBoundTestLoad
}

var (
	errBoundTestLoad = errors.New("test: load failed")
)

type parsingBoundTestParser struct{}

func (parsingBoundTestParser) Parse(_ context.Context, overlay map[string][]byte, _ int) (map[string]*goast.File, error) {
	parsed := make(map[string]*goast.File, len(overlay))
	for path := range overlay {
		parsed[path] = &goast.File{Name: goast.NewIdent("p")}
	}
	return parsed, nil
}

type rejectingBoundTestParser struct{}

func (rejectingBoundTestParser) Parse(context.Context, map[string][]byte, int) (map[string]*goast.File, error) {
	return nil, errBoundTestLoad
}

func TestGoSourcesDiverged(t *testing.T) {
	t.Parallel()

	request := &inspector_dto.TypeBuildRequest{
		Overlay:        map[string][]byte{"/app/dirty.go": []byte("package app\n"), "/app/pkg/overlay_only.go": []byte("package pkg\n")},
		GoSourceHashes: map[string]uint64{"/app/main.go": 1, "/app/dirty.go": 2, "/app/unparsed.go": 3},
	}
	testCases := []struct {
		name    string
		request *inspector_dto.TypeBuildRequest
		parsed  map[string]uint64
		want    bool
	}{
		{name: "matching hashes and an overlay file of other content agree", request: request, parsed: map[string]uint64{"/app/main.go": 1, "/app/dirty.go": 99}, want: false},
		{name: "a file read from disk with other content diverges", request: request, parsed: map[string]uint64{"/app/main.go": 7}, want: true},
		{name: "a request without a digest never diverges", request: &inspector_dto.TypeBuildRequest{}, parsed: map[string]uint64{"/app/main.go": 7}, want: false},
		{name: "a file created in a digested directory after the digest diverges", request: request, parsed: map[string]uint64{"/app/main.go": 1, "/app/created.go": 5}, want: true},
		{name: "a file only the overlay carries agrees", request: request, parsed: map[string]uint64{"/app/main.go": 1, "/app/pkg/overlay_only.go": 5}, want: false},
		{name: "a file outside every digested directory agrees", request: request, parsed: map[string]uint64{"/app/main.go": 1, "/replace/lib/lib.go": 5}, want: false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.want, goSourcesDiverged(testCase.request, testCase.parsed))
		})
	}
}

func TestTypeBuilderKeepCachesNoBuildWhoseSourcesDiverged(t *testing.T) {
	t.Parallel()

	builder := NewTypeBuilder(inspector_dto.Config{})
	diverged := newPreparedTypes("diverged", NewPackageSet(&inspector_dto.TypeData{}), nil, nil, inspector_dto.BuildStats{})
	diverged.sourcesDiverged = true
	kept := newPreparedTypes("kept", NewPackageSet(&inspector_dto.TypeData{}), nil, nil, inspector_dto.BuildStats{})

	builder.keep(t.Context(), "diverged", &inspector_dto.TypeBuildRequest{}, diverged)
	builder.keep(t.Context(), "kept", &inspector_dto.TypeBuildRequest{}, kept)

	_, divergedRemembered := builder.recall("diverged")
	_, keptRemembered := builder.recall("kept")
	assert.False(t, divergedRemembered, "types read from a file saved after the digest are not served for the digest's key")
	assert.True(t, keptRemembered)
}

func TestTypeBuilderKeepHoldsNoBuildWithoutACacheKey(t *testing.T) {
	t.Parallel()

	builder := NewTypeBuilder(inspector_dto.Config{}, WithMaxCachedBuilds(1))
	kept := newPreparedTypes("kept", NewPackageSet(&inspector_dto.TypeData{}), nil, nil, inspector_dto.BuildStats{})
	unkeyed := newPreparedTypes(noCacheKey, NewPackageSet(&inspector_dto.TypeData{}), nil, nil, inspector_dto.BuildStats{})

	builder.keep(t.Context(), "kept", &inspector_dto.TypeBuildRequest{}, kept)
	builder.keep(t.Context(), noCacheKey, &inspector_dto.TypeBuildRequest{}, unkeyed)

	_, keptRemembered := builder.recall("kept")
	_, unkeyedRemembered := builder.recall(noCacheKey)
	assert.True(t, keptRemembered, "a build that can never be recalled does not evict one that can")
	assert.False(t, unkeyedRemembered)
}

func newBoundTestBuilder(extraOptions ...TypeBuilderOption) (*TypeBuilder, *boundTestEncoder) {
	encoder := &boundTestEncoder{byKey: make(map[string]*inspector_dto.TypeData)}
	options := []TypeBuilderOption{
		WithBuilderCacheKeyGenerator(boundTestKeyGenerator{}),
		WithParser(boundTestParser{}),
		WithBuilderPackageLoader(boundTestLoader{}),
		WithEncoder(encoder),
	}
	options = append(options, extraOptions...)
	return NewTypeBuilder(inspector_dto.Config{BaseDir: "/test"}, options...), encoder
}

func buildVersion(t *testing.T, builder *TypeBuilder, key string) {
	t.Helper()
	_, err := builder.PrepareForBuild(t.Context(), boundTestRequest(key))
	require.NoError(t, err)
}

func boundTestRequest(key string) *inspector_dto.TypeBuildRequest {
	return &inspector_dto.TypeBuildRequest{Config: inspector_dto.Config{BaseDir: "/test"}, Overlay: map[string][]byte{boundTestSourceFile: []byte(key)}}
}

func cachedBuildCount(t *testing.T, builder *TypeBuilder) int {
	t.Helper()
	builder.mu.RLock()
	defer builder.mu.RUnlock()
	require.Len(t, builder.cachedKeyOrder, len(builder.preparedByKey), "recency list must track exactly the cached builds")
	return len(builder.preparedByKey)
}

func TestTypeBuilder_CacheStaysBoundedAcrossDistinctBuilds(t *testing.T) {
	t.Parallel()

	builder, encoder := newBoundTestBuilder()

	const distinctBuilds = 50
	for i := range distinctBuilds {
		buildVersion(t, builder, fmt.Sprintf("version-%d", i))
		assert.LessOrEqual(t, cachedBuildCount(t, builder), defaultMaxCachedBuilds)
	}

	assert.Equal(t, defaultMaxCachedBuilds, cachedBuildCount(t, builder))
	assert.Equal(t, int64(distinctBuilds), encoder.builds.Load())

	builder.mu.RLock()
	for i := distinctBuilds - defaultMaxCachedBuilds; i < distinctBuilds; i++ {
		_, kept := builder.preparedByKey[fmt.Sprintf("version-%d", i)]
		assert.True(t, kept, "the most recent builds must be kept")
	}
	builder.mu.RUnlock()

	prepared, err := builder.PrepareForBuild(t.Context(), boundTestRequest(fmt.Sprintf("version-%d", distinctBuilds-1)))
	require.NoError(t, err)
	assert.Same(t, encoder.typeDataFor(fmt.Sprintf("version-%d", distinctBuilds-1)), prepared.mustTypeData(t))
}

func TestTypeBuilder_CacheEvictsLeastRecentlyUsed(t *testing.T) {
	t.Parallel()

	builder, encoder := newBoundTestBuilder(WithMaxCachedBuilds(2))

	buildVersion(t, builder, "a")
	buildVersion(t, builder, "b")
	buildVersion(t, builder, "a")
	require.Equal(t, int64(2), encoder.builds.Load(), "rebuilding a cached version must not encode again")

	buildVersion(t, builder, "c")
	require.Equal(t, 2, cachedBuildCount(t, builder))

	buildVersion(t, builder, "a")
	assert.Equal(t, int64(3), encoder.builds.Load(), "a was used more recently than b, so it must survive")

	buildVersion(t, builder, "b")
	assert.Equal(t, int64(4), encoder.builds.Load(), "b was the least recently used build, so it must have been evicted")
}

func TestTypeBuilder_WithMaxCachedBuilds(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		option   int
		expected int
	}{
		{name: "raises the bound", option: 16, expected: 16},
		{name: "lowers the bound", option: 1, expected: 1},
		{name: "zero keeps the default", option: 0, expected: defaultMaxCachedBuilds},
		{name: "negative keeps the default", option: -3, expected: defaultMaxCachedBuilds},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			builder, _ := newBoundTestBuilder(WithMaxCachedBuilds(tc.option))
			for i := range 30 {
				buildVersion(t, builder, fmt.Sprintf("version-%d", i))
			}
			assert.Equal(t, tc.expected, cachedBuildCount(t, builder))
		})
	}
}

func TestTypeBuilder_PrepareReturnsItsOwnBuild(t *testing.T) {
	t.Parallel()

	builder, encoder := newBoundTestBuilder()
	keys := []string{"module-a", "module-b"}

	var wg sync.WaitGroup
	for _, key := range keys {
		wg.Go(func() {
			sources := map[string][]byte{boundTestSourceFile: []byte(key)}
			for range 200 {
				prepared, err := builder.PrepareForEditor(t.Context(), &inspector_dto.TypeBuildRequest{Config: inspector_dto.Config{BaseDir: "/test"}, Overlay: sources})
				if !assert.NoError(t, err) {
					return
				}
				if !assert.Same(t, encoder.typeDataFor(key), mustMaterialise(t, prepared.Querier().packages), "querier must belong to the build just requested") {
					return
				}
			}
		})
	}
	wg.Wait()

	assert.Equal(t, int64(len(keys)), encoder.builds.Load())
}

func TestTypeBuilder_FailedPrepareChangesNoVisibleState(t *testing.T) {
	t.Parallel()

	builder, _ := newBoundTestBuilder()
	first, err := builder.PrepareForBuild(t.Context(), boundTestRequest("good"))
	require.NoError(t, err)

	WithBuilderPackageLoader(failingBoundTestLoader{})(builder)
	_, err = builder.PrepareForBuild(t.Context(), boundTestRequest("bad"))
	require.ErrorIs(t, err, errBoundTestLoad)

	again, err := builder.PrepareForBuild(t.Context(), boundTestRequest("good"))
	require.NoError(t, err)
	assert.Same(t, first, again, "a failed prepare leaves earlier builds in the LRU untouched")
	assert.Equal(t, 1, cachedBuildCount(t, builder))
}

func TestTypeBuilder_LiteKeysDifferPerOverlay(t *testing.T) {
	t.Parallel()

	assert.NotEqual(t, liteCacheKey(map[string][]byte{"a.go": []byte("package a")}), liteCacheKey(map[string][]byte{"a.go": []byte("package b")}))
	assert.Equal(t, liteCacheKey(map[string][]byte{"a.go": []byte("x"), "b.go": []byte("y")}), liteCacheKey(map[string][]byte{"b.go": []byte("y"), "a.go": []byte("x")}))
}

func TestTypeBuilder_PrepareRejectsARequestWithoutConfiguration(t *testing.T) {
	t.Parallel()

	builder, _ := newBoundTestBuilder()
	_, err := builder.PrepareForBuild(t.Context(), &inspector_dto.TypeBuildRequest{Overlay: map[string][]byte{boundTestSourceFile: []byte("x")}})

	require.ErrorIs(t, err, errMissingLoaderConfig)
}

func TestLazyTypeQuerierParsesOnlyTheFilesItReads(t *testing.T) {
	t.Parallel()

	overlay := map[string][]byte{
		"/p/a.go":   []byte("package p\n\ntype Props struct{ Name string }\n"),
		"/p/b.go":   []byte("package p\n\nvar B = 1\n"),
		"/p/bad.go": []byte("package p\n\nfunc {"),
	}
	querier := newLazyTypeQuerier(overlay, NewPackageSet(&inspector_dto.TypeData{Packages: map[string]*inspector_dto.Package{}}), inspector_dto.Config{BaseDir: "/p"})

	assert.Equal(t, int64(0), querier.localFiles.parsed.Load(), "a cache hit parses nothing up front")
	assert.NotNil(t, querier.FindPropsType("/p/a.go"))
	assert.NotNil(t, querier.FindPropsType("/p/a.go"))
	assert.Equal(t, int64(1), querier.localFiles.parsed.Load(), "each file is parsed once, on first use")
	assert.Nil(t, querier.FindPropsType("/p/bad.go"), "a file that does not parse is treated as absent")
	assert.Nil(t, querier.FindPropsType("/p/missing.go"))
}

func TestTypeBuilder_BuildStatsCountColdBuildWork(t *testing.T) {
	t.Parallel()

	builder, _ := newBoundTestBuilder()
	cold, err := builder.PrepareForBuild(t.Context(), boundTestRequest("v1"))
	require.NoError(t, err)
	warm, err := builder.PrepareForBuild(t.Context(), boundTestRequest("v1"))
	require.NoError(t, err)

	assert.Equal(t, 1, cold.Stats().GoListInvocations)
	assert.False(t, cold.Stats().FromDiskCache)
	assert.Same(t, cold, warm, "a warm identical request is served from memory without new work")
}

func TestTypeBuilder_ColdBuildKeepsNoParsedOverlay(t *testing.T) {
	t.Parallel()

	builder, _ := newBoundTestBuilder(WithParser(parsingBoundTestParser{}))
	request := boundTestRequest("v1")
	prepared, err := builder.PrepareForBuild(t.Context(), request)
	require.NoError(t, err)

	localFiles := prepared.Querier().localFiles
	localFiles.mu.Lock()
	defer localFiles.mu.Unlock()
	assert.Empty(t, localFiles.files, "a finished build keeps no parsed overlay files")
	assert.Equal(t, request.Overlay, localFiles.overlay, "the querier parses the overlay on first use")
	assert.Equal(t, 1, prepared.Stats().OverlayFilesParsed, "the overlay is still parsed up front to validate it")
}

func TestTypeBuilder_ColdBuildFailsOnAnOverlayThatDoesNotParse(t *testing.T) {
	t.Parallel()

	builder, _ := newBoundTestBuilder(WithParser(rejectingBoundTestParser{}))
	_, err := builder.PrepareForBuild(t.Context(), boundTestRequest("v1"))

	require.ErrorIs(t, err, errBoundTestLoad)
}

type clockAdvancingEncoder struct {
	clock *clock.MockClock
	step  time.Duration
}

func (e *clockAdvancingEncoder) Encode(_ context.Context, _ []*packages.Package, _ string) (*inspector_dto.TypeData, error) {
	e.clock.Advance(e.step)
	return &inspector_dto.TypeData{Packages: map[string]*inspector_dto.Package{}, FileToPackage: map[string]string{}}, nil
}

func TestEncodeAndValidateTimesEncodingWithTheBuilderClock(t *testing.T) {
	t.Parallel()
	mockClock := clock.NewMockClock(time.Unix(1_000_000, 0))
	encoder := &clockAdvancingEncoder{clock: mockClock, step: 3 * time.Second}
	builder := NewTypeBuilder(inspector_dto.Config{}, withBuilderClock(mockClock), WithEncoder(encoder))

	typeData, encodeDuration, validateDuration, err := builder.encodeAndValidate(t.Context(), nil, "example.com/app")

	require.NoError(t, err)
	require.NotNil(t, typeData)
	assert.Equal(t, 3*time.Second, encodeDuration)
	assert.Zero(t, validateDuration)
}

func TestNewTypeBuilderDefaultsToTheRealClock(t *testing.T) {
	t.Parallel()
	builder := NewTypeBuilder(inspector_dto.Config{})

	assert.NotNil(t, builder.clock)
}
