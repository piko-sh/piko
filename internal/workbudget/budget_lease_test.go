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

func TestWaitWithoutSlotHandsTheSlotBackWhileWaiting(t *testing.T) {
	t.Parallel()

	budget := New(1, 0)
	group, groupCtx := budget.NewGroup(t.Context())
	var inUseWhileWaiting, inUseAfter int
	group.Go(groupCtx, func(taskCtx context.Context) error {
		err := WaitWithoutSlot(taskCtx, func() error {
			inUseWhileWaiting = budget.Stats().InUse
			return nil
		})
		inUseAfter = budget.Stats().InUse
		return err
	})
	require.NoError(t, group.Wait())

	assert.Zero(t, inUseWhileWaiting)
	assert.Equal(t, 1, inUseAfter)
	assert.Zero(t, budget.Stats().InUse)
	assert.Zero(t, budget.Stats().OverReleases)
}

func TestWaitWithoutSlotLetsAnotherTaskRunOnTheSlot(t *testing.T) {
	t.Parallel()

	budget := New(1, 0)
	group, groupCtx := budget.NewGroup(t.Context())
	otherRan := make(chan struct{})
	runWithDeadline(t, 10*time.Second, func() {
		group.Go(groupCtx, func(taskCtx context.Context) error {
			return WaitWithoutSlot(taskCtx, func() error {
				<-otherRan
				return nil
			})
		})
		group.Go(groupCtx, func(context.Context) error {
			close(otherRan)
			return nil
		})
		require.NoError(t, group.Wait())
	})
	assert.Zero(t, budget.Stats().InUse)
	assert.Zero(t, budget.Stats().OverReleases)
}

func TestWaitWithoutSlotReturnsTheWaitError(t *testing.T) {
	t.Parallel()

	budget := New(1, 0)
	group, groupCtx := budget.NewGroup(t.Context())
	waitFailure := errors.New("lock unavailable")
	group.Go(groupCtx, func(taskCtx context.Context) error {
		return WaitWithoutSlot(taskCtx, func() error { return waitFailure })
	})

	require.ErrorIs(t, group.Wait(), waitFailure)
	assert.Zero(t, budget.Stats().InUse)
	assert.Zero(t, budget.Stats().OverReleases)
}

func TestWaitWithoutSlotHoldsNoSlotWhenTheGroupEndsWhileWaiting(t *testing.T) {
	t.Parallel()

	budget := New(1, 0)
	parent, cancel := context.WithCancelCause(t.Context())
	group, groupCtx := budget.NewGroup(parent)
	stopped := errors.New("build abandoned")
	var waitErr error
	group.Go(groupCtx, func(taskCtx context.Context) error {
		waitErr = WaitWithoutSlot(taskCtx, func() error {
			cancel(stopped)
			return nil
		})
		return nil
	})

	require.NoError(t, group.Wait())
	require.ErrorIs(t, waitErr, stopped)
	assert.Zero(t, budget.Stats().InUse)
	assert.Zero(t, budget.Stats().OverReleases)
}

func TestWaitWithoutSlotRunsTheWaitUnderAContextWithoutALease(t *testing.T) {
	t.Parallel()

	budget := New(1, 0)
	release, err := budget.AcquireSlot(t.Context())
	require.NoError(t, err)
	defer release()

	ran := false
	require.NoError(t, WaitWithoutSlot(withHeldSlot(t.Context(), budget), func() error {
		ran = true
		return nil
	}))
	assert.True(t, ran)
	assert.Equal(t, 1, budget.Stats().InUse)

	require.NoError(t, WaitWithoutSlot(t.Context(), func() error { return nil }))
}

func TestWaitWithoutSlotUnderANilBudgetGroupRunsTheWait(t *testing.T) {
	t.Parallel()

	var budget *Budget
	group, groupCtx := budget.NewGroup(t.Context())
	group.Go(groupCtx, func(taskCtx context.Context) error {
		return WaitWithoutSlot(taskCtx, func() error { return nil })
	})
	require.NoError(t, group.Wait())
}
