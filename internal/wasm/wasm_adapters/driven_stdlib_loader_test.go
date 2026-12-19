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
package wasm_adapters

import (
	"maps"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/inspector/inspector_adapters"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/wasm/wasm_data"
)

func TestStdlibTypesMatchesTheEmbeddedTypeData(t *testing.T) {
	ctx := t.Context()
	t.Parallel()
	typeData, err := inspector_adapters.DecodeTypeData(wasm_data.StdlibBundle)
	require.NoError(t, err)
	require.NotEmpty(t, typeData.Packages)

	types := newStdlibTypes(inspector_domain.NewPackageSet(typeData))

	assert.ElementsMatch(t, slices.Collect(maps.Keys(typeData.Packages)), slices.Collect(types.Paths()))
	assert.Equal(t, len(typeData.Packages), types.Packages().Len())
	for packagePath, want := range typeData.Packages {
		got, found := types.Lookup(ctx, packagePath)
		require.True(t, found, packagePath)
		assert.Same(t, want, got, packagePath)
	}

	for typeName, wantPath := range smallestDeclaringPaths(typeData) {
		gotPath, namedType, found := types.FindTypeAcrossPackages(ctx, typeName)
		require.True(t, found, typeName)
		assert.Equal(t, wantPath, gotPath, typeName)
		assert.Same(t, typeData.Packages[wantPath].NamedTypes[typeName], namedType, typeName)
	}
	_, _, found := types.FindTypeAcrossPackages(ctx, "NoSuchStandardLibraryType")
	assert.False(t, found)
}

func TestLazyStdlibTypesMatchTheEagerTypeData(t *testing.T) {
	ctx := t.Context()
	t.Parallel()
	typeData, err := inspector_adapters.DecodeTypeData(wasm_data.StdlibBundle)
	require.NoError(t, err)
	packages, err := wasm_data.GetStdlibPackages()
	require.NoError(t, err)

	types := newStdlibTypes(packages)

	assert.ElementsMatch(t, slices.Collect(maps.Keys(typeData.Packages)), slices.Collect(types.Paths()))
	assert.Equal(t, len(typeData.Packages), types.Packages().Len())
	for typeName, wantPath := range smallestDeclaringPaths(typeData) {
		gotPath, namedType, found := types.FindTypeAcrossPackages(ctx, typeName)
		require.True(t, found, typeName)
		assert.Equal(t, wantPath, gotPath, typeName)
		assert.Equal(t, typeData.Packages[wantPath].NamedTypes[typeName], namedType, typeName)
	}
	for packagePath, want := range typeData.Packages {
		got, found := types.Lookup(ctx, packagePath)
		require.True(t, found, packagePath)
		assert.Equal(t, want, got, packagePath)
		again, found := types.Lookup(ctx, packagePath)
		require.True(t, found, packagePath)
		assert.Same(t, got, again, packagePath)
	}
	for filePath, want := range typeData.FileToPackage {
		got, found := packages.PackageForFile(filePath)
		require.True(t, found, filePath)
		assert.Equal(t, want, got, filePath)
	}
	materialised, err := inspector_domain.MaterialiseTypeData(ctx, packages)
	require.NoError(t, err)
	assert.Equal(t, typeData, materialised)
}

func TestStdlibTypesOnEmptyTypeData(t *testing.T) {
	ctx := t.Context()
	t.Parallel()
	types := newStdlibTypes(inspector_domain.NewPackageSet(&inspector_dto.TypeData{}))

	assert.Zero(t, types.Packages().Len())
	_, found := types.Lookup(ctx, "fmt")
	assert.False(t, found)
	_, _, found = types.FindTypeAcrossPackages(ctx, "Stringer")
	assert.False(t, found)
	assert.False(t, types.Has("fmt"))
}

func TestStdlibTypesHasDoesNotNeedADecode(t *testing.T) {
	t.Parallel()
	typeData := &inspector_dto.TypeData{Packages: map[string]*inspector_dto.Package{"fmt": {Name: "fmt"}}}
	types := newStdlibTypes(inspector_domain.NewPackageSet(typeData))

	assert.True(t, types.Has("fmt"))
	assert.False(t, types.Has("os"))
}

func TestStdlibTypesFindTypePrefersTheSmallestPath(t *testing.T) {
	ctx := t.Context()
	t.Parallel()
	typeData := &inspector_dto.TypeData{Packages: map[string]*inspector_dto.Package{
		"b/pkg": {Name: "pkg", NamedTypes: map[string]*inspector_dto.Type{"Thing": {Name: "Thing"}}},
		"a/pkg": {Name: "pkg", NamedTypes: map[string]*inspector_dto.Type{"Thing": {Name: "Thing"}}},
	}}
	types := newStdlibTypes(inspector_domain.NewPackageSet(typeData))

	packagePath, namedType, found := types.FindTypeAcrossPackages(ctx, "Thing")

	require.True(t, found)
	assert.Equal(t, "a/pkg", packagePath)
	assert.Equal(t, "Thing", namedType.Name)
}

func TestStdlibLoader_ConcurrentLoadIsRaceFree(t *testing.T) {
	t.Parallel()

	loader := NewStdlibLoader(
		WithLoadFunc(func() ([]byte, error) {
			return wasm_data.StdlibBundle, nil
		}),
		WithDecoder(inspector_adapters.OpenEmbeddedTypeData),
	)

	const workers = 16
	results := make([]any, workers)
	var wg sync.WaitGroup
	for index := range workers {
		wg.Go(func() {
			types, err := loader.Load()
			require.NoError(t, err)
			results[index] = types
			_ = loader.GetPackageList()
		})
	}
	wg.Wait()

	for index := 1; index < workers; index++ {
		assert.Same(t, results[0], results[index], "all concurrent callers must converge on the cached StdlibTypes")
	}
}

func smallestDeclaringPaths(typeData *inspector_dto.TypeData) map[string]string {
	declaring := map[string]string{}
	for packagePath, pkg := range typeData.Packages {
		for typeName := range pkg.NamedTypes {
			if current, seen := declaring[typeName]; !seen || packagePath < current {
				declaring[typeName] = packagePath
			}
		}
	}
	return declaring
}
