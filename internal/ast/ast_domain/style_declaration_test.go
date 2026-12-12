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

package ast_domain

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCutStyleDeclaration(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name            string
		style           string
		wantDeclaration string
		wantRest        string
		wantFound       bool
	}{
		{name: "empty", style: "", wantDeclaration: "", wantRest: "", wantFound: false},
		{name: "no semicolon", style: "color: red", wantDeclaration: "color: red", wantRest: "", wantFound: false},
		{name: "plain split", style: "a:1;b:2", wantDeclaration: "a:1", wantRest: "b:2", wantFound: true},
		{name: "trailing semicolon", style: "a:1;", wantDeclaration: "a:1", wantRest: "", wantFound: true},
		{name: "double-quoted semicolon", style: `a:"x;y";b:2`, wantDeclaration: `a:"x;y"`, wantRest: "b:2", wantFound: true},
		{name: "single-quoted semicolon", style: `a:'x;y';b:2`, wantDeclaration: `a:'x;y'`, wantRest: "b:2", wantFound: true},
		{name: "escaped quote stays open", style: `a:"x\";y";b:2`, wantDeclaration: `a:"x\";y"`, wantRest: "b:2", wantFound: true},
		{name: "escaped backslash closes", style: `a:"x\\";b:2`, wantDeclaration: `a:"x\\"`, wantRest: "b:2", wantFound: true},
		{name: "data URI", style: "a:url(data:x;base64,AA);b:2", wantDeclaration: "a:url(data:x;base64,AA)", wantRest: "b:2", wantFound: true},
		{name: "nested parentheses", style: "a:f(g(;));b:2", wantDeclaration: "a:f(g(;))", wantRest: "b:2", wantFound: true},
		{name: "unmatched close parenthesis ignored", style: "a:1);b:2", wantDeclaration: "a:1)", wantRest: "b:2", wantFound: true},
		{name: "unterminated quote runs to end", style: `a:"x;b:2`, wantDeclaration: `a:"x;b:2`, wantRest: "", wantFound: false},
		{name: "unterminated group runs to end", style: "a:f(;b:2", wantDeclaration: "a:f(;b:2", wantRest: "", wantFound: false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			declaration, rest, found := CutStyleDeclaration(testCase.style)
			assert.Equal(t, testCase.wantDeclaration, declaration)
			assert.Equal(t, testCase.wantRest, rest)
			assert.Equal(t, testCase.wantFound, found)
		})
	}
}

func FuzzCutStyleDeclarationMatchesStringsCutWithoutNesting(f *testing.F) {
	f.Add("a:1;b:2")
	f.Add(";;")
	f.Fuzz(func(t *testing.T, style string) {
		declaration, rest, found := CutStyleDeclaration(style)
		assert.Equal(t, style, declaration+map[bool]string{true: ";", false: ""}[found]+rest)
		if strings.ContainsAny(style, `"'()`) {
			return
		}
		wantDeclaration, wantRest, wantFound := strings.Cut(style, ";")
		assert.Equal(t, wantDeclaration, declaration)
		assert.Equal(t, wantRest, rest)
		assert.Equal(t, wantFound, found)
	})
}

func TestCutStyleDeclaration_DoesNotAllocate(t *testing.T) {
	style := `background: url("data:image/png;base64,AAA"); color: red; margin: 0`
	allocations := testing.AllocsPerRun(100, func() {
		for remaining := style; remaining != ""; {
			_, rest, _ := CutStyleDeclaration(remaining)
			remaining = rest
		}
	})
	assert.Zero(t, allocations)
}

func FuzzCutStyleDeclarationMatchesSlowPath(f *testing.F) {
	f.Add("")
	f.Add("color: red")
	f.Add("background:#fff;color:#000")
	f.Add(`background: url("data:image/png;base64,AAA"); color: red`)
	f.Add(`a:"x\";y";b:2`)
	f.Add(`a:f(g(;));b:2`)
	f.Add(`a:1);b:2`)
	f.Fuzz(func(t *testing.T, style string) {
		gotDeclaration, gotRest, gotFound := CutStyleDeclaration(style)
		wantDeclaration, wantRest, wantFound := cutStyleDeclarationSlow(style)
		assert.Equal(t, wantDeclaration, gotDeclaration)
		assert.Equal(t, wantRest, gotRest)
		assert.Equal(t, wantFound, gotFound)
	})
}

func BenchmarkCutStyleDeclaration(b *testing.B) {
	cases := []struct {
		name  string
		style string
	}{
		{name: "single_no_semi", style: "background:radial-gradient(circle at 38% 32%, #fff8e6, #d4a441 72%, #9c7a2c)"},
		{name: "two_plain", style: "background:#f3f0ff;color:#5b35d5"},
		{name: "two_var_funcs", style: "background:var(--pp-primary-50);color:var(--pp-primary)"},
		{name: "data_uri", style: `background:url("data:image/png;base64,AAA");color:red;margin:0`},
	}
	for _, testCase := range cases {
		b.Run(testCase.name+"/fast", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				for remaining := testCase.style; remaining != ""; {
					_, rest, _ := CutStyleDeclaration(remaining)
					remaining = rest
				}
			}
		})
		b.Run(testCase.name+"/slow", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				for remaining := testCase.style; remaining != ""; {
					_, rest, _ := cutStyleDeclarationSlow(remaining)
					remaining = rest
				}
			}
		})
	}
}
