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
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/tools/go/packages"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

const (
	classifyModuleName = "example.com/app"
)

func classifyPackage(path string, module *packages.Module, imports ...*packages.Package) *packages.Package {
	importMap := make(map[string]*packages.Package, len(imports))
	for _, imported := range imports {
		importMap[imported.PkgPath] = imported
	}
	return &packages.Package{PkgPath: path, Module: module, Imports: importMap}
}

func packageSet(pkgs ...*packages.Package) map[string]*packages.Package {
	set := make(map[string]*packages.Package, len(pkgs))
	for _, pkg := range pkgs {
		set[pkg.PkgPath] = pkg
	}
	return set
}

func TestClassifyLayersSplitsExternalAndModulePackages(t *testing.T) {
	t.Parallel()
	mainModule := &packages.Module{Path: classifyModuleName, Main: true}
	thirdParty := &packages.Module{Path: "github.com/google/uuid", Version: "v1.6.0"}
	localReplace := &packages.Module{Path: "example.com/lib", Version: "v0.0.0", Replace: &packages.Module{Path: "./lib"}}
	versionedReplace := &packages.Module{Path: "example.com/fork", Version: "v1.0.0", Replace: &packages.Module{Path: "example.com/fork2", Version: "v1.0.1"}}

	fmtPackage := classifyPackage("fmt", nil)
	uuid := classifyPackage("github.com/google/uuid", thirdParty, fmtPackage)
	fork := classifyPackage("example.com/fork", versionedReplace)
	lib := classifyPackage("example.com/lib", localReplace, fmtPackage)
	unmoduled := classifyPackage("gopath.example/legacy", nil)
	app := classifyPackage(classifyModuleName+"/app", mainModule, uuid, lib, fork, unmoduled)

	classification := classifyLayers(packageSet(fmtPackage, uuid, fork, lib, unmoduled, app), classifyModuleName)

	require.Empty(t, classification.disabledReason)
	assert.Equal(t, []string{"example.com/fork", "fmt", "github.com/google/uuid"}, classification.externalPaths)
	assert.Equal(t, []string{"example.com/app/app", "example.com/lib", "gopath.example/legacy"}, classification.modulePaths)
}

func TestClassifyLayersDisablesLayering(t *testing.T) {
	t.Parallel()
	mainModule := &packages.Module{Path: classifyModuleName, Main: true}
	cyclic := &packages.Module{Path: "example.com/cyclic", Version: "v1.0.0"}
	api := classifyPackage(classifyModuleName+"/api", mainModule)
	external := classifyPackage("example.com/cyclic", cyclic, api)
	app := classifyPackage(classifyModuleName, mainModule, external, api)
	fromSource := classifyPackage("example.com/cyclic", cyclic)
	fromSource.Syntax = append(fromSource.Syntax, nil)

	testCases := []struct {
		packages   map[string]*packages.Package
		name       string
		moduleName string
		reason     string
	}{
		{name: "an external package importing a module package", packages: packageSet(api, external, app), moduleName: classifyModuleName, reason: layeringDisabledExternalImportsModule},
		{name: "no module name", packages: packageSet(api, app), moduleName: "", reason: layeringDisabledNoModule},
		{name: "an external package loaded from source", packages: packageSet(fromSource, app), moduleName: classifyModuleName, reason: layeringDisabledExternalWithSyntax},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, testCase.reason, classifyLayers(testCase.packages, testCase.moduleName).disabledReason)
		})
	}
}

func TestIsStandardLibraryPath(t *testing.T) {
	t.Parallel()
	for path, expected := range map[string]bool{
		"fmt":                     true,
		"net/http":                true,
		"vendor/golang.org/x/net": true,
		"github.com/a/b":          false,
		"example.com":             false,
		"":                        false,
	} {
		assert.Equal(t, expected, isStandardLibraryPath(path), path)
	}
}

type cyclicModuleLoader struct{}

func (cyclicModuleLoader) Load(context.Context, inspector_dto.Config, map[string][]byte) ([]*packages.Package, error) {
	mainModule := &packages.Module{Path: classifyModuleName, Main: true}
	api := classifyPackage(classifyModuleName+"/api", mainModule)
	external := classifyPackage("example.com/cyclic", &packages.Module{Path: "example.com/cyclic", Version: "v1.0.0"}, api)
	return []*packages.Package{classifyPackage(classifyModuleName, mainModule, external, api)}, nil
}

func TestCyclicModuleBuildEncodesTheWholeClosure(t *testing.T) {
	t.Parallel()
	config := inspector_dto.Config{BaseDir: t.TempDir(), ModuleName: classifyModuleName}
	builder := NewTypeBuilder(config,
		WithBuilderCacheKeyGenerator(boundTestKeyGenerator{}),
		WithParser(boundTestParser{}),
		WithBuilderPackageLoader(cyclicModuleLoader{}),
	)
	prepared, err := builder.PrepareForBuild(t.Context(), &inspector_dto.TypeBuildRequest{
		Overlay:  map[string][]byte{boundTestSourceFile: []byte("cyclic")},
		Universe: inspector_dto.UniverseKey{},
		Config:   config,
	})
	require.NoError(t, err)
	assert.Nil(t, prepared.Layers())
	assert.Zero(t, builder.LayerStats().Stores)
}

