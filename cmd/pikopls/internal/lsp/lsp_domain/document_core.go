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
	"sync"

	protocol "github.com/politepixels/golang-language-server"
	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/internal/sfcparser"
	"piko.sh/safeconv"
)

// document holds one version of a .pk file and refers to its module's current analysis.
type document struct {
	// Resolver provides path resolution for finding partial components and asset files in
	// the document; nil turns off path resolution.
	Resolver resolver_domain.ResolverPort

	// TypeInspector provides access to type information for LSP features such as member
	// access completions, signature help, and go-to-definition.
	TypeInspector TypeInspectorPort

	// module points to the module's shared editor snapshot, or is nil before analysis.
	module *editorModuleSnapshot

	// component holds the document's last analysed annotation and styles, or nil when no
	// component was produced. Dirty documents retain it for completion during analysis.
	component *annotator_dto.EditorComponent

	// SFCResult caches the parsed SFC structure (template, scripts, styles, i18n blocks).
	// This avoids re-parsing the file for each LSP operation.
	SFCResult *sfcparser.ParseResult

	// pkcMeta caches the extracted PKC metadata for this document snapshot.
	pkcMeta *pkcMetadata

	// scriptErr records a failure to parse the Go script block.
	scriptErr error

	// script caches the parsed Go script block.
	script *scriptParseResult

	// orderedFallbackScopes caches the component's analysis contexts in fallback order.
	orderedFallbackScopes []fallbackScope

	// URI is the unique identifier for this document in the language server protocol.
	URI protocol.DocumentURI

	// Content holds the raw document text as bytes.
	Content []byte

	// sfcOnce guards single execution of getSFCResult, even when called from multiple
	// goroutines at the same time.
	sfcOnce sync.Once

	// scriptOnce guards the single parse of the Go script block.
	scriptOnce sync.Once

	// pkcOnce guards single execution of getPKCMetadata.
	pkcOnce sync.Once

	// fallbackScopesOnce guards the single computation of orderedFallbackScopes.
	fallbackScopesOnce sync.Once

	// dirty indicates whether the document needs to be analysed again.
	dirty bool
}

// snapshot returns the document's module snapshot.
//
// Returns *annotator_dto.EditorAnalysis which is the module's current snapshot, or nil
// before the document's module has an analysis.
func (d *document) snapshot() *annotator_dto.EditorAnalysis {
	return d.module.Load()
}

// annotation returns the annotation of the document's own component.
//
// Returns *annotator_dto.AnnotationResult which holds the annotated AST, editor scope
// frames and style blocks, or nil before the document has been analysed.
func (d *document) annotation() *annotator_dto.AnnotationResult {
	if d.component == nil {
		return nil
	}
	return d.component.Annotation
}

// hasScopes reports whether the document's own component records editor scopes.
//
// Returns bool which is false without an annotation or when the analysis recorded none.
func (d *document) hasScopes() bool {
	annotation := d.annotation()
	return annotation != nil && annotation.EditorScopes != nil
}

// scopeAt computes the editor scope of a node of the document's own component from its
// annotated tree.
//
// Takes node (*ast_domain.TemplateNode) which is a node of the component's tree, or nil.
//
// Returns *annotator_dto.EditorScope which is the node's scope.
// Returns bool which is false when the component records no scopes or the node is not in
// its tree.
func (d *document) scopeAt(node *ast_domain.TemplateNode) (*annotator_dto.EditorScope, bool) {
	return annotator_domain.EditorScopeOf(d.annotation(), node)
}

// virtualModule returns the virtual module of the document's module snapshot.
//
// Returns *annotator_dto.VirtualModule which is nil without a snapshot.
func (d *document) virtualModule() *annotator_dto.VirtualModule {
	if snapshot := d.snapshot(); snapshot != nil {
		return snapshot.VirtualModule
	}
	return nil
}

// getSFCResult returns the cached SFC parse result, parsing on first access.
// Returns nil if parsing fails.
//
// Returns *sfcparser.ParseResult which is the parsed SFC data, or nil on error.
func (d *document) getSFCResult() *sfcparser.ParseResult {
	d.sfcOnce.Do(func() {
		result, err := sfcparser.Parse(d.Content)
		if err != nil {
			return
		}
		d.SFCResult = result
	})
	return d.SFCResult
}

// isPositionInClientScript checks if the given position is inside a client-side script
// block (JavaScript or TypeScript).
//
// Takes position (protocol.Position) which is the cursor position to check.
//
// Returns bool which is true if the position is within a client script block.
func (d *document) isPositionInClientScript(position protocol.Position) bool {
	sfc := d.getSFCResult()
	if sfc == nil {
		return false
	}
	for i := range sfc.Scripts {
		script := &sfc.Scripts[i]
		if script.IsClientScript() && !script.IsGS() && d.isPositionInScriptContent(script, position) {
			return true
		}
	}
	return false
}

// isPositionInScriptContent checks if a position falls within the content of a script
// block.
//
// Takes script (*sfcparser.Script) which is the script block to check.
// Takes position (protocol.Position) which is the cursor position to test.
//
// Returns bool which is true if the position is inside the script content.
func (d *document) isPositionInScriptContent(script *sfcparser.Script, position protocol.Position) bool {
	startLine := safeconv.IntToUint32(script.ContentLocation.Line - 1)

	endLine := startLine + safeconv.IntToUint32(countNewlinesInContent(script.Content))

	if position.Line < startLine || position.Line > endLine {
		return false
	}

	startCol := safeconv.IntToUint32(firstContentLineUTF16Column(d.Content, script.ContentLocation) - 1)
	if startLine == endLine {
		endCol := startCol + safeconv.IntToUint32(utf16Length(script.Content))
		return position.Character >= startCol && position.Character <= endCol
	}

	if position.Line == startLine {
		return position.Character >= startCol
	}

	return true
}

// utf16Length returns the number of UTF-16 code units content occupies, matching how LSP
// measures positions, so a single-line Go block's extent is compared on the same axis as
// the incoming cursor position.
//
// Takes content (string) which is the text to measure.
//
// Returns int which is the count of UTF-16 code units.
func utf16Length(content string) int {
	units := 0
	for _, runeValue := range content {
		units += utf16UnitsForRune(runeValue)
	}
	return units
}

// countNewlinesInContent counts the number of newline characters in content.
//
// Takes content (string) which is the text to search for newlines.
//
// Returns int which is the count of newline characters found.
func countNewlinesInContent(content string) int {
	count := 0
	for i := range len(content) {
		if content[i] == '\n' {
			count++
		}
	}
	return count
}
