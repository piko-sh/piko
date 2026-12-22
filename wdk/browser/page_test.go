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
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsUnresponsivePageError(t *testing.T) {
	testCases := []struct {
		err  error
		name string
		want bool
	}{
		{
			name: "nil error",
			err:  nil,
			want: false,
		},
		{
			name: "context deadline exceeded",
			err:  errors.New("context deadline exceeded"),
			want: true,
		},
		{
			name: "page unresponsive",
			err:  errors.New("page unresponsive"),
			want: true,
		},
		{
			name: "CDP stuck",
			err:  errors.New("CDP stuck"),
			want: true,
		},
		{
			name: "page not responsive",
			err:  errors.New("page not responsive"),
			want: true,
		},
		{
			name: "pattern embedded in longer message",
			err:  errors.New("action failed: context deadline exceeded after 5s"),
			want: true,
		},
		{
			name: "unrelated error",
			err:  errors.New("element not found: #my-button"),
			want: false,
		},
		{
			name: "empty error message",
			err:  errors.New(""),
			want: false,
		},
		{
			name: "similar but non-matching",
			err:  errors.New("context was cancelled"),
			want: false,
		},
		{
			name: "case-sensitive mismatch",
			err:  errors.New("Context Deadline Exceeded"),
			want: false,
		},
		{
			name: "wrapped error with matching pattern",
			err:  errors.New("navigate failed: page unresponsive: timeout"),
			want: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got := isUnresponsivePageError(tc.err)
			if got != tc.want {
				t.Errorf("isUnresponsivePageError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestTruncateRunes(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		want     string
		maxRunes int
	}{
		{name: "ascii fits", input: "hello", maxRunes: 10, want: "hello"},
		{name: "ascii truncates", input: "hello world", maxRunes: 5, want: "hello..."},
		{name: "cjk truncates by runes", input: "你好世界你好世界", maxRunes: 4, want: "你好世界..."},
		{name: "accented latin truncates by runes", input: "élève élève", maxRunes: 5, want: "élève..."},
		{name: "exact length no suffix", input: "abcde", maxRunes: 5, want: "abcde"},
		{name: "zero produces empty", input: "hello", maxRunes: 0, want: ""},
		{name: "negative produces empty", input: "hello", maxRunes: -1, want: ""},
		{name: "empty input", input: "", maxRunes: 5, want: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := truncateRunes(tc.input, tc.maxRunes)
			if got != tc.want {
				t.Errorf("truncateRunes(%q, %d) = %q, want %q", tc.input, tc.maxRunes, got, tc.want)
			}
			if !utf8.ValidString(got) {
				t.Errorf("truncateRunes(%q, %d) returned invalid UTF-8: %q", tc.input, tc.maxRunes, got)
			}
			if body, ok := strings.CutSuffix(got, fmtTruncatedText); ok {
				if utf8.RuneCountInString(body) > tc.maxRunes {
					t.Errorf("truncateRunes(%q, %d) body has %d runes (exceeds limit)", tc.input, tc.maxRunes, utf8.RuneCountInString(body))
				}
			}
		})
	}
}

func TestPage_NavigatesBetweenPagesAndThroughHistory(t *testing.T) {
	t.Parallel()

	page := newTestPage(t)
	keepOutOfBackForwardCache := `window.addEventListener("unload", () => {})`

	page.Navigate("/index.html")
	assert.Equal(t, "Fixture Home", page.Title())
	page.Eval(keepOutOfBackForwardCache)

	page.Navigate("/second.html")
	assert.Equal(t, "Fixture Second", page.Title())
	assert.True(t, strings.HasSuffix(page.URL(), "/second.html"), page.URL())
	page.Eval(keepOutOfBackForwardCache)

	page.Back()
	assert.Equal(t, "Fixture Home", page.Title())

	page.Forward()
	assert.Equal(t, "Fixture Second", page.Title())

	page.Reload().Stop()
	assert.Equal(t, "Fixture Second", page.Title())
}

func TestPage_NavigateRecoversFromAClosedTab(t *testing.T) {
	t.Parallel()

	page := closedTestPage(t)

	requireNoFailure(t, page, func() { page.Navigate("/second.html") })

	assert.Equal(t, "Fixture Second", page.Title())
}

func TestPage_WaitsForElementStates(t *testing.T) {
	t.Parallel()

	page := newTestPage(t)
	page.Navigate("/index.html")

	requireNoFailure(t, page, func() {
		page.WaitFor("#heading").
			WaitForText("#heading", "Hello fixture").
			WaitStable().
			Wait(time.Millisecond).
			WaitForVisible("#heading", WithTimeout(time.Second)).
			WaitForNotVisible("#hidden", WithTimeout(time.Second)).
			WaitForEnabled("#enabled-button", WithTimeout(time.Second)).
			WaitForDisabled("#disabled-button", WithTimeout(time.Second)).
			WaitForNotPresent("#missing", WithTimeout(time.Second))
	})
}

func TestPage_WaitsReportTimeouts(t *testing.T) {
	t.Parallel()

	page := newTestPage(t)
	page.Navigate("/index.html")
	short := WithTimeout(100 * time.Millisecond)

	testCases := []struct {
		action func()
		name   string
		want   string
	}{
		{name: "WaitForVisible", want: `WaitForVisible("#hidden") failed`, action: func() { page.WaitForVisible("#hidden", short) }},
		{name: "WaitForNotVisible", want: `WaitForNotVisible("#heading") failed`, action: func() { page.WaitForNotVisible("#heading", short) }},
		{name: "WaitForEnabled", want: `WaitForEnabled("#disabled-button") failed`, action: func() { page.WaitForEnabled("#disabled-button", short) }},
		{name: "WaitForDisabled", want: `WaitForDisabled("#enabled-button") failed`, action: func() { page.WaitForDisabled("#enabled-button", short) }},
		{name: "WaitForNotPresent", want: `WaitForNotPresent("#heading") failed`, action: func() { page.WaitForNotPresent("#heading", short) }},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			requireFailure(t, page, testCase.want, testCase.action)
		})
	}
}

