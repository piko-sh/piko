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
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type concurrencyProbe struct {
	running atomic.Int64
	peak    atomic.Int64
}

func (p *concurrencyProbe) enter() {
	current := p.running.Add(1)
	for {
		previous := p.peak.Load()
		if current <= previous || p.peak.CompareAndSwap(previous, current) {
			return
		}
	}
}

func (p *concurrencyProbe) leave() {
	p.running.Add(-1)
}

func runWithDeadline(t *testing.T, deadline time.Duration, work func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		work()
	}()
	select {
	case <-done:
	case <-time.After(deadline):
		require.FailNow(t, "work did not finish before the deadline; possible deadlock")
	}
}

func TestGroupRunsEveryTask(t *testing.T) {
	t.Parallel()

	budget := New(3, 0)
	group, groupCtx := budget.NewGroup(t.Context())
	var count atomic.Int64
	for range 40 {
		group.Go(groupCtx, func(context.Context) error {
			count.Add(1)
			return nil
		})
	}
	require.NoError(t, group.Wait())
	assert.Equal(t, int64(40), count.Load())
	assert.Equal(t, 0, budget.Stats().InUse)
}

func TestGroupFirstErrorCancelsAndIsReturned(t *testing.T) {
	t.Parallel()

	budget := New(2, 0)
	boom := errors.New("provider failed")
	group, groupCtx := budget.NewGroup(t.Context())
	started := make(chan struct{})
	group.Go(groupCtx, func(ctx context.Context) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	})
	<-started
	group.Go(groupCtx, func(context.Context) error { return boom })
	require.ErrorIs(t, group.Wait(), boom)

	var ranAfterFailure atomic.Bool
	group.Go(groupCtx, func(context.Context) error {
		ranAfterFailure.Store(true)
		return nil
	})
	assert.False(t, ranAfterFailure.Load(), "tasks are skipped once the group is cancelled")
}

func TestGroupRecoversPanics(t *testing.T) {
	t.Parallel()

	group, groupCtx := New(1, 0).NewGroup(t.Context())
	group.Go(groupCtx, func(context.Context) error { panic("bad template") })
	err := group.Wait()
	require.ErrorIs(t, err, errTaskPanicked)
	assert.Contains(t, err.Error(), "bad template")
	assert.NotContains(t, err.Error(), "goroutine ", "the stack is logged, never put in the error")
}

func TestGroupHonoursParentCancellation(t *testing.T) {
	t.Parallel()

	cause := errors.New("caller gave up")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(cause)
	group, groupCtx := New(1, 0).NewGroup(ctx)
	var ran atomic.Bool
	group.Go(groupCtx, func(context.Context) error {
		ran.Store(true)
		return nil
	})
	require.ErrorIs(t, group.Wait(), cause)
	assert.False(t, ran.Load())
}

func TestGroupBlockedOnBudgetStopsWhenCancelled(t *testing.T) {
	t.Parallel()

	budget := New(1, 0)
	require.NoError(t, budget.acquire(t.Context(), PriorityBackground))
	defer budget.release(PriorityBackground)

	cause := errors.New("caller gave up")
	ctx, cancel := context.WithCancelCause(t.Context())
	group, groupCtx := budget.NewGroup(ctx)
	go func() {
		require.Eventually(t, func() bool { return budget.Stats().BackgroundWaits == 1 }, 5*time.Second, time.Millisecond)
		cancel(cause)
	}()
	runWithDeadline(t, 10*time.Second, func() {
		group.Go(groupCtx, func(context.Context) error { return nil })
	})
	require.ErrorIs(t, group.Wait(), cause)
}

func TestNilBudgetGroupBehavesLikeALimitedErrgroup(t *testing.T) {
	t.Parallel()

	var budget *Budget
	synctest.Test(t, func(t *testing.T) {
		group, groupCtx := budget.NewGroup(t.Context())
		probe := &concurrencyProbe{}
		for range 64 {
			group.Go(groupCtx, func(context.Context) error {
				probe.enter()
				defer probe.leave()
				time.Sleep(time.Microsecond)
				return nil
			})
		}
		require.NoError(t, group.Wait())
		assert.LessOrEqual(t, probe.peak.Load(), int64(DefaultCapacity()))
	})

	failing, failingCtx := budget.NewGroup(t.Context())
	boom := errors.New("boom")
	failing.Go(failingCtx, func(context.Context) error { return boom })
	require.ErrorIs(t, failing.Wait(), boom)
}

