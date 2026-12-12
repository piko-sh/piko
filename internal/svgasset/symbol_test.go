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
	"hash/fnv"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFormatEscapedArtefactID(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "icons/check.svg", FormatEscapedArtefactID("icons/check.svg"))
	assert.Equal(t, `icon&lt;script&gt;&amp;&quot;&#39;`, FormatEscapedArtefactID(`icon<script>&"'`))
}

func TestBuildSymbolAndDefs_FastPathAndEscaping(t *testing.T) {
	t.Parallel()

	t.Run("nil parsed svg returns zero result", func(t *testing.T) {
		t.Parallel()

		result := BuildSymbolAndDefs("icon", nil)
		assert.Equal(t, SymbolResult{}, result)
	})

	t.Run("plain icon takes fast path without rewriting stray id", func(t *testing.T) {
		t.Parallel()

		parsed := &ParsedSVG{
			InnerHTML:      `<g id="layer1"><path d="M0 0"/></g>`,
			RootAttributes: []Attr{{Name: "viewBox", Value: "0 0 24 24"}},
		}

		result := BuildSymbolAndDefs("icon", parsed)
		assert.Equal(t, `<symbol id="icon" viewBox="0 0 24 24"><g id="layer1"><path d="M0 0"/></g></symbol>`, result.Symbol)
		assert.Empty(t, result.Defs)
		assert.Equal(t, "icon", result.EscapedArtefactID)
		assert.False(t, result.FellBack)
	})

	t.Run("symbol without viewBox omits viewBox attribute", func(t *testing.T) {
		t.Parallel()

		parsed := &ParsedSVG{
			InnerHTML:      `<rect width="10" height="10"/>`,
			RootAttributes: []Attr{{Name: "width", Value: "10"}},
		}

		result := BuildSymbolAndDefs("no-viewbox", parsed)
		assert.Equal(t, `<symbol id="no-viewbox"><rect width="10" height="10"/></symbol>`, result.Symbol)
		assert.Empty(t, result.Defs)
		assert.False(t, result.FellBack)
	})

	t.Run("escapes artefact id and viewBox value", func(t *testing.T) {
		t.Parallel()

		parsed := &ParsedSVG{
			InnerHTML: `<path/>`,
			ViewBox:   `0 0 24" onload="alert(1)`,
		}

		result := BuildSymbolAndDefs(`icon<script>`, parsed)
		assert.Equal(t, `icon&lt;script&gt;`, result.EscapedArtefactID)
		assert.Equal(t, `<symbol id="icon&lt;script&gt;" viewBox="0 0 24&quot; onload=&quot;alert(1)"><path/></symbol>`, result.Symbol)
	})
}

