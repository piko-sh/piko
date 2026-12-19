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
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	generatedPeriwinkleSuffix = "_pwk.go"
	pwkframeImportPath        = projectModule + "/internal/pwkframe"
	newRootDefaultName        = "NewRootDefault"
)

var (
	defaultLimitsSetterPattern = regexp.MustCompile(`(?m)^func (Set[A-Za-z0-9_]+DefaultLimits)\(`)
)

func TestEveryGeneratedDefaultLimitsSetterIsWiredThroughARootDefault(t *testing.T) {
	t.Parallel()

	repositoryRoot := mustFindModuleRoot(t)
	setters := map[string]string{}
	wired := map[string]struct{}{}
	for _, relativePath := range listTrackedFiles(t, repositoryRoot, "*.go") {
		if isSchemaFixture(relativePath) {
			continue
		}
		absolutePath := filepath.Join(repositoryRoot, filepath.FromSlash(relativePath))
		if strings.HasSuffix(relativePath, generatedPeriwinkleSuffix) {
			collectDefaultLimitsSetters(t, absolutePath, relativePath, setters)
			continue
		}
		if strings.HasSuffix(relativePath, "_test.go") {
			continue
		}
		collectRootDefaultWiring(t, absolutePath, relativePath, wired)
	}

	require.NotEmpty(t, setters, "no generated Set<Root>DefaultLimits functions were found")
	for setter, location := range setters {
		_, ok := wired[setter]
		assert.True(t, ok, "%s in %s is not passed to pwkframe.NewRootDefault; register the root's limits so "+
			"an unconfigured process still enforces its preset", path.Base(setter), location)
	}
}

func collectDefaultLimitsSetters(t *testing.T, absolutePath, relativePath string, setters map[string]string) {
	t.Helper()

	content, err := os.ReadFile(absolutePath)
	require.NoError(t, err, "reading %s", relativePath)
	importPath := projectModule + "/" + path.Dir(relativePath)
	for _, match := range defaultLimitsSetterPattern.FindAllSubmatch(content, -1) {
		setters[importPath+"."+string(match[1])] = relativePath
	}
}

func collectRootDefaultWiring(t *testing.T, absolutePath, relativePath string, wired map[string]struct{}) {
	t.Helper()

	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, absolutePath, nil, parser.SkipObjectResolution)
	require.NoError(t, err, "parsing %s", relativePath)
	imports := fileImports(file)

	passed := map[*ast.SelectorExpr]struct{}{}
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 || !isPackageSelector(call.Fun, imports, pwkframeImportPath, newRootDefaultName) {
			return true
		}
		if setter, ok := call.Args[0].(*ast.SelectorExpr); ok {
			if importPath, ok := selectorImportPath(setter, imports); ok {
				wired[importPath+"."+setter.Sel.Name] = struct{}{}
				passed[setter] = struct{}{}
			}
		}
		return true
	})
	ast.Inspect(file, func(node ast.Node) bool {
		selector, ok := node.(*ast.SelectorExpr)
		if !ok || !defaultLimitsSetterPattern.MatchString("func "+selector.Sel.Name+"(") {
			return true
		}
		if _, ok := selectorImportPath(selector, imports); !ok {
			return true
		}
		_, ok = passed[selector]
		assert.True(t, ok, "%s: %s is used outside pwkframe.NewRootDefault; configure the root through its "+
			"package's ConfigureFrameLimits instead", fileSet.Position(selector.Pos()), selector.Sel.Name)
		return true
	})
}

func fileImports(file *ast.File) map[string]string {
	imports := make(map[string]string, len(file.Imports))
	for _, spec := range file.Imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		name := path.Base(importPath)
		if spec.Name != nil {
			name = spec.Name.Name
		}
		imports[name] = importPath
	}
	return imports
}

func isPackageSelector(expression ast.Expr, imports map[string]string, importPath, name string) bool {
	selector, ok := expression.(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != name {
		return false
	}
	resolved, ok := selectorImportPath(selector, imports)
	return ok && resolved == importPath
}

func selectorImportPath(selector *ast.SelectorExpr, imports map[string]string) (string, bool) {
	identifier, ok := selector.X.(*ast.Ident)
	if !ok {
		return "", false
	}
	importPath, ok := imports[identifier.Name]
	return importPath, ok
}