func TestPeakWorkersStayWithinCapacityWithEditorOverlappingBackground(t *testing.T) {
	t.Parallel()

	const capacity = 3
	synctest.Test(t, func(t *testing.T) {
		budget := New(capacity, DefaultEditorReserve(capacity))
		probe := &concurrencyProbe{}
		work := func(context.Context) error {
			probe.enter()
			defer probe.leave()
			time.Sleep(50 * time.Microsecond)
			return nil
		}

		var analyses sync.WaitGroup
		for _, priority := range []Priority{PriorityBackground, PriorityEditor, PriorityBackground} {
			analyses.Go(func() {
				group, groupCtx := budget.NewGroup(WithPriority(t.Context(), priority))
				for range 60 {
					group.Go(groupCtx, work)
				}
				assert.NoError(t, group.Wait())
			})
		}
		analyses.Wait()

		assert.LessOrEqual(t, probe.peak.Load(), int64(capacity))
		stats := budget.Stats()
		assert.LessOrEqual(t, stats.PeakInUse, capacity)
		assert.Equal(t, uint64(60), stats.EditorAcquired)
		assert.Equal(t, uint64(120), stats.BackgroundAcquired)
		assert.Equal(t, 0, stats.InUse)
	})
}

func TestEditorTaskStartsWithinOneBackgroundTaskUnderSaturation(t *testing.T) {
	t.Parallel()

	budget := New(2, 0)
	background, backgroundCtx := budget.NewGroup(t.Context())
	firstGate := make(chan struct{})
	secondGate := make(chan struct{})
	starts := make(chan string, 16)
	for _, gate := range []chan struct{}{firstGate, secondGate} {
		background.Go(backgroundCtx, func(context.Context) error {
			starts <- "background-running"
			<-gate
			return nil
		})
	}
	<-starts
	<-starts

	queuedBackground := make(chan struct{})
	go func() {
		defer close(queuedBackground)
		for range 4 {
			background.Go(backgroundCtx, func(context.Context) error {
				starts <- "background-queued"
				return nil
			})
		}
	}()
	require.Eventually(t, func() bool { return budget.Stats().BackgroundWaits >= 1 }, 5*time.Second, time.Millisecond)

	editorDone := make(chan error, 1)
	go func() {
		editor, editorCtx := budget.NewGroup(WithPriority(t.Context(), PriorityEditor))
		editor.Go(editorCtx, func(context.Context) error {
			starts <- "editor"
			return nil
		})
		editorDone <- editor.Wait()
	}()
	require.Eventually(t, func() bool { return budget.Stats().EditorWaits == 1 }, 5*time.Second, time.Millisecond)

	close(firstGate)
	assert.Equal(t, "editor", <-starts, "the first slot freed by background work goes to the waiting editor task")
	require.NoError(t, <-editorDone)

	close(secondGate)
	<-queuedBackground
	require.NoError(t, background.Wait())
}

func TestNestedGroupsThreeDeepAtCapacityOneDoNotDeadlock(t *testing.T) {
	t.Parallel()

	budget := New(1, 0)
	leaves := &concurrencyProbe{}
	var leafCount atomic.Int64
	runWithDeadline(t, 20*time.Second, func() {
		outer, outerCtx := budget.NewGroup(t.Context())
		for range 2 {
			outer.Go(outerCtx, func(ctx context.Context) error {
				middle, middleCtx := budget.NewGroup(ctx)
				for range 3 {
					middle.Go(middleCtx, func(ctx context.Context) error {
						inner, innerCtx := budget.NewGroup(ctx)
						for range 3 {
							inner.Go(innerCtx, func(context.Context) error {
								leaves.enter()
								defer leaves.leave()
								leafCount.Add(1)
								return nil
							})
						}
						return inner.Wait()
					})
				}
				return middle.Wait()
			})
		}
		assert.NoError(t, outer.Wait())
	})

	assert.Equal(t, int64(18), leafCount.Load())
	assert.Equal(t, int64(1), leaves.peak.Load())
	stats := budget.Stats()
	assert.Equal(t, 1, stats.PeakInUse)
	assert.Equal(t, 0, stats.InUse)
	assert.Positive(t, stats.BorrowedRuns)
}

func TestNestedGroupsUseFreeSlotsWithoutWaiting(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		budget := New(4, 0)
		probe := &concurrencyProbe{}
		outer, outerCtx := budget.NewGroup(t.Context())
		for range 2 {
			outer.Go(outerCtx, func(ctx context.Context) error {
				nested, nestedCtx := budget.NewGroup(ctx)
				for range 20 {
					nested.Go(nestedCtx, func(context.Context) error {
						probe.enter()
						defer probe.leave()
						time.Sleep(100 * time.Microsecond)
						return nil
					})
				}
				return nested.Wait()
			})
		}
		require.NoError(t, outer.Wait())
		assert.LessOrEqual(t, probe.peak.Load(), int64(4))
		assert.LessOrEqual(t, budget.Stats().PeakInUse, 4)
	})
}
