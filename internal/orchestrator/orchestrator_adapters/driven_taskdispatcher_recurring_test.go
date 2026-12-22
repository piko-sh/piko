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

package orchestrator_adapters

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/orchestrator/orchestrator_dal/otter"
	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
	clockpkg "piko.sh/piko/wdk/clock"
)

func TestMaintainStore_ClearsTerminalBacklogInOnePass(t *testing.T) {
	t.Parallel()

	const expiredCount = 3 * maintenanceBatch
	store, err := otter.NewOtterDAL(otter.Config{Capacity: 4 * maintenanceBatch})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, store.Close()) })

	ctx := t.Context()
	now := time.Now()
	expired := now.Add(-2 * terminalRetention)
	pinned := maintenanceTask("pinned", orchestrator_domain.StatusComplete, expired.Add(-time.Hour))
	require.NoError(t, store.CreateTask(ctx, pinned))
	require.NoError(t, store.CreateWorkflowReceipt(ctx, "receipt-pinned", pinned.WorkflowID, "node-1"))
	for index := range expiredCount {
		status := orchestrator_domain.StatusComplete
		if index%3 == 0 {
			status = orchestrator_domain.StatusFailed
		}
		require.NoError(t, store.CreateTask(ctx, maintenanceTask(fmt.Sprintf("expired-%d", index), status, expired)))
	}
	keep := []*orchestrator_domain.Task{
		pinned,
		maintenanceTask("recent", orchestrator_domain.StatusComplete, now.Add(-time.Minute)),
		maintenanceTask("active", orchestrator_domain.StatusProcessing, expired),
		maintenanceTask("scheduled", orchestrator_domain.StatusScheduled, expired),
	}
	for _, task := range keep {
		require.NoError(t, store.CreateTask(ctx, task))
	}

	d := newWatermillTaskDispatcher(newLifecycleTestConfig(), newMockEventBus(), store)
	d.maintainStore(ctx)

	purged, err := store.PurgeTerminal(ctx, now.Add(-terminalRetention), expiredCount)
	require.NoError(t, err)
	assert.Zero(t, purged, "one maintenance pass purges every expired terminal task")
	for _, task := range keep {
		rows, err := store.GetTasksByID(ctx, []string{task.ID})
		require.NoError(t, err)
		assert.Len(t, rows, 1, "task %s is kept", task.ID)
	}
}

func TestMaintainStore_RunsAtMostOncePerInterval(t *testing.T) {
	t.Parallel()

	clock := clockpkg.NewMockClock(time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC))
	store := &orchestrator_domain.MockTaskStore{
		PurgeTerminalFunc: func(context.Context, time.Time, int) (int, error) { return 0, nil },
	}
	d := newWatermillTaskDispatcher(newLifecycleTestConfig(), newMockEventBus(), store, withWatermillClock(clock))

	d.maintainStore(t.Context())
	d.maintainStore(t.Context())
	assert.Equal(t, int64(1), store.PurgeTerminalCallCount.Load(), "a second pass inside the interval is skipped")

	clock.Advance(maintenanceInterval)
	d.maintainStore(t.Context())
	assert.Equal(t, int64(2), store.PurgeTerminalCallCount.Load(), "a pass runs again once the interval has passed")
}

func TestMaintainStore_ReportsPurgeFailureAndUnsupportedStore(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		purgeErr error
		name     string
	}{
		{name: "store without purge support", purgeErr: orchestrator_domain.ErrStoreUnsupported},
		{name: "purge fails after a full batch", purgeErr: errors.New("purge failed")},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			calls := 0
			store := &orchestrator_domain.MockTaskStore{
				PurgeTerminalFunc: func(_ context.Context, _ time.Time, limit int) (int, error) {
					calls++
					if calls == 1 && !errors.Is(testCase.purgeErr, orchestrator_domain.ErrStoreUnsupported) {
						return limit, nil
					}
					return 0, testCase.purgeErr
				},
			}
			d := newWatermillTaskDispatcher(newLifecycleTestConfig(), newMockEventBus(), store)
			d.maintainStore(t.Context())
			assert.Equal(t, int64(calls), store.PurgeTerminalCallCount.Load())
		})
	}
}

func TestMaintainStore_SkipsWithoutTaskStore(t *testing.T) {
	t.Parallel()

	d := newWatermillTaskDispatcher(newLifecycleTestConfig(), newMockEventBus(), nil)
	d.maintainStore(t.Context())
	assert.Zero(t, d.lastMaintenance.Load())
}

