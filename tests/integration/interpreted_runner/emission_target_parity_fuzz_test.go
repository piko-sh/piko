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

package interpreted_test

import (
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
	"piko.sh/piko"
	"piko.sh/piko/internal/testutil/htmlprobe"
)

const (
	parityIconSource   = "@/lib/icons/fuzz.svg"
	parityMainSelector = "parity-root"
)

type escapingParityInput struct {
	attribute string
	text      string
	svgRoot   string
}

var (
	escapingParitySeeds = []escapingParityInput{
		{attribute: "plain", text: "plain", svgRoot: "plain"},
		{attribute: `a" onmouseover="alert(1)`, text: "<script>alert(1)</script>", svgRoot: `a" onmouseover="alert(1)`},
		{attribute: "&quot;&amp;&lt;&gt;&#39;&#x27;", text: "&lt;b&gt;bold&lt;/b&gt; &amp; more", svgRoot: "&quot; onload=&quot;x"},
		{attribute: "Tom & Jerry's <dog>", text: "1 < 2 && 3 > 2", svgRoot: "x&amp;y <z> 'q'"},
		{attribute: "&amp;amp; &notit; &not &#0; &#xD800;", text: "&ampx &#128512; &nbsp;", svgRoot: "&#38;#34;"},
		{attribute: "\xff\xfe invalid \xc3", text: "broken \xe2\x82 utf8", svgRoot: "caf\xc3"},
		{attribute: "'single' `back` =eq", text: "{ braces } and } {", svgRoot: "'\"<>&"},
		{attribute: "", text: "", svgRoot: ""},
	}
)

func FuzzInterpretedRunner_EmissionTargetsEscapeAlike(f *testing.F) {
	if testing.Short() {
		f.Skip("skipping the emission target escaping lane in short mode")
	}
	for _, seed := range escapingParitySeeds {
		f.Add(seed.attribute, seed.text, seed.svgRoot)
	}

	f.Fuzz(func(t *testing.T, attribute string, text string, svgRoot string) {
		assertEscapingParity(t, escapingParityInput{attribute: attribute, text: text, svgRoot: svgRoot})
	})
}

func TestInterpretedRunner_EmissionTargetsEscapeTheSeedsAlike(t *testing.T) {
	for _, seed := range escapingParitySeeds[:3] {
		t.Run(strconv.Quote(seed.attribute), func(t *testing.T) {
			assertEscapingParity(t, seed)
		})
	}
}

type valueFormattingInput struct {
	text      string
	integer   int64
	unsigned  uint64
	floatBits uint64
	flag      bool
}

var (
	valueFormattingSeeds = []valueFormattingInput{
		{text: "plain", integer: 42, unsigned: 7, floatBits: 0x3ff8000000000000, flag: true},
		{text: "<b>&\"'", integer: -9223372036854775808, unsigned: 18446744073709551615, floatBits: 0x7ff8000000000001, flag: false},
		{text: "", integer: 0, unsigned: 0, floatBits: 0x8000000000000000, flag: false},
		{text: "\xff\xfe", integer: -1, unsigned: 1, floatBits: 0x7ff0000000000000, flag: true},
		{text: "map key", integer: 127, unsigned: 255, floatBits: 0xfff0000000000000 | 0x7f800000, flag: true},
		{text: "1e21", integer: 1 << 53, unsigned: 1 << 63, floatBits: 0x4415af1d78b58c40, flag: false},
	}
)

func FuzzInterpretedRunner_EmissionTargetsFormatValuesAlike(f *testing.F) {
	if testing.Short() {
		f.Skip("skipping the emission target value formatting lane in short mode")
	}
	for _, seed := range valueFormattingSeeds {
		f.Add(seed.text, seed.integer, seed.unsigned, seed.floatBits, seed.flag)
	}

	f.Fuzz(func(t *testing.T, text string, integer int64, unsigned uint64, floatBits uint64, flag bool) {
		assertValueFormattingParity(t, valueFormattingInput{
			text:      text,
			integer:   integer,
			unsigned:  unsigned,
			floatBits: floatBits,
			flag:      flag,
		})
	})
}

