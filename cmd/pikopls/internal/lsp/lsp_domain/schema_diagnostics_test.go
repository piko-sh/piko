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

	"piko.sh/piko/internal/schemagen/schemagen_dto"
)

func TestRenderSchemaDiagnostics_PlacesImportedFindingsOnTheirImport(t *testing.T) {
	t.Parallel()
	root := filepath.Join(string(filepath.Separator), "project", "schemas")
	path := filepath.Join(root, "order.pwk")
	money := filepath.Join(root, "_shared", "m😀ney.pwk")
	deep := filepath.Join(root, "_shared", "deep.pwk")
	plain := filepath.Join(root, "_shared", "plain.pwk")
	content := []byte("package order\n" +
		"schema order\n" +
		"import money \"_shared/m😀ney.pwk\"\n" +
		"import \"_shared/plain.pwk\"\n")
	sources := schemaDiagnosticSources{
		schemasRoot: root,
		files: map[string][]byte{
			"_shared/m😀ney.pwk": []byte("package m\n// 😀\ntype Money struct {\n\tA 😀Bad\n}\n"),
			"_shared/plain.pwk": []byte("import \"_shared/deep.pwk\"\n"),
		},
	}
	finding := func(message, file string, line, column, importLine int) schemagen_dto.Diagnostic {
		return schemagen_dto.Diagnostic{
			Code: "P072", Message: message, File: file, Line: line, Column: column,
			ImportLine: importLine, ImportColumn: 1, Severity: schemagen_dto.SeverityError,
		}
	}

	rendered := renderSchemaDiagnostics([]schemagen_dto.Diagnostic{
		finding("aliased", money, 4, 5, 3),
		finding("transitive", deep, 2, 1, 0),
		finding("wrong import line", plain, 1, 1, 3),
		finding("outside", filepath.Join(string(filepath.Separator), "elsewhere", "x.pwk"), 2, 2, 0),
		finding("local", path, 3, 25, 0),
		finding("no line", plain, 0, 0, 4),
	}, path, content, sources)

	require.Len(t, rendered, 6)

	aliased := rendered[0]
	assert.Equal(t, schemaRange(2, 13, 2, 33), aliased.Range)
	assert.Equal(t, "_shared/m😀ney.pwk: aliased", aliased.Message)
	require.Len(t, aliased.RelatedInformation, 1)
	assert.Equal(t, documentURIForPath(money), aliased.RelatedInformation[0].Location.URI)
	assert.Equal(t, schemaRange(3, 5, 3, 6), aliased.RelatedInformation[0].Location.Range)
	assert.Equal(t, "aliased", aliased.RelatedInformation[0].Message)

	assert.Equal(t, schemaRange(3, 7, 3, 26), rendered[1].Range, "a file reached through another import sits on that import")
	assert.Equal(t, "_shared/deep.pwk: transitive", rendered[1].Message)
	assert.Equal(t, schemaRange(1, 0, 1, 1), rendered[1].RelatedInformation[0].Location.Range)

	assert.Equal(t, schemaRange(3, 7, 3, 26), rendered[2].Range, "a reported import line that does not reach the file is ignored")

	assert.Equal(t, protocol.Position{Line: 0, Character: 0}, rendered[3].Range.Start)
	assert.Equal(t, "x.pwk: outside", rendered[3].Message)
	assert.Empty(t, rendered[3].RelatedInformation)

	assert.Equal(t, protocol.Position{Line: 2, Character: 25}, rendered[4].Range.Start, "local columns count UTF-16 units")
	assert.Equal(t, "local", rendered[4].Message)

	assert.Equal(t, schemaRange(3, 7, 3, 26), rendered[5].Range)
	assert.Empty(t, rendered[5].RelatedInformation, "a finding without a line has no related location")
}

func TestRenderSchemaDiagnostics_LeavesUnresolvedImportsAtTheStart(t *testing.T) {
	t.Parallel()
	root := filepath.Join(string(filepath.Separator), "project", "schemas")
	path := filepath.Join(root, "order.pwk")

	rendered := renderSchemaDiagnostics([]schemagen_dto.Diagnostic{{
		Code: "P072", Message: "bad", File: filepath.Join(root, "_shared", "gone.pwk"), Line: 1, Column: 1,
		ImportLine: 0, ImportColumn: 0, Severity: schemagen_dto.SeverityError,
	}}, path, []byte("package order\n"), schemaDiagnosticSources{schemasRoot: root, files: nil})

	require.Len(t, rendered, 1)
	assert.Equal(t, protocol.Position{Line: 0, Character: 0}, rendered[0].Range.Start)
	assert.Equal(t, "gone.pwk: bad", rendered[0].Message)
}

func TestImportedFindingRange(t *testing.T) {
	t.Parallel()

	assert.Equal(t, schemaRange(0, 2, 0, 3), importedFindingRange([]byte("😀x"), 1, 2))
	assert.Equal(t, schemaRange(0, 1, 0, 2), importedFindingRange(nil, 1, 2))
	assert.Equal(t, schemaRange(4, 0, 4, 1), importedFindingRange(nil, 5, 0))
}
