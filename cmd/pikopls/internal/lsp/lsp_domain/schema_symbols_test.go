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
	"fmt"
	"strings"
	"testing"

	protocol "github.com/politepixels/golang-language-server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.lsp.dev/uri"
	"piko.sh/periwinkle"

	"piko.sh/piko/internal/schemagen/schemagen_dto"
)

const (
	schemaSymbolsSample = "package shop\n" +
		"\n" +
		"schema shop\n" +
		"\n" +
		"// 😀 Colour values\n" +
		"type Colour enum uint8 {\n" +
		"\tRED   = 0\n" +
		"\tGREEN = 1 // é 😀\n" +
		"}\n" +
		"\n" +
		"type Point struct {\n" +
		"\tX int32\n" +
		"\tY int32\n" +
		"}\n" +
		"\n" +
		"type Shape union {\n" +
		"\tEmpty       = 0\n" +
		"\tAt    Point = 1\n" +
		"}\n" +
		"\n" +
		"@root\n" +
		"type Order record {\n" +
		"\tID     uint64\n" +
		"\tTint   Colour\n" +
		"\tWhere  Shape\n" +
		"\tPoints []Point\n" +
		"}\n"
)

func newSchemaSymbolsServer(t *testing.T, content string) (*Server, protocol.DocumentURI) {
	t.Helper()
	documents := newSchemaDocuments(SchemaDocumentLimits{})
	server := &Server{schemas: documents}
	documentURI := uri.File("/project/schemas/shop.pwk")
	check, open, err := documents.update(schemaUpdate{uri: documentURI, content: []byte(content), version: 1})
	require.NoError(t, err)
	require.True(t, open)
	server.parseSchemaForSymbols(t.Context(), check, nil)
	return server, documentURI
}

func schemaRange(startLine, startCharacter, endLine, endCharacter uint32) protocol.Range {
	return protocol.Range{
		Start: protocol.Position{Line: startLine, Character: startCharacter},
		End:   protocol.Position{Line: endLine, Character: endCharacter},
	}
}

func rangeContains(outer, inner protocol.Range) bool {
	before := func(first, second protocol.Position) bool {
		return first.Line < second.Line || (first.Line == second.Line && first.Character <= second.Character)
	}
	return before(outer.Start, inner.Start) && before(inner.End, outer.End)
}

func requireDocumentSymbols(t *testing.T, raw []any) []protocol.DocumentSymbol {
	t.Helper()
	symbols := make([]protocol.DocumentSymbol, 0, len(raw))
	for _, entry := range raw {
		symbol, ok := entry.(protocol.DocumentSymbol)
		require.True(t, ok, "%T", entry)
		symbols = append(symbols, symbol)
	}
	return symbols
}

func TestSchemaDocumentSymbols_ListsDeclarationsWithMembers(t *testing.T) {
	t.Parallel()
	server, documentURI := newSchemaSymbolsServer(t, schemaSymbolsSample)

	symbols := requireDocumentSymbols(t, server.schemaDocumentSymbols(documentURI))
	require.Len(t, symbols, 4)

	colour := symbols[0]
	assert.Equal(t, "Colour", colour.Name)
	assert.Equal(t, protocol.SymbolKindEnum, colour.Kind)
	assert.Equal(t, "enum", colour.Detail)
	assert.Equal(t, schemaRange(5, 5, 5, 11), colour.SelectionRange)
	assert.Equal(t, schemaRange(5, 0, 8, 1), colour.Range)
	require.Len(t, colour.Children, 2)
	assert.Equal(t, "RED", colour.Children[0].Name)
	assert.Equal(t, "uint8", colour.Children[0].Detail)
	assert.Equal(t, protocol.SymbolKindEnumMember, colour.Children[0].Kind)
	assert.Equal(t, schemaRange(7, 1, 7, 6), colour.Children[1].SelectionRange)

	assert.Equal(t, protocol.SymbolKindStruct, symbols[1].Kind)
	assert.Equal(t, protocol.SymbolKindField, symbols[1].Children[0].Kind)
	assert.Equal(t, protocol.SymbolKindInterface, symbols[2].Kind)
	assert.Equal(t, protocol.SymbolKindEnumMember, symbols[2].Children[1].Kind)
	assert.Equal(t, "Point", symbols[2].Children[1].Detail)

	order := symbols[3]
	assert.Equal(t, protocol.SymbolKindClass, order.Kind)
	assert.Equal(t, "@root record", order.Detail)
	assert.Equal(t, schemaRange(20, 0, 26, 1), order.Range)
	assert.Equal(t, schemaRange(21, 5, 21, 10), order.SelectionRange)
	require.Len(t, order.Children, 4)
	assert.Equal(t, schemaRange(22, 1, 22, 3), order.Children[0].SelectionRange)
	assert.Equal(t, "[]Point", order.Children[3].Detail)

	for _, symbol := range symbols {
		assert.True(t, rangeContains(symbol.Range, symbol.SelectionRange), symbol.Name)
		for _, child := range symbol.Children {
			assert.True(t, rangeContains(symbol.Range, child.Range), child.Name)
			assert.True(t, rangeContains(child.Range, child.SelectionRange), child.Name)
		}
	}
}