func TestPage_ReportsConsoleMessages(t *testing.T) {
	t.Parallel()

	page := newTestPage(t)
	page.Navigate("/index.html")

	requireNoFailure(t, page, func() {
		page.AssertNoConsoleErrors().AssertNoConsoleWarnings()
		page.AssertConsole().NoErrors().NoWarnings()
	})

	page.Eval(`console.log("a log line"); console.warn("a warning line"); console.error("an error line")`)
	require.Eventually(t, func() bool { return len(page.ConsoleLogs()) >= 3 },
		5*time.Second, 10*time.Millisecond, "the page must capture all three console messages")

	assert.True(t, page.HasConsoleErrors())
	require.Len(t, page.ConsoleErrors(), 1)
	assert.Contains(t, page.ConsoleErrors()[0].Message, "an error line")
	assert.Len(t, page.ConsoleLogsWithLevel(), len(page.ConsoleLogs()))

	requireNoFailure(t, page, func() {
		page.AssertConsole().
			HasMessage("a log line").
			HasLog("a log line").
			HasWarning("a warning line").
			HasError("an error line")
	})

	failures := captureFailures(t, page, func() {
		page.AssertNoConsoleErrors().AssertNoConsoleWarnings()
		page.AssertConsole().NoErrors().NoWarnings().
			HasMessage("never logged").
			HasLog("never logged").
			HasWarning("never logged").
			HasError("never logged")
	})
	require.Len(t, failures, 8)
	assert.Contains(t, failures[0], "AssertNoConsoleErrors failed")
	assert.Contains(t, failures[1], "AssertNoConsoleWarnings failed")
	assert.Contains(t, failures[2], "AssertConsole().NoErrors() failed")
	assert.Contains(t, failures[3], "AssertConsole().NoWarnings() failed")
	assert.Contains(t, failures[4], `AssertConsole().HasMessage("never logged") failed`)
	assert.Contains(t, failures[5], `AssertConsole().HasLog("never logged") failed`)
	assert.Contains(t, failures[6], `AssertConsole().HasWarning("never logged") failed`)
	assert.Contains(t, failures[7], `AssertConsole().HasError("never logged") failed`)

	page.ClearConsole()
	assert.Empty(t, page.ConsoleLogs())
	assert.False(t, page.HasConsoleErrors())
}

func TestPage_ReadsAndChangesAttributes(t *testing.T) {
	t.Parallel()

	page := newTestPage(t)
	page.Navigate("/index.html")

	assert.Equal(t, "banner", page.GetAttribute("#heading", "data-role"))
	assert.Empty(t, page.GetAttribute("#heading", "data-missing"))

	attributes := page.GetAttributes("#heading")
	assert.Equal(t, "heading", attributes["id"])
	assert.Equal(t, "title main", attributes["class"])

	page.SetAttribute("#heading", "data-state", "ready")
	assert.Equal(t, "ready", page.GetAttribute("#heading", "data-state"))

	page.RemoveAttribute("#heading", "data-state")
	assert.Empty(t, page.GetAttribute("#heading", "data-state"))

	dimensions := page.GetDimensions("#drop-target")
	assert.InDelta(t, 120, dimensions.Width, 0.5)
	assert.InDelta(t, 120, dimensions.Height, 0.5)

	requireNoFailure(t, page, func() { page.ScrollIntoView("#to-second") })
}

func TestPage_EvaluatesScripts(t *testing.T) {
	t.Parallel()

	page := newTestPage(t)
	page.Navigate("/index.html")

	page.Eval(`document.getElementById("heading").textContent = "changed by script"`)
	assert.Equal(t, "changed by script", page.EvalReturn(`document.getElementById("heading").textContent`))
	assert.InDelta(t, 3, page.EvalReturn(`Promise.resolve(1 + 2)`), 0)
}

