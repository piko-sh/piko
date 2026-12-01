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
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHeldSlotTravelsInTheContext(t *testing.T) {
	t.Parallel()

	budget := New(1, 0)
	other := New(1, 0)
	ctx := withHeldSlot(t.Context(), budget)
	assert.True(t, holdsSlot(ctx, budget))
	assert.False(t, holdsSlot(ctx, other))
	assert.False(t, holdsSlot(t.Context(), budget))
}

func TestAcquireSlotWithoutHeldSlotWaitsOnTheBudget(t *testing.T) {
	t.Parallel()

	budget := New(1, 0)
	release, err := budget.AcquireSlot(WithPriority(t.Context(), PriorityEditor))
	require.NoError(t, err)
	assert.Equal(t, 1, budget.Stats().InUse)
	assert.Equal(t, uint64(1), budget.Stats().EditorAcquired)
	release()
	release()
	assert.Equal(t, 0, budget.Stats().InUse)
}

func TestAcquireSlotUnderHeldSlotNeverWaitsOnTheBudget(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		budget := New(1, 0)
		probe := &concurrencyProbe{}
		group, groupCtx := budget.NewGroup(t.Context())
		group.Go(groupCtx, func(ctx context.Context) error {
			var checks sync.WaitGroup
			for range 8 {
				checks.Go(func() {
					release, err := budget.AcquireSlot(ctx)
					if !assert.NoError(t, err) {
						return
					}
					probe.enter()
					time.Sleep(50 * time.Microsecond)
					probe.leave()
					release()
				})
			}
			checks.Wait()
			return nil
		})
		require.NoError(t, group.Wait())
		assert.Equal(t, int64(1), probe.peak.Load())
		assert.Equal(t, 1, budget.Stats().PeakInUse)
		assert.Equal(t, uint64(8), budget.Stats().BorrowedRuns)
	})
}

func TestAcquireSlotUnderHeldSlotStopsWhenCancelled(t *testing.T) {
	t.Parallel()

	budget := New(1, 0)
	require.NoError(t, budget.acquire(t.Context(), PriorityBackground))
	defer budget.release(PriorityBackground)

	cause := errors.New("caller gave up")
	ctx, cancel := context.WithCancelCause(withHeldSlot(t.Context(), budget))
	release, err := budget.AcquireSlot(ctx)
	require.NoError(t, err)
	defer release()

	result := make(chan error, 1)
	go func() {
		_, waitErr := budget.AcquireSlot(ctx)
		result <- waitErr
	}()
	require.Eventually(t, func() bool { return budget.Stats().TryFailures >= 1 }, 5*time.Second, time.Millisecond)
	cancel(cause)
	require.ErrorIs(t, <-result, cause)

	_, err = budget.AcquireSlot(ctx)
	require.ErrorIs(t, err, cause)
}

func withHeldSlot(ctx context.Context, budget *Budget) context.Context {
	return context.WithValue(ctx, heldSlotKey{}, newHeldSlot(budget))
}
