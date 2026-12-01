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

package lsp_domain

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/wdk/clock"
)

const (
	testIdlePeriod   = 30 * time.Second
	testTimerTimeout = 5 * time.Second
	testNeverWindow  = 150 * time.Millisecond
	testPollInterval = 5 * time.Millisecond
)

type idleReleaserHarness struct {
	releaser *IdleMemoryReleaser
	clock    *clock.MockClock
	released *atomic.Int64
	stop     func()
}

func startIdleReleaser(t *testing.T, period time.Duration, onIdle ...func(context.Context)) *idleReleaserHarness {
	t.Helper()
	return startObservedIdleReleaser(t, period, func() {}, onIdle...)
}

func startObservedIdleReleaser(t *testing.T, period time.Duration, onRelease func(), onIdle ...func(context.Context)) *idleReleaserHarness {
	t.Helper()
	mockClock := clock.NewMockClock(time.Unix(1_700_000_000, 0))
	released := &atomic.Int64{}
	releaser, err := NewIdleMemoryReleaser(IdleMemoryReleaserConfig{
		Clock: mockClock,
		Release: func() {
			onRelease()
			released.Add(1)
		},
		OnIdle:     onIdle,
		IdlePeriod: period,
	})
	require.NoError(t, err)
	ctx, cancel := context.WithCancelCause(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		releaser.Run(ctx)
	}()
	stop := sync.OnceFunc(func() {
		cancel(errors.New("the releaser harness stopped"))
		<-done
	})
	t.Cleanup(stop)
	return &idleReleaserHarness{releaser: releaser, clock: mockClock, released: released, stop: stop}
}

func (h *idleReleaserHarness) endAndAwaitTimer(t *testing.T, end func()) {
	t.Helper()
	baseline := h.clock.TimerCount()
	end()
	require.True(t, h.clock.AwaitTimerSetup(baseline, testTimerTimeout), "the releaser should arm its idle timer")
}

func (h *idleReleaserHarness) requireReleases(t *testing.T, want int64) {
	t.Helper()
	require.Eventually(t, func() bool { return h.released.Load() == want }, testTimerTimeout, testPollInterval)
	require.Never(t, func() bool { return h.released.Load() != want }, testNeverWindow, testPollInterval)
}

func TestIdleMemoryReleaserReleasesOnceAfterIdlePeriod(t *testing.T) {
	harness := startIdleReleaser(t, testIdlePeriod)

	harness.endAndAwaitTimer(t, harness.releaser.BeginAnalysis())
	harness.clock.Advance(testIdlePeriod - time.Second)
	harness.requireReleases(t, 0)

	harness.clock.Advance(time.Second)
	harness.requireReleases(t, 1)

	for range 5 {
		harness.clock.Advance(10 * testIdlePeriod)
	}
	harness.requireReleases(t, 1)
	require.Equal(t, uint64(1), harness.releaser.releaseCount())
}

func TestIdleMemoryReleaserReleasesAgainAfterNewActivity(t *testing.T) {
	harness := startIdleReleaser(t, testIdlePeriod)

	harness.endAndAwaitTimer(t, harness.releaser.BeginAnalysis())
	harness.clock.Advance(testIdlePeriod)
	harness.requireReleases(t, 1)

	harness.endAndAwaitTimer(t, harness.releaser.BeginAnalysis())
	harness.clock.Advance(testIdlePeriod)
	harness.requireReleases(t, 2)
}

func TestIdleMemoryReleaserActivityPostponesRelease(t *testing.T) {
	harness := startIdleReleaser(t, testIdlePeriod)

	harness.endAndAwaitTimer(t, harness.releaser.BeginAnalysis())
	harness.clock.Advance(testIdlePeriod / 2)
	harness.releaser.BeginAnalysis()()

	baseline := harness.clock.TimerCount()
	harness.clock.Advance(testIdlePeriod / 2)
	require.True(t, harness.clock.AwaitTimerSetup(baseline, testTimerTimeout), "the releaser should re-arm for the rest of the period")
	harness.requireReleases(t, 0)

	harness.clock.Advance(testIdlePeriod / 2)
	harness.requireReleases(t, 1)
}

