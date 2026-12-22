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

// Package aottypes writes the type sidecar of a transpiled script for a native
// ahead-of-time compiler.
//
// A native build compiles each script ahead of time. When a function's TypeScript
// declares number or boolean parameters, the compiler can also build a typed variant
// that keeps those values unboxed. The sidecar passes these types on. They are hints
// only: a missing or wrong hint makes the code slower, never wrong.
//
// The sidecar is plain text with one entry per line. Positions are lines and UTF-16
// columns of the emitted script, counted from 1.
//
// A function entry has the form "fn START_LINE START_COLUMN END_LINE END_COLUMN KINDS".
// KINDS has one letter per parameter: n for number, i for i32 (a number branded as a
// 32-bit integer), b for boolean, and a for anything else.
//
// A field entry has the form "field NAME n". It names a class or interface member
// that the script declares as a number.
//
// A record entry has the form "type NAME FIELD:KIND ...". It describes an interface
// or object type alias the script declares. Each field's KIND is n for a number, v for
// anything else, @TYPE for another record of the script, or []@TYPE for an array of
// them. The compiler gives objects with these field names a fixed layout.
//
// A record parameter entry has the form "rec START_LINE START_COLUMN INDEX TYPE". It
// follows its function's entry, repeats that entry's start position, and says that the
// parameter at INDEX is annotated with the record TYPE.
package aottypes

import (
	"cmp"
	"errors"
	"fmt"
	"piko.sh/piko/aot"
	"regexp"
	"slices"
	"strings"
	"sync"

	"piko.sh/piko/internal/esbuild/ast"
	"piko.sh/piko/internal/esbuild/config"
	"piko.sh/piko/internal/esbuild/helpers"
	"piko.sh/piko/internal/esbuild/js_ast"
	"piko.sh/piko/internal/esbuild/js_lexer"
	"piko.sh/piko/internal/esbuild/js_parser"
	"piko.sh/piko/internal/esbuild/logger"
	"piko.sh/piko/internal/sourcemapenc"
	"piko.sh/safeconv"
)

const (
	// Suffix ends the name of a script's type sidecar.
	Suffix = aot.TypesSuffix

	// recordMaxFields is the most fields a record type may have, which is the most a
	// fixed object layout holds.
	recordMaxFields = 32

	// recordMaxDepth is the deepest chain of extended records that is followed.
	recordMaxDepth = 8

	// typedKinds holds the kind letters that make a function worth listing.
	typedKinds = "nbi"

	// kindAny is the kind letter of a parameter with no useful type.
	kindAny = 'a'

	// kindNumber is the kind letter of a number parameter.
	kindNumber = 'n'

	// kindInt32 is the kind letter of an i32 parameter.
	kindInt32 = 'i'

	// kindBoolean is the kind letter of a boolean parameter.
	kindBoolean = 'b'

	// shiftRightDepth is how many generic levels a ">>" token closes.
	shiftRightDepth = 2

	// unsignedShiftRightDepth is how many generic levels a ">>>" token closes.
	unsignedShiftRightDepth = 3

	// recordOpenIndent is the recordOpen group holding the line's indent.
	recordOpenIndent = 1

	// recordOpenInterface is the recordOpen group holding an interface's name.
	recordOpenInterface = 2

	// recordOpenBases is the recordOpen group holding the names an interface extends.
	recordOpenBases = 3

	// recordOpenAlias is the recordOpen group holding a type alias's name.
	recordOpenAlias = 4

	// recordFieldName is the recordField group holding the field's name.
	recordFieldName = 1

	// recordFieldOptional is the recordField group holding the "?" of an optional field.
	recordFieldOptional = 2

	// recordFieldType is the recordField group holding the field's type.
	recordFieldType = 3

	// fieldsWithoutSource is the field count of a segment with no original position.
	fieldsWithoutSource = 1

	// fieldsWithSource is the field count of a segment with an original position.
	fieldsWithSource = 4

	// fieldsWithName is the field count of a segment with an original position and a
	// name.
	fieldsWithName = 5

	// fieldOriginalLine is the index of a segment's original line field.
	fieldOriginalLine = 2

	// fieldOriginalColumn is the index of a segment's original column field.
	fieldOriginalColumn = 3
)

var (
	// ErrInvalidMappings is returned when a printer's mappings cannot be decoded.
	ErrInvalidMappings = errors.New("invalid source mappings")

	// patternsOnce guards compiling compiledPatterns.
	patternsOnce sync.Once

	// compiledPatterns holds the sidecar's patterns once patterns has compiled them.
	compiledPatterns sourcePatterns
)

// sourcePatterns holds the regular expressions the sidecar writer reads declarations
// with.
type sourcePatterns struct {
	// numberMember matches a line declaring a number member of a class, an interface or
	// an object type: `[modifiers] name[?|!]: number [= value];`.
	numberMember *regexp.Regexp

	// recordOpen matches the line that opens an interface or an object type alias: its
	// indent, an interface's name and the names it extends, or an alias's name.
	recordOpen *regexp.Regexp

	// recordField matches a member that is a field: `[readonly] name[?]: TYPE[;,]`.
	recordField *regexp.Regexp

	// recordMethod matches a member written as a method: `name[?](...)...`.
	recordMethod *regexp.Regexp

	// recordArray matches a type that is an array of one named type.
	recordArray *regexp.Regexp

	// recordIdent matches a type that is one name.
	recordIdent *regexp.Regexp
}

