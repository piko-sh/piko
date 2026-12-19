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
	"path/filepath"
	"strings"

	protocol "github.com/politepixels/golang-language-server"
	"piko.sh/periwinkle"

	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/schemagen/schemagen_domain"
	"piko.sh/piko/wdk/goroutine"
)

const (
	// schemaTypeKeyword starts every Periwinkle type declaration.
	schemaTypeKeyword = "type"

	// maxSchemaHoverMembers caps the members listed in a declaration hover.
	maxSchemaHoverMembers = 32
)

var (
	// schemaDeclarationSymbolKinds maps each declaration kind to its LSP symbol kind.
	schemaDeclarationSymbolKinds = [...]protocol.SymbolKind{
		periwinkle.DeclarationRecord: protocol.SymbolKindClass,
		periwinkle.DeclarationStruct: protocol.SymbolKindStruct,
		periwinkle.DeclarationEnum:   protocol.SymbolKindEnum,
		periwinkle.DeclarationUnion:  protocol.SymbolKindInterface,
	}

	// schemaMemberSymbolKinds maps each declaration kind to the LSP symbol kind of its
	// members.
	schemaMemberSymbolKinds = [...]protocol.SymbolKind{
		periwinkle.DeclarationRecord: protocol.SymbolKindField,
		periwinkle.DeclarationStruct: protocol.SymbolKindField,
		periwinkle.DeclarationEnum:   protocol.SymbolKindEnumMember,
		periwinkle.DeclarationUnion:  protocol.SymbolKindEnumMember,
	}

	// schemaMemberNouns names the members of each declaration kind in hovers.
	schemaMemberNouns = [...]string{
		periwinkle.DeclarationRecord: "field",
		periwinkle.DeclarationStruct: "field",
		periwinkle.DeclarationEnum:   "value",
		periwinkle.DeclarationUnion:  "variant",
	}
)

// schemaSymbolTable holds the declarations of the last schema text that parsed, with
// positions already converted to LSP positions.
type schemaSymbolTable struct {
	// byName maps each declaration name to its index in declarations.
	byName map[string]int

	// importedByName maps each imported declaration name to its first index in imported.
	importedByName map[string]int

	// declarations lists the declarations of the document in source order.
	declarations []schemaDeclarationSymbol

	// imported lists the declarations of imported files.
	imported []schemaDeclarationSymbol
}

// schemaDeclarationSymbol is one top-level declaration with its LSP ranges.
type schemaDeclarationSymbol struct {
	// name is the declaration identifier.
	name string

	// importPath is the import path of the file that declares it, or empty for the document
	// itself.
	importPath string

	// file is the absolute path of the file that declares it, or empty for the document
	// itself.
	file string

	// members lists the fields, enum values or union variants.
	members []schemaMemberSymbol

	// fullRange covers the declaration from its first attribute to its closing brace.
	fullRange protocol.Range

	// selection covers the declaration name.
	selection protocol.Range

	// kind classifies the declaration.
	kind periwinkle.DeclarationKind

	// isRoot marks a record annotated with @root.
	isRoot bool
}

// schemaMemberSymbol is one member of a declaration with its LSP range.
type schemaMemberSymbol struct {
	// name is the member identifier.
	name string

	// typeName is the member type, or the underlying type of an enum value.
	typeName string

	// selection covers the member name.
	selection protocol.Range
}

// documentSymbols converts the table into hierarchical document symbols.
//
// Returns []any which holds one protocol.DocumentSymbol per declaration.
func (t *schemaSymbolTable) documentSymbols() []any {
	if t == nil {
		return []any{}
	}
	symbols := make([]any, 0, len(t.declarations))
	for index := range t.declarations {
		declaration := &t.declarations[index]
		children := make([]protocol.DocumentSymbol, 0, len(declaration.members))
		for _, member := range declaration.members {
			children = append(children, protocol.DocumentSymbol{
				Name:           member.name,
				Detail:         member.typeName,
				Kind:           schemaMemberSymbolKind(declaration.kind),
				Range:          member.selection,
				SelectionRange: member.selection,
			})
		}
		symbols = append(symbols, protocol.DocumentSymbol{
			Name:           declaration.name,
			Detail:         declaration.detail(),
			Kind:           schemaDeclarationSymbolKind(declaration.kind),
			Range:          declaration.fullRange,
			SelectionRange: declaration.selection,
			Children:       children,
		})
	}
	return symbols
}

