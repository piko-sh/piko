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
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/safedisk"
)

const (
	abandonTestWait = 10 * time.Second
	abandonTestTick = time.Millisecond
)

type abandonableAnnotator struct {
	*mockAnnotator
	started   chan struct{}
	release   chan struct{}
	causes    []error
	blockRuns int
	runs      int
	mu        sync.Mutex
}

type panickingAnnotator struct {
	*mockAnnotator
	panics int
	runs   int
	mu     sync.Mutex
}

func (a *panickingAnnotator) RunPhase1IntrospectionAndAnnotate(
	ctx context.Context,
	entryPoints []annotator_dto.EntryPoint,
	opts ...annotator_domain.AnnotationOption,
) (*annotator_domain.Phase1Result, error) {
	a.mu.Lock()
	a.runs++
	panics := a.runs <= a.panics
	a.mu.Unlock()
	if panics {
		var nothing *annotator_dto.AnnotationResult
		_ = nothing.ModalFacts
	}
	return a.mockAnnotator.RunPhase1IntrospectionAndAnnotate(ctx, entryPoints, opts...)
}

func newAbandonableAnnotator(blockRuns int) *abandonableAnnotator {
	return &abandonableAnnotator{
		mockAnnotator: &mockAnnotator{ResultToReturn: &annotator_dto.ProjectAnnotationResult{}},
		started:       make(chan struct{}, 8),
		release:       make(chan struct{}),
		blockRuns:     blockRuns,
	}
}

func (a *abandonableAnnotator) RunPhase1IntrospectionAndAnnotate(
	ctx context.Context,
	entryPoints []annotator_dto.EntryPoint,
	opts ...annotator_domain.AnnotationOption,
) (*annotator_domain.Phase1Result, error) {
	a.mu.Lock()
	a.runs++
	blocks := a.runs <= a.blockRuns
	a.mu.Unlock()
	a.started <- struct{}{}
	if blocks {
		select {
		case <-ctx.Done():
		case <-a.release:
		}
		a.mu.Lock()
		a.causes = append(a.causes, context.Cause(ctx))
		a.mu.Unlock()
		<-a.release
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return a.mockAnnotator.RunPhase1IntrospectionAndAnnotate(ctx, entryPoints, opts...)
}

func (a *abandonableAnnotator) observedCauses() []error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]error(nil), a.causes...)
}

func (a *abandonableAnnotator) runCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.runs
}

