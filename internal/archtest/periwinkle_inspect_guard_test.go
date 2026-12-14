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
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	pikoModulePath         = "piko.sh/piko"
	goEmbedDirective       = "//go:embed "
	lineageRevisionPattern = "/*.pwk"
)

var (
	inspectPendingSchemas = map[string]string{}
)

type embeddedSchemaSource struct {
	importPath string
	function   string
}

func TestEveryPeriwinkleSchemaIsInspectable(t *testing.T) {
	t.Parallel()

	repositoryRoot := mustFindModuleRoot(t)
	listed := readListedPeriwinkleSchemas(t, repositoryRoot)
	require.NotEmpty(t, listed, "%s lists no schemas", periwinkleSchemaListScript)
	referenced := readInspectReferences(t, repositoryRoot)

	for schema := range listed {
		source, found := findEmbeddedSchemaSource(t, repositoryRoot, schema)
		if !assert.True(t, found,
			"%s has no exported function in %s that returns its //go:embed text; add a source.go like registry_schema",
			schema, path.Dir(schema)) {
			continue
		}
		_, registered := referenced[source]
		if reason, pending := inspectPendingSchemas[schema]; pending {
			assert.False(t, registered, "%s is now registered with piko inspect; remove it from inspectPendingSchemas", schema)
			t.Logf("%s is not registered with piko inspect yet: %s", schema, reason)
			continue
		}
		assert.True(t, registered, "%s embeds its source in %s.%s, but %s does not register it with piko inspect",
			schema, source.importPath, source.function, inspectCommandDirectory)
	}
}

func findEmbeddedSchemaSource(t *testing.T, repositoryRoot, schema string) (embeddedSchemaSource, bool) {
	t.Helper()

	directory := path.Dir(schema)
	pattern := path.Base(schema)
	if !strings.HasSuffix(schema, ".pwk") {
		pattern += lineageRevisionPattern
	}
	fileSet := token.NewFileSet()
	files := parsePackageSources(t, fileSet, filepath.Join(repositoryRoot, filepath.FromSlash(directory)))
	embedded := embeddedVariables(files, pattern)
	if len(embedded) == 0 {
		return embeddedSchemaSource{}, false
	}
	for _, file := range files {
		for _, declaration := range file.Decls {
			function, isFunction := declaration.(*ast.FuncDecl)
			if !isFunction || function.Recv != nil || !function.Name.IsExported() || function.Body == nil {
				continue
			}
			if referencesAny(function.Body, embedded) {
				return embeddedSchemaSource{importPath: pikoModulePath + "/" + directory, function: function.Name.Name}, true
			}
		}
	}
	return embeddedSchemaSource{}, false
}

func parsePackageSources(t *testing.T, fileSet *token.FileSet, directory string) []*ast.File {
	t.Helper()

	entries, err := os.ReadDir(directory)
	require.NoError(t, err, "reading %s", directory)
	files := make([]*ast.File, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(fileSet, filepath.Join(directory, name), nil, parser.ParseComments|parser.SkipObjectResolution)
		require.NoError(t, err, "parsing %s", name)
		files = append(files, parsed)
	}
	return files
}

func embeddedVariables(files []*ast.File, pattern string) map[string]struct{} {
	names := make(map[string]struct{})
	for _, file := range files {
		for _, declaration := range file.Decls {
			general, isGeneral := declaration.(*ast.GenDecl)
			if !isGeneral || general.Tok != token.VAR {
				continue
			}
			for _, specification := range general.Specs {
				value, isValue := specification.(*ast.ValueSpec)
				if !isValue || !embedsPattern(value.Doc, pattern) {
					continue
				}
				for _, name := range value.Names {
					names[name.Name] = struct{}{}
				}
			}
		}
	}
	return names
}

func embedsPattern(comments *ast.CommentGroup, pattern string) bool {
	if comments == nil {
		return false
	}
	for _, comment := range comments.List {
		patterns, isEmbed := strings.CutPrefix(comment.Text, goEmbedDirective)
		if isEmbed && containsField(patterns, pattern) {
			return true
		}
	}
	return false
}

func containsField(list, value string) bool {
	for field := range strings.FieldsSeq(list) {
		if field == value {
			return true
		}
	}
	return false
}

func referencesAny(node ast.Node, names map[string]struct{}) bool {
	found := false
	ast.Inspect(node, func(child ast.Node) bool {
		if identifier, isIdentifier := child.(*ast.Ident); isIdentifier {
			if _, match := names[identifier.Name]; match {
				found = true
			}
		}
		return !found
	})
	return found
}

func readInspectReferences(t *testing.T, repositoryRoot string) map[embeddedSchemaSource]struct{} {
	t.Helper()

	files := listTrackedFiles(t, repositoryRoot, inspectCommandDirectory+"*inspect*.go")
	require.NotEmpty(t, files, "no inspect command files found under %s", inspectCommandDirectory)

	referenced := make(map[embeddedSchemaSource]struct{})
	fileSet := token.NewFileSet()
	for _, relativePath := range files {
		if strings.HasSuffix(relativePath, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(fileSet, filepath.Join(repositoryRoot, filepath.FromSlash(relativePath)), nil, parser.SkipObjectResolution)
		require.NoError(t, err, "parsing %s", relativePath)
		imports := importsByName(parsed)
		ast.Inspect(parsed, func(node ast.Node) bool {
			selector, isSelector := node.(*ast.SelectorExpr)
			if !isSelector {
				return true
			}
			if packageName, isIdentifier := selector.X.(*ast.Ident); isIdentifier {
				if importPath, imported := imports[packageName.Name]; imported {
					referenced[embeddedSchemaSource{importPath: importPath, function: selector.Sel.Name}] = struct{}{}
				}
			}
			return true
		})
	}
	return referenced
}

func importsByName(file *ast.File) map[string]string {
	imports := make(map[string]string, len(file.Imports))
	for _, specification := range file.Imports {
		importPath, err := strconv.Unquote(specification.Path.Value)
		if err != nil {
			continue
		}
		name := path.Base(importPath)
		if specification.Name != nil {
			name = specification.Name.Name
		}
		imports[name] = importPath
	}
	return imports
}
