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

package lifecycle_domain

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/templater/templater_domain"
)

var (
	errRouteCommitFailed = errors.New("router could not be installed")
	errStoreViewFailed   = errors.New("manifest could not be viewed")
)

type publisherFakes struct {
	routeErr    error
	installed   []templater_domain.ManifestRunnerPort
	committed   []string
	discarded   []string
	notified    [][]string
	marked      []string
	inFlight    atomic.Int32
	overlapped  atomic.Bool
	initialised bool
	routeSeq    int
	mu          sync.Mutex
}

type fakeRunner struct {
	templater_domain.ManifestRunnerPort
	name string
}

type fakeStore struct {
	templater_domain.ManifestStoreView
	runner templater_domain.ManifestRunnerPort
}

type fakeRouteCommit struct {
	fakes *publisherFakes
	name  string
}

func (c fakeRouteCommit) Commit(context.Context) error {
	c.fakes.mu.Lock()
	defer c.fakes.mu.Unlock()
	c.fakes.committed = append(c.fakes.committed, c.name)
	return nil
}

func (c fakeRouteCommit) Discard() {
	c.fakes.mu.Lock()
	defer c.fakes.mu.Unlock()
	c.fakes.discarded = append(c.fakes.discarded, c.name)
}

func (f *publisherFakes) SetRunner(runner templater_domain.ManifestRunnerPort) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.installed = append(f.installed, runner)
}

func (f *publisherFakes) PrepareRoutes(_ context.Context, _ templater_domain.ManifestStoreView) (RouteCommit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.routeErr != nil {
		return nil, f.routeErr
	}
	f.routeSeq++
	return fakeRouteCommit{fakes: f, name: "routes-" + strconv.Itoa(f.routeSeq)}, nil
}

func (*publisherFakes) StoreView(runner templater_domain.ManifestRunnerPort) (templater_domain.ManifestStoreView, error) {
	return fakeStore{runner: runner}, nil
}

func (f *publisherFakes) NotifyRebuildComplete(_ context.Context, affectedPaths []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.notified = append(f.notified, affectedPaths)
}

func (f *publisherFakes) mark(kind string) {
	if f.inFlight.Add(1) > 1 {
		f.overlapped.Store(true)
	}
	defer f.inFlight.Add(-1)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.marked = append(f.marked, kind)
}

func (f *publisherFakes) orchestrator() *MockInterpretedOrchestrator {
	return &MockInterpretedOrchestrator{
		IsInitialisedFunc: func() bool {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.initialised
		},
		BuildRunnerFunc: func(context.Context, *annotator_dto.ProjectAnnotationResult, coordinator_dto.BuildGeneration) (templater_domain.ManifestRunnerPort, error) {
			f.mark("runner")
			f.mu.Lock()
			defer f.mu.Unlock()
			f.initialised = true
			return &fakeRunner{name: "runner"}, nil
		},
		MarkDirtyFunc: func(context.Context, *annotator_dto.ProjectAnnotationResult, coordinator_dto.BuildGeneration) error {
			f.mark("full")
			return nil
		},
		MarkComponentsDirtyFunc: func(context.Context, *annotator_dto.ProjectAnnotationResult, coordinator_dto.BuildGeneration) error {
			f.mark("targeted")
			return nil
		},
	}
}

func newTestPublisher(fakes *publisherFakes) *GenerationPublisher {
	return NewGenerationPublisher(GenerationPublisherDependencies{
		Orchestrator: fakes.orchestrator(),
		Runners:      fakes,
		Routes:       fakes,
		Views:        fakes,
		Notifier:     fakes,
	})
}

func full(seq uint64) GenerationUpdate {
	return NewFullUpdate(&annotator_dto.ProjectAnnotationResult{}, coordinator_dto.BuildGeneration{Seq: seq, Kind: coordinator_dto.RequestFull})
}

