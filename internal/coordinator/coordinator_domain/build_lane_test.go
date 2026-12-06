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
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"weak"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/internal/workbudget"
	"piko.sh/piko/wdk/clock"
)

type laneTestModule struct {
	resolver resolver_domain.ResolverPort
	root     string
	name     string
	page     string
}

func (m laneTestModule) entryPoints() []annotator_dto.EntryPoint {
	return []annotator_dto.EntryPoint{{Path: m.name + "/pages/index.pk", IsPage: true}}
}

func (m laneTestModule) request(causation string) coordinator_dto.PreparedRequest {
	return coordinator_dto.NewEditorAnalysis(m.entryPoints(), m.resolver, causation)
}

type laneGatedAnnotator struct {
	*mockAnnotator
	budget      *workbudget.Budget
	entered     chan struct{}
	release     chan struct{}
	gatedPrefix string
	running     atomic.Int64
	peak        atomic.Int64
	enterOnce   sync.Once
}

func newLaneGatedAnnotator(gatedPrefix string) *laneGatedAnnotator {
	return &laneGatedAnnotator{
		mockAnnotator: &mockAnnotator{ResultToReturn: &annotator_dto.ProjectAnnotationResult{}},
		entered:       make(chan struct{}),
		release:       make(chan struct{}),
		gatedPrefix:   gatedPrefix,
	}
}

