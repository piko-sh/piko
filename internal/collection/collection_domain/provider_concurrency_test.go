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

package collection_domain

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
	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/workbudget"
)

type concurrencySafeTestProvider struct {
	*MockCollectionProvider
}

func (concurrencySafeTestProvider) ConcurrencySafe() bool {
	return true
}

func expandConcurrently(t *testing.T, service CollectionService, providerName string, calls int) []error {
	t.Helper()
	errs := make([]error, calls)
	var callers sync.WaitGroup
	for index := range calls {
		callers.Go(func() {
			_, errs[index] = service.ProcessCollectionDirective(t.Context(), &collection_dto.CollectionDirectiveInfo{
				ProviderName:   providerName,
				CollectionName: "blog",
				LayoutPath:     "/pages/blog/{slug}.pk",
			})
		})
	}
	callers.Wait()
	return errs
}

func TestProcessCollectionDirectiveSerialisesUndeclaredProviders(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		var running, peak atomic.Int64
		provider := &MockCollectionProvider{
			NameFunc: func() string { return "unsafe" },
			TypeFunc: func() ProviderType { return ProviderTypeStatic },
			FetchStaticContentFunc: func(context.Context, string, collection_dto.ContentSource) ([]collection_dto.ContentItem, error) {
				current := running.Add(1)
				defer running.Add(-1)
				for {
					previous := peak.Load()
					if current <= previous || peak.CompareAndSwap(previous, current) {
						break
					}
				}
				time.Sleep(200 * time.Microsecond)
				return nil, nil
			},
		}
		registry := newTestProviderRegistry()
		require.NoError(t, registry.Register(provider))
		service := NewCollectionService(t.Context(), registry)

		for _, err := range expandConcurrently(t, service, "unsafe", 8) {
			require.NoError(t, err)
		}
		assert.Equal(t, int64(1), peak.Load())
	})
}

func TestProcessCollectionDirectiveRunsDeclaredProvidersConcurrently(t *testing.T) {
	t.Parallel()

	const calls = 4
	var arrived atomic.Int64
	allArrived := make(chan struct{})
	provider := concurrencySafeTestProvider{MockCollectionProvider: &MockCollectionProvider{
		NameFunc: func() string { return "safe" },
		TypeFunc: func() ProviderType { return ProviderTypeStatic },
		FetchStaticContentFunc: func(context.Context, string, collection_dto.ContentSource) ([]collection_dto.ContentItem, error) {
			if arrived.Add(1) == calls {
				close(allArrived)
			}
			select {
			case <-allArrived:
				return nil, nil
			case <-time.After(10 * time.Second):
				return nil, errors.New("calls to a concurrency-safe provider were serialised")
			}
		},
	}}
	registry := newTestProviderRegistry()
	require.NoError(t, registry.Register(provider))
	service := NewCollectionService(t.Context(), registry)

	for _, err := range expandConcurrently(t, service, "safe", calls) {
		require.NoError(t, err)
	}
}

func TestProviderLocksShareOneLockPerName(t *testing.T) {
	t.Parallel()

	locks := &providerLocks{mu: sync.Mutex{}, locks: nil}
	markdown := locks.lockFor("markdown")
	assert.True(t, markdown == locks.lockFor("markdown"))
	assert.False(t, markdown == locks.lockFor("cms"))
}

func TestProcessCollectionDirectiveStopsWaitingForABusyProviderWhenCancelled(t *testing.T) {
	t.Parallel()

	entered := make(chan struct{})
	markEntered := sync.OnceFunc(func() { close(entered) })
	release := make(chan struct{})
	provider := &MockCollectionProvider{
		NameFunc: func() string { return "busy" },
		TypeFunc: func() ProviderType { return ProviderTypeStatic },
		FetchStaticContentFunc: func(context.Context, string, collection_dto.ContentSource) ([]collection_dto.ContentItem, error) {
			markEntered()
			<-release
			return nil, nil
		},
	}
	registry := newTestProviderRegistry()
	require.NoError(t, registry.Register(provider))
	service := NewCollectionService(t.Context(), registry)
	directive := &collection_dto.CollectionDirectiveInfo{ProviderName: "busy", CollectionName: "blog", LayoutPath: "/pages/blog/{slug}.pk"}

	firstDone := make(chan error, 1)
	go func() {
		_, err := service.ProcessCollectionDirective(t.Context(), directive)
		firstDone <- err
	}()
	<-entered

	cancelledCtx, cancel := context.WithCancelCause(t.Context())
	stopped := errors.New("build abandoned")
	cancel(stopped)
	secondDone := make(chan error, 1)
	go func() {
		_, err := service.ProcessCollectionDirective(cancelledCtx, directive)
		secondDone <- err
	}()

	select {
	case err := <-secondDone:
		require.ErrorIs(t, err, stopped)
	case <-time.After(10 * time.Second):
		assert.Fail(t, "a cancelled caller kept waiting for the busy provider")
	}

	close(release)
	require.NoError(t, <-firstDone)
	if t.Failed() {
		<-secondDone
	}
}

func TestProcessCollectionDirectiveWaiterDoesNotHoldAWorkBudgetSlot(t *testing.T) {
	t.Parallel()

	entered := make(chan struct{})
	markEntered := sync.OnceFunc(func() { close(entered) })
	release := make(chan struct{})
	provider := &MockCollectionProvider{
		NameFunc: func() string { return "busy" },
		TypeFunc: func() ProviderType { return ProviderTypeStatic },
		FetchStaticContentFunc: func(context.Context, string, collection_dto.ContentSource) ([]collection_dto.ContentItem, error) {
			markEntered()
			<-release
			return nil, nil
		},
	}
	registry := newTestProviderRegistry()
	require.NoError(t, registry.Register(provider))
	service := NewCollectionService(t.Context(), registry)
	directive := &collection_dto.CollectionDirectiveInfo{ProviderName: "busy", CollectionName: "blog", LayoutPath: "/pages/blog/{slug}.pk"}

	budget := workbudget.New(2, 0)
	group, groupCtx := budget.NewGroup(t.Context())
	group.Go(groupCtx, func(taskCtx context.Context) error {
		_, err := service.ProcessCollectionDirective(taskCtx, directive)
		return err
	})
	<-entered
	group.Go(groupCtx, func(taskCtx context.Context) error {
		_, err := service.ProcessCollectionDirective(taskCtx, directive)
		return err
	})

	assert.Eventually(t, func() bool { return budget.Stats().InUse == 1 }, 5*time.Second, time.Millisecond,
		"a caller waiting for a busy provider kept its work budget slot")

	close(release)
	require.NoError(t, group.Wait())
	assert.Zero(t, budget.Stats().InUse)
	assert.Zero(t, budget.Stats().OverReleases)
}
