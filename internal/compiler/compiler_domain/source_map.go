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

package compiler_domain

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	parsejs "github.com/tdewolff/parse/v2/js"

	"piko.sh/json"
	"piko.sh/piko/internal/esbuild/js_ast"
	"piko.sh/piko/internal/sourcemapenc"
)

const (
	// sourceMarker starts every position marker the diagnostic printer writes. It holds
	// a NUL byte, which the real printer never writes for user code that does not hold
	// one, so markers cannot be mistaken for code.
	sourceMarker = "\x00piko.source."

	// markerEnd ends every position marker.
	markerEnd = "\x00"

	// markerOpen is the direction letter of a marker written before a node.
	markerOpen = '+'

	// markerClose is the direction letter of a marker written after a node.
	markerClose = '-'

	// componentMapPrecision says how precise a component's map is.
	componentMapPrecision = "statement-and-function-start"

	// leadingWhitespace holds the characters an indenter may write before the first
	// token of a statement.
	leadingWhitespace = " \t\r\n"
)

var (
	// errInvalidMarker is returned when the diagnostic printer's output holds a
	// malformed position marker.
	errInvalidMarker = errors.New("invalid diagnostic marker")

	// stmtType is the type of an esbuild statement.
	stmtType = reflect.TypeFor[js_ast.Stmt]()

	// exprType is the type of an esbuild expression.
	exprType = reflect.TypeFor[js_ast.Expr]()

	// printedStmtType is the interface type of a printable statement.
	printedStmtType = reflect.TypeFor[parsejs.IStmt]()

	// printedExprType is the interface type of a printable expression.
	printedExprType = reflect.TypeFor[parsejs.IExpr]()

	// scopeType is the type of a scope, whose links are cyclic and never printed.
	scopeType = reflect.TypeFor[parsejs.Scope]()

	// varType is the type of a variable, whose links are cyclic and never printed.
	varType = reflect.TypeFor[parsejs.Var]()
)

// mapMark is a position in the printed script and the source offset it comes from.
type mapMark struct {
	// offset is the byte offset in the printed script.
	offset int

	// origin is the byte offset in the original source, or -1 for generated code.
	origin int
}

// mappedStatement wraps a statement so that printing it also writes position markers
// around it.
type mappedStatement struct {
	parsejs.IStmt

	// id is the index of the statement's origin.
	id int
}

// mappedFunction wraps a function expression so that printing it also writes position
// markers around it.
type mappedFunction struct {
	parsejs.IExpr

	// id is the index of the function's origin.
	id int
}

// valueWalker walks a graph of values by reflection, visiting each pointer once.
type valueWalker struct {
	// seen holds the pointers already walked.
	seen map[uintptr]bool

	// before is called on each value before its children, or is nil.
	before func(reflect.Value)

	// after is called on each non-nil interface value after its children, or is nil.
	after func(reflect.Value)

	// skipStruct reports whether a struct type's fields are left out, or is nil.
	skipStruct func(reflect.Type) bool
}

// JS prints the statement between its position markers.
//
// Takes w (io.Writer) which receives the output.
func (s mappedStatement) JS(w io.Writer) {
	writeMarker(w, s.id, markerOpen)
	s.IStmt.JS(w)
	writeMarker(w, s.id, markerClose)
}

// JS prints the function between its position markers.
//
// Takes w (io.Writer) which receives the output.
func (s mappedFunction) JS(w io.Writer) {
	writeMarker(w, s.id, markerOpen)
	s.IExpr.JS(w)
	writeMarker(w, s.id, markerClose)
}

// walk visits value and everything it reaches.
//
// Takes value (reflect.Value) which is where the walk starts.
func (w *valueWalker) walk(value reflect.Value) {
	if !value.IsValid() || !value.CanInterface() {
		return
	}
	if w.before != nil {
		w.before(value)
	}
	switch value.Kind() {
	case reflect.Interface:
		w.walkInterface(value)
	case reflect.Pointer:
		if value.IsNil() || w.seen[value.Pointer()] {
			return
		}
		w.seen[value.Pointer()] = true
		w.walk(value.Elem())
	case reflect.Struct:
		w.walkStruct(value)
	case reflect.Slice:
		for index := range value.Len() {
			w.walk(value.Index(index))
		}
	default:
	}
}

