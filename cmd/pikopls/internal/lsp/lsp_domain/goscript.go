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
	"context"
	"strings"
	"unicode/utf8"

	protocol "github.com/politepixels/golang-language-server"
	"piko.sh/piko/internal/clientscript"
	"piko.sh/piko/internal/gsclient"

	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/sfcparser"
)

// GoScriptSpan is a byte range a GoScript query answers with.
type GoScriptSpan struct {
	// File names the file of the range.
	File string

	// Start is the byte offset where the range starts.
	Start int

	// End is the byte offset where the range ends.
	End int

	// InHost reports whether the range lies in the queried host file.
	InHost bool
}

// GoScriptCompletion is one completion candidate in a GoScript block.
type GoScriptCompletion struct {
	// Name is the shown name.
	Name string

	// Kind is the compiler's kind, such as "func" or "field".
	Kind string

	// Detail is the type or signature.
	Detail string

	// Insert is the text to insert.
	Insert string
}

// GoScriptLanguagePort answers editor queries on a lang="gs" client script through the
// goscript compiler, in byte offsets of the host file. The goscript backend in the
// piko.sh/piko/gs module implements it; a nil port leaves gs blocks unanswered.
type GoScriptLanguagePort interface {
	// Hover returns the hover text at offset and the range it describes.
	Hover(ctx context.Context, request *clientscript.Request, offset int) (string, GoScriptSpan, bool, error)

	// Definition returns the declaration of the name at offset.
	Definition(ctx context.Context, request *clientscript.Request, offset int) (GoScriptSpan, bool, error)

	// Complete returns the completions at offset.
	Complete(ctx context.Context, request *clientscript.Request, offset int) ([]GoScriptCompletion, error)

	// Diagnostics returns the script's diagnostics, positioned in the host file.
	Diagnostics(ctx context.Context, request *clientscript.Request) ([]clientscript.Diagnostic, error)
}

// goScriptRequest returns the client-script request of a document's lang="gs" block.
//
// Returns *clientscript.Request which describes the block, or nil when the document has
// no GoScript block.
func (d *document) goScriptRequest() *clientscript.Request {
	sfc := d.getSFCResult()
	if sfc == nil {
		return nil
	}
	script, ok := sfc.GSScript()
	if !ok {
		return nil
	}
	path, _ := uriToPath(d.URI)
	kind := clientscript.KindPage
	tag := ""
	if d.isPKCFile() {
		kind = clientscript.KindComponent
		tag = sfc.TemplateAttributes["name"]
	}
	return &clientscript.Request{
		Attributes: script.Attributes, SourcePath: path, HostText: string(d.Content), Content: script.Content,
		ContentLocation: script.ContentLocation, TagName: tag, Kind: kind,
	}
}

// goScriptOffset returns the byte offset of position when it lies inside the document's
// GoScript block.
//
// Returns *clientscript.Request which describes the block.
// Returns int which is the byte offset in the document.
// Returns bool which is false when the position is outside a GoScript block.
func (d *document) goScriptOffset(position protocol.Position) (*clientscript.Request, int, bool) {
	request := d.goScriptRequest()
	if request == nil {
		return nil, 0, false
	}
	start := clientscript.ContentOffset(request.HostText, request.Content, request.ContentLocation)
	if start < 0 {
		return nil, 0, false
	}
	offset, ok := byteOffsetOfPosition(request.HostText, position)
	if !ok || offset < start || offset > start+len(request.Content) {
		return nil, 0, false
	}
	return request, offset, true
}

// byteOffsetOfPosition converts a zero-based LSP position, its character counted in
// UTF-16 code units, to a byte offset.
func byteOffsetOfPosition(text string, position protocol.Position) (int, bool) {
	offset := 0
	for line := uint32(0); line < position.Line; line++ {
		next := strings.IndexByte(text[offset:], '\n')
		if next < 0 {
			return 0, false
		}
		offset += next + 1
	}
	units := uint32(0)
	for units < position.Character && offset < len(text) && text[offset] != '\n' {
		r, size := utf8.DecodeRuneInString(text[offset:])
		units += uint32(utf16UnitsForRune(r))
		offset += size
	}
	return offset, true
}