// patterns returns the compiled patterns. They are compiled on first use, not at package
// initialisation, because every binary that links piko links this package, and a web
// server that never builds native AOT outputs must not pay for compiling them. A
// sync.Once with a function that captures nothing allocates nothing at initialisation.
//
// Returns *sourcePatterns which must not be modified.
func patterns() *sourcePatterns {
	patternsOnce.Do(func() {
		compiledPatterns = sourcePatterns{
			numberMember: regexp.MustCompile(`^\s*(?:(?:public|private|protected|readonly|static|declare|override)\s+)*([A-Za-z_$][\w$]*)[?!]?\s*:\s*number\s*(?:=[^;]*)?[;,]?\s*$`),
			recordOpen:   regexp.MustCompile(`^(\s*)(?:export\s+)?(?:declare\s+)?(?:interface\s+([A-Za-z_$][\w$]*)\s*(?:extends\s+([^{]+?)\s*)?|type\s+([A-Za-z_$][\w$]*)\s*=\s*)\{\s*$`),
			recordField:  regexp.MustCompile(`^\s*(?:readonly\s+)?([A-Za-z_$][\w$]*)(\?)?\s*:\s*(.*?)\s*[;,]?\s*$`),
			recordMethod: regexp.MustCompile(`^\s*([A-Za-z_$][\w$]*)\??\s*[(<]`),
			recordArray:  regexp.MustCompile(`^(?:readonly\s+)?(?:([A-Za-z_$][\w$]*)\[\]|(?:Readonly)?Array<([A-Za-z_$][\w$]*)>)$`),
			recordIdent:  regexp.MustCompile(`^[A-Za-z_$][\w$]*$`),
		}
	})
	return &compiledPatterns
}

// Function is one function of a script: its name, its span as byte offsets, and the
// kinds of its parameters.
type Function struct {
	// Name is the function's declared name or the name it is bound to, or "".
	Name string

	// kinds holds one kind letter per parameter.
	kinds string

	// records holds, per parameter, the record type it is annotated with, or "".
	records []string

	// start is the offset where the function begins.
	start int32

	// end is the offset of its closing brace or, for an arrow whose body is an
	// expression, of that expression.
	end int32

	// expression is set for an arrow whose body is an expression, so that the first
	// mapping at or after end belongs to it too.
	expression bool
}

// record is an interface or an object type alias as read: its fields in declared
// order, each with the text of its type.
type record struct {
	// name is the type's name.
	name string

	// bases holds the names of the interfaces it extends.
	bases []string

	// fields holds its own fields in declared order.
	fields []recordMember

	// bad is set when a member could not be read, so the fields are not all known.
	bad bool
}

// recordMember is one field of a record.
type recordMember struct {
	// name is the field's name.
	name string

	// typeText is the text of the field's type.
	typeText string

	// optional is set for a field declared with "?".
	optional bool
}

// collector walks a parsed script for its functions.
type collector struct {
	// tree is the parsed script.
	tree *js_ast.AST

	// declared holds the names of the script's record types.
	declared map[string]bool

	// source is the script's text.
	source string

	// name is the name the next function is bound to, or "".
	name string

	// functions holds the functions found so far.
	functions []Function

	// all keeps functions with no typed parameter too.
	all bool
}

// generatedPosition is a position in the emitted script: a zero-based line and a
// UTF-16 column.
type generatedPosition struct {
	// line is the zero-based line.
	line int

	// column is the UTF-16 column.
	column int
}

// mapping is one decoded source mapping: an offset in the TypeScript and where the
// emitted script has it.
type mapping struct {
	// generated is the position in the emitted script.
	generated generatedPosition

	// offset is the byte offset in the TypeScript, or -1 when it is outside it.
	offset int32
}

// printedPositions turns byte offsets of a printed script into 1-based lines and
// UTF-16 columns.
type printedPositions struct {
	// index indexes the printed script's lines.
	index *sourcemapenc.LineIndex
}

// statements walks a list of statements.
//
// Takes list ([]js_ast.Stmt) which is the list.
func (c *collector) statements(list []js_ast.Stmt) {
	for _, statement := range list {
		c.statement(statement)
	}
}

// statement walks one statement.
//
// Takes statement (js_ast.Stmt) which is the statement.
func (c *collector) statement(statement js_ast.Stmt) {
	switch value := statement.Data.(type) {
	case *js_ast.SFunction:
		if value.Fn.Name != nil {
			c.name = c.symbolName(value.Fn.Name.Ref)
		}
		c.function(statement.Loc.Start, value.Fn.OpenParenLoc.Start, &value.Fn.Body)
	case *js_ast.SLocal:
		c.local(value)
	case *js_ast.SExportDefault:
		c.statement(value.Value)
	case *js_ast.SClass:
		c.class(&value.Class)
	case *js_ast.SExpr:
		c.expression(value.Value)
	case *js_ast.SBlock:
		c.statements(value.Stmts)
	default:
		c.compound(statement)
	}
}

