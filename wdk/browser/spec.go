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
	"strings"
	"testing"
	"time"

	"piko.sh/piko/wdk/browser/internal/browser_provider_chromedp"
)

// TestSpec is an alias for browser_provider_chromedp.TestSpec. It lets users create test
// specs in their own code.
type TestSpec = browser_provider_chromedp.TestSpec

// BrowserStep is an alias for browser_provider_chromedp.BrowserStep. It is provided for
// users who want to create specs in code.
type BrowserStep = browser_provider_chromedp.BrowserStep

// specStepKind classifies how RunSpec dispatches a browser step.
type specStepKind int

const (
	// specStepAction is an interaction or wait step run by ExecuteStep. A failure stops the
	// spec.
	specStepAction specStepKind = iota

	// specStepAssertion is a check* step run by ExecuteAssertion. A failure is reported and
	// the spec continues.
	specStepAssertion

	// specStepCaptureDOM is a captureDOM step compared against a golden file.
	specStepCaptureDOM
)

const (
	// captureDOMAction is the spec action that captures an element's HTML for golden
	// comparison.
	captureDOMAction = "captureDOM"
)

var (
	// errMissingGoldenFile is returned when a captureDOM step has no goldenFile.
	errMissingGoldenFile = errors.New("captureDOM step requires a goldenFile")
)

// RunSpec runs browser steps from a JSON test specification.
//
// Navigation, interaction and wait failures stop the test. Assertion and captureDOM
// failures are reported and the remaining steps run. WithSpecTimeout limits navigation
// and step execution to five minutes by default.
//
// captureDOM compares the selected element's normalised HTML against
// testdata/golden/<goldenFile>.html. WithUpdateGoldens(true), -update-goldens or
// PIKO_UPDATE_GOLDEN=1 updates the golden files.
//
// Takes t (testing.TB) which receives failures and logs.
// Takes specPath (string) which names the JSON specification.
// Takes opts (...SpecOption) which configure the spec run.
func RunSpec(t testing.TB, specPath string, opts ...SpecOption) {
	options := defaultSpecOptions()
	for _, opt := range opts {
		opt(&options)
	}

	h := getGlobalHarness()
	if h == nil {
		t.Fatal("browser: no harness available - create one in TestMain and call Setup()")
	}

	spec, err := browser_provider_chromedp.LoadTestSpec(specPath)
	if err != nil {
		t.Fatalf("browser: failed to load spec %q: %v", specPath, err)
	}

	page, err := h.newPage(t)
	if err != nil {
		t.Fatalf("browser: failed to create page: %v", err)
	}
	defer page.Close()

	actionCtx := page.actionCtx()
	if options.timeout > 0 {
		timeoutCtx, cancel := context.WithTimeoutCause(actionCtx.Ctx, options.timeout,
			fmt.Errorf("browser: spec %q exceeded %s timeout", specPath, options.timeout))
		defer cancel()
		actionCtx.Ctx = timeoutCtx
	}

	if spec.RequestURL != "" {
		if err := browser_provider_chromedp.Navigate(actionCtx, spec.RequestURL); err != nil {
			t.Fatalf("browser: failed to navigate to %q: %v", spec.RequestURL, err)
		}
	}

	executeBrowserSteps(t, actionCtx, spec.BrowserSteps, options)
}

// StepDetail returns a human-readable detail string for a browser step, summarising what
// the step does based on its action type and fields.
//
// Takes step (*BrowserStep) which is the step to describe.
//
// Returns string which is the formatted detail text.
func StepDetail(step *BrowserStep) string {
	switch step.Action {
	case "checkText":
		if step.Expected != nil {
			return fmt.Sprintf("%s = %q", step.Selector, step.Expected)
		}
		return step.Selector
	case "click", "waitForSelector", "focus", "blur":
		return step.Selector
	case "wait":
		return step.Value + "ms"
	case "navigate":
		return step.Value
	case "captureDOM":
		return fmt.Sprintf("%s → %s", step.Selector, step.GoldenFile)
	case "fill", "setValue":
		return fmt.Sprintf("%s = %q", step.Selector, step.Value)
	default:
		if step.Selector != "" {
			return step.Selector
		}
		return step.Value
	}
}

// getGlobalHarness returns the global harness instance.
//
// Returns *Harness which is the shared harness instance, or nil if not set.
//
// Safe for concurrent use by multiple goroutines.
func getGlobalHarness() *Harness {
	globalMu.RLock()
	defer globalMu.RUnlock()
	return globalHarness
}

