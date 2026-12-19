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
	protocol "github.com/politepixels/golang-language-server"

	"piko.sh/piko/internal/schemagen/schemagen_dto"
	"piko.sh/safeconv"
)

// schemaDiagnosticSources holds what placing findings inside imported files needs.
type schemaDiagnosticSources struct {
	// files holds the text of each imported file by import path.
	files map[string][]byte

	// schemasRoot is the schemas directory, or empty when unknown.
	schemasRoot string
}

// placeImported moves a finding inside an imported file onto the import declaration that
// reaches the file.
//
// Takes lspDiagnostic (*protocol.Diagnostic) which is updated in place.
// Takes finding (*schemagen_dto.Diagnostic) which is the original finding.
// Takes path (string) which is the open document's file path.
// Takes text (schemaText) which indexes the checked text.
// Takes graph (*schemaImportGraph) which finds the import declarations.
func (s schemaDiagnosticSources) placeImported(
	lspDiagnostic *protocol.Diagnostic,
	finding *schemagen_dto.Diagnostic,
	path string,
	text schemaText,
	graph *schemaImportGraph,
) {
	if finding.File == "" || sameFile(finding.File, path) {
		return
	}
	importPath, inside := schemaImportPath(s.schemasRoot, finding.File)
	if !inside {
		return
	}
	declaration := importDeclarationFor(finding, importPath, text, graph)
	if declaration == nil {
		return
	}
	lspDiagnostic.Range = protocol.Range{
		Start: text.positionAt(declaration.pathStart),
		End:   text.positionAt(declaration.pathEnd),
	}
	lspDiagnostic.Message = importPath + ": " + finding.Message
	if finding.Line <= 0 {
		return
	}
	related := protocol.DiagnosticRelatedInformation{
		Location: protocol.Location{
			URI:   documentURIForPath(finding.File),
			Range: importedFindingRange(s.files[importPath], finding.Line, finding.Column),
		},
		Message: finding.Message,
	}
	lspDiagnostic.RelatedInformation = append([]protocol.DiagnosticRelatedInformation{related}, lspDiagnostic.RelatedInformation...)
}

// renderSchemaDiagnostics converts a check's findings into LSP diagnostics for the open
// document.
//
// A finding inside an imported file is shown on the import declaration that reaches the
// file, with related information pointing at the finding itself. Other findings are
// placed as schemaDiagnosticsForDocument describes.
//
// Takes diagnostics ([]schemagen_dto.Diagnostic) which lists the package's findings.
// Takes path (string) which is the open document's file path.
// Takes content ([]byte) which is the checked text.
// Takes sources (schemaDiagnosticSources) which holds the imported files.
//
// Returns []protocol.Diagnostic which holds one diagnostic per distinct finding.
func renderSchemaDiagnostics(
	diagnostics []schemagen_dto.Diagnostic,
	path string,
	content []byte,
	sources schemaDiagnosticSources,
) []protocol.Diagnostic {
	converted := schemaDiagnosticsForDocument(diagnostics, path, content)
	text := newSchemaText(content)
	graph := newSchemaImportGraph(content, sources.files)
	rendered := make([]protocol.Diagnostic, 0, len(converted))
	seen := make(map[string]struct{}, len(converted))
	for index, finding := range diagnostics {
		if index >= len(converted) {
			break
		}
		diagnostic := converted[index]
		if isDuplicateDiagnostic(diagnostic, seen) {
			continue
		}
		lspDiagnostic := buildLSPDiagnostic(diagnostic)
		sources.placeImported(&lspDiagnostic, &finding, path, text, graph)
		rendered = append(rendered, lspDiagnostic)
	}
	return rendered
}

// importDeclarationFor finds the import declaration of the document that reaches an
// imported file.
//
// The import position the check reported is used when the declaration there reaches the
// file. Otherwise the document's own imports are searched.
//
// Takes finding (*schemagen_dto.Diagnostic) which may carry the import position.
// Takes importPath (string) which is the imported file relative to the schemas directory.
// Takes text (schemaText) which indexes the checked text.
// Takes graph (*schemaImportGraph) which finds the import declarations.
//
// Returns *schemaImport which is the declaration, or nil when none reaches the file.
func importDeclarationFor(
	finding *schemagen_dto.Diagnostic,
	importPath string,
	text schemaText,
	graph *schemaImportGraph,
) *schemaImport {
	if finding.ImportLine > 0 {
		for index := range graph.imports {
			declaration := &graph.imports[index]
			if int(text.positionAt(declaration.start).Line) != finding.ImportLine-1 {
				continue
			}
			declared := cleanImportPath(declaration.path)
			if declared == importPath {
				return declaration
			}
			if _, reached := graph.reachable(declared)[importPath]; reached {
				return declaration
			}
		}
	}
	return graph.declarationFor(importPath)
}

// importedFindingRange converts a finding's position inside an imported file.
//
// Takes content ([]byte) which is the imported file's text, or nil when unknown.
// Takes line (int) which is the 1-based line.
// Takes column (int) which is the 1-based code point column.
//
// Returns protocol.Range which covers one character at the finding, counted in UTF-16
// units when the text is known.
func importedFindingRange(content []byte, line, column int) protocol.Range {
	character := max(column, 1)
	if content != nil {
		character = newSchemaText(content).utf16Column(line, character)
	}
	start := protocol.Position{Line: safeconv.IntToUint32(line - 1), Character: safeconv.IntToUint32(character - 1)}
	end := protocol.Position{Line: start.Line, Character: start.Character + 1}
	return protocol.Range{Start: start, End: end}
}