func TestPurgeTerminal_StopsAtShortBatchErrorOrBatchCap(t *testing.T) {
	t.Parallel()

	errPurge := errors.New("purge failed")
	testCases := []struct {
		name      string
		results   []int
		failAt    int
		wantTotal int
		wantCalls int
		wantErr   bool
	}{
		{name: "short first batch", results: []int{12}, failAt: -1, wantTotal: 12, wantCalls: 1},
		{name: "full batches then short", results: []int{maintenanceBatch, maintenanceBatch, 3}, failAt: -1, wantTotal: 2*maintenanceBatch + 3, wantCalls: 3},
		{name: "error keeps earlier count", results: []int{maintenanceBatch, 5}, failAt: 1, wantTotal: maintenanceBatch + 5, wantCalls: 2, wantErr: true},
		{name: "always full stops at cap", results: nil, failAt: -1, wantTotal: maxPurgeBatches * maintenanceBatch, wantCalls: maxPurgeBatches},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			clock := clockpkg.NewMockClock(time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC))
			calls := 0
			store := &orchestrator_domain.MockTaskStore{
				PurgeTerminalFunc: func(_ context.Context, _ time.Time, limit int) (int, error) {
					assert.Equal(t, maintenanceBatch, limit)
					call := calls
					calls++
					purged := limit
					if call < len(testCase.results) {
						purged = testCase.results[call]
					}
					if call == testCase.failAt {
						return purged, errPurge
					}
					return purged, nil
				},
			}
			d := newWatermillTaskDispatcher(newLifecycleTestConfig(), newMockEventBus(), store, withWatermillClock(clock))
			total, err := d.purgeTerminal(t.Context(), clock.Now(), clock.Now().Add(time.Hour))
			if testCase.wantErr {
				require.ErrorIs(t, err, errPurge)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, testCase.wantTotal, total)
			assert.Equal(t, testCase.wantCalls, calls)
		})
	}
}

func TestPurgeTerminal_StopsWhenBudgetRunsOut(t *testing.T) {
	t.Parallel()

	clock := clockpkg.NewMockClock(time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC))
	store := &orchestrator_domain.MockTaskStore{
		PurgeTerminalFunc: func(_ context.Context, _ time.Time, limit int) (int, error) {
			clock.Advance(time.Minute)
			return limit, nil
		},
	}
	d := newWatermillTaskDispatcher(newLifecycleTestConfig(), newMockEventBus(), store, withWatermillClock(clock))

	total, err := d.purgeTerminal(t.Context(), clock.Now(), clock.Now().Add(3*time.Minute))

	require.ErrorIs(t, err, errMaintenanceTimeout)
	assert.Equal(t, 3*maintenanceBatch, total, "the count purged before the budget ran out is kept")
	assert.Equal(t, int64(3), store.PurgeTerminalCallCount.Load())
}

func TestPurgeTerminal_StopsWhenContextEnds(t *testing.T) {
	t.Parallel()

	errStopped := errors.New("stopped for the test")
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	clock := clockpkg.NewMockClock(time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC))
	store := &orchestrator_domain.MockTaskStore{
		PurgeTerminalFunc: func(_ context.Context, _ time.Time, limit int) (int, error) {
			cancel(errStopped)
			return limit, nil
		},
	}
	d := newWatermillTaskDispatcher(newLifecycleTestConfig(), newMockEventBus(), store, withWatermillClock(clock))

	total, err := d.purgeTerminal(ctx, clock.Now(), clock.Now().Add(time.Hour))

	require.ErrorIs(t, err, errStopped)
	assert.Equal(t, maintenanceBatch, total)
	assert.Equal(t, int64(1), store.PurgeTerminalCallCount.Load())
}

func TestSweepOnce_SlowPurgeDoesNotStarveSweep(t *testing.T) {
	t.Parallel()

	clock := clockpkg.NewMockClock(time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC))
	var calls []string
	store := &orchestrator_domain.MockTaskStore{
		DispatchablePageFunc: func(ctx context.Context, _ orchestrator_domain.DispatchQuery) ([]*orchestrator_domain.Task, error) {
			calls = append(calls, "sweep")
			assert.NoError(t, ctx.Err(), "the sweep runs with time left in its budget")
			return nil, nil
		},
		ListExpiredNodesFunc: func(ctx context.Context, _ time.Time, _ int) ([]string, error) {
			calls = append(calls, "leases")
			assert.NoError(t, ctx.Err(), "lease removal runs before the purge")
			return nil, nil
		},
		PurgeTerminalFunc: func(_ context.Context, _ time.Time, limit int) (int, error) {
			calls = append(calls, "purge")
			clock.Advance(time.Minute)
			return limit, nil
		},
	}
	config := newLifecycleTestConfig()
	config.Transport = orchestrator_domain.TransportBus
	config.MaintenancePassTimeout = 5 * time.Minute
	d := newWatermillTaskDispatcher(config, newMockEventBus(), store, withWatermillClock(clock))
	d.runCtx = t.Context()

	d.sweepOnce(orchestrator_domain.SweepRequest{
		Through:          clock.Now(),
		LastActiveBefore: time.Time{},
		DeadBefore:       time.Time{},
		Redispatch:       nil,
		Exclude:          nil,
		After:            orchestrator_domain.SweepCursor{},
		Budget:           0,
	})

	assert.Equal(t, []string{"sweep", "leases", "purge", "purge", "purge", "purge", "purge"}, calls,
		"the sweep runs first and the purge stops when its own budget runs out")
}