// declaration looks up a top-level schema symbol by name.
//
// Takes name (string) which is the identifier to look up.
//
// Returns *schemaDeclarationSymbol which points into the table, or nil for no match.
func (t *schemaSymbolTable) declaration(name string) *schemaDeclarationSymbol {
	if t == nil {
		return nil
	}
	index, found := t.byName[name]
	if !found {
		return nil
	}
	return &t.declarations[index]
}

// lookup finds the declaration a possibly qualified name refers to.
//
// A bare name is looked up in the document first and then in its imports. A qualified
// name is looked up in the file its alias imports.
//
// Takes qualifier (string) which is the import alias, or empty for a bare name.
// Takes name (string) which is the declaration name.
// Takes content ([]byte) which is the current text, used to resolve the alias.
//
// Returns *schemaDeclarationSymbol which is the declaration, or nil when none matches.
func (t *schemaSymbolTable) lookup(qualifier, name string, content []byte) *schemaDeclarationSymbol {
	if t == nil {
		return nil
	}
	if qualifier == "" {
		if declaration := t.declaration(name); declaration != nil {
			return declaration
		}
		if index, found := t.importedByName[name]; found {
			return &t.imported[index]
		}
		return nil
	}
	for _, declared := range parseSchemaImports(content) {
		if declared.alias != qualifier {
			continue
		}
		importPath := cleanImportPath(declared.path)
		for index := range t.imported {
			if t.imported[index].importPath == importPath && t.imported[index].name == name {
				return &t.imported[index]
			}
		}
	}
	return nil
}

// memberAt finds the member whose name starts at a position.
//
// Takes name (string) which is the identifier under the cursor.
// Takes start (protocol.Position) which is where the identifier starts.
//
// Returns *schemaDeclarationSymbol which owns the member, or nil when none matches.
// Returns *schemaMemberSymbol which is the member, or nil when none matches.
func (t *schemaSymbolTable) memberAt(name string, start protocol.Position) (*schemaDeclarationSymbol, *schemaMemberSymbol) {
	if t == nil {
		return nil, nil
	}
	for declarationIndex := range t.declarations {
		declaration := &t.declarations[declarationIndex]
		for memberIndex := range declaration.members {
			member := &declaration.members[memberIndex]
			if member.name == name && member.selection.Start == start {
				return declaration, member
			}
		}
	}
	return nil, nil
}

// detail describes the declaration kind for the symbol list.
//
// Returns string which is the kind, marked when the record is a root.
func (d *schemaDeclarationSymbol) detail() string {
	if d.isRoot {
		return "@root " + d.kind.String()
	}
	return d.kind.String()
}

// hoverText renders the declaration as Markdown.
//
// Returns string which shows the declaration and its members.
func (d *schemaDeclarationSymbol) hoverText() string {
	var builder strings.Builder
	builder.WriteString("```pwk\n")
	if d.isRoot {
		builder.WriteString("@root\n")
	}
	builder.WriteString(schemaTypeKeyword + " " + d.name + " " + d.kind.String())
	if d.kind == periwinkle.DeclarationEnum && len(d.members) > 0 && d.members[0].typeName != "" {
		builder.WriteByte(' ')
		builder.WriteString(d.members[0].typeName)
	}
	builder.WriteString(" {\n")
	for index, member := range d.members {
		if index == maxSchemaHoverMembers {
			builder.WriteString("\t// ...\n")
			break
		}
		builder.WriteString("\t" + member.name)
		if member.typeName != "" && d.kind != periwinkle.DeclarationEnum {
			builder.WriteByte(' ')
			builder.WriteString(member.typeName)
		}
		builder.WriteString("\n")
	}
	builder.WriteString("}\n```")
	return builder.String()
}