// local walks the values of a variable declaration, each named by its binding.
//
// Takes declaration (*js_ast.SLocal) which is the declaration.
func (c *collector) local(declaration *js_ast.SLocal) {
	for _, declared := range declaration.Decls {
		if declared.ValueOrNil.Data == nil {
			continue
		}
		if identifier, ok := declared.Binding.Data.(*js_ast.BIdentifier); ok {
			c.name = c.symbolName(identifier.Ref)
		}
		c.expression(declared.ValueOrNil)
	}
}

// compound walks the statements held by a compound statement.
//
// Takes statement (js_ast.Stmt) which is the statement.
func (c *collector) compound(statement js_ast.Stmt) {
	switch value := statement.Data.(type) {
	case *js_ast.SReturn:
		if value.ValueOrNil.Data != nil {
			c.expression(value.ValueOrNil)
		}
	case *js_ast.SIf:
		c.statement(value.Yes)
		if value.NoOrNil.Data != nil {
			c.statement(value.NoOrNil)
		}
	case *js_ast.SFor:
		if value.InitOrNil.Data != nil {
			c.statement(value.InitOrNil)
		}
		c.statement(value.Body)
	case *js_ast.SForIn:
		c.statement(value.Body)
	case *js_ast.SForOf:
		c.statement(value.Body)
	case *js_ast.SWhile:
		c.statement(value.Body)
	case *js_ast.SDoWhile:
		c.statement(value.Body)
	case *js_ast.SLabel:
		c.statement(value.Stmt)
	case *js_ast.STry:
		c.statements(value.Block.Stmts)
		if value.Catch != nil {
			c.statements(value.Catch.Block.Stmts)
		}
		if value.Finally != nil {
			c.statements(value.Finally.Block.Stmts)
		}
	}
}

// expression walks one expression for the functions it holds.
//
// Takes expression (js_ast.Expr) which is the expression.
func (c *collector) expression(expression js_ast.Expr) {
	switch value := expression.Data.(type) {
	case *js_ast.EFunction:
		c.function(expression.Loc.Start, value.Fn.OpenParenLoc.Start, &value.Fn.Body)
	case *js_ast.EArrow:
		c.arrow(expression.Loc.Start, value)
	case *js_ast.EClass:
		c.class(&value.Class)
	case *js_ast.ECall:
		c.expression(value.Target)
		for _, argument := range value.Args {
			c.expression(argument)
		}
	case *js_ast.EBinary:
		c.expression(value.Left)
		c.expression(value.Right)
	case *js_ast.EDot:
		c.expression(value.Target)
	case *js_ast.EIndex:
		c.expression(value.Target)
		c.expression(value.Index)
	case *js_ast.EArray:
		for _, item := range value.Items {
			c.expression(item)
		}
	case *js_ast.EObject:
		c.properties(value.Properties)
	}
	c.name = ""
}

// properties walks the values of object or class properties, each named by its key.
//
// Takes properties ([]js_ast.Property) which are the properties.
func (c *collector) properties(properties []js_ast.Property) {
	for index := range properties {
		property := &properties[index]
		if property.ValueOrNil.Data == nil {
			continue
		}
		if key, ok := property.Key.Data.(*js_ast.EString); ok {
			c.name = helpers.UTF16ToString(key.Value)
		}
		c.expression(property.ValueOrNil)
	}
}

// class walks a class's methods, each named by its key.
//
// Takes class (*js_ast.Class) which is the class.
func (c *collector) class(class *js_ast.Class) {
	c.properties(class.Properties)
}

// function records a function declaration or expression and walks its body.
//
// Takes start (int32) which is where the function begins.
// Takes open (int32) which is where its "(" is.
// Takes body (*js_ast.FnBody) which is its body.
func (c *collector) function(start, open int32, body *js_ast.FnBody) {
	kinds, types := paramKinds(c.source, open)
	records := c.recordsOf(types)
	if c.all || typed(kinds, records) {
		c.functions = append(c.functions, Function{
			Name:       c.name,
			kinds:      kinds,
			records:    records,
			start:      start,
			end:        body.Block.CloseBraceLoc.Start,
			expression: false,
		})
	}
	c.name = ""
	c.statements(body.Block.Stmts)
}

// arrow records an arrow function and walks its body.
//
// Takes start (int32) which is where the arrow begins.
// Takes arrow (*js_ast.EArrow) which is the arrow.
func (c *collector) arrow(start int32, arrow *js_ast.EArrow) {
	count := len(arrow.Args)
	if arrow.HasRestArg {
		count--
	}
	kinds, types := arrowKinds(c.source, start, count)
	records := c.recordsOf(types)
	if c.all || typed(kinds, records) {
		function := Function{
			Name:       c.name,
			kinds:      kinds,
			records:    records,
			start:      start,
			end:        arrow.Body.Block.CloseBraceLoc.Start,
			expression: false,
		}
		if arrow.PreferExpr && len(arrow.Body.Block.Stmts) == 1 {
			if returned, ok := arrow.Body.Block.Stmts[0].Data.(*js_ast.SReturn); ok && returned.ValueOrNil.Data != nil {
				function.end, function.expression = returned.ValueOrNil.Loc.Start, true
			}
		}
		if function.end > function.start {
			c.functions = append(c.functions, function)
		}
	}
	c.name = ""
	c.statements(arrow.Body.Block.Stmts)
}