func TestSchemaDocumentSymbols_EmptyWithoutAParse(t *testing.T) {
	t.Parallel()
	server, documentURI := newSchemaSymbolsServer(t, "package shop\ntype {")

	assert.Empty(t, server.schemaDocumentSymbols(documentURI))
	assert.Empty(t, server.schemaDocumentSymbols(uri.File("/project/schemas/closed.pwk")))
	assert.Nil(t, server.schemaHover(documentURI, protocol.Position{Line: 1, Character: 1}))
	assert.Nil(t, server.schemaDefinition(documentURI, protocol.Position{Line: 1, Character: 1}))
}

func TestSchemaHover(t *testing.T) {
	t.Parallel()
	server, documentURI := newSchemaSymbolsServer(t, schemaSymbolsSample)

	testCases := []struct {
		name      string
		contains  []string
		wantRange protocol.Range
		position  protocol.Position
	}{
		{
			name:      "type reference",
			position:  protocol.Position{Line: 23, Character: 9},
			contains:  []string{"type Colour enum uint8 {", "\tRED\n", "\tGREEN\n"},
			wantRange: schemaRange(23, 8, 23, 14),
		},
		{
			name:      "root declaration name",
			position:  protocol.Position{Line: 21, Character: 10},
			contains:  []string{"@root\ntype Order record {", "\tPoints []Point\n"},
			wantRange: schemaRange(21, 5, 21, 10),
		},
		{
			name:      "record field",
			position:  protocol.Position{Line: 23, Character: 2},
			contains:  []string{"Tint Colour", "field of record `Order`"},
			wantRange: schemaRange(23, 1, 23, 5),
		},
		{
			name:      "enum value",
			position:  protocol.Position{Line: 6, Character: 1},
			contains:  []string{"```pwk\nRED\n```", "value of enum `Colour` (uint8)"},
			wantRange: schemaRange(6, 1, 6, 4),
		},
		{
			name:      "union variant",
			position:  protocol.Position{Line: 17, Character: 2},
			contains:  []string{"At Point", "variant of union `Shape`"},
			wantRange: schemaRange(17, 1, 17, 3),
		},
		{
			name:      "name after an emoji",
			position:  protocol.Position{Line: 4, Character: 7},
			contains:  []string{"type Colour enum uint8"},
			wantRange: schemaRange(4, 6, 4, 12),
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			hover := server.schemaHover(documentURI, testCase.position)
			require.NotNil(t, hover)
			assert.Equal(t, protocol.Markdown, hover.Contents.Kind)
			for _, fragment := range testCase.contains {
				assert.Contains(t, hover.Contents.Value, fragment)
			}
			require.NotNil(t, hover.Range)
			assert.Equal(t, testCase.wantRange, *hover.Range)
		})
	}

	assert.Nil(t, server.schemaHover(documentURI, protocol.Position{Line: 22, Character: 9}), "a built-in type has no declaration")
	assert.Nil(t, server.schemaHover(documentURI, protocol.Position{Line: 1, Character: 0}), "a blank line names nothing")
	assert.Nil(t, server.schemaHover(documentURI, protocol.Position{Line: 99, Character: 0}), "a line past the end names nothing")
}

