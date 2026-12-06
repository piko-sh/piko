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
	"fmt"
	"maps"
	"slices"
	"sync"

	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/templater/templater_domain"
)

var (
	// errNoStoreViews reports a publisher with a router but no way to view a runner's
	// manifest.
	errNoStoreViews = errors.New("generation publisher has routes but no store view factory")

	// errNilBuildResult reports an update that carries no build result.
	errNilBuildResult = errors.New("generation update has no build result")
)

// GenerationPublisher serialises interpreted build updates and notifies browsers after
// publication.
//
// A numbered update at or below the last applied generation is dropped. The caller
// requests a full rebuild if the dropped update may contain changes the last full build
// did not cover.
//
// Initial publication prepares routes before installing the runner. Later builds update
// the existing runner before reloading routes. A failed route commit leaves the previous
// router installed.
type GenerationPublisher struct {
	// orchestrator turns build results into runnable code.
	orchestrator InterpretedBuildOrchestrator

	// runners installs the runner when a renderer is configured.
	runners RunnerInstaller

	// routes prepares routers when route installation is enabled.
	routes RouteInstaller

	// views gives routers their view of a runner's manifest.
	views StoreViewFactory

	// notifier announces successful rebuilds when browser notifications are enabled.
	notifier RebuildNotifier

	// runner is the installed runner under stateMu.
	runner templater_domain.ManifestRunnerPort

	// gate serialises publication and lets a waiting caller leave on cancellation.
	gate chan struct{}

	// removed tracks deleted pages under stateMu until a create or write event restores
	// them.
	removed map[string]struct{}

	// applied is the last generation applied under gate.
	applied coordinator_dto.BuildGeneration

	// lastFull is the last full generation applied under gate.
	lastFull coordinator_dto.BuildGeneration

	// stateMu protects runner and removed. Calls to external services run outside the lock.
	stateMu sync.Mutex
}

// NewGenerationPublisher creates a publisher with nothing applied yet.
//
// Takes dependencies (GenerationPublisherDependencies) which provides the ports.
//
// Returns *GenerationPublisher which publishes build results.
func NewGenerationPublisher(dependencies GenerationPublisherDependencies) *GenerationPublisher {
	return &GenerationPublisher{
		orchestrator: dependencies.Orchestrator,
		runners:      dependencies.Runners,
		routes:       dependencies.Routes,
		views:        dependencies.Views,
		notifier:     dependencies.Notifier,
		runner:       nil,
		gate:         make(chan struct{}, 1),
		removed:      make(map[string]struct{}),
		applied:      coordinator_dto.BuildGeneration{},
		lastFull:     coordinator_dto.BuildGeneration{},
		stateMu:      sync.Mutex{},
	}
}

// GenerationPublisherDependencies holds the ports a GenerationPublisher drives.
type GenerationPublisherDependencies struct {
	// Orchestrator turns build results into runnable code.
	Orchestrator InterpretedBuildOrchestrator

	// Runners installs the runner when a renderer is configured.
	Runners RunnerInstaller

	// Routes prepares routers when route installation is enabled.
	Routes RouteInstaller

	// Views provides the runner's manifest for route preparation and is required when Routes
	// is set.
	Views StoreViewFactory

	// Notifier announces successful rebuilds when browser notifications are enabled.
	Notifier RebuildNotifier
}

// Publish applies a full or targeted update and notifies browsers after a successful
// commit.
//
// The first full build prepares routes before installing its runner. Later full builds
// refresh routes. Targeted builds refresh routes when requested. A route failure after
// code changes still advances the applied generation.
//
// Takes update (GenerationUpdate) which is the build to publish.
//
// Returns PublishOutcome which records whether the update changed live code or was
// superseded.
// Returns error when the result is missing, waiting is cancelled or publication fails.
func (p *GenerationPublisher) Publish(ctx context.Context, update GenerationUpdate) (PublishOutcome, error) {
	if update.Result == nil {
		return PublishOutcome{}, errNilBuildResult
	}
	if err := p.acquire(ctx); err != nil {
		return PublishOutcome{}, err
	}
	defer p.release()

	if p.isStale(update.Generation) {
		return PublishOutcome{
			Applied:          false,
			Superseded:       true,
			NeedsFullRebuild: update.Generation.NewerThan(p.lastFull),
		}, nil
	}

	changed, err := p.apply(ctx, update)
	if changed {
		p.recordApplied(update)
	}
	if err != nil {
		return PublishOutcome{Applied: changed, Superseded: false, NeedsFullRebuild: false}, err
	}
	if p.notifier != nil {
		p.notifier.NotifyRebuildComplete(ctx, update.ChangedPaths)
	}
	return PublishOutcome{Applied: true, Superseded: false, NeedsFullRebuild: false}, nil
}