func TestRemoveExpiredNodes(t *testing.T) {
	t.Parallel()

	t.Run("deregisters every lapsed lease and carries on after a failure", func(t *testing.T) {
		t.Parallel()

		var removed []string
		store := &orchestrator_domain.MockTaskStore{
			ListExpiredNodesFunc: func(context.Context, time.Time, int) ([]string, error) {
				return []string{"node-a", "node-b"}, nil
			},
			DeregisterNodeFunc: func(_ context.Context, instance string) error {
				removed = append(removed, instance)
				if instance == "node-a" {
					return errors.New("deregister failed")
				}
				return nil
			},
		}
		d := newWatermillTaskDispatcher(newLifecycleTestConfig(), newMockEventBus(), store)
		d.removeExpiredNodes(t.Context(), time.Now())
		assert.Equal(t, []string{"node-a", "node-b"}, removed)
	})

	t.Run("stops when the context ends", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithCancelCause(t.Context())
		defer cancel(nil)
		var removed []string
		store := &orchestrator_domain.MockTaskStore{
			ListExpiredNodesFunc: func(context.Context, time.Time, int) ([]string, error) {
				return []string{"node-a", "node-b"}, nil
			},
			DeregisterNodeFunc: func(_ context.Context, instance string) error {
				removed = append(removed, instance)
				cancel(errors.New("stopped for the test"))
				return nil
			},
		}
		d := newWatermillTaskDispatcher(newLifecycleTestConfig(), newMockEventBus(), store)
		d.removeExpiredNodes(ctx, time.Now())
		assert.Equal(t, []string{"node-a"}, removed)
	})

	t.Run("logs a listing failure", func(t *testing.T) {
		t.Parallel()

		store := &orchestrator_domain.MockTaskStore{
			ListExpiredNodesFunc: func(context.Context, time.Time, int) ([]string, error) {
				return nil, errors.New("list failed")
			},
		}
		d := newWatermillTaskDispatcher(newLifecycleTestConfig(), newMockEventBus(), store)
		d.removeExpiredNodes(t.Context(), time.Now())
		assert.Zero(t, store.DeregisterNodeCallCount.Load())
	})
}

func maintenanceTask(id string, status orchestrator_domain.TaskStatus, updatedAt time.Time) *orchestrator_domain.Task {
	return &orchestrator_domain.Task{
		ID:         id,
		WorkflowID: "wf-" + id,
		Executor:   "test-executor",
		Status:     status,
		CreatedAt:  updatedAt,
		ExecuteAt:  updatedAt,
		UpdatedAt:  updatedAt,
	}
}

func TestIDSet_AddsRemovesAndReleasesMembers(t *testing.T) {
	t.Parallel()

	var set idSet
	assert.False(t, set.contains("first"), "an empty set holds nothing")

	set.add("first")
	assert.True(t, set.contains("first"))

	set.remove("first")
	assert.False(t, set.contains("first"))

	set.add("second")
	set.release()
	assert.False(t, set.contains("second"), "a released set is empty")
	assert.Nil(t, set.ids, "a released set frees its map")
}

func TestIDSet_AddWithinRefusesMembersBeyondTheLimit(t *testing.T) {
	t.Parallel()

	var set idSet
	assert.True(t, set.addWithin("first", 2))
	assert.True(t, set.addWithin("second", 2))
	assert.False(t, set.addWithin("third", 2), "a full set refuses a new member")
	assert.False(t, set.contains("third"))
}

func TestIDSet_AddDoesNotAllocateOnceGrown(t *testing.T) {
	var set idSet
	set.add("task-id")
	set.remove("task-id")

	allocations := testing.AllocsPerRun(100, func() {
		set.add("task-id")
		set.remove("task-id")
	})
	assert.Zero(t, allocations, "tracking a dispatch must not allocate in the steady state")
}

