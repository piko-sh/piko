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
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/ast/ast_domain"
)

func warmupStylePool() {
	buffers := make([]*[]byte, 100)
	for i := range buffers {
		buffers[i] = ast_domain.GetByteBuf()
	}
	for _, buffer := range buffers {
		ast_domain.PutByteBuf(buffer)
	}
}

func TestBuildStyleStringBytes_FixedArityEquivalence(t *testing.T) {
	t.Parallel()

	warmupStylePool()

	testCases := []struct {
		name  string
		parts []string
	}{
		{
			name:  "two parts - property and value",
			parts: []string{"color: ", "red"},
		},
		{
			name:  "three parts - CSS variable",
			parts: []string{"--gradient-colour: var(", "blue", ")"},
		},
		{
			name:  "four parts - two properties",
			parts: []string{"color: ", "red", "; background: ", "white"},
		},
		{
			name:  "three parts - with semicolon",
			parts: []string{"display: ", "flex", ";"},
		},
		{
			name:  "four parts - complex property",
			parts: []string{"border: ", "1px", " solid ", "#ccc"},
		},
		{
			name:  "two parts - empty value",
			parts: []string{"color: ", ""},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var builder strings.Builder
			for _, p := range tc.parts {
				builder.WriteString(p)
			}
			concat := builder.String()
			expectedPtr := StylesFromStringBytes(concat)
			var expected string
			if expectedPtr != nil {
				expected = string(*expectedPtr)
				ast_domain.PutByteBuf(expectedPtr)
			}

			var actualPtr *[]byte
			switch len(tc.parts) {
			case 2:
				actualPtr = BuildStyleStringBytes2(tc.parts[0], tc.parts[1])
			case 3:
				actualPtr = BuildStyleStringBytes3(tc.parts[0], tc.parts[1], tc.parts[2])
			case 4:
				actualPtr = BuildStyleStringBytes4(tc.parts[0], tc.parts[1], tc.parts[2], tc.parts[3])
			}

			var actual string
			if actualPtr != nil {
				actual = string(*actualPtr)
				ast_domain.PutByteBuf(actualPtr)
			}

			if actual != expected {
				t.Errorf("mismatch for parts %v:\n  expected: %q\n  actual:   %q", tc.parts, expected, actual)
			}
		})
	}
}

func TestBuildStyleStringBytesV_Equivalence(t *testing.T) {
	t.Parallel()

	warmupStylePool()

	testCases := []struct {
		name  string
		parts []string
	}{
		{
			name:  "one part",
			parts: []string{"color: red"},
		},
		{
			name:  "two parts",
			parts: []string{"color: ", "red"},
		},
		{
			name:  "three parts",
			parts: []string{"--var: ", "value", ";"},
		},
		{
			name:  "four parts",
			parts: []string{"color: ", "red", "; bg: ", "blue"},
		},
		{
			name:  "five parts - falls back to concat",
			parts: []string{"color: ", "red", "; bg: ", "blue", "; opacity: 1"},
		},
		{
			name:  "empty",
			parts: []string{},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var builder strings.Builder
			for _, p := range tc.parts {
				builder.WriteString(p)
			}
			concat := builder.String()

			var expected string
			if len(tc.parts) > 0 {
				expectedPtr := StylesFromStringBytes(concat)
				if expectedPtr != nil {
					expected = string(*expectedPtr)
					ast_domain.PutByteBuf(expectedPtr)
				}
			}

			actualPtr := BuildStyleStringBytesV(tc.parts...)
			var actual string
			if actualPtr != nil {
				actual = string(*actualPtr)
				ast_domain.PutByteBuf(actualPtr)
			}

			if actual != expected {
				t.Errorf("mismatch for parts %v:\n  expected: %q\n  actual:   %q", tc.parts, expected, actual)
			}
		})
	}
}

func TestBuildStyleStringBytes_SpecialCases(t *testing.T) {
	t.Parallel()

	warmupStylePool()

	testCases := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "simple property",
			input:    "color: red",
			expected: "color:red;",
		},
		{
			name:     "multiple properties - sorted alphabetically",
			input:    "color: red; background: blue",
			expected: "background:blue;color:red;",
		},
		{
			name:     "CSS variable",
			input:    "--gradient-colour: var(blue)",
			expected: "--gradient-colour:var(blue);",
		},
		{
			name:     "with extra whitespace - normalised",
			input:    "color:  red ;  background:   blue  ",
			expected: "background:blue;color:red;",
		},
		{
			name:     "empty string",
			input:    "",
			expected: "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			resultPtr := StylesFromStringBytes(tc.input)
			var result string
			if resultPtr != nil {
				result = string(*resultPtr)
				ast_domain.PutByteBuf(resultPtr)
			}

			if result != tc.expected {
				t.Errorf("StylesFromStringBytes(%q):\n  expected: %q\n  actual:   %q", tc.input, tc.expected, result)
			}
		})
	}
}

