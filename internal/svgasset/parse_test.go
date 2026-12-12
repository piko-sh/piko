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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParse_ValidDocuments(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name          string
		raw           string
		wantViewBox   string
		wantWidth     string
		wantHeight    string
		wantInnerHTML string
		wantRootAttrs []Attr
	}{
		{
			name:          "standard icon svg",
			raw:           `<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none"><path d="M0 0"/></svg>`,
			wantViewBox:   "0 0 24 24",
			wantWidth:     "24",
			wantHeight:    "24",
			wantInnerHTML: `<path d="M0 0"/>`,
			wantRootAttrs: []Attr{
				{Name: "xmlns", Value: "http://www.w3.org/2000/svg"},
				{Name: "width", Value: "24"},
				{Name: "height", Value: "24"},
				{Name: "viewBox", Value: "0 0 24 24"},
				{Name: "fill", Value: "none"},
			},
		},
		{
			name:          "xml declaration doctype bom and leading comment",
			raw:           utf8BOM + "  \n<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<!-- comment with <svg fake=\"1\"> -->\n<!DOCTYPE svg PUBLIC \"-//W3C//DTD SVG 1.1//EN\" \"http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd\" [<!ENTITY foo \"bar\">]>\n<svg viewBox=\"0 0 16 16\"><circle r=\"4\"/></svg>\n",
			wantViewBox:   "0 0 16 16",
			wantInnerHTML: `<circle r="4"/>`,
			wantRootAttrs: []Attr{
				{Name: "viewBox", Value: "0 0 16 16"},
			},
		},
		{
			name:          "uppercase root svg tags",
			raw:           `<SVG viewBox="0 0 24 24"><path d="M12 2"></path></SVG>`,
			wantViewBox:   "0 0 24 24",
			wantInnerHTML: `<path d="M12 2"></path>`,
			wantRootAttrs: []Attr{
				{Name: "viewBox", Value: "0 0 24 24"},
			},
		},
		{
			name:          "self-closing svg with attributes",
			raw:           `<svg viewBox="0 0 24 24" width="24"/>`,
			wantViewBox:   "0 0 24 24",
			wantWidth:     "24",
			wantInnerHTML: "",
			wantRootAttrs: []Attr{
				{Name: "viewBox", Value: "0 0 24 24"},
				{Name: "width", Value: "24"},
			},
		},
		{
			name:          "bare self-closing svg",
			raw:           `<svg/>`,
			wantInnerHTML: "",
			wantRootAttrs: nil,
		},
		{
			name:          "empty open and close svg",
			raw:           `<svg></svg>`,
			wantInnerHTML: "",
			wantRootAttrs: nil,
		},
		{
			name:          "nested svg matches outermost close tag",
			raw:           `<svg viewBox="0 0 48 48"><g><svg viewBox="0 0 24 24"><path d="M0 0"/></svg></g></svg>`,
			wantViewBox:   "0 0 48 48",
			wantInnerHTML: `<g><svg viewBox="0 0 24 24"><path d="M0 0"/></svg></g>`,
			wantRootAttrs: []Attr{
				{Name: "viewBox", Value: "0 0 48 48"},
			},
		},
		{
			name:          "quoted angle bracket in root attribute",
			raw:           `<svg data-title="a > b" viewBox="0 0 10 10"><rect/></svg>`,
			wantViewBox:   "0 0 10 10",
			wantInnerHTML: `<rect/>`,
			wantRootAttrs: []Attr{
				{Name: "data-title", Value: "a > b"},
				{Name: "viewBox", Value: "0 0 10 10"},
			},
		},
		{
			name:          "inner style script comment cdata pi and text",
			raw:           `<svg viewBox="0 0 24 24"><style>.a > .b { fill: red; }</style><script>if (1 < 2) {}</script><!-- c --><![CDATA[x<y]]><?pi ok?><!DOCTYPE note><text>hi</text></svg>`,
			wantViewBox:   "0 0 24 24",
			wantInnerHTML: `<style>.a > .b { fill: red; }</style><script>if (1 < 2) {}</script><!-- c --><![CDATA[x<y]]><?pi ok?><!DOCTYPE note><text>hi</text>`,
			wantRootAttrs: []Attr{
				{Name: "viewBox", Value: "0 0 24 24"},
			},
		},
		{
			name:          "style comment with fake close tag does not prematurely end style",
			raw:           `<svg viewBox="0 0 24 24"><style>/* </style foo > */ .a { fill: red; }</style   ><path/></svg>`,
			wantViewBox:   "0 0 24 24",
			wantInnerHTML: `<style>/* </style foo > */ .a { fill: red; }</style   ><path/>`,
			wantRootAttrs: []Attr{
				{Name: "viewBox", Value: "0 0 24 24"},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			parsed, err := Parse([]byte(tc.raw))
			require.NoError(t, err)
			require.NotNil(t, parsed)
			assert.Equal(t, tc.wantViewBox, parsed.ViewBox)
			assert.Equal(t, tc.wantWidth, parsed.Width)
			assert.Equal(t, tc.wantHeight, parsed.Height)
			assert.Equal(t, tc.wantInnerHTML, parsed.InnerHTML)
			assert.Equal(t, tc.wantRootAttrs, parsed.RootAttributes)
		})
	}
}