// positionOfByteOffset converts a byte offset to a zero-based LSP position.
func positionOfByteOffset(text string, offset int) protocol.Position {
	offset = min(max(offset, 0), len(text))
	line := strings.Count(text[:offset], "\n")
	lineStart := strings.LastIndexByte(text[:offset], '\n') + 1
	return protocol.Position{Line: uint32(line), Character: uint32(byteOffsetToUTF16Column(text[lineStart:], offset-lineStart))}
}

// rangeOfSpan converts a host-file span to an LSP range.
func rangeOfSpan(text string, start, end int) protocol.Range {
	return protocol.Range{Start: positionOfByteOffset(text, start), End: positionOfByteOffset(text, end)}
}

// goScriptHover answers a hover inside a GoScript block.
//
// Returns *protocol.Hover which is the answer, or nil.
// Returns bool which is true when the position is in a GoScript block, answered or not.
func (s *Server) goScriptHover(ctx context.Context, params protocol.TextDocumentPositionParams) (*protocol.Hover, bool) {
	if s.goScript == nil || IsSchemaDocument(params.TextDocument.URI) {
		return nil, false
	}
	document := s.documentWithLastKnownFallback(ctx, "Hover", params.TextDocument.URI)
	if document == nil {
		return nil, false
	}
	request, offset, ok := document.goScriptOffset(params.Position)
	if !ok {
		return nil, false
	}
	text, at, found, err := s.goScript.Hover(ctx, request, offset)
	if err != nil {
		logGoScriptFailure(ctx, "hover", err)
		return nil, true
	}
	if !found {
		return nil, true
	}
	hover := &protocol.Hover{Contents: protocol.MarkupContent{Kind: protocol.Markdown, Value: "```go\n" + text + "\n```"}}
	if at.InHost {
		span := rangeOfSpan(request.HostText, at.Start, at.End)
		hover.Range = &span
	}
	return hover, true
}

// goScriptDefinition answers go-to-definition inside a GoScript block. A declaration in
// the synthetic piko.sh/pkc module has no file, so it is not returned.
//
// Returns []protocol.Location which is the answer.
// Returns bool which is true when the position is in a GoScript block.
func (s *Server) goScriptDefinition(ctx context.Context, params protocol.TextDocumentPositionParams) ([]protocol.Location, bool) {
	if s.goScript == nil || IsSchemaDocument(params.TextDocument.URI) {
		return nil, false
	}
	document := s.documentWithLastKnownFallback(ctx, "Definition", params.TextDocument.URI)
	if document == nil {
		return nil, false
	}
	request, offset, ok := document.goScriptOffset(params.Position)
	if !ok {
		return nil, false
	}
	at, found, err := s.goScript.Definition(ctx, request, offset)
	if err != nil {
		logGoScriptFailure(ctx, "definition", err)
		return nil, true
	}
	if !found || !at.InHost {
		return nil, true
	}
	return []protocol.Location{{URI: params.TextDocument.URI, Range: rangeOfSpan(request.HostText, at.Start, at.End)}}, true
}

// goScriptCompletion answers completion inside a GoScript block.
//
// Returns *protocol.CompletionList which is the answer.
// Returns bool which is true when the position is in a GoScript block.
func (s *Server) goScriptCompletion(ctx context.Context, params *protocol.CompletionParams) (*protocol.CompletionList, bool) {
	if s.goScript == nil || IsSchemaDocument(params.TextDocument.URI) {
		return nil, false
	}
	document := s.documentWithLastKnownFallback(ctx, "Completion", params.TextDocument.URI)
	if document == nil {
		return nil, false
	}
	request, offset, ok := document.goScriptOffset(params.Position)
	if !ok {
		return nil, false
	}
	items, err := s.goScript.Complete(ctx, request, offset)
	if err != nil {
		logGoScriptFailure(ctx, "completion", err)
		return &protocol.CompletionList{IsIncomplete: true, Items: []protocol.CompletionItem{}}, true
	}
	list := &protocol.CompletionList{Items: make([]protocol.CompletionItem, 0, len(items))}
	for _, item := range items {
		insert := item.Insert
		if insert == "" {
			insert = item.Name
		}
		list.Items = append(list.Items, protocol.CompletionItem{
			Label: item.Name, Detail: item.Detail, InsertText: insert, Kind: goScriptCompletionKind(item.Kind),
		})
	}
	return list, true
}