func (a *laneGatedAnnotator) RunPhase1IntrospectionAndAnnotate(
	ctx context.Context,
	entryPoints []annotator_dto.EntryPoint,
	opts ...annotator_domain.AnnotationOption,
) (*annotator_domain.Phase1Result, error) {
	if a.budget != nil {
		release, err := a.budget.AcquireSlot(ctx)
		if err != nil {
			return nil, err
		}
		defer release()
	}
	running := a.running.Add(1)
	defer a.running.Add(-1)
	for {
		peak := a.peak.Load()
		if running <= peak || a.peak.CompareAndSwap(peak, running) {
			break
		}
	}
	if a.gatedPrefix != "" && len(entryPoints) > 0 && strings.HasPrefix(entryPoints[0].Path, a.gatedPrefix) {
		a.enterOnce.Do(func() { close(a.entered) })
		select {
		case <-a.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	result, err := a.mockAnnotator.RunPhase1IntrospectionAndAnnotate(ctx, entryPoints, opts...)
	return ownPhase1Result(result), err
}

func ownPhase1Result(result *annotator_domain.Phase1Result) *annotator_domain.Phase1Result {
	if result == nil {
		return nil
	}
	own := *result
	if result.Annotations != nil {
		annotations := *result.Annotations
		own.Annotations = &annotations
	}
	return &own
}

func newLaneTestModule(t *testing.T, files map[string][]byte, name string) laneTestModule {
	t.Helper()
	root := t.TempDir()
	page := filepath.Join(root, "pages", "index.pk")
	content := []byte("<template><p>" + name + "</p></template>")
	require.NoError(t, os.MkdirAll(filepath.Dir(page), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module "+name+"\n"), 0o600))
	require.NoError(t, os.WriteFile(page, content, 0o600))
	files[page] = content
	return laneTestModule{resolver: universeTestResolver(root, name), root: root, name: name, page: page}
}

func newLaneTestService(t *testing.T, annotator annotator_domain.AnnotatorPort, options ...CoordinatorOption) (*coordinatorService, laneTestModule, laneTestModule, *mockFSReader) {
	t.Helper()
	files := make(map[string][]byte)
	moduleA := newLaneTestModule(t, files, "module-a")
	moduleB := newLaneTestModule(t, files, "module-b")
	reader := &mockFSReader{Files: files}
	options = append([]CoordinatorOption{WithDebounceDuration(time.Nanosecond), WithMaxBuildWaitDuration(time.Minute)}, options...)
	service := newCoordinatorService(annotator, newMockCache(), newMockIntrospectionCache(), reader, moduleA.resolver,
		applyCoordinatorOptions(options...))
	service.startBuildLoop(t.Context())
	t.Cleanup(func() { service.Shutdown(context.Background()) })
	return service, moduleA, moduleB, reader
}

type laneRequestKey struct{}

type laneContextAnnotator struct {
	*laneGatedAnnotator
	seen []any
	mu   sync.Mutex
}

func (a *laneContextAnnotator) RunPhase1IntrospectionAndAnnotate(
	ctx context.Context,
	entryPoints []annotator_dto.EntryPoint,
	opts ...annotator_domain.AnnotationOption,
) (*annotator_domain.Phase1Result, error) {
	a.mu.Lock()
	a.seen = append(a.seen, ctx.Value(laneRequestKey{}))
	a.mu.Unlock()
	return a.laneGatedAnnotator.RunPhase1IntrospectionAndAnnotate(ctx, entryPoints, opts...)
}

func (a *laneContextAnnotator) seenValues() []any {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]any(nil), a.seen...)
}

func TestBuildLanes_ALaneRunsUnderTheServiceLifetimeNotTheRequestThatStartedIt(t *testing.T) {
	t.Parallel()

	annotator := &laneContextAnnotator{laneGatedAnnotator: newLaneGatedAnnotator("")}
	service, _, moduleB, _ := newLaneTestService(t, annotator)
	requestCtx, cancelRequest := context.WithCancelCause(context.WithValue(t.Context(), laneRequestKey{}, "first request"))

	_, err := service.GetOrBuildGeneration(requestCtx, moduleB.request("first"))
	require.NoError(t, err)
	cancelRequest(errors.New("first request finished"))
	_, err = service.GetOrBuildGeneration(t.Context(), moduleB.request("second"))
	require.NoError(t, err)

	require.Equal(t, 2, service.lanes.laneCount(), "module B builds on its own lane")
	seen := annotator.seenValues()
	require.NotEmpty(t, seen)
	for _, value := range seen {
		assert.Nil(t, value, "no build on the lane carries the values of the request that started it")
	}
}

func TestBuildLanes_EditInOneModuleCompletesWhileAnotherModuleBuilds(t *testing.T) {
	t.Parallel()

	annotator := newLaneGatedAnnotator("module-b/")
	service, moduleA, moduleB, _ := newLaneTestService(t, annotator)

	otherDone := make(chan error, 1)
	go func() {
		_, err := service.GetOrBuildGeneration(t.Context(), moduleB.request("long-build-in-b"))
		otherDone <- err
	}()
	<-annotator.entered

	outcome, err := service.GetOrBuildGeneration(t.Context(), moduleA.request("edit-in-a"))
	require.NoError(t, err)
	require.NotNil(t, outcome.Result, "module A's edit is served while module B's build is still running")

	select {
	case err := <-otherDone:
		t.Fatalf("module B's gated build finished before it was released: %v", err)
	default:
	}
	assert.Equal(t, 2, service.lanes.laneCount(), "module B builds on its own lane")

	close(annotator.release)
	require.NoError(t, <-otherDone)
}

func TestBuildLanes_EachLaneServesItsQueueFirstInFirstOut(t *testing.T) {
	t.Parallel()

	service, _, moduleB, _ := newLaneTestService(t, newLaneGatedAnnotator(""))
	request := func(path, causation string) *coordinator_dto.BuildRequest {
		return &coordinator_dto.BuildRequest{
			CausationID: causation,
			EntryPoints: []annotator_dto.EntryPoint{{Path: path}},
			Resolver:    moduleB.resolver,
		}
	}
	lane := newBuildLane(service, moduleB.root)

	for _, queued := range []*coordinator_dto.BuildRequest{
		request("pages/a.pk", "a-first"),
		request("pages/b.pk", "b"),
		request("pages/c.pk", "c"),
		request("pages/a.pk", "a-second"),
		request("pages/d.pk", "d"),
	} {
		require.True(t, lane.enqueuePreparedBuild(t.Context(), queued, nil))
	}

	var served []string
	for {
		next, _, found := lane.takeNextPendingBuild()
		if !found {
			break
		}
		served = append(served, next.CausationID)
	}

	assert.Equal(t, []string{"a-second", "b", "c", "d"}, served,
		"a lane serves requests in arrival order; a newer request for a queued target replaces it in place")
}

func TestBuildLanes_GenerationsIncreaseWithinAndAcrossLanes(t *testing.T) {
	t.Parallel()

	service, moduleA, moduleB, reader := newLaneTestService(t, newLaneGatedAnnotator(""))

	var generations []uint64
	for index, module := range []laneTestModule{moduleB, moduleA, moduleB} {
		reader.setFile(module.page, []byte("<template><p>edit "+string(rune('a'+index))+"</p></template>"))
		require.NoError(t, os.WriteFile(module.page, reader.Files[module.page], 0o600))
		outcome, err := service.GetOrBuildGeneration(t.Context(), module.request("generation"))
		require.NoError(t, err)
		generations = append(generations, outcome.Generation.Seq)
	}

	require.Len(t, generations, 3)
	assert.Less(t, generations[0], generations[1])
	assert.Less(t, generations[1], generations[2], "a later build in a lane carries a later generation")
}

func TestBuildLanes_OneShotRequestsKeepASingleLane(t *testing.T) {
	t.Parallel()

	service, moduleA, _, _ := newLaneTestService(t, newLaneGatedAnnotator(""))

	withoutResolver := coordinator_dto.NewFullBuild(moduleA.entryPoints(), "one-shot").BuildRequest()
	assert.Same(t, service.lanes.primary, service.lanes.laneFor(withoutResolver))
	assert.Same(t, service.lanes.primary, service.lanes.laneFor(moduleA.request("own-module").BuildRequest()))
	assert.Same(t, service.lanes.primary, service.lanes.laneFor(nil))

	_, err := service.GetOrBuildProject(t.Context(), coordinator_dto.NewFullBuild(moduleA.entryPoints(), "one-shot"))
	require.NoError(t, err)
	assert.Equal(t, 1, service.lanes.laneCount())
}

func TestBuildLanes_IdleLaneIsRetiredAndReplaced(t *testing.T) {
	t.Parallel()

	service, _, moduleB, _ := newLaneTestService(t, newLaneGatedAnnotator(""))
	request := moduleB.request("retire").BuildRequest()

	lane := service.lanes.laneFor(request)
	require.NotSame(t, service.lanes.primary, lane)
	require.True(t, lane.enqueuePreparedBuild(t.Context(), request, nil))
	assert.False(t, service.lanes.retire(lane), "a lane with queued work is not retired")

	_, _, found := lane.takeNextPendingBuild()
	require.True(t, found)
	assert.False(t, service.lanes.retire(lane), "a lane with a running build is not retired")
	lane.inFlight.Store(nil)

	require.True(t, service.lanes.retire(lane))
	assert.False(t, lane.enqueuePreparedBuild(t.Context(), request, nil), "a retired lane refuses requests")
	assert.Equal(t, admissionRetired, lane.enqueueUnlessInFlight(t.Context(), request, &preparedSources{inputHash: "hash"}))
	assert.Equal(t, 1, service.lanes.laneCount())

	replacement := service.lanes.laneFor(request)
	assert.NotSame(t, lane, replacement, "the module's next request starts a new lane")
	assert.False(t, service.lanes.retire(service.lanes.primary), "the primary lane is never retired")
}

func TestBuildLanes_IdleTimeoutRetiresALane(t *testing.T) {
	t.Parallel()

	mockClock := clock.NewMockClock(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	service, _, moduleB, _ := newLaneTestService(t, newLaneGatedAnnotator(""), withClock(mockClock))

	baseline := mockClock.TimerCount()
	_, err := service.GetOrBuildGeneration(t.Context(), moduleB.request("idle"))
	require.NoError(t, err)
	require.Equal(t, 2, service.lanes.laneCount())

	require.True(t, mockClock.AwaitTimerSetup(baseline, 5*time.Second), "the lane arms its idle timer")
	require.Eventually(t, func() bool {
		mockClock.Advance(defaultLaneIdleTimeout)
		return service.lanes.laneCount() == 1
	}, 5*time.Second, time.Millisecond, "an idle lane retires once its idle timeout elapses")

	_, err = service.GetOrBuildGeneration(t.Context(), moduleB.request("after-retirement"))
	require.NoError(t, err)
}

func TestBuildLanes_ConcurrencyAcrossLanesIsBoundedByTheWorkBudget(t *testing.T) {
	t.Parallel()

	annotator := newLaneGatedAnnotator("")
	annotator.budget = workbudget.New(1, 0)
	service, moduleA, moduleB, _ := newLaneTestService(t, annotator)

	var wg sync.WaitGroup
	for _, module := range []laneTestModule{moduleA, moduleB} {
		wg.Go(func() {
			_, err := service.GetOrBuildGeneration(t.Context(), module.request("budgeted"))
			assert.NoError(t, err)
		})
	}
	wg.Wait()

	stats := annotator.budget.Stats()
	assert.Equal(t, 1, stats.PeakInUse, "two lanes never hold more slots than the budget has")
	assert.Equal(t, int64(1), annotator.peak.Load(), "builds on different lanes queue on the budget, not on a lane")
}

func TestBuildLanes_InvalidateDiscardsEveryLanesQueue(t *testing.T) {
	t.Parallel()

	service, _, moduleB, _ := newLaneTestService(t, newLaneGatedAnnotator(""))
	request := moduleB.request("discarded").BuildRequest()
	lane := service.lanes.laneFor(request)
	require.True(t, lane.enqueuePreparedBuild(t.Context(), request, nil))

	require.NoError(t, service.Invalidate(t.Context()))

	_, _, found := lane.takeNextPendingBuild()
	assert.False(t, found, "invalidation discards the queues of every lane")
}

func TestBuildLanes_AnotherModulesBuildIsNeverTheLastResult(t *testing.T) {
	t.Parallel()

	service, moduleA, moduleB, _ := newLaneTestService(t, newLaneGatedAnnotator(""))

	_, err := service.GetOrBuildGeneration(t.Context(), moduleB.request("other-module"))
	require.NoError(t, err)
	_, found := service.GetLastSuccessfulBuild()
	assert.False(t, found, "module B's build is not module A's last result")
	assert.NotEqual(t, stateBuilding, service.GetStatus().State, "another module's request does not mark the coordinator building")

	_, err = service.GetOrBuildGeneration(t.Context(), moduleA.request("own-module"))
	require.NoError(t, err)
	assert.Equal(t, stateReady, service.GetStatus().State, "the primary module's build records the status")
	_, found = service.GetLastSuccessfulBuild()
	assert.False(t, found, "a full editor analysis is left to the editor, even on the primary lane")
}

type contextKeepingAnnotator struct {
	*laneGatedAnnotator
	kept []context.Context
	mu   sync.Mutex
}

func (a *contextKeepingAnnotator) RunPhase1IntrospectionAndAnnotate(
	ctx context.Context,
	entryPoints []annotator_dto.EntryPoint,
	opts ...annotator_domain.AnnotationOption,
) (*annotator_domain.Phase1Result, error) {
	a.mu.Lock()
	a.kept = append(a.kept, ctx)
	a.mu.Unlock()
	return a.laneGatedAnnotator.RunPhase1IntrospectionAndAnnotate(ctx, entryPoints, opts...)
}

func buildOnAnotherLaneAndShutDown(t *testing.T, annotator annotator_domain.AnnotatorPort) weak.Pointer[coordinatorService] {
	t.Helper()
	files := make(map[string][]byte)
	moduleA := newLaneTestModule(t, files, "module-a")
	moduleB := newLaneTestModule(t, files, "module-b")
	options := applyCoordinatorOptions(WithDebounceDuration(time.Nanosecond), WithMaxBuildWaitDuration(time.Minute))
	service := newCoordinatorService(annotator, newMockCache(), newMockIntrospectionCache(), &mockFSReader{Files: files}, moduleA.resolver, options)
	service.startBuildLoop(t.Context())

	_, err := service.GetOrBuildGeneration(t.Context(), moduleB.request("kept"))
	require.NoError(t, err)
	require.Equal(t, 2, service.lanes.laneCount())
	service.Shutdown(t.Context())
	return weak.Make(service)
}

func TestBuildLanes_AContextKeptPastItsBuildDoesNotKeepTheCoordinatorReachable(t *testing.T) {
	t.Parallel()

	keeper := &contextKeepingAnnotator{laneGatedAnnotator: newLaneGatedAnnotator("")}
	service := buildOnAnotherLaneAndShutDown(t, keeper)

	require.Eventually(t, func() bool {
		runtime.GC()
		return service.Value() == nil
	}, 10*time.Second, 10*time.Millisecond, "a build context kept by a long-lived cache must not pin the coordinator and everything it owns")
	keeper.mu.Lock()
	defer keeper.mu.Unlock()
	assert.NotEmpty(t, keeper.kept)
}

type contextWatchingAnnotator struct {
	*laneGatedAnnotator
	watched []weak.Pointer[byte]
	mu      sync.Mutex
}

func (a *contextWatchingAnnotator) RunPhase1IntrospectionAndAnnotate(
	ctx context.Context,
	entryPoints []annotator_dto.EntryPoint,
	opts ...annotator_domain.AnnotationOption,
) (*annotator_domain.Phase1Result, error) {
	a.mu.Lock()
	a.watched = append(a.watched, weak.Make((*byte)(reflect.ValueOf(ctx).UnsafePointer())))
	a.mu.Unlock()
	return a.laneGatedAnnotator.RunPhase1IntrospectionAndAnnotate(ctx, entryPoints, opts...)
}

func (a *contextWatchingAnnotator) liveContexts() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	live := 0
	for _, watched := range a.watched {
		if watched.Value() != nil {
			live++
		}
	}
	return live
}

func TestBuildLanes_ABuildContextIsCollectableOnceItsBuildCompletes(t *testing.T) {
	t.Parallel()

	annotator := &contextWatchingAnnotator{laneGatedAnnotator: newLaneGatedAnnotator("")}
	service, moduleA, moduleB, _ := newLaneTestService(t, annotator)

	for _, module := range []laneTestModule{moduleA, moduleB, moduleA} {
		_, err := service.GetOrBuildGeneration(t.Context(), module.request("watched"))
		require.NoError(t, err)
	}

	require.NotZero(t, func() int { annotator.mu.Lock(); defer annotator.mu.Unlock(); return len(annotator.watched) }())
	require.Eventually(t, func() bool {
		runtime.GC()
		return annotator.liveContexts() == 0
	}, 10*time.Second, 10*time.Millisecond, "the running coordinator keeps no build context once the build completes")
	runtime.KeepAlive(service)
}