func targeted(seq uint64, paths ...string) GenerationUpdate {
	return newTargetedUpdate(&annotator_dto.ProjectAnnotationResult{}, coordinator_dto.BuildGeneration{Seq: seq, Kind: coordinator_dto.RequestTargeted}, paths, false)
}

func TestGenerationPublisher_FirstFullBuildInstallsRunnerAndRoutesTogether(t *testing.T) {
	t.Parallel()
	fakes := &publisherFakes{}
	publisher := newTestPublisher(fakes)

	outcome, err := publisher.Publish(t.Context(), full(1))

	require.NoError(t, err)
	assert.True(t, outcome.Applied)
	require.Len(t, fakes.installed, 1)
	assert.Same(t, fakes.installed[0], publisher.Runner())
	assert.Equal(t, []string{"routes-1"}, fakes.committed)
	assert.Equal(t, [][]string{nil}, fakes.notified, "browsers hear about the build once it is live")
}

func TestGenerationPublisher_StaleFullAfterTargetedIsDroppedAndAsksForAFullRebuild(t *testing.T) {
	t.Parallel()
	fakes := &publisherFakes{initialised: true}
	publisher := newTestPublisher(fakes)

	_, err := publisher.Publish(t.Context(), targeted(4, "pages/a.pk"))
	require.NoError(t, err)
	outcome, err := publisher.Publish(t.Context(), full(3))

	require.NoError(t, err)
	assert.False(t, outcome.Applied)
	assert.True(t, outcome.Superseded)
	assert.True(t, outcome.NeedsFullRebuild, "no applied full build covers generation 3's other changes")
	assert.Equal(t, []string{"targeted"}, fakes.marked)
	assert.Equal(t, [][]string{{"pages/a.pk"}}, fakes.notified, "a dropped generation does not notify")
}

func TestGenerationPublisher_StaleUpdateCoveredByANewerFullBuildNeedsNoRebuild(t *testing.T) {
	t.Parallel()
	fakes := &publisherFakes{initialised: true}
	publisher := newTestPublisher(fakes)

	_, err := publisher.Publish(t.Context(), full(5))
	require.NoError(t, err)
	outcome, err := publisher.Publish(t.Context(), targeted(4, "pages/a.pk"))

	require.NoError(t, err)
	assert.True(t, outcome.Superseded)
	assert.False(t, outcome.NeedsFullRebuild)
}

func TestGenerationPublisher_AppliedGenerationsStrictlyIncrease(t *testing.T) {
	t.Parallel()
	fakes := &publisherFakes{initialised: true}
	publisher := newTestPublisher(fakes)

	var applied []uint64
	for _, update := range []GenerationUpdate{full(2), targeted(4), full(3), targeted(6), full(5), full(7)} {
		outcome, err := publisher.Publish(t.Context(), update)
		require.NoError(t, err)
		if outcome.Applied {
			applied = append(applied, update.Generation.Seq)
		}
	}

	assert.Equal(t, []uint64{2, 4, 6, 7}, applied)
}

func TestGenerationPublisher_FailedRouteBuildKeepsTheOldRunnerAndRoutes(t *testing.T) {
	t.Parallel()
	fakes := &publisherFakes{}
	publisher := newTestPublisher(fakes)
	_, err := publisher.Publish(t.Context(), full(1))
	require.NoError(t, err)
	runner := publisher.Runner()

	fakes.mu.Lock()
	fakes.routeErr = errors.New("router build failed")
	fakes.mu.Unlock()
	_, err = publisher.Publish(t.Context(), full(2))

	require.ErrorContains(t, err, "router build failed")
	assert.Same(t, runner, publisher.Runner())
	assert.Equal(t, []string{"routes-1"}, fakes.committed, "the old routes keep serving")
	assert.Len(t, fakes.notified, 1, "a failed generation does not notify")
}

