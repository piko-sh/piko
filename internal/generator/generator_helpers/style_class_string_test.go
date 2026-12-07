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
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/ast/ast_domain"
)

func TestClassesFromString(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name  string
		input string
		want  string
	}{
		{name: "single class", input: "btn", want: "btn"},
		{name: "multiple classes", input: "btn btn-primary", want: "btn btn-primary"},
		{name: "duplicates removed", input: "a b a", want: "a b"},
		{name: "extra whitespace trimmed", input: "  a   b  ", want: "a b"},
		{name: "empty string", input: "", want: ""},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := ClassesFromString(tc.input)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestClassesFromSlice(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name  string
		want  string
		input []string
	}{
		{name: "empty slice", input: []string{}, want: ""},
		{name: "nil slice", input: nil, want: ""},
		{name: "single class", input: []string{"btn"}, want: "btn"},
		{name: "multiple classes", input: []string{"btn", "btn-primary"}, want: "btn btn-primary"},
		{name: "duplicates removed", input: []string{"a", "b", "a"}, want: "a b"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := ClassesFromSlice(tc.input)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestClassesFromMapStringBool(t *testing.T) {
	t.Parallel()

	t.Run("empty map", func(t *testing.T) {
		t.Parallel()

		got := ClassesFromMapStringBool(map[string]bool{})
		assert.Equal(t, "", got)
	})

	t.Run("all false", func(t *testing.T) {
		t.Parallel()

		got := ClassesFromMapStringBool(map[string]bool{"a": false, "b": false})
		assert.Equal(t, "", got)
	})

	t.Run("mixed true and false", func(t *testing.T) {
		t.Parallel()

		got := ClassesFromMapStringBool(map[string]bool{"b": true, "a": true, "c": false})
		assert.Equal(t, "a b", got)
	})

	t.Run("single true", func(t *testing.T) {
		t.Parallel()

		got := ClassesFromMapStringBool(map[string]bool{"active": true})
		assert.Equal(t, "active", got)
	})
}

func TestMergeClasses(t *testing.T) {
	t.Parallel()

	t.Run("empty values", func(t *testing.T) {
		t.Parallel()

		got := MergeClasses()
		assert.Equal(t, "", got)
	})

	t.Run("string values", func(t *testing.T) {
		t.Parallel()

		got := MergeClasses("btn", "btn-primary")
		assert.Equal(t, "btn btn-primary", got)
	})

	t.Run("string slice value", func(t *testing.T) {
		t.Parallel()

		got := MergeClasses([]string{"a", "b"})
		assert.Equal(t, "a b", got)
	})

	t.Run("map string bool", func(t *testing.T) {
		t.Parallel()

		got := MergeClasses(map[string]bool{"active": true, "disabled": false})
		assert.Equal(t, "active", got)
	})

	t.Run("map string any with truthiness", func(t *testing.T) {
		t.Parallel()

		got := MergeClasses(map[string]any{"visible": true, "hidden": false})
		assert.Equal(t, "visible", got)
	})

	t.Run("slice any", func(t *testing.T) {
		t.Parallel()

		got := MergeClasses([]any{"x", "y"})
		assert.Equal(t, "x y", got)
	})

	t.Run("nil value handled", func(t *testing.T) {
		t.Parallel()

		got := MergeClasses("btn", nil)
		assert.Equal(t, "btn", got)
	})

	t.Run("deduplicated across values", func(t *testing.T) {
		t.Parallel()

		got := MergeClasses("a b", "b c")
		assert.Equal(t, "a b c", got)
	})
}

func TestStylesFromString(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name  string
		input string
		want  string
	}{
		{name: "empty string", input: "", want: ""},
		{name: "single property", input: "color: red", want: "color:red;"},
		{name: "multiple properties sorted", input: "font-size: 12px; color: red", want: "color:red;font-size:12px;"},
		{name: "trailing semicolon", input: "color: red;", want: "color:red;"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := StylesFromString(tc.input)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestStylesFromStringMap(t *testing.T) {
	t.Parallel()

	t.Run("empty map", func(t *testing.T) {
		t.Parallel()

		got := StylesFromStringMap(map[string]string{})
		assert.Equal(t, "", got)
	})

	t.Run("single property", func(t *testing.T) {
		t.Parallel()

		got := StylesFromStringMap(map[string]string{"color": "red"})
		assert.Equal(t, "color:red;", got)
	})

	t.Run("camelCase converted to kebab-case", func(t *testing.T) {
		t.Parallel()

		got := StylesFromStringMap(map[string]string{"fontSize": "12px"})
		assert.Equal(t, "font-size:12px;", got)
	})
}

func TestMergeStyles(t *testing.T) {
	t.Parallel()

	t.Run("empty values", func(t *testing.T) {
		t.Parallel()

		got := MergeStyles()
		assert.Equal(t, "", got)
	})

	t.Run("string value", func(t *testing.T) {
		t.Parallel()

		got := MergeStyles("color: red; font-size: 12px")
		assert.Equal(t, "color:red;font-size:12px;", got)
	})

	t.Run("map string string", func(t *testing.T) {
		t.Parallel()

		got := MergeStyles(map[string]string{"color": "blue"})
		assert.Equal(t, "color:blue;", got)
	})

	t.Run("map string any", func(t *testing.T) {
		t.Parallel()

		got := MergeStyles(map[string]any{"color": "green"})
		assert.Equal(t, "color:green;", got)
	})

	t.Run("later value overrides earlier", func(t *testing.T) {
		t.Parallel()

		got := MergeStyles("color: red", map[string]string{"color": "blue"})
		assert.Equal(t, "color:blue;", got)
	})

	t.Run("map string any with nil value removes key", func(t *testing.T) {
		t.Parallel()

		got := MergeStyles("color: red; font-size: 12px", map[string]any{"color": nil})
		assert.Equal(t, "font-size:12px;", got)
	})

	t.Run("unsupported type ignored", func(t *testing.T) {
		t.Parallel()

		got := MergeStyles("color: red", 42)
		assert.Equal(t, "color:red;", got)
	})
}

func TestBuildClassBytes2(t *testing.T) {
	t.Parallel()

	warmupStylePool()
	result := BuildClassBytes2("btn", " btn-primary")
	require.NotNil(t, result)
	defer ast_domain.PutByteBuf(result)
	assert.Equal(t, "btn btn-primary", string(*result))
}

func TestBuildClassBytes4(t *testing.T) {
	t.Parallel()

	warmupStylePool()
	result := BuildClassBytes4("a", " b", " c", " d")
	require.NotNil(t, result)
	defer ast_domain.PutByteBuf(result)
	assert.Equal(t, "a b c d", string(*result))
}

func TestBuildClassBytes6(t *testing.T) {
	t.Parallel()

	warmupStylePool()
	result := BuildClassBytes6("a", " b", " c", " d", " e", " f")
	require.NotNil(t, result)
	defer ast_domain.PutByteBuf(result)
	assert.Equal(t, "a b c d e f", string(*result))
}

func TestBuildClassBytes8(t *testing.T) {
	t.Parallel()

	warmupStylePool()
	result := BuildClassBytes8("a", " b", " c", " d", " e", " f", " g", " h")
	require.NotNil(t, result)
	defer ast_domain.PutByteBuf(result)
	assert.Equal(t, "a b c d e f g h", string(*result))
}

func TestBuildClassBytes2Deduplication(t *testing.T) {
	t.Parallel()

	warmupStylePool()
	result := BuildClassBytes2("a b", " b c")
	require.NotNil(t, result)
	defer ast_domain.PutByteBuf(result)
	assert.Equal(t, "a b c", string(*result))
}

func TestBuildClassBytes2Empty(t *testing.T) {
	t.Parallel()

	warmupStylePool()
	result := BuildClassBytes2("", "")
	assert.Nil(t, result)
}

func TestAppendHiddenToStyleBytes(t *testing.T) {
	t.Parallel()

	t.Run("nil input returns hidden style", func(t *testing.T) {
		t.Parallel()

		warmupStylePool()
		result := AppendHiddenToStyleBytes(nil)
		require.NotNil(t, result)
		defer ast_domain.PutByteBuf(result)
		assert.Contains(t, string(*result), "display")
	})

	t.Run("existing style gets hidden appended", func(t *testing.T) {
		t.Parallel()

		warmupStylePool()
		existing := StylesFromStringBytes("color:red;")
		require.NotNil(t, existing)
		result := AppendHiddenToStyleBytes(existing)
		defer ast_domain.PutByteBuf(result)
		s := string(*result)
		assert.Contains(t, s, "color:red")
		assert.Contains(t, s, "display")
	})
}

func TestMergeStylesBytes(t *testing.T) {
	t.Parallel()

	warmupStylePool()

	t.Run("string style parsed correctly", func(t *testing.T) {
		t.Parallel()

		result := MergeStylesBytes("color: red", nil, nil)
		require.NotNil(t, result)
		defer ast_domain.PutByteBuf(result)
		assert.Equal(t, "color:red;", string(*result))
	})

	t.Run("nil static and nil dynamic returns nil", func(t *testing.T) {
		t.Parallel()

		result := MergeStylesBytes("", nil, nil)
		assert.Nil(t, result)
	})
}

func TestClassesFromSliceAnyEdgeCases(t *testing.T) {
	t.Parallel()

	t.Run("empty slice any", func(t *testing.T) {
		t.Parallel()

		got := MergeClasses([]any{})
		assert.Equal(t, "", got)
	})

	t.Run("slice with non-string items", func(t *testing.T) {
		t.Parallel()

		got := MergeClasses([]any{42, true, ""})
		assert.Equal(t, "", got)
	})
}

func TestClassesFromMapStringAnyEdgeCases(t *testing.T) {
	t.Parallel()

	t.Run("empty map any", func(t *testing.T) {
		t.Parallel()

		got := MergeClasses(map[string]any{})
		assert.Equal(t, "", got)
	})

	t.Run("all falsy values", func(t *testing.T) {
		t.Parallel()

		got := MergeClasses(map[string]any{"a": false, "b": 0, "c": ""})
		assert.Equal(t, "", got)
	})
}

func referenceStylesFromString(raw string) string {
	stylesMap := make(map[string]string)
	parseStyleStringToMap(raw, stylesMap)
	if len(stylesMap) == 0 {
		return ""
	}
	keys := slices.Sorted(maps.Keys(stylesMap))
	var builder strings.Builder
	for _, key := range keys {
		builder.WriteString(key)
		builder.WriteByte(':')
		builder.WriteString(stylesMap[key])
		builder.WriteByte(';')
	}
	return builder.String()
}

func referenceAppendStyleAttr(dst []byte, raw string) []byte {
	normalised := referenceStylesFromString(raw)
	if normalised == "" {
		return dst
	}
	dst = append(dst, ` style="`...)
	dst = ast_domain.AppendHTMLEscaped(dst, normalised)
	return append(dst, '"')
}

func referenceStylesFromStringMap(styles map[string]string) string {
	targetMap := make(map[string]string, len(styles))
	mergeStyleMapString(targetMap, styles)
	if len(targetMap) == 0 {
		return ""
	}
	keys := slices.Sorted(maps.Keys(targetMap))
	var builder strings.Builder
	for _, key := range keys {
		builder.WriteString(key)
		builder.WriteByte(':')
		builder.WriteString(targetMap[key])
		builder.WriteByte(';')
	}
	return builder.String()
}

func TestAppendStyleAttrFromString_ParityWithReference(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name  string
		input string
		want  string
	}{
		{name: "empty string", input: "", want: "<div"},
		{name: "whitespace only", input: "   \t\n  ", want: "<div"},
		{name: "semicolons only", input: ";;;", want: "<div"},
		{name: "missing colon", input: "color red", want: "<div"},
		{name: "empty key", input: ":red", want: "<div"},
		{name: "empty value", input: "color:   ", want: "<div"},
		{name: "single declaration no semicolon", input: "width:85%", want: `<div style="width:85%;"`},
		{name: "single declaration trailing semicolon", input: "width:85%;", want: `<div style="width:85%;"`},
		{name: "single declaration whitespace", input: "  width : 85% ; ", want: `<div style="width:85%;"`},
		{name: "single declaration with colon in value", input: "background: url(https://example.com/a.png)", want: `<div style="background:url(https://example.com/a.png);"`},
		{name: "single declaration CSS variable preserves case", input: "--myVar: 12px", want: `<div style="--myVar:12px;"`},
		{name: "two declarations unsorted", input: "color:#000;background:#fff", want: `<div style="background:#fff;color:#000;"`},
		{name: "duplicate property last wins", input: "color:red;background:blue;color:green", want: `<div style="background:blue;color:green;"`},
		{name: "empty value does not clear earlier key", input: "color:red;color:  ;margin:0", want: `<div style="color:red;margin:0;"`},
		{name: "duplicate semicolons and trailing spaces", input: ";color: red;; ; font-weight: 400;;", want: `<div style="color:red;font-weight:400;"`},
		{name: "three declarations", input: "padding-left:28px;color:var(--pp-gray-600);font-weight:400", want: `<div style="color:var(--pp-gray-600);font-weight:400;padding-left:28px;"`},
		{name: "exactly 8 declarations stack boundary", input: "h:8;g:7;f:6;e:5;d:4;c:3;b:2;a:1", want: `<div style="a:1;b:2;c:3;d:4;e:5;f:6;g:7;h:8;"`},
		{name: "8 declarations plus duplicate update stays on stack", input: "h:8;g:7;f:6;e:5;d:4;c:3;b:2;a:1;a:99", want: `<div style="a:99;b:2;c:3;d:4;e:5;f:6;g:7;h:8;"`},
		{name: "9 declarations map fallback", input: "i:9;h:8;g:7;f:6;e:5;d:4;c:3;b:2;a:1", want: `<div style="a:1;b:2;c:3;d:4;e:5;f:6;g:7;h:8;i:9;"`},
		{name: "10 declarations with duplicates and empties", input: "j:10;i:9;h:8;g:7;f:6;e:5;d:4;c:3;b:2;a:1;e:55;c:", want: `<div style="a:1;b:2;c:3;d:4;e:55;f:6;g:7;h:8;i:9;j:10;"`},
		{name: "single declaration HTML metacharacters", input: `content:"a<b&c>'d"`, want: `<div style="content:&quot;a&lt;b&amp;c&gt;&#39;d&quot;;"`},
		{name: "multi declaration HTML metacharacters", input: `font-family:'Times', "Serif";content:a<b>c&d`, want: `<div style="content:a&lt;b&gt;c&amp;d;font-family:&#39;Times&#39;, &quot;Serif&quot;;"`},
		{name: "overflow declaration HTML metacharacters", input: `i:"9";h:8;g:7;f:6;e:5;d:4;c:3;b:2;a:<1>&'x'`, want: `<div style="a:&lt;1&gt;&amp;&#39;x&#39;;b:2;c:3;d:4;e:5;f:6;g:7;h:8;i:&quot;9&quot;;"`},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			prefix := []byte("<div")
			gotAttr := string(AppendStyleAttrFromString(append([]byte(nil), prefix...), testCase.input))
			wantRefAttr := string(referenceAppendStyleAttr(append([]byte(nil), prefix...), testCase.input))

			assert.Equal(t, testCase.want, gotAttr)
			assert.Equal(t, wantRefAttr, gotAttr)
			assert.Equal(t, referenceStylesFromString(testCase.input), StylesFromString(testCase.input))
		})
	}
}

func TestStylesFromStringMap_StackAndOverflowParity(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		styles map[string]string
		name   string
	}{
		{name: "empty map", styles: map[string]string{}},
		{name: "single camelCase", styles: map[string]string{"fontSize": " 14px "}},
		{name: "empty value ignored", styles: map[string]string{"color": "red", "margin": "   ", "": "ignored"}},
		{name: "8 properties boundary", styles: map[string]string{
			"zIndex": "10", "backgroundColor": "#fff", "fontSize": "12px", "lineHeight": "1.5",
			"marginTop": "4px", "paddingLeft": "8px", "color": "#000", "display": "flex",
		}},
		{name: "9 properties map fallback", styles: map[string]string{
			"zIndex": "10", "backgroundColor": "#fff", "fontSize": "12px", "lineHeight": "1.5",
			"marginTop": "4px", "paddingLeft": "8px", "color": "#000", "display": "flex",
			"borderRadius": "4px",
		}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, referenceStylesFromStringMap(testCase.styles), StylesFromStringMap(testCase.styles))
		})
	}
}