// recordsOf keeps the parameter types that are record types of the script.
//
// Takes types ([]string) which holds each parameter's type name.
//
// Returns []string which holds the record names per parameter, or nil when no
// parameter is a record.
func (c *collector) recordsOf(types []string) []string {
	found := false
	records := make([]string, len(types))
	for index, typeName := range types {
		if c.declared[typeName] {
			records[index] = typeName
			found = true
		}
	}
	if !found {
		return nil
	}
	return records
}

// symbolName returns the original name of a symbol.
//
// Takes ref (ast.Ref) which is the symbol.
//
// Returns string which is its name, or "" when the symbol is unknown.
func (c *collector) symbolName(ref ast.Ref) string {
	if int(ref.InnerIndex) < len(c.tree.Symbols) {
		return c.tree.Symbols[ref.InnerIndex].OriginalName
	}
	return ""
}

// before reports whether p comes before other.
//
// Takes other (generatedPosition) which is the position to compare with.
//
// Returns bool which is true when p is earlier.
func (p generatedPosition) before(other generatedPosition) bool {
	return p.line < other.line || (p.line == other.line && p.column < other.column)
}

// position returns the 1-based line and UTF-16 column of an offset.
//
// Takes offset (int32) which is the byte offset.
//
// Returns line (int) which is the 1-based line.
// Returns column (int) which is the 1-based column.
func (p printedPositions) position(offset int32) (line int, column int) {
	line, column = p.index.Position(int(offset))
	return line + 1, column + 1
}

// NumberFields reads the names a script declares as number members. Like the rest
// of the sidecar the names are hints.
//
// Takes source (string) which is the TypeScript.
//
// Returns []string which holds the sorted names.
func NumberFields(source string) []string {
	seen := make(map[string]bool)
	var names []string
	for line := range strings.SplitSeq(source, "\n") {
		match := patterns().numberMember.FindStringSubmatch(line)
		if len(match) > 1 && !seen[match[1]] {
			seen[match[1]] = true
			names = append(names, match[1])
		}
	}
	slices.Sort(names)
	return names
}

// Records reads the record types a script declares, one sidecar line each, in the
// order they are declared. Fields come in declared order, with the fields of extended
// interfaces first. An optional field is v, since it may be undefined.
//
// Takes source (string) which is the TypeScript.
//
// Returns []string which holds the record lines.
func Records(source string) []string {
	records := resolveRecords(readRecords(source))
	names := make(map[string]bool, len(records))
	for _, resolved := range records {
		names[resolved.name] = true
	}
	lines := make([]string, 0, len(records))
	for _, resolved := range records {
		var builder strings.Builder
		builder.WriteString("type " + resolved.name)
		for _, field := range resolved.fields {
			builder.WriteString(" " + field.name + ":" + fieldKind(field, names))
		}
		lines = append(lines, builder.String())
	}
	return lines
}

// ForPrinted writes the sidecar of a script printed by a printer that keeps no
// source mappings, such as a component's. Each typed function of the TypeScript is
// placed where the printed JavaScript has the only function with its name and
// parameter count. A name the printed script has twice, or not at all, is left out.
//
// Takes typed ([]Function) which are the TypeScript's typed functions.
// Takes printed (string) which is the JavaScript the script was printed as.
// Takes fields ([]string) which are the number field names.
// Takes records (...string) which are the record type lines.
//
// Returns string which is the sidecar, or "" when no function is placed and there is
// no record type.
func ForPrinted(typed []Function, printed string, fields []string, records ...string) (sidecar string) {
	defer func() {
		if recover() != nil {
			sidecar = ""
		}
	}()
	tree, ok := js_parser.Parse(logger.NewDeferLog(logger.DeferLogAll, nil),
		logger.Source{KeyPath: logger.Path{Text: "printed.js"}, Contents: printed, IdentifierName: "printed.js"},
		js_parser.OptionsFromConfig(&config.Options{}))
	if !ok {
		return ""
	}
	all := Collect(printed, &tree, true)
	lines := newPrintedPositions(printed)
	var entries []string
	for typedIndex := range typed {
		function := &typed[typedIndex]
		match := uniqueMatch(all, function)
		if match == nil || match.end <= match.start {
			continue
		}
		startLine, startColumn := lines.position(match.start)
		endLine, endColumn := lines.position(match.end)
		entries = append(entries, fmt.Sprintf("fn %d %d %d %d %s", startLine, startColumn, endLine, endColumn, function.kinds))
		entries = append(entries, recordParameterLines(function, startLine, startColumn)...)
	}
	return finish(entries, fields, records)
}

// Collect walks the statements of a parsed script for its functions: declarations,
// function and arrow expressions bound by a declaration or exported as the default,
// class methods, and the functions inside their bodies.
//
// Takes source (string) which is the script.
// Takes tree (*js_ast.AST) which is its parse.
// Takes all (bool) which keeps the functions with no typed parameter too.
//
// Returns []Function which holds the functions in the order they are found.
func Collect(source string, tree *js_ast.AST, all bool) []Function {
	if tree == nil {
		return nil
	}
	walker := &collector{
		tree:      tree,
		declared:  recordNames(source),
		source:    source,
		name:      "",
		functions: nil,
		all:       all,
	}
	for index := range tree.Parts {
		walker.statements(tree.Parts[index].Stmts)
	}
	return walker.functions
}

