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

package workbudget

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewClampsCapacityAndReserve(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name            string
		capacity        int
		reserve         int
		expectedCap     int
		expectedReserve int
	}{
		{name: "zero capacity becomes one", capacity: 0, reserve: 0, expectedCap: 1, expectedReserve: 0},
		{name: "reserve below zero becomes zero", capacity: 4, reserve: -2, expectedCap: 4, expectedReserve: 0},
		{name: "reserve never takes every slot", capacity: 4, reserve: 9, expectedCap: 4, expectedReserve: 3},
		{name: "values in range are kept", capacity: 8, reserve: 1, expectedCap: 8, expectedReserve: 1},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			budget := New(testCase.capacity, testCase.reserve)
			stats := budget.Stats()
			assert.Equal(t, testCase.expectedCap, stats.Capacity)
			assert.Equal(t, testCase.expectedReserve, stats.EditorReserve)
			assert.Equal(t, testCase.expectedCap, budget.Capacity())
		})
	}
}

func TestDefaultEditorReserveFollowsMD14(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		capacity int
		expected int
	}{
		{capacity: -3, expected: 0},
		{capacity: 0, expected: 0},
		{capacity: 1, expected: 0},
		{capacity: 2, expected: 1},
		{capacity: 16, expected: 1},
	}
	for _, testCase := range testCases {
		assert.Equal(t, testCase.expected, DefaultEditorReserve(testCase.capacity), "capacity %d", testCase.capacity)
	}
	assert.GreaterOrEqual(t, DefaultCapacity(), 1)
}

func TestNilBudgetReportsNothing(t *testing.T) {
	t.Parallel()

	var budget *Budget
	assert.Equal(t, 0, budget.Capacity())
	assert.Equal(t, Stats{}, budget.Stats())
}

func TestAcquireAndReleaseTrackSlots(t *testing.T) {
	t.Parallel()

	budget := New(2, 0)
	ctx := t.Context()
	require.NoError(t, budget.acquire(ctx, PriorityBackground))
	require.NoError(t, budget.acquire(ctx, PriorityEditor))
	assert.False(t, budget.tryAcquire(PriorityEditor))

	stats := budget.Stats()
	assert.Equal(t, 2, stats.InUse)
	assert.Equal(t, 2, stats.PeakInUse)
	assert.Equal(t, uint64(1), stats.EditorAcquired)
	assert.Equal(t, uint64(1), stats.BackgroundAcquired)
	assert.Equal(t, uint64(1), stats.TryFailures)

	budget.release(PriorityEditor)
	budget.release(PriorityBackground)
	budget.release(PriorityBackground)
	assert.Equal(t, 0, budget.Stats().InUse)
}

func TestAcquireReturnsCauseWhenContextEnds(t *testing.T) {
	t.Parallel()

	budget := New(1, 0)
	require.NoError(t, budget.acquire(t.Context(), PriorityBackground))

	cause := errors.New("analysis superseded")
	ctx, cancel := context.WithCancelCause(t.Context())
	result := make(chan error, 1)
	go func() { result <- budget.acquire(ctx, PriorityEditor) }()
	require.Eventually(t, func() bool { return budget.Stats().EditorWaits == 1 }, 5*time.Second, time.Millisecond)
	cancel(cause)
	require.ErrorIs(t, <-result, cause)

	budget.release(PriorityBackground)
	assert.True(t, budget.tryAcquire(PriorityBackground), "the abandoned waiter must not keep the slot")
	budget.release(PriorityBackground)

	require.ErrorIs(t, budget.acquire(ctx, PriorityBackground), cause)
}