// walkInterface walks the value an interface holds, then calls after on the interface.
//
// Takes value (reflect.Value) which is an interface value.
func (w *valueWalker) walkInterface(value reflect.Value) {
	if value.IsNil() {
		return
	}
	w.walk(value.Elem())
	if w.after != nil {
		w.after(value)
	}
}

// walkStruct walks the fields of a struct unless its type is skipped.
//
// Takes value (reflect.Value) which is a struct value.
func (w *valueWalker) walkStruct(value reflect.Value) {
	if w.skipStruct != nil && w.skipStruct(value.Type()) {
		return
	}
	for _, field := range value.Fields() {
		w.walk(field)
	}
}

// rememberSource records that a converted node came from an original node, so the
// diagnostic printer can place it in the source. It does nothing when source-map
// capture is off for the conversion.
//
// Takes printed (any) which is the converted node.
// Takes original (any) which is the esbuild node it came from.
func (c *ASTConverter) rememberSource(printed, original any) {
	if printed == nil || !c.capturingOrigins() || !reflect.TypeOf(printed).Comparable() {
		return
	}
	offset, ok := c.registry.sourceOrigins[original]
	if !ok {
		offset = -1
	}
	c.registry.printedOrigins[printed] = offset
}

// capturingOrigins reports whether this conversion records where its nodes came from,
// which is only while source-map capture is on.
//
// Returns bool which is true when origins are recorded.
func (c *ASTConverter) capturingOrigins() bool {
	return c.registry != nil && c.registry.printedOrigins != nil
}

// withoutOriginCapture runs action with source-map capture turned off, so that a
// conversion whose tree is thrown away leaves no origins behind.
//
// Takes action (func()) which runs the conversion.
func (r *RegistryContext) withoutOriginCapture(action func()) {
	if r == nil || r.printedOrigins == nil {
		action()
		return
	}
	printed := r.printedOrigins
	r.printedOrigins = nil
	defer func() { r.printedOrigins = printed }()
	action()
}

// writeMarker writes one position marker.
//
// Takes w (io.Writer) which receives the marker.
// Takes id (int) which is the index of the node's origin.
// Takes direction (byte) which is markerOpen or markerClose.
func writeMarker(w io.Writer, id int, direction byte) {
	_, _ = fmt.Fprintf(w, "%s%d%c%s", sourceMarker, id, direction, markerEnd)
}

// collectSourceOrigins records the source offset of every statement and expression
// node of a parsed script, before the compiler changes the tree. Nodes the compiler
// makes later have no entry, so their default location of zero is never taken for the
// first character of user code.
//
// Takes tree (*js_ast.AST) which is the parsed script.
//
// Returns map[any]int which maps each node's data to its source offset.
func collectSourceOrigins(tree *js_ast.AST) map[any]int {
	origins := map[any]int{}
	walker := &valueWalker{
		seen:       map[uintptr]bool{},
		before:     func(value reflect.Value) { recordOrigin(origins, value) },
		after:      nil,
		skipStruct: nil,
	}
	walker.walk(reflect.ValueOf(tree))
	return origins
}

// recordOrigin records the source offset of value when it is a statement or an
// expression that is not one of esbuild's shared nodes.
//
// Takes origins (map[any]int) which collects the offsets.
// Takes value (reflect.Value) which is the value being walked.
func recordOrigin(origins map[any]int, value reflect.Value) {
	switch value.Type() {
	case stmtType:
		if statement, ok := reflect.TypeAssert[js_ast.Stmt](value); ok && statement.Data != nil && !isSharedNode(statement.Data) {
			origins[statement.Data] = int(statement.Loc.Start)
		}
	case exprType:
		if expression, ok := reflect.TypeAssert[js_ast.Expr](value); ok && expression.Data != nil && !isSharedNode(expression.Data) {
			origins[expression.Data] = int(expression.Loc.Start)
		}
	default:
	}
}