func TestGenerationPublisher_FailedRouteBuildOnTheFirstBuildInstallsNothing(t *testing.T) {
	t.Parallel()
	fakes := &publisherFakes{routeErr: errors.New("router build failed")}
	publisher := newTestPublisher(fakes)

	outcome, err := publisher.Publish(t.Context(), full(1))

	require.Error(t, err)
	assert.False(t, outcome.Applied)
	assert.Empty(t, fakes.installed)
	assert.Nil(t, publisher.Runner())
	assert.Empty(t, fakes.notified)
}

func TestGenerationPublisher_ConcurrentPublishIsSerialised(t *testing.T) {
	t.Parallel()
	fakes := &publisherFakes{initialised: true}
	publisher := newTestPublisher(fakes)

	var group sync.WaitGroup
	for index := range 50 {
		group.Go(func() {
			update := full(uint64(index + 1))
			if index%2 == 0 {
				update = targeted(uint64(index + 1))
			}
			_, err := publisher.Publish(t.Context(), update)
			assert.NoError(t, err)
		})
	}
	group.Wait()

	assert.False(t, fakes.overlapped.Load(), "two generations were applied at once")
}

func TestGenerationPublisher_RemovePageRebuildsRoutesUnderTheLock(t *testing.T) {
	t.Parallel()
	fakes := &publisherFakes{}
	publisher := newTestPublisher(fakes)
	_, err := publisher.Publish(t.Context(), full(1))
	require.NoError(t, err)

	require.NoError(t, publisher.removePage(t.Context(), "pages/old.pk"))

	assert.Equal(t, []string{"routes-1", "routes-2"}, fakes.committed)
}

func TestGenerationPublisher_PublishGivesUpWhenItsContextEndsBehindASlowBuild(t *testing.T) {
	t.Parallel()
	fakes := &publisherFakes{}
	orchestrator := fakes.orchestrator()
	started := make(chan struct{})
	unblock := make(chan struct{})
	orchestrator.BuildRunnerFunc = func(context.Context, *annotator_dto.ProjectAnnotationResult, coordinator_dto.BuildGeneration) (templater_domain.ManifestRunnerPort, error) {
		close(started)
		<-unblock
		return &fakeRunner{name: "runner"}, nil
	}
	publisher := NewGenerationPublisher(GenerationPublisherDependencies{Orchestrator: orchestrator, Runners: fakes, Routes: fakes, Views: fakes, Notifier: fakes})

	var group sync.WaitGroup
	group.Go(func() {
		_, err := publisher.Publish(t.Context(), full(1))
		assert.NoError(t, err)
	})
	<-started

	cause := errors.New("request abandoned")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(cause)
	_, err := publisher.Publish(ctx, full(2))
	require.ErrorIs(t, err, cause, "a caller stuck behind a slow build gives up with its ctx's cause")
	require.ErrorIs(t, publisher.removePage(ctx, "pages/a.pk"), cause)

	close(unblock)
	group.Wait()
}

func TestGenerationPublisher_RunnerDoesNotWaitForAPublication(t *testing.T) {
	t.Parallel()
	fakes := &publisherFakes{}
	orchestrator := fakes.orchestrator()
	started := make(chan struct{})
	unblock := make(chan struct{})
	orchestrator.BuildRunnerFunc = func(context.Context, *annotator_dto.ProjectAnnotationResult, coordinator_dto.BuildGeneration) (templater_domain.ManifestRunnerPort, error) {
		close(started)
		<-unblock
		return &fakeRunner{name: "runner"}, nil
	}
	publisher := NewGenerationPublisher(GenerationPublisherDependencies{Orchestrator: orchestrator})

	var group sync.WaitGroup
	group.Go(func() {
		_, err := publisher.Publish(t.Context(), full(1))
		assert.NoError(t, err)
	})
	<-started

	assert.Nil(t, publisher.Runner(), "a request is answered at once, before the first runner exists")
	close(unblock)
	group.Wait()
	assert.NotNil(t, publisher.Runner())
}