func TestReleaseStyleConcatBuf_DropsOversizedBuffers(t *testing.T) {
	for range 16 {
		oversized := make([]byte, 0, maxPooledStyleConcatCapacity+1)
		releaseStyleConcatBuf(&oversized)

		reused := acquireStyleConcatBuf(0)
		assert.LessOrEqual(t, cap(*reused), maxPooledStyleConcatCapacity)
		releaseStyleConcatBuf(reused)
	}
}

func TestBuildClassBytes_JoinsPartsBeforeSplittingClasses(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name  string
		parts []string
		want  string
	}{
		{name: "interpolation inside a class name", parts: []string{"card theme-", "dark", " status--", "ok"}, want: "card theme-dark status--ok"},
		{name: "static class then separator", parts: []string{"product-category", " ", "category-", "tools"}, want: "product-category category-tools"},
		{name: "duplicates across parts", parts: []string{"a b", " b c"}, want: "a b c"},
		{name: "empty parts", parts: []string{"", ""}, want: ""},
		{name: "conditional parts", parts: []string{"nav-link", "", " active", ""}, want: "nav-link active"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			arena := ast_domain.GetArena()
			defer ast_domain.PutArena(arena)

			assert.Equal(t, testCase.want, classBytesText(buildClassBytesArenaByArity(arena, testCase.parts)))
			assert.Equal(t, testCase.want, classBytesText(BuildClassBytesVArena(arena, testCase.parts...)))
			assert.Equal(t, testCase.want, classBytesText(buildClassBytesByArity(testCase.parts)))
			assert.Equal(t, testCase.want, classBytesText(BuildClassBytesV(testCase.parts...)))
			assert.Equal(t, ClassesFromString(strings.Join(testCase.parts, "")), testCase.want)
		})
	}
}

func FuzzBuildClassBytesMatchesJoinedClassString(f *testing.F) {
	f.Add("card theme-", "dark", " status--", "ok")
	f.Add("a b", " b c", "", "a")
	f.Add("", "", "", "")
	f.Add("x\ty", "\n", "z ", " x")
	f.Fuzz(func(t *testing.T, first, second, third, fourth string) {
		parts := []string{first, second, third, fourth}
		want := ClassesFromString(strings.Join(parts, ""))

		arena := ast_domain.GetArena()
		defer ast_domain.PutArena(arena)

		require.Equal(t, want, classBytesText(BuildClassBytes4Arena(arena, first, second, third, fourth)), "BuildClassBytes4Arena(%q)", parts)
		require.Equal(t, want, classBytesText(BuildClassBytes2Arena(arena, first+second, third+fourth)), "BuildClassBytes2Arena(%q)", parts)
		require.Equal(t, want, classBytesText(BuildClassBytesVArena(arena, parts...)), "BuildClassBytesVArena(%q)", parts)
		require.Equal(t, want, classBytesText(BuildClassBytes4(first, second, third, fourth)), "BuildClassBytes4(%q)", parts)
	})
}

func buildClassBytesArenaByArity(arena *ast_domain.RenderArena, parts []string) *[]byte {
	padded := append(append([]string(nil), parts...), make([]string, 8)...)
	switch {
	case len(parts) <= 2:
		return BuildClassBytes2Arena(arena, padded[0], padded[1])
	case len(parts) <= 4:
		return BuildClassBytes4Arena(arena, padded[0], padded[1], padded[2], padded[3])
	case len(parts) <= 6:
		return BuildClassBytes6Arena(arena, padded[0], padded[1], padded[2], padded[3], padded[4], padded[5])
	default:
		return BuildClassBytes8Arena(arena, padded[0], padded[1], padded[2], padded[3], padded[4], padded[5], padded[6], padded[7])
	}
}

func buildClassBytesByArity(parts []string) *[]byte {
	padded := append(append([]string(nil), parts...), make([]string, 8)...)
	switch {
	case len(parts) <= 2:
		return BuildClassBytes2(padded[0], padded[1])
	case len(parts) <= 4:
		return BuildClassBytes4(padded[0], padded[1], padded[2], padded[3])
	case len(parts) <= 6:
		return BuildClassBytes6(padded[0], padded[1], padded[2], padded[3], padded[4], padded[5])
	default:
		return BuildClassBytes8(padded[0], padded[1], padded[2], padded[3], padded[4], padded[5], padded[6], padded[7])
	}
}