func TestBuildSymbolAndDefs_HoistsAndNamespaces(t *testing.T) {
	t.Parallel()

	prefix := svgIDPrefix("test/icon.svg")
	validPrefix := regexp.MustCompile(`^s[0-9a-z]+$`)
	require.Regexp(t, validPrefix, prefix)
	assert.NotEqual(t, prefix, svgIDPrefix("test/other.svg"))

	testCases := []struct {
		name       string
		inner      string
		expectBody string
		expectDefs string
	}{
		{
			name:       "figma linearGradient in defs",
			inner:      `<defs><linearGradient id="paint0" x1="0" gradientUnits="userSpaceOnUse"><stop stop-color="#fff"/><stop offset="1" stop-color="#000"/></linearGradient></defs><path fill="url(#paint0)" d="M0 0h10v10H0z"/>`,
			expectBody: `<path fill="url(#` + prefix + `-paint0)" d="M0 0h10v10H0z"/>`,
			expectDefs: `<linearGradient id="` + prefix + `-paint0" x1="0" gradientUnits="userSpaceOnUse"><stop stop-color="#fff"/><stop offset="1" stop-color="#000"/></linearGradient>`,
		},
		{
			name:       "radialGradient",
			inner:      `<defs><radialGradient id="g"><stop/></radialGradient></defs><circle fill="url(#g)"/>`,
			expectBody: `<circle fill="url(#` + prefix + `-g)"/>`,
			expectDefs: `<radialGradient id="` + prefix + `-g"><stop/></radialGradient>`,
		},
		{
			name:       "pattern",
			inner:      `<pattern id="pt"><rect/></pattern><rect fill="url(#pt)"/>`,
			expectBody: `<rect fill="url(#` + prefix + `-pt)"/>`,
			expectDefs: `<pattern id="` + prefix + `-pt"><rect/></pattern>`,
		},
		{
			name:       "filter",
			inner:      `<filter id="f"><feGaussianBlur stdDeviation="2"/></filter><rect filter="url(#f)"/>`,
			expectBody: `<rect filter="url(#` + prefix + `-f)"/>`,
			expectDefs: `<filter id="` + prefix + `-f"><feGaussianBlur stdDeviation="2"/></filter>`,
		},
		{
			name:       "clipPath",
			inner:      `<defs><clipPath id="c" clipPathUnits="objectBoundingBox"><circle r="5"/></clipPath></defs><path clip-path="url(#c)"/>`,
			expectBody: `<path clip-path="url(#` + prefix + `-c)"/>`,
			expectDefs: `<clipPath id="` + prefix + `-c" clipPathUnits="objectBoundingBox"><circle r="5"/></clipPath>`,
		},
		{
			name:       "mask",
			inner:      `<mask id="m"><rect/></mask><g mask="url(#m)"></g>`,
			expectBody: `<g mask="url(#` + prefix + `-m)"></g>`,
			expectDefs: `<mask id="` + prefix + `-m"><rect/></mask>`,
		},
		{
			name:       "marker",
			inner:      `<marker id="mk"><path/></marker><line marker-end="url(#mk)"/>`,
			expectBody: `<line marker-end="url(#` + prefix + `-mk)"/>`,
			expectDefs: `<marker id="` + prefix + `-mk"><path/></marker>`,
		},
		{
			name:       "gradient xlink:href inheritance",
			inner:      `<defs><linearGradient id="b" xlink:href="#a"/><linearGradient id="a"><stop/></linearGradient></defs>`,
			expectBody: ``,
			expectDefs: `<linearGradient id="` + prefix + `-b" xlink:href="#` + prefix + `-a"/><linearGradient id="` + prefix + `-a"><stop/></linearGradient>`,
		},
		{
			name:       "def nested in transformed group hoisted cleanly",
			inner:      `<g transform="translate(5)"><linearGradient id="g"><stop/></linearGradient></g><rect fill="url(#g)"/>`,
			expectBody: `<g transform="translate(5)"></g><rect fill="url(#` + prefix + `-g)"/>`,
			expectDefs: `<linearGradient id="` + prefix + `-g"><stop/></linearGradient>`,
		},
		{
			name:       "inline style with multiple urls and fallback paint",
			inner:      `<linearGradient id="a"><stop/></linearGradient><linearGradient id="b"><stop/></linearGradient><path style="fill:url(#a);stroke:url(#b)"/><rect fill="url(#a) #ff0000"/>`,
			expectBody: `<path style="fill:url(#` + prefix + `-a);stroke:url(#` + prefix + `-b)"/><rect fill="url(#` + prefix + `-a) #ff0000"/>`,
			expectDefs: `<linearGradient id="` + prefix + `-a"><stop/></linearGradient><linearGradient id="` + prefix + `-b"><stop/></linearGradient>`,
		},
		{
			name:       "self referencing use rewritten",
			inner:      `<defs><path id="s" d="M0 0"/></defs><use href="#s"/>`,
			expectBody: `<use href="#` + prefix + `-s"/>`,
			expectDefs: `<path id="` + prefix + `-s" d="M0 0"/>`,
		},
		{
			name:       "style url rewritten while selector left untouched",
			inner:      `<defs><linearGradient id="g"><stop/></linearGradient></defs><style>.a{fill:url(#g)} #g{x:1}</style><path class="a"/>`,
			expectBody: `<style>.a{fill:url(#` + prefix + `-g)} #g{x:1}</style><path class="a"/>`,
			expectDefs: `<linearGradient id="` + prefix + `-g"><stop/></linearGradient>`,
		},
		{
			name:       "script body preserved verbatim",
			inner:      `<script>var marker = "url(#g)";</script><linearGradient id="g"><stop/></linearGradient><rect fill="url(#g)"/>`,
			expectBody: `<script>var marker = "url(#g)";</script><rect fill="url(#` + prefix + `-g)"/>`,
			expectDefs: `<linearGradient id="` + prefix + `-g"><stop/></linearGradient>`,
		},
		{
			name:       "comments cdata pi doctype and trailing text preserved",
			inner:      `<!-- hi --><?xml-stylesheet type="text/css"?><!DOCTYPE svg><linearGradient id="g"><stop/></linearGradient><![CDATA[raw#g]]><rect fill="url(#g)"/>tail`,
			expectBody: `<!-- hi --><?xml-stylesheet type="text/css"?><!DOCTYPE svg><![CDATA[raw#g]]><rect fill="url(#` + prefix + `-g)"/>tail`,
			expectDefs: `<linearGradient id="` + prefix + `-g"><stop/></linearGradient>`,
		},
		{
			name:       "external refs and unknown local refs untouched",
			inner:      `<linearGradient id="g"><stop/></linearGradient><rect fill="url(sprite.svg#g)" stroke="url(#missing)"/><use href="other.svg#g"/><use href="#missing"/>`,
			expectBody: `<rect fill="url(sprite.svg#g)" stroke="url(#missing)"/><use href="other.svg#g"/><use href="#missing"/>`,
			expectDefs: `<linearGradient id="` + prefix + `-g"><stop/></linearGradient>`,
		},
		{
			name:       "single quoted url preserves quote and boolean unquoted attrs handled",
			inner:      `<linearGradient id="g"><stop/></linearGradient><rect hidden width=10 fill="url('#g')" stroke='url("#g")'/>`,
			expectBody: `<rect hidden width="10" fill="url('#` + prefix + `-g')" stroke='url("#` + prefix + `-g")'/>`,
			expectDefs: `<linearGradient id="` + prefix + `-g"><stop/></linearGradient>`,
		},
		{
			name:       "quoted spaced and uppercase url triggers transform without hoist element",
			inner:      `<g id="g"><path d="M0 0"/></g><rect fill="url('#g')" stroke="url( #g )" filter="URL('#g')"/>`,
			expectBody: `<g id="` + prefix + `-g"><path d="M0 0"/></g><rect fill="url('#` + prefix + `-g')" stroke="url(#` + prefix + `-g)" filter="url('#` + prefix + `-g')"/>`,
			expectDefs: ``,
		},
		{
			name:       "spaced href triggers transform and namespaces id",
			inner:      `<g id="shape"><path d="M0 0"/></g><use href = "#shape"/>`,
			expectBody: `<g id="` + prefix + `-shape"><path d="M0 0"/></g><use href="#` + prefix + `-shape"/>`,
			expectDefs: ``,
		},
		{
			name:       "spaced xlink:href triggers transform and namespaces id",
			inner:      `<g id="shape"><path d="M0 0"/></g><use xlink:href = "#shape"/>`,
			expectBody: `<g id="` + prefix + `-shape"><path d="M0 0"/></g><use xlink:href="#` + prefix + `-shape"/>`,
			expectDefs: ``,
		},
		{
			name:       "unquoted href triggers transform and namespaces id",
			inner:      `<g id="shape"><path d="M0 0"/></g><use href=#shape/>`,
			expectBody: `<g id="` + prefix + `-shape"><path d="M0 0"/></g><use href="#` + prefix + `-shape"/>`,
			expectDefs: ``,
		},
		{
			name:       "unquoted inner attribute with embedded quotes is escaped and cannot break out",
			inner:      `<defs><linearGradient id="g"><stop/></linearGradient></defs><rect data-a=x"onload="alert(1)"" fill="url(#g)"/>`,
			expectBody: `<rect data-a="x&#34;onload=&#34;alert(1)&#34;&#34;" fill="url(#` + prefix + `-g)"/>`,
			expectDefs: `<linearGradient id="` + prefix + `-g"><stop/></linearGradient>`,
		},
		{
			name:       "trailing equals without value on inner tag is dropped like root attributes",
			inner:      `<defs><linearGradient id="g"><stop/></linearGradient></defs><rect fill="url(#g)" dangling=/>`,
			expectBody: `<rect fill="url(#` + prefix + `-g)"/>`,
			expectDefs: `<linearGradient id="` + prefix + `-g"><stop/></linearGradient>`,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			parsed := &ParsedSVG{
				InnerHTML: testCase.inner,
				ViewBox:   "0 0 24 24",
			}
			result := BuildSymbolAndDefs("test/icon.svg", parsed)
			assert.False(t, result.FellBack)
			assert.Equal(t, `<symbol id="test/icon.svg" viewBox="0 0 24 24">`+testCase.expectBody+`</symbol>`, result.Symbol)
			assert.Equal(t, testCase.expectDefs, result.Defs)
		})
	}
}

