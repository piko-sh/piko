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

package inspector_domain

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/tools/go/packages"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

type gatedFlightLoader struct {
	entered   chan struct{}
	release   chan struct{}
	gatedKey  string
	loads     map[string]int
	enterOnce sync.Once
	mu        sync.Mutex
}

func newGatedFlightLoader(gatedKey string) *gatedFlightLoader {
	return &gatedFlightLoader{
		entered:  make(chan struct{}),
		release:  make(chan struct{}),
		gatedKey: gatedKey,
		loads:    make(map[string]int),
	}
}

func (l *gatedFlightLoader) Load(ctx context.Context, _ inspector_dto.Config, overlay map[string][]byte) ([]*packages.Package, error) {
	key := string(overlay[boundTestSourceFile])
	l.mu.Lock()
	l.loads[key]++
	l.mu.Unlock()
	if key == l.gatedKey {
		l.enterOnce.Do(func() { close(l.entered) })
		select {
		case <-l.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return []*packages.Package{{ID: key}}, nil
}

func (l *gatedFlightLoader) loadsOf(key string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.loads[key]
}

func newFlightTestBuilder(loader *gatedFlightLoader) (*TypeBuilder, *boundTestEncoder) {
	return newBoundTestBuilder(WithBuilderPackageLoader(loader))
}

func TestTypeBuilder_DifferentKeysDoNotSerialise(t *testing.T) {
	t.Parallel()

	loader := newGatedFlightLoader("module-b")
	builder, _ := newFlightTestBuilder(loader)

	blocked := make(chan error, 1)
	go func() {
		_, err := builder.PrepareForEditor(t.Context(), boundTestRequest("module-b"))
		blocked <- err
	}()
	<-loader.entered

	prepared, err := builder.PrepareForEditor(t.Context(), boundTestRequest("module-a"))
	require.NoError(t, err)
	require.NotNil(t, prepared, "a build for another key completes while the first is still loading")

	select {
	case err := <-blocked:
		t.Fatalf("the gated build finished before it was released: %v", err)
	default:
	}
	close(loader.release)
	require.NoError(t, <-blocked)
}

func TestTypeBuilder_SameKeySharesOneBuild(t *testing.T) {
	t.Parallel()

	loader := newGatedFlightLoader("shared")
	builder, encoder := newFlightTestBuilder(loader)

	const callers = 4
	results := make([]*PreparedTypes, callers)
	var wg sync.WaitGroup
	for index := range callers {
		wg.Go(func() {
			prepared, err := builder.PrepareForEditor(t.Context(), boundTestRequest("shared"))
			assert.NoError(t, err)
			results[index] = prepared
		})
	}
	<-loader.entered
	close(loader.release)
	wg.Wait()

	assert.Equal(t, 1, loader.loadsOf("shared"), "concurrent requests for one key load once")
	assert.Equal(t, int64(1), encoder.builds.Load())
	for _, prepared := range results {
		assert.Same(t, results[0], prepared, "every caller receives the shared build")
	}
}

func TestPreparedFlights_WaiterLeavesWhenItsContextEnds(t *testing.T) {
	t.Parallel()

	flights := newPreparedFlights()
	release := make(chan struct{})
	entered := make(chan struct{})
	leaderDone := make(chan error, 1)
	go func() {
		_, err := flights.do(t.Context(), "key", func(context.Context) (*PreparedTypes, error) {
			close(entered)
			<-release
			return &PreparedTypes{}, nil
		})
		leaderDone <- err
	}()
	<-entered

	cancelled, cancel := context.WithCancelCause(t.Context())
	cancel(errors.New("caller gave up"))
	var builds atomic.Int64
	_, err := flights.do(cancelled, "key", func(context.Context) (*PreparedTypes, error) {
		builds.Add(1)
		return &PreparedTypes{}, nil
	})
	require.ErrorIs(t, err, context.Canceled)
	assert.Zero(t, builds.Load(), "a waiter joins the running build instead of starting its own")

	close(release)
	require.NoError(t, <-leaderDone)
}

func TestPreparedFlights_LeaderCancellationDoesNotFailALiveWaiter(t *testing.T) {
	t.Parallel()

	flights := newPreparedFlights()
	release := make(chan struct{})
	entered := make(chan struct{})
	leaderDone := make(chan error, 1)
	go func() {
		_, err := flights.do(t.Context(), "key", func(context.Context) (*PreparedTypes, error) {
			close(entered)
			<-release
			return nil, context.Canceled
		})
		leaderDone <- err
	}()
	<-entered

	waiterDone := make(chan error, 1)
	want := &PreparedTypes{}
	go func() {
		prepared, err := flights.do(t.Context(), "key", func(context.Context) (*PreparedTypes, error) {
			return want, nil
		})
		if err == nil && prepared != want {
			err = errors.New("the waiter did not receive its own build")
		}
		waiterDone <- err
	}()

	close(release)
	require.ErrorIs(t, <-leaderDone, context.Canceled)
	require.NoError(t, <-waiterDone, "a waiter whose context is live builds again after the leader is cancelled")
}

func TestPreparedFlights_PanickingLeaderReleasesWaiters(t *testing.T) {
	t.Parallel()

	flights := newPreparedFlights()
	assert.Panics(t, func() {
		_, _ = flights.do(t.Context(), "key", func(context.Context) (*PreparedTypes, error) {
			panic("build failed")
		})
	})

	prepared, err := flights.do(t.Context(), "key", func(context.Context) (*PreparedTypes, error) {
		return &PreparedTypes{}, nil
	})
	require.NoError(t, err)
	assert.NotNil(t, prepared, "a panicking build leaves no flight behind")
}

func TestPreparedFlights_WaiterReportsTheCauseOfItsOwnCancellation(t *testing.T) {
	t.Parallel()

	flights := newPreparedFlights()
	release := make(chan struct{})
	entered := make(chan struct{})
	leaderDone := make(chan error, 1)
	go func() {
		_, err := flights.do(t.Context(), "key", func(context.Context) (*PreparedTypes, error) {
			close(entered)
			<-release
			return &PreparedTypes{}, nil
		})
		leaderDone <- err
	}()
	<-entered

	cause := errors.New("analysis superseded")
	cancelled, cancel := context.WithCancelCause(t.Context())
	cancel(cause)
	_, err := flights.do(cancelled, "key", func(context.Context) (*PreparedTypes, error) {
		return &PreparedTypes{}, nil
	})
	require.ErrorIs(t, err, cause)
	require.ErrorIs(t, err, context.Canceled)

	close(release)
	require.NoError(t, <-leaderDone)
}

func TestPreparedFlights_LeaderCancelledWithACustomCauseDoesNotFailALiveWaiter(t *testing.T) {
	t.Parallel()

	flights := newPreparedFlights()
	release := make(chan struct{})
	entered := make(chan struct{})
	leaderDone := make(chan error, 1)
	superseded := errors.New("analysis superseded")
	leaderCtx, cancelLeader := context.WithCancelCause(t.Context())
	go func() {
		_, err := flights.do(leaderCtx, "key", func(ctx context.Context) (*PreparedTypes, error) {
			close(entered)
			<-release
			return nil, fmt.Errorf("loading packages: %w", context.Cause(ctx))
		})
		leaderDone <- err
	}()
	<-entered

	waiterDone := make(chan error, 1)
	want := &PreparedTypes{}
	waiterJoined := make(chan struct{})
	go func() {
		close(waiterJoined)
		prepared, err := flights.do(t.Context(), "key", func(context.Context) (*PreparedTypes, error) {
			return want, nil
		})
		if err == nil && prepared != want {
			err = errors.New("the waiter did not receive its own build")
		}
		waiterDone <- err
	}()
	<-waiterJoined

	cancelLeader(superseded)
	close(release)
	require.ErrorIs(t, <-leaderDone, superseded)
	require.NoError(t, <-waiterDone, "a waiter whose context is live builds again after the leader's context ends")
}
