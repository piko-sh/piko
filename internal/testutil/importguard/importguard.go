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

package importguard

import (
	"errors"
	"fmt"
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
)

const (
	// projectPrefix identifies imports within the Piko project.
	projectPrefix = "piko.sh/piko/"

	// projectModule is the module path of piko itself.
	projectModule = "piko.sh/piko"
)

var (
	// tagSets lists the build configurations a package's imports are read under, so an
	// import behind a build tag or a GOOS is still seen.
	tagSets = []buildConfiguration{
		{goos: "", tags: nil},
		{goos: "", tags: []string{"safe"}},
		{goos: "", tags: []string{"integration"}},
		{goos: "js", tags: nil},
	}

	// errNoProjectModule reports a search that found no go.mod for piko.
	errNoProjectModule = errors.New("no go.mod for module piko.sh/piko above the directory")
)

// buildConfiguration is one GOOS and tag set imports are read under.
type buildConfiguration struct {
	// goos selects the target operating system, defaulting to the host when empty.
	goos string

	// tags are the build tags set.
	tags []string
}

// violation is one forbidden import and the chain that reaches it.
type violation struct {
	// imported is the forbidden import path.
	imported string

	// chain lists the packages from a root to the importer, root first.
	chain []string
}

// AssertNoImport fails the test when a root or its Piko dependencies import a forbidden
// path prefix.
//
// The failure reports the import chain. The check excludes test files and considers each
// configured build target.
//
// Takes t (*testing.T) which receives the failure.
// Takes roots ([]string) which are the import paths to start from.
// Takes forbidden (string) which is the forbidden import path prefix.
func AssertNoImport(t *testing.T, roots []string, forbidden string) {
	t.Helper()
	workingDirectory, err := os.Getwd()
	require.NoError(t, err, "finding the working directory")
	moduleRoot, err := findModuleRoot(workingDirectory)
	require.NoError(t, err)
	violations, err := findForbiddenImports(moduleRoot, roots, forbidden)
	require.NoError(t, err)
	for _, found := range violations {
		assert.Failf(t, "forbidden import", "%s is imported; chain: %s -> %s",
			found.imported, strings.Join(found.chain, " -> "), found.imported)
	}
}

// findForbiddenImports walks the roots' piko imports under every build configuration.
//
// Takes moduleRoot (string) which is the directory of piko's go.mod.
// Takes roots ([]string) which are the import paths to start from.
// Takes forbidden (string) which is the forbidden import path prefix.
//
// Returns []violation which lists each forbidden import once, with its chain.
// Returns error when a package's imports cannot be read.
func findForbiddenImports(moduleRoot string, roots []string, forbidden string) ([]violation, error) {
	var violations []violation
	reported := make(map[string]struct{})
	for _, configuration := range tagSets {
		found, err := walkImports(moduleRoot, roots, forbidden, configuration)
		if err != nil {
			return nil, err
		}
		for _, each := range found {
			key := strings.Join(each.chain, " ") + " " + each.imported
			if _, seen := reported[key]; seen {
				continue
			}
			reported[key] = struct{}{}
			violations = append(violations, each)
		}
	}
	return violations, nil
}

// walkImports walks the roots' piko imports breadth first under one configuration.
//
// Takes moduleRoot (string) which is the directory of piko's go.mod.
// Takes roots ([]string) which are the import paths to start from.
// Takes forbidden (string) which is the forbidden import path prefix.
// Takes configuration (buildConfiguration) which sets GOOS and tags.
//
// Returns []violation which lists the forbidden imports found.
// Returns error when a package's imports cannot be read.
func walkImports(moduleRoot string, roots []string, forbidden string, configuration buildConfiguration) ([]violation, error) {
	buildContext := build.Default
	if configuration.goos != "" {
		buildContext.GOOS = configuration.goos
		buildContext.GOARCH = "wasm"
	}
	buildContext.BuildTags = slices.Clone(configuration.tags)

	parents := make(map[string]string, len(roots))
	queue := slices.Clone(roots)
	for _, root := range roots {
		parents[root] = ""
	}
	var violations []violation
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		directory := filepath.Join(moduleRoot, filepath.FromSlash(strings.TrimPrefix(current, projectPrefix)))
		imports, err := packageImports(buildContext, directory)
		if err != nil {
			return nil, fmt.Errorf("reading imports of %s: %w", current, err)
		}
		for _, imported := range imports {
			if strings.HasPrefix(imported, forbidden) {
				violations = append(violations, violation{imported: imported, chain: importChain(parents, current)})
				continue
			}
			if _, seen := parents[imported]; seen || !strings.HasPrefix(imported, projectPrefix) {
				continue
			}
			parents[imported] = current
			queue = append(queue, imported)
		}
	}
	return violations, nil
}

// importChain returns the import path from a root to packagePath.
//
// Takes parents (map[string]string) which maps each package to the one that imported it.
// Takes packagePath (string) which is the last package in the chain.
//
// Returns []string which is the chain, root first.
func importChain(parents map[string]string, packagePath string) []string {
	links := []string{packagePath}
	for parent := parents[packagePath]; parent != ""; parent = parents[parent] {
		links = append(links, parent)
	}
	slices.Reverse(links)
	return links
}

// findModuleRoot returns the directory of piko's go.mod, searching upwards from start.
//
// Takes start (string) which is the directory to search from.
//
// Returns string which is the module root.
// Returns error when no go.mod above start declares piko.sh/piko.
func findModuleRoot(start string) (string, error) {
	directory := start
	for {
		content, err := fs.ReadFile(os.DirFS(directory), "go.mod")
		if err == nil && modfile.ModulePath(content) == projectModule {
			return directory, nil
		}
		parent := filepath.Dir(directory)
		if parent == directory {
			return "", fmt.Errorf("%w: %s", errNoProjectModule, start)
		}
		directory = parent
	}
}

// packageImports reads a package directory's non-test imports under a build context.
//
// Takes buildContext (build.Context) which sets GOOS and tags.
// Takes directory (string) which is the package directory.
//
// Returns []string which lists the imports, or is nil when no Go files match the build
// context.
// Returns error when the package directory cannot be read.
func packageImports(buildContext build.Context, directory string) ([]string, error) {
	packageInfo, err := buildContext.ImportDir(directory, 0)
	if _, noGoFiles := errors.AsType[*build.NoGoError](err); noGoFiles {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return packageInfo.Imports, nil
}
