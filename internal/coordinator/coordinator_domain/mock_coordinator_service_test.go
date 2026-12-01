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

package coordinator_domain

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
)

func TestMockCoordinatorService_Subscribe(t *testing.T) {
	t.Parallel()

	t.Run("nil SubscribeFunc returns zero values", func(t *testing.T) {
		t.Parallel()

		m := &MockCoordinatorService{}
		notificationChannel, unsub := m.Subscribe("watcher")

		require.NotNil(t, notificationChannel, "channel must not be nil even when SubscribeFunc is nil")
		require.NotNil(t, unsub, "unsubscribe function must not be nil")

		_, open := <-notificationChannel
		assert.False(t, open, "default channel should be closed")

		assert.NotPanics(t, func() { unsub() })

		assert.Equal(t, int64(1), m.SubscribeCallCount.Load())
	})

	t.Run("delegates to SubscribeFunc", func(t *testing.T) {
		t.Parallel()

		expected := make(chan BuildNotification, 1)
		var calledWith string

		m := &MockCoordinatorService{
			SubscribeFunc: func(name string) (<-chan BuildNotification, UnsubscribeFunc) {
				calledWith = name
				return expected, func() {}
			},
		}

		notificationChannel, unsub := m.Subscribe("my-subscriber")

		assert.Equal(t, "my-subscriber", calledWith)
		assert.Equal(t, (<-chan BuildNotification)(expected), notificationChannel)
		require.NotNil(t, unsub)
		assert.Equal(t, int64(1), m.SubscribeCallCount.Load())
	})
}

func TestMockCoordinatorService_RequestRebuild(t *testing.T) {
	t.Parallel()

	t.Run("nil RequestRebuildFunc returns zero values", func(t *testing.T) {
		t.Parallel()

		m := &MockCoordinatorService{}

		assert.NotPanics(t, func() {
			m.RequestRebuild(t.Context(), coordinator_dto.NewFullBuild(nil, ""))
		})

		assert.Equal(t, int64(1), m.RequestRebuildCallCount.Load())
	})

	t.Run("delegates to RequestRebuildFunc", func(t *testing.T) {
		t.Parallel()

		var (
			capturedCtx     context.Context
			capturedRequest coordinator_dto.PreparedRequest
		)

		eps := []annotator_dto.EntryPoint{{Path: "page.pk"}}

		m := &MockCoordinatorService{
			RequestRebuildFunc: func(ctx context.Context, request coordinator_dto.PreparedRequest) {
				capturedCtx = ctx
				capturedRequest = request
			},
		}

		ctx := t.Context()
		m.RequestRebuild(ctx, coordinator_dto.NewFullBuild(eps, "rebuild-1"))

		assert.Equal(t, ctx, capturedCtx)
		assert.Equal(t, eps, capturedRequest.EntryPoints())
		assert.Equal(t, "rebuild-1", capturedRequest.BuildRequest().CausationID)
		assert.Equal(t, int64(1), m.RequestRebuildCallCount.Load())
	})
}

func TestMockCoordinatorService_LastResultOrBuild(t *testing.T) {
	t.Parallel()

	t.Run("nil LastResultOrBuildFunc returns zero values", func(t *testing.T) {
		t.Parallel()

		m := &MockCoordinatorService{}
		result, err := m.LastResultOrBuild(t.Context(), coordinator_dto.NewFullBuild(nil, ""))

		assert.Nil(t, result)
		assert.NoError(t, err)
		assert.Equal(t, int64(1), m.LastResultOrBuildCallCount.Load())
	})

	t.Run("delegates to LastResultOrBuildFunc", func(t *testing.T) {
		t.Parallel()

		want := &annotator_dto.ProjectAnnotationResult{}
		eps := []annotator_dto.EntryPoint{{Path: "index.pk"}}

		m := &MockCoordinatorService{
			LastResultOrBuildFunc: func(_ context.Context, request coordinator_dto.PreparedRequest) (*annotator_dto.ProjectAnnotationResult, error) {
				assert.Equal(t, eps, request.EntryPoints())
				return want, nil
			},
		}

		got, err := m.LastResultOrBuild(t.Context(), coordinator_dto.NewFullBuild(eps, ""))

		assert.NoError(t, err)
		assert.Same(t, want, got)
		assert.Equal(t, int64(1), m.LastResultOrBuildCallCount.Load())
	})

	t.Run("propagates error from LastResultOrBuildFunc", func(t *testing.T) {
		t.Parallel()

		sentinel := errors.New("build failed")

		m := &MockCoordinatorService{
			LastResultOrBuildFunc: func(_ context.Context, _ coordinator_dto.PreparedRequest) (*annotator_dto.ProjectAnnotationResult, error) {
				return nil, sentinel
			},
		}

		result, err := m.LastResultOrBuild(t.Context(), coordinator_dto.NewFullBuild(nil, ""))

		assert.Nil(t, result)
		assert.ErrorIs(t, err, sentinel)
		assert.Equal(t, int64(1), m.LastResultOrBuildCallCount.Load())
	})
}