// isSharedNode reports whether data is one of esbuild's shared singleton nodes.
//
// Takes data (any) which is a node's data.
//
// Returns bool which is true for a shared node.
func isSharedNode(data any) bool {
	// A type switch over esbuild's shared singleton nodes rather than a map of them, so
	// nothing is allocated at package initialisation for a check only capture makes.
	switch node := data.(type) {
	case *js_ast.BMissing:
		return node == js_ast.BMissingShared
	case *js_ast.EMissing:
		return node == js_ast.EMissingShared
	case *js_ast.ENull:
		return node == js_ast.ENullShared
	case *js_ast.ESuper:
		return node == js_ast.ESuperShared
	case *js_ast.EThis:
		return node == js_ast.EThisShared
	case *js_ast.EUndefined:
		return node == js_ast.EUndefinedShared
	case *js_ast.SDebugger:
		return node == js_ast.SDebuggerShared
	case *js_ast.SEmpty:
		return node == js_ast.SEmptyShared
	case *js_ast.STypeScript:
		return node == js_ast.STypeScriptShared
	default:
		return false
	}
}

// markPrintedTree wraps the statements and functions of a converted tree so that
// printing it writes position markers. It runs after normalisation, and the markers
// pass through the printer's temporary buffers, so nested function positions survive.
// The marked output is never shipped or run: removing the markers must give the same
// bytes as the real printer, which stays authoritative.
//
// Takes tree (*parsejs.AST) which is the converted tree, changed in place.
// Takes origins (map[any]int) which maps converted nodes to source offsets.
//
// Returns []int which holds the source offset of each marker id, or -1.
func markPrintedTree(tree *parsejs.AST, origins map[any]int) []int {
	ids := []int{}
	walker := &valueWalker{
		seen:   map[uintptr]bool{},
		before: nil,
		after: func(value reflect.Value) {
			if value.CanSet() {
				ids = wrapPrintedNode(value, origins, ids)
			}
		},
		skipStruct: func(structType reflect.Type) bool {
			// Scope and variable links are cyclic semantic data, not printed children.
			return structType == scopeType || structType == varType
		},
	}
	walker.walk(reflect.ValueOf(tree))
	return ids
}

// wrapPrintedNode replaces a statement or function held in value with a wrapper that
// writes position markers.
//
// Takes value (reflect.Value) which is a settable interface value.
// Takes origins (map[any]int) which maps converted nodes to source offsets.
// Takes ids ([]int) which holds the origin of each marker id so far.
//
// Returns []int which is ids with the new marker's origin added.
func wrapPrintedNode(value reflect.Value, origins map[any]int, ids []int) []int {
	original := value.Interface()
	offset := -1
	if reflect.TypeOf(original).Comparable() {
		if found, ok := origins[original]; ok {
			offset = found
		}
	}
	switch value.Type() {
	case printedStmtType:
		statement, ok := reflect.TypeAssert[parsejs.IStmt](value)
		if !ok {
			return ids
		}
		switch statement.(type) {
		case *parsejs.VarDecl, *parsejs.BlockStmt, *parsejs.EmptyStmt:
			// The printer checks for these concrete types to add punctuation and
			// spacing, so they must not be wrapped.
			return ids
		}
		value.Set(reflect.ValueOf(mappedStatement{IStmt: statement, id: len(ids)}))
		return append(ids, offset)
	case printedExprType:
		expression, ok := reflect.TypeAssert[parsejs.IExpr](value)
		if !ok {
			return ids
		}
		switch expression.(type) {
		case *parsejs.FuncDecl, *parsejs.ArrowFunc:
			value.Set(reflect.ValueOf(mappedFunction{IExpr: expression, id: len(ids)}))
			return append(ids, offset)
		}
	}
	return ids
}

