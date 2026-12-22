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
package bootstrap

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/fonts"
	"piko.sh/piko/internal/layouter/layouter_domain"
	"piko.sh/piko/internal/lifecycle/lifecycle_domain"
	"piko.sh/piko/internal/templater/templater_domain"
)

var (
	// errWaitAbandoned is the cause the tests give a context that ends a wait early.
	errWaitAbandoned = errors.New("wait abandoned")
)

// panickingTasksRunner is a lifecycle service whose RunInitialTasks panics.
type panickingTasksRunner struct {
	lifecycle_domain.LifecycleService
}

func (*panickingTasksRunner) RunInitialTasks(_ context.Context) error {
	panic("seeding exploded")
}

// initialTasksRunner is a lifecycle service whose RunInitialTasks blocks until release is
// closed and then returns err. Only RunInitialTasks is implemented; the embedded interface
// is nil, so any other call fails the test loudly with a nil dereference.
type initialTasksRunner struct {
	lifecycle_domain.LifecycleService

	err     error
	release chan struct{}
}

func (r *initialTasksRunner) RunInitialTasks(_ context.Context) error {
	<-r.release
	return r.err
}

func TestNewDefaultPdfFontEntries(t *testing.T) {
	entries := newDefaultPdfFontEntries()

	require.Len(t, entries, 2)
	testCases := []struct {
		name       string
		data       []byte
		index      int
		wantWeight int
	}{
		{name: "regular", index: 0, wantWeight: fontWeightNormal, data: fonts.NotoSansRegularTTF},
		{name: "bold", index: 1, wantWeight: fontWeightBold, data: fonts.NotoSansBoldTTF},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			entry := entries[tc.index]
			assert.Equal(t, fonts.NotoSansFamilyName, entry.Family)
			assert.Equal(t, tc.wantWeight, entry.Weight)
			assert.Equal(t, int(layouter_domain.FontStyleNormal), entry.Style)
			assert.Equal(t, tc.data, entry.Data)
			assert.NotEmpty(t, entry.Data)
			assert.False(t, entry.IsVariable)
		})
	}
}

func TestSetupPdfWriterService_InstallsTheService(t *testing.T) {
	c := NewContainer()
	c.renderRegistryOverride = &stubRenderRegistryPort{}
	require.Nil(t, c.GetPdfWriterService())

	require.NoError(t, setupPdfWriterService(c, &templater_domain.MockManifestRunnerPort{}, "test mode"))

	assert.NotNil(t, c.GetPdfWriterService())
}

func waitForInitialTasks(t *testing.T, c *Container) {
	t.Helper()

	require.NotNil(t, c.initialTasks)
	select {
	case <-c.initialTasks.done:
	case <-t.Context().Done():
		t.Fatal("initial tasks did not finish")
	}
}

func TestRunInitialTasksInBackground_RecordsTheErrorEvenAfterShutdownBegan(t *testing.T) {
	t.Parallel()

	shuttingDown, cancel := context.WithCancelCause(t.Context())
	cancel(errors.New("application shutting down"))
	runner := &initialTasksRunner{err: context.Canceled, release: closedChannel()}
	container := &Container{}

	runInitialTasksInBackground(shuttingDown, container, runner)
	waitForInitialTasks(t, container)

	assert.ErrorIs(t, container.initialTasks.err, context.Canceled)
}

func TestRunInitialTasksInBackground_RecordsAPanicAsAnError(t *testing.T) {
	t.Parallel()

	container := &Container{}
	runInitialTasksInBackground(t.Context(), container, &panickingTasksRunner{})
	waitForInitialTasks(t, container)

	err := AwaitInitialTasks(t.Context(), container)
	require.ErrorIs(t, err, errInitialTasksPanicked, "panicked seeding must never be reported as done")
	assert.ErrorContains(t, err, "seeding exploded", "the error carries the panic value")
	assert.NotContains(t, err.Error(), "goroutine ", "the error must not carry a stack")
}

func TestAwaitInitialTasks(t *testing.T) {
	t.Parallel()

	taskErr := errors.New("theme seeding failed")

	testCases := []struct {
		container   *Container
		wantErr     error
		name        string
		cancelFirst bool
	}{
		{
			name:      "an assembled daemon with no initial tasks (dev-i) returns nil at once",
			container: assembledContainer(),
		},
		{
			name:      "a container no daemon was assembled from is an error, not success",
			container: &Container{},
			wantErr:   errAwaitNoDaemon,
		},
		{
			name:        "a misordered call is an error even with an ended context",
			container:   &Container{},
			cancelFirst: true,
			wantErr:     errAwaitNoDaemon,
		},
		{
			name:      "finished with an error returns that error",
			container: containerWithTasks(&initialTasksState{done: closedChannel(), err: taskErr}),
			wantErr:   taskErr,
		},
		{
			name:      "finished cleanly returns nil",
			container: containerWithTasks(&initialTasksState{done: closedChannel()}),
		},
		{
			name:        "context ending first returns the context error",
			container:   containerWithTasks(&initialTasksState{done: make(chan struct{})}),
			cancelFirst: true,
			wantErr:     errWaitAbandoned,
		},
		{
			name:        "an ended context wins over tasks that also finished",
			container:   containerWithTasks(&initialTasksState{done: closedChannel()}),
			cancelFirst: true,
			wantErr:     errWaitAbandoned,
		},
		{
			name:        "an ended context is reported in dev-i too",
			container:   assembledContainer(),
			cancelFirst: true,
			wantErr:     errWaitAbandoned,
		},
		{
			name:      "a nil container is an error, not a panic",
			container: nil,
			wantErr:   errAwaitNilContainer,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancelCause(t.Context())
			t.Cleanup(func() { cancel(nil) })
			if testCase.cancelFirst {
				cancel(errWaitAbandoned)
			}

			err := AwaitInitialTasks(ctx, testCase.container)

			if testCase.wantErr != nil {
				assert.ErrorIs(t, err, testCase.wantErr)
				return
			}
			assert.NoError(t, err)
		})
	}
}

func TestRunInitialTasksInBackground_RecordsOutcome(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		taskErr error
		name    string
	}{
		{name: "a clean run is recorded as nil", taskErr: nil},
		{name: "a failed run records its error", taskErr: errors.New("asset seeding failed")},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			runner := &initialTasksRunner{err: testCase.taskErr, release: make(chan struct{})}
			container := &Container{}
			runInitialTasksInBackground(t.Context(), container, runner)
			require.NotNil(t, container.initialTasks, "the state must be recorded before the goroutine starts")

			cancelled, cancel := context.WithCancelCause(t.Context())
			cancel(errWaitAbandoned)
			assert.ErrorIs(t, AwaitInitialTasks(cancelled, container), errWaitAbandoned,
				"while the tasks run, only the context can end the wait, and its cause is returned")

			close(runner.release)

			err := AwaitInitialTasks(t.Context(), container)
			if testCase.taskErr == nil {
				assert.NoError(t, err)
				return
			}
			assert.ErrorIs(t, err, testCase.taskErr)
		})
	}
}

// assembledContainer returns a container a daemon was assembled from in a run mode that
// starts no initial tasks (dev-i).
func assembledContainer() *Container {
	c := &Container{}
	c.daemonAssembled = true
	return c
}

// containerWithTasks returns a container whose initial tasks are tracked by state.
func containerWithTasks(state *initialTasksState) *Container {
	c := &Container{}
	c.initialTasks = state
	return c
}

// closedChannel returns a channel that is already closed.
func closedChannel() chan struct{} {
	channel := make(chan struct{})
	close(channel)
	return channel
}
