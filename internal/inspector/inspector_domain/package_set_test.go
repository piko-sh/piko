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
	"iter"
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/inspector/inspector_dto"
)

type fakeEncodedPackage struct {
	materialise      func() *inspector_dto.Package
	name             string
	materialiseCalls atomic.Int64
}

func (f *fakeEncodedPackage) Path() string { return "example.com/fake" }

func (f *fakeEncodedPackage) Name() string { return f.name }

func (f *fakeEncodedPackage) FilePaths() iter.Seq[string] { return func(func(string) bool) {} }

func (f *fakeEncodedPackage) HasNamedType(typeName string) bool { return typeName == "Fake" }

func (f *fakeEncodedPackage) Materialise() *inspector_dto.Package {
	f.materialiseCalls.Add(1)
	return f.materialise()
}

func TestPackageHandleMaterialisesOnceAcrossGoroutines(t *testing.T) {
	ctx := t.Context()
	t.Parallel()
	encoded := &fakeEncodedPackage{name: "fake", materialise: func() *inspector_dto.Package {
		return &inspector_dto.Package{Path: "example.com/fake", Name: "fake"}
	}}
	handle := newEncodedPackageHandle(encoded)

	assert.Equal(t, "fake", handle.Name(), "the name is read without materialising")
	assert.True(t, handle.HasNamedType("Fake"))
	assert.False(t, handle.isMaterialised())
	assert.Zero(t, encoded.materialiseCalls.Load())

	results := make([]*inspector_dto.Package, 16)
	var wg sync.WaitGroup
	for index := range results {
		wg.Go(func() {
			pkg, ok := handle.Package(ctx)
			assert.True(t, ok)
			results[index] = pkg
		})
	}
	wg.Wait()

	assert.Equal(t, int64(1), encoded.materialiseCalls.Load())
	assert.True(t, handle.isMaterialised())
	for _, pkg := range results {
		assert.Same(t, results[0], pkg)
	}
}

func TestPackageHandlePoisonsOnPanicOrNil(t *testing.T) {
	ctx := t.Context()
	t.Parallel()
	testCases := map[string]struct {
		materialise func() *inspector_dto.Package
		wantFailure string
	}{
		"panic": {materialise: func() *inspector_dto.Package { panic("corrupt encoding") }, wantFailure: "panicked: corrupt encoding"},
		"nil":   {materialise: func() *inspector_dto.Package { return nil }, wantFailure: errPackageNotDecodable.Error()},
	}
	for name, testCase := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			encoded := &fakeEncodedPackage{name: "fake", materialise: testCase.materialise}
			handle := newEncodedPackageHandle(encoded)
			require.NoError(t, handle.failureCause())

			pkg, ok := handle.Package(ctx)
			assert.Nil(t, pkg)
			assert.False(t, ok)
			assert.True(t, handle.isPoisoned())
			failure := handle.failureCause()
			require.Error(t, failure)
			assert.ErrorContains(t, failure, testCase.wantFailure)
			assert.ErrorContains(t, failure, "example.com/fake")
			assert.NotContains(t, failure.Error(), "goroutine", "the stored failure carries no stack")
			_, ok = handle.Package(ctx)
			assert.False(t, ok)
			assert.Equal(t, int64(1), encoded.materialiseCalls.Load(), "a poisoned handle never retries")
		})
	}
}

func TestEagerPackageHandle(t *testing.T) {
	ctx := t.Context()
	t.Parallel()
	pkg := &inspector_dto.Package{Name: "fmt", NamedTypes: map[string]*inspector_dto.Type{"Stringer": {}}}
	handle := newEagerPackageHandle(pkg)

	got, ok := handle.Package(ctx)
	assert.True(t, ok)
	assert.Same(t, pkg, got)
	assert.True(t, handle.isMaterialised())
	assert.Equal(t, "fmt", handle.Name())
	assert.True(t, handle.HasNamedType("Stringer"))
	assert.False(t, handle.HasNamedType("Missing"))

	empty := newEagerPackageHandle(nil)
	_, ok = empty.Package(ctx)
	assert.False(t, ok)
	assert.Empty(t, empty.Name())
	assert.False(t, empty.HasNamedType("Stringer"))
}

func referenceMergeLayers(ctx context.Context, layers ...*TypeLayer) *inspector_dto.TypeData {
	merged := &inspector_dto.TypeData{
		Packages:      make(map[string]*inspector_dto.Package),
		FileToPackage: make(map[string]string),
	}
	for _, layer := range layers {
		if layer == nil {
			continue
		}
		for packagePath, handle := range layer.packages.Handles() {
			pkg, _ := handle.Package(ctx)
			merged.Packages[packagePath] = pkg
		}
		maps.Copy(merged.FileToPackage, layer.packages.fileMapping())
	}
	return merged
}