// stripSourceMarkers removes the position markers from the diagnostic printer's
// output and records where each one was.
//
// Takes marked (string) which is the output with markers.
// Takes origins ([]int) which holds the source offset of each marker id.
//
// Returns string which is the output without markers.
// Returns []mapMark which holds each marker's printed offset and source offset.
// Returns error which wraps errInvalidMarker when a marker is malformed.
func stripSourceMarkers(marked string, origins []int) (string, []mapMark, error) {
	var out strings.Builder
	out.Grow(len(marked))
	var marks []mapMark
	for {
		before, after, found := strings.Cut(marked, sourceMarker)
		out.WriteString(before)
		if !found {
			return out.String(), marks, nil
		}
		body, rest, closed := strings.Cut(after, markerEnd)
		if !closed || len(body) < 2 {
			return "", nil, fmt.Errorf("%w: unterminated marker", errInvalidMarker)
		}
		id, err := strconv.Atoi(body[:len(body)-1])
		if err != nil || id < 0 || id >= len(origins) {
			return "", nil, fmt.Errorf("%w: bad id %q", errInvalidMarker, body[:len(body)-1])
		}
		origin := -1
		switch body[len(body)-1] {
		case markerOpen:
			origin = origins[id]
		case markerClose:
		default:
			return "", nil, fmt.Errorf("%w: bad direction", errInvalidMarker)
		}
		marks = append(marks, mapMark{offset: out.Len(), origin: origin})
		marked = rest
	}
}

// componentSourceMap builds the source map of a component's printed script. Only
// positions that come from script nodes are mapped; synthetic render methods and
// template scaffolding stay generated. The map places statement and function starts
// and does not claim expression precision. It returns "" when source-map capture is
// off for the compile.
//
// Takes tree (*parsejs.AST) which is the converted tree that was printed.
// Takes printed (string) which is the printed script.
// Takes cc (*sfcCompilationContext) which holds the component's source.
//
// Returns string which is the encoded map, or "" when capture is off or the map
// cannot be encoded, in which case the compile records that no map was produced.
func componentSourceMap(tree *parsejs.AST, printed string, cc *sfcCompilationContext) string {
	if cc.registry == nil || cc.registry.sourceOrigins == nil || cc.rawSource == "" {
		return ""
	}
	document := sourcemapenc.NewDocument(cc.sourceFilename, cc.rawSource)
	document.Precision = componentMapPrecision
	document.Mappings, document.Unavailable = componentMappings(tree, printed, cc)
	if document.Unavailable != "" {
		document.Mappings = ""
	}
	encoded, err := json.MarshalString(document)
	if err != nil {
		return ""
	}
	return encoded
}

// componentMappings prints the tree again with position markers and encodes the
// mappings, or says why none can be made.
//
// Takes tree (*parsejs.AST) which is the converted tree that was printed.
// Takes printed (string) which is the printed script.
// Takes cc (*sfcCompilationContext) which holds the component's source.
//
// Returns mappings (string) which holds the encoded mappings.
// Returns unavailable (string) which says why there are none, or "".
func componentMappings(tree *parsejs.AST, printed string, cc *sfcCompilationContext) (mappings string, unavailable string) {
	if strings.Contains(printed, sourceMarker) {
		return "", "source marker collision"
	}
	ids := markPrintedTree(tree, cc.registry.printedOrigins)
	var builder strings.Builder
	for index, statement := range tree.List {
		if index > 0 {
			builder.WriteByte('\n')
		}
		statement.JS(&builder)
	}
	clean, marks, err := stripSourceMarkers(builder.String(), ids)
	if err != nil || clean != printed {
		return "", "diagnostic printer identity check failed"
	}
	script, ok := cc.sfcParseResult.JavaScriptScript()
	if !ok {
		return "", ""
	}
	base := runeLocationOffset(cc.rawSource, script.ContentLocation.Line, script.ContentLocation.Column)
	if base < 0 || base+len(cc.scriptCode) > len(cc.rawSource) || cc.rawSource[base:base+len(cc.scriptCode)] != cc.scriptCode {
		return "", "script source position mismatch"
	}
	prefix := ""
	if cc.astDump != "" {
		prefix = cc.astDump + "\n\n"
	}
	alignMarks(marks, printed, base, len(prefix))
	return encodeSourceMarks(prefix+printed, cc.rawSource, marks), ""
}