func TestMockCoordinatorService_GetOrBuildProject(t *testing.T) {
	t.Parallel()

	t.Run("nil GetOrBuildProjectFunc returns zero values", func(t *testing.T) {
		t.Parallel()

		m := &MockCoordinatorService{}
		result, err := m.GetOrBuildProject(t.Context(), coordinator_dto.NewFullBuild(nil, ""))

		assert.Nil(t, result)
		assert.NoError(t, err)
		assert.Equal(t, int64(1), m.GetOrBuildProjectCallCount.Load())
	})

	t.Run("delegates to GetOrBuildProjectFunc", func(t *testing.T) {
		t.Parallel()

		want := &annotator_dto.ProjectAnnotationResult{}
		eps := []annotator_dto.EntryPoint{{Path: "app.pk"}}

		m := &MockCoordinatorService{
			GetOrBuildProjectFunc: func(_ context.Context, request coordinator_dto.PreparedRequest) (*annotator_dto.ProjectAnnotationResult, error) {
				assert.Equal(t, eps, request.EntryPoints())
				return want, nil
			},
		}

		got, err := m.GetOrBuildProject(t.Context(), coordinator_dto.NewEditorAnalysis(eps, nil, ""))

		assert.NoError(t, err)
		assert.Same(t, want, got)
		assert.Equal(t, int64(1), m.GetOrBuildProjectCallCount.Load())
	})

	t.Run("propagates error from GetOrBuildProjectFunc", func(t *testing.T) {
		t.Parallel()

		sentinel := errors.New("context cancelled")

		m := &MockCoordinatorService{
			GetOrBuildProjectFunc: func(_ context.Context, _ coordinator_dto.PreparedRequest) (*annotator_dto.ProjectAnnotationResult, error) {
				return nil, sentinel
			},
		}

		result, err := m.GetOrBuildProject(t.Context(), coordinator_dto.NewFullBuild(nil, ""))

		assert.Nil(t, result)
		assert.ErrorIs(t, err, sentinel)
		assert.Equal(t, int64(1), m.GetOrBuildProjectCallCount.Load())
	})
}

func TestMockCoordinatorService_GetLastSuccessfulBuild(t *testing.T) {
	t.Parallel()

	t.Run("nil GetLastSuccessfulBuildFunc returns zero values", func(t *testing.T) {
		t.Parallel()

		m := &MockCoordinatorService{}
		result, ok := m.GetLastSuccessfulBuild()

		assert.Nil(t, result)
		assert.False(t, ok)
		assert.Equal(t, int64(1), m.GetLastSuccessfulBuildCallCount.Load())
	})

	t.Run("delegates to GetLastSuccessfulBuildFunc", func(t *testing.T) {
		t.Parallel()

		want := &annotator_dto.ProjectAnnotationResult{}

		m := &MockCoordinatorService{
			GetLastSuccessfulBuildFunc: func() (*annotator_dto.ProjectAnnotationResult, bool) {
				return want, true
			},
		}

		got, ok := m.GetLastSuccessfulBuild()

		assert.True(t, ok)
		assert.Same(t, want, got)
		assert.Equal(t, int64(1), m.GetLastSuccessfulBuildCallCount.Load())
	})
}

func TestMockCoordinatorService_Invalidate(t *testing.T) {
	t.Parallel()

	t.Run("nil InvalidateFunc returns zero values", func(t *testing.T) {
		t.Parallel()

		m := &MockCoordinatorService{}
		err := m.Invalidate(t.Context())

		assert.NoError(t, err)
		assert.Equal(t, int64(1), m.InvalidateCallCount.Load())
	})

	t.Run("delegates to InvalidateFunc", func(t *testing.T) {
		t.Parallel()

		var capturedCtx context.Context

		m := &MockCoordinatorService{
			InvalidateFunc: func(ctx context.Context) error {
				capturedCtx = ctx
				return nil
			},
		}

		ctx := t.Context()
		err := m.Invalidate(ctx)

		assert.NoError(t, err)
		assert.Equal(t, ctx, capturedCtx)
		assert.Equal(t, int64(1), m.InvalidateCallCount.Load())
	})

	t.Run("propagates error from InvalidateFunc", func(t *testing.T) {
		t.Parallel()

		sentinel := errors.New("cache clear failed")

		m := &MockCoordinatorService{
			InvalidateFunc: func(_ context.Context) error {
				return sentinel
			},
		}

		err := m.Invalidate(t.Context())

		assert.ErrorIs(t, err, sentinel)
		assert.Equal(t, int64(1), m.InvalidateCallCount.Load())
	})
}

