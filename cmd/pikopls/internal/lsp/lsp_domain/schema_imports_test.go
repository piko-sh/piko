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

package lsp_domain

import (
	"path/filepath"
	"testing"

	protocol "github.com/politepixels/golang-language-server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.lsp.dev/uri"
)

func TestParseSchemaImports(t *testing.T) {
	t.Parallel()
	content := []byte("package p\n" +
		"schema s\n" +
		"import \"_shared/a.pwk\"\n" +
		"\timport   money  \"_shared/money.pwk\"\n" +
		"import \"unclosed\n" +
		"import\n" +
		"importer \"x.pwk\"\n" +
		"type T record {}\n" +
		"import last \"z.pwk\"")

	imports := parseSchemaImports(content)

	require.Len(t, imports, 3)
	assert.Equal(t, "_shared/a.pwk", imports[0].path)
	assert.Empty(t, imports[0].alias)
	assert.Equal(t, "\"_shared/a.pwk\"", string(content[imports[0].pathStart:imports[0].pathEnd]))
	assert.Equal(t, "money", imports[1].alias)
	assert.Equal(t, "_shared/money.pwk", imports[1].path)
	assert.Equal(t, "import", string(content[imports[1].start:imports[1].start+6]))
	assert.Equal(t, "last", imports[2].alias)
	assert.Empty(t, parseSchemaImports(nil))
}

func TestSchemaImportGraph_FindsDirectAndTransitiveImports(t *testing.T) {
	t.Parallel()
	content := []byte("import a \"_shared/a.pwk\"\nimport \"_shared/./b.pwk\"\n")
	graph := newSchemaImportGraph(content, map[string][]byte{
		"_shared/a.pwk": []byte("import \"_shared/c.pwk\"\n"),
		"_shared/c.pwk": []byte("import \"_shared/d.pwk\"\nimport \"_shared/a.pwk\"\n"),
		"_shared/b.pwk": nil,
	})

	direct := graph.declarationFor("_shared/b.pwk")
	require.NotNil(t, direct)
	assert.Equal(t, "_shared/./b.pwk", direct.path)

	transitive := graph.declarationFor("_shared/d.pwk")
	require.NotNil(t, transitive)
	assert.Equal(t, "a", transitive.alias)

	assert.Nil(t, graph.declarationFor("_shared/unknown.pwk"))
	assert.Contains(t, graph.reach, "_shared/a.pwk", "reached files are cached per import")
}

func TestSchemaImportPath(t *testing.T) {
	t.Parallel()
	root := filepath.Join(string(filepath.Separator), "project", "schemas")

	importPath, inside := schemaImportPath(root, filepath.Join(root, "_shared", "a.pwk"))
	assert.True(t, inside)
	assert.Equal(t, "_shared/a.pwk", importPath)

	for _, file := range []string{root, filepath.Dir(root), filepath.Join(string(filepath.Separator), "elsewhere", "a.pwk"), ""} {
		_, inside = schemaImportPath(root, file)
		assert.False(t, inside, file)
	}
	_, inside = schemaImportPath("", filepath.Join(root, "a.pwk"))
	assert.False(t, inside)
}

func TestSchemaImportContext_ServesOpenBuffersAndRecordsImports(t *testing.T) {
	t.Parallel()
	root := filepath.Join(string(filepath.Separator), "project", "schemas")
	documents := newSchemaDocuments(SchemaDocumentLimits{})
	sharedURI := uri.File(filepath.Join(root, "_shared", "a.pwk"))
	_, _, err := documents.update(schemaUpdate{uri: sharedURI, content: []byte("unsaved"), version: 1})
	require.NoError(t, err)
	imports := &schemaImportContext{documents: documents, schemasRoot: root}

	content, found := imports.overlay("_shared/a.pwk")
	assert.True(t, found)
	assert.Equal(t, "unsaved", string(content))
	_, found = imports.overlay("_shared/closed.pwk")
	assert.False(t, found)

	imports.record([]string{"_shared/a.pwk", "_shared/b.pwk"})
	assert.Equal(t, map[string]struct{}{
		filepath.Join(root, "_shared", "a.pwk"): {},
		filepath.Join(root, "_shared", "b.pwk"): {},
	}, imports.importedPaths())
	assert.Nil(t, imports.schemaLoader())
	assert.Equal(t, root, imports.diagnosticSources().schemasRoot)
	imports.close(t.Context())
}

func TestSchemaImportContext_NilIsSafe(t *testing.T) {
	t.Parallel()
	var imports *schemaImportContext

	_, found := imports.overlay("a.pwk")
	assert.False(t, found)
	imports.record([]string{"a.pwk"})
	assert.Nil(t, imports.importedPaths())
	assert.Nil(t, imports.schemaLoader())
	assert.Nil(t, imports.files())
	assert.Empty(t, imports.root())
	assert.Equal(t, schemaDiagnosticSources{}, imports.diagnosticSources())
	imports.close(t.Context())
}

func TestSchemaDocuments_TracksImportsAndDependants(t *testing.T) {
	t.Parallel()
	root := filepath.Join(string(filepath.Separator), "project", "schemas")
	shared := filepath.Join(root, "_shared", "a.pwk")
	documents := newSchemaDocuments(SchemaDocumentLimits{})
	first := uri.File(filepath.Join(root, "first.pwk"))
	second := uri.File(filepath.Join(root, "second.pwk"))
	for _, documentURI := range []protocol.DocumentURI{first, second} {
		_, _, err := documents.update(schemaUpdate{uri: documentURI, content: []byte("x"), version: 1})
		require.NoError(t, err)
	}

	documents.storeImports(second, 5, map[string]struct{}{shared: {}})
	documents.storeImports(first, 5, map[string]struct{}{shared: {}})
	documents.storeImports(first, 4, nil)
	documents.storeImports(uri.File(filepath.Join(root, "closed.pwk")), 9, map[string]struct{}{shared: {}})

	assert.Equal(t, []protocol.DocumentURI{first, second}, documents.dependantsOf(shared))
	assert.Empty(t, documents.dependantsOf(filepath.Join(root, "other.pwk")))
}
