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

package bootstrap

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/coordinator/coordinator_domain"
)

type countingBuildCache struct {
	coordinator_domain.BuildResultCachePort
	clears atomic.Int64
}

func (c *countingBuildCache) Clear(context.Context) error {
	c.clears.Add(1)
	return nil
}

func TestResetInterpretedServices_ShutsDownTheCoordinatorAndClearsTier2(t *testing.T) {
	t.Parallel()

	container := NewContainer()
	coordinator := &coordinator_domain.MockCoordinatorService{}
	buildCache := &countingBuildCache{}
	container.coordinatorService = coordinator
	container.coordinatorBuildCache = buildCache
	container.coordinatorErr = errors.New("first build failed")
	container.annotatorErr = errors.New("annotator failed")

	container.ResetInterpretedServices(t.Context())

	assert.Equal(t, int64(1), coordinator.ShutdownCallCount.Load())
	assert.Equal(t, int64(1), buildCache.clears.Load(), "Tier 2 is cleared")
	assert.Nil(t, container.coordinatorService)
	assert.NoError(t, container.coordinatorErr, "an earlier failure is not inherited")
	assert.NoError(t, container.annotatorErr)
}

func TestResetInterpretedServices_LeavesAnOverrideCoordinatorRunning(t *testing.T) {
	t.Parallel()

	container := NewContainer()
	override := &coordinator_domain.MockCoordinatorService{}
	container.coordinatorServiceOverride = override
	container.coordinatorService = override

	container.ResetInterpretedServices(t.Context())

	assert.Zero(t, override.ShutdownCallCount.Load(), "the caller owns an override")
	service, err := container.GetCoordinatorService()
	require.NoError(t, err)
	assert.Same(t, override, service, "the guard is re-armed and serves the override again")
}

func TestResetInterpretedServices_ClosesTheDaemonsResourcesNewestFirst(t *testing.T) {
	t.Parallel()

	container := NewContainer()
	var order []string
	container.registerResettableCloser("first", func(context.Context) error {
		order = append(order, "first")
		return nil
	})
	container.registerResettableCloser("second", func(context.Context) error {
		order = append(order, "second")
		return errors.New("close failed")
	})

	container.ResetInterpretedServices(t.Context())

	assert.Equal(t, []string{"second", "first"}, order, "a failure does not stop the others closing")
	assert.Empty(t, container.resettableClosers)
	require.NoError(t, container.closeResettableResources(t.Context()), "nothing is closed twice")
	assert.Len(t, order, 2)
}

func TestCloseResettableResources_JoinsFailures(t *testing.T) {
	t.Parallel()

	container := NewContainer()
	closeErr := errors.New("close failed")
	container.registerResettableCloser("broken", func(context.Context) error { return closeErr })

	err := container.closeResettableResources(t.Context())

	require.ErrorIs(t, err, closeErr)
	assert.Contains(t, err.Error(), "broken")
}

func TestResetInterpretedServices_RacesTheExitHookSafely(t *testing.T) {
	t.Parallel()

	container := NewContainer()
	coordinator := &coordinator_domain.MockCoordinatorService{}
	container.coordinatorService = coordinator

	var group sync.WaitGroup
	group.Go(func() { container.ResetInterpretedServices(t.Context()) })
	group.Go(func() {
		if service := container.takeCoordinatorService(); service != nil {
			service.Shutdown(t.Context())
		}
	})
	group.Wait()

	assert.Equal(t, int64(1), coordinator.ShutdownCallCount.Load(), "exactly one of them shuts the coordinator down")
}