// Runner returns the installed runner without waiting for a publication in progress.
//
// Returns templater_domain.ManifestRunnerPort which holds the installed runner, or is nil
// before the initial runner is installed.
//
// Concurrency: Readers may retrieve the runner during publication.
func (p *GenerationPublisher) Runner() templater_domain.ManifestRunnerPort {
	p.stateMu.Lock()
	defer p.stateMu.Unlock()
	return p.runner
}

// removePage records a deletion and removes the page from the active runner and routes.
//
// The deletion applies to subsequent builds until restorePage clears it.
//
// Takes relPath (string) which is the removed page's project-relative path.
//
// Returns error when waiting is cancelled or the replacement routes cannot be installed.
//
// Concurrency: Runner and route changes share the publication gate with rebuilds.
func (p *GenerationPublisher) removePage(ctx context.Context, relPath string) error {
	p.stateMu.Lock()
	p.removed[relPath] = struct{}{}
	p.stateMu.Unlock()

	if err := p.acquire(ctx); err != nil {
		return err
	}
	defer p.release()

	if !p.orchestrator.IsInitialised() {
		return nil
	}
	p.orchestrator.RemoveComponent(ctx, relPath)
	if err := p.reloadRoutes(ctx); err != nil {
		return err
	}
	if p.notifier != nil {
		p.notifier.NotifyRebuildComplete(ctx, []string{relPath})
	}
	return nil
}

// restorePage reports that a removed page exists again, so builds may serve it.
//
// Takes relPath (string) which is the page's project-relative path.
//
// Concurrency: The state lock protects the removal record during publication.
func (p *GenerationPublisher) restorePage(relPath string) {
	p.stateMu.Lock()
	delete(p.removed, relPath)
	p.stateMu.Unlock()
}

// acquire takes the publication gate, giving up when ctx ends first.
//
// Returns error which is ctx's cause when it ended before or while waiting.
func (p *GenerationPublisher) acquire(ctx context.Context) error {
	select {
	case p.gate <- struct{}{}:
	case <-ctx.Done():
		return fmt.Errorf("waiting to publish a generation: %w", context.Cause(ctx))
	}
	if ctx.Err() != nil {
		p.release()
		return fmt.Errorf("waiting to publish a generation: %w", context.Cause(ctx))
	}
	return nil
}

// release returns the publication gate.
func (p *GenerationPublisher) release() {
	<-p.gate
}

// dropRemovedPages removes pages still marked as deleted from the runner and preserves
// the shared build result.
//
// Concurrency: The publisher snapshots deletions under the state lock before calling the
// orchestrator.
func (p *GenerationPublisher) dropRemovedPages(ctx context.Context) {
	p.stateMu.Lock()
	removed := slices.Sorted(maps.Keys(p.removed))
	p.stateMu.Unlock()
	for _, relPath := range removed {
		p.orchestrator.RemoveComponent(ctx, relPath)
	}
}

// isStale reports whether a generation is no newer than the last applied one. Results
// without a generation are never stale.
//
// Takes generation (coordinator_dto.BuildGeneration) which is the update's generation.
//
// Returns bool which is true when the update must be dropped.
func (p *GenerationPublisher) isStale(generation coordinator_dto.BuildGeneration) bool {
	return !generation.IsZero() && !p.applied.IsZero() && !generation.NewerThan(p.applied)
}

// apply runs the update's apply step.
//
// Takes update (GenerationUpdate) which is the build to apply.
//
// Returns bool which is true once the served code has changed.
// Returns error when the step fails.
func (p *GenerationPublisher) apply(ctx context.Context, update GenerationUpdate) (bool, error) {
	switch {
	case update.Targeted:
		return p.applyTargeted(ctx, update)
	case !p.orchestrator.IsInitialised():
		return p.applyInitial(ctx, update)
	default:
		return p.applyIncremental(ctx, update)
	}
}

// applyInitial builds the first runner, prepares its routes and installs the runner
// before committing the routes.
//
// Takes update (GenerationUpdate) which is the first full build.
//
// Returns bool which reports whether the runner was installed, even if the route commit
// failed.
// Returns error when building the runner or preparing or committing its routes fails.
//
// Concurrency: The caller holds the publication gate. The state lock protects the
// installed runner.
func (p *GenerationPublisher) applyInitial(ctx context.Context, update GenerationUpdate) (bool, error) {
	runner, err := p.orchestrator.BuildRunner(ctx, update.Result, update.Generation)
	if err != nil {
		return false, fmt.Errorf("building the interpreted runner: %w", err)
	}
	p.dropRemovedPages(ctx)
	routes, err := p.prepareRoutes(ctx, runner)
	if err != nil {
		return false, err
	}
	if p.runners != nil {
		p.runners.SetRunner(runner)
	}
	p.stateMu.Lock()
	p.runner = runner
	p.stateMu.Unlock()
	return true, p.commitRoutes(ctx, routes)
}