func TestEditorWaiterIsServedBeforeEarlierBackgroundWaiter(t *testing.T) {
	t.Parallel()

	budget := New(1, 0)
	ctx := t.Context()
	require.NoError(t, budget.acquire(ctx, PriorityBackground))

	order := make(chan Priority, 2)
	go func() {
		if budget.acquire(ctx, PriorityBackground) == nil {
			order <- PriorityBackground
			budget.release(PriorityBackground)
		}
	}()
	require.Eventually(t, func() bool { return budget.Stats().BackgroundWaits == 1 }, 5*time.Second, time.Millisecond)
	go func() {
		if budget.acquire(ctx, PriorityEditor) == nil {
			order <- PriorityEditor
			budget.release(PriorityEditor)
		}
	}()
	require.Eventually(t, func() bool { return budget.Stats().EditorWaits == 1 }, 5*time.Second, time.Millisecond)

	budget.release(PriorityBackground)
	assert.Equal(t, PriorityEditor, <-order)
	assert.Equal(t, PriorityBackground, <-order)
}

func TestBackgroundMayNotTakeTheReserveWhileEditorWorkIsActive(t *testing.T) {
	t.Parallel()

	budget := New(4, 2)
	require.NoError(t, budget.acquire(t.Context(), PriorityEditor))

	assert.True(t, budget.tryAcquire(PriorityBackground))
	assert.True(t, budget.tryAcquire(PriorityBackground))
	assert.False(t, budget.tryAcquire(PriorityBackground), "background is capped at capacity minus reserve while editor work holds a slot")
	assert.True(t, budget.tryAcquire(PriorityEditor), "editor work may use the whole budget")

	budget.release(PriorityEditor)
	budget.release(PriorityEditor)
	assert.True(t, budget.tryAcquire(PriorityBackground), "without editor work background may use the whole budget")
	assert.True(t, budget.tryAcquire(PriorityBackground))
	assert.Equal(t, 4, budget.Stats().InUse)
}

func TestTryAcquireDoesNotJumpQueuedWaiters(t *testing.T) {
	t.Parallel()

	budget := New(1, 0)
	require.NoError(t, budget.acquire(t.Context(), PriorityBackground))

	ctx := t.Context()
	done := make(chan error, 1)
	go func() { done <- budget.acquire(ctx, PriorityEditor) }()
	require.Eventually(t, func() bool { return budget.Stats().EditorWaits == 1 }, 5*time.Second, time.Millisecond)

	budget.release(PriorityBackground)
	require.NoError(t, <-done)
	assert.False(t, budget.tryAcquire(PriorityBackground))
	budget.release(PriorityEditor)
}

func TestPriorityTravelsInTheContext(t *testing.T) {
	t.Parallel()

	assert.Equal(t, PriorityBackground, priorityFrom(t.Context()))
	assert.Equal(t, PriorityEditor, priorityFrom(WithPriority(t.Context(), PriorityEditor)))
	assert.Equal(t, "editor", PriorityEditor.String())
	assert.Equal(t, "background", PriorityBackground.String())
}

func TestNilBudgetImposesNoBound(t *testing.T) {
	t.Parallel()

	var budget *Budget
	release, err := budget.AcquireSlot(t.Context())
	require.NoError(t, err)
	release()
	require.NoError(t, budget.acquire(t.Context(), PriorityEditor))
	assert.True(t, budget.tryAcquire(PriorityBackground))
	budget.release(PriorityBackground)
	assert.Zero(t, budget.Capacity())
	assert.Equal(t, Stats{}, budget.Stats())

	group, groupCtx := budget.NewGroup(t.Context())
	group.Go(groupCtx, func(context.Context) error { return nil })
	require.NoError(t, group.Wait())
}

func TestOverReleaseIsCountedNotApplied(t *testing.T) {
	t.Parallel()

	budget := New(2, 0)
	require.NoError(t, budget.acquire(t.Context(), PriorityBackground))
	budget.release(PriorityBackground)
	budget.release(PriorityBackground)

	stats := budget.Stats()
	assert.Equal(t, uint64(1), stats.OverReleases)
	assert.Zero(t, stats.InUse)
	assert.True(t, budget.tryAcquire(PriorityBackground))
	assert.True(t, budget.tryAcquire(PriorityBackground))
	assert.False(t, budget.tryAcquire(PriorityBackground), "an over-release never adds a slot")
}