func TestIdleMemoryReleaserWaitsForAnalysesInFlight(t *testing.T) {
	harness := startIdleReleaser(t, testIdlePeriod)

	end := harness.releaser.BeginAnalysis()
	harness.clock.Advance(3 * testIdlePeriod)
	harness.requireReleases(t, 0)

	harness.endAndAwaitTimer(t, end)
	harness.clock.Advance(testIdlePeriod)
	harness.requireReleases(t, 1)
}

func TestIdleMemoryReleaserEndIsIdempotent(t *testing.T) {
	harness := startIdleReleaser(t, testIdlePeriod)

	first := harness.releaser.BeginAnalysis()
	second := harness.releaser.BeginAnalysis()
	first()
	first()
	harness.clock.Advance(3 * testIdlePeriod)
	harness.requireReleases(t, 0)

	harness.endAndAwaitTimer(t, second)
	harness.clock.Advance(testIdlePeriod)
	harness.requireReleases(t, 1)
}

func TestIdleMemoryReleaserRunsHooksBeforeRelease(t *testing.T) {
	var mu sync.Mutex
	var order []string
	record := func(step string) {
		mu.Lock()
		defer mu.Unlock()
		order = append(order, step)
	}
	harness := startObservedIdleReleaser(t, testIdlePeriod,
		func() { record("release") },
		func(context.Context) { record("first") },
		func(context.Context) { record("second") },
	)

	harness.endAndAwaitTimer(t, harness.releaser.BeginAnalysis())
	harness.clock.Advance(testIdlePeriod)
	harness.requireReleases(t, 1)

	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, []string{"first", "second", "release"}, order)
}

func TestIdleMemoryReleaserNothingToReleaseWithoutActivity(t *testing.T) {
	harness := startIdleReleaser(t, testIdlePeriod)

	harness.clock.Advance(10 * testIdlePeriod)
	harness.requireReleases(t, 0)
	require.Zero(t, harness.clock.TimerCount())
}

func TestIdleMemoryReleaserStopsOnCancel(t *testing.T) {
	harness := startIdleReleaser(t, testIdlePeriod)

	harness.endAndAwaitTimer(t, harness.releaser.BeginAnalysis())
	harness.stop()
	harness.clock.Advance(testIdlePeriod)
	harness.requireReleases(t, 0)
}

func TestIdleMemoryReleaserDisabledReturnsImmediately(t *testing.T) {
	releaser, err := NewIdleMemoryReleaser(IdleMemoryReleaserConfig{
		Clock:      clock.NewMockClock(time.Unix(0, 0)),
		Release:    func() { require.Fail(t, "a disabled releaser must not release") },
		OnIdle:     nil,
		IdlePeriod: 0,
	})
	require.NoError(t, err)
	done := make(chan struct{})
	go func() {
		defer close(done)
		releaser.Run(context.Background())
	}()
	require.Eventually(t, func() bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	}, testTimerTimeout, testPollInterval)
}

func TestNewIdleMemoryReleaser(t *testing.T) {
	_, err := NewIdleMemoryReleaser(IdleMemoryReleaserConfig{IdlePeriod: DefaultIdleReleasePeriod})
	require.ErrorIs(t, err, errMemoryRuntimeUnwired, "a releaser without the runtime's release is refused")

	releaser, err := NewIdleMemoryReleaser(IdleMemoryReleaserConfig{Release: func() {}, IdlePeriod: DefaultIdleReleasePeriod})
	require.NoError(t, err)
	assert.NotNil(t, releaser.clock, "a missing clock is the real one")
	assert.Equal(t, DefaultIdleReleasePeriod, releaser.idlePeriod)
}

type activityObservingBuilder struct {
	releaser *IdleMemoryReleaser
	err      error
	inFlight atomic.Int64
}

func (b *activityObservingBuilder) BuildEditorAnalysis(context.Context, coordinator_dto.PreparedRequest) (*annotator_dto.EditorAnalysis, error) {
	b.releaser.mu.Lock()
	b.inFlight.Store(int64(b.releaser.inFlight))
	b.releaser.mu.Unlock()
	return &annotator_dto.EditorAnalysis{ModuleRoot: "/module"}, b.err
}

func newActivityReleaser(t *testing.T) *IdleMemoryReleaser {
	t.Helper()
	releaser, err := NewIdleMemoryReleaser(IdleMemoryReleaserConfig{Release: func() {}, IdlePeriod: testIdlePeriod})
	require.NoError(t, err)
	return releaser
}