func TestParse_DoesNotAliasCallerSlice(t *testing.T) {
	t.Parallel()

	raw := []byte(`<svg viewBox="0 0 24 24"><path d="M0 0"/></svg>`)
	parsed, err := Parse(raw)
	require.NoError(t, err)

	for index := range raw {
		raw[index] = 'X'
	}

	assert.Equal(t, "0 0 24 24", parsed.ViewBox)
	assert.Equal(t, `<path d="M0 0"/>`, parsed.InnerHTML)
}

func TestParse_MalformedInputs(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name string
		raw  string
	}{
		{name: "empty input", raw: ""},
		{name: "whitespace only", raw: "   \t\n  "},
		{name: "non svg element", raw: `<div>hello</div>`},
		{name: "tag with svg prefix", raw: `<svgx viewBox="0 0 24 24"></svgx>`},
		{name: "leading plain text", raw: `hello <svg></svg>`},
		{name: "unterminated xml pi", raw: `<?xml version="1.0"<svg/>`},
		{name: "unterminated leading comment", raw: `<!-- never closed <svg/>`},
		{name: "unterminated doctype", raw: `<!DOCTYPE svg [<!ENTITY a "b">`},
		{name: "unterminated doctype quote", raw: `<!DOCTYPE svg "unterminated`},
		{name: "unterminated root tag", raw: `<svg viewBox="0 0 24 24"`},
		{name: "unterminated root quote", raw: `<svg viewBox="0 0 24 24></svg>`},
		{name: "missing closing svg", raw: `<svg><path d="M0 0"/>`},
		{name: "unexpected closing tag at root", raw: `<svg></path></svg>`},
		{name: "mismatched inner closing tag", raw: `<svg><g><path></g></svg>`},
		{name: "unterminated inner comment", raw: `<svg><!-- oops</svg>`},
		{name: "unterminated inner cdata", raw: `<svg><![CDATA[oops</svg>`},
		{name: "unterminated inner pi", raw: `<svg><?pi oops</svg>`},
		{name: "unterminated inner declaration", raw: `<svg><!DOCTYPE oops`},
		{name: "unterminated inner start tag", raw: `<svg><path d="M0 0"`},
		{name: "unterminated inner end tag", raw: `<svg><g></g`},
		{name: "empty inner start tag", raw: `<svg><></svg>`},
		{name: "empty inner end tag", raw: `<svg></></svg>`},
		{name: "unterminated style element", raw: `<svg><style>.a{fill:red}</svg>`},
		{name: "unterminated script element", raw: `<svg><script>var x = 1;</svg>`},
		{name: "unterminated style close tag", raw: `<svg><style>.a{}</style`},
		{name: "style close tag with extra trailing token is not a valid close tag", raw: `<svg><style>.a{}</style foo ></svg>`},
		{name: "root attribute name containing less-than", raw: `<svg a<b="1"><path/></svg>`},
		{name: "root attribute name containing double quote", raw: `<svg a"b="1"" ><path/></svg>`},
		{name: "root attribute name containing single quote", raw: `<svg a'b='1'' ><path/></svg>`},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			parsed, err := Parse([]byte(tc.raw))
			require.Error(t, err)
			assert.ErrorIs(t, err, ErrMalformedSVG)
			assert.Nil(t, parsed)
		})
	}
}