// memberHoverText renders a member of the declaration as Markdown.
//
// Takes member (*schemaMemberSymbol) which is the member to describe.
//
// Returns string which shows the member and the declaration that owns it.
func (d *schemaDeclarationSymbol) memberHoverText(member *schemaMemberSymbol) string {
	var builder strings.Builder
	builder.WriteString("```pwk\n" + member.name)
	if member.typeName != "" && d.kind != periwinkle.DeclarationEnum {
		builder.WriteByte(' ')
		builder.WriteString(member.typeName)
	}
	builder.WriteString("\n```\n" + schemaMemberNoun(d.kind) + " of " + d.kind.String() + " `" + d.name + "`")
	if d.kind == periwinkle.DeclarationEnum && member.typeName != "" {
		builder.WriteString(" (" + member.typeName + ")")
	}
	return builder.String()
}

// parseSchemaForSymbols parses the checked text and caches its declarations.
//
// A text that fails to parse keeps the previous symbols, so the outline and hovers still
// work while the user is typing.
//
// Takes check (schemaCheck) which holds the document and the text to parse.
// Takes imports (*schemaImportContext) which resolves imports, or is nil so that any
// import is reported as unresolved.
func (s *Server) parseSchemaForSymbols(ctx context.Context, check schemaCheck, imports *schemaImportContext) {
	ctx, l := logger_domain.From(ctx, log)
	path := check.uri.Filename()
	options := schemagen_domain.ParseOptions(s.schemas.parseLimits, imports.schemaLoader())
	parsed, err := goroutine.SafeCall1(ctx, "lsp.parseSchemaForSymbols", func() (*periwinkle.Schema, error) {
		return periwinkle.ParseNamedContext(ctx, path, check.content, options...)
	})
	if err != nil {
		l.Trace(ctx, "Schema symbols kept from the last text that parsed",
			logger_domain.String(keyURI, path), logger_domain.Error(err))
		return
	}
	table := newSchemaSymbolTable(parsed.Declarations(), path, check.content, imports.diagnosticSources())
	s.schemas.storeParsed(check.uri, check.generation, parsed, table)
}

// schemaDocumentSymbols lists the declarations of an open schema document.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
//
// Returns []any which holds hierarchical document symbols, or is empty when the document
// has never parsed.
func (s *Server) schemaDocumentSymbols(uri protocol.DocumentURI) []any {
	table, _, _ := s.schemas.symbols(uri)
	return table.documentSymbols()
}

// schemaHover describes the declaration or member under the cursor.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
// Takes position (protocol.Position) which is the cursor.
//
// Returns *protocol.Hover which describes the identifier, or nil when it names nothing
// known.
func (s *Server) schemaHover(uri protocol.DocumentURI, position protocol.Position) *protocol.Hover {
	table, content, found := s.schemas.symbols(uri)
	if !found || table == nil {
		return nil
	}
	qualifier, name, identifierRange, ok := schemaIdentifierAt(content, position)
	if !ok {
		return nil
	}
	var text string
	if declaration, member := table.memberAt(name, identifierRange.Start); qualifier == "" && member != nil {
		text = declaration.memberHoverText(member)
	} else if declaration := table.lookup(qualifier, name, content); declaration != nil {
		text = declaration.hoverText()
	} else {
		return nil
	}
	return &protocol.Hover{
		Contents: protocol.MarkupContent{Kind: protocol.Markdown, Value: text},
		Range:    &identifierRange,
	}
}

// schemaDefinition finds the declaration a type name under the cursor refers to.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
// Takes position (protocol.Position) which is the cursor.
//
// Returns []protocol.Location which holds the declaration name, in the document or in an
// imported file, or is nil when the identifier names no known declaration.
func (s *Server) schemaDefinition(uri protocol.DocumentURI, position protocol.Position) []protocol.Location {
	table, content, found := s.schemas.symbols(uri)
	if !found || table == nil {
		return nil
	}
	qualifier, name, _, ok := schemaIdentifierAt(content, position)
	if !ok {
		return nil
	}
	declaration := table.lookup(qualifier, name, content)
	if declaration == nil {
		return nil
	}
	if declaration.file != "" {
		return []protocol.Location{{URI: documentURIForPath(declaration.file), Range: declaration.selection}}
	}
	return []protocol.Location{{URI: uri, Range: declaration.selection}}
}

