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

package aottypes

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/esbuild/ast"
	"piko.sh/piko/internal/esbuild/config"
	"piko.sh/piko/internal/esbuild/js_ast"
	"piko.sh/piko/internal/esbuild/js_parser"
	"piko.sh/piko/internal/esbuild/logger"
	"piko.sh/piko/internal/sourcemapenc"
)

const (
	// recordSource declares record types of every form Records reads, and some it must
	// leave out.
	recordSource = `export interface Point {
  x: number;
  y: number;
}

interface Host extends Point {
  // where the host sits
  readonly name: string;
  w: number; // its width
  h?: number;
  at: Point;
  kids: Host[];
  more: Array<Point>;
  tags: string[];
  draw(ctx: unknown): void;
  /** a block
   * comment */
  on: (e: Event) => void;
}

export type Size = {
  w: number,
  h: number,
};

interface Open {
  [key: string]: number;
}

interface Nested {
  inner: {
    a: number;
  };
}

interface Foreign extends Elsewhere {
  x: number;
}

interface Twice {
  a: number;
}

interface Twice {
  b: number;
}

type Alias = Point | null;

export function area(s: Size, k: number): number { return s.w * s.h * k; }
export const dist = (a: Point, b: Point) => Math.hypot(a.x - b.x, a.y - b.y);
function plain(a: string, n: Open) { return a + n; }
`
)

const (
	// collectedSource holds functions in every place Collect looks.
	collectedSource = `function declared(a: number, b: boolean, c: i32) {
  function inner(x: number) { return x; }
  return inner(a);
}
export default function (n: number) { return n; }
const bound = function (n: number) { return n; };
const arrow = (n: number) => n * 2;
const asyncArrow = async (n: number) => { await n; };
const single = n => n;
class Shape {
  area(w: number) { return w; }
}
const holder = {
  method: (flag: boolean) => flag,
};
call((n: number) => n);
left || ((n: number) => n);
target.prop((n: number) => n);
items[(n: number) => n];
[(n: number) => n];
if (yes) { const inIf = (n: number) => n; } else { const inElse = (n: number) => n; }
for (const each = (n: number) => n;;) { const inFor = (n: number) => n; }
for (const key in object) { const inForIn = (n: number) => n; }
for (const value of list) { const inForOf = (n: number) => n; }
while (going) { const inWhile = (n: number) => n; }
do { const inDo = (n: number) => n; } while (going);
label: { const inLabel = (n: number) => n; }
try { const inTry = (n: number) => n; } catch { const inCatch = (n: number) => n; } finally { const inFinally = (n: number) => n; }
function outer() { return (n: number) => n; }
const expressionClass = class { run(n: number) { return n; } };
function rest(this: Window, a: number, ...others: number[]) { return a; }
function untyped(a, b) { return a + b; }
function generic(a: Array<number>, b?: number, { c }: Options) { return a; }
`
)

// parseTypeScript parses source as TypeScript.
//
// Takes source (string) which is the script.
//
// Returns *js_ast.AST which is its parse.
func parseTypeScript(t *testing.T, source string) *js_ast.AST {
	t.Helper()
	tree, ok := js_parser.Parse(logger.NewDeferLog(logger.DeferLogAll, nil),
		logger.Source{KeyPath: logger.Path{Text: "test.ts"}, Contents: source, IdentifierName: "test.ts"},
		js_parser.OptionsFromConfig(&config.Options{TS: config.TSOptions{Parse: true}}))
	require.True(t, ok, "the source does not parse")
	return &tree
}

func TestRecords_ReadsInterfacesAndObjectAliasesWithTheirFieldsInOrder(t *testing.T) {
	want := []string{
		"type Point x:n y:n",
		"type Host x:n y:n name:v w:n h:v at:@Point kids:[]@Host more:[]@Point tags:v draw:v on:v",
		"type Size w:n h:n",
	}

	assert.Equal(t, want, Records(recordSource))
}

