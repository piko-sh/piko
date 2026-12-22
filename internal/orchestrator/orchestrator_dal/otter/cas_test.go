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

package otter

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
)

func TestPurgeTerminal_WalksPastPinnedTasks(t *testing.T) {
	t.Parallel()

	const (
		expiredCount = 3000
		batch        = 1000
	)
	store, err := NewOtterDAL(Config{Capacity: 2 * expiredCount})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, store.Close()) })

	ctx := t.Context()
	cutoff := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	oldest := cutoff.Add(-48 * time.Hour)
	require.NoError(t, store.CreateTask(ctx, terminalTask("pinned", "wf-pinned", oldest)))
	require.NoError(t, store.CreateWorkflowReceipt(ctx, "receipt-pinned", "wf-pinned", "node-1"))
	require.NoError(t, store.CreateTask(ctx, terminalTask("at-cutoff", "wf-at-cutoff", cutoff)))
	for index := range expiredCount {
		id := fmt.Sprintf("expired-%04d", index)
		require.NoError(t, store.CreateTask(ctx, terminalTask(id, "wf-"+id, oldest.Add(time.Duration(index+1)*time.Second))))
	}

	total := 0
	for {
		purged, err := store.PurgeTerminal(ctx, cutoff, batch)
		require.NoError(t, err)
		total += purged
		if purged < batch {
			break
		}
		assert.Equal(t, batch, purged, "each full batch purges exactly the limit")
	}

	assert.Equal(t, expiredCount, total, "every expired task is purged although the oldest is pinned")
	rows, err := store.GetTasksByID(ctx, []string{"pinned", "at-cutoff"})
	require.NoError(t, err)
	assert.Len(t, rows, 2, "the pinned task and the task written at the cutoff are kept")
}

func TestPurgeTerminal_FirstBatchIsFullDespitePinnedTask(t *testing.T) {
	t.Parallel()

	store, err := NewOtterDAL(Config{Capacity: 100})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, store.Close()) })

	ctx := t.Context()
	cutoff := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	oldest := cutoff.Add(-48 * time.Hour)
	require.NoError(t, store.CreateTask(ctx, terminalTask("pinned", "wf-pinned", oldest)))
	require.NoError(t, store.CreateWorkflowReceipt(ctx, "receipt-pinned", "wf-pinned", "node-1"))
	for index := range 5 {
		id := fmt.Sprintf("expired-%d", index)
		require.NoError(t, store.CreateTask(ctx, terminalTask(id, "wf-"+id, oldest.Add(time.Duration(index+1)*time.Second))))
	}

	purged, err := store.PurgeTerminal(ctx, cutoff, 3)
	require.NoError(t, err)
	assert.Equal(t, 3, purged)

	purged, err = store.PurgeTerminal(ctx, cutoff, 3)
	require.NoError(t, err)
	assert.Equal(t, 2, purged)
}

func TestPurgeTerminal_BoundsTheTasksLookedAtPerCall(t *testing.T) {
	t.Parallel()

	const (
		pinnedCount  = 50
		expiredCount = 5
		limit        = 2
	)
	store, err := NewOtterDAL(Config{Capacity: 1000})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, store.Close()) })

	ctx := t.Context()
	cutoff := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	oldest := cutoff.Add(-48 * time.Hour)
	for index := range pinnedCount {
		id := fmt.Sprintf("pinned-%03d", index)
		require.NoError(t, store.CreateTask(ctx, terminalTask(id, "wf-pinned", oldest.Add(time.Duration(index)*time.Second))))
	}
	require.NoError(t, store.CreateWorkflowReceipt(ctx, "receipt-pinned", "wf-pinned", "node-1"))
	for index := range expiredCount {
		id := fmt.Sprintf("expired-%d", index)
		require.NoError(t, store.CreateTask(ctx, terminalTask(id, "wf-"+id, oldest.Add(time.Hour+time.Duration(index)*time.Second))))
	}

	purged, err := store.PurgeTerminal(ctx, cutoff, limit)
	require.NoError(t, err)
	assert.Zero(t, purged, "the first call only looks at a bounded number of pinned tasks")

	total := 0
	for calls := 0; total < expiredCount; calls++ {
		require.Less(t, calls, pinnedCount, "each call carries on from where the previous one stopped")
		purged, err = store.PurgeTerminal(ctx, cutoff, limit)
		require.NoError(t, err)
		total += purged
	}
	assert.Equal(t, expiredCount, total, "later calls reach the expired tasks behind the pinned ones")

	purged, err = store.PurgeTerminal(ctx, cutoff, limit)
	require.NoError(t, err)
	assert.Zero(t, purged, "nothing is left to purge")
	rows, err := store.GetTasksByID(ctx, []string{"pinned-000", "pinned-049"})
	require.NoError(t, err)
	assert.Len(t, rows, 2, "pinned tasks are kept")
}

func TestPurgeTerminal_LimitAndContext(t *testing.T) {
	t.Parallel()

	t.Run("a non-positive limit purges nothing", func(t *testing.T) {
		t.Parallel()

		d := newTestDAL(t)
		require.NoError(t, d.CreateTask(t.Context(), terminalTask("old", "wf-old", time.Unix(0, 0))))
		purged, err := d.PurgeTerminal(t.Context(), time.Now(), 0)
		require.NoError(t, err)
		assert.Zero(t, purged)
	})

	t.Run("an ended context stops the purge", func(t *testing.T) {
		t.Parallel()

		d := newTestDAL(t)
		require.NoError(t, d.CreateTask(t.Context(), terminalTask("old", "wf-old", time.Unix(0, 0))))
		errStopped := errors.New("stopped for the test")
		ctx, cancel := context.WithCancelCause(t.Context())
		cancel(errStopped)
		purged, err := d.PurgeTerminal(ctx, time.Now(), 10)
		require.ErrorIs(t, err, errStopped)
		assert.Zero(t, purged)
	})

	t.Run("an index entry without a task is dropped", func(t *testing.T) {
		t.Parallel()

		d := newTestDAL(t)
		d.lockWrite()
		d.terminalIndex.Add("missing", time.Unix(0, 0))
		d.unlockWrite(t.Context())
		purged, err := d.PurgeTerminal(t.Context(), time.Now(), 10)
		require.NoError(t, err)
		assert.Zero(t, purged)
		d.lockWrite()
		assert.Zero(t, d.terminalIndex.Size())
		d.unlockWrite(t.Context())
	})
}

func terminalTask(id, workflowID string, updatedAt time.Time) *orchestrator_domain.Task {
	return &orchestrator_domain.Task{
		ID:         id,
		WorkflowID: workflowID,
		Executor:   "test-executor",
		Status:     orchestrator_domain.StatusComplete,
		ExecuteAt:  updatedAt,
		CreatedAt:  updatedAt,
		UpdatedAt:  updatedAt,
	}
}