func TestTrackAnalysisActivity(t *testing.T) {
	buildErr := errors.New("analysis failed")
	testCases := []struct {
		err  error
		name string
	}{
		{name: "a successful analysis is reported from start to end"},
		{name: "a failed analysis still reports its end", err: buildErr},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			releaser := newActivityReleaser(t)
			inner := &activityObservingBuilder{releaser: releaser, err: testCase.err}

			analysis, err := trackAnalysisActivity(inner, releaser).BuildEditorAnalysis(t.Context(), coordinator_dto.PreparedRequest{})

			require.ErrorIs(t, err, testCase.err)
			assert.Equal(t, "/module", analysis.ModuleRoot)
			assert.Equal(t, int64(1), inner.inFlight.Load(), "the analysis counts as running while it builds")
			assert.Zero(t, releaser.inFlight, "and no longer once it returned")
			assert.Equal(t, uint64(2), releaser.activity)
		})
	}
}

func TestTrackAnalysisActivityWithoutAReleaserReturnsTheBuilder(t *testing.T) {
	inner := &activityObservingBuilder{}
	require.Same(t, ProjectBuilder(inner), trackAnalysisActivity(inner, nil))
}

func TestIdleMemoryReleaserServesRequestedReleases(t *testing.T) {
	var hookRuns atomic.Int64
	var afterRuns atomic.Int64
	mockClock := clock.NewMockClock(time.Unix(1_700_000_000, 0))
	released := &atomic.Int64{}
	releaser, err := NewIdleMemoryReleaser(IdleMemoryReleaserConfig{
		Clock:        mockClock,
		Release:      func() { released.Add(1) },
		OnIdle:       []func(context.Context){func(context.Context) { hookRuns.Add(1) }},
		AfterRelease: []func(){func() { afterRuns.Add(1) }},
		IdlePeriod:   testIdlePeriod,
	})
	require.NoError(t, err)
	ctx, cancel := context.WithCancelCause(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		releaser.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel(errors.New("the test finished"))
		<-done
	})

	releaser.RequestRelease()
	require.Eventually(t, func() bool { return released.Load() == 1 }, testTimerTimeout, testPollInterval)
	require.Eventually(t, func() bool { return afterRuns.Load() == 1 }, testTimerTimeout, testPollInterval)
	assert.Zero(t, hookRuns.Load(), "a requested release runs no idle hooks")
	assert.Zero(t, releaser.releaseCount(), "a requested release is not the idle release")

	baseline := mockClock.TimerCount()
	releaser.BeginAnalysis()()
	require.True(t, mockClock.AwaitTimerSetup(baseline, testTimerTimeout))
	mockClock.Advance(testIdlePeriod)
	require.Eventually(t, func() bool { return released.Load() == 2 }, testTimerTimeout, testPollInterval)
	assert.Equal(t, int64(1), hookRuns.Load(), "the idle release still follows")
	assert.Equal(t, int64(2), afterRuns.Load())

	mockClock.Advance(testIdlePeriod)
	releaser.RequestRelease()
	require.Eventually(t, func() bool { return released.Load() == 3 }, testTimerTimeout, testPollInterval)
	assert.Equal(t, int64(3), afterRuns.Load())
}

func TestIdleMemoryReleaserDropsRequestsWithinAnIdlePeriodOfARelease(t *testing.T) {
	mockClock := clock.NewMockClock(time.Unix(1_700_000_000, 0))
	released := &atomic.Int64{}
	releaser, err := NewIdleMemoryReleaser(IdleMemoryReleaserConfig{
		Clock:      mockClock,
		Release:    func() { released.Add(1) },
		IdlePeriod: testIdlePeriod,
	})
	require.NoError(t, err)

	releaser.releaseRequested()
	assert.Equal(t, int64(1), released.Load())

	mockClock.Advance(testIdlePeriod / 2)
	releaser.releaseRequested()
	assert.Equal(t, int64(1), released.Load(), "a request soon after a release is dropped")

	mockClock.Advance(testIdlePeriod / 2)
	releaser.releaseRequested()
	assert.Equal(t, int64(2), released.Load(), "a request a whole idle period later is served")
}
