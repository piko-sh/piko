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

package piko

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/daemon/daemon_adapters"
)

type actionTestInput struct {
	Email string
}

type actionWithMetadata struct {
	ActionMetadata
}

func TestRegisterActions_AddsNamedEntriesToTheGlobalRegistry(t *testing.T) {
	t.Parallel()

	RegisterActions(map[string]ActionHandlerEntry{
		"actions-test.contact": {Method: "POST"},
	})

	registry := daemon_adapters.GetGlobalActionRegistry()
	require.Contains(t, registry, "actions-test.contact")
	assert.Equal(t, "actions-test.contact", registry["actions-test.contact"].Name)
	assert.Equal(t, "POST", registry["actions-test.contact"].Method)
}

func TestActionInput_ReturnsTheBoundInput(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name      string
		bind      func(action *actionWithMetadata)
		metadata  func(action *actionWithMetadata) *ActionMetadata
		wantInput actionTestInput
		wantFound bool
	}{
		{
			name:      "a bound input of the requested type",
			bind:      func(action *actionWithMetadata) { SetActionInput(action, actionTestInput{Email: "a@example.com"}) },
			metadata:  func(action *actionWithMetadata) *ActionMetadata { return &action.ActionMetadata },
			wantInput: actionTestInput{Email: "a@example.com"},
			wantFound: true,
		},
		{
			name:      "a bound input of another type",
			bind:      func(action *actionWithMetadata) { SetActionInput(action, "not the input") },
			metadata:  func(action *actionWithMetadata) *ActionMetadata { return &action.ActionMetadata },
			wantFound: false,
		},
		{
			name:      "an action with no bound input",
			bind:      func(*actionWithMetadata) {},
			metadata:  func(action *actionWithMetadata) *ActionMetadata { return &action.ActionMetadata },
			wantFound: false,
		},
		{
			name:      "nil metadata",
			bind:      func(*actionWithMetadata) {},
			metadata:  func(*actionWithMetadata) *ActionMetadata { return nil },
			wantFound: false,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			action := &actionWithMetadata{}
			testCase.bind(action)

			input, found := ActionInput[actionTestInput](testCase.metadata(action))

			assert.Equal(t, testCase.wantFound, found)
			assert.Equal(t, testCase.wantInput, input)
		})
	}
}

func TestSetActionInput_IgnoresValuesWithoutMetadata(t *testing.T) {
	t.Parallel()

	plain := struct{ Name string }{Name: "unchanged"}

	assert.NotPanics(t, func() { SetActionInput(plain, actionTestInput{}) })
	assert.NotPanics(t, func() { SetActionInput(context.Background(), actionTestInput{}) })
	assert.Equal(t, "unchanged", plain.Name)
}

// greetingInput is the input bound to the actions in these tests.
type greetingInput struct {
	// Name is who to greet.
	Name string
}

// greetingAction is an action that embeds ActionMetadata, as generated actions do.
type greetingAction struct {
	ActionMetadata
}

// TestRegisterActions is not parallel: it writes to the process-wide action registry.
func TestRegisterActions(t *testing.T) {
	t.Cleanup(daemon_adapters.ClearGlobalActionRegistry)

	RegisterActions(map[string]ActionHandlerEntry{
		"greeting.send": {Method: "POST"},
	})

	registered := daemon_adapters.GetGlobalActionRegistry()
	require.Contains(t, registered, "greeting.send")
	assert.Equal(t, "greeting.send", registered["greeting.send"].Name, "the map key becomes the action name")
}

func TestSetActionInputAndActionInput(t *testing.T) {
	t.Parallel()

	action := &greetingAction{}
	SetActionInput(action, greetingInput{Name: "Ada"}, "extra")

	input, ok := ActionInput[greetingInput](&action.ActionMetadata)
	require.True(t, ok)
	assert.Equal(t, "Ada", input.Name)

	_, ok = ActionInput[string](&action.ActionMetadata)
	assert.False(t, ok, "an input of another type is not returned")

	_, ok = ActionInput[greetingInput](nil)
	assert.False(t, ok, "nil metadata has no input")

	assert.NotPanics(t, func() { SetActionInput(struct{}{}, "ignored") },
		"a value that cannot hold inputs is left alone")
}

func TestNewActionTesterInvokesTheEntry(t *testing.T) {
	t.Parallel()

	entry := ActionHandlerEntry{
		Create: func() any { return &greetingAction{} },
		Invoke: func(_ context.Context, _ any, arguments map[string]any) (any, error) {
			return "hello " + arguments["name"].(string), nil
		},
	}

	result := NewActionTester(t, entry).Invoke(t.Context(), map[string]any{"name": "Ada"})

	result.AssertSuccess()
	assert.Equal(t, "hello Ada", result.Data())
}