func TestSchemaDefinition(t *testing.T) {
	t.Parallel()
	server, documentURI := newSchemaSymbolsServer(t, schemaSymbolsSample)

	locations := server.schemaDefinition(documentURI, protocol.Position{Line: 23, Character: 14})
	require.Len(t, locations, 1)
	assert.Equal(t, documentURI, locations[0].URI)
	assert.Equal(t, schemaRange(5, 5, 5, 11), locations[0].Range)

	locations = server.schemaDefinition(documentURI, protocol.Position{Line: 25, Character: 12})
	require.Len(t, locations, 1)
	assert.Equal(t, schemaRange(10, 5, 10, 10), locations[0].Range)

	assert.Nil(t, server.schemaDefinition(documentURI, protocol.Position{Line: 22, Character: 9}))
	assert.Nil(t, server.schemaDefinition(documentURI, protocol.Position{Line: 1, Character: 0}))
}

func TestSchemaSymbols_KeepTheLastParseUntilClosed(t *testing.T) {
	t.Parallel()
	server, documentURI := newSchemaSymbolsServer(t, schemaSymbolsSample)
	documents := server.schemas

	broken := strings.Replace(schemaSymbolsSample, "type Point struct {", "type Point struct", 1)
	check, open, err := documents.update(schemaUpdate{uri: documentURI, content: []byte(broken), version: 2})
	require.NoError(t, err)
	require.True(t, open)
	server.parseSchemaForSymbols(t.Context(), check, nil)

	assert.Len(t, server.schemaDocumentSymbols(documentURI), 4, "a text that fails to parse keeps the last symbols")
	assert.False(t, documents.storeParsed(documentURI, 1, nil, nil), "an older parse never replaces a newer one")
	assert.False(t, documents.storeParsed(uri.File("/project/schemas/closed.pwk"), 99, nil, nil))

	_, _, open = documents.remove(documentURI)
	require.True(t, open)
	assert.Empty(t, server.schemaDocumentSymbols(documentURI))
}

func TestSchemaSymbols_DroppedWhenTheTextIsRejected(t *testing.T) {
	t.Parallel()
	documents := newSchemaDocuments(SchemaDocumentLimits{MaxDocumentBytes: len(schemaSymbolsSample)})
	server := &Server{schemas: documents}
	documentURI := uri.File("/project/schemas/shop.pwk")
	check, _, err := documents.update(schemaUpdate{uri: documentURI, content: []byte(schemaSymbolsSample), version: 1})
	require.NoError(t, err)
	server.parseSchemaForSymbols(t.Context(), check, nil)
	require.Len(t, server.schemaDocumentSymbols(documentURI), 4)

	_, _, err = documents.update(schemaUpdate{uri: documentURI, content: []byte(schemaSymbolsSample + "\n"), version: 2})
	require.ErrorIs(t, err, errSchemaDocumentTooLarge)
	assert.Empty(t, server.schemaDocumentSymbols(documentURI))
	assert.False(t, documents.storeParsed(documentURI, 99, nil, nil))
}

func TestSchemaSymbols_ParseRespectsTheParseLimits(t *testing.T) {
	t.Parallel()
	documents := newSchemaDocuments(SchemaDocumentLimits{ParseLimits: &schemagen_dto.Limits{MaxDeclarations: 1}})
	server := &Server{schemas: documents}
	documentURI := uri.File("/project/schemas/shop.pwk")
	check, _, err := documents.update(schemaUpdate{uri: documentURI, content: []byte(schemaSymbolsSample), version: 1})
	require.NoError(t, err)

	server.parseSchemaForSymbols(t.Context(), check, nil)

	assert.Empty(t, server.schemaDocumentSymbols(documentURI))
}

