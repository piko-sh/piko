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

package archtest

import (
	"errors"
	"go/build"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/mod/modfile"
	"piko.sh/piko/internal/testutil/importguard"
)

const (
	projectModule = "piko.sh/piko"
	projectPrefix = projectModule + "/"
)

type buildTarget struct {
	goos string
	tags []string
}

var (
	guardedHexagons = []string{
		"midend",
		"annotator",
		"generator",
		"render",
		"ast",
		"wasm",
	}
	allowedHexagonSuffixes = []string{
		"_dto",
		"_domain",
		"_adapters",
		"_test",
		"_test_bench",
	}
	extraHexagonDirectories = map[string][]string{
		"ast":       {"ast_schema"},
		"generator": {"generator_helpers", "generator_schema"},
		"render":    {"render_templates"},
		"wasm":      {"wasm_data"},
	}
	midendForbiddenDirectImports = []string{
		"go/ast",
		"go/parser",
		"go/token",
		"go/format",
		"os",
		"io/fs",
		"piko.sh/safedisk",
	}
	midendForbiddenTransitivePrefixes = []string{
		"piko.sh/piko/internal/esbuild",
		"piko.sh/piko/internal/annotator/annotator_domain",
		"piko.sh/piko/internal/generator",
		"piko.sh/piko/internal/render/render_domain",
		"piko.sh/piko/internal/coordinator",
		"piko.sh/piko/internal/compiler",
	}
	scanBuildTargets = []buildTarget{
		{goos: "", tags: nil},
		{goos: "", tags: []string{"safe"}},
		{goos: "", tags: []string{"integration"}},
		{goos: "js", tags: nil},
	}
)

func TestHexagonTopLevelDirectories(t *testing.T) {
	t.Parallel()

	moduleRoot := mustFindModuleRoot(t)

	for _, hexagon := range guardedHexagons {
		hexagonDirectory := filepath.Join(moduleRoot, "internal", hexagon)
		entries, err := os.ReadDir(hexagonDirectory)
		if errors.Is(err, fs.ErrNotExist) {
			assert.Empty(t, extraHexagonDirectories[hexagon],
				"non-existent hexagon %s must not keep legacy allowlist entries", hexagon)
			continue
		}
		require.NoError(t, err, "reading hexagon directory %s", hexagonDirectory)

		legacyAllowed := extraHexagonDirectories[hexagon]
		seenLegacy := make(map[string]bool, len(legacyAllowed))

		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			name := entry.Name()
			if isStandardHexagonDirectory(hexagon, name) {
				continue
			}
			if slices.Contains(legacyAllowed, name) {
				seenLegacy[name] = true
				continue
			}
			assert.Failf(t, "unexpected hexagon directory",
				"internal/%s/%s violates hexagon directory layout (expected %s_{dto,domain,adapters,test,test_bench})",
				hexagon, name, hexagon)
		}

		for _, legacy := range legacyAllowed {
			assert.True(t, seenLegacy[legacy],
				"legacy allowlist entry internal/%s/%s no longer exists; shrink extraHexagonDirectories",
				hexagon, legacy)
		}
	}
}

func TestMidendPureImports(t *testing.T) {
	t.Parallel()

	moduleRoot := mustFindModuleRoot(t)
	midendDirectory := filepath.Join(moduleRoot, "internal", "midend")
	roots := discoverNonTestPackages(t, moduleRoot, midendDirectory, []string{"midend_test", "midend_test_bench"})
	require.NotEmpty(t, roots, "expected packages under internal/midend")

	for _, forbiddenPrefix := range midendForbiddenTransitivePrefixes {
		importguard.AssertNoImport(t, roots, forbiddenPrefix)
	}

	for _, packageImport := range roots {
		packageDirectory := filepath.Join(moduleRoot, filepath.FromSlash(strings.TrimPrefix(packageImport, projectPrefix)))
		assertNoDirectForbiddenImports(t, packageImport, packageDirectory, midendForbiddenDirectImports)
	}
}

