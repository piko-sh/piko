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
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTUIModel_HandlesKeys(t *testing.T) {
	testCases := []struct {
		name         string
		key          tea.KeyPressMsg
		startMode    tuiRunMode
		wantMode     tuiRunMode
		wantGap      time.Duration
		completed    bool
		wantContinue bool
		wantQuit     bool
	}{
		{name: "enter continues when paused", key: tea.KeyPressMsg{Code: tea.KeyEnter}, startMode: tuiModePaused, wantMode: tuiModePaused, wantGap: time.Second, wantContinue: true},
		{name: "enter does nothing during autoplay", key: tea.KeyPressMsg{Code: tea.KeyEnter}, startMode: tuiModeAutoplay, wantMode: tuiModeAutoplay, wantGap: time.Second},
		{name: "enter quits once the test completed", key: tea.KeyPressMsg{Code: tea.KeyEnter}, startMode: tuiModePaused, wantMode: tuiModePaused, wantGap: time.Second, completed: true, wantQuit: true},
		{name: "zero pauses", key: tea.KeyPressMsg{Code: '0', Text: "0"}, startMode: tuiModeAutoplay, wantMode: tuiModePaused, wantGap: time.Second},
		{name: "space pauses", key: tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}, startMode: tuiModeAutoplay, wantMode: tuiModePaused, wantGap: time.Second},
		{name: "a digit starts autoplay at that speed", key: tea.KeyPressMsg{Code: '4', Text: "4"}, startMode: tuiModePaused, wantMode: tuiModeAutoplay, wantGap: 4 * time.Second, wantContinue: true},
		{name: "other keys are ignored", key: tea.KeyPressMsg{Code: 'x', Text: "x"}, startMode: tuiModePaused, wantMode: tuiModePaused, wantGap: time.Second},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			model, continueChan, _ := newTestTUIModel()
			model.mode = testCase.startMode
			model.completed = testCase.completed

			updated, command := model.Update(testCase.key)

			next := requireTUIModel(t, updated)
			assert.Equal(t, testCase.wantMode, next.mode)
			assert.Equal(t, testCase.wantGap, next.autoplayGap)
			assert.Equal(t, testCase.wantContinue, len(continueChan) == 1, "continue signal")
			if testCase.wantQuit {
				require.NotNil(t, command)
				assert.IsType(t, tea.QuitMsg{}, command())
			} else {
				assert.Nil(t, command)
			}
		})
	}
}

func TestTUIModel_QuitKeysCloseTheQuitChannel(t *testing.T) {
	for _, key := range []tea.KeyPressMsg{{Code: 'q', Text: "q"}, {Code: 'c', Mod: tea.ModCtrl}, {Code: tea.KeyEscape}} {
		t.Run(key.String(), func(t *testing.T) {
			model, _, quitChan := newTestTUIModel()

			updated, command := model.Update(key)

			assert.True(t, requireTUIModel(t, updated).quitting)
			assert.IsType(t, tea.QuitMsg{}, command())
			_, open := <-quitChan
			assert.False(t, open, "the quit channel must be closed")
		})
	}
}

func TestTUIModel_TracksSteps(t *testing.T) {
	model, continueChan, _ := newTestTUIModel()

	updated, command := model.Update(stepUpdateMessage{Action: "Click", Detail: "#buy", State: StepRunning})
	model = requireTUIModel(t, updated)
	require.NotNil(t, command)
	require.Len(t, model.steps, 1)
	assert.Equal(t, 0, model.currentStep)
	assert.Len(t, continueChan, 1, "autoplay continues past the first step")
	<-continueChan

	updated, command = model.Update(stepUpdateMessage{Action: "Click", Detail: "#buy", State: StepPassed, Duration: 12 * time.Millisecond})
	model = requireTUIModel(t, updated)
	require.NotNil(t, command, "autoplay schedules the next step")
	assert.Equal(t, StepPassed, model.steps[0].State)
	assert.Equal(t, 12*time.Millisecond, model.steps[0].Duration)

	model.mode = tuiModePaused
	updated, _ = model.Update(stepUpdateMessage{Action: "Fill", Detail: "#name", State: StepRunning})
	model = requireTUIModel(t, updated)
	updated, command = model.Update(stepUpdateMessage{Action: "Fill", Detail: "#name", State: StepFailed})
	model = requireTUIModel(t, updated)
	require.NotNil(t, command)
	assert.True(t, model.hasFailed())
	assert.Empty(t, continueChan)

	updated, command = model.Update(stepUpdateMessage{Action: "__done__"})
	model = requireTUIModel(t, updated)
	require.NotNil(t, command)
	assert.True(t, model.completed)
}

func TestTUIModel_StepUpdateWithoutARunningStep(t *testing.T) {
	model, _, _ := newTestTUIModel()

	updated, command := model.Update(stepUpdateMessage{Action: "Click", State: StepPassed})

	assert.Empty(t, requireTUIModel(t, updated).steps)
	assert.NotNil(t, command)
}

func TestTUIModel_TickContinuesOnlyDuringAutoplay(t *testing.T) {
	testCases := []struct {
		name      string
		mode      tuiRunMode
		completed bool
		want      int
	}{
		{name: "autoplay continues", mode: tuiModeAutoplay, want: 1},
		{name: "paused waits", mode: tuiModePaused, want: 0},
		{name: "a completed test does not continue", mode: tuiModeAutoplay, completed: true, want: 0},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			model, continueChan, _ := newTestTUIModel()
			model.mode = testCase.mode
			model.completed = testCase.completed

			_, command := model.Update(tuiTickMessage(time.Time{}))

			assert.Nil(t, command)
			assert.Len(t, continueChan, testCase.want)
		})
	}
}