func TestBuildSymbolAndDefs_FallbackConditions(t *testing.T) {
	t.Parallel()

	t.Run("unbalanced inner tags fall back to verbatim symbol", func(t *testing.T) {
		t.Parallel()

		rawInner := `<defs><linearGradient id="g"><stop/></defs>`
		result := BuildSymbolAndDefs("broken", &ParsedSVG{InnerHTML: rawInner, ViewBox: "0 0 24 24"})
		assert.True(t, result.FellBack)
		assert.Equal(t, `<symbol id="broken" viewBox="0 0 24 24">`+rawInner+`</symbol>`, result.Symbol)
		assert.Empty(t, result.Defs)
	})

	t.Run("oversized inner input falls back", func(t *testing.T) {
		t.Parallel()

		rawInner := `<defs><linearGradient id="g"><stop/></linearGradient></defs><path fill="url(#g)"/>`
		result := BuildSymbolAndDefs("big", &ParsedSVG{InnerHTML: rawInner}, WithMaxInputBytes(20))
		assert.True(t, result.FellBack)
		assert.Empty(t, result.Defs)
	})

	t.Run("exceeded token limit falls back", func(t *testing.T) {
		t.Parallel()

		rawInner := `<defs><linearGradient id="g"><stop/></linearGradient></defs>` + strings.Repeat(`<path/>`, 20)
		result := BuildSymbolAndDefs("many-tokens", &ParsedSVG{InnerHTML: rawInner}, WithMaxTokens(5))
		assert.True(t, result.FellBack)
		assert.Empty(t, result.Defs)
	})

	t.Run("huge inner tag attribute list aborts under small maxTokens", func(t *testing.T) {
		t.Parallel()

		rawInner := `<defs/><path` + strings.Repeat(" a b c", 500) + `/>`
		result := BuildSymbolAndDefs("many-attrs", &ParsedSVG{InnerHTML: rawInner}, WithMaxTokens(10))
		assert.True(t, result.FellBack)
		assert.Empty(t, result.Defs)

		tokens, ok := tokeniseSVG(rawInner, 10)
		assert.False(t, ok)
		assert.Nil(t, tokens)

		attrs, attrsOK := parseTagAttributes(strings.Repeat(" a b c", 500), 4)
		assert.False(t, attrsOK)
		assert.Nil(t, attrs)
	})

	t.Run("exceeded identifier limit falls back", func(t *testing.T) {
		t.Parallel()

		var builder strings.Builder
		builder.WriteString("<defs>")
		for index := range 10 {
			builder.WriteString(`<path id="id`)
			builder.WriteString(strconv.Itoa(index))
			builder.WriteString(`"/>`)
		}
		builder.WriteString("</defs>")

		result := BuildSymbolAndDefs("many-ids", &ParsedSVG{InnerHTML: builder.String()}, WithMaxIDs(3))
		assert.True(t, result.FellBack)
		assert.Empty(t, result.Defs)
	})

	t.Run("exceeded nesting depth falls back", func(t *testing.T) {
		t.Parallel()

		rawInner := `<defs><g><g><g><path id="p"/></g></g></g></defs>`
		result := BuildSymbolAndDefs("deep", &ParsedSVG{InnerHTML: rawInner}, WithMaxNestingDepth(3))
		assert.True(t, result.FellBack)
		assert.Empty(t, result.Defs)
	})

	t.Run("unterminated comment falls back", func(t *testing.T) {
		t.Parallel()

		rawInner := `<linearGradient id="g"><!-- never closed`
		result := BuildSymbolAndDefs("unterminated", &ParsedSVG{InnerHTML: rawInner})
		assert.True(t, result.FellBack)
		assert.Empty(t, result.Defs)
	})

	t.Run("invalid inner attribute name falls back", func(t *testing.T) {
		t.Parallel()

		rawInner := `<defs><linearGradient id="g"><stop/></linearGradient></defs><rect bad<name="1" fill="url(#g)"/>`
		result := BuildSymbolAndDefs("bad-attr", &ParsedSVG{InnerHTML: rawInner})
		assert.True(t, result.FellBack)
		assert.Empty(t, result.Defs)
	})
}