func TestInterpretedRunner_EmissionTargetsFormatTheSeedValuesAlike(t *testing.T) {
	for _, seed := range valueFormattingSeeds[:2] {
		t.Run(strconv.Quote(seed.text), func(t *testing.T) {
			assertValueFormattingParity(t, seed)
		})
	}
}

func assertEscapingParity(t *testing.T, input escapingParityInput) {
	t.Helper()
	files := escapingParityProject(input)

	treeBody, treeErr := renderOnTarget(t, files, piko.TargetTree)
	htmlBody, htmlErr := renderOnTarget(t, files, piko.TargetHTML)
	require.Equal(t, treeErr == nil, htmlErr == nil, "one target rejected the page and the other did not: tree %v, html %v\n%s", treeErr, htmlErr, files["pages/main.pk"])
	if treeErr != nil {
		t.Skipf("both targets reject the page: %v", treeErr)
	}
	require.Equal(t, string(treeBody), string(htmlBody), "the html target must render the tree target's bytes\n%s", files["pages/main.pk"])

	root := htmlprobe.ParseElementByID(t, treeBody, parityMainSelector)
	staticAttribute := htmlprobe.BrowserAttributeValue(t, escapeStaticAttributeSource(input.attribute))
	staticText := htmlprobe.BrowserTextValue(t, escapeStaticTextSource(input.text))
	dynamicAttribute := htmlprobe.BrowserAttributeValue(t, html.EscapeString(input.attribute))
	dynamicText := htmlprobe.BrowserTextValue(t, html.EscapeString(input.text))
	svgRoot := htmlprobe.BrowserAttributeValue(t, html.EscapeString(sanitiseSVGRoot(input.svgRoot)))

	htmlprobe.AssertElementAttributes(t, root, "static-attribute", map[string]string{"title": staticAttribute, "data-value": staticAttribute})
	htmlprobe.AssertElementText(t, root, "static-text", staticText)
	htmlprobe.AssertElementAttributes(t, root, "dynamic-attribute", map[string]string{"title": dynamicAttribute, "data-value": dynamicAttribute})
	htmlprobe.AssertElementText(t, root, "dynamic-text", dynamicText)
	assertSVGRootAttributes(t, root, "static-svg", staticAttribute, svgRoot)
	assertSVGRootAttributes(t, root, "dynamic-svg", dynamicAttribute, svgRoot)
	assert.Equal(t, []string{"div", "p", "div", "p", "svg", "use", "svg", "use"}, htmlprobe.ElementNames(root), "the output must hold exactly the template's elements")
}

func assertValueFormattingParity(t *testing.T, input valueFormattingInput) {
	t.Helper()
	files := valueFormattingProject(input)

	treeBody, treeErr := renderOnTarget(t, files, piko.TargetTree)
	require.NoError(t, treeErr, "the tree target must render the page\n%s", files["pages/main.pk"])
	htmlBody, htmlErr := renderOnTarget(t, files, piko.TargetHTML)
	require.NoError(t, htmlErr, "the html target must render the page\n%s", files["pages/main.pk"])
	require.Equal(t, string(treeBody), string(htmlBody), "the html target must format every value as the tree target does\n%s", files["pages/main.pk"])

	root := htmlprobe.ParseElementByID(t, treeBody, parityMainSelector)
	float := math.Float64frombits(input.floatBits)
	for name, expected := range map[string]string{
		"Text":     htmlprobe.BrowserTextValue(t, html.EscapeString(input.text)),
		"Integer":  strconv.FormatInt(input.integer, 10),
		"Small":    strconv.FormatInt(int64(int8(input.integer)), 10),
		"Unsigned": strconv.FormatUint(input.unsigned, 10),
		"Float":    strconv.FormatFloat(float, 'f', -1, 64),
		"Flag":     strconv.FormatBool(input.flag),
	} {
		htmlprobe.AssertElementText(t, root, "value-"+name, expected)
	}
}

