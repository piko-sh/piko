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

package inspector_domain

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/singleflight"

	"piko.sh/piko/internal/inspector/inspector_dto"
)

func TestAwaitFlight(t *testing.T) {
	t.Parallel()

	failure := errors.New("work failed")
	testCases := []struct {
		name    string
		work    func(ctx context.Context) (string, error)
		want    string
		wantErr error
	}{
		{name: "the work's result is returned", work: func(context.Context) (string, error) { return "done", nil }, want: "done"},
		{name: "the work's error is returned", work: func(context.Context) (string, error) { return "", failure }, wantErr: failure},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			var group singleflight.Group
			got, err := awaitFlight(t.Context(), &group, "key", testCase.work)

			if testCase.wantErr != nil {
				require.ErrorIs(t, err, testCase.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, testCase.want, got)
		})
	}
}

func TestAwaitFlightReturnsAPanicInTheWorkAsAnError(t *testing.T) {
	t.Parallel()

	var group singleflight.Group
	_, err := awaitFlight(t.Context(), &group, "key", func(context.Context) (string, error) {
		panic("work exploded")
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "work exploded")
	assert.NotContains(t, err.Error(), "goroutine")

	got, err := awaitFlight(t.Context(), &group, "key", func(context.Context) (string, error) { return "recovered", nil })
	require.NoError(t, err)
	assert.Equal(t, "recovered", got, "the key is usable again after a panic")
}

func TestAwaitFlightLeavesOnCancellationWhileTheWorkCompletes(t *testing.T) {
	t.Parallel()

	var group singleflight.Group
	started := make(chan struct{})
	release := make(chan struct{})
	workCancelled := make(chan bool, 1)
	superseded := errors.New("request superseded")
	ctx, cancel := context.WithCancelCause(t.Context())
	leaving := make(chan error, 1)
	go func() {
		_, err := awaitFlight(ctx, &group, "key", func(workCtx context.Context) (string, error) {
			close(started)
			<-release
			workCancelled <- workCtx.Err() != nil
			return "shared", nil
		})
		leaving <- err
	}()
	<-started

	cancel(superseded)
	require.ErrorIs(t, <-leaving, superseded, "a cancelled waiter returns at once with the cause")
	close(release)

	assert.False(t, <-workCancelled, "the shared work runs to the end, unaffected by the caller's cancellation")
}

func TestEnsureStoreLoadedReturnsTheCauseAndStillInstallsTheStore(t *testing.T) {
	t.Parallel()

	builder := NewTypeBuilder(inspector_dto.Config{})
	provider := newBlockingSegmentProvider()
	builder.store.provider = provider
	superseded := errors.New("edit superseded")
	ctx, cancel := context.WithCancelCause(t.Context())
	returned := make(chan error, 1)
	go func() { returned <- builder.ensureStoreLoaded(ctx, "aa", nil) }()
	<-provider.entered

	cancel(superseded)
	require.ErrorIs(t, <-returned, superseded)
	close(provider.release)

	require.NoError(t, builder.ensureStoreLoaded(t.Context(), "aa", nil))
	assert.False(t, builder.store.needsPersisted("aa"), "the read a cancelled build started still installs the store")
}