func referenceFindPackagePathDefiningType(packages map[string]*inspector_dto.Package, packageName, typeName string) string {
	var found string
	for packagePath, pkg := range packages {
		if pkg.Name != packageName || (found != "" && packagePath >= found) {
			continue
		}
		if _, hasType := pkg.NamedTypes[typeName]; hasType {
			found = packagePath
		}
	}
	return found
}

func differentialFixtures(t *testing.T) []layerFixture {
	t.Helper()
	complexRoot, err := filepath.Abs(filepath.Join("..", "inspector_test_bench", "testdata", "06_complex"))
	require.NoError(t, err)
	fixtures := []layerFixture{{
		overlay: readGoSources(t, complexRoot),
		config:  inspector_dto.Config{BaseDir: complexRoot, ModuleName: "testproject_complex"},
		name:    "06_complex",
	}}
	for _, fixture := range loadLayerFixtures(t) {
		if fixture.config.ModuleName != "" {
			fixtures = append(fixtures, fixture)
		}
		if len(fixtures) == 6 {
			break
		}
	}
	return fixtures
}

func TestStackedPackageSetMatchesReferenceMergeOnRealFixtures(t *testing.T) {
	ctx := t.Context()
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	for _, fixture := range differentialFixtures(t) {
		t.Run(fixture.name, func(t *testing.T) {
			whole := prepareFixture(t, NewTypeBuilder(fixture.config, WithoutTypeLayers()), fixture)
			layered := prepareFixture(t, NewTypeBuilder(fixture.config), fixture)
			require.Len(t, layered.Layers(), 2)

			reference := referenceMergeLayers(ctx, layered.Layers()...)
			stacked := layered.Packages()
			wholePackages := whole.mustTypeData(t).Packages

			require.Equal(t, len(reference.Packages), stacked.Len())
			require.ElementsMatch(t, slices.Collect(maps.Keys(reference.Packages)), slices.Collect(stacked.Paths()))
			require.Equal(t, reference.Packages, maps.Collect(stacked.All(ctx)))
			require.Equal(t, reference, mustMaterialise(t, stacked))
			require.Equal(t, wholePackages, reference.Packages, "the layered build matches the whole-closure build")

			for packagePath, referencePackage := range reference.Packages {
				got, found := stacked.Lookup(ctx, packagePath)
				require.True(t, found, packagePath)
				require.Same(t, referencePackage, got, packagePath)
				again, _ := layered.Querier().LookupPackage(ctx, packagePath)
				require.Same(t, got, again, packagePath)
				require.Equal(t, wholePackages[packagePath], got, packagePath)
			}
			for filePath, referenceOwner := range reference.FileToPackage {
				owner, found := stacked.PackageForFile(filePath)
				require.True(t, found, filePath)
				require.Equal(t, referenceOwner, owner, filePath)
			}

			pairs := map[[2]string]struct{}{}
			for _, pkg := range reference.Packages {
				pairs[[2]string{pkg.Name, "NoSuchType"}] = struct{}{}
				for typeName := range pkg.NamedTypes {
					pairs[[2]string{pkg.Name, typeName}] = struct{}{}
					pairs[[2]string{"absent", typeName}] = struct{}{}
				}
			}
			for pair := range pairs {
				want := referenceFindPackagePathDefiningType(reference.Packages, pair[0], pair[1])
				got, found := layered.Querier().FindPackageDefiningType(ctx, pair[0], pair[1])
				require.Equal(t, want, got, "%s.%s", pair[0], pair[1])
				require.Equal(t, want != "", found, "%s.%s", pair[0], pair[1])
			}
			require.NotEmpty(t, pairs)
		})
	}
}

func TestEagerLayerSetBuildsHandlesOnlyOnDemand(t *testing.T) {
	ctx := t.Context()
	t.Parallel()
	pkg := &inspector_dto.Package{Path: "fmt", Name: "fmt"}
	set := newLayerPackageSet(map[string]*inspector_dto.Package{"fmt": pkg})

	got, found := set.Lookup(ctx, "fmt")
	require.True(t, found)
	assert.Same(t, pkg, got)
	assert.Equal(t, []string{"fmt"}, slices.Collect(set.Paths()))
	assert.Nil(t, set.handles, "lookups must not create handles")

	first, found := set.Handle("fmt")
	require.True(t, found)
	second, _ := set.Handle("fmt")
	assert.Same(t, first, second)
	_, found = set.Handle("absent")
	assert.False(t, found)
}