// goScriptCompletionKind maps a goscript completion kind to the LSP kind.
func goScriptCompletionKind(kind string) protocol.CompletionItemKind {
	switch kind {
	case "func", "function":
		return protocol.CompletionItemKindFunction
	case "method":
		return protocol.CompletionItemKindMethod
	case "field":
		return protocol.CompletionItemKindField
	case "type":
		return protocol.CompletionItemKindClass
	case "package", "module":
		return protocol.CompletionItemKindModule
	case "const":
		return protocol.CompletionItemKindConstant
	}
	return protocol.CompletionItemKindVariable
}

// goScriptDiagnostics returns the diagnostics of a component's GoScript block. A page's
// GoScript diagnostics come with its analysis, through the client-script registry.
func (w *workspace) goScriptDiagnostics(ctx context.Context, document *document) []protocol.Diagnostic {
	if w.goScript == nil || !document.isPKCFile() {
		return nil
	}
	request := document.goScriptRequest()
	if request == nil {
		return nil
	}
	found, err := w.goScript.Diagnostics(ctx, request)
	if err != nil {
		logGoScriptFailure(ctx, "diagnostics", err)
		return nil
	}
	out := make([]protocol.Diagnostic, 0, len(found))
	lines := strings.Split(request.HostText, "\n")
	for _, item := range found {
		severity := protocol.DiagnosticSeverityError
		if item.Severity == clientscript.SeverityWarning {
			severity = protocol.DiagnosticSeverityWarning
		}
		out = append(out, protocol.Diagnostic{
			Range: protocol.Range{
				Start: lineColumnPosition(lines, item.Line, item.Column),
				End:   lineColumnPosition(lines, max(item.EndLine, item.Line), max(item.EndColumn, item.Column)),
			},
			Severity: severity, Code: item.Code, Source: "goscript", Message: item.Message,
		})
	}
	return out
}

// lineColumnPosition converts a 1-based line and byte column to an LSP position.
func lineColumnPosition(lines []string, line, column int) protocol.Position {
	if line <= 0 || line > len(lines) {
		return protocol.Position{}
	}
	text := lines[line-1]
	return protocol.Position{Line: uint32(line - 1), Character: uint32(byteOffsetToUTF16Column(text, min(max(column-1, 0), len(text))))}
}

// goScriptMetadata fills a component's state and handler metadata from its lang="gs"
// script, so template checks and completions see the State fields and handlers.
//
// Returns bool which is true when the script is GoScript.
func goScriptMetadata(script *sfcparser.Script, meta *pkcMetadata) bool {
	if !script.IsGS() {
		return false
	}
	descriptor, err := gsclient.Describe(script.Content, true)
	if err != nil {
		return true
	}
	line, column := script.ContentLocation.Line-1, script.ContentLocation.Column-1
	for _, field := range descriptor.Fields {
		jsType := field.TSType
		if jsType == "bigint" || jsType == "unknown" {
			jsType = "any"
		}
		meta.StateProperties[field.JSName] = &pkcStateProperty{Name: field.JSName, JSType: jsType, Line: line, Column: column}
	}
	for _, handler := range descriptor.Handlers {
		meta.Functions[handler.JSName] = &pkcFunction{Name: handler.JSName, Line: line, Column: column, Exported: true}
	}
	return true
}

// logGoScriptFailure logs a failed GoScript query.
func logGoScriptFailure(ctx context.Context, query string, err error) {
	ctx, l := logger_domain.From(ctx, log)
	l.Debug(ctx, "GoScript query failed", logger_domain.String("query", query), logger_domain.Error(err))
}