func newAbandonTestService(t *testing.T, annotator annotator_domain.AnnotatorPort) *coordinatorService {
	t.Helper()
	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	sandbox.AddFile("pages/index.pk", []byte("content"))
	service := newCoordinatorService(
		annotator,
		newMockCache(),
		newMockIntrospectionCache(),
		&mockFSReader{Files: map[string][]byte{"/project/pages/index.pk": []byte("content")}},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				if after, ok := strings.CutPrefix(importPath, "test-module/"); ok {
					return filepath.Join("/project", after), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(WithBaseDirSandbox(sandbox), WithMaxBuildWaitDuration(time.Minute), WithEditorDebounceDuration(time.Millisecond)),
	)
	service.startBuildLoop(t.Context())
	t.Cleanup(func() { service.Shutdown(context.WithoutCancel(t.Context())) })
	return service
}

func abandonTestEntryPoints() []annotator_dto.EntryPoint {
	return []annotator_dto.EntryPoint{{Path: "test-module/pages/index.pk", IsPage: true}}
}

func awaitStarted(t *testing.T, annotator *abandonableAnnotator) {
	t.Helper()
	timer := time.NewTimer(abandonTestWait)
	defer timer.Stop()
	select {
	case <-annotator.started:
	case <-timer.C:
		require.FailNow(t, "the build never started")
	}
}

func waiterCallers(service *coordinatorService) int {
	service.waitersMu.Lock()
	defer service.waitersMu.Unlock()
	total := 0
	for _, waiter := range service.waiters.byInputHash {
		total += waiter.callers
	}
	return total
}

func laneIdle(service *coordinatorService) bool {
	return service.lanes.primary.inFlight.Load() == nil
}

func TestAbandonedEditorBuild_IsCancelledWhenEveryWaiterLeaves(t *testing.T) {
	annotator := newAbandonableAnnotator(1)
	service := newAbandonTestService(t, annotator)
	notifications, unsubscribe := service.Subscribe("abandon-test")
	defer unsubscribe()

	callerCtx, cancelCaller := context.WithCancelCause(t.Context())
	callerDone := make(chan error, 1)
	go func() {
		_, err := service.GetOrBuildGeneration(callerCtx, coordinator_dto.NewEditorAnalysis(abandonTestEntryPoints(), nil, "abandon"))
		callerDone <- err
	}()
	awaitStarted(t, annotator)

	cancelCaller(errors.New("analysis superseded by newer document version"))
	require.ErrorIs(t, <-callerDone, context.Canceled)
	require.Eventually(t, func() bool { return len(annotator.observedCauses()) == 1 }, abandonTestWait, abandonTestTick,
		"the running build sees its cancellation once the last waiter leaves")
	close(annotator.release)
	require.Eventually(t, func() bool { return laneIdle(service) }, abandonTestWait, abandonTestTick)

	assert.ErrorIs(t, annotator.observedCauses()[0], errBuildAbandoned, "the build is cancelled with the abandonment cause")
	assert.Equal(t, 1, annotator.runCount(), "nobody waits, so the build is not run again")
	select {
	case notification := <-notifications:
		assert.Failf(t, "an abandoned build published a result", "%+v", notification)
	default:
	}
}

func TestAbandonedEditorBuild_ACallerJoiningAfterTheCancellationStillGetsAResult(t *testing.T) {
	annotator := newAbandonableAnnotator(1)
	service := newAbandonTestService(t, annotator)
	request := coordinator_dto.NewEditorAnalysis(abandonTestEntryPoints(), nil, "abandon-join")

	ownerCtx, cancelOwner := context.WithCancelCause(t.Context())
	ownerDone := make(chan error, 1)
	go func() {
		_, err := service.GetOrBuildGeneration(ownerCtx, request)
		ownerDone <- err
	}()
	awaitStarted(t, annotator)
	cancelOwner(errors.New("analysis superseded by newer document version"))
	require.ErrorIs(t, <-ownerDone, context.Canceled)
	require.Eventually(t, func() bool { return len(annotator.observedCauses()) == 1 }, abandonTestWait, abandonTestTick)

	type outcome struct {
		err    error
		result *annotator_dto.ProjectAnnotationResult
	}
	joinerDone := make(chan outcome, 1)
	go func() {
		built, err := service.GetOrBuildGeneration(t.Context(), request)
		joinerDone <- outcome{result: built.Result, err: err}
	}()
	require.Eventually(t, func() bool { return waiterCallers(service) == 1 }, abandonTestWait, abandonTestTick,
		"the joiner waits while the abandoned build is still running")
	close(annotator.release)

	timer := time.NewTimer(abandonTestWait)
	defer timer.Stop()
	select {
	case joined := <-joinerDone:
		require.NoError(t, joined.err)
		assert.NotNil(t, joined.result, "the joiner receives a result built after the abandoned one")
	case <-timer.C:
		require.FailNow(t, "a caller joining an abandoned build was never woken")
	}
	assert.Equal(t, 2, annotator.runCount(), "the joiner's result comes from a fresh build, not the cancelled one")
}

func TestAbandonment_LeavesBuildsAWaiterlessRequestAskedFor(t *testing.T) {
	testCases := []struct {
		start func(t *testing.T, service *coordinatorService, ctx context.Context)
		name  string
	}{
		{
			name: "a full build its waiter left",
			start: func(_ *testing.T, service *coordinatorService, ctx context.Context) {
				go func() {
					_, _ = service.GetOrBuildGeneration(ctx, coordinator_dto.NewFullBuild(abandonTestEntryPoints(), "full"))
				}()
			},
		},
		{
			name: "an editor build a rebuild request also asked for",
			start: func(t *testing.T, service *coordinatorService, ctx context.Context) {
				service.RequestRebuild(t.Context(), coordinator_dto.NewEditorAnalysis(abandonTestEntryPoints(), nil, "rebuild"))
				go func() {
					_, _ = service.GetOrBuildGeneration(ctx, coordinator_dto.NewEditorAnalysis(abandonTestEntryPoints(), nil, "joined"))
				}()
			},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			annotator := newAbandonableAnnotator(1)
			service := newAbandonTestService(t, annotator)
			callerCtx, cancelCaller := context.WithCancelCause(t.Context())

			testCase.start(t, service, callerCtx)
			awaitStarted(t, annotator)
			require.Eventually(t, func() bool { return waiterCallers(service) == 1 }, abandonTestWait, abandonTestTick)
			cancelCaller(errors.New("caller gave up"))
			require.Eventually(t, func() bool { return waiterCallers(service) == 0 }, abandonTestWait, abandonTestTick)
			close(annotator.release)
			require.Eventually(t, func() bool { return laneIdle(service) }, abandonTestWait, abandonTestTick)

			causes := annotator.observedCauses()
			require.Len(t, causes, 1)
			assert.NoError(t, causes[0], "a build someone other than the waiters asked for runs to its end")
		})
	}
}

func TestBuildLane_APanickingBuildFailsItsWaitersAndTheLaneKeepsBuilding(t *testing.T) {
	annotator := &panickingAnnotator{mockAnnotator: &mockAnnotator{ResultToReturn: &annotator_dto.ProjectAnnotationResult{}}, panics: 1}
	service := newAbandonTestService(t, annotator)
	request := coordinator_dto.NewEditorAnalysis(abandonTestEntryPoints(), nil, "panic")

	type outcome struct {
		err    error
		result *annotator_dto.ProjectAnnotationResult
	}
	build := func() outcome {
		done := make(chan outcome, 1)
		go func() {
			built, err := service.GetOrBuildGeneration(t.Context(), request)
			done <- outcome{result: built.Result, err: err}
		}()
		timer := time.NewTimer(abandonTestWait)
		defer timer.Stop()
		select {
		case result := <-done:
			return result
		case <-timer.C:
			require.FailNow(t, "the waiter was never answered")
			return outcome{}
		}
	}

	failed := build()
	require.ErrorIs(t, failed.err, errBuildPanicked, "the waiter of a panicking build gets the failure")

	recovered := build()
	require.NoError(t, recovered.err)
	assert.NotNil(t, recovered.result, "the lane survives the panic and serves the next request")
}