func classBytesText(buffer *[]byte) string {
	if buffer == nil {
		return ""
	}
	return string(*buffer)
}

func TestClassIf(t *testing.T) {
	t.Parallel()

	assert.Equal(t, " active", ClassIf(true, " active"))
	assert.Empty(t, ClassIf(false, " active"))
}

func TestStyleDeclarationsArena(t *testing.T) {
	t.Parallel()

	arena := ast_domain.GetArena()
	defer ast_domain.PutArena(arena)

	assert.Equal(t, "color:red;margin:0;", classBytesText(StyleDeclarations2Arena(arena, "color", " red ", "margin", "0")))
	assert.Equal(t, "margin:0;", classBytesText(StyleDeclarations2Arena(arena, "color", "  ", "margin", "0")))
	assert.Nil(t, StyleDeclarations2Arena(arena, "color", "", "", ""))
	assert.Equal(t, "a:1;d:4;", classBytesText(StyleDeclarations4Arena(arena, "a", "1", "b", "", "c", " ", "d", "4")))
	assert.Equal(t, "a:1;", classBytesText(StyleDeclarationsVArena(arena, "a", "1", "trailing")))
	assert.Nil(t, StyleDeclarationsVArena(arena))
}

func FuzzLoweredClassObjectMatchesRuntimeMerge(f *testing.F) {
	f.Add("nav-link", "active", true, "", false)
	f.Add("card", "card--active", true, "card--error", true)
	f.Add("", "b", true, "a", true)
	f.Add("x y", "y z", true, "x", false)
	f.Fuzz(func(t *testing.T, static, firstKey string, firstValue bool, secondKey string, secondValue bool) {
		classes := map[string]bool{firstKey: firstValue, secondKey: secondValue}
		arena := ast_domain.GetArena()
		defer ast_domain.PutArena(arena)

		want := classBytesText(MergeClassesBytesArena(arena, static, classes))
		parts := lowerClassObject(static, classes)
		got := classBytesText(BuildClassBytesVArena(arena, parts...))
		if got != want {
			t.Fatalf("lowered %q = %q, runtime merge = %q", parts, got, want)
		}
	})
}

func FuzzLoweredStyleObjectMatchesRuntimeMerge(f *testing.F) {
	f.Add("color: red; margin: 0", "color", "blue", "padding", "1px")
	f.Add("", "background-color", "  ", "font-size", "16px")
	f.Add("font-size: 12px", "fontSize", "14px", "margin", "")
	f.Add("a:1;a:2", "a", "", "b", "x")
	f.Fuzz(func(t *testing.T, static, firstKey, firstValue, secondKey, secondValue string) {
		styles := map[string]string{firstKey: firstValue, secondKey: secondValue}
		namesAndValues, ok := lowerStyleObject(static, styles)
		if !ok {
			return
		}
		arena := ast_domain.GetArena()
		defer ast_domain.PutArena(arena)

		want := classBytesText(MergeStylesBytesArena(arena, static, styles))
		got := classBytesText(StyleDeclarationsVArena(arena, namesAndValues...))
		if got != want {
			t.Fatalf("lowered %q = %q, runtime merge = %q", namesAndValues, got, want)
		}
	})
}

func lowerClassObject(static string, classes map[string]bool) []string {
	parts := make([]string, 0, len(classes)+1)
	if static != "" {
		parts = append(parts, static)
	}
	for _, key := range slices.Sorted(maps.Keys(classes)) {
		class := key
		if len(parts) > 0 {
			class = " " + key
		}
		parts = append(parts, ClassIf(classes[key], class))
	}
	return parts
}

func lowerStyleObject(static string, styles map[string]string) ([]string, bool) {
	keys := slices.Sorted(maps.Keys(styles))
	previous := ""
	for i, key := range keys {
		name := toKebabCase(key)
		if name == "" || (i > 0 && name <= previous) {
			return nil, false
		}
		previous = name
	}
	byName := make(map[string]string)
	parseStyleStringToMap(static, byName)
	for _, key := range keys {
		byName[toKebabCase(key)] = styles[key]
	}
	namesAndValues := make([]string, 0, 2*len(byName))
	for _, name := range slices.Sorted(maps.Keys(byName)) {
		namesAndValues = append(namesAndValues, name, byName[name])
	}
	return namesAndValues, true
}