func TestBuildSymbolAndDefs_UnquotedInnerAttributeCannotBreakOut(t *testing.T) {
	t.Parallel()

	raw := []byte(`<svg viewBox="0 0 24 24"><defs><linearGradient id="g"><stop/></linearGradient></defs><rect data-a=x"onload="alert(1)"" fill="url(#g)"/></svg>`)
	parsed, err := Parse(raw)
	require.NoError(t, err)

	result := BuildSymbolAndDefs("xss/icon.svg", parsed)
	assert.False(t, result.FellBack)
	assert.Contains(t, result.Symbol, `data-a="x&#34;onload=&#34;alert(1)&#34;&#34;"`)
	assert.NotContains(t, result.Symbol, `"onload=`)
	assert.NotContains(t, result.Symbol, ` onload=`)

	prefix := `<symbol id="xss/icon.svg" viewBox="0 0 24 24">`
	require.True(t, strings.HasPrefix(result.Symbol, prefix))
	body := strings.TrimSuffix(strings.TrimPrefix(result.Symbol, prefix), `</symbol>`)
	tokens, ok := tokeniseSVG(body, DefaultMaxTokens)
	require.True(t, ok)
	require.Len(t, tokens, 1)
	for _, attribute := range tokens[0].attributes {
		assert.NotEqual(t, "onload", attribute.name)
	}
}