// SidecarFromMappings places each function in the emitted script, as the span of the
// mappings that fall inside it, and writes the sidecar.
//
// Takes functions ([]Function) which are the functions.
// Takes encodedMappings ([]byte) which is the printer's VLQ mappings for one source.
// Takes source (string) which is the TypeScript.
// Takes fields ([]string) which are the number field names.
// Takes records (...string) which are the record type lines.
//
// Returns string which is the sidecar, or "" when no function is placed and there is
// no record type.
// Returns error which wraps ErrInvalidMappings when the mappings cannot be decoded.
func SidecarFromMappings(functions []Function, encodedMappings []byte, source string, fields []string, records ...string) (string, error) {
	decoded, err := decodeMappings(encodedMappings, source)
	if err != nil {
		return "", err
	}
	return sidecar(functions, decoded, fields, records...), nil
}

// uniqueMatch finds the only printed function with the same name and parameter count
// as function.
//
// Takes all ([]Function) which are the printed script's functions.
// Takes function (*Function) which is the typed function to place.
//
// Returns *Function which is the match, or nil when there is none or more than one.
func uniqueMatch(all []Function, function *Function) *Function {
	if function.Name == "" {
		return nil
	}
	var match *Function
	for index := range all {
		if all[index].Name != function.Name || len(all[index].kinds) != len(function.kinds) {
			continue
		}
		if match != nil {
			return nil
		}
		match = &all[index]
	}
	return match
}

// fieldKind returns the sidecar kind of one record field.
//
// Takes field (recordMember) which is the field.
// Takes names (map[string]bool) which holds the script's record names.
//
// Returns string which is the kind.
func fieldKind(field recordMember, names map[string]bool) string {
	switch {
	case field.optional:
		return "v"
	case field.typeText == "number":
		return "n"
	case patterns().recordIdent.MatchString(field.typeText) && names[field.typeText]:
		return "@" + field.typeText
	}
	match := patterns().recordArray.FindStringSubmatch(field.typeText)
	if len(match) > 2 && names[match[1]+match[2]] {
		return "[]@" + match[1] + match[2]
	}
	return "v"
}

// recordParameterLines names a function's record parameters, by where its function
// entry starts.
//
// Takes function (*Function) which is the function.
// Takes line (int) which is the 1-based line where its entry starts.
// Takes column (int) which is the 1-based column where its entry starts.
//
// Returns []string which holds one line per record parameter.
func recordParameterLines(function *Function, line, column int) []string {
	var lines []string
	for index, name := range function.records {
		if name != "" {
			lines = append(lines, fmt.Sprintf("rec %d %d %d %s", line, column, index, name))
		}
	}
	return lines
}

// finish joins a sidecar's lines: the sorted function and record parameter lines,
// then the number fields, then the record types.
//
// Takes entries ([]string) which hold the function and record parameter lines.
// Takes fields ([]string) which are the number field names.
// Takes records ([]string) which are the record type lines.
//
// Returns string which is the sidecar, or "" when there is no entry and no record.
func finish(entries []string, fields []string, records []string) string {
	if len(entries) == 0 && len(records) == 0 {
		return ""
	}
	slices.Sort(entries)
	for _, field := range fields {
		entries = append(entries, "field "+field+" n")
	}
	entries = append(entries, records...)
	return "#" + aot.TypesSchema + "\n" + strings.Join(entries, "\n") + "\n"
}

// paramKinds reads the kinds of the parameter list whose "(" is at open, and the type
// name each parameter is annotated with.
//
// Takes source (string) which is the script.
// Takes open (int32) which is the offset of the "(".
//
// Returns string which holds one kind letter per parameter.
// Returns []string which holds each parameter's type name, or "".
func paramKinds(source string, open int32) (string, []string) {
	if open <= 0 || int(open) >= len(source) || source[open] != '(' {
		return "", nil
	}
	return lexParams(source[open:])
}

// arrowKinds reads an arrow function's parameter kinds and type names, from a
// parenthesised list or a single untyped parameter.
//
// Takes source (string) which is the script.
// Takes at (int32) which is the offset where the arrow starts.
// Takes count (int) which is the number of parameters the parse found.
//
// Returns string which holds one kind letter per parameter, or "" when the list
// cannot be read.
// Returns []string which holds each parameter's type name, or "".
func arrowKinds(source string, at int32, count int) (string, []string) {
	if at < 0 || int(at) >= len(source) {
		return "", nil
	}
	rest := source[at:]
	if after, found := strings.CutPrefix(rest, "async"); found {
		rest = strings.TrimLeft(after, " \t\r\n")
	}
	if !strings.HasPrefix(rest, "(") {
		return strings.Repeat(string(kindAny), count), make([]string, count)
	}
	kinds, types := lexParams(rest)
	if len(kinds) != count {
		return "", nil
	}
	return kinds, types
}