func TestPage_CapturesDOMAndMatchesGoldenFiles(t *testing.T) {
	t.Parallel()

	page := newTestPage(t)
	page.Navigate("/index.html")

	assert.Equal(t,
		`<h1 id="heading" class="title main" style="color: rgb(255, 0, 0)" data-role="banner">Hello fixture</h1>`,
		page.CaptureDOM("#heading"))

	requireNoFailure(t, page, func() { page.MatchGolden("#heading", "heading") })
	requireFailure(t, page, `MatchGolden("#list", "heading") failed`, func() { page.MatchGolden("#list", "heading") })
}

func TestPage_DragsElements(t *testing.T) {
	t.Parallel()

	page := newTestPage(t)
	page.Navigate("/index.html")

	page.DragAndDropHTML5("#drag-source", "#drop-target")
	page.WaitForText("#drop-result", "dropped")

	requireNoFailure(t, page, func() {
		page.DragAndDrop("#drag-source", "#drop-target").
			DragTo("#drag-source", 10, 10).
			DragByOffset("#drag-source", 5, 5)
	})
}

func TestPage_ReportsEachStepToTheInteractiveRunner(t *testing.T) {
	t.Parallel()

	page := newTestPage(t)
	runner := &stepRecorder{}
	page.interactiveRunner = runner

	page.Navigate("/index.html")
	page.Click("#enabled-button")
	failures := captureFailures(t, page, func() { page.Click("#missing") })
	page.Close()
	page.interactiveRunner = nil

	require.Len(t, failures, 1)
	assert.Equal(t, []string{
		"before Navigate /index.html", "wait", "after Navigate /index.html failed=false",
		"before Click #enabled-button", "wait", "after Click #enabled-button failed=false",
		"before Click #missing", "wait", "after Click #missing failed=true",
		"close",
	}, runner.recorded())
}

func TestPage_EnableInteractiveStartsTheSimpleRunner(t *testing.T) {
	t.Parallel()

	page := newTestPage(t)

	page.enableInteractive(false)

	runner, ok := page.interactiveRunner.(*simpleRunner)
	require.True(t, ok, "simple mode must use the simple runner")
	assert.Equal(t, t.Name(), runner.testName)
	page.interactiveRunner = nil
}

func TestPage_ReportsFailuresOnAClosedTab(t *testing.T) {
	t.Parallel()

	page := closedTestPage(t)

	testCases := []struct {
		action func()
		name   string
		want   string
	}{
		{name: "Reload", want: "Reload() failed", action: func() { page.Reload() }},
		{name: "Back", want: "Back() failed", action: func() { page.Back() }},
		{name: "Forward", want: "Forward() failed", action: func() { page.Forward() }},
		{name: "Stop", want: "Stop() failed", action: func() { page.Stop() }},
		{name: "Title", want: "Title() failed", action: func() { page.Title() }},
		{name: "URL", want: "URL() failed", action: func() { page.URL() }},
		{name: "WaitFor", want: `WaitFor("#heading") failed`, action: func() { page.WaitFor("#heading") }},
		{name: "CaptureDOM", want: `CaptureDOM("#heading") failed`, action: func() { page.CaptureDOM("#heading") }},
		{name: "ScrollIntoView", want: `ScrollIntoView("#heading") failed`, action: func() { page.ScrollIntoView("#heading") }},
		{name: "GetAttribute", want: `GetAttribute("#heading", "id") failed`, action: func() { page.GetAttribute("#heading", "id") }},
		{name: "GetAttributes", want: `GetAttributes("#heading") failed`, action: func() { page.GetAttributes("#heading") }},
		{name: "SetAttribute", want: `SetAttribute("#heading", "id", "x") failed`, action: func() { page.SetAttribute("#heading", "id", "x") }},
		{name: "RemoveAttribute", want: `RemoveAttribute("#heading", "id") failed`, action: func() { page.RemoveAttribute("#heading", "id") }},
		{name: "GetDimensions", want: `GetDimensions("#heading") failed`, action: func() { page.GetDimensions("#heading") }},
		{name: "Eval", want: "Eval() failed", action: func() { page.Eval("1") }},
		{name: "EvalReturn", want: "EvalReturn() failed", action: func() { page.EvalReturn("1") }},
		{name: "DragAndDrop", want: `DragAndDrop("#a", "#b") failed`, action: func() { page.DragAndDrop("#a", "#b") }},
		{name: "DragTo", want: `DragTo("#a", 1, 2) failed`, action: func() { page.DragTo("#a", 1, 2) }},
		{name: "DragByOffset", want: `DragByOffset("#a", 1, 2) failed`, action: func() { page.DragByOffset("#a", 1, 2) }},
		{name: "DragAndDropHTML5", want: `DragAndDropHTML5("#a", "#b") failed`, action: func() { page.DragAndDropHTML5("#a", "#b") }},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			requireFailure(t, page, testCase.want, testCase.action)
		})
	}
}
