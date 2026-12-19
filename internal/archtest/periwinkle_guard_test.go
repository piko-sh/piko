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
	"bufio"
	"bytes"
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
	periwinkleSchemaListScript     = "hack/lib/periwinkle_schemas.sh"
	periwinkleSchemaListStart      = "readonly PIKO_PERIWINKLE_SCHEMAS=("
	periwinkleSchemaListEnd        = ")"
	periwinkleSchemaFieldSeparator = "|"
	generatedJSONInspectSuffix     = "_json_pwk.go"
	inspectCommandDirectory        = "cmd/piko/internal/cli/"
	goToolName                     = "go"
	sharedSchemaDirectory          = "internal/pwkschema/_shared"
)

var (
	schemaFixtureRoots   = map[string]struct{}{"docs": {}, "examples": {}, "plugins": {}, "tests": {}}
	execCommandFunctions = map[string]struct{}{"Command": {}, "CommandContext": {}}
	sharedSchemaEmitLine = regexp.MustCompile(`(?m)^\s*emit\s*\{`)
)

func TestEveryPeriwinkleSchemaIsListed(t *testing.T) {
	t.Parallel()

	repositoryRoot := mustFindModuleRoot(t)
	listed := readListedPeriwinkleSchemas(t, repositoryRoot)
	require.NotEmpty(t, listed, "%s lists no schemas", periwinkleSchemaListScript)

	for schema := range listed {
		_, err := os.Stat(filepath.Join(repositoryRoot, filepath.FromSlash(schema)))
		assert.NoError(t, err, "%s lists %s, which does not exist", periwinkleSchemaListScript, schema)
	}
	for _, relativePath := range listTrackedFiles(t, repositoryRoot, "*.pwk") {
		if isSchemaFixture(relativePath) || path.Dir(relativePath) == sharedSchemaDirectory {
			continue
		}
		_, fileListed := listed[relativePath]
		_, lineageListed := listed[path.Dir(relativePath)]
		assert.True(t, fileListed || lineageListed,
			"%s is not listed in PIKO_PERIWINKLE_SCHEMAS in %s; add it so it is generated and checked",
			relativePath, periwinkleSchemaListScript)
	}
}

func TestSharedSchemasDeclareNoEmitBlock(t *testing.T) {
	t.Parallel()

	repositoryRoot := mustFindModuleRoot(t)
	shared := listTrackedFiles(t, repositoryRoot, sharedSchemaDirectory+"/*.pwk")
	require.NotEmpty(t, shared, "no shared schema files found under %s", sharedSchemaDirectory)
	for _, relativePath := range shared {
		content, err := os.ReadFile(filepath.Join(repositoryRoot, filepath.FromSlash(relativePath)))
		require.NoError(t, err, "reading %s", relativePath)
		assert.False(t, sharedSchemaEmitLine.Match(content),
			"%s declares an emit block; imported schemas must not, because the importing schema decides what code it produces",
			relativePath)
	}
}

func TestNoGeneratedJSONInspectRemains(t *testing.T) {
	t.Parallel()

	repositoryRoot := mustFindModuleRoot(t)
	for _, relativePath := range listTrackedFiles(t, repositoryRoot, "*"+generatedJSONInspectSuffix) {
		assert.Failf(t, "generated JSON inspection found",
			"%s holds generated JSON inspection; regenerate without it and use periwinkle.InspectJSON", relativePath)
	}
}

func TestInspectDoesNotRunTheGoToolchain(t *testing.T) {
	t.Parallel()

	repositoryRoot := mustFindModuleRoot(t)
	files := listTrackedFiles(t, repositoryRoot, inspectCommandDirectory+"*inspect*.go")
	require.NotEmpty(t, files, "no inspect command files found under %s", inspectCommandDirectory)

	fileSet := token.NewFileSet()
	for _, relativePath := range files {
		if strings.HasSuffix(relativePath, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(fileSet, filepath.Join(repositoryRoot, filepath.FromSlash(relativePath)), nil, parser.SkipObjectResolution)
		require.NoError(t, err, "parsing %s", relativePath)
		ast.Inspect(parsed, func(node ast.Node) bool {
			call, isCall := node.(*ast.CallExpr)
			if isCall && runsGoTool(call) {
				assert.Failf(t, "inspect runs the Go toolchain",
					"%s runs %q at %s; inspect frames in process with periwinkle.InspectJSON",
					relativePath, goToolName, fileSet.Position(call.Pos()))
			}
			return true
		})
	}
}

func readListedPeriwinkleSchemas(t *testing.T, repositoryRoot string) map[string]struct{} {
	t.Helper()

	content, err := os.ReadFile(filepath.Join(repositoryRoot, periwinkleSchemaListScript))
	require.NoError(t, err, "reading %s", periwinkleSchemaListScript)

	listed := make(map[string]struct{})
	inList := false
	scanner := bufio.NewScanner(bytes.NewReader(content))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		switch {
		case line == periwinkleSchemaListStart:
			inList = true
		case inList && line == periwinkleSchemaListEnd:
			return listed
		case inList && line != "" && !strings.HasPrefix(line, "#"):
			entry, err := strconv.Unquote(line)
			require.NoError(t, err, "%s has an unquoted schema entry: %s", periwinkleSchemaListScript, line)
			schema, _, _ := strings.Cut(entry, periwinkleSchemaFieldSeparator)
			listed[schema] = struct{}{}
		}
	}
	require.NoError(t, scanner.Err(), "reading %s", periwinkleSchemaListScript)
	require.Failf(t, "schema list not found", "%s has no closed %s array", periwinkleSchemaListScript, periwinkleSchemaListStart)
	return nil
}

func isSchemaFixture(relativePath string) bool {
	segments := strings.Split(relativePath, "/")
	if _, fixtureRoot := schemaFixtureRoots[segments[0]]; fixtureRoot {
		return true
	}
	for _, segment := range segments {
		if segment == "testdata" || strings.HasPrefix(segment, ".") {
			return true
		}
	}
	return false
}

func runsGoTool(call *ast.CallExpr) bool {
	selector, isSelector := call.Fun.(*ast.SelectorExpr)
	if !isSelector {
		return false
	}
	packageName, isIdent := selector.X.(*ast.Ident)
	if !isIdent || packageName.Name != "exec" {
		return false
	}
	if _, starts := execCommandFunctions[selector.Sel.Name]; !starts {
		return false
	}
	for _, argument := range call.Args {
		literal, isLiteral := argument.(*ast.BasicLit)
		if !isLiteral || literal.Kind != token.STRING {
			continue
		}
		if value, err := strconv.Unquote(literal.Value); err == nil && value == goToolName {
			return true
		}
	}
	return false
}