func TestParse_EnforcesBoundedLimits(t *testing.T) {
	t.Parallel()

	t.Run("max input bytes exceeded", func(t *testing.T) {
		t.Parallel()

		raw := []byte(`<svg viewBox="0 0 24 24"><path d="M0 0"/></svg>`)
		parsed, err := Parse(raw, WithMaxInputBytes(10))
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrInputTooLarge)
		assert.Nil(t, parsed)
	})

	t.Run("max tokens exceeded by inner elements", func(t *testing.T) {
		t.Parallel()

		raw := []byte(`<svg>` + strings.Repeat(`<path/>`, 10) + `</svg>`)
		parsed, err := Parse(raw, WithMaxTokens(5))
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrTooManyTokens)
		assert.Nil(t, parsed)
	})

	t.Run("max tokens exceeded by root attributes", func(t *testing.T) {
		t.Parallel()

		raw := []byte(`<svg a="1" b="2" c="3" d="4"/>`)
		parsed, err := Parse(raw, WithMaxTokens(3))
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrTooManyTokens)
		assert.Nil(t, parsed)
	})

	t.Run("max tokens aborts huge boolean root attribute list early", func(t *testing.T) {
		t.Parallel()

		raw := []byte("<svg" + strings.Repeat(" a b c", 500) + "/>")
		parsed, err := Parse(raw, WithMaxTokens(5))
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrTooManyTokens)
		assert.Nil(t, parsed)

		attrs, attrErr := parseRootAttributesStrict(strings.Repeat(" a b c", 500), 4)
		require.Error(t, attrErr)
		assert.ErrorIs(t, attrErr, ErrTooManyTokens)
		assert.Nil(t, attrs)
	})

	t.Run("max tokens exceeded by text and comments", func(t *testing.T) {
		t.Parallel()

		raw := []byte(`<svg>hello<!-- a -->world</svg>`)
		parsed, err := Parse(raw, WithMaxTokens(2))
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrTooManyTokens)
		assert.Nil(t, parsed)
	})

	t.Run("max tokens exceeded by style block", func(t *testing.T) {
		t.Parallel()

		raw := []byte(`<svg><style>.a{}</style></svg>`)
		parsed, err := Parse(raw, WithMaxTokens(2))
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrTooManyTokens)
		assert.Nil(t, parsed)
	})

	t.Run("max tokens exceeded by prolog constructs", func(t *testing.T) {
		t.Parallel()

		raw := []byte(strings.Repeat(`<!-- c -->`, 5) + `<svg/>`)
		parsed, err := Parse(raw, WithMaxTokens(4))
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrTooManyTokens)
		assert.Nil(t, parsed)
	})

	t.Run("max tokens exceeded by prolog pi and declaration combined with root", func(t *testing.T) {
		t.Parallel()

		raw := []byte(`<?xml version="1.0"?><!DOCTYPE svg><!-- c --><svg viewBox="0 0 24 24"/>`)
		parsed, err := Parse(raw, WithMaxTokens(4))
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrTooManyTokens)
		assert.Nil(t, parsed)
	})

	t.Run("max nesting depth exceeded", func(t *testing.T) {
		t.Parallel()

		raw := []byte(`<svg><g><g><g><path/></g></g></g></svg>`)
		parsed, err := Parse(raw, WithMaxNestingDepth(3))
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrNestingTooDeep)
		assert.Nil(t, parsed)
	})

	t.Run("non-positive and nil options keep defaults", func(t *testing.T) {
		t.Parallel()

		raw := []byte(`<svg viewBox="0 0 24 24"><path/></svg>`)
		parsed, err := Parse(
			raw,
			nil,
			WithMaxInputBytes(0),
			WithMaxInputBytes(-5),
			WithMaxTokens(0),
			WithMaxNestingDepth(-1),
			WithMaxIDs(0),
		)
		require.NoError(t, err)
		require.NotNil(t, parsed)
		assert.Equal(t, "0 0 24 24", parsed.ViewBox)
	})
}