func TestMockCoordinatorService_Shutdown(t *testing.T) {
	t.Parallel()

	t.Run("nil ShutdownFunc returns zero values", func(t *testing.T) {
		t.Parallel()

		m := &MockCoordinatorService{}

		assert.NotPanics(t, func() { m.Shutdown(t.Context()) })
		assert.Equal(t, int64(1), m.ShutdownCallCount.Load())
	})

	t.Run("delegates to ShutdownFunc", func(t *testing.T) {
		t.Parallel()

		var called bool

		m := &MockCoordinatorService{
			ShutdownFunc: func(_ context.Context) {
				called = true
			},
		}

		m.Shutdown(t.Context())

		assert.True(t, called)
		assert.Equal(t, int64(1), m.ShutdownCallCount.Load())
	})
}

func TestMockCoordinatorService_ZeroValueIsUsable(t *testing.T) {
	t.Parallel()

	var m MockCoordinatorService

	var _ CoordinatorService = &m

	ctx := t.Context()
	eps := []annotator_dto.EntryPoint{{Path: "index.pk"}}

	notificationChannel, unsub := m.Subscribe("test")
	require.NotNil(t, notificationChannel)
	require.NotNil(t, unsub)
	unsub()

	m.RequestRebuild(ctx, coordinator_dto.NewFullBuild(eps, ""))

	result, err := m.LastResultOrBuild(ctx, coordinator_dto.NewFullBuild(eps, ""))
	assert.Nil(t, result)
	assert.NoError(t, err)

	result, err = m.GetOrBuildProject(ctx, coordinator_dto.NewFullBuild(eps, "zero"))
	assert.Nil(t, result)
	assert.NoError(t, err)

	lastResult, ok := m.GetLastSuccessfulBuild()
	assert.Nil(t, lastResult)
	assert.False(t, ok)

	assert.NoError(t, m.Invalidate(ctx))

	assert.NotPanics(t, func() { m.Shutdown(t.Context()) })

	assert.Equal(t, int64(1), m.SubscribeCallCount.Load())
	assert.Equal(t, int64(1), m.RequestRebuildCallCount.Load())
	assert.Equal(t, int64(1), m.LastResultOrBuildCallCount.Load())
	assert.Equal(t, int64(1), m.GetOrBuildProjectCallCount.Load())
	assert.Equal(t, int64(1), m.GetLastSuccessfulBuildCallCount.Load())
	assert.Equal(t, int64(1), m.InvalidateCallCount.Load())
	assert.Equal(t, int64(1), m.ShutdownCallCount.Load())
}

func TestMockCoordinatorService_ConcurrentAccess(t *testing.T) {
	t.Parallel()

	const goroutines = 50

	m := &MockCoordinatorService{
		SubscribeFunc: func(_ string) (<-chan BuildNotification, UnsubscribeFunc) {
			notificationChannel := make(chan BuildNotification)
			close(notificationChannel)
			return notificationChannel, func() {}
		},
		RequestRebuildFunc: func(_ context.Context, _ coordinator_dto.PreparedRequest) {},
		LastResultOrBuildFunc: func(_ context.Context, _ coordinator_dto.PreparedRequest) (*annotator_dto.ProjectAnnotationResult, error) {
			return nil, nil
		},
		GetOrBuildProjectFunc: func(_ context.Context, _ coordinator_dto.PreparedRequest) (*annotator_dto.ProjectAnnotationResult, error) {
			return nil, nil
		},
		GetLastSuccessfulBuildFunc: func() (*annotator_dto.ProjectAnnotationResult, bool) {
			return nil, false
		},
		InvalidateFunc: func(_ context.Context) error { return nil },
		ShutdownFunc:   func(_ context.Context) {},
	}

	ctx := t.Context()
	eps := []annotator_dto.EntryPoint{{Path: "concurrent.pk"}}

	var wg sync.WaitGroup

	for range goroutines {
		wg.Go(func() {

			notificationChannel, unsub := m.Subscribe("concurrent")
			_ = notificationChannel
			unsub()

			m.RequestRebuild(ctx, coordinator_dto.NewFullBuild(eps, ""))

			_, _ = m.LastResultOrBuild(ctx, coordinator_dto.NewFullBuild(eps, ""))
			_, _ = m.GetOrBuildProject(ctx, coordinator_dto.NewFullBuild(eps, ""))
			_, _ = m.GetLastSuccessfulBuild()
			_ = m.Invalidate(ctx)
			m.Shutdown(t.Context())
		})
	}

	wg.Wait()

	assert.Equal(t, int64(goroutines), m.SubscribeCallCount.Load())
	assert.Equal(t, int64(goroutines), m.RequestRebuildCallCount.Load())
	assert.Equal(t, int64(goroutines), m.LastResultOrBuildCallCount.Load())
	assert.Equal(t, int64(goroutines), m.GetOrBuildProjectCallCount.Load())
	assert.Equal(t, int64(goroutines), m.GetLastSuccessfulBuildCallCount.Load())
	assert.Equal(t, int64(goroutines), m.InvalidateCallCount.Load())
	assert.Equal(t, int64(goroutines), m.ShutdownCallCount.Load())
}
