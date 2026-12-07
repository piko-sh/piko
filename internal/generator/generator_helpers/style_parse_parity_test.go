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

package generator_helpers

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/midend/midend_domain/analysis"
)

func TestMidendStylePropertyNameMatchesRuntime(t *testing.T) {
	t.Parallel()

	testCases := []string{
		"",
		"color",
		"backgroundColor",
		"BorderTopWidth",
		"--custom-property",
		"webkitTransform",
		"aB",
		"font-size",
	}

	for _, key := range testCases {
		t.Run(key, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, toKebabCase(key), analysis.StylePropertyName(key))
		})
	}
}

func TestMidendStyleDeclarationsMatchRuntime(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name  string
		style string
	}{
		{name: "empty", style: ""},
		{name: "single declaration", style: "color: red"},
		{name: "multiple declarations", style: "color: red; margin: 0"},
		{name: "later declaration overrides earlier", style: "a:1;a:2"},
		{name: "empty value ignored", style: "color: ; margin: 0"},
		{name: "missing colon ignored", style: "color red; margin: 0"},
		{name: "trailing semicolon", style: "padding: 1px 2px;"},
		{name: "empty declarations", style: ";;color: red;; ;margin:0;;"},
		{name: "only semicolons", style: ";;;"},
		{name: "surrounding whitespace", style: "  font-size :  12px  ;  "},
		{name: "colon inside value", style: "background: url(http://example.com/a.png)"},
		{name: "data URI", style: `background: url("data:image/png;base64,AAA"); color: red`},
		{name: "unquoted data URI", style: "background-image: url(data:image/svg+xml;utf8,<svg/>); color: red"},
		{name: "double-quoted semicolon", style: `content: "a;b"; color: red`},
		{name: "single-quoted semicolon", style: `content: 'a;b'; color: red`},
		{name: "nested parentheses", style: "width: calc(100% - (2px; 3px)); color: red"},
		{name: "escaped double quote", style: `content: "a\";b"; color: red`},
		{name: "escaped single quote", style: `content: 'it\'s;x'; color: red`},
		{name: "escaped backslash closes string", style: `content: "a\\"; color: red`},
		{name: "quote inside parentheses", style: `background: url(';'); color: red`},
		{name: "unbalanced double quote", style: `content: "a;b; color: red`},
		{name: "unbalanced single quote", style: `content: 'a;b; color: red`},
		{name: "unbalanced open parenthesis", style: "width: calc(1px; color: red"},
		{name: "unbalanced close parenthesis", style: "width: 1px); color: red"},
		{name: "trailing backslash in string", style: `content: "a\`},
		{name: "important", style: "color: red !important; margin: 0 !important"},
		{name: "important with quoted semicolon", style: `content: ";" !important`},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assertStyleParsersAgree(t, testCase.style)
		})
	}
}

func FuzzMidendStyleDeclarationsMatchRuntime(f *testing.F) {
	f.Add("color: red; margin: 0")
	f.Add(`background: url("data:image/png;base64,AAA"); color: red`)
	f.Add(`content: "a\\";b'; x: (;)`)
	f.Add("a:(((;;)));b:'\\';c:\"")
	f.Fuzz(func(t *testing.T, style string) {
		assertStyleParsersAgree(t, style)
	})
}

func assertStyleParsersAgree(t *testing.T, style string) {
	t.Helper()

	runtimeDeclarations := make(map[string]string)
	parseStyleStringToMap(style, runtimeDeclarations)
	assert.Equal(t, runtimeDeclarations, analysis.StyleDeclarationsFromString(style), "midend and runtime map parsers")

	var declarations [stackStyleDeclarationCapacity]styleDeclaration
	if count, fits := parseStyleStringIntoStack(style, &declarations, 0); fits {
		stackDeclarations := make(map[string]string, count)
		for _, declaration := range declarations[:count] {
			stackDeclarations[declaration.key] = declaration.value
		}
		assert.Equal(t, runtimeDeclarations, stackDeclarations, "runtime stack and map parsers")
	}
}
