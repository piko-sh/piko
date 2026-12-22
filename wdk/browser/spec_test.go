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
	"context"
	"errors"
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/wdk/browser/internal/browser_provider_chromedp"
)

func TestFormatStepDescription(t *testing.T) {
	testCases := []struct {
		name     string
		action   string
		selector string
		want     string
		stepNum  int
	}{
		{
			name:     "action without selector",
			stepNum:  1,
			action:   "click",
			selector: "",
			want:     "step 1: click",
		},
		{
			name:     "action with selector",
			stepNum:  3,
			action:   "fill",
			selector: "#username",
			want:     `step 3: fill "#username"`,
		},
		{
			name:     "large step number",
			stepNum:  100,
			action:   "navigate",
			selector: "",
			want:     "step 100: navigate",
		},
		{
			name:     "selector with special characters",
			stepNum:  2,
			action:   "checkText",
			selector: `div.main > span[data-id="42"]`,
			want:     `step 2: checkText "div.main > span[data-id=\"42\"]"`,
		},
		{
			name:     "empty action",
			stepNum:  1,
			action:   "",
			selector: "",
			want:     "step 1: ",
		},
		{
			name:     "step number zero",
			stepNum:  0,
			action:   "wait",
			selector: "",
			want:     "step 0: wait",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			step := &browser_provider_chromedp.BrowserStep{
				Action:   tc.action,
				Selector: tc.selector,
			}
			assert.Equal(t, tc.want, formatStepDescription(tc.stepNum, step))
		})
	}
}

func TestClassifySpecStep(t *testing.T) {
	assertionActions := []string{
		"checkText", "checkTextContains", "checkTextNotContains", "checkValue",
		"checkAttribute", "checkAttributeContains", "checkAttributeNotContains",
		"checkClass", "checkStyle", "checkFocused", "checkNotFocused",
		"checkVisible", "checkHidden", "checkEnabled", "checkDisabled",
		"checkChecked", "checkUnchecked", "checkElementCount", "checkHTML",
		"checkFormData", "checkConsoleMessage", "checkNoConsoleMessage",
		"checkNoConsoleErrors", "checkNoConsoleWarnings",
	}
	for _, action := range assertionActions {
		assert.Equal(t, specStepAssertion, classifySpecStep(action), "action %q", action)
	}

	assert.Equal(t, specStepCaptureDOM, classifySpecStep("captureDOM"))

	stepActions := []string{
		"click", "fill", "press", "navigate", "wait", "type", "hover", "focus",
		"blur", "submit", "scroll", "check", "uncheck", "waitForText", "eval",
		"unknown", "",
	}
	for _, action := range stepActions {
		assert.Equal(t, specStepAction, classifySpecStep(action), "action %q", action)
	}
}

func TestSpecGoldenName(t *testing.T) {
	assert.Equal(t, "home", specGoldenName("home.html"))
	assert.Equal(t, "nested/home", specGoldenName("nested/home"))
	assert.Equal(t, "", specGoldenName("  "))
}

func TestRunSpec_RunsEveryStep(t *testing.T) {
	t.Parallel()

	sharedHarness(t)

	failures := recordFailures(t, func(tb testing.TB) {
		RunSpec(tb, "testdata/specs/passing.json", WithUpdateGoldens(false), WithSpecTimeout(time.Minute))
	})

	assert.Empty(t, failures)
}

func TestRunSpec_ReportsFailures(t *testing.T) {
	t.Parallel()

	sharedHarness(t)

	testCases := []struct {
		name string
		path string
		want []string
	}{
		{
			name: "a failed check is reported and the spec carries on",
			path: "testdata/specs/failing_assertion.json",
			want: []string{`browser: step 1: checkAttribute "#heading" failed`},
		},
		{
			name: "a failed action stops the spec",
			path: "testdata/specs/failing_action.json",
			want: []string{`browser: step 1: noSuchAction "#heading" failed`},
		},
		{
			name: "a spec that cannot be read",
			path: "testdata/specs/missing.json",
			want: []string{`browser: failed to load spec "testdata/specs/missing.json"`},
		},
		{
			name: "a spec that cannot be parsed",
			path: "testdata/specs/malformed.json",
			want: []string{`browser: failed to load spec "testdata/specs/malformed.json"`},
		},
		{
			name: "a start page that cannot be opened",
			path: "testdata/specs/unreachable.json",
			want: []string{`browser: failed to navigate to ":0/index.html"`},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			failures := recordFailures(t, func(tb testing.TB) { RunSpec(tb, testCase.path) })

			require.Len(t, failures, len(testCase.want), "failures: %q", failures)
			for index, want := range testCase.want {
				assert.Contains(t, failures[index], want)
			}
		})
	}
}

