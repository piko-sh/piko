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

package generator_domain

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/generator/generator_dto"
)

func TestPKScriptArtefactID(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		pagePath string
		wantID   string
		wantErr  bool
	}{
		{name: "page with suffix", pagePath: "pages/checkout.pk", wantID: "pk-js/pages/checkout.js"},
		{name: "page without suffix", pagePath: "pages/checkout", wantID: "pk-js/pages/checkout.js"},
		{name: "nested partial", pagePath: "partials/shop/cart", wantID: "pk-js/partials/shop/cart.js"},
		{name: "dotted name", pagePath: "pk/actions.gen", wantID: "pk-js/pk/actions.gen.js"},
		{name: "single element", pagePath: "index.pk", wantID: "pk-js/index.js"},
		{name: "empty", pagePath: "", wantErr: true},
		{name: "suffix only", pagePath: ".pk", wantErr: true},
		{name: "root", pagePath: ".", wantErr: true},
		{name: "leading dot element", pagePath: "./pages/checkout", wantErr: true},
		{name: "inner dot element", pagePath: "pages/./checkout", wantErr: true},
		{name: "empty element", pagePath: "pages//checkout", wantErr: true},
		{name: "trailing separator", pagePath: "pages/", wantErr: true},
		{name: "parent element", pagePath: "pages/x/../checkout", wantErr: true},
		{name: "parent traversal", pagePath: "../outside", wantErr: true},
		{name: "absolute", pagePath: "/abs/page.pk", wantErr: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			artefactID, err := pkScriptArtefactID(testCase.pagePath)
			if testCase.wantErr {
				require.ErrorIs(t, err, errInvalidPKScriptPath)
				assert.Empty(t, artefactID)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, testCase.wantID, artefactID)
		})
	}
}

func TestPKScriptCompiler_Compile(t *testing.T) {
	t.Parallel()

	compiler := NewPKScriptCompiler()

	compiled, err := compiler.Compile(t.Context(), PKScriptSource{
		Target:     generator_dto.PageScriptTarget(),
		Source:     "const greet = (name: string): string => `hello ${name}`;\n",
		PagePath:   "pages/index.pk",
		ModuleName: "example.com/site",
	})

	require.NoError(t, err)
	assert.Equal(t, "pk-js/pages/index.js", compiled.ID)
	assert.Contains(t, string(compiled.Code), "greet")
	assert.NotContains(t, string(compiled.Code), ": string")
}

func TestPKScriptCompiler_CompileIsTransformThenTranspile(t *testing.T) {
	t.Parallel()

	source := "export function increment() { return 1; }\n"
	target := generator_dto.PartialScriptTarget("cart")

	transformed, err := transformPKSource(t.Context(), source, target)
	require.NoError(t, err)
	transpiled, err := NewJSTranspiler().Transpile(t.Context(), transformed, TranspileOptions{
		Filename:   "cart.ts",
		ModuleName: "example.com/site",
		Minify:     false,
	})
	require.NoError(t, err)

	compiled, err := NewPKScriptCompiler().Compile(t.Context(), PKScriptSource{
		Target:     target,
		Source:     source,
		PagePath:   "partials/cart",
		ModuleName: "example.com/site",
	})

	require.NoError(t, err)
	assert.Equal(t, transpiled.Code, string(compiled.Code))
}

func TestPKScriptCompiler_BlankSourceYieldsNoArtefact(t *testing.T) {
	t.Parallel()

	for _, source := range []string{"", "  \n\t "} {
		compiled, err := NewPKScriptCompiler().Compile(t.Context(), PKScriptSource{
			Target:     generator_dto.PageScriptTarget(),
			Source:     source,
			PagePath:   "",
			ModuleName: "m",
		})
		require.NoError(t, err)
		assert.Equal(t, CompiledScript{}, compiled)
	}
}

func TestPKScriptCompiler_Errors(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		wantIs      error
		name        string
		source      string
		pagePath    string
		wantMessage string
		target      generator_dto.ClientScriptTarget
	}{
		{
			name:     "invalid path",
			source:   "const x = 1;\n",
			pagePath: "../escape",
			target:   generator_dto.PageScriptTarget(),
			wantIs:   errInvalidPKScriptPath,
		},
		{
			name:     "invalid target",
			source:   "const x = 1;\n",
			pagePath: "pages/index",
			target:   generator_dto.ClientScriptTarget{},
			wantIs:   generator_dto.ErrInvalidClientScriptTarget,
		},
		{
			name:        "parse error names the page",
			source:      "const x: number = ;",
			pagePath:    "pages/index",
			target:      generator_dto.PageScriptTarget(),
			wantMessage: "transpiling PK JS for pages/index",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			compiled, err := NewPKScriptCompiler().Compile(t.Context(), PKScriptSource{
				Target:     testCase.target,
				Source:     testCase.source,
				PagePath:   testCase.pagePath,
				ModuleName: "m",
			})
			require.Error(t, err)
			assert.Equal(t, CompiledScript{}, compiled)
			if testCase.wantIs != nil {
				require.ErrorIs(t, err, testCase.wantIs)
			}
			if testCase.wantMessage != "" {
				assert.Contains(t, err.Error(), testCase.wantMessage)
			}
		})
	}
}

