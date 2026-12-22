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
	"fmt"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/aot"
	"piko.sh/piko/aot/aotgen/internal/sourcedebug"
	"piko.sh/piko/internal/compiler/compiler_domain"
	"strings"
	"testing"
)

const (
	// componentWithTypes has typed functions the printed component keeps by name, an
	// untyped function that is left out, and a number field.
	componentWithTypes = `<template name="pp-typed">
  <div p-text="state.label"></div>
</template>

<script lang="ts">
  interface Point {
    x: number;
  }

  const state = {
    label: 'none' as string,
  };

  function pad(n: number, wide: boolean): string {
    return wide ? String(n).padStart(4, '0') : String(n);
  }

  function scale(p: Point, by: number): number {
    return p.x * by;
  }

  function untyped(a, b) {
    return a + b;
  }
</script>
`
)

// sidecarFunctionLine matches one function line of a sidecar.
//
// Takes line (string) which is the sidecar line.
//
// Returns startLine (int) which is the function's start line.
// Returns kinds (string) which holds its parameter kinds.
// Returns ok (bool) which is true when line is a function line.
func sidecarFunctionLine(line string) (startLine int, kinds string, ok bool) {
	var startColumn, endLine, endColumn int
	count, err := fmt.Sscanf(line, "fn %d %d %d %d %s", &startLine, &startColumn, &endLine, &endColumn, &kinds)
	return startLine, kinds, err == nil && count == 5
}

func TestCompileSFC_WritesTheTypeSidecarOfANativeBuild(t *testing.T) {
	ctx := captureContext(t)

	artefact, err := compiler_domain.NewSFCCompiler("example.com/x", nil).CompileSFC(ctx, "pp-typed.pkc", []byte(componentWithTypes))

	require.NoError(t, err)
	sidecar := artefact.Files[artefact.BaseJSPath+aot.TypesSuffix]
	require.NotEmpty(t, sidecar)
	script := strings.Split(artefact.Files[artefact.BaseJSPath], "\n")
	for name, wantKinds := range map[string]string{"pad": "nb", "scale": "an"} {
		at := -1
		for index, line := range script {
			if strings.Contains(line, "function "+name+"(") {
				at = index + 1
			}
		}
		require.Positive(t, at, name)
		found := false
		for line := range strings.SplitSeq(sidecar, "\n") {
			if startLine, kinds, ok := sidecarFunctionLine(line); ok && kinds == wantKinds && startLine == at {
				found = true
			}
		}
		assert.True(t, found, "no %s (%s) line at %d in\n%s", name, wantKinds, at, sidecar)
	}
	assert.Contains(t, sidecar, "field x n")
}

func TestCompileSFC_WritesNoSidecarUnlessANativeBuildAsks(t *testing.T) {
	artefact, err := compiler_domain.NewSFCCompiler("example.com/x", nil).CompileSFC(t.Context(), "pp-typed.pkc", []byte(componentWithTypes))

	require.NoError(t, err)
	assert.NotContains(t, artefact.Files, artefact.BaseJSPath+aot.TypesSuffix)
}

func TestComponentSidecar_IsEmptyForAScriptThatDoesNotParseOrHasNoTypes(t *testing.T) {
	assert.Empty(t, sourcedebug.NewRecorder(t.TempDir()).ComponentTypes("function (", "function x() {}"))
	assert.Empty(t, sourcedebug.NewRecorder(t.TempDir()).ComponentTypes("function plain(a, b) { return a + b; }", "function plain(a, b) { return a + b; }"))
}
