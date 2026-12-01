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

package lsp_adapters

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/wdk/clock"
)

const (
	testTrackerTimeout = time.Second
	testTimerSetupWait = 5 * time.Second
)

func TestActivityTracker_WaitReturnsAtOnceWhenNothingRuns(t *testing.T) {
	t.Parallel()

	var tracker activityTracker

	assert.True(t, tracker.wait(clock.NewMockClock(time.Unix(1_700_000_000, 0)), testTrackerTimeout))
}

func TestActivityTracker_WaitTimesOutWhileAGoroutineRuns(t *testing.T) {
	t.Parallel()

	var tracker activityTracker
	mockClock := clock.NewMockClock(time.Unix(1_700_000_000, 0))
	block := make(chan struct{})
	tracker.Go(func() { <-block })

	baseline := mockClock.TimerCount()
	result := make(chan bool, 1)
	go func() { result <- tracker.wait(mockClock, testTrackerTimeout) }()
	require.True(t, mockClock.AwaitTimerSetup(baseline, testTimerSetupWait))
	mockClock.Advance(testTrackerTimeout)

	assert.False(t, <-result, "the wait gives up at the deadline")

	close(block)
	assert.True(t, tracker.wait(mockClock, testTrackerTimeout), "the wait succeeds once the goroutine returns")
}

func TestActivityTracker_TracksGoroutinesStartedAfterItWasIdle(t *testing.T) {
	t.Parallel()

	var tracker activityTracker
	mockClock := clock.NewMockClock(time.Unix(1_700_000_000, 0))
	tracker.Go(func() {})
	require.True(t, tracker.wait(mockClock, testTrackerTimeout))

	block := make(chan struct{})
	tracker.Go(func() { <-block })
	assert.NotNil(t, tracker.idleSignal(), "a new goroutine makes the tracker busy again")

	close(block)
	assert.True(t, tracker.wait(mockClock, testTrackerTimeout))
}