func TestSvgNeedsTransform_HrefVariants(t *testing.T) {
	t.Parallel()

	assert.True(t, svgNeedsTransform(`<use href="#shape"/>`))
	assert.True(t, svgNeedsTransform(`<use href='#shape'/>`))
	assert.True(t, svgNeedsTransform(`<use href = "#shape"/>`))
	assert.True(t, svgNeedsTransform(`<use xlink:href = "#shape"/>`))
	assert.True(t, svgNeedsTransform(`<use href=#shape/>`))
	assert.True(t, svgNeedsTransform(`<use href = #shape/>`))
	assert.False(t, svgNeedsTransform(`<a href="https://example.com"><path/></a>`))
	assert.False(t, svgNeedsTransform(`<path d="M0 0"/>`))
}

func TestWriteEscapedTagAttrValue(t *testing.T) {
	t.Parallel()

	var doubleQuoted []byte
	writeEscapedTagAttrValue(&doubleQuoted, `a"b<c`, '"')
	assert.Equal(t, `a&#34;b&lt;c`, string(doubleQuoted))

	var singleQuoted []byte
	writeEscapedTagAttrValue(&singleQuoted, `a'b<c`, '\'')
	assert.Equal(t, `a&#39;b&lt;c`, string(singleQuoted))
}

func TestSvgIDPrefix_MatchesFNV64a(t *testing.T) {
	t.Parallel()

	inputs := []string{"", "a", "icons/check.svg", "path/with/unicode-✓-é.svg", strings.Repeat("long-", 64)}
	for _, input := range inputs {
		hasher := fnv.New64a()
		_, _ = hasher.Write([]byte(input))
		expected := "s" + strconv.FormatUint(hasher.Sum64(), idPrefixRadix)
		assert.Equal(t, expected, svgIDPrefix(input), "input=%q", input)
	}
}

func TestHoistElementOpenPrefixes_MatchesHoistElements(t *testing.T) {
	t.Parallel()

	prefixSet := make(map[string]struct{}, len(hoistElementOpenPrefixes))
	for _, prefix := range hoistElementOpenPrefixes {
		prefixSet[prefix] = struct{}{}
	}
	assert.Len(t, prefixSet, len(hoistElements)+1)
	assert.Contains(t, prefixSet, "<"+tagNameDefs)
	for name := range hoistElements {
		assert.Contains(t, prefixSet, "<"+name)
	}
}

func TestIndexFoldURLPrefix(t *testing.T) {
	t.Parallel()

	assert.Equal(t, 0, indexFoldURLPrefix("url(#a)"))
	assert.Equal(t, 5, indexFoldURLPrefix("fill:URL(#a)"))
	assert.Equal(t, 5, indexFoldURLPrefix("fill:UrL(#a)"))
	assert.Equal(t, -1, indexFoldURLPrefix("uri(#a)"))
	assert.Equal(t, -1, indexFoldURLPrefix("url (#a)"))
	assert.Equal(t, -1, indexFoldURLPrefix("url"))
	assert.Equal(t, -1, indexFoldURLPrefix(""))
}

func TestBufferPool_ReusesCapacityAndDropsOversized(t *testing.T) {
	buffer := getBuffer()
	*buffer = append(*buffer, strings.Repeat("x", 1024)...)
	capacityBeforePut := cap(*buffer)
	require.GreaterOrEqual(t, capacityBeforePut, 1024)
	putBuffer(buffer)

	full := (*buffer)[:1024]
	for _, value := range full {
		assert.Zero(t, value)
	}
	assert.Empty(t, *buffer)
	assert.Equal(t, capacityBeforePut, cap(*buffer))

	oversized := make([]byte, 0, maxPooledBuilderCapacity+1)
	putBuffer(&oversized)
	putBuffer(nil)
}
