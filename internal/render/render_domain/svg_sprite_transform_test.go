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

package render_domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/ast/ast_domain"
)

func TestComputeSymbolAndDefs_FastPathPlainIcon(t *testing.T) {
	t.Parallel()

	data := &ParsedSvgData{
		InnerHTML: `<path d="M0 0"/>`,
		Attributes: []ast_domain.HTMLAttribute{
			{Name: "viewBox", Value: "0 0 24 24"},
		},
	}

	symbol, defs, fellBack := ComputeSymbolAndDefs("icon", data)

	assert.False(t, fellBack)
	assert.Equal(t, `<symbol id="icon" viewBox="0 0 24 24"><path d="M0 0"/></symbol>`, symbol)
	assert.Empty(t, defs, "plain icon has no hoisted defs")
}

func TestComputeSymbolAndDefs_HoistsGradient(t *testing.T) {
	t.Parallel()

	data := &ParsedSvgData{
		InnerHTML: `<defs><linearGradient id="paint0"><stop/></linearGradient></defs><path fill="url(#paint0)"/>`,
		Attributes: []ast_domain.HTMLAttribute{
			{Name: "viewBox", Value: "0 0 24 24"},
		},
	}

	symbol, defs, fellBack := ComputeSymbolAndDefs("icon", data)

	assert.False(t, fellBack)
	assert.Contains(t, symbol, `<symbol id="icon" viewBox="0 0 24 24"><path fill="url(#`)
	assert.Contains(t, symbol, `-paint0)"/></symbol>`)
	assert.Contains(t, defs, `<linearGradient id="`)
	assert.Contains(t, defs, `-paint0"><stop/></linearGradient>`)
}

func TestComputeSymbolAndDefs_HandlesNilData(t *testing.T) {
	t.Parallel()

	symbol, defs, fellBack := ComputeSymbolAndDefs("icon", nil)
	assert.Empty(t, symbol)
	assert.Empty(t, defs)
	assert.False(t, fellBack)
}

func TestComputeSymbolAndDefs_EscapesSymbolIdentifier(t *testing.T) {
	t.Parallel()

	data := &ParsedSvgData{
		InnerHTML: `<path fill="url(#g)"/><linearGradient id="g"><stop/></linearGradient>`,
	}

	symbol, _, fellBack := ComputeSymbolAndDefs(`icon<script>`, data)
	assert.False(t, fellBack)
	assert.Contains(t, symbol, `<symbol id="icon&lt;script&gt;">`)
}

func TestComputeSymbolAndDefs_DistinctPrefixesAvoidCollision(t *testing.T) {
	t.Parallel()

	inner := `<defs><linearGradient id="paint0_linear"><stop/></linearGradient></defs><path fill="url(#paint0_linear)"/>`

	_, defsA, fellBackA := ComputeSymbolAndDefs("icon-a", &ParsedSvgData{InnerHTML: inner})
	_, defsB, fellBackB := ComputeSymbolAndDefs("icon-b", &ParsedSvgData{InnerHTML: inner})

	require.False(t, fellBackA)
	require.False(t, fellBackB)
	assert.NotEqual(t, defsA, defsB)
	assert.NotContains(t, defsA, `id="paint0_linear"`, "raw colliding id must not survive")
	assert.NotContains(t, defsB, `id="paint0_linear"`, "raw colliding id must not survive")
}

func TestComputeSymbolAndDefs_FallsBackOnMalformedSVG(t *testing.T) {
	t.Parallel()

	inner := `<defs><linearGradient id="g"><stop/></defs>`
	symbol, defs, fellBack := ComputeSymbolAndDefs("broken", &ParsedSvgData{InnerHTML: inner})

	assert.True(t, fellBack)
	assert.Empty(t, defs)
	assert.Equal(t, `<symbol id="broken">`+inner+`</symbol>`, symbol)
}

func TestComputeSymbolAndDefs_FormatsSymbol(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name       string
		id         string
		parsedData *ParsedSvgData
		expected   []string
	}{
		{
			name: "basic symbol with viewBox",
			id:   "test-icon",
			parsedData: &ParsedSvgData{
				InnerHTML: `<path d="M0 0"/>`,
				Attributes: []ast_domain.HTMLAttribute{
					{Name: "viewBox", Value: "0 0 24 24"},
				},
			},
			expected: []string{
				`<symbol id="test-icon"`,
				`viewBox="0 0 24 24"`,
				`<path d="M0 0"/>`,
				`</symbol>`,
			},
		},
		{
			name: "symbol without viewBox",
			id:   "no-viewbox",
			parsedData: &ParsedSvgData{
				InnerHTML:  `<rect width="10" height="10"/>`,
				Attributes: []ast_domain.HTMLAttribute{},
			},
			expected: []string{
				`<symbol id="no-viewbox">`,
				`<rect width="10" height="10"/>`,
				`</symbol>`,
			},
		},
		{
			name: "escapes special characters in ID",
			id:   `icon<script>`,
			parsedData: &ParsedSvgData{
				InnerHTML: `<path/>`,
				Attributes: []ast_domain.HTMLAttribute{
					{Name: "viewBox", Value: "0 0 24 24"},
				},
			},
			expected: []string{
				`&lt;script&gt;`,
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			result, _, _ := ComputeSymbolAndDefs(testCase.id, testCase.parsedData)
			for _, want := range testCase.expected {
				assert.Contains(t, result, want)
			}
		})
	}
}

func TestComputeSymbolAndDefs_HandlesEmptyInnerHTML(t *testing.T) {
	t.Parallel()

	parsedData := &ParsedSvgData{
		InnerHTML: "",
		Attributes: []ast_domain.HTMLAttribute{
			{Name: "viewBox", Value: "0 0 24 24"},
		},
	}

	result, _, _ := ComputeSymbolAndDefs("empty-svg", parsedData)

	assert.Contains(t, result, `<symbol id="empty-svg"`)
	assert.Contains(t, result, `</symbol>`)
}

func TestComputeSymbolAndDefs_HandlesNoViewBox(t *testing.T) {
	t.Parallel()

	parsedData := &ParsedSvgData{
		InnerHTML: `<path d="M0 0"/>`,
		Attributes: []ast_domain.HTMLAttribute{
			{Name: "width", Value: "24"},
			{Name: "height", Value: "24"},
		},
	}

	result, _, _ := ComputeSymbolAndDefs("no-viewbox", parsedData)

	assert.Contains(t, result, `<symbol id="no-viewbox">`)
	assert.NotContains(t, result, `viewBox=`)
	assert.Contains(t, result, `<path d="M0 0"/>`)
}

func TestComputeSymbolAndDefs_EscapesViewBoxValue(t *testing.T) {
	t.Parallel()

	parsedData := &ParsedSvgData{
		InnerHTML: `<path/>`,
		Attributes: []ast_domain.HTMLAttribute{
			{Name: "viewBox", Value: `0 0 24" onload="alert(1)`},
		},
	}

	result, _, _ := ComputeSymbolAndDefs("xss-test", parsedData)

	assert.Contains(t, result, "&quot;")
	assert.Contains(t, result, `viewBox="0 0 24&quot; onload=&quot;alert(1)"`)
}