func TestGenerationPublisher_RejectsAnUpdateWithoutAResult(t *testing.T) {
	t.Parallel()
	publisher := newTestPublisher(&publisherFakes{})

	_, err := publisher.Publish(t.Context(), GenerationUpdate{Generation: coordinator_dto.BuildGeneration{Seq: 1}})

	require.ErrorIs(t, err, errNilBuildResult)
}

func TestGenerationPublisher_AnOlderBuildCannotBringBackARemovedPage(t *testing.T) {
	t.Parallel()
	fakes := &publisherFakes{}
	orchestrator := fakes.orchestrator()
	var removals []string
	orchestrator.RemoveComponentFunc = func(_ context.Context, relPath string) {
		fakes.mu.Lock()
		defer fakes.mu.Unlock()
		removals = append(removals, relPath)
	}
	publisher := NewGenerationPublisher(GenerationPublisherDependencies{Orchestrator: orchestrator, Runners: fakes, Routes: fakes, Views: fakes, Notifier: fakes})
	_, err := publisher.Publish(t.Context(), full(1))
	require.NoError(t, err)

	require.NoError(t, publisher.removePage(t.Context(), "pages/old.pk"))
	_, err = publisher.Publish(t.Context(), full(2))
	require.NoError(t, err)

	assert.Equal(t, []string{"pages/old.pk", "pages/old.pk"}, removals, "a build still carrying the page has it removed again")
	assert.Contains(t, fakes.notified, []string{"pages/old.pk"}, "browsers hear about the removal")

	publisher.restorePage("pages/old.pk")
	_, err = publisher.Publish(t.Context(), full(3))
	require.NoError(t, err)
	assert.Len(t, removals, 2, "a page created again is served again")
}

func TestGenerationPublisher_FailedMarkDirtyLeavesTheGenerationUnapplied(t *testing.T) {
	t.Parallel()
	fakes := &publisherFakes{initialised: true}
	orchestrator := fakes.orchestrator()
	markErr := errors.New("mark failed")
	orchestrator.MarkDirtyFunc = func(context.Context, *annotator_dto.ProjectAnnotationResult, coordinator_dto.BuildGeneration) error {
		return markErr
	}
	orchestrator.MarkComponentsDirtyFunc = func(context.Context, *annotator_dto.ProjectAnnotationResult, coordinator_dto.BuildGeneration) error {
		return markErr
	}
	publisher := NewGenerationPublisher(GenerationPublisherDependencies{Orchestrator: orchestrator, Runners: fakes, Routes: fakes, Views: fakes, Notifier: fakes})

	fullOutcome, fullErr := publisher.Publish(t.Context(), full(1))
	targetedOutcome, targetedErr := publisher.Publish(t.Context(), targeted(2))

	require.ErrorIs(t, fullErr, markErr)
	require.ErrorIs(t, targetedErr, markErr)
	assert.False(t, fullOutcome.Applied)
	assert.False(t, targetedOutcome.Applied)
	assert.Empty(t, fakes.notified, "nothing is announced for an update that was not applied")
}

func TestGenerationPublisher_BuildRunnerFailureInstallsNothing(t *testing.T) {
	t.Parallel()
	fakes := &publisherFakes{}
	orchestrator := fakes.orchestrator()
	buildErr := errors.New("compile failed")
	orchestrator.BuildRunnerFunc = func(context.Context, *annotator_dto.ProjectAnnotationResult, coordinator_dto.BuildGeneration) (templater_domain.ManifestRunnerPort, error) {
		return nil, buildErr
	}
	publisher := NewGenerationPublisher(GenerationPublisherDependencies{Orchestrator: orchestrator, Runners: fakes, Routes: fakes, Views: fakes, Notifier: fakes})

	outcome, err := publisher.Publish(t.Context(), full(1))

	require.ErrorIs(t, err, buildErr)
	assert.False(t, outcome.Applied)
	assert.Empty(t, fakes.installed)
	assert.Nil(t, publisher.Runner())
}