func TestPKScriptSource_ContentHash(t *testing.T) {
	t.Parallel()

	base := PKScriptSource{
		Target:     generator_dto.PageScriptTarget(),
		Source:     "const x = 1;\n",
		PagePath:   "pages/index",
		ModuleName: "m",
	}
	same := base

	assert.Equal(t, base.ContentHash(), same.ContentHash())
	assert.Len(t, base.ContentHash(), 16)

	variants := []PKScriptSource{
		{Target: base.Target, Source: "const y = 1;\n", PagePath: base.PagePath, ModuleName: base.ModuleName},
		{Target: base.Target, Source: base.Source, PagePath: "pages/other", ModuleName: base.ModuleName},
		{Target: base.Target, Source: base.Source, PagePath: base.PagePath, ModuleName: "n"},
		{Target: generator_dto.ModuleScriptTarget(), Source: base.Source, PagePath: base.PagePath, ModuleName: base.ModuleName},
		{Target: generator_dto.PartialScriptTarget("a"), Source: base.Source, PagePath: base.PagePath, ModuleName: base.ModuleName},
		{Target: generator_dto.PartialScriptTarget("b"), Source: base.Source, PagePath: base.PagePath, ModuleName: base.ModuleName},
		{Target: base.Target.WithScopeToken("s4k9a"), Source: base.Source, PagePath: base.PagePath, ModuleName: base.ModuleName},
		{Target: base.Target.WithScopeToken("b2x1c"), Source: base.Source, PagePath: base.PagePath, ModuleName: base.ModuleName},
		{Target: generator_dto.PartialScriptTarget("a").WithScopeToken("s4k9a"), Source: base.Source, PagePath: base.PagePath, ModuleName: base.ModuleName},
		{Target: base.Target, Source: "const x = 1;\n\x00", PagePath: "", ModuleName: base.ModuleName},
	}
	seen := map[string]int{base.ContentHash(): -1}
	for index, variant := range variants {
		hash := variant.ContentHash()
		previous, duplicate := seen[hash]
		assert.False(t, duplicate, "variant %d hashes like %d", index, previous)
		seen[hash] = index
	}
}

func TestPKScriptCompiler_RemembersCompiledScripts(t *testing.T) {
	t.Parallel()

	source := PKScriptSource{Source: "export function go() { return 1; }\n", PagePath: "pages/index", ModuleName: "m", Target: generator_dto.PageScriptTarget()}
	other := source
	other.Source += "go();\n"
	tests := []struct {
		name           string
		second         PKScriptSource
		options        []PKScriptCompilerOption
		wantTranspiles int
	}{
		{name: "the same inputs are transpiled once", second: source, wantTranspiles: 1},
		{name: "other inputs are transpiled again", second: other, wantTranspiles: 2},
		{name: "a script larger than the memo is transpiled every time", second: source, options: []PKScriptCompilerOption{WithCompileMemoBytes(8)}, wantTranspiles: 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			compiler := NewPKScriptCompiler(tc.options...)
			transpiles := 0
			transpile := compiler.transpile
			compiler.transpile = func(ctx context.Context, source string, options TranspileOptions) (*TranspileResult, error) {
				transpiles++
				return transpile(ctx, source, options)
			}

			first, err := compiler.Compile(t.Context(), source)
			require.NoError(t, err)
			second, err := compiler.Compile(t.Context(), tc.second)
			require.NoError(t, err)

			assert.Equal(t, tc.wantTranspiles, transpiles)
			if tc.second == source {
				assert.Equal(t, first, second)
			}
		})
	}
}

func TestPKScriptCompiler_ScopeTokenInvalidatesMemoAndEmitsPartialID(t *testing.T) {
	t.Parallel()

	compiler := NewPKScriptCompiler()
	transpiles := 0
	transpile := compiler.transpile
	compiler.transpile = func(ctx context.Context, source string, options TranspileOptions) (*TranspileResult, error) {
		transpiles++
		return transpile(ctx, source, options)
	}

	withoutToken := PKScriptSource{
		Target:     generator_dto.PartialScriptTarget("widgets/card"),
		Source:     "export function open() { return 1; }\n",
		PagePath:   "partials/widgets/card",
		ModuleName: "example.com/site",
	}
	firstToken := withoutToken
	firstToken.Target = withoutToken.Target.WithScopeToken("s4k9a")
	secondToken := withoutToken
	secondToken.Target = withoutToken.Target.WithScopeToken("b2x1c")

	assert.NotEqual(t, withoutToken.ContentHash(), firstToken.ContentHash())
	assert.NotEqual(t, firstToken.ContentHash(), secondToken.ContentHash())

	compiledWithout, err := compiler.Compile(t.Context(), withoutToken)
	require.NoError(t, err)
	compiledFirst, err := compiler.Compile(t.Context(), firstToken)
	require.NoError(t, err)
	compiledSecond, err := compiler.Compile(t.Context(), secondToken)
	require.NoError(t, err)

	assert.Equal(t, 3, transpiles)
	assert.NotContains(t, string(compiledWithout.Code), "__PARTIAL_ID__")
	assert.Contains(t, string(compiledFirst.Code), `export const __PARTIAL_ID__ = "s4k9a";`)
	assert.Contains(t, string(compiledSecond.Code), `export const __PARTIAL_ID__ = "b2x1c";`)
	assert.NotEqual(t, compiledFirst.Code, compiledSecond.Code)
}
