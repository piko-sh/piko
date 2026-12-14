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

package inspector_adapters

import (
	"maps"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

func TestOpenViewTypeDataServesHandlesWithoutDecodingAgain(t *testing.T) {
	ctx := t.Context()
	t.Parallel()

	original := testTypeData()
	frame, err := EncodeTypeData(original)
	require.NoError(t, err)

	_, packages, err := openViewTypeData(frame, embeddedTypeDataLimits(), true)
	require.NoError(t, err)
	require.Len(t, packages, len(original.Packages))

	for _, encoded := range packages {
		want := original.Packages[encoded.Path()]
		require.NotNil(t, want, encoded.Path())
		assert.Equal(t, want.Name, encoded.Name())
		assert.ElementsMatch(t, slices.Collect(maps.Keys(want.FileImports)), slices.Collect(encoded.FilePaths()))
		for typeName := range want.NamedTypes {
			assert.True(t, encoded.HasNamedType(typeName), typeName)
		}
		assert.False(t, encoded.HasNamedType("NoSuchType"))

		handle, found := inspector_domain.NewEncodedPackageSet([]inspector_domain.EncodedPackage{encoded}, nil).Handle(encoded.Path())
		require.True(t, found)
		first, ok := handle.Package(ctx)
		require.True(t, ok)
		second, ok := handle.Package(ctx)
		require.True(t, ok)
		assert.Same(t, first, second)
		assert.Equal(t, want.Path, first.Path)
		assert.NotNil(t, first.FileImports)
		assert.NotNil(t, first.NamedTypes)
		assert.NotNil(t, first.Funcs)
	}
}

func TestOpenViewTypeDataRejectsCorruptFrames(t *testing.T) {
	t.Parallel()

	frame, err := EncodeTypeData(testTypeData())
	require.NoError(t, err)

	_, _, err = openViewTypeData(frame[:len(frame)/2], embeddedTypeDataLimits(), false)
	require.ErrorIs(t, err, errCorruptTypeData)
}

func TestLazyEmbeddedStdlibAnswersQueriesLikeTheEagerDecode(t *testing.T) {
	ctx := t.Context()
	t.Parallel()
	bundle := readStdlibBundle(t)
	eagerData, err := DecodeTypeData(bundle)
	require.NoError(t, err)
	lazy, err := OpenEmbeddedTypeData(bundle)
	require.NoError(t, err)
	eager := inspector_domain.NewPackageSet(eagerData)

	eagerQuerier := liteQuerier(t, eager)
	lazyQuerier := liteQuerier(t, lazy)
	for packagePath, pkg := range eagerData.Packages {
		for typeName := range pkg.NamedTypes {
			wantPath, wantFound := eagerQuerier.FindPackageDefiningType(ctx, pkg.Name, typeName)
			gotPath, gotFound := lazyQuerier.FindPackageDefiningType(ctx, pkg.Name, typeName)
			require.Equal(t, wantFound, gotFound, "%s.%s", packagePath, typeName)
			require.Equal(t, wantPath, gotPath, "%s.%s", packagePath, typeName)
			require.Equal(t, maps.Collect(eagerQuerier.PackagesDeclaringType(typeName)), maps.Collect(lazyQuerier.PackagesDeclaringType(typeName)), typeName)
		}
	}
	eagerSymbols, err := eagerQuerier.GetAllSymbols(ctx)
	require.NoError(t, err)
	lazySymbols, err := lazyQuerier.GetAllSymbols(ctx)
	require.NoError(t, err)
	assert.Equal(t, eagerSymbols, lazySymbols)
	eagerImplementations, err := eagerQuerier.GetImplementationIndex(ctx)
	require.NoError(t, err)
	lazyImplementations, err := lazyQuerier.GetImplementationIndex(ctx)
	require.NoError(t, err)
	assert.Equal(t, eagerImplementations, lazyImplementations)
	eagerHierarchy, err := eagerQuerier.GetTypeHierarchyIndex(ctx)
	require.NoError(t, err)
	lazyHierarchy, err := lazyQuerier.GetTypeHierarchyIndex(ctx)
	require.NoError(t, err)
	assert.Equal(t, eagerHierarchy, lazyHierarchy)
	lazyData, err := inspector_domain.MaterialiseTypeData(ctx, lazy)
	require.NoError(t, err)
	assert.Equal(t, eagerData, lazyData)
}

func liteQuerier(t *testing.T, stdlib inspector_domain.PackageSet) *inspector_domain.TypeQuerier {
	t.Helper()
	builder, err := inspector_domain.NewLiteBuilderFromPackages(stdlib, inspector_dto.Config{BaseDir: "/playground", ModuleName: "playground"})
	require.NoError(t, err)
	build, err := builder.Build(t.Context(), map[string][]byte{"/playground/main.go": []byte("package main\n\nfunc main() {}\n")})
	require.NoError(t, err)
	return build.Querier()
}

func TestLazyHandleMaterialisesOnceAcrossGoroutines(t *testing.T) {
	ctx := t.Context()
	t.Parallel()
	lazy, err := OpenEmbeddedTypeData(readStdlibBundle(t))
	require.NoError(t, err)

	const goroutines = 64
	for _, packagePath := range []string{"net/http", "fmt", "time"} {
		results := make([]*inspector_dto.Package, goroutines)
		var group sync.WaitGroup
		start := make(chan struct{})
		for index := range goroutines {
			group.Go(func() {
				<-start
				pkg, found := lazy.Lookup(ctx, packagePath)
				if found {
					results[index] = pkg
				}
			})
		}
		close(start)
		group.Wait()
		require.NotNil(t, results[0], packagePath)
		for _, pkg := range results {
			assert.Same(t, results[0], pkg, packagePath)
		}
	}
}

func TestOpenEmbeddedTypeDataChecksTheSchemaIdentity(t *testing.T) {
	t.Parallel()
	frame, err := EncodeTypeData(testTypeData())
	require.NoError(t, err)
	_, err = OpenEmbeddedTypeData(frame)
	require.NoError(t, err)

	foreign := slices.Clone(frame)
	header, err := wire.ParseHeader(foreign)
	require.NoError(t, err)
	header.SchemaCompatibilityID++
	require.NoError(t, wire.WriteFrameHeader(foreign, header))

	_, err = OpenEmbeddedTypeData(foreign)
	require.ErrorIs(t, err, errTypeDataSchemaMismatch)

	_, err = OpenEmbeddedTypeData(frame[:len(frame)/2])
	require.Error(t, err)
}