// newSchemaSymbolTable converts parsed declarations into LSP symbols.
//
// Declarations of the document are positioned in its text. Declarations of imported files
// are positioned in their text when it is known and are kept apart, so the outline lists
// only the document's own declarations.
//
// Takes declarations ([]periwinkle.DeclarationInfo) which come from the parsed schema.
// Takes path (string) which is the file name the text was parsed under.
// Takes content ([]byte) which is the parsed text.
// Takes sources (schemaDiagnosticSources) which holds the imported files and the schemas
// directory.
//
// Returns *schemaSymbolTable which holds the declarations.
func newSchemaSymbolTable(
	declarations []periwinkle.DeclarationInfo,
	path string,
	content []byte,
	sources schemaDiagnosticSources,
) *schemaSymbolTable {
	text := newSchemaText(content)
	importedTexts := make(map[string]schemaText, len(sources.files))
	table := &schemaSymbolTable{
		byName:         make(map[string]int, len(declarations)),
		importedByName: make(map[string]int),
		declarations:   make([]schemaDeclarationSymbol, 0, len(declarations)),
		imported:       nil,
	}
	for index := range declarations {
		info := &declarations[index]
		if info.Position.Line <= 0 {
			continue
		}
		if info.Position.File == path {
			if _, duplicate := table.byName[info.Name]; !duplicate {
				table.byName[info.Name] = len(table.declarations)
			}
			table.declarations = append(table.declarations, newSchemaDeclarationSymbol(text, info))
			continue
		}
		importPath := cleanImportPath(info.Position.File)
		importedContent, known := sources.files[importPath]
		if !known || sources.schemasRoot == "" {
			continue
		}
		importedText, indexed := importedTexts[importPath]
		if !indexed {
			importedText = newSchemaText(importedContent)
			importedTexts[importPath] = importedText
		}
		symbol := newSchemaDeclarationSymbol(importedText, info)
		symbol.importPath = importPath
		symbol.file = filepath.Join(sources.schemasRoot, filepath.FromSlash(importPath))
		if _, duplicate := table.importedByName[info.Name]; !duplicate {
			table.importedByName[info.Name] = len(table.imported)
		}
		table.imported = append(table.imported, symbol)
	}
	return table
}

// newSchemaDeclarationSymbol converts one declaration and its members.
//
// Takes text (schemaText) which indexes the parsed text.
// Takes info (*periwinkle.DeclarationInfo) which is the declaration.
//
// Returns schemaDeclarationSymbol which holds LSP ranges that contain each other.
func newSchemaDeclarationSymbol(text schemaText, info *periwinkle.DeclarationInfo) schemaDeclarationSymbol {
	startOffset := text.offsetOf(info.Position.Line, info.Position.Column)
	nameStart, nameEnd := findSchemaDeclarationName(text.content, startOffset, info.Name)
	endOffset := max(findSchemaDeclarationEnd(text.content, nameEnd), nameEnd)
	members := make([]schemaMemberSymbol, 0, len(info.Members))
	for _, member := range info.Members {
		if member.Position.Line <= 0 {
			continue
		}
		memberStart := text.offsetOf(member.Position.Line, member.Position.Column)
		memberEnd := min(memberStart+len(member.Name), len(text.content))
		endOffset = max(endOffset, memberEnd)
		members = append(members, schemaMemberSymbol{
			name:     member.Name,
			typeName: member.TypeName,
			selection: protocol.Range{
				Start: text.positionAt(memberStart),
				End:   text.positionAt(memberEnd),
			},
		})
	}
	return schemaDeclarationSymbol{
		name:       info.Name,
		importPath: "",
		file:       "",
		members:    members,
		fullRange: protocol.Range{
			Start: text.positionAt(min(startOffset, nameStart)),
			End:   text.positionAt(endOffset),
		},
		selection: protocol.Range{
			Start: text.positionAt(nameStart),
			End:   text.positionAt(nameEnd),
		},
		kind:   info.Kind,
		isRoot: info.IsRoot,
	}
}