func TestMergeStyles_StackAndOverflow(t *testing.T) {
	t.Parallel()

	t.Run("map empty value removes key set by earlier string", func(t *testing.T) {
		t.Parallel()

		got := MergeStyles("color: red; font-size: 12px", map[string]string{"fontSize": "  "})
		assert.Equal(t, "color:red;", got)
	})

	t.Run("overflows stack cleanly across multiple values", func(t *testing.T) {
		t.Parallel()

		got := MergeStyles(
			"e:5;d:4;c:3;b:2;a:1",
			"j:10;i:9;h:8;g:7;f:6",
			map[string]string{"a": "100", "j": ""},
		)
		assert.Equal(t, "a:100;b:2;c:3;d:4;e:5;f:6;g:7;h:8;i:9;", got)
	})
}

func TestAppendStyleAttrFromString_ZeroAllocsPerRun(t *testing.T) {
	inputs := []string{
		"",
		"width:85%",
		"width:85%;",
		"background:#fff;color:#000",
		"padding-left:28px;color:var(--pp-gray-600);font-weight:400",
		"h:8;g:7;f:6;e:5;d:4;c:3;b:2;a:1",
		`content:"hello"&'world'`,
	}

	buffer := make([]byte, 0, 256)
	for _, input := range inputs {
		allocs := testing.AllocsPerRun(100, func() {
			buffer = AppendStyleAttrFromString(buffer[:0], input)
		})
		assert.Equal(t, float64(0), allocs, "AppendStyleAttrFromString(%q) must allocate 0 times", input)
	}

	allocsNormalised := testing.AllocsPerRun(100, func() {
		_ = StylesFromString("width:85%;")
	})
	assert.Equal(t, float64(0), allocsNormalised, "StylesFromString on already-normalised single declaration must allocate 0 times")
}