func TestStepDetail(t *testing.T) {
	testCases := []struct {
		name string
		want string
		step BrowserStep
	}{
		{name: "checkText with an expected value", step: BrowserStep{Action: "checkText", Selector: "#a", Expected: "hi"}, want: `#a = "hi"`},
		{name: "checkText without an expected value", step: BrowserStep{Action: "checkText", Selector: "#a"}, want: "#a"},
		{name: "click", step: BrowserStep{Action: "click", Selector: "#button"}, want: "#button"},
		{name: "waitForSelector", step: BrowserStep{Action: "waitForSelector", Selector: "#wait"}, want: "#wait"},
		{name: "wait", step: BrowserStep{Action: "wait", Value: "250"}, want: "250ms"},
		{name: "navigate", step: BrowserStep{Action: "navigate", Value: "/home"}, want: "/home"},
		{name: "captureDOM", step: BrowserStep{Action: "captureDOM", Selector: "#main", GoldenFile: "main.html"}, want: "#main → main.html"},
		{name: "fill", step: BrowserStep{Action: "fill", Selector: "#name", Value: "Ada"}, want: `#name = "Ada"`},
		{name: "another action with a selector", step: BrowserStep{Action: "hover", Selector: "#menu"}, want: "#menu"},
		{name: "another action without a selector", step: BrowserStep{Action: "press", Value: "Enter"}, want: "Enter"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.want, StepDetail(&testCase.step))
		})
	}
}

type specRecordingTB struct {
	testing.TB
	fatal  string
	errors []string
}

func (*specRecordingTB) Helper() {}

func (*specRecordingTB) Logf(string, ...any) {}

func (r *specRecordingTB) Errorf(format string, args ...any) {
	r.errors = append(r.errors, fmt.Sprintf(format, args...))
}

func (r *specRecordingTB) Fatal(args ...any) {
	r.fatal = fmt.Sprint(args...)
	runtime.Goexit()
}

func (r *specRecordingTB) Fatalf(format string, args ...any) {
	r.fatal = fmt.Sprintf(format, args...)
	runtime.Goexit()
}

func runRecorded(t *testing.T, body func(tb testing.TB)) *specRecordingTB {
	t.Helper()

	recorder := &specRecordingTB{TB: t}
	done := make(chan struct{})
	go func() {
		defer close(done)
		body(recorder)
	}()
	<-done
	return recorder
}

func TestExecuteBrowserStepsDispatchesEachStepKind(t *testing.T) {
	actionCtx := &browser_provider_chromedp.ActionContext{Ctx: t.Context()}
	steps := []browser_provider_chromedp.BrowserStep{
		{Action: "captureDOM", Selector: "main"},
		{Action: "checkNoConsoleErrors"},
		{Action: "wait", Value: "0"},
		{Action: "bogus"},
		{Action: "checkNoConsoleWarnings"},
	}

	recorder := runRecorded(t, func(tb testing.TB) {
		executeBrowserSteps(tb, actionCtx, steps, defaultSpecOptions())
	})

	require.Len(t, recorder.errors, 2, "assertion and capture failures continue the spec")
	assert.Contains(t, recorder.errors[0], `step 1: captureDOM "main" failed`)
	assert.Contains(t, recorder.errors[0], errMissingGoldenFile.Error())
	assert.Contains(t, recorder.errors[1], "step 2: checkNoConsoleErrors failed")
	assert.Contains(t, recorder.fatal, "step 4: bogus failed", "an action failure stops the spec")
}

func TestExecuteBrowserStepsStopsWhenTheSpecTimesOut(t *testing.T) {
	cause := errors.New("spec exceeded its timeout")
	ctx, cancel := context.WithTimeoutCause(t.Context(), time.Millisecond, cause)
	t.Cleanup(cancel)
	<-ctx.Done()

	actionCtx := &browser_provider_chromedp.ActionContext{Ctx: ctx}
	steps := []browser_provider_chromedp.BrowserStep{{Action: "wait", Value: "0"}}

	recorder := runRecorded(t, func(tb testing.TB) {
		executeBrowserSteps(tb, actionCtx, steps, defaultSpecOptions())
	})

	assert.Contains(t, recorder.fatal, "step 1: wait not run")
	assert.Contains(t, recorder.fatal, cause.Error())
	assert.Empty(t, recorder.errors)
}

func TestExecuteBrowserStepsTimeoutDuringTheStepPauseStopsTheNextStep(t *testing.T) {
	cause := errors.New("spec exceeded its timeout")
	ctx, cancel := context.WithTimeoutCause(t.Context(), specStepDelay/2, cause)
	t.Cleanup(cancel)

	actionCtx := &browser_provider_chromedp.ActionContext{Ctx: ctx}
	steps := []browser_provider_chromedp.BrowserStep{
		{Action: "wait", Value: "0"},
		{Action: "wait", Value: "0"},
	}

	recorder := runRecorded(t, func(tb testing.TB) {
		executeBrowserSteps(tb, actionCtx, steps, defaultSpecOptions())
	})

	assert.Contains(t, recorder.fatal, "step 2: wait not run")
	assert.Contains(t, recorder.fatal, cause.Error())
}

func TestPauseBetweenStepsReturnsWhenContextIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	done := make(chan struct{})
	go func() {
		defer close(done)
		pauseBetweenSteps(ctx)
	}()

	select {
	case <-done:
	case <-time.After(time.Minute):
		require.Fail(t, "pauseBetweenSteps ignored a cancelled context")
	}
}

func TestRunSpecWithoutHarnessFails(t *testing.T) {
	require.Nil(t, getGlobalHarness())

	recorder := runRecorded(t, func(tb testing.TB) {
		RunSpec(tb, "testdata/missing.json", WithSpecTimeout(time.Second), WithUpdateGoldens(true))
	})

	assert.Contains(t, recorder.fatal, "no harness available")
}