func TestNewSchemaSymbolTable_SkipsOtherFilesAndUnknownPositions(t *testing.T) {
	t.Parallel()
	content := []byte("type A record {\n\tX uint8\n}\n")
	table := newSchemaSymbolTable([]periwinkle.DeclarationInfo{
		{Name: "A", Kind: periwinkle.DeclarationRecord, Position: periwinkle.Position{File: "a.pwk", Line: 1, Column: 1}, Members: []periwinkle.MemberInfo{
			{Name: "X", TypeName: "uint8", Position: periwinkle.Position{File: "a.pwk", Line: 2, Column: 2}},
			{Name: "Lost", TypeName: "uint8"},
		}},
		{Name: "A", Kind: periwinkle.DeclarationRecord, Position: periwinkle.Position{File: "a.pwk", Line: 3, Column: 1}},
		{Name: "Imported", Kind: periwinkle.DeclarationStruct, Position: periwinkle.Position{File: "common.pwk", Line: 1, Column: 1}},
		{Name: "Unknown", Kind: periwinkle.DeclarationStruct, Position: periwinkle.Position{File: "a.pwk"}},
	}, "a.pwk", content, schemaDiagnosticSources{})

	require.Len(t, table.declarations, 2)
	require.Len(t, table.declarations[0].members, 1)
	assert.Equal(t, 0, table.byName["A"], "the first of two equal names wins")
	assert.Nil(t, table.declaration("Imported"))
	assert.Equal(t, schemaRange(2, 0, 2, 0), table.declarations[1].selection, "a missing name falls back to the start")
}

func TestSchemaSymbolTable_NilIsEmpty(t *testing.T) {
	t.Parallel()
	var table *schemaSymbolTable

	assert.Empty(t, table.documentSymbols())
	assert.Nil(t, table.declaration("A"))
	declaration, member := table.memberAt("A", protocol.Position{})
	assert.Nil(t, declaration)
	assert.Nil(t, member)
}

func TestSchemaDeclarationSymbol_HoverTextCapsMembers(t *testing.T) {
	t.Parallel()
	declaration := schemaDeclarationSymbol{name: "Big", kind: periwinkle.DeclarationStruct}
	for index := range maxSchemaHoverMembers + 5 {
		declaration.members = append(declaration.members, schemaMemberSymbol{name: fmt.Sprintf("F%d", index), typeName: "int8"})
	}

	text := declaration.hoverText()

	assert.Contains(t, text, "\tF0 int8\n")
	assert.Contains(t, text, "\t// ...\n")
	assert.NotContains(t, text, fmt.Sprintf("F%d ", maxSchemaHoverMembers))
}

func TestSchemaSymbolKinds_UnknownKindsFallBack(t *testing.T) {
	t.Parallel()
	unknown := periwinkle.DeclarationKind(200)

	assert.Equal(t, protocol.SymbolKindObject, schemaDeclarationSymbolKind(unknown))
	assert.Equal(t, protocol.SymbolKindField, schemaMemberSymbolKind(unknown))
	assert.Equal(t, "member", schemaMemberNoun(unknown))
}

func TestFindSchemaDeclarationName_SkipsCommentsAndStrings(t *testing.T) {
	t.Parallel()
	content := []byte("@doc(\"type Foo {\") // type Foo {\ntype Foo record {\n}\n")

	start, end := findSchemaDeclarationName(content, 0, "Foo")

	assert.Equal(t, "Foo", string(content[start:end]))
	assert.Equal(t, uint32(1), newSchemaText(content).positionAt(start).Line)

	start, end = findSchemaDeclarationName([]byte("type Other record {}"), 0, "Foo")
	assert.Equal(t, 0, start)
	assert.Equal(t, 0, end)
	start, end = findSchemaDeclarationName([]byte("@a\n// only a comment"), 0, "Foo")
	assert.Equal(t, 0, start)
	assert.Equal(t, 0, end)
}