func TestRecords_DropsRecordsBeyondTheLimits(t *testing.T) {
	var deep string
	deep += "interface Level0 {\n  a: number;\n}\n"
	for level := 1; level <= recordMaxDepth+2; level++ {
		deep += "interface Level" + string(rune('0'+level)) + " extends Level" + string(rune('0'+level-1)) + " {\n  a: number;\n}\n"
	}
	wide := "interface Wide {\n"
	for field := range recordMaxFields + 1 {
		wide += "  f" + string(rune('a'+field%26)) + string(rune('a'+field/26)) + ": number;\n"
	}
	wide += "}\n"

	records := Records(deep + wide)

	assert.Len(t, records, recordMaxDepth+1, "only chains up to the depth limit resolve")
	assert.NotContains(t, records, "type Wide")
}

func TestNumberFields_ReadsSortedUniqueNames(t *testing.T) {
	source := "class A {\n  private b: number = 1;\n  a?: number;\n  b: number;\n  c: string;\n}\n"

	assert.Equal(t, []string{"a", "b"}, NumberFields(source))
}

func TestForPrinted_NamesTheParametersThatAreRecordsAndAddsTheTypes(t *testing.T) {
	typed := Collect(recordSource, parseTypeScript(t, recordSource), false)
	printed := "export function area(s, k) {\n  return s.w * s.h * k;\n}\nexport const dist = (a, b) => Math.hypot(a.x - b.x, a.y - b.y);\nfunction plain(a, n) {\n  return a + n;\n}\n"

	got := ForPrinted(typed, printed, NumberFields(recordSource), Records(recordSource)...)

	want := "#piko.aot-types/1\nfn 1 8 3 1 an\nfn 4 21 4 31 aa\nrec 1 8 0 Size\nrec 4 21 0 Point\nrec 4 21 1 Point\n" +
		"field a n\nfield b n\nfield h n\nfield w n\nfield x n\nfield y n\n" +
		"type Point x:n y:n\ntype Host x:n y:n name:v w:n h:v at:@Point kids:[]@Host more:[]@Point tags:v draw:v on:v\ntype Size w:n h:n\n"
	assert.Equal(t, want, got)
}

func TestForPrinted_LeavesOutNamesThatAreMissingOrRepeated(t *testing.T) {
	source := "function twice(n: number) { return n; }\nfunction gone(n: number) { return n; }\n"
	typed := Collect(source, parseTypeScript(t, source), false)
	printed := "function twice(n) { return n; }\nfunction twice(m) { return m; }\n"

	assert.Empty(t, ForPrinted(typed, printed, nil))
	assert.Empty(t, ForPrinted(typed, "function (", nil), "a script that does not parse places nothing")
}

func TestSidecar_WithNoTypedFunctionStillCarriesTheRecordTypes(t *testing.T) {
	assert.Equal(t, "#piko.aot-types/1\ntype Point x:n y:n\n", sidecar(nil, nil, nil, "type Point x:n y:n"))
	assert.Empty(t, sidecar(nil, nil, []string{"x"}), "number fields alone make no sidecar")
}

func TestCollect_FindsTypedFunctionsEverywhere(t *testing.T) {
	functions := Collect(collectedSource, parseTypeScript(t, collectedSource), false)

	kindsByName := make(map[string]string)
	for _, function := range functions {
		kindsByName[function.Name] = function.kinds
	}
	assert.Equal(t, "nbi", kindsByName["declared"])
	assert.Equal(t, "n", kindsByName["inner"])
	assert.Equal(t, "n", kindsByName["bound"])
	assert.Equal(t, "n", kindsByName["arrow"])
	assert.Equal(t, "n", kindsByName["asyncArrow"])
	assert.Equal(t, "n", kindsByName["area"])
	assert.Equal(t, "b", kindsByName["method"])
	assert.Equal(t, "n", kindsByName["rest"], "this and rest parameters are left out")
	assert.NotContains(t, kindsByName, "untyped")
	assert.NotContains(t, kindsByName, "generic")
	for _, name := range []string{"inIf", "inElse", "inFor", "inForIn", "inForOf", "inWhile", "inDo", "inLabel", "inTry", "inCatch", "inFinally", "each"} {
		assert.Equal(t, "n", kindsByName[name], name)
	}
}

func TestCollect_KeepsUntypedFunctionsWhenAskedForAll(t *testing.T) {
	functions := Collect(collectedSource, parseTypeScript(t, collectedSource), true)

	names := make(map[string]string)
	for _, function := range functions {
		names[function.Name] = function.kinds
	}
	assert.Equal(t, "aa", names["untyped"])
	assert.Equal(t, "a", names["single"])
	assert.Equal(t, "aaa", names["generic"])
}