// alignMarks moves each mark of script code past the whitespace an indenter may write
// before a statement's first token, makes its origin an offset in the whole component
// file, and shifts every mark past the text printed before the script.
//
// Takes marks ([]mapMark) which are changed in place.
// Takes printed (string) which is the printed script.
// Takes base (int) which is where the script starts in the component file.
// Takes prefixLength (int) which is the length of the text printed before the script.
func alignMarks(marks []mapMark, printed string, base, prefixLength int) {
	for index := range marks {
		mark := &marks[index]
		if mark.origin >= 0 {
			for mark.offset < len(printed) && strings.IndexByte(leadingWhitespace, printed[mark.offset]) >= 0 {
				mark.offset++
			}
			mark.origin += base
		}
		mark.offset += prefixLength
	}
}

// runeLocationOffset finds the byte offset of a 1-based line and rune column, counting
// lines by "\n" as the component parser does.
//
// Takes source (string) which is the text.
// Takes line (int) which is the 1-based line.
// Takes column (int) which is the 1-based rune column.
//
// Returns int which is the byte offset, or -1 when the position is not in source.
func runeLocationOffset(source string, line, column int) int {
	currentLine, currentColumn := 1, 1
	for index, character := range source {
		if currentLine == line && currentColumn == column {
			return index
		}
		if character == '\n' {
			currentLine++
			currentColumn = 1
		} else {
			currentColumn++
		}
	}
	if currentLine == line && currentColumn == column {
		return len(source)
	}
	return -1
}

// encodeSourceMarks encodes marks as source map mappings. Each line index is built
// once, so the cost grows with the length of the texts and not with the square of the
// length of a line.
//
// Takes generated (string) which is the printed script.
// Takes original (string) which is the original source.
// Takes marks ([]mapMark) which holds the positions, sorted in place by offset.
//
// Returns string which is the encoded mappings.
func encodeSourceMarks(generated, original string, marks []mapMark) string {
	generatedLines, originalLines := sourcemapenc.NewLineIndex(generated), sourcemapenc.NewLineIndex(original)
	slices.SortStableFunc(marks, func(first, second mapMark) int { return cmp.Compare(first.offset, second.offset) })
	var out []byte
	lastLine, lastColumn, lastOriginalLine, lastOriginalColumn := 0, 0, 0, 0
	onLine := false
	for index, mark := range marks {
		if !usableMark(marks, index, generated, original) {
			continue
		}
		line, column := generatedLines.Position(mark.offset)
		for lastLine < line {
			out = append(out, ';')
			lastLine++
			lastColumn = 0
			onLine = false
		}
		if onLine {
			out = append(out, ',')
		}
		onLine = true
		out = sourcemapenc.AppendVLQ(out, column-lastColumn)
		lastColumn = column
		if mark.origin >= 0 {
			originalLine, originalColumn := originalLines.Position(mark.origin)
			out = sourcemapenc.AppendVLQ(out, 0)
			out = sourcemapenc.AppendVLQ(out, originalLine-lastOriginalLine)
			out = sourcemapenc.AppendVLQ(out, originalColumn-lastOriginalColumn)
			lastOriginalLine, lastOriginalColumn = originalLine, originalColumn
		}
	}
	return string(out)
}

// usableMark reports whether a mark can be encoded: it is the last mark at its offset,
// both of its positions are inside their texts, and it starts a character.
//
// Takes marks ([]mapMark) which holds the marks sorted by offset.
// Takes index (int) which is the mark to check.
// Takes generated (string) which is the printed script.
// Takes original (string) which is the original source.
//
// Returns bool which is true when the mark can be encoded.
func usableMark(marks []mapMark, index int, generated, original string) bool {
	mark := marks[index]
	if index+1 < len(marks) && marks[index+1].offset == mark.offset {
		return false
	}
	if mark.offset < 0 || mark.offset > len(generated) || mark.origin > len(original) {
		return false
	}
	return mark.offset == len(generated) || utf8.RuneStart(generated[mark.offset])
}