func TestModuleEncodeMemoEvictsTheLeastRecentlyUsed(t *testing.T) {
	t.Parallel()
	memo := newModuleEncodeMemo(2)
	first := newEagerPackageHandle(&inspector_dto.Package{Path: "a"})
	memo.put("a", first)
	memo.put("b", nil)
	_, ok := memo.get("a")
	require.True(t, ok)
	memo.put("c", newEagerPackageHandle(&inspector_dto.Package{Path: "c"}))

	encoded, ok := memo.get("a")
	assert.True(t, ok)
	assert.Same(t, first, encoded)
	_, ok = memo.get("b")
	assert.False(t, ok)
	assert.Equal(t, 2, memo.len())
}

func TestTypeStoreKeepsTheFirstEncodingAndBoundsStores(t *testing.T) {
	ctx := t.Context()
	t.Parallel()
	store := newTypeStore(&typeLayerCounters{}, nil)
	original := &inspector_dto.Package{Path: "fmt"}
	store.add("a", "/root", map[string]*inspector_dto.Package{"fmt": original}, []string{"unsafe"})
	store.add("a", "/root", map[string]*inspector_dto.Package{"fmt": {Path: "fmt"}}, nil)

	found, missing := store.lookup("a", []string{"fmt", "unsafe", "os"})
	require.NotNil(t, found["fmt"])
	stored, ok := found["fmt"].Package(ctx)
	require.True(t, ok)
	assert.Same(t, original, stored)
	assert.Contains(t, found, "unsafe")
	assert.Nil(t, found["unsafe"])
	assert.Equal(t, []string{"os"}, missing)

	for index := range defaultMaxTypeStores {
		store.lookup(fmt.Sprint(index), nil)
	}
	assert.Len(t, store.shards, defaultMaxTypeStores)
	assert.NotContains(t, store.shards, "a")
}

func TestStackLayersSharesPackagesByPointer(t *testing.T) {
	ctx := t.Context()
	t.Parallel()
	view := newTypeLayer(layerBaseView, "view", map[string]*inspector_dto.Package{
		"fmt": {Path: "fmt", FileImports: map[string]map[string]string{"/goroot/fmt/print.go": {}}},
	}, nil)
	module := newTypeLayer(layerModule, "module", map[string]*inspector_dto.Package{
		"example.com/app": {Path: "example.com/app", FileImports: map[string]map[string]string{"/app/main.go": {"fmt": "fmt"}}},
	}, nil)

	stacked := stackLayers(view, module)

	viewFmt, found := view.Packages().Lookup(ctx, "fmt")
	require.True(t, found)
	stackedFmt, found := stacked.Lookup(ctx, "fmt")
	require.True(t, found)
	assert.Same(t, viewFmt, stackedFmt)
	again, _ := stacked.Lookup(ctx, "fmt")
	assert.Same(t, stackedFmt, again, "two lookups of one path return the same package")
	assert.Equal(t, 2, stacked.Len())
	assert.Equal(t, map[string]string{"/goroot/fmt/print.go": "fmt", "/app/main.go": "example.com/app"}, mustMaterialise(t, stacked).FileToPackage)
	owner, found := stacked.PackageForFile("/app/main.go")
	assert.True(t, found)
	assert.Equal(t, "example.com/app", owner)
}

func TestStackLayersPrefersTheModuleLayer(t *testing.T) {
	ctx := t.Context()
	t.Parallel()
	viewPackage := &inspector_dto.Package{Path: "shared", Name: "view", FileImports: map[string]map[string]string{"/shared.go": {}, "/view.go": {}}}
	modulePackage := &inspector_dto.Package{Path: "shared", Name: "module", FileImports: map[string]map[string]string{"/shared.go": {}}}
	view := newTypeLayer(layerBaseView, "view", map[string]*inspector_dto.Package{
		"shared": viewPackage,
		"fmt":    {Path: "fmt", Name: "fmt"},
	}, nil)
	module := newTypeLayer(layerModule, "module", map[string]*inspector_dto.Package{"shared": modulePackage}, nil)

	stacked := stackLayers(view, module)

	got, found := stacked.Lookup(ctx, "shared")
	require.True(t, found)
	assert.Same(t, modulePackage, got)
	assert.Equal(t, 2, stacked.Len())
	assert.ElementsMatch(t, []string{"shared", "fmt"}, slices.Collect(stacked.Paths()))
	all := maps.Collect(stacked.All(ctx))
	assert.Same(t, modulePackage, all["shared"])
	assert.Len(t, all, 2)
	materialised := mustMaterialise(t, stacked)
	assert.Same(t, modulePackage, materialised.Packages["shared"])
	assert.Len(t, materialised.FileToPackage, 2)
}

func TestStackLayersToleratesMissingLayers(t *testing.T) {
	ctx := t.Context()
	t.Parallel()
	view := newTypeLayer(layerBaseView, "view", map[string]*inspector_dto.Package{"fmt": {Path: "fmt"}}, nil)

	stacked := stackLayers(view, nil)

	assert.Equal(t, 1, stacked.Len())
	_, found := stacked.Lookup(ctx, "fmt")
	assert.True(t, found)
	assert.Zero(t, stackLayers(nil, nil).Len())
}