func TestFindSchemaDeclarationEnd(t *testing.T) {
	t.Parallel()
	content := "type A record { \"}\" // }\n\tB struct { C uint8 }\n}\nrest"

	assert.Equal(t, strings.Index(content, "\nrest"), findSchemaDeclarationEnd([]byte(content), 0))
	assert.Equal(t, -1, findSchemaDeclarationEnd([]byte("type A record { \"unclosed"), 0))
	assert.Equal(t, -1, findSchemaDeclarationEnd([]byte("type A record { \"esc\\\"aped\"\n"), 0))
}

func TestSchemaIdentifierAt(t *testing.T) {
	t.Parallel()
	content := []byte("\tA audit.Event\n😀 Name .Lone")

	testCases := []struct {
		name          string
		wantQualifier string
		want          string
		wantRange     protocol.Range
		position      protocol.Position
		found         bool
	}{
		{name: "start of a name", position: protocol.Position{Line: 0, Character: 1}, want: "A", wantRange: schemaRange(0, 1, 0, 2), found: true},
		{name: "end of a name", position: protocol.Position{Line: 0, Character: 2}, want: "A", wantRange: schemaRange(0, 1, 0, 2), found: true},
		{name: "qualifier", position: protocol.Position{Line: 0, Character: 4}, want: "audit", wantRange: schemaRange(0, 3, 0, 8), found: true},
		{name: "qualified name", position: protocol.Position{Line: 0, Character: 10}, wantQualifier: "audit", want: "Event", wantRange: schemaRange(0, 9, 0, 14), found: true},
		{name: "dot without a qualifier", position: protocol.Position{Line: 1, Character: 10}, found: false},
		{name: "white space", position: protocol.Position{Line: 0, Character: 0}, found: false},
		{name: "after an emoji", position: protocol.Position{Line: 1, Character: 4}, want: "Name", wantRange: schemaRange(1, 3, 1, 7), found: true},
		{name: "past the end", position: protocol.Position{Line: 2, Character: 0}, found: false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			qualifier, name, identifierRange, found := schemaIdentifierAt(content, testCase.position)
			assert.Equal(t, testCase.found, found)
			assert.Equal(t, testCase.wantQualifier, qualifier)
			assert.Equal(t, testCase.want, name)
			if found {
				assert.Equal(t, testCase.wantRange, identifierRange)
			}
		})
	}
}

func TestIsSchemaKeywordAt(t *testing.T) {
	t.Parallel()
	content := []byte("xtype type typex")

	assert.False(t, isSchemaKeywordAt(content, 1, "type"))
	assert.True(t, isSchemaKeywordAt(content, 6, "type"))
	assert.False(t, isSchemaKeywordAt(content, 11, "type"))
	assert.False(t, isSchemaKeywordAt(content, 6, ""))
	assert.False(t, isSchemaKeywordAt(content, -1, "type"))
	assert.False(t, isSchemaKeywordAt(content, 99, "type"))
}

func TestSchemaHandlers_RouteSchemaDocuments(t *testing.T) {
	t.Parallel()
	server, documentURI := newSchemaSymbolsServer(t, schemaSymbolsSample)
	document := protocol.TextDocumentIdentifier{URI: documentURI}
	position := protocol.Position{Line: 23, Character: 9}

	symbols, err := server.DocumentSymbol(t.Context(), &protocol.DocumentSymbolParams{TextDocument: document})
	require.NoError(t, err)
	assert.Len(t, symbols, 4)

	hover, err := server.Hover(t.Context(), &protocol.HoverParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{TextDocument: document, Position: position},
	})
	require.NoError(t, err)
	require.NotNil(t, hover)
	assert.Contains(t, hover.Contents.Value, "type Colour enum")

	locations, err := server.Definition(t.Context(), &protocol.DefinitionParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{TextDocument: document, Position: position},
	})
	require.NoError(t, err)
	require.Len(t, locations, 1)
	assert.Equal(t, schemaRange(5, 5, 5, 11), locations[0].Range)
}