// executeBrowserSteps runs all browser steps in a spec.
//
// Takes t (testing.TB) which reports test failures and errors.
// Takes actionCtx (*browser_provider_chromedp.ActionContext) which provides the browser
// page context, bounded by the spec timeout.
// Takes steps ([]browser_provider_chromedp.BrowserStep) which defines the actions to
// execute.
// Takes options (specOptions) which controls golden file updates.
func executeBrowserSteps(
	t testing.TB,
	actionCtx *browser_provider_chromedp.ActionContext,
	steps []browser_provider_chromedp.BrowserStep,
	options specOptions,
) {
	t.Helper()

	for i := range steps {
		step := &steps[i]
		stepDesc := formatStepDescription(i+1, step)

		if err := context.Cause(actionCtx.Ctx); err != nil {
			t.Fatalf("browser: %s not run: %v", stepDesc, err)
		}

		switch classifySpecStep(step.Action) {
		case specStepCaptureDOM:
			if err := runCaptureDOMStep(t, actionCtx, step, options.updateGoldens); err != nil {
				t.Errorf("browser: %s failed: %v", stepDesc, err)
			}
		case specStepAssertion:
			if err := browser_provider_chromedp.ExecuteAssertion(actionCtx, step); err != nil {
				t.Errorf("browser: %s failed: %v", stepDesc, err)
			}
		default:
			if err := browser_provider_chromedp.ExecuteStep(actionCtx, step); err != nil {
				t.Fatalf("browser: %s failed: %v", stepDesc, err)
			}
		}

		pauseBetweenSteps(actionCtx.Ctx)
	}
}

// pauseBetweenSteps waits for the page to react or for the spec to be cancelled.
func pauseBetweenSteps(ctx context.Context) {
	timer := time.NewTimer(specStepDelay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

// runCaptureDOMStep compares an element's normalised HTML with its golden file.
//
// Takes t (testing.TB) which receives update logs and diff output.
// Takes actionCtx (*browser_provider_chromedp.ActionContext) which supplies the browser
// page.
// Takes step (*browser_provider_chromedp.BrowserStep) which names the selector and
// golden file.
// Takes update (bool) which requests a golden file update.
//
// Returns error when the golden name is missing, capture or file access fails, or the
// HTML differs.
func runCaptureDOMStep(
	t testing.TB,
	actionCtx *browser_provider_chromedp.ActionContext,
	step *browser_provider_chromedp.BrowserStep,
	update bool,
) error {
	t.Helper()

	name := specGoldenName(step.GoldenFile)
	if name == "" {
		return errMissingGoldenFile
	}

	html, err := browser_provider_chromedp.CaptureDOM(actionCtx, step.Selector, !step.ExcludeShadowRoots)
	if err != nil {
		return fmt.Errorf("capturing DOM for %q: %w", step.Selector, err)
	}

	normalised := browser_provider_chromedp.NormaliseDOM(html, browser_provider_chromedp.DefaultNormaliseOptions())
	return compareGolden(t, name, normalised, update)
}

// specGoldenName trims surrounding whitespace and a trailing ".html" from a golden
// name.
//
// Takes goldenFile (string) which names the file in the spec.
//
// Returns string which names the golden file for comparison.
func specGoldenName(goldenFile string) string {
	return strings.TrimSuffix(strings.TrimSpace(goldenFile), ".html")
}

// classifySpecStep decides how RunSpec dispatches an action.
//
// Takes action (string) which is the step's action name.
//
// Returns specStepKind which selects the capture, assertion or action path.
func classifySpecStep(action string) specStepKind {
	switch {
	case action == captureDOMAction:
		return specStepCaptureDOM
	case browser_provider_chromedp.IsAssertionAction(action):
		return specStepAssertion
	default:
		return specStepAction
	}
}

// formatStepDescription creates a human-readable description of a browser step.
//
// Takes stepNum (int) which is the step number in the sequence.
// Takes step (*browser_provider_chromedp.BrowserStep) which is the step to describe.
//
// Returns string which is the formatted description including the action and optional
// selector.
func formatStepDescription(stepNum int, step *browser_provider_chromedp.BrowserStep) string {
	description := fmt.Sprintf("step %d: %s", stepNum, step.Action)
	if step.Selector != "" {
		description += fmt.Sprintf(" %q", step.Selector)
	}
	return description
}