func TestStackedSetOverLazyHandlesHonoursPresence(t *testing.T) {
	ctx := t.Context()
	t.Parallel()
	poisoned := newEncodedPackageHandle(&fakeEncodedPackage{name: "shared", materialise: func() *inspector_dto.Package { panic("corrupt") }})
	lazy := &fakeEncodedPackage{name: "lazy", materialise: func() *inspector_dto.Package {
		return &inspector_dto.Package{Path: "lazy", Name: "lazy"}
	}}
	module := newLayerPackageSetFromHandles(map[string]*PackageHandle{
		"shared": poisoned,
		"lazy":   newEncodedPackageHandle(lazy),
	}, map[string]string{"/lazy.go": "lazy"})
	view := newLayerPackageSet(map[string]*inspector_dto.Package{"shared": {Path: "shared", Name: "shared"}})

	stacked := newStackedPackageSet(view, module)

	_, found := stacked.Lookup(ctx, "shared")
	assert.False(t, found, "a poisoned module entry still shadows the view")
	got, found := stacked.Lookup(ctx, "lazy")
	require.True(t, found)
	again, _ := stacked.Lookup(ctx, "lazy")
	assert.Same(t, got, again)
	assert.Equal(t, int64(1), lazy.materialiseCalls.Load())
	assert.Equal(t, 2, stacked.Len())
	assert.ElementsMatch(t, []string{"shared", "lazy"}, slices.Collect(stacked.Paths()))
	assert.Equal(t, map[string]*inspector_dto.Package{"lazy": got}, maps.Collect(stacked.All(ctx)))
}

func TestNilPackageHandleSafety(t *testing.T) {
	ctx := t.Context()
	t.Parallel()

	var nilHandle *PackageHandle
	pkg, ok := nilHandle.Package(ctx)
	assert.Nil(t, pkg)
	assert.False(t, ok)
	assert.False(t, nilHandle.isMaterialised())
	assert.False(t, nilHandle.isPoisoned())
	assert.NoError(t, nilHandle.failureCause())
	assert.Empty(t, nilHandle.Name())
	assert.False(t, nilHandle.HasNamedType("Thing"))
	assert.Empty(t, slices.Collect(nilHandle.FilePaths()))

	validPkg := &inspector_dto.Package{
		Path:        "example.com/valid",
		Name:        "valid",
		FileImports: map[string]map[string]string{"/valid.go": {}},
		NamedTypes:  map[string]*inspector_dto.Type{"Widget": {}},
	}
	set := newLayerPackageSetFromHandleMap(map[string]*PackageHandle{
		"example.com/nil":   nil,
		"example.com/valid": newEagerPackageHandle(validPkg),
	})

	got, found := set.Lookup(ctx, "example.com/nil")
	assert.Nil(t, got)
	assert.False(t, found)

	entryPkg, present := set.entry(ctx, "example.com/nil")
	assert.Nil(t, entryPkg)
	assert.True(t, present, "a nil handle still records path presence for shadowing")

	assert.Equal(t, map[string]*inspector_dto.Package{"example.com/valid": validPkg}, maps.Collect(set.All(ctx)))

	definingPath, found := findPackageDefiningType(ctx, set, "valid", "Widget")
	assert.True(t, found)
	assert.Equal(t, "example.com/valid", definingPath)

	declaring := maps.Collect(packagesDeclaringType(set, "Widget"))
	assert.Equal(t, map[string]string{"example.com/valid": "valid"}, declaring)

	stacked := newStackedPackageSet(newLayerPackageSet(nil), set)
	converted := layerPackageSetOf(stacked)
	require.NotNil(t, converted)
	assert.Equal(t, map[string]*inspector_dto.Package{"example.com/valid": validPkg}, maps.Collect(converted.All(ctx)))
	owner, found := converted.PackageForFile("/valid.go")
	assert.True(t, found)
	assert.Equal(t, "example.com/valid", owner)
}