// lexParams reads a parameter list that starts at its "(": one kind per parameter, and
// the type name of each parameter whose annotation is one name. A TypeScript `this`
// parameter, which the emitted JavaScript drops, is left out, and so is a rest
// parameter, which does not count among a function's arguments.
//
// Takes text (string) which starts with the "(".
//
// Returns kinds (string) which holds one kind letter per parameter, or "" when the
// list cannot be read.
// Returns types ([]string) which holds each parameter's type name, or "".
func lexParams(text string) (kinds string, types []string) {
	defer func() {
		if recover() != nil {
			kinds = ""
			types = nil
		}
	}()
	lexer := js_lexer.NewLexer(logger.NewDeferLog(logger.DeferLogAll, nil),
		logger.Source{KeyPath: logger.Path{Text: "params.ts"}, Contents: text}, config.TSOptions{Parse: true})
	if lexer.Token != js_lexer.TOpenParen {
		return "", nil
	}
	lexer.Next()
	var builder strings.Builder
	for lexer.Token != js_lexer.TCloseParen {
		rest := lexer.Token == js_lexer.TDotDotDot
		kind, name, typeName, ok := lexParam(&lexer)
		if !ok {
			return "", nil
		}
		if name != "this" && !rest {
			builder.WriteByte(kind)
			types = append(types, typeName)
		}
		if lexer.Token == js_lexer.TComma {
			lexer.Next()
		}
	}
	return builder.String(), types
}

// lexParam reads one parameter, up to the "," or ")" after it.
//
// Takes lexer (*js_lexer.Lexer) which is at the parameter's first token.
//
// Returns kind (byte) which is the parameter's kind letter.
// Returns name (string) which is the parameter's name, or "".
// Returns typeName (string) which is its annotation when that is one name other than
// number, i32 or boolean.
// Returns ok (bool) which is false when the list ends early.
func lexParam(lexer *js_lexer.Lexer) (kind byte, name string, typeName string, ok bool) {
	if lexer.Token == js_lexer.TDotDotDot {
		lexer.Next()
		return kindAny, "", "", skipParam(lexer)
	}
	if lexer.Token != js_lexer.TIdentifier && lexer.Token != js_lexer.TThis {
		return kindAny, "", "", skipParam(lexer)
	}
	name = lexer.Raw()
	lexer.Next()
	if lexer.Token == js_lexer.TQuestion {
		lexer.Next()
		return kindAny, name, "", skipParam(lexer)
	}
	if lexer.Token != js_lexer.TColon {
		return kindAny, name, "", skipParam(lexer)
	}
	lexer.Next()
	if lexer.Token != js_lexer.TIdentifier {
		return kindAny, name, "", skipParam(lexer)
	}
	word := lexer.Raw()
	lexer.Next()
	if lexer.Token != js_lexer.TComma && lexer.Token != js_lexer.TCloseParen {
		return kindAny, name, "", skipParam(lexer)
	}
	switch word {
	case "number":
		return kindNumber, name, "", true
	case "i32":
		return kindInt32, name, "", true
	case "boolean":
		return kindBoolean, name, "", true
	default:
		return kindAny, name, word, true
	}
}

// skipParam moves past the rest of a parameter, to the "," or ")" at its own depth.
//
// Takes lexer (*js_lexer.Lexer) which is inside the parameter.
//
// Returns bool which is false when the text ends first.
func skipParam(lexer *js_lexer.Lexer) bool {
	depth := 0
	for {
		switch lexer.Token {
		case js_lexer.TEndOfFile:
			return false
		case js_lexer.TOpenParen, js_lexer.TOpenBracket, js_lexer.TOpenBrace, js_lexer.TLessThan:
			depth++
		case js_lexer.TCloseBracket, js_lexer.TCloseBrace, js_lexer.TGreaterThan:
			depth--
		case js_lexer.TGreaterThanGreaterThan:
			depth -= shiftRightDepth
		case js_lexer.TGreaterThanGreaterThanGreaterThan:
			depth -= unsignedShiftRightDepth
		case js_lexer.TCloseParen:
			if depth == 0 {
				return true
			}
			depth--
		case js_lexer.TComma:
			if depth == 0 {
				return true
			}
		default:
		}
		lexer.Next()
	}
}

// readRecords reads the interfaces and object type aliases a script declares, one
// member per line. A type with a member that cannot be read, such as an index
// signature or a type written over several lines, is marked bad.
//
// Takes source (string) which is the TypeScript.
//
// Returns []*record which holds the types in declared order.
func readRecords(source string) []*record {
	var records []*record
	var current *record
	indent := ""
	inComment := false
	for line := range strings.SplitSeq(source, "\n") {
		if current == nil {
			current, indent = openRecord(line)
			inComment = false
			continue
		}
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(line, indent+"}") && strings.TrimRight(strings.TrimPrefix(trimmed, "}"), "; ") == "" {
			records = append(records, current)
			current = nil
			continue
		}
		inComment = readMember(current, trimmed, inComment)
	}
	return records
}

// openRecord reads the line that opens a record type, when line is one.
//
// Takes line (string) which is the line.
//
// Returns *record which is the new record, or nil.
// Returns string which is the line's indent.
func openRecord(line string) (*record, string) {
	match := patterns().recordOpen.FindStringSubmatch(line)
	if len(match) <= recordOpenAlias {
		return nil, ""
	}
	opened := &record{name: match[recordOpenInterface] + match[recordOpenAlias], bases: nil, fields: nil, bad: false}
	for base := range strings.SplitSeq(match[recordOpenBases], ",") {
		if base = strings.TrimSpace(base); base != "" {
			opened.bases = append(opened.bases, base)
		}
	}
	return opened, match[recordOpenIndent]
}