func FuzzAppendStyleAttrFromStringMatchesReference(f *testing.F) {
	f.Add("")
	f.Add("width:85%")
	f.Add("background:#fff;color:#000")
	f.Add("padding-left:28px;color:var(--pp-gray-600);font-weight:400")
	f.Add("a:1;b:2;c:3;d:4;e:5;f:6;g:7;h:8;i:9")
	f.Add(`a:"<>&'";b: 2 ; a: `)

	f.Fuzz(func(t *testing.T, raw string) {
		wantStr := referenceStylesFromString(raw)
		require.Equal(t, wantStr, StylesFromString(raw))

		wantAttr := string(referenceAppendStyleAttr(nil, raw))
		gotAttr := string(AppendStyleAttrFromString(nil, raw))
		require.Equal(t, wantAttr, gotAttr)
	})
}

func TestStyleAndClassBuilderPools_DropOversizedBuilders(t *testing.T) {
	oversizedStyle := &styleBuilder{
		stylesMap: make(map[string]string, maxPooledStyleEntries+1),
		keys:      make([]string, 0, maxPooledStyleEntries+1),
	}
	for index := range maxPooledStyleEntries + 1 {
		oversizedStyle.stylesMap[fmt.Sprintf("p%d", index)] = "1"
	}
	releaseStyleBuilder(oversizedStyle)
	assert.Len(t, oversizedStyle.stylesMap, maxPooledStyleEntries+1, "oversized style builder must be dropped rather than reset and pooled")

	oversizedClass := &classBuilder{
		seen:   make(map[string]struct{}, maxPooledClassEntries+1),
		buffer: bytes.NewBuffer(make([]byte, 0, maxPooledClassBufCapacity+1)),
	}
	oversizedClass.seen["a"] = struct{}{}
	releaseClassBuilder(oversizedClass)
	assert.Len(t, oversizedClass.seen, 1, "oversized class builder must be dropped rather than reset and pooled")

	classBuilderPool.Put("not-a-builder")
	fallback := acquireClassBuilder()
	require.NotNil(t, fallback)
	require.NotNil(t, fallback.buffer)
	processClassString(fallback, "alpha beta alpha")
	assert.Equal(t, "alpha beta", fallback.buffer.String())
	releaseClassBuilder(fallback)
}