func renderOnTarget(t *testing.T, files map[string]string, target piko.EmissionTarget) ([]byte, error) {
	t.Helper()
	resetGlobalStateForTestIsolation()
	tc := stageFuzzedProject(t, files)
	spec := loadTestSpec(t, tc)
	server, _, cleanup := setupServer(t, tc, spec,
		piko.WithEmissionTarget(target, piko.ComponentPage, piko.ComponentPartial),
	)
	defer cleanup()
	defer server.Close()

	if err := server.Generate(context.Background(), piko.RunModeDevInterpreted); err != nil {
		return nil, fmt.Errorf("generating the project: %w", err)
	}
	response := serveWithin(t, server.GetHandler(), spec.RequestURL, requestTimeout)
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d: %s", response.StatusCode, body)
	}
	return normaliseHTML(body), nil
}

func escapingParityProject(input escapingParityInput) map[string]string {
	attributeSource := escapeStaticAttributeSource(input.attribute)
	page := fmt.Sprintf(`<template>
  <main id="%s"><div id="static-attribute" title="%s" data-value="%s"></div><p id="static-text">%s</p><div id="dynamic-attribute" :title="state.Attribute" :data-value="state.Attribute"></div><p id="dynamic-text">{{ state.Text }}</p><piko:svg id="static-svg" src="%s" title="%s"></piko:svg><piko:svg id="dynamic-svg" :src="state.Icon" :title="state.Attribute"></piko:svg></main>
</template>

<script type="application/x-go">
package main

import "piko.sh/piko"

type Response struct {
	Attribute string
	Text      string
	Icon      string
}

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
	return Response{Attribute: %s, Text: %s, Icon: %s}, piko.Metadata{}, nil
}
</script>
`,
		parityMainSelector,
		attributeSource, attributeSource,
		escapeStaticTextSource(input.text),
		parityIconSource, attributeSource,
		goStringLiteral(input.attribute), goStringLiteral(input.text), goStringLiteral(parityIconSource),
	)
	svgRoot := html.EscapeString(sanitiseSVGRoot(input.svgRoot))
	svg := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" aria-label="%s" data-root="%s"><path d="M0 0h24v24H0z"/></svg>`, svgRoot, svgRoot)
	return map[string]string{
		"pages/main.pk":      page,
		"lib/icons/fuzz.svg": svg,
	}
}

