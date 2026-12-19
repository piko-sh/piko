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
	"bytes"
	"context"
	"maps"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"piko.sh/periwinkle"

	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/schemagen/schemagen_domain"
	"piko.sh/safedisk"
)

const (
	// schemaImportKeyword starts every Periwinkle import declaration.
	schemaImportKeyword = "import"
)

// schemaImport records an import declaration and its position in the schema.
type schemaImport struct {
	// path is the import path as written, relative to the schemas directory.
	path string

	// alias is the name given to the import, or empty when it has none.
	alias string

	// start is the byte offset of the import keyword.
	start int

	// pathStart is the byte offset of the opening quote of the path.
	pathStart int

	// pathEnd is the byte offset just after the closing quote of the path.
	pathEnd int
}

// schemaImportContext resolves the imports of one schema check.
//
// Open editor buffers take precedence over files on disk.
type schemaImportContext struct {
	// documents supplies the open editor buffers.
	documents *schemaDocuments

	// sandbox confines disk reads to the schemas directory, or is nil when the directory
	// does not exist.
	sandbox safedisk.Sandbox

	// loader resolves imports for the symbol parse.
	loader *schemagen_domain.ImportLoader

	// schemasRoot is the schemas directory.
	schemasRoot string

	// recorded lists the paths loaded during validation.
	recorded []string

	// mu guards recorded.
	mu sync.Mutex
}

// schemaImportGraph links imports in a document to direct and indirect dependencies.
type schemaImportGraph struct {
	// files holds the text of each imported file by import path.
	files map[string][]byte

	// reach maps each direct import to the paths it reaches.
	reach map[string]map[string]struct{}

	// imports lists the import declarations of the document.
	imports []schemaImport
}

// overlay returns the open editor buffer of an imported file.
//
// Takes importPath (string) which is the import path relative to the schemas directory.
//
// Returns []byte which shares the editor's read-only buffer.
// Returns bool which is false when the file is not open.
func (c *schemaImportContext) overlay(importPath string) ([]byte, bool) {
	if c == nil || c.documents == nil || c.schemasRoot == "" {
		return nil, false
	}
	return c.documents.contentForPath(filepath.Join(c.schemasRoot, filepath.FromSlash(importPath)))
}

// record copies the import paths loaded during validation.
//
// Takes importPaths ([]string) which lists the loaded import paths.
//
// Concurrency: Concurrent readers see either the old list or the full replacement.
func (c *schemaImportContext) record(importPaths []string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.recorded = append(c.recorded[:0], importPaths...)
}

// schemaLoader returns the loader for the symbol parse.
//
// Returns periwinkle.SchemaLoader which resolves imports, or is nil when there is none.
func (c *schemaImportContext) schemaLoader() periwinkle.SchemaLoader {
	if c == nil || c.loader == nil {
		return nil
	}
	return c.loader
}

// files lists the imports loaded while parsing symbols.
//
// Returns map[string][]byte which shares the read-only file contents, or nil without a
// loader.
func (c *schemaImportContext) files() map[string][]byte {
	if c == nil || c.loader == nil {
		return nil
	}
	return c.loader.Files()
}

// root returns the schemas directory.
//
// Returns string which is the directory, or empty when unknown.
func (c *schemaImportContext) root() string {
	if c == nil {
		return ""
	}
	return c.schemasRoot
}

// importedPaths combines the imports from validation and symbol parsing.
//
// Returns map[string]struct{} which contains the cleaned absolute paths, or nil when
// the schemas directory is unknown.
//
// Concurrency: Each source supplies a separate snapshot and may change during the call.
func (c *schemaImportContext) importedPaths() map[string]struct{} {
	if c == nil || c.schemasRoot == "" {
		return nil
	}
	c.mu.Lock()
	importPaths := append([]string(nil), c.recorded...)
	c.mu.Unlock()
	files := c.files()
	paths := make(map[string]struct{}, len(importPaths)+len(files))
	for _, importPath := range importPaths {
		paths[filepath.Join(c.schemasRoot, filepath.FromSlash(importPath))] = struct{}{}
	}
	for importPath := range maps.Keys(files) {
		paths[filepath.Join(c.schemasRoot, filepath.FromSlash(importPath))] = struct{}{}
	}
	return paths
}

// diagnosticSources collects the files used to locate schema diagnostics.
//
// Returns schemaDiagnosticSources which holds the schemas directory and imported files.
func (c *schemaImportContext) diagnosticSources() schemaDiagnosticSources {
	return schemaDiagnosticSources{files: c.files(), schemasRoot: c.root()}
}

// close releases the sandbox.
func (c *schemaImportContext) close(ctx context.Context) {
	if c == nil || c.sandbox == nil {
		return
	}
	if err := c.sandbox.Close(); err != nil {
		_, l := logger_domain.From(ctx, log)
		l.Trace(ctx, "Closing the schemas sandbox failed", logger_domain.Error(err))
	}
}

// declarationFor finds the import declaration that reaches an imported file.
//
// A direct import takes precedence over the first indirect match.
//
// Takes importPath (string) which is the imported file relative to the schemas directory.
//
// Returns *schemaImport which is the declaration, or nil when none reaches the file.
func (g *schemaImportGraph) declarationFor(importPath string) *schemaImport {
	for index := range g.imports {
		if cleanImportPath(g.imports[index].path) == importPath {
			return &g.imports[index]
		}
	}
	for index := range g.imports {
		if _, found := g.reachable(cleanImportPath(g.imports[index].path))[importPath]; found {
			return &g.imports[index]
		}
	}
	return nil
}