func TestStackedPackageSetMaterialiseTypeDataRespectsShadowing(t *testing.T) {
	t.Parallel()

	viewShared := &inspector_dto.Package{
		Path:        "example.com/shared",
		Name:        "shared",
		FileImports: map[string]map[string]string{"/view/shared_old.go": {}},
	}
	viewReplaced := &inspector_dto.Package{
		Path:        "example.com/replaced",
		Name:        "replaced",
		FileImports: map[string]map[string]string{"/view/replaced_old.go": {}},
	}
	viewOnly := &inspector_dto.Package{
		Path:        "example.com/viewonly",
		Name:        "viewonly",
		FileImports: map[string]map[string]string{"/view/only.go": {}},
	}
	moduleReplaced := &inspector_dto.Package{
		Path:        "example.com/replaced",
		Name:        "replaced",
		FileImports: map[string]map[string]string{"/module/replaced_new.go": {}},
	}

	view := newLayerPackageSet(map[string]*inspector_dto.Package{
		"example.com/shared":   viewShared,
		"example.com/replaced": viewReplaced,
		"example.com/viewonly": viewOnly,
	})
	module := newLayerPackageSetFromHandles(map[string]*PackageHandle{
		"example.com/shared":   nil,
		"example.com/replaced": newEagerPackageHandle(moduleReplaced),
	}, map[string]string{
		"/module/replaced_new.go": "example.com/replaced",
		"/module/ghost.go":        "example.com/shared",
	})

	stacked := newStackedPackageSet(view, module)
	materialised := mustMaterialise(t, stacked)

	assert.NotContains(t, materialised.Packages, "example.com/shared", "nil module entry must hide view package")
	assert.Same(t, moduleReplaced, materialised.Packages["example.com/replaced"])
	assert.Same(t, viewOnly, materialised.Packages["example.com/viewonly"])
	assert.Equal(t, map[string]string{
		"/view/only.go":           "example.com/viewonly",
		"/view/replaced_old.go":   "example.com/replaced",
		"/module/replaced_new.go": "example.com/replaced",
	}, materialised.FileToPackage, "files belonging to shadowed unusable packages must not leak")
}

type fakeEncodedPackageWithFiles struct {
	fakeEncodedPackage
	files []string
}

func (f *fakeEncodedPackageWithFiles) FilePaths() iter.Seq[string] {
	return slices.Values(f.files)
}

func TestLayerPackageSetOfDoesNotEagerlyMaterialise(t *testing.T) {
	t.Parallel()

	encoded := &fakeEncodedPackageWithFiles{
		fakeEncodedPackage: fakeEncodedPackage{
			name: "lazy",
			materialise: func() *inspector_dto.Package {
				return &inspector_dto.Package{Path: "example.com/fake", Name: "lazy"}
			},
		},
		files: []string{"/lazy/a.go", "/lazy/b.go"},
	}
	base := newLayerPackageSetFromHandles(
		map[string]*PackageHandle{"example.com/fake": newEncodedPackageHandle(encoded)},
		map[string]string{"/lazy/a.go": "example.com/fake", "/lazy/b.go": "example.com/fake"},
	)
	stacked := newStackedPackageSet(base, newLayerPackageSet(nil))

	layer := layerPackageSetOf(stacked)

	assert.Zero(t, encoded.materialiseCalls.Load(), "layerPackageSetOf must not materialise lazy handles")
	owner, found := layer.PackageForFile("/lazy/a.go")
	assert.True(t, found)
	assert.Equal(t, "example.com/fake", owner)
	owner, found = layer.PackageForFile("/lazy/b.go")
	assert.True(t, found)
	assert.Equal(t, "example.com/fake", owner)
}

func newEncodedPackageHandle(encoded EncodedPackage) *PackageHandle {
	return &PackageHandle{encoded: encoded}
}

func mustMaterialise(t testing.TB, set PackageSet) *inspector_dto.TypeData {
	t.Helper()
	typeData, err := MaterialiseTypeData(t.Context(), set)
	require.NoError(t, err)
	return typeData
}

func (p *PreparedTypes) mustTypeData(t testing.TB) *inspector_dto.TypeData {
	t.Helper()
	typeData, err := p.TypeData(t.Context())
	require.NoError(t, err)
	return typeData
}

func (b *LiteBuild) mustTypeData(t testing.TB) *inspector_dto.TypeData {
	t.Helper()
	typeData, err := b.TypeData(t.Context())
	require.NoError(t, err)
	return typeData
}

func (ti *TypeQuerier) mustImplementationIndex(t testing.TB) *ImplementationIndex {
	t.Helper()
	index, err := ti.GetImplementationIndex(t.Context())
	require.NoError(t, err)
	return index
}

func (ti *TypeQuerier) mustTypeHierarchyIndex(t testing.TB) *TypeHierarchyIndex {
	t.Helper()
	index, err := ti.GetTypeHierarchyIndex(t.Context())
	require.NoError(t, err)
	return index
}

func (ti *TypeQuerier) mustAllSymbols(t testing.TB) []inspector_dto.WorkspaceSymbol {
	t.Helper()
	symbols, err := ti.GetAllSymbols(t.Context())
	require.NoError(t, err)
	return symbols
}

func (ti *TypeQuerier) mustModuleSymbols(t testing.TB) []inspector_dto.WorkspaceSymbol {
	t.Helper()
	symbols, err := ti.GetModuleSymbols(t.Context())
	require.NoError(t, err)
	return symbols
}
