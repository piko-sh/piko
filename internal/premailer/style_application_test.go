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

package premailer

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/esbuild/logger"
)

func TestShouldApplyProperty(t *testing.T) {
	testCases := []struct {
		existingProp  *property
		originalProps map[string]bool
		name          string
		propName      string
		reason        string
		newProp       property
		expected      bool
	}{
		{
			name:          "Apply new property when nothing exists",
			propName:      "color",
			newProp:       property{value: "red", important: false},
			existingProp:  nil,
			originalProps: nil,
			expected:      true,
			reason:        "Should apply when no existing property",
		},
		{
			name:          "Normal rule overrides normal rule (specificity wins)",
			propName:      "color",
			newProp:       property{value: "blue", important: false},
			existingProp:  &property{value: "red", important: false},
			originalProps: nil,
			expected:      true,
			reason:        "Higher specificity rule should override",
		},
		{
			name:          "Important rule overrides normal rule",
			propName:      "color",
			newProp:       property{value: "blue", important: true},
			existingProp:  &property{value: "red", important: false},
			originalProps: nil,
			expected:      true,
			reason:        "Important rule should override normal rule",
		},
		{
			name:          "Important rule overrides important rule (specificity wins)",
			propName:      "color",
			newProp:       property{value: "blue", important: true},
			existingProp:  &property{value: "red", important: true},
			originalProps: nil,
			expected:      true,
			reason:        "Higher specificity important rule should override",
		},
		{
			name:          "Normal rule DOES NOT override important rule",
			propName:      "color",
			newProp:       property{value: "blue", important: false},
			existingProp:  &property{value: "red", important: true},
			originalProps: nil,
			expected:      false,
			reason:        "Normal rule should NOT override important rule",
		},
		{
			name:          "Normal CSS rule DOES NOT override original inline style",
			propName:      "color",
			newProp:       property{value: "blue", important: false},
			existingProp:  &property{value: "red", important: false},
			originalProps: map[string]bool{"color": true},
			expected:      false,
			reason:        "CSS rule should NOT override original inline style",
		},
		{
			name:          "Important CSS rule DOES override original inline style",
			propName:      "color",
			newProp:       property{value: "blue", important: true},
			existingProp:  &property{value: "red", important: false},
			originalProps: map[string]bool{"color": true},
			expected:      true,
			reason:        "Important CSS rule should override original inline style",
		},
		{
			name:          "CSS rule can override non-original inline style",
			propName:      "color",
			newProp:       property{value: "blue", important: false},
			existingProp:  &property{value: "red", important: false},
			originalProps: map[string]bool{"font-size": true},
			expected:      true,
			reason:        "CSS rule can override inline style that wasn't original",
		},
		{
			name:          "Empty original props map allows override",
			propName:      "color",
			newProp:       property{value: "blue", important: false},
			existingProp:  &property{value: "red", important: false},
			originalProps: map[string]bool{},
			expected:      true,
			reason:        "Empty original props means no protection",
		},
		{
			name:          "Important rule overrides original inline important style",
			propName:      "color",
			newProp:       property{value: "blue", important: true},
			existingProp:  &property{value: "red", important: true},
			originalProps: map[string]bool{"color": true},
			expected:      true,
			reason:        "Important CSS rule with higher specificity wins",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			actual := shouldApplyProperty(
				tc.propName,
				tc.newProp,
				tc.existingProp,
				tc.originalProps,
			)
			assert.Equal(t, tc.expected, actual, "Test case: %s\nReason: %s", tc.name, tc.reason)
		})
	}
}

func TestMatchRulesToNodes_SharesMapsForSameRuleList(t *testing.T) {
	tree, err := ast_domain.Parse(t.Context(),
		`<div class="a b">1</div><div class="a b">2</div><div class="a">3</div><p>4</p>`, "test.html", nil)
	require.NoError(t, err)

	rules := []styleRule{
		{selector: ".a", properties: map[string]property{"color": {value: "red"}}},
		{selector: ".b", properties: map[string]property{"color": {value: "blue"}, "margin": {value: "0"}}},
	}

	matched, diagnostics := matchRulesToNodes(tree, rules)
	require.Empty(t, diagnostics)

	var bothRules, onlyA []identifiedProperties
	for node, entry := range matched {
		class, _ := node.GetAttribute("class")
		switch class {
		case "a b":
			bothRules = append(bothRules, entry)
		case "a":
			onlyA = append(onlyA, entry)
		}
	}
	require.Len(t, matched, 3, "the <p> matches no rule")
	require.Len(t, bothRules, 2)
	require.Len(t, onlyA, 1)

	assert.NotZero(t, bothRules[0].id)
	assert.Equal(t, bothRules[0].id, bothRules[1].id,
		"nodes matched by the same rules share one monotonic identifier")
	assert.Equal(t, reflect.ValueOf(bothRules[0].properties).Pointer(), reflect.ValueOf(bothRules[1].properties).Pointer(),
		"nodes matched by the same rules share one map")
	assert.NotEqual(t, bothRules[0].id, onlyA[0].id)
	assert.Equal(t, "blue", bothRules[0].properties["color"].value, "the later rule wins")
	assert.Equal(t, "red", onlyA[0].properties["color"].value)
}