// findSchemaDeclarationName locates a name after the type keyword.
//
// Both offsets equal start when the name is missing.
//
// Takes content ([]byte) which is the schema text.
// Takes start (int) which is where the declaration starts, including attributes.
// Takes name (string) which is the declared name.
//
// Returns nameStart (int) which is the byte offset of the first name character.
// Returns nameEnd (int) which is the byte offset just after the name.
func findSchemaDeclarationName(content []byte, start int, name string) (nameStart, nameEnd int) {
	nameStart, nameEnd = start, start
	scanSchemaCode(content, start, func(offset int) bool {
		if content[offset] == '{' {
			return false
		}
		if !isSchemaKeywordAt(content, offset, schemaTypeKeyword) {
			return true
		}
		candidate := skipSchemaBytes(content, offset+len(schemaTypeKeyword), isSchemaSpace)
		if isSchemaKeywordAt(content, candidate, name) {
			nameStart, nameEnd = candidate, candidate+len(name)
		}
		return false
	})
	return nameStart, nameEnd
}

// findSchemaDeclarationEnd finds the end of the brace block after a declaration name.
//
// Takes content ([]byte) which is the schema text.
// Takes start (int) which is where the declaration name ends.
//
// Returns int which is just after the closing brace, or -1 when there is none.
func findSchemaDeclarationEnd(content []byte, start int) int {
	depth := 0
	end := -1
	scanSchemaCode(content, start, func(offset int) bool {
		switch content[offset] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				end = offset + 1
				return false
			}
		}
		return true
	})
	return end
}

// scanSchemaCode calls visit for each byte outside comments and string literals.
//
// Takes content ([]byte) which is the schema text.
// Takes start (int) which is where scanning begins.
// Takes visit (func(offset int) bool) which returns false to stop scanning.
func scanSchemaCode(content []byte, start int, visit func(offset int) bool) {
	for offset := max(start, 0); offset < len(content); offset++ {
		switch {
		case bytes.HasPrefix(content[offset:], []byte("//")):
			newline := bytes.IndexByte(content[offset:], '\n')
			if newline < 0 {
				return
			}
			offset += newline
		case content[offset] == '"':
			offset = skipSchemaString(content, offset)
		default:
			if !visit(offset) {
				return
			}
		}
	}
}

// skipSchemaString finds the closing quote of a string literal.
//
// Takes content ([]byte) which is the schema text.
// Takes start (int) which is the offset of the opening quote.
//
// Returns int which is the offset of the closing quote, or of the end of the line or text
// when the literal is not closed.
func skipSchemaString(content []byte, start int) int {
	for offset := start + 1; offset < len(content); offset++ {
		switch content[offset] {
		case '\\':
			offset++
		case '"', '\n':
			return offset
		}
	}
	return len(content)
}

// skipSchemaBytes skips the bytes that match a class, such as white space.
//
// Takes content ([]byte) which is the schema text.
// Takes offset (int) which is where to start.
// Takes skip (func(byte) bool) which reports whether a byte is skipped.
//
// Returns int which is the first offset whose byte is not skipped.
func skipSchemaBytes(content []byte, offset int, skip func(byte) bool) int {
	for offset < len(content) && skip(content[offset]) {
		offset++
	}
	return offset
}

// isSchemaKeywordAt reports whether a whole identifier equal to word starts at offset.
//
// Takes content ([]byte) which is the schema text.
// Takes offset (int) which is where the identifier would start.
// Takes word (string) which is the identifier to match.
//
// Returns bool which is true when word appears there with no identifier bytes around it.
func isSchemaKeywordAt(content []byte, offset int, word string) bool {
	if word == "" || offset < 0 || offset > len(content) || !bytes.HasPrefix(content[offset:], []byte(word)) {
		return false
	}
	if offset > 0 && isSchemaIdentifierByte(content[offset-1]) {
		return false
	}
	end := offset + len(word)
	return end == len(content) || !isSchemaIdentifierByte(content[end])
}

