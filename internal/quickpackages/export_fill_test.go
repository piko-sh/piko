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

package quickpackages

import (
	"fmt"
	"go/token"
	"go/types"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/tools/go/packages"
)

const (
	sourceLoadMode = packages.NeedName | packages.NeedFiles | packages.NeedCompiledGoFiles | packages.NeedImports |
		packages.NeedDeps | packages.NeedTypes | packages.NeedSyntax | packages.NeedTypesInfo | packages.NeedModule
)

type loadedPackage struct {
	declarations map[string]string
	errors       []string
	root         bool
	partial      bool
}

func comparisonFixtures(t *testing.T) []string {
	t.Helper()
	var fixtures []string
	for _, pattern := range []string{"../inspector/inspector_test/inspector/testdata/*/go.mod", "../inspector/inspector_test_bench/testdata/*/go.mod"} {
		matches, err := filepath.Glob(pattern)
		require.NoError(t, err)
		for _, match := range matches {
			directory, err := filepath.Abs(filepath.Dir(match))
			require.NoError(t, err)
			fixtures = append(fixtures, directory)
		}
	}
	require.NotEmpty(t, fixtures)
	return fixtures
}

func comparisonConfig(directory string) *packages.Config {
	return &packages.Config{
		Dir: directory,
		Env: append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=mod", "GOPROXY=off"),
	}
}

func describePackages(roots []*packages.Package) map[string]loadedPackage {
	qualifier := func(pkg *types.Package) string { return pkg.Path() }
	described := map[string]loadedPackage{}
	packages.Visit(roots, nil, func(pkg *packages.Package) {
		if pkg.Types == nil {
			return
		}
		loaded := loadedPackage{declarations: map[string]string{}, root: slices.Contains(roots, pkg), partial: IsPartial(pkg)}
		scope := pkg.Types.Scope()
		for _, name := range scope.Names() {
			object := scope.Lookup(name)
			position := pkg.Fset.Position(object.Pos())
			loaded.declarations[name] = fmt.Sprintf("%s @%s:%d:%d", types.ObjectString(object, qualifier), position.Filename, position.Line, position.Column)
		}
		if loaded.root {
			for _, packageError := range pkg.Errors {
				loaded.errors = append(loaded.errors, describeError(packageError))
			}
			slices.Sort(loaded.errors)
			loaded.errors = slices.Compact(loaded.errors)
		}
		described[pkg.PkgPath] = loaded
	})
	return described
}

func assertMatchesSourceLoad(t *testing.T, reference, loaded map[string]loadedPackage) {
	t.Helper()
	output, err := exec.CommandContext(t.Context(), "go", "env", "GOROOT").Output()
	require.NoError(t, err)
	goRoot := strings.TrimSpace(string(output))
	for path, pkg := range loaded {
		referencePackage, found := reference[path]
		if !assert.True(t, found, "%s is not in the source load", path) {
			continue
		}
		for name, declaration := range pkg.declarations {
			declaration = strings.Replace(declaration, "@"+goRootPlaceholder+"/", "@"+goRoot+"/", 1)
			assert.Equal(t, referencePackage.declarations[name], declaration, "%s.%s", path, name)
		}
		switch {
		case pkg.root:
			assert.ElementsMatch(t, slices.Collect(maps.Keys(referencePackage.declarations)), slices.Collect(maps.Keys(pkg.declarations)), "declarations of %s", path)
			assert.Equal(t, referencePackage.errors, pkg.errors, "errors of %s", path)
		case !pkg.partial:
			assert.ElementsMatch(t, exportedNames(referencePackage.declarations), exportedNames(pkg.declarations), "exported declarations of %s", path)
		}
	}
}

func TestLoadMatchesAFullSourceLoad(t *testing.T) {
	if testing.Short() {
		t.Skip("loads packages with the go command")
	}
	for _, directory := range comparisonFixtures(t) {
		t.Run(filepath.Base(directory), func(t *testing.T) {
			config := comparisonConfig(directory)
			sourceConfig := comparisonConfig(directory)
			sourceConfig.Mode = sourceLoadMode
			sourceRoots, err := packages.Load(sourceConfig, "./...")
			require.NoError(t, err)
			reference := describePackages(sourceRoots)

			cacheDirectory := t.TempDir()
			for _, scope := range []LoadScope{LoadScopeDirectImports, LoadScopeFullClosure} {
				options := LoadOptions{Scope: scope, ExportCacheDirectory: cacheDirectory}
				cold, coldStats, err := LoadWithStats(t.Context(), config, options, "./...")
				require.NoError(t, err)
				warm, warmStats, err := LoadWithStats(t.Context(), config, options, "./...")
				require.NoError(t, err)
				assert.Zero(t, warmStats.PackagesCached, "a second load finds every dependency cached")
				assert.LessOrEqual(t, warmStats.PackagesCached, coldStats.PackagesCached)

				described := describePackages(cold)
				assertMatchesSourceLoad(t, reference, described)
				assertSameLoad(t, described, describePackages(warm))
			}
		})
	}
}

func describeError(packageError packages.Error) string {
	if packageError.Kind == packages.TypeError {
		return fmt.Sprintf("type error %s %s", packageError.Pos, packageError.Msg)
	}
	return fmt.Sprintf("error of kind %d", packageError.Kind)
}

func exportedNames(declarations map[string]string) []string {
	var names []string
	for name := range declarations {
		if token.IsExported(name) {
			names = append(names, name)
		}
	}
	return names
}

func assertSameLoad(t *testing.T, cold, warm map[string]loadedPackage) {
	t.Helper()
	assert.Equal(t, cold, warm, "a load with a warm export cache returns what one with a cold cache did")
}