func TestTUIModel_IgnoresOtherMessages(t *testing.T) {
	model, _, _ := newTestTUIModel()

	updated, command := model.Update(tea.WindowSizeMsg{Width: 80, Height: 24})

	assert.Equal(t, model.mode, requireTUIModel(t, updated).mode)
	assert.Nil(t, command)
}

func TestTUIModel_InitWaitsForTheFirstStep(t *testing.T) {
	stepChan := make(chan Step, 1)
	model := newTUIModel("TestCart", stepChan, make(chan struct{}, 1), make(chan struct{}))
	stepChan <- Step{Error: nil, Action: "Navigate", Detail: "/", Duration: 0, State: StepRunning}

	message := model.Init()()

	assert.Equal(t, stepUpdateMessage{Error: nil, Action: "Navigate", Detail: "/", Duration: 0, State: StepRunning}, message)
}

func TestTUIModel_View(t *testing.T) {
	testCases := []struct {
		prepare func(model *tuiModel)
		name    string
		want    []string
	}{
		{name: "before any step", prepare: func(*tuiModel) {}, want: []string{"E2E: TestCart", "Waiting for first step...", "Mode: AUTOPLAY (1s delay)"}},
		{name: "paused with steps", prepare: func(model *tuiModel) {
			model.mode = tuiModePaused
			model.steps = []Step{
				{Action: "Navigate", Detail: "/", State: StepPassed, Duration: 15 * time.Millisecond},
				{Action: "Click", Detail: "#buy", State: StepRunning},
				{Action: "Wait", Detail: "", State: StepPending},
			}
		}, want: []string{" 1.", "Navigate", "15ms", "✓", "▶", "○", "Mode: PAUSED", "[Enter] Next step"}},
		{name: "a failed step", prepare: func(model *tuiModel) {
			model.steps = []Step{{Action: "Click", Detail: "#buy", State: StepFailed}}
		}, want: []string{"✗", "Step failed", "Press Enter to continue"}},
		{name: "completed", prepare: func(model *tuiModel) { model.completed = true }, want: []string{"Test completed!", "Press any key to exit"}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			model, _, _ := newTestTUIModel()
			testCase.prepare(&model)

			view := model.View()

			assert.True(t, view.AltScreen)
			for _, want := range testCase.want {
				assert.Contains(t, view.Content, want)
			}
		})
	}
}

func TestTUIModel_FormatStepDescriptionShortensLongDetail(t *testing.T) {
	model, _, _ := newTestTUIModel()
	detail := strings.Repeat("é", 60)

	description := model.formatStepDescription(Step{Action: "Fill", Detail: detail, State: StepRunning})

	assert.Contains(t, description, strings.Repeat("é", stepDetailMaxDisplayLen-truncationSuffixLen)+"...")
	assert.NotContains(t, description, strings.Repeat("é", stepDetailMaxDisplayLen))
}

func TestTUIModel_StepIconsAndDescriptions(t *testing.T) {
	model, _, _ := newTestTUIModel()
	for state, icon := range map[StepState]string{StepPassed: "✓", StepFailed: "✗", StepRunning: "▶", StepPending: "○"} {
		assert.Contains(t, model.stepIcon(state), icon)
	}
	assert.Equal(t, "Click            #go", strings.TrimRight(model.formatStepDescription(Step{Action: "Click", Detail: "#go", State: StepRunning}), " "))
	assert.Contains(t, model.formatStepDescription(Step{Action: "Click", Detail: "#go", State: StepPassed, Duration: 2 * time.Millisecond}), "2ms")
}

func TestTUIRunner_SendsStepsAndWaits(t *testing.T) {
	runner, ok := NewTUIRunner().(*tuiRunner)
	require.True(t, ok)

	runner.BeforeStep("Click", "#buy")
	runner.AfterStep("Click", "#buy", true, time.Millisecond)
	assert.Equal(t, Step{Error: nil, Action: "Click", Detail: "#buy", Duration: 0, State: StepRunning}, <-runner.stepChan)
	assert.Equal(t, Step{Error: nil, Action: "Click", Detail: "#buy", Duration: time.Millisecond, State: StepFailed}, <-runner.stepChan)
	runner.AfterStep("Click", "#buy", false, 0)
	assert.Equal(t, StepPassed, (<-runner.stepChan).State)

	go func() { runner.continueChan <- struct{}{} }()
	runner.WaitForContinue()

	close(runner.doneChan)
	runner.WaitForContinue()
	runner.Close()
	assert.Equal(t, "__done__", (<-runner.stepChan).Action)

	close(runner.quitChan)
	runner.doneChan = make(chan struct{})
	assert.PanicsWithValue(t, "browser: test aborted by user", runner.WaitForContinue)
}

// newTestTUIModel returns a TUI model whose continue channel is buffered, so a
// test can see whether the model asked the runner to continue.
//
// Returns tuiModel which starts in autoplay mode.
// Returns chan struct{} which receives continue signals.
// Returns chan struct{} which the model closes when the user quits.
func newTestTUIModel() (tuiModel, chan struct{}, chan struct{}) {
	continueChan := make(chan struct{}, 1)
	quitChan := make(chan struct{})
	return newTUIModel("TestCart", make(chan Step, stepChannelBufferSize), continueChan, quitChan), continueChan, quitChan
}

// requireTUIModel checks that model is a tuiModel and returns it.
//
// Takes t (*testing.T) which is the calling test.
// Takes model (tea.Model) which Update returned.
//
// Returns tuiModel which is the concrete model.
func requireTUIModel(t *testing.T, model tea.Model) tuiModel {
	t.Helper()

	concrete, ok := model.(tuiModel)
	require.True(t, ok, "Update must return a tuiModel")
	return concrete
}