// applyIncremental marks a later full build's code dirty, compiles it ahead of requests
// and rebuilds the routes so new and removed pages are routed.
//
// Takes update (GenerationUpdate) which is the full build.
//
// Returns bool which is true once the code is marked dirty.
// Returns error when the code cannot be marked dirty or the routes cannot be rebuilt.
func (p *GenerationPublisher) applyIncremental(ctx context.Context, update GenerationUpdate) (bool, error) {
	if err := p.orchestrator.MarkDirty(ctx, update.Result, update.Generation); err != nil {
		return false, fmt.Errorf("marking components dirty: %w", err)
	}
	p.dropRemovedPages(ctx)
	p.recompile(ctx)
	return true, p.reloadRoutes(ctx)
}

// applyTargeted marks a targeted build's components dirty, compiles them ahead of
// requests and, when asked, rebuilds the routes.
//
// Takes update (GenerationUpdate) which is the targeted build.
//
// Returns bool which is true once the code is marked dirty.
// Returns error when the code cannot be marked dirty or the routes cannot be rebuilt.
func (p *GenerationPublisher) applyTargeted(ctx context.Context, update GenerationUpdate) (bool, error) {
	if err := p.orchestrator.MarkComponentsDirty(ctx, update.Result, update.Generation); err != nil {
		return false, fmt.Errorf("marking components dirty after a targeted build: %w", err)
	}
	p.dropRemovedPages(ctx)
	p.recompile(ctx)
	if !update.ReloadRoutes {
		return true, nil
	}
	return true, p.reloadRoutes(ctx)
}

// recompile attempts to compile dirty components before requests arrive. Failures are
// logged and retried on request.
func (p *GenerationPublisher) recompile(ctx context.Context) {
	if err := p.orchestrator.ProactiveRecompile(ctx); err != nil {
		_, l := logger_domain.From(ctx, log)
		l.Error(ctx, "Proactive recompile failed", logger_domain.Error(err))
	}
}

// reloadRoutes rebuilds the router over the installed runner and swaps it in.
//
// Returns error when the router cannot be built or installed.
func (p *GenerationPublisher) reloadRoutes(ctx context.Context) error {
	runner := p.Runner()
	if runner == nil {
		return nil
	}
	routes, err := p.prepareRoutes(ctx, runner)
	if err != nil {
		return err
	}
	return p.commitRoutes(ctx, routes)
}

// prepareRoutes builds a router for runner without serving it.
//
// Takes runner (templater_domain.ManifestRunnerPort) which holds the manifest.
//
// Returns preparedRoutes which is empty when there is no router.
// Returns error when the router cannot be built.
func (p *GenerationPublisher) prepareRoutes(ctx context.Context, runner templater_domain.ManifestRunnerPort) (preparedRoutes, error) {
	if p.routes == nil {
		return preparedRoutes{commit: nil}, nil
	}
	if p.views == nil {
		return preparedRoutes{commit: nil}, errNoStoreViews
	}
	store, err := p.views.StoreView(runner)
	if err != nil {
		return preparedRoutes{commit: nil}, fmt.Errorf("viewing the runner's manifest: %w", err)
	}
	commit, err := p.routes.PrepareRoutes(ctx, store)
	if err != nil {
		return preparedRoutes{commit: nil}, fmt.Errorf("building routes: %w", err)
	}
	return preparedRoutes{commit: commit}, nil
}

// commitRoutes swaps a prepared router in.
//
// Takes routes (preparedRoutes) which is the router to serve.
//
// Returns error when the router can no longer be installed.
func (*GenerationPublisher) commitRoutes(ctx context.Context, routes preparedRoutes) error {
	if routes.commit == nil {
		return nil
	}
	if err := routes.commit.Commit(ctx); err != nil {
		routes.discard()
		return fmt.Errorf("installing routes: %w", err)
	}
	return nil
}

// recordApplied remembers an applied update's generation.
//
// Takes update (GenerationUpdate) which was applied.
func (p *GenerationPublisher) recordApplied(update GenerationUpdate) {
	if update.Generation.IsZero() {
		return
	}
	p.applied = update.Generation
	if !update.Targeted {
		p.lastFull = update.Generation
	}
}
