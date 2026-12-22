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
package generator_adapters

import (
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	foreignObjectSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100">` +
		`<defs><linearGradient id="fade"><stop offset="0"/></linearGradient></defs>` +
		`<rect width="100" height="100" fill="url(#fade)"/>` +
		`<foreignObject width="100" height="20"><div xmlns="http://www.w3.org/1999/xhtml" ` +
		`style="font-family: &quot;Architects Daughter&quot;; overflow-wrap: normal;">Label</div></foreignObject>` +
		`</svg>`

	gradientSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100">` +
		`<defs><linearGradient id="fade"><stop offset="0"/></linearGradient></defs>` +
		`<rect width="100" height="100" fill="url(#fade)" style="font-family: &quot;Serif&quot;"/>` +
		`</svg>`

	gradientSVGWithUnescapedQuotes = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100">` +
		`<defs><linearGradient id="fade"><stop offset="0"/></linearGradient></defs>` +
		`<rect width="100" height="100" fill="url(#fade)" style="font-family: "Serif""/>` +
		`</svg>`
)

func TestSVGHasForeignObject(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name string
		raw  string
		want bool
	}{
		{name: "svg element name", raw: `<svg><foreignObject/></svg>`, want: true},
		{name: "lower case", raw: `<svg><foreignobject/></svg>`, want: true},
		{name: "namespace prefix", raw: `<svg:svg><svg:foreignObject/></svg:svg>`, want: true},
		{name: "marker at the very end", raw: `foreignObject`, want: true},
		{name: "plain svg", raw: `<svg><path d="M0 0"/></svg>`, want: false},
		{name: "truncated marker at the end", raw: `<svg><foreignObjec`, want: false},
		{name: "many f bytes", raw: `ffffffffff fill="#fff" font-family="f"`, want: false},
		{name: "empty", raw: ``, want: false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, testCase.want, svgHasForeignObject([]byte(testCase.raw)))
		})
	}
}

func TestBuildSVGEntry_AnSVGWithAForeignObjectIsNotMinified(t *testing.T) {
	t.Parallel()

	adapter, err := NewSVGCatalogueAdapter(openTestReadOnlySandbox(t, t.TempDir()))
	require.NoError(t, err)
	var minifyCalls atomic.Int64
	adapter.minifyFunc = func(input []byte) ([]byte, error) {
		minifyCalls.Add(1)
		return input, nil
	}

	entry := adapter.buildSVGEntry(t.Context(), "diagrams/flow", "diagrams/flow.svg", []byte(foreignObjectSVG), "digest-fo")

	assert.True(t, entry.Valid)
	assert.Zero(t, minifyCalls.Load(), "the minifier mangles XHTML inside a foreignObject, so it is never run on one")
	assert.Contains(t, entry.SymbolMarkup, `&quot;Architects Daughter&quot;`, "escaped quotes inside the XHTML style survive")
	assert.Contains(t, entry.SymbolMarkup, `overflow-wrap: normal;`, "the XHTML inline CSS is unchanged")
	assert.NotContains(t, entry.SymbolMarkup, `id="fade"`, "the gradient id is namespaced, so the symbol was rewritten, not copied verbatim")
}

func TestBuildSVGEntry_TheRealMinifierKeepsAForeignObjectIntact(t *testing.T) {
	t.Parallel()

	adapter, err := NewSVGCatalogueAdapter(openTestReadOnlySandbox(t, t.TempDir()))
	require.NoError(t, err)

	entry := adapter.buildSVGEntry(t.Context(), "diagrams/flow", "diagrams/flow.svg", []byte(foreignObjectSVG), "digest-fo-real")

	assert.True(t, entry.Valid)
	assert.Contains(t, entry.SymbolMarkup, `&quot;Architects Daughter&quot;`)
	assert.NotContains(t, entry.SymbolMarkup, `id="fade"`)
}

func TestBuildSVGEntry_UsesTheUnminifiedSVGWhenOnlyTheMinifiedFormCannotBeSymbolised(t *testing.T) {
	t.Parallel()

	adapter, err := NewSVGCatalogueAdapter(openTestReadOnlySandbox(t, t.TempDir()))
	require.NoError(t, err)
	adapter.minifyFunc = func(_ []byte) ([]byte, error) {
		return []byte(gradientSVGWithUnescapedQuotes), nil
	}

	entry := adapter.buildSVGEntry(t.Context(), "icons/fade", "icons/fade.svg", []byte(gradientSVG), "digest-fade")

	assert.True(t, entry.Valid)
	assert.Contains(t, entry.SymbolMarkup, `&quot;Serif&quot;`, "the symbol comes from the unminified source")
	assert.NotContains(t, entry.SymbolMarkup, `id="fade"`, "the unminified source was rewritten, not copied verbatim")
}
