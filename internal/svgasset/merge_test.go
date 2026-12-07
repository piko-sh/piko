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

package svgasset

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMergeSVGAttributes_AndFormatting(t *testing.T) {
	t.Parallel()

	t.Run("merges classes deduplicated first then non-overridden root then user", func(t *testing.T) {
		t.Parallel()

		rootAttributes := []Attr{
			{Name: "xmlns", Value: "http://www.w3.org/2000/svg"},
			{Name: "viewBox", Value: "0 0 24 24"},
			{Name: "fill", Value: "none"},
			{Name: "class", Value: "lucide lucide-check"},
			{Name: "stroke", Value: "currentColor"},
		}
		userAttributes := []Attr{
			{Name: "src", Value: "icons/check.svg"},
			{Name: "piko:svg", Value: ""},
			{Name: "class", Value: "icon lucide-check   big"},
			{Name: "fill", Value: "currentColor"},
			{Name: "aria-hidden", Value: "true"},
		}

		merged := MergeSVGAttributes(rootAttributes, userAttributes)
		assert.Equal(t, []Attr{
			{Name: "class", Value: "lucide lucide-check icon big"},
			{Name: "xmlns", Value: "http://www.w3.org/2000/svg"},
			{Name: "viewBox", Value: "0 0 24 24"},
			{Name: "stroke", Value: "currentColor"},
			{Name: "fill", Value: "currentColor"},
			{Name: "aria-hidden", Value: "true"},
		}, merged)

		formatted := FormatMergedSVGAttributes(rootAttributes, userAttributes)
		assert.Equal(
			t,
			` class="lucide lucide-check icon big" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" stroke="currentColor" fill="currentColor" aria-hidden="true"`,
			formatted,
		)

		markup := FormatUseMarkup("icons/check.svg", rootAttributes, userAttributes)
		assert.Equal(
			t,
			`<svg class="lucide lucide-check icon big" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" stroke="currentColor" fill="currentColor" aria-hidden="true"><use href="#icons/check.svg"></use></svg>`,
			markup,
		)
	})

	t.Run("empty attributes yield nil slice and bare use markup", func(t *testing.T) {
		t.Parallel()

		userAttributes := []Attr{
			{Name: "src", Value: "icon.svg"},
			{Name: "piko:svg", Value: ""},
		}
		assert.Nil(t, MergeSVGAttributes(nil, userAttributes))
		assert.Equal(t, "", FormatMergedSVGAttributes(nil, userAttributes))
		assert.Equal(t, `<svg><use href="#icon.svg"></use></svg>`, FormatUseMarkup("icon.svg", nil, userAttributes))
	})

	t.Run("user style overrides root style", func(t *testing.T) {
		t.Parallel()

		rootAttributes := []Attr{{Name: "style", Value: "color:red"}}
		userAttributes := []Attr{{Name: "style", Value: "color:blue"}}
		assert.Equal(t, []Attr{{Name: "style", Value: "color:blue"}}, MergeSVGAttributes(rootAttributes, userAttributes))
	})

	t.Run("FormatUseMarkupEscaped does not double escape", func(t *testing.T) {
		t.Parallel()

		escaped := FormatEscapedArtefactID(`icon<script>`)
		markup := FormatUseMarkupEscaped(escaped, ` viewBox="0 0 24 24"`)
		assert.Equal(t, `<svg viewBox="0 0 24 24"><use href="#icon&lt;script&gt;"></use></svg>`, markup)
	})

	t.Run("appendMergedSVGAttributes appends to existing buffer", func(t *testing.T) {
		t.Parallel()

		destination := []byte("<svg")
		destination = appendMergedSVGAttributes(destination, []Attr{{Name: "viewBox", Value: "0 0 24 24"}}, []Attr{{Name: "class", Value: "a"}})
		assert.Equal(t, `<svg class="a" viewBox="0 0 24 24"`, string(destination))
	})

	t.Run("escapes single-quoted root attribute breakout and special characters", func(t *testing.T) {
		t.Parallel()

		parsed, err := Parse([]byte(`<svg viewBox="0 0 24 24" data-x='"><script>alert(1)</script>' data-y="a &amp; b"><path/></svg>`))
		require.NoError(t, err)

		formatted := FormatMergedSVGAttributes(parsed.RootAttributes, []Attr{{Name: "data-u", Value: `"<>&'`}})
		assert.Equal(
			t,
			` viewBox="0 0 24 24" data-x="&quot;&gt;&lt;script&gt;alert(1)&lt;/script&gt;" data-y="a &amp; b" data-u="&quot;&lt;&gt;&amp;&#39;"`,
			formatted,
		)
		assert.NotContains(t, formatted, "<script>")
	})
}

func TestDeduplicateClasses(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		input    string
		expected string
	}{
		{name: "empty", input: "", expected: ""},
		{name: "whitespace only", input: "  \t\n ", expected: ""},
		{name: "single class", input: "btn", expected: "btn"},
		{name: "two distinct", input: "btn primary", expected: "btn primary"},
		{name: "duplicates removed preserving first order", input: "z a m z a", expected: "z a m"},
		{name: "tabs newlines and multiple spaces collapsed", input: "  a\t\tb\n c   a ", expected: "a b c"},
		{name: "unicode whitespace splits tokens", input: "alpha\u00a0beta\u2003alpha", expected: "alpha beta"},
		{name: "exactly eight unique classes stay on inline fast path", input: "c1 c2 c3 c4 c5 c6 c7 c8 c3 c8", expected: "c1 c2 c3 c4 c5 c6 c7 c8"},
		{name: "more than eight unique classes spill to map preserving order", input: "c1 c2 c3 c4 c5 c6 c7 c8 c9 c10 c1 c9 c11 c10", expected: "c1 c2 c3 c4 c5 c6 c7 c8 c9 c10 c11"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.expected, deduplicateClasses(testCase.input))
		})
	}
}

func TestMergeClassValues_OverflowAndMultipleAttrs(t *testing.T) {
	t.Parallel()

	rootAttributes := []Attr{
		{Name: "class", Value: "c1 c2 c3 c4 c5"},
		{Name: "class", Value: "c6 c7 c8 c2"},
	}
	userAttributes := []Attr{
		{Name: "class", Value: "c9 c1 c10 c9"},
	}

	assert.Equal(t, "c1 c2 c3 c4 c5 c6 c7 c8 c9 c10", mergeClassValues(rootAttributes, userAttributes))
	assert.Empty(t, mergeClassValues([]Attr{{Name: "class", Value: "   "}}, nil))
}