func TestMatchRulesToNodes_ReportsBadSelectors(t *testing.T) {
	tree, err := ast_domain.Parse(t.Context(), `<div class="a">1</div>`, "test.html", nil)
	require.NoError(t, err)

	matched, diagnostics := matchRulesToNodes(tree, []styleRule{
		{selector: "[[[", properties: map[string]property{"color": {value: "red"}}},
	})

	assert.Empty(t, matched)
	assert.NotEmpty(t, diagnostics)
}

func TestCollectParseDiagnostics(t *testing.T) {
	tree, err := ast_domain.Parse(t.Context(), `<div></div>`, "test.html", nil)
	require.NoError(t, err)

	t.Run("empty log returns nil", func(t *testing.T) {
		premailer := New(tree)

		assert.Nil(t, premailer.collectParseDiagnostics())
	})

	t.Run("warnings without errors are returned", func(t *testing.T) {
		premailer := New(tree)
		premailer.log.AddMsg(logger.Msg{
			Kind: logger.Warning,
			Data: logger.MsgData{
				Text:     "unexpected token",
				Location: &logger.MsgLocation{LineText: ".a { color: ; }", Line: 1, Column: 12},
			},
		})

		diagnostics := premailer.collectParseDiagnostics()

		require.Len(t, diagnostics, 1)
		assert.Equal(t, ast_domain.Warning, diagnostics[0].Severity)
		assert.Equal(t, "unexpected token", diagnostics[0].Message)
		assert.Equal(t, int32(1), diagnostics[0].Location.Line)
		assert.Equal(t, int32(13), diagnostics[0].Location.Column)
		assert.Equal(t, "test.html", diagnostics[0].SourcePath)
	})

	t.Run("errors and warnings are converted", func(t *testing.T) {
		premailer := New(tree)
		premailer.log.AddMsg(logger.Msg{
			Kind: logger.Error,
			Data: logger.MsgData{
				Text:     "broken",
				Location: &logger.MsgLocation{LineText: ".a {", Line: 3, Column: 4},
			},
		})
		premailer.log.AddMsg(logger.Msg{Kind: logger.Warning, Data: logger.MsgData{Text: "careful"}})
		premailer.log.AddMsg(logger.Msg{Kind: logger.Info, Data: logger.MsgData{Text: "ignored"}})

		diagnostics := premailer.collectParseDiagnostics()

		require.Len(t, diagnostics, 2)
		byMessage := make(map[string]*ast_domain.Diagnostic, len(diagnostics))
		for _, diagnostic := range diagnostics {
			byMessage[diagnostic.Message] = diagnostic
		}
		require.Contains(t, byMessage, "broken")
		require.Contains(t, byMessage, "careful")
		assert.Equal(t, ast_domain.Error, byMessage["broken"].Severity)
		assert.Equal(t, int32(3), byMessage["broken"].Location.Line)
		assert.Equal(t, int32(5), byMessage["broken"].Location.Column)
		assert.Equal(t, "test.html", byMessage["broken"].SourcePath)
		assert.Equal(t, ast_domain.Warning, byMessage["careful"].Severity)
	})

	t.Run("css parser warnings with zero errors propagate through Transform", func(t *testing.T) {
		warningTree, parseErr := ast_domain.Parse(
			t.Context(),
			`<html><head><style>.a { color: red; !bad }</style></head><body><div class="a">hi</div></body></html>`,
			"warn.html",
			nil,
		)
		require.NoError(t, parseErr)

		output, transformErr := New(
			warningTree,
			WithSkipEmailValidation(true),
			WithRuleSetCache(newTestRuleSetCache()),
		).Transform()
		require.NoError(t, transformErr)

		hasWarning := false
		for _, diagnostic := range output.Diagnostics {
			if diagnostic.Severity == ast_domain.Warning {
				hasWarning = true
				break
			}
		}
		assert.True(t, hasWarning, "CSS parser warnings must be surfaced even when there are no errors")
	})
}

func TestRulesToCSSString_PrintsURLsInLeftoverRules(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name string
		css  string
	}{
		{name: "media query", css: `@media (max-width: 600px) { .box { background: url(a.png); } }`},
		{name: "unresolved pseudo-element", css: `.box::before { background-image: url("b.png"); }`},
		{name: "media query with quoted url", css: `@media print { .box { list-style: url('c.png') inside; } }`},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			html := `<html><head><style>` + testCase.css + `</style></head><body><p class="box">x</p></body></html>`
			var output string
			require.NotPanics(t, func() {
				output = transformForCacheTest(t, html, WithRuleSetCache(disabledRuleSetCache()))
			}, "a url() in leftover CSS must print, not panic")
			assert.Contains(t, output, "url(", "the leftover CSS keeps its url()")
		})
	}
}
