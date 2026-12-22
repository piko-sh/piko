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
	"bufio"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSimpleRunner_RendersStepsAsTheyRun(t *testing.T) {
	runner, output := newTestSimpleRunner("")

	assert.NoError(t, runner.Start("TestCheckout"))
	runner.BeforeStep("Click", "#buy")
	assert.Contains(t, output.String(), "E2E: TestCheckout (interactive - simple mode)")
	assert.Contains(t, output.String(), "▶ Click          #buy")
	assert.Contains(t, output.String(), "Mode: PAUSED")

	runner.AfterStep("Click", "#buy", false, time.Millisecond)
	runner.AfterStep("Fill", "#name", true, time.Millisecond)
	output.Reset()
	runner.Close()

	rendered := output.String()
	assert.Contains(t, rendered, "✓ Click          #buy")
	assert.Contains(t, rendered, "✗ Fill           #name")
	assert.NotContains(t, rendered, "▶")
	assert.True(t, strings.HasSuffix(rendered, "\nTest completed.\n"), rendered)
	assert.Equal(t, []Step{
		{Error: nil, Action: "Click", Detail: "#buy", Duration: time.Millisecond, State: StepPassed},
		{Error: nil, Action: "Fill", Detail: "#name", Duration: time.Millisecond, State: StepFailed},
	}, runner.steps)
}

func TestSimpleRunner_WaitForContinue(t *testing.T) {
	testCases := []struct {
		name     string
		input    string
		wantMode simpleRunMode
		wantGap  time.Duration
	}{
		{name: "enter continues in paused mode", input: "\n", wantMode: simpleModePaused, wantGap: 0},
		{name: "the end of input continues", input: "", wantMode: simpleModePaused, wantGap: 0},
		{name: "a digit starts autoplay", input: "3\n", wantMode: simpleModeAutoplay, wantGap: 3 * time.Second},
		{name: "unknown and out of range input is ignored", input: "x\n0\n12\n\n", wantMode: simpleModePaused, wantGap: 0},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			runner, _ := newTestSimpleRunner(testCase.input)

			runner.WaitForContinue()

			assert.Equal(t, testCase.wantMode, runner.mode)
			assert.Equal(t, testCase.wantGap, runner.autoplayGap)
		})
	}
}

func TestSimpleRunner_AutoplayContinuesWithoutInput(t *testing.T) {
	runner, output := newTestSimpleRunner("")
	runner.mode = simpleModeAutoplay

	runner.WaitForContinue()
	runner.BeforeStep("Click", "#next")

	assert.Contains(t, output.String(), "Mode: AUTOPLAY (0s delay)")
	assert.Contains(t, output.String(), "[Enter] Pause  [q] Quit")
}

func TestNewSimpleRunner(t *testing.T) {
	runner := newSimpleRunner()

	assert.Equal(t, simpleModePaused, runner.mode)
	assert.NotNil(t, runner.reader)
	assert.NotNil(t, runner.output)
	assert.Empty(t, runner.steps)
}

func TestSimpleRunner_EnabledOnAPageRecordsItsSteps(t *testing.T) {
	page := &Page{t: t}
	page.enableInteractive(false)
	runner, ok := page.interactiveRunner.(*simpleRunner)
	require.True(t, ok)
	assert.Equal(t, t.Name(), runner.testName)

	runner.output = &strings.Builder{}
	runner.reader = bufio.NewReader(strings.NewReader("\n"))
	page.beforeAction("Click", "#go")
	page.afterAction("Click", "#go", false, time.Millisecond)
	require.Len(t, runner.steps, 1)
	assert.Equal(t, "Click", runner.steps[0].Action)
}

func TestSimpleRunner_PageWithoutARunnerSkipsInteractiveHooks(t *testing.T) {
	page := &Page{t: t}
	page.beforeAction("Click", "#go")
	page.afterAction("Click", "#go", true, time.Millisecond)
	assert.Nil(t, page.interactiveRunner)
}

// newTestSimpleRunner returns a simple runner that reads input and writes to a
// buffer.
//
// Takes input (string) which the runner reads as typed input.
//
// Returns *simpleRunner which is ready to use.
// Returns *strings.Builder which receives the rendered output.
func newTestSimpleRunner(input string) (*simpleRunner, *strings.Builder) {
	output := &strings.Builder{}
	runner := newSimpleRunner()
	runner.output = output
	runner.reader = bufio.NewReader(strings.NewReader(input))
	return runner, output
}
