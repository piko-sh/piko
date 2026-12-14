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
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	lazyTestTimeout = 5 * time.Second
	lazyTestPoll    = 5 * time.Millisecond
)

var (
	errTestBuild         = errors.New("build failed")
	errTestWaiterStopped = errors.New("waiter stopped")
	errTestLeaderStopped = errors.New("leader stopped")
)

func TestLazyValue_BuildsOnceAndReusesTheValue(t *testing.T) {
	var value lazyValue[int]
	builds := 0
	build := func(context.Context) (int, error) {
		builds++
		return 7, nil
	}

	first, err := value.get(t.Context(), build)
	require.NoError(t, err)
	second, err := value.get(t.Context(), build)
	require.NoError(t, err)

	assert.Equal(t, 7, first)
	assert.Equal(t, 7, second)
	assert.Equal(t, 1, builds)
}

func TestLazyValue_ConcurrentCallersShareOneBuild(t *testing.T) {
	var value lazyValue[int]
	var builds atomic.Int32
	release := make(chan struct{})
	build := func(context.Context) (int, error) {
		builds.Add(1)
		<-release
		return 42, nil
	}

	const callers = 16
	results := make([]int, callers)
	errs := make([]error, callers)
	var group sync.WaitGroup
	for index := range callers {
		group.Go(func() {
			results[index], errs[index] = value.get(t.Context(), build)
		})
	}
	require.Eventually(t, func() bool { return builds.Load() == 1 }, lazyTestTimeout, lazyTestPoll)
	close(release)
	group.Wait()

	assert.Equal(t, int32(1), builds.Load())
	for index := range callers {
		require.NoError(t, errs[index])
		assert.Equal(t, 42, results[index])
	}
}

func TestLazyValue_FailedBuildIsSharedAndRetriedLater(t *testing.T) {
	var value lazyValue[string]
	attempts := 0
	build := func(context.Context) (string, error) {
		attempts++
		if attempts == 1 {
			return "", errTestBuild
		}
		return "ready", nil
	}

	_, err := value.get(t.Context(), build)
	require.ErrorIs(t, err, errTestBuild)

	result, err := value.get(t.Context(), build)
	require.NoError(t, err)
	assert.Equal(t, "ready", result)
	assert.Equal(t, 2, attempts)
}

func TestLazyValue_WaiterLeavesWhenItsContextEnds(t *testing.T) {
	var value lazyValue[int]
	started := make(chan struct{})
	release := make(chan struct{})
	build := func(context.Context) (int, error) {
		close(started)
		<-release
		return 1, nil
	}

	leaderDone := make(chan error, 1)
	go func() {
		_, err := value.get(t.Context(), build)
		leaderDone <- err
	}()
	<-started

	waiterContext, cancel := context.WithCancelCause(t.Context())
	cancel(errTestWaiterStopped)
	_, err := value.get(waiterContext, build)
	require.ErrorIs(t, err, errTestWaiterStopped)

	close(release)
	require.NoError(t, <-leaderDone)
}

func TestLazyValue_WaitersRebuildWhenTheLeaderIsCancelled(t *testing.T) {
	var value lazyValue[int]
	leaderStarted := make(chan struct{})
	var builds atomic.Int32
	leaderContext, cancelLeader := context.WithCancelCause(t.Context())
	build := func(ctx context.Context) (int, error) {
		if builds.Add(1) == 1 {
			close(leaderStarted)
			<-ctx.Done()
			return 0, context.Cause(ctx)
		}
		return 9, nil
	}

	leaderDone := make(chan error, 1)
	go func() {
		_, err := value.get(leaderContext, build)
		leaderDone <- err
	}()
	<-leaderStarted

	waiterDone := make(chan struct{})
	var waiterResult int
	var waiterErr error
	go func() {
		defer close(waiterDone)
		waiterResult, waiterErr = value.get(t.Context(), build)
	}()
	require.Eventually(t, func() bool { return waitingCallers(&value) == 1 }, lazyTestTimeout, lazyTestPoll)

	cancelLeader(errTestLeaderStopped)
	require.ErrorIs(t, <-leaderDone, errTestLeaderStopped)
	<-waiterDone

	require.NoError(t, waiterErr)
	assert.Equal(t, 9, waiterResult)
	assert.Equal(t, int32(2), builds.Load())
}

func TestLazyValue_PanicReleasesWaitersAndIsRaisedAgain(t *testing.T) {
	var value lazyValue[int]
	started := make(chan struct{})
	release := make(chan struct{})
	build := func(context.Context) (int, error) {
		close(started)
		<-release
		panic("broken build")
	}

	leaderPanic := make(chan any, 1)
	go func() {
		defer func() { leaderPanic <- recover() }()
		_, _ = value.get(t.Context(), build)
	}()
	<-started

	waiterDone := make(chan error, 1)
	go func() {
		_, err := value.get(t.Context(), func(context.Context) (int, error) { return 0, nil })
		waiterDone <- err
	}()
	require.Eventually(t, func() bool { return waitingCallers(&value) == 1 }, lazyTestTimeout, lazyTestPoll)

	close(release)
	assert.Equal(t, "broken build", <-leaderPanic)
	require.ErrorIs(t, <-waiterDone, errLazyBuildPanicked)

	result, err := value.get(t.Context(), func(context.Context) (int, error) { return 3, nil })
	require.NoError(t, err)
	assert.Equal(t, 3, result)
}

func TestLazyValue_PresetSkipsTheBuild(t *testing.T) {
	var value lazyValue[string]
	value.preset("given")

	result, err := value.get(t.Context(), func(context.Context) (string, error) {
		return "", errTestBuild
	})

	require.NoError(t, err)
	assert.Equal(t, "given", result)
}

func waitingCallers[T any](value *lazyValue[T]) int32 {
	value.mu.Lock()
	defer value.mu.Unlock()
	if value.call == nil {
		return 0
	}
	return value.call.waiters.Load()
}
