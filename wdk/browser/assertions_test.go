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

package browser

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAssertion_PassesForMatchingElements(t *testing.T) {
	t.Parallel()

	page := newTestPage(t)
	page.Navigate("/index.html")
	page.Check("#agree").Focus("#name")

	requireNoFailure(t, page, func() {
		page.Assert("#heading").
			Exists().
			Count(1).
			HasText("Hello fixture").
			ContainsText("fixture").
			HasHTML(`<h1 id="heading" class="title main" style="color: rgb(255, 0, 0)" data-role="banner">Hello fixture</h1>`).
			HasAttribute("data-role", "banner").
			HasClass("main").
			HasStyle("color", "rgb(255, 0, 0)").
			IsVisible().
			MatchesGolden("heading")
		page.Assert("#missing").NotExists()
		page.Assert("#list li").Count(3)
		page.Assert("#name").HasValue("").IsFocused().IsEnabled()
		page.Assert("#agree").IsChecked()
		page.Assert("#hidden").IsHidden()
		page.Assert("#disabled-button").IsDisabled()
		page.Assert("#newsletter").IsUnchecked()
	})
}

func TestAssertion_ReportsEachMismatch(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		assert func(assertion *Assertion)
		name   string
	}{
		{name: "Exists", assert: func(assertion *Assertion) { assertion.Exists() }},
		{name: "NotExists", assert: func(assertion *Assertion) { assertion.NotExists() }},
		{name: "Count", assert: func(assertion *Assertion) { assertion.Count(5) }},
		{name: "HasText", assert: func(assertion *Assertion) { assertion.HasText("other") }},
		{name: "ContainsText", assert: func(assertion *Assertion) { assertion.ContainsText("other") }},
		{name: "HasHTML", assert: func(assertion *Assertion) { assertion.HasHTML("<i>other</i>") }},
		{name: "HasAttribute", assert: func(assertion *Assertion) { assertion.HasAttribute("data-role", "other") }},
		{name: "HasClass", assert: func(assertion *Assertion) { assertion.HasClass("other") }},
		{name: "HasStyle", assert: func(assertion *Assertion) { assertion.HasStyle("color", "rgb(0, 0, 255)") }},
		{name: "HasValue", assert: func(assertion *Assertion) { assertion.HasValue("other") }},
		{name: "IsChecked", assert: func(assertion *Assertion) { assertion.IsChecked() }},
		{name: "IsUnchecked", assert: func(assertion *Assertion) { assertion.IsUnchecked() }},
		{name: "IsFocused", assert: func(assertion *Assertion) { assertion.IsFocused() }},
		{name: "IsVisible", assert: func(assertion *Assertion) { assertion.IsVisible() }},
		{name: "IsHidden", assert: func(assertion *Assertion) { assertion.IsHidden() }},
		{name: "IsEnabled", assert: func(assertion *Assertion) { assertion.IsEnabled() }},
		{name: "IsDisabled", assert: func(assertion *Assertion) { assertion.IsDisabled() }},
		{name: "MatchesGolden", assert: func(assertion *Assertion) { assertion.MatchesGolden("missing-golden") }},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			page := newTestPage(t)
			page.Navigate("/index.html")
			selector := map[string]string{
				"Exists": "#missing", "IsChecked": "#agree", "IsUnchecked": "#agree", "IsFocused": "#name",
				"IsVisible": "#hidden", "IsEnabled": "#disabled-button", "HasValue": "#name",
			}[testCase.name]
			if selector == "" {
				selector = "#heading"
			}
			if testCase.name == "IsUnchecked" {
				page.Check("#agree")
			}

			requireFailure(t, page, `Assert("`+selector+`").`+testCase.name+"() failed", func() {
				testCase.assert(page.Assert(selector))
			})
		})
	}
}

func TestAssertion_ReportsAClosedTab(t *testing.T) {
	t.Parallel()
	page := closedTestPage(t)

	failures := captureFailures(t, page, func() { page.Assert("#heading").MatchesGolden("heading") })

	require.Len(t, failures, 1)
	assert.Contains(t, failures[0], `capturing DOM for "#heading"`)
}