func TestGenerationPublisher_RoutesWithoutStoreViewsFail(t *testing.T) {
	t.Parallel()
	fakes := &publisherFakes{}
	publisher := NewGenerationPublisher(GenerationPublisherDependencies{Orchestrator: fakes.orchestrator(), Runners: fakes, Routes: fakes})

	_, err := publisher.Publish(t.Context(), full(1))

	require.ErrorIs(t, err, errNoStoreViews)
	assert.Empty(t, fakes.installed, "the runner is not installed without its routes")
}

func TestGenerationPublisher_TargetedBuildWithoutRouteReloadKeepsTheRoutes(t *testing.T) {
	t.Parallel()
	fakes := &publisherFakes{}
	publisher := newTestPublisher(fakes)
	_, err := publisher.Publish(t.Context(), full(1))
	require.NoError(t, err)

	outcome, err := publisher.Publish(t.Context(), targeted(2, "pages/a.pk"))

	require.NoError(t, err)
	assert.True(t, outcome.Applied)
	assert.Equal(t, []string{"routes-1"}, fakes.committed, "routes are rebuilt only when asked")
	assert.Equal(t, []string{"pages/a.pk"}, fakes.notified[len(fakes.notified)-1])
}

func TestGenerationPublisher_UpdatesWithoutAGenerationAreNeverStale(t *testing.T) {
	t.Parallel()
	fakes := &publisherFakes{}
	publisher := newTestPublisher(fakes)
	_, err := publisher.Publish(t.Context(), full(5))
	require.NoError(t, err)

	outcome, err := publisher.Publish(t.Context(), NewFullUpdate(&annotator_dto.ProjectAnnotationResult{}, coordinator_dto.BuildGeneration{}))

	require.NoError(t, err)
	assert.True(t, outcome.Applied)
}

type failingRouteCommit struct {
	discarded *atomic.Bool
}

func (failingRouteCommit) Commit(context.Context) error { return errRouteCommitFailed }

func (c failingRouteCommit) Discard() { c.discarded.Store(true) }

type failingRoutes struct {
	discarded *atomic.Bool
}

func (r failingRoutes) PrepareRoutes(context.Context, templater_domain.ManifestStoreView) (RouteCommit, error) {
	return failingRouteCommit(r), nil
}

type failingViews struct{}

func (failingViews) StoreView(templater_domain.ManifestRunnerPort) (templater_domain.ManifestStoreView, error) {
	return nil, errStoreViewFailed
}

func TestGenerationPublisher_AFailedCommitDiscardsThePreparedRouter(t *testing.T) {
	t.Parallel()
	fakes := &publisherFakes{}
	discarded := &atomic.Bool{}
	publisher := NewGenerationPublisher(GenerationPublisherDependencies{Orchestrator: fakes.orchestrator(), Runners: fakes, Routes: failingRoutes{discarded: discarded}, Views: fakes, Notifier: fakes})

	outcome, err := publisher.Publish(t.Context(), full(1))

	require.ErrorIs(t, err, errRouteCommitFailed)
	assert.True(t, discarded.Load(), "the router that cannot serve is released")
	assert.True(t, outcome.Applied, "the runner was installed, so older updates must not replace it")
	assert.Empty(t, fakes.notified)
}

func TestGenerationPublisher_AFailedStoreViewInstallsNothing(t *testing.T) {
	t.Parallel()
	fakes := &publisherFakes{}
	publisher := NewGenerationPublisher(GenerationPublisherDependencies{Orchestrator: fakes.orchestrator(), Runners: fakes, Routes: fakes, Views: failingViews{}, Notifier: fakes})

	outcome, err := publisher.Publish(t.Context(), full(1))

	require.ErrorIs(t, err, errStoreViewFailed)
	assert.False(t, outcome.Applied)
	assert.Empty(t, fakes.installed)
}