func TestCollect_MarksAnExpressionArrow(t *testing.T) {
	source := "const arrow = (n: number) => n * 2;"

	functions := Collect(source, parseTypeScript(t, source), false)

	require.Len(t, functions, 1)
	assert.True(t, functions[0].expression)
	assert.Equal(t, int32(len("const arrow = (n: number) => ")), functions[0].end)
}

func TestCollect_HandlesANilTree(t *testing.T) {
	assert.Nil(t, Collect("", nil, true))
}

func TestCollector_SymbolNameOfAnUnknownSymbol(t *testing.T) {
	walker := &collector{tree: parseTypeScript(t, "")}

	assert.Empty(t, walker.symbolName(ast.Ref{SourceIndex: 0, InnerIndex: 1 << 30}))
}

func TestParamKinds_RejectsOffsetsThatAreNotAList(t *testing.T) {
	kinds, types := paramKinds("f(a)", 0)
	assert.Empty(t, kinds)
	assert.Nil(t, types)

	kinds, _ = paramKinds("f(a)", 10)
	assert.Empty(t, kinds)

	kinds, _ = paramKinds("f a", 1)
	assert.Empty(t, kinds)
}

func TestArrowKinds_HandlesEdgeInput(t *testing.T) {
	kinds, _ := arrowKinds("x", -1, 1)
	assert.Empty(t, kinds)

	kinds, _ = arrowKinds("(a: number) => a", 0, 2)
	assert.Empty(t, kinds, "a count that disagrees with the parse gives nothing")
}

func TestLexParams_RejectsUnreadableLists(t *testing.T) {
	for _, text := range []string{"x", "(a: number", "(a, {b", "(a: Map<string, number>)"} {
		kinds, _ := lexParams(text)
		if text == "(a: Map<string, number>)" {
			assert.Equal(t, "a", kinds, text)
			continue
		}
		assert.Empty(t, kinds, text)
	}
}

func TestLexParams_ReadsShiftTokensInsideGenerics(t *testing.T) {
	kinds, _ := lexParams("(a: Array<Array<number>>, b: Array<Array<Array<number>>>, c: number)")

	assert.Equal(t, "aan", kinds)
}

func TestDecodeMappings_DecodesPositionsAndOffsets(t *testing.T) {
	source := "ab\r\né😀z"

	decoded, err := decodeMappings([]byte("AAAA,CAAC;EACD,A;;"), source)

	require.NoError(t, err)
	require.Len(t, decoded, 3)
	assert.Equal(t, mapping{generated: generatedPosition{line: 0, column: 0}, offset: 0}, decoded[0])
	assert.Equal(t, mapping{generated: generatedPosition{line: 0, column: 1}, offset: 1}, decoded[1])
	assert.Equal(t, generatedPosition{line: 1, column: 2}, decoded[2].generated)
	assert.Equal(t, int32(strings.Index(source, "é")), decoded[2].offset)
}

func TestDecodeMappings_RejectsMalformedMappings(t *testing.T) {
	testCases := []struct {
		name     string
		mappings string
	}{
		{name: "newline", mappings: "AAAA\nAAAA"},
		{name: "truncated value", mappings: "AA"},
		{name: "two fields", mappings: "AC"},
		{name: "six fields", mappings: "AAAAAA"},
		{name: "byte outside the alphabet", mappings: "A!AA"},
		{name: "continuation at the end", mappings: "AAAg"},
		{name: "negative generated column", mappings: "D"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			done := make(chan error, 1)
			go func() {
				_, err := decodeMappings([]byte(testCase.mappings), "x")
				done <- err
			}()
			select {
			case err := <-done:
				assert.ErrorIs(t, err, ErrInvalidMappings)
			case <-time.After(5 * time.Second):
				require.FailNow(t, "decoding did not finish", testCase.mappings)
			}
		})
	}
}

func TestDecodeMappings_OutOfRangeLinesHaveNoOffset(t *testing.T) {
	decoded, err := decodeMappings([]byte("AAKA"), "x")

	require.NoError(t, err)
	require.Len(t, decoded, 1)
	assert.Equal(t, int32(-1), decoded[0].offset)
}