// schemaIdentifierAt finds the identifier at or immediately before the cursor.
//
// Takes content ([]byte) which is the current text of the document.
// Takes position (protocol.Position) which is the cursor.
//
// Returns qualifier (string) which is the import alias before a dot, or empty.
// Returns name (string) which is the identifier.
// Returns identifierRange (protocol.Range) which covers the name without its qualifier.
// Returns ok (bool) which is false for a missing name or a dot without a qualifier.
func schemaIdentifierAt(content []byte, position protocol.Position) (qualifier, name string, identifierRange protocol.Range, ok bool) {
	text := newSchemaText(content)
	cursor, found := text.offsetAtPosition(position)
	if !found {
		return "", "", protocol.Range{}, false
	}
	start, end := cursor, cursor
	for start > 0 && isSchemaIdentifierByte(content[start-1]) {
		start--
	}
	for end < len(content) && isSchemaIdentifierByte(content[end]) {
		end++
	}
	if start == end {
		return "", "", protocol.Range{}, false
	}
	if start > 0 && content[start-1] == '.' {
		qualifierStart := start - 1
		for qualifierStart > 0 && isSchemaIdentifierByte(content[qualifierStart-1]) {
			qualifierStart--
		}
		qualifier = string(content[qualifierStart : start-1])
		if qualifier == "" {
			return "", "", protocol.Range{}, false
		}
	}
	identifierRange = protocol.Range{Start: text.positionAt(start), End: text.positionAt(end)}
	return qualifier, string(content[start:end]), identifierRange, true
}

// schemaDeclarationSymbolKind maps a declaration kind to an LSP symbol kind.
//
// Takes kind (periwinkle.DeclarationKind) which classifies the declaration.
//
// Returns protocol.SymbolKind which is the matching symbol kind, or Object for an unknown
// kind.
func schemaDeclarationSymbolKind(kind periwinkle.DeclarationKind) protocol.SymbolKind {
	if int(kind) < len(schemaDeclarationSymbolKinds) {
		return schemaDeclarationSymbolKinds[kind]
	}
	return protocol.SymbolKindObject
}

// schemaMemberSymbolKind maps a declaration kind to the LSP symbol kind of its members.
//
// Takes kind (periwinkle.DeclarationKind) which classifies the owning declaration.
//
// Returns protocol.SymbolKind which is the matching symbol kind, or Field for an unknown
// kind.
func schemaMemberSymbolKind(kind periwinkle.DeclarationKind) protocol.SymbolKind {
	if int(kind) < len(schemaMemberSymbolKinds) {
		return schemaMemberSymbolKinds[kind]
	}
	return protocol.SymbolKindField
}

// schemaMemberNoun names the members of a declaration kind.
//
// Takes kind (periwinkle.DeclarationKind) which classifies the owning declaration.
//
// Returns string which is the noun, or "member" for an unknown kind.
func schemaMemberNoun(kind periwinkle.DeclarationKind) string {
	if int(kind) < len(schemaMemberNouns) {
		return schemaMemberNouns[kind]
	}
	return "member"
}

// isSchemaIdentifierByte reports whether a byte can appear in a schema identifier.
//
// Takes character (byte) which is the byte to classify.
//
// Returns bool which is true for ASCII letters, digits and underscores.
func isSchemaIdentifierByte(character byte) bool {
	return character == '_' ||
		(character >= 'a' && character <= 'z') ||
		(character >= 'A' && character <= 'Z') ||
		(character >= '0' && character <= '9')
}

// isSchemaSpace reports whether a byte is white space between schema tokens.
//
// Takes character (byte) which is the byte to classify.
//
// Returns bool which is true for spaces, tabs and line breaks.
func isSchemaSpace(character byte) bool {
	return character == ' ' || character == '\t' || character == '\n' || character == '\r'
}

// isSchemaLineSpace reports whether a byte is white space within one line.
//
// Takes character (byte) which is the byte to classify.
//
// Returns bool which is true for spaces and tabs.
func isSchemaLineSpace(character byte) bool {
	return character == ' ' || character == '\t'
}