// reachable lists every import path reached from one imported file.
//
// Takes start (string) which is the imported file to start from.
//
// Returns map[string]struct{} which shares the cached set of start and its dependencies.
func (g *schemaImportGraph) reachable(start string) map[string]struct{} {
	if cached, found := g.reach[start]; found {
		return cached
	}
	seen := map[string]struct{}{start: {}}
	pending := []string{start}
	for len(pending) > 0 {
		current := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		for _, imported := range parseSchemaImports(g.files[current]) {
			next := cleanImportPath(imported.path)
			if _, visited := seen[next]; visited {
				continue
			}
			seen[next] = struct{}{}
			pending = append(pending, next)
		}
	}
	g.reach[start] = seen
	return seen
}

// openSchemaImports prepares import resolution for one check.
//
// If the schemas directory cannot be opened, only open editor buffers supply imports.
//
// Takes moduleContext (*ModuleContext) which opens the schemas directory.
// Takes service (*schemagen_domain.Service) which knows the schemas directory.
//
// Returns *schemaImportContext which the caller must close after the check.
func (s *Server) openSchemaImports(
	ctx context.Context,
	moduleContext *ModuleContext,
	service *schemagen_domain.Service,
) *schemaImportContext {
	imports := &schemaImportContext{
		documents:   s.schemas,
		sandbox:     nil,
		loader:      nil,
		schemasRoot: service.SchemasRoot(),
		recorded:    nil,
		mu:          sync.Mutex{},
	}
	sandbox, err := moduleContext.schemaSandbox()
	if err != nil {
		_, l := logger_domain.From(ctx, log)
		l.Debug(ctx, "Schema imports read from open documents only; the schemas directory cannot be opened",
			logger_domain.Error(err))
	}
	imports.sandbox = sandbox
	budget := int64(s.schemas.parseLimits.MaxSchemaBytesWithImports)
	imports.loader = schemagen_domain.NewImportLoader(sandbox,
		schemagen_domain.WithImportOverlay(imports.overlay),
		schemagen_domain.WithImportMaxFileBytes(s.schemas.maxDocumentBytes),
		schemagen_domain.WithImportByteBudget(&budget))
	return imports
}

// newSchemaImportGraph indexes the imports of a document and its imported files.
//
// Takes content ([]byte) which is the document text.
// Takes files (map[string][]byte) which holds the imported files by import path.
//
// Returns *schemaImportGraph which finds the declaration reaching each file.
func newSchemaImportGraph(content []byte, files map[string][]byte) *schemaImportGraph {
	return &schemaImportGraph{
		files:   files,
		reach:   make(map[string]map[string]struct{}),
		imports: parseSchemaImports(content),
	}
}

// parseSchemaImports finds the import declarations of a schema text.
//
// Each declaration sits on its own line as `import "path"` or `import alias "path"`.
//
// Takes content ([]byte) which is the schema text.
//
// Returns []schemaImport which lists the declarations in source order.
func parseSchemaImports(content []byte) []schemaImport {
	var imports []schemaImport
	for lineStart := 0; lineStart < len(content); {
		lineEnd := bytes.IndexByte(content[lineStart:], '\n')
		if lineEnd < 0 {
			lineEnd = len(content)
		} else {
			lineEnd += lineStart
		}
		if declaration, ok := parseSchemaImportLine(content, lineStart, lineEnd); ok {
			imports = append(imports, declaration)
		}
		lineStart = lineEnd + 1
	}
	return imports
}

// parseSchemaImportLine reads one import declaration from a line.
//
// Takes content ([]byte) which is the schema text.
// Takes lineStart (int) which is where the line starts.
// Takes lineEnd (int) which is where the line ends, before its line break.
//
// Returns schemaImport which is the declaration.
// Returns bool which is false when the line holds no import declaration.
func parseSchemaImportLine(content []byte, lineStart, lineEnd int) (schemaImport, bool) {
	line := content[:lineEnd]
	start := skipSchemaBytes(line, lineStart, isSchemaLineSpace)
	if !isSchemaKeywordAt(line, start, schemaImportKeyword) {
		return schemaImport{}, false
	}
	offset := skipSchemaBytes(line, start+len(schemaImportKeyword), isSchemaLineSpace)
	aliasStart := offset
	for offset < lineEnd && isSchemaIdentifierByte(line[offset]) {
		offset++
	}
	alias := string(line[aliasStart:offset])
	offset = skipSchemaBytes(line, offset, isSchemaLineSpace)
	if offset >= lineEnd || line[offset] != '"' {
		return schemaImport{}, false
	}
	closing := bytes.IndexByte(line[offset+1:], '"')
	if closing < 0 {
		return schemaImport{}, false
	}
	pathEnd := offset + 1 + closing
	return schemaImport{
		path:      string(line[offset+1 : pathEnd]),
		alias:     alias,
		start:     start,
		pathStart: offset,
		pathEnd:   pathEnd + 1,
	}, true
}

// schemaImportPath turns a file inside the schemas directory into its import path.
//
// Takes schemasRoot (string) which is the schemas directory, or empty when unknown.
// Takes file (string) which is the absolute file path.
//
// Returns string which is the slash-separated import path.
// Returns bool which is false when the file is not inside the schemas directory.
func schemaImportPath(schemasRoot, file string) (string, bool) {
	if schemasRoot == "" || file == "" {
		return "", false
	}
	relative, err := filepath.Rel(schemasRoot, file)
	if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(relative), true
}

// cleanImportPath normalises an import path for comparison.
//
// Takes importPath (string) which is the path as written.
//
// Returns string which is the cleaned slash-separated path.
func cleanImportPath(importPath string) string {
	return path.Clean(importPath)
}