// readMember reads one trimmed line inside a record type.
//
// Takes current (*record) which is the record being read.
// Takes trimmed (string) which is the trimmed line.
// Takes inComment (bool) which is set inside a block comment.
//
// Returns bool which says whether the next line is inside a block comment.
func readMember(current *record, trimmed string, inComment bool) bool {
	if inComment {
		return !strings.Contains(trimmed, "*/")
	}
	if trimmed == "" || strings.HasPrefix(trimmed, "//") {
		return false
	}
	if strings.HasPrefix(trimmed, "/*") {
		return !strings.Contains(trimmed, "*/")
	}
	before, _, _ := strings.Cut(trimmed, " //")
	trimmed = strings.TrimSpace(before)
	if match := patterns().recordField.FindStringSubmatch(trimmed); len(match) > recordFieldType && match[recordFieldType] != "" && balanced(match[recordFieldType]) {
		current.fields = append(current.fields, recordMember{
			name:     match[recordFieldName],
			typeText: match[recordFieldType],
			optional: match[recordFieldOptional] != "",
		})
		return false
	}
	if match := patterns().recordMethod.FindStringSubmatch(trimmed); len(match) > 1 && balanced(trimmed) {
		current.fields = append(current.fields, recordMember{name: match[1], typeText: "function", optional: false})
		return false
	}
	current.bad = true
	return false
}

// balanced reports whether a type's text closes every bracket it opens, so that it is
// a whole type and not the first line of one.
//
// Takes text (string) which is the type's text.
//
// Returns bool which is true when the brackets balance.
func balanced(text string) bool {
	return strings.Count(text, "{") == strings.Count(text, "}") &&
		strings.Count(text, "(") == strings.Count(text, ")") &&
		strings.Count(text, "[") == strings.Count(text, "]")
}

// resolveRecords gives each record the fields of the records it extends before its
// own, and drops the ones whose fields are not all known: a bad one, one that extends
// a type the script does not declare, one declared twice, or one with more fields than
// a layout holds.
//
// Takes list ([]*record) which holds the records as read.
//
// Returns []*record which holds the resolved records.
func resolveRecords(list []*record) []*record {
	byName := make(map[string]*record, len(list))
	declarations := make(map[string]int, len(list))
	for _, candidate := range list {
		byName[candidate.name] = candidate
		declarations[candidate.name]++
	}
	for _, candidate := range list {
		if declarations[candidate.name] > 1 {
			candidate.bad = true
		}
	}
	resolved := make([]*record, 0, len(list))
	for _, candidate := range list {
		if fields, ok := resolveFields(byName, candidate, 0); ok {
			resolved = append(resolved, &record{name: candidate.name, bases: nil, fields: fields, bad: false})
		}
	}
	return resolved
}

// resolveFields returns a record's fields with those of the records it extends first.
//
// Takes byName (map[string]*record) which finds records by name.
// Takes current (*record) which is the record to resolve.
// Takes depth (int) which is how many extended records deep this is.
//
// Returns []recordMember which holds the fields.
// Returns bool which is false when the fields are not all known.
func resolveFields(byName map[string]*record, current *record, depth int) ([]recordMember, bool) {
	if current.bad || depth > recordMaxDepth {
		return nil, false
	}
	var fields []recordMember
	for _, baseName := range current.bases {
		base, found := byName[baseName]
		if !found {
			return nil, false
		}
		inherited, ok := resolveFields(byName, base, depth+1)
		if !ok {
			return nil, false
		}
		fields = append(fields, inherited...)
	}
	fields = mergeFields(fields, current.fields)
	return fields, len(fields) > 0 && len(fields) <= recordMaxFields
}

// mergeFields adds a record's own fields after the inherited ones, replacing an
// inherited field of the same name in place.
//
// Takes inherited ([]recordMember) which holds the fields of extended records.
// Takes own ([]recordMember) which holds the record's own fields.
//
// Returns []recordMember which holds the merged fields.
func mergeFields(inherited, own []recordMember) []recordMember {
	for _, field := range own {
		replaced := false
		for index := range inherited {
			if inherited[index].name == field.name {
				inherited[index] = field
				replaced = true
			}
		}
		if !replaced {
			inherited = append(inherited, field)
		}
	}
	return inherited
}

// recordNames reads the names of the record types a script declares.
//
// Takes source (string) which is the TypeScript.
//
// Returns map[string]bool which holds the names.
func recordNames(source string) map[string]bool {
	names := make(map[string]bool)
	for _, resolved := range resolveRecords(readRecords(source)) {
		names[resolved.name] = true
	}
	return names
}

// typed reports whether a function is worth listing.
//
// Takes kinds (string) which holds its parameter kinds.
// Takes records ([]string) which holds its record parameters.
//
// Returns bool which is true when a parameter has a useful type.
func typed(kinds string, records []string) bool {
	return strings.ContainsAny(kinds, typedKinds) || records != nil
}