func TestTrackNewDispatch_RemembersOnlyTasksDueInTheSecondOfStart(t *testing.T) {
	t.Parallel()

	clock := clockpkg.NewMockClock(time.Date(2026, 1, 1, 12, 0, 0, 400_000_000, time.UTC))
	d := newWatermillTaskDispatcher(newLifecycleTestConfig(), newMockEventBus(), &orchestrator_domain.MockTaskStore{},
		withWatermillClock(clock))
	startedAt := d.beginStartupSweep()

	sameSecond := trackingTask("same-second", startedAt.Add(100*time.Millisecond))
	later := trackingTask("later", startedAt.Add(time.Second))
	require.True(t, d.trackNewDispatch(sameSecond))
	require.True(t, d.trackNewDispatch(later))

	assert.True(t, d.isDispatching(sameSecond.ID))
	assert.True(t, d.startupSweep.remembered.contains(sameSecond.ID), "a task due in the second of Start is remembered")
	assert.False(t, d.startupSweep.remembered.contains(later.ID), "a task due later is never read by the startup sweep")

	d.untrackDispatch(sameSecond.ID)
	d.untrackDispatch(later.ID)
	assert.False(t, d.isDispatching(sameSecond.ID))
	assert.True(t, d.skipInStartupSweep(sameSecond.ID), "the startup sweep skips a remembered task")
	assert.False(t, d.skipInStartupSweep("lost"), "a task written before Start is swept")

	d.finishStartupSweep()
	assert.Nil(t, d.startupSweep.remembered.ids, "the remembered tasks are forgotten once the sweep ends")
	assert.True(t, d.startupSwept.Load())

	afterwards := trackingTask("afterwards", startedAt)
	require.True(t, d.trackNewDispatch(afterwards))
	assert.False(t, d.startupSweep.remembered.contains(afterwards.ID), "nothing is remembered once the sweep ends")
}

func TestTrackNewDispatch_StopsRememberingAtTheLimit(t *testing.T) {
	t.Parallel()

	config := newLifecycleTestConfig()
	config.MaxStartupSweepTracked = 1
	clock := clockpkg.NewMockClock(time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC))
	d := newWatermillTaskDispatcher(config, newMockEventBus(), &orchestrator_domain.MockTaskStore{}, withWatermillClock(clock))
	d.runCtx = t.Context()
	startedAt := d.beginStartupSweep()

	first := trackingTask("first", startedAt)
	second := trackingTask("second", startedAt.Add(time.Millisecond))
	require.True(t, d.trackNewDispatch(first))
	require.True(t, d.trackNewDispatch(second))
	d.untrackDispatch(first.ID)
	d.untrackDispatch(second.ID)

	assert.True(t, d.startupSweep.remembered.contains(first.ID))
	assert.False(t, d.startupSweep.remembered.contains(second.ID), "the set holds no more than its limit")
	assert.True(t, d.startupSweep.overflowed.Load())

	d.finishStartupSweep()
	assert.Nil(t, d.startupSweep.remembered.ids)
}

func TestRunSweepLoop_PanicInTheStartupSweepStillEndsIt(t *testing.T) {
	t.Parallel()

	store := &orchestrator_domain.MockTaskStore{
		DispatchablePageFunc: func(context.Context, orchestrator_domain.DispatchQuery) ([]*orchestrator_domain.Task, error) {
			panic("store failure")
		},
	}
	d := newWatermillTaskDispatcher(newLifecycleTestConfig(), newMockEventBus(), store)
	d.runCtx = t.Context()
	startedAt := d.beginStartupSweep()
	task := trackingTask("during", startedAt)
	require.True(t, d.trackNewDispatch(task))
	d.untrackDispatch(task.ID)

	assert.NotPanics(t, func() { d.runSweepLoop(nil, startedAt) })

	assert.False(t, d.startupSweep.running.Load(), "the startup sweep is marked as over")
	assert.Nil(t, d.startupSweep.remembered.ids, "the remembered tasks are forgotten")
	assert.True(t, d.startupSwept.Load())

	next := trackingTask("next", startedAt)
	require.True(t, d.trackNewDispatch(next))
	assert.Nil(t, d.startupSweep.remembered.ids, "later dispatches are not remembered")
}

func trackingTask(id string, executeAt time.Time) *orchestrator_domain.Task {
	task := orchestrator_domain.NewTask("work", nil)
	task.ID = id
	task.CreatedAt = executeAt
	task.ExecuteAt = executeAt
	return task
}