func valueFormattingProject(input valueFormattingInput) map[string]string {
	fields := []string{
		"Text", "Integer", "Small", "Unsigned", "Float", "Float32", "Flag",
		"Strings", "NilStrings", "Ints", "Floats", "Bytes",
		"Counts", "NilCounts",
		"Stringer", "StringerPointer", "NilStringer",
		"Marshaler", "MarshalerPointer", "NilMarshaler",
		"IntPointer", "NilIntPointer", "StringPointer", "NilStringPointer", "PointerSlice",
		"Pair", "PairPointer", "NilPair",
		"AnyText", "AnyInteger", "NilAny",
	}
	var template strings.Builder
	_, _ = fmt.Fprintf(&template, "<template>\n  <main id=%q>", parityMainSelector)
	for _, field := range fields {
		_, _ = fmt.Fprintf(&template, `<p id="value-%s" :data-value="state.%s">{{ state.%s }}</p>`, field, field, field)
	}
	template.WriteString("</main>\n</template>\n")
	text := goStringLiteral(input.text)
	_, _ = fmt.Fprintf(&template, `
<script type="application/x-go">
package main

import (
	"math"

	"piko.sh/piko"
)

type Label struct {
	Name string
}

func (label Label) String() string {
	return "label:" + label.Name
}

type Code struct {
	Value string
}

func (code Code) MarshalText() ([]byte, error) {
	return []byte("code:" + code.Value), nil
}

type Pair struct {
	Key   string
	Count int
}

type Response struct {
	Text             string
	Integer          int64
	Small            int8
	Unsigned         uint64
	Float            float64
	Float32          float32
	Flag             bool
	Strings          []string
	NilStrings       []string
	Ints             []int
	Floats           []float64
	Bytes            []byte
	Counts           map[string]int
	NilCounts        map[string]int
	Stringer         Label
	StringerPointer  *Label
	NilStringer      *Label
	Marshaler        Code
	MarshalerPointer *Code
	NilMarshaler     *Code
	IntPointer       *int
	NilIntPointer    *int
	StringPointer    *string
	NilStringPointer *string
	PointerSlice     []*int
	Pair             Pair
	PairPointer      *Pair
	NilPair          *Pair
	AnyText          any
	AnyInteger       any
	NilAny           any
}

func Render(r *piko.RequestData, props piko.NoProps) (Response, piko.Metadata, error) {
	text := %s
	integer := int(%d)
	float := math.Float64frombits(%d)
	return Response{
		Text:             text,
		Integer:          %d,
		Small:            int8(%d),
		Unsigned:         %d,
		Float:            float,
		Float32:          math.Float32frombits(%d),
		Flag:             %t,
		Strings:          []string{text, "second"},
		Ints:             []int{integer, 2},
		Floats:           []float64{float, 0.5},
		Bytes:            []byte(text),
		Counts:           map[string]int{text: integer, "zz": 1},
		Stringer:         Label{Name: text},
		StringerPointer:  &Label{Name: text},
		Marshaler:        Code{Value: text},
		MarshalerPointer: &Code{Value: text},
		IntPointer:       &integer,
		StringPointer:    &text,
		PointerSlice:     []*int{&integer, nil},
		Pair:             Pair{Key: text, Count: integer},
		PairPointer:      &Pair{Key: text, Count: integer},
		AnyText:          text,
		AnyInteger:       integer,
	}, piko.Metadata{}, nil
}
</script>
`,
		text,
		input.integer,
		input.floatBits,
		input.integer,
		int8(input.integer),
		input.unsigned,
		uint32(input.floatBits),
		input.flag,
	)
	return map[string]string{"pages/main.pk": template.String()}
}

func escapeStaticAttributeSource(value string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(value, "�"), `"`, "&quot;")
}

func escapeStaticTextSource(value string) string {
	return strings.NewReplacer("<", "&lt;", "{", "&#123;", "}", "&#125;").Replace(strings.ToValidUTF8(value, "�"))
}

func sanitiseSVGRoot(value string) string {
	return strings.ToValidUTF8(value, "�")
}

func goStringLiteral(value string) string {
	return strings.ReplaceAll(strconv.Quote(value), "<", `\x3c`)
}

func assertSVGRootAttributes(t *testing.T, root *html.Node, id string, title string, svgRoot string) {
	t.Helper()
	element := htmlprobe.FindElementByID(root, id)
	require.NotNil(t, element, "no #%s element", id)
	assert.Equal(t, "svg", element.Data)
	assert.ElementsMatch(t, []string{"id", "title", "xmlns", "viewBox", "aria-label", "data-root"}, htmlprobe.AttributeNames(element), "#%s attributes", id)
	assert.Equal(t, title, htmlprobe.ReplaceInvalidUTF8(htmlprobe.AttributeValue(element, "title")), "#%s title", id)
	assert.Equal(t, svgRoot, htmlprobe.ReplaceInvalidUTF8(htmlprobe.AttributeValue(element, "aria-label")), "#%s aria-label", id)
	assert.Equal(t, svgRoot, htmlprobe.ReplaceInvalidUTF8(htmlprobe.AttributeValue(element, "data-root")), "#%s data-root", id)
}