// newPrintedPositions indexes a printed script.
//
// Takes printed (string) which is the script.
//
// Returns printedPositions which answers position lookups.
func newPrintedPositions(printed string) printedPositions {
	return printedPositions{index: sourcemapenc.NewLineIndex(printed)}
}

// decodeMappings decodes a printer's mappings into TypeScript offsets and emitted
// positions. Every malformed byte or truncated field is an error.
//
// Takes data ([]byte) which holds the VLQ mappings for one source, from the zero state.
// Takes source (string) which is the TypeScript.
//
// Returns []mapping which holds the mappings in generated order.
// Returns error which wraps ErrInvalidMappings when the mappings are malformed.
func decodeMappings(data []byte, source string) ([]mapping, error) {
	lines := sourcemapenc.NewLineIndex(source)
	var decoded []mapping
	var generated generatedPosition
	originalLine, originalColumn := 0, 0
	for position := 0; position < len(data); {
		switch data[position] {
		case ';':
			generated.line++
			generated.column = 0
			position++
			continue
		case ',':
			position++
			continue
		}
		fields, next, err := readFields(data, position)
		if err != nil {
			return nil, err
		}
		position = next
		generated.column += fields[0]
		if generated.column < 0 {
			return nil, fmt.Errorf("%w: negative generated column", ErrInvalidMappings)
		}
		if len(fields) == fieldsWithoutSource {
			continue
		}
		originalLine += fields[fieldOriginalLine]
		originalColumn += fields[fieldOriginalColumn]
		offset := lines.Offset(originalLine, originalColumn)
		decoded = append(decoded, mapping{generated: generated, offset: safeconv.IntToInt32(offset)})
	}
	return decoded, nil
}

// readFields reads the VLQ fields of one segment.
//
// Takes data ([]byte) which holds the mappings.
// Takes position (int) which is where the segment starts.
//
// Returns []int which holds the fields.
// Returns int which is the position after the segment.
// Returns error which wraps ErrInvalidMappings when a field is malformed or the field
// count is wrong.
func readFields(data []byte, position int) ([]int, int, error) {
	fields := make([]int, 0, fieldsWithName)
	for position < len(data) && data[position] != ',' && data[position] != ';' {
		if len(fields) == fieldsWithName {
			return nil, position, fmt.Errorf("%w: too many segment fields", ErrInvalidMappings)
		}
		value, next, err := sourcemapenc.DecodeVLQ(data, position)
		if err != nil {
			return nil, position, fmt.Errorf("%w: %w", ErrInvalidMappings, err)
		}
		fields = append(fields, value)
		position = next
	}
	switch len(fields) {
	case fieldsWithoutSource, fieldsWithSource, fieldsWithName:
		return fields, position, nil
	default:
		return nil, position, fmt.Errorf("%w: a segment has %d fields", ErrInvalidMappings, len(fields))
	}
}

// sidecar places each function in the emitted script, as the span of the mappings
// that fall inside it, and writes the sidecar.
//
// Takes functions ([]Function) which are the functions.
// Takes decoded ([]mapping) which are the printer's mappings.
// Takes fields ([]string) which are the number field names.
// Takes records (...string) which are the record type lines.
//
// Returns string which is the sidecar, or "" when no function is placed and there is
// no record type.
func sidecar(functions []Function, decoded []mapping, fields []string, records ...string) string {
	byOffset := slices.Clone(decoded)
	slices.SortStableFunc(byOffset, func(first, second mapping) int {
		return cmp.Compare(first.offset, second.offset)
	})
	var entries []string
	for index := range functions {
		function := &functions[index]
		low, high, found := span(function, byOffset)
		if !found {
			continue
		}
		entries = append(entries, fmt.Sprintf("fn %d %d %d %d %s", low.line+1, low.column+1, high.line+1, high.column+1, function.kinds))
		entries = append(entries, recordParameterLines(function, low.line+1, low.column+1)...)
	}
	return finish(entries, fields, records)
}

// span finds the earliest and latest emitted positions of the mappings inside a
// function. For an arrow whose body is an expression, the first mapping at or after
// the expression counts as inside too.
//
// Takes function (*Function) which is the function.
// Takes byOffset ([]mapping) which holds the mappings sorted by offset.
//
// Returns low (generatedPosition) which is the earliest position.
// Returns high (generatedPosition) which is the latest position.
// Returns found (bool) which is false when no mapping falls inside the function.
func span(function *Function, byOffset []mapping) (low generatedPosition, high generatedPosition, found bool) {
	take := func(position generatedPosition) {
		if !found || position.before(low) {
			low = position
		}
		if !found || high.before(position) {
			high = position
		}
		found = true
	}
	first, _ := slices.BinarySearchFunc(byOffset, function.start, func(candidate mapping, target int32) int {
		return cmp.Compare(candidate.offset, target)
	})
	for index := first; index < len(byOffset) && byOffset[index].offset <= function.end; index++ {
		take(byOffset[index].generated)
	}
	if function.expression {
		next, _ := slices.BinarySearchFunc(byOffset, function.end, func(candidate mapping, target int32) int {
			return cmp.Compare(candidate.offset, target)
		})
		if next < len(byOffset) {
			take(byOffset[next].generated)
		}
	}
	return low, high, found
}