func TestGeneratorDomainDoesNotImportAnnotatorDomain(t *testing.T) {
	t.Parallel()

	moduleRoot := mustFindModuleRoot(t)
	generatorDomainDirectory := filepath.Join(moduleRoot, "internal", "generator", "generator_domain")
	roots := discoverNonTestPackages(t, moduleRoot, generatorDomainDirectory, nil)
	require.NotEmpty(t, roots, "expected at least one package under internal/generator/generator_domain")

	importguard.AssertNoImport(t, roots, "piko.sh/piko/internal/annotator/annotator_domain")
}

func TestCompilerPKCIsolatedFromMidend(t *testing.T) {
	t.Parallel()

	moduleRoot := mustFindModuleRoot(t)
	compilerDirectory := filepath.Join(moduleRoot, "internal", "compiler")
	roots := discoverNonTestPackages(t, moduleRoot, compilerDirectory, []string{"compiler_test", "compiler_test_bench"})
	require.NotEmpty(t, roots, "expected packages under internal/compiler")

	importguard.AssertNoImport(t, roots, "piko.sh/piko/internal/midend")
}

func isStandardHexagonDirectory(hexagon, name string) bool {
	for _, suffix := range allowedHexagonSuffixes {
		if name == hexagon+suffix {
			return true
		}
	}
	return false
}

func mustFindModuleRoot(t *testing.T) string {
	t.Helper()

	workingDirectory, err := os.Getwd()
	require.NoError(t, err, "finding working directory")

	directory := workingDirectory
	for {
		content, readErr := fs.ReadFile(os.DirFS(directory), "go.mod")
		if readErr == nil && modfile.ModulePath(content) == projectModule {
			return directory
		}
		parent := filepath.Dir(directory)
		require.NotEqual(t, directory, parent, "could not locate go.mod for %s above %s", projectModule, workingDirectory)
		directory = parent
	}
}

func discoverNonTestPackages(t *testing.T, moduleRoot, rootDirectory string, skipSubdirectories []string) []string {
	t.Helper()

	var packages []string
	err := filepath.WalkDir(rootDirectory, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !entry.IsDir() {
			return nil
		}
		if path != rootDirectory {
			relativeToRoot, relErr := filepath.Rel(rootDirectory, path)
			if relErr != nil {
				return relErr
			}
			firstSegment, _, _ := strings.Cut(filepath.ToSlash(relativeToRoot), "/")
			if slices.Contains(skipSubdirectories, firstSegment) || entry.Name() == "testdata" {
				return filepath.SkipDir
			}
		}

		hasGoSource, checkErr := directoryHasNonTestGoFiles(path)
		if checkErr != nil {
			return checkErr
		}
		if !hasGoSource {
			return nil
		}

		relativeToModule, relErr := filepath.Rel(moduleRoot, path)
		if relErr != nil {
			return relErr
		}
		packages = append(packages, projectPrefix+filepath.ToSlash(relativeToModule))
		return nil
	})
	require.NoError(t, err, "walking %s", rootDirectory)

	slices.Sort(packages)
	return packages
}

func directoryHasNonTestGoFiles(directory string) (bool, error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
			return true, nil
		}
	}
	return false, nil
}

func assertNoDirectForbiddenImports(t *testing.T, packageImport, packageDirectory string, forbiddenPaths []string) {
	t.Helper()

	reported := make(map[string]struct{})
	for _, target := range scanBuildTargets {
		buildContext := build.Default
		if target.goos != "" {
			buildContext.GOOS = target.goos
			buildContext.GOARCH = "wasm"
		}
		buildContext.BuildTags = slices.Clone(target.tags)

		packageInfo, err := buildContext.ImportDir(packageDirectory, 0)
		if _, noGo := errors.AsType[*build.NoGoError](err); noGo {
			continue
		}
		require.NoError(t, err, "reading direct imports of %s", packageImport)

		for _, imported := range packageInfo.Imports {
			for _, forbidden := range forbiddenPaths {
				if imported == forbidden || strings.HasPrefix(imported, forbidden+"/") {
					if _, alreadyReported := reported[imported]; alreadyReported {
						continue
					}
					reported[imported] = struct{}{}
					assert.Failf(t, "forbidden direct import", "%s directly imports forbidden package %s", packageImport, imported)
				}
			}
		}
	}
}
