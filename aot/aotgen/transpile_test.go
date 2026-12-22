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

package aotgen

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/json"
	"piko.sh/piko/aot"
	"piko.sh/piko/aot/aotgen/internal/sourcedebug"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/sourcemapenc"
)

const (
	// aotTypesSample has a typed function of every form the sidecar reads, and
	// functions it must leave out.
	aotTypesSample = `import { thing } from "./thing";

interface Point {
  x: number;
  y: number;
}

export function scale(p: Point, by: number, round: boolean): Point {
  const k: number = by * 2;
  return { x: p.x * k, y: round ? Math.round(p.y) : p.y };
}

function untyped(a, b: string) { return a + b; }

const area = (w: number, h: number): number => w * h;

const lerp = function (a: number, b: number, t: number = 0.5) {
  return a + (b - a) * t;
};

export default function (this: Window, n: number, ...rest: number[]) {
  const inner = (q: number) => { return q + n; };
  return inner(n) + rest.length;
}

type i32 = number;

function at(row: i32, col: i32): i32 {
  return row * 8 + col;
}

class Grid {
  cell(i: number, j: number, opts?: { wrap: boolean }): number {
    return i * 10 + j;
  }
}

export const user = thing(new Grid().cell(1, 2), area(2, 3), lerp(1, 2), scale({ x: 1, y: 2 }, 3, true), at(1, 2));
`
)

// sidecarFunction is one function line of a sidecar.
type sidecarFunction struct {
	// kinds holds the parameter kinds.
	kinds string

	// startLine is the 1-based line where the function starts.
	startLine int

	// endLine is the 1-based line where the function ends.
	endLine int
}

// parsedSidecar is a sidecar split into its kinds of line.
type parsedSidecar struct {
	// functions holds the function lines.
	functions []sidecarFunction

	// fields holds the names of the number field lines.
	fields []string

	// records holds the record type lines.
	records []string

	// recordParameters holds the record parameter lines, without their prefix.
	recordParameters []string
}

// captureContext returns a context under which source maps and sidecars are built.
//
// Returns context.Context which has capture on.
func captureContext(t *testing.T) context.Context {
	t.Helper()
	return sourcedebug.WithDirectory(t.Context(), t.TempDir())
}

// parseSidecar splits a sidecar into its kinds of line.
//
// Takes sidecar (string) which is the sidecar text.
//
// Returns parsedSidecar which holds the lines by kind.
func parseSidecar(t *testing.T, sidecar string) parsedSidecar {
	t.Helper()
	var parsed parsedSidecar
	header, sidecar, ok := strings.Cut(sidecar, "\n")
	require.True(t, ok)
	require.Equal(t, "#"+aot.TypesSchema, header)
	for line := range strings.SplitSeq(strings.TrimSpace(sidecar), "\n") {
		if name, ok := strings.CutPrefix(line, "field "); ok {
			parsed.fields = append(parsed.fields, name)
			continue
		}
		if strings.HasPrefix(line, "type ") {
			parsed.records = append(parsed.records, line)
			continue
		}
		if rest, ok := strings.CutPrefix(line, "rec "); ok {
			parsed.recordParameters = append(parsed.recordParameters, rest)
			continue
		}
		var function sidecarFunction
		var startColumn, endColumn int
		_, err := fmt.Sscanf(line, "fn %d %d %d %d %s", &function.startLine, &startColumn, &function.endLine, &endColumn, &function.kinds)
		require.NoError(t, err, line)
		require.False(t, function.endLine < function.startLine || (function.endLine == function.startLine && endColumn < startColumn), "the range of %q runs backwards", line)
		parsed.functions = append(parsed.functions, function)
	}
	return parsed
}

func TestTranspile_WritesTheTypeSidecarOfEveryTypedFunction(t *testing.T) {
	result, err := generator_domain.NewJSTranspiler().Transpile(captureContext(t), aotTypesSample, generator_domain.TranspileOptions{Filename: "sample.ts"})
	require.NoError(t, err)

	parsed := parseSidecar(t, result.AOTTypes)

	assert.Equal(t, []string{"type Point x:n y:n"}, parsed.records)
	require.Len(t, parsed.recordParameters, 1)
	assert.True(t, strings.HasSuffix(parsed.recordParameters[0], " 0 Point"), parsed.recordParameters[0])
	assert.Equal(t, []string{"x n", "y n"}, parsed.fields)
	kinds := map[string]bool{}
	for _, function := range parsed.functions {
		kinds[function.kinds] = true
	}
	for _, want := range []string{"anb", "nn", "nna", "n", "ii"} {
		assert.True(t, kinds[want], "no function with kinds %q in\n%s", want, result.AOTTypes)
	}
	assert.Len(t, parsed.functions, 7, result.AOTTypes)
}

func TestTranspile_PlacesEachFunctionWhereTheEmittedScriptHasIt(t *testing.T) {
	result, err := generator_domain.NewJSTranspiler().Transpile(captureContext(t), aotTypesSample, generator_domain.TranspileOptions{Filename: "sample.ts"})
	require.NoError(t, err)
	code := strings.Split(result.Code, "\n")
	parsed := parseSidecar(t, result.AOTTypes)

	for marker, kinds := range map[string]string{
		"const k = by * 2":   "anb",
		"return a + (b - a)": "nna",
		"return i * 10 + j":  "nna",
		"return q + n":       "n",
	} {
		at := -1
		for index, line := range code {
			if strings.Contains(line, marker) {
				at = index + 1
			}
		}
		require.Positive(t, at, "%q is not in the emitted script", marker)
		found := false
		for _, function := range parsed.functions {
			if function.kinds == kinds && function.startLine <= at && at <= function.endLine {
				found = true
			}
		}
		assert.True(t, found, "no %q range holds line %d (%q)", kinds, at, marker)
	}
}

func TestTranspile_BuildsASourceMapOfTheTypeScript(t *testing.T) {
	result, err := generator_domain.NewJSTranspiler().Transpile(captureContext(t), aotTypesSample, generator_domain.TranspileOptions{Filename: "sample.ts"})
	require.NoError(t, err)

	var document sourcemapenc.Document
	require.NoError(t, json.Unmarshal([]byte(result.SourceMap), &document))
	assert.Equal(t, []string{"sample.ts"}, document.Sources)
	assert.Equal(t, []string{aotTypesSample}, document.SourcesContent)
	assert.NotEmpty(t, document.Mappings)
}

func TestTranspile_WritesNoSidecarOrMapUnlessANativeBuildAsks(t *testing.T) {
	result, err := generator_domain.NewJSTranspiler().Transpile(t.Context(), aotTypesSample, generator_domain.TranspileOptions{Filename: "sample.ts"})
	require.NoError(t, err)

	assert.Empty(t, result.AOTTypes)
	assert.Empty(t, result.SourceMap)
}