func TestDecodeMappings_IsLinearOnALongSingleLine(t *testing.T) {
	source := strings.Repeat("é", 200_000)
	var encoded []byte
	for index := range 50_000 {
		if index > 0 {
			encoded = append(encoded, ',')
		}
		encoded = sourcemapenc.AppendVLQ(encoded, 1)
		encoded = append(encoded, 'A', 'A')
		encoded = sourcemapenc.AppendVLQ(encoded, 4)
	}

	began := time.Now()
	decoded, err := decodeMappings(encoded, source)

	require.NoError(t, err)
	assert.Len(t, decoded, 50_000)
	assert.Less(t, time.Since(began), 2*time.Second)
}

// encodeAbsolute encodes mappings given as absolute generated and original
// positions, each as {generatedLine, generatedColumn, originalLine, originalColumn}.
//
// Takes positions ([][4]int) which are the mappings in generated order.
//
// Returns []byte which holds the encoded mappings.
func encodeAbsolute(t *testing.T, positions [][4]int) []byte {
	t.Helper()
	var encoded []byte
	line, column, originalLine, originalColumn := 0, 0, 0, 0
	for index, position := range positions {
		if index > 0 && position[0] == line {
			encoded = append(encoded, ',')
		}
		for line < position[0] {
			encoded = append(encoded, ';')
			line++
			column = 0
		}
		encoded = sourcemapenc.AppendVLQ(encoded, position[1]-column)
		encoded = sourcemapenc.AppendVLQ(encoded, 0)
		encoded = sourcemapenc.AppendVLQ(encoded, position[2]-originalLine)
		encoded = sourcemapenc.AppendVLQ(encoded, position[3]-originalColumn)
		column, originalLine, originalColumn = position[1], position[2], position[3]
	}
	return encoded
}

func TestSidecarFromMappings_PlacesFunctionsByTheirMappings(t *testing.T) {
	source := "function f(n: number) {\n  return n;\n}\nconst g = (b: boolean) => b;\n"
	functions := Collect(source, parseTypeScript(t, source), false)
	require.Len(t, functions, 2)
	encoded := encodeAbsolute(t, [][4]int{{0, 0, 0, 0}, {1, 2, 1, 2}, {2, 0, 2, 0}, {3, 10, 3, 10}, {3, 26, 3, 26}})

	got, err := SidecarFromMappings(functions, encoded, source, []string{"x"}, "type P x:n")

	require.NoError(t, err)
	assert.Equal(t, "#piko.aot-types/1\nfn 1 1 3 1 n\nfn 4 11 4 27 b\nfield x n\ntype P x:n\n", got)
}

func TestSidecarFromMappings_ReportsBadMappings(t *testing.T) {
	_, err := SidecarFromMappings(nil, []byte("!"), "x", nil)

	assert.ErrorIs(t, err, ErrInvalidMappings)
}

func TestGeneratedPosition_OrdersByLineThenColumn(t *testing.T) {
	assert.True(t, generatedPosition{line: 0, column: 5}.before(generatedPosition{line: 1, column: 0}))
	assert.True(t, generatedPosition{line: 1, column: 1}.before(generatedPosition{line: 1, column: 2}))
	assert.False(t, generatedPosition{line: 1, column: 2}.before(generatedPosition{line: 1, column: 2}))
	assert.False(t, generatedPosition{line: 2, column: 0}.before(generatedPosition{line: 1, column: 9}))
}

func FuzzDecodeMappings(f *testing.F) {
	for _, seed := range []string{"AAAA", "AAAA;AACA,EAAE", "AA", "AAAA\nAAAA", "gggggggggA", ";;,", "AAAAA"} {
		f.Add([]byte(seed), "line one\nline é😀 two\r\nthree")
	}
	f.Fuzz(func(t *testing.T, data []byte, source string) {
		decoded, err := decodeMappings(data, source)
		if err != nil {
			require.ErrorIs(t, err, ErrInvalidMappings)
			return
		}
		for _, decodedMapping := range decoded {
			require.GreaterOrEqual(t, decodedMapping.offset, int32(-1))
			require.LessOrEqual(t, int(decodedMapping.offset), len(source))
		}
	})
}