func TestParseRootAttributes(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		input    string
		expected []Attr
	}{
		{name: "empty string", input: "", expected: nil},
		{name: "whitespace only", input: "   \t\n  ", expected: nil},
		{name: "slash only", input: " / ", expected: nil},
		{
			name:     "single double quoted attribute",
			input:    `viewBox="0 0 24 24"`,
			expected: []Attr{{Name: "viewBox", Value: "0 0 24 24"}},
		},
		{
			name:     "single quoted attribute",
			input:    `viewBox='0 0 24 24'`,
			expected: []Attr{{Name: "viewBox", Value: "0 0 24 24"}},
		},
		{
			name:     "whitespace around equals",
			input:    `viewBox = "0 0 24 24"`,
			expected: []Attr{{Name: "viewBox", Value: "0 0 24 24"}},
		},
		{
			name:  "boolean and empty attributes",
			input: `hidden class=""`,
			expected: []Attr{
				{Name: "hidden", Value: ""},
				{Name: "class", Value: ""},
			},
		},
		{
			name:  "unquoted values and camelCase preserved",
			input: `width=24 height=24 strokeWidth="2" fillOpacity="0.5" ID="x"`,
			expected: []Attr{
				{Name: "width", Value: "24"},
				{Name: "height", Value: "24"},
				{Name: "strokeWidth", Value: "2"},
				{Name: "fillOpacity", Value: "0.5"},
				{Name: "ID", Value: "x"},
			},
		},
		{
			name:     "trailing equals without value stops cleanly",
			input:    `width="24" dangling=`,
			expected: []Attr{{Name: "width", Value: "24"}},
		},
		{
			name:     "invalid attribute name containing angle bracket stops before emitting it",
			input:    `width="24" bad<name="1" height="24"`,
			expected: []Attr{{Name: "width", Value: "24"}},
		},
		{
			name:  "xml entities decoded in root attributes",
			input: `data-label="a &amp; b &lt; c &gt; d &quot;e&quot; &apos;f&apos;" data-raw='"><script>alert(1)</script>'`,
			expected: []Attr{
				{Name: "data-label", Value: `a & b < c > d "e" 'f'`},
				{Name: "data-raw", Value: `"><script>alert(1)</script>`},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tc.expected, ParseRootAttributes(tc.input))
		})
	}
}

func FuzzParseAndBuildSymbol(f *testing.F) {
	f.Add([]byte(`<svg viewBox="0 0 24 24"><path d="M0 0"/></svg>`))
	f.Add([]byte(`<?xml version="1.0"?><svg viewBox="0 0 24 24"><defs><linearGradient id="g"><stop/></linearGradient></defs><path fill="url(#g)"/></svg>`))
	f.Add([]byte(`<svg/>`))
	f.Add([]byte(`<!-- comment --><svg><style>.a{fill:url(#g)}</style><g id="g"/></svg>`))
	f.Add([]byte(`<svg><g><path></g></svg>`))
	f.Add([]byte(`<svg data-x='"><script>alert(1)</script>'><path/></svg>`))

	f.Fuzz(func(t *testing.T, raw []byte) {
		parsed, err := Parse(raw, WithMaxInputBytes(4096), WithMaxTokens(256), WithMaxNestingDepth(32))
		if err != nil {
			assert.Nil(t, parsed)
			return
		}
		require.NotNil(t, parsed)

		result := BuildSymbolAndDefs("fuzz/icon.svg", parsed, WithMaxInputBytes(4096), WithMaxTokens(256), WithMaxNestingDepth(32), WithMaxIDs(64))
		assert.True(t, strings.HasPrefix(result.Symbol, "<symbol "))
		assert.True(t, strings.HasSuffix(result.Symbol, "</symbol>"))
		assert.Equal(t, "fuzz/icon.svg", result.EscapedArtefactID)

		markup := FormatUseMarkup("fuzz/icon.svg", parsed.RootAttributes, []Attr{{Name: "class", Value: "icon"}})
		assert.True(t, strings.HasPrefix(markup, "<svg"))
		assert.True(t, strings.HasSuffix(markup, "</use></svg>"))
	})
}
