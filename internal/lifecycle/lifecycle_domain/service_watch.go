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
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"piko.sh/piko/internal/sourceset/sourceset_domain"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/assetprofile/assetprofile_domain"
	"piko.sh/piko/internal/coordinator/coordinator_domain"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/lifecycle/lifecycle_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/pathutil"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/wdk/clock"
	"piko.sh/piko/wdk/goroutine"
)

// watchLoop processes file change events from the watcher channel until the context is
// cancelled or the stop signal is received.
//
// Takes events (<-chan lifecycle_dto.FileEvent) which provides file change events from
// the file watcher.
func (ls *lifecycleService) watchLoop(ctx context.Context, events <-chan lifecycle_dto.FileEvent) {
	ctx, span, l := log.Span(ctx, "watchLoop")
	defer span.End()
	defer goroutine.RecoverPanic(ctx, "lifecycle.watchLoop")

	l.Internal(ctx, "File watch loop started.")
	defer l.Internal(ctx, "File watch loop finished.")

	for {
		select {
		case <-ctx.Done():
			l.Trace(ctx, "Context done, exiting watch loop.")
			return
		case <-ls.stopChan:
			l.Trace(ctx, "Stop signal received, exiting watch loop.")
			return
		case event, ok := <-events:
			if !ok {
				l.Trace(ctx, "Events channel closed, exiting watch loop.")
				return
			}
			l.Trace(ctx, "Received file event", logger_domain.String(fieldPath, event.Path))
			ls.handleFileEvent(ctx, event, false)
		}
	}
}

// fileEvent holds the data needed to process a file change event.
type fileEvent struct {
	// relPath is the file path relative to the project root.
	relPath string

	// artefactID is the unique identifier for the asset artefact in the registry.
	artefactID string

	// event is the file event being processed.
	event lifecycle_dto.FileEvent
}

// handleFileEvent routes file changes to the appropriate handler.
//
// The initial scan skips schema generation. After generation, the watcher briefly ignores
// events for the files just written or removed.
//
// Takes event (lifecycle_dto.FileEvent) which describes the file system event.
// Takes initialSeed (bool) which indicates whether this is part of the initial scan.
func (ls *lifecycleService) handleFileEvent(ctx context.Context, event lifecycle_dto.FileEvent, initialSeed bool) {
	ctx, span, _ := log.Span(ctx, "handleFileEvent",
		logger_domain.String(fieldPath, event.Path),
		logger_domain.Bool("initialSeed", initialSeed),
	)
	defer span.End()

	if !initialSeed && ls.maybeHandleStyleDependencyChange(ctx, event) {
		return
	}

	change, ok := ls.buildFileEvent(ctx, event)
	if !ok {
		return
	}

	if ls.isGeneratedEcho(change.relPath) {
		_, l := logger_domain.From(ctx, log)
		l.Trace(ctx, "Ignoring an event for a file a schema regeneration just wrote",
			logger_domain.String(fieldPath, change.relPath))
		return
	}

	if ls.sourceClassifier().IsSchemaSource(change.relPath) {
		if !initialSeed {
			ls.handleSchemaChange(ctx, change)
		}
		return
	}

	if ls.sourceClassifier().IsCoreSource(change.relPath) {
		ls.handleCoreSourceChange(ctx, change, initialSeed)
		return
	}

	ls.handleAssetChange(ctx, change)
}

// maybeHandleStyleDependencyChange rebuilds components that import the changed
// stylesheet.
//
// The style lookup reads the coordinator's record, and queued rebuilds are tracked by
// rebuildWG.
//
// Takes event (lifecycle_dto.FileEvent) which describes the file system event.
//
// Returns bool which is true when the event was handled as a stylesheet dependency
// change.
func (ls *lifecycleService) maybeHandleStyleDependencyChange(ctx context.Context, event lifecycle_dto.FileEvent) bool {
	if !pathutil.HasSuffixFold(event.Path, ".css") {
		return false
	}
	importers := ls.importersOfStyle(event.Path)
	if len(importers) == 0 {
		return false
	}

	ctx, l := logger_domain.From(ctx, log)
	l.Internal(ctx, "Imported stylesheet changed, rebuilding importing components",
		logger_domain.String(fieldPath, event.Path),
		logger_domain.Int("importer_count", len(importers)))

	if ls.interpretedOrchestrator != nil && ls.interpretedOrchestrator.IsInitialised() && ls.coordinatorService != nil {
		cssRelPath := event.Path
		if rel, err := ls.fs.Rel(ls.pathsConfig.BaseDir, event.Path); err == nil {
			cssRelPath = filepath.ToSlash(rel)
		}
		ls.targetedRebuildBatcher().addStyleChange(ctx, cssRelPath, importers)
		return true
	}

	if ls.coordinatorService != nil {
		ls.RequestRebuild(ctx, fmt.Sprintf("style-change:%s", event.Path))
		return true
	}

	return false
}

// buildFileEvent resolves the paths needed to process a file event.
//
// Takes event (lifecycle_dto.FileEvent) which contains the file event details.
//
// Returns fileEvent which holds the event with its resolved paths.
// Returns bool which is false if the event should be skipped.
func (ls *lifecycleService) buildFileEvent(ctx context.Context, event lifecycle_dto.FileEvent) (fileEvent, bool) {
	ctx, l := logger_domain.From(ctx, log)
	relPath, err := ls.fs.Rel(ls.pathsConfig.BaseDir, event.Path)
	if err != nil {
		l.Warn(ctx, "Failed to compute relative path", logger_domain.Error(err))
		return fileEvent{}, false
	}
	relPathSlash := filepath.ToSlash(relPath)

	if !ls.sourceClassifier().IsRelevant(relPathSlash) {
		l.Trace(ctx, "Ignoring event for irrelevant file")
		return fileEvent{}, false
	}

	moduleName := ""
	if ls.resolver != nil {
		moduleName = ls.resolver.GetModuleName()
	}

	return fileEvent{
		event:      event,
		relPath:    relPathSlash,
		artefactID: moduleName + "/" + relPathSlash,
	}, true
}

// handleCoreSourceChange processes changes to core source files (.pk, etc.).
//
// Calls may run concurrently. A separate goroutine batches targeted rebuilds.
//
// In interpreted mode with an initialised orchestrator, this triggers a targeted rebuild
// that only re-annotates and regenerates the changed component and its transitive
// dependents. A change to a user Go package instead invalidates the interpreter's
// compiled user packages and requests a full rebuild. Otherwise it falls back to a full
// coordinator rebuild.
//
// Takes change (fileEvent) which provides the file event and its resolved paths.
// Takes initialSeed (bool) which reports whether startup discovery is in progress.
func (ls *lifecycleService) handleCoreSourceChange(ctx context.Context, change fileEvent, initialSeed bool) {
	ctx, l := logger_domain.From(ctx, log)

	ls.updateBuildContext(ctx, change.event, change.relPath)

	ext := strings.ToLower(filepath.Ext(change.relPath))
	if ext == ".pkc" && !initialSeed {
		l.Trace(ctx, "PKC file changed, upserting artefact for recompilation.")
		ls.clearComponentCacheIfNeeded(ctx, change)
		ls.upsertAssetArtefact(ctx, change)
	}

	if initialSeed {
		return
	}

	if ls.interpretedOrchestrator != nil && needsFreshInterpreter(change.relPath) {
		ls.handleUserPackageChange(ctx, change.relPath)
		return
	}

	isPage := pathutil.HasSuffixFold(change.relPath, ".pk")
	isPageRemoval := isPage && isRemovalEvent(change.event.Type)
	isPageCreate := isPage && change.event.Type == lifecycle_dto.FileEventTypeCreate
	if isPage && !isPageRemoval && ls.publisher != nil {
		ls.publisher.restorePage(change.relPath)
	}

	if ls.interpretedOrchestrator != nil && ls.interpretedOrchestrator.IsInitialised() && ls.coordinatorService != nil {
		if isPageRemoval {
			ls.handlePageRemoval(ctx, change.relPath)
			return
		}
		ls.targetedRebuildBatcher().addChange(ctx, change.relPath, change.relPath, isPageCreate)
		return
	}

	if isPageRemoval {
		ls.forgetComponentStyles(change.relPath)
	}

	if ls.coordinatorService != nil {
		l.Trace(ctx, "Core source file changed, requesting rebuild.")
		ls.RequestRebuild(ctx, fmt.Sprintf("file-change:%s", change.relPath))
	}
}

// handleUserPackageChange responds to an edit of a user-written Go package in interpreted
// mode. The interpreter keeps every compiled package registered for the life of its pool,
// so the orchestrator is told to rebuild with a fresh pool and a full rebuild is
// requested.
//
// Takes relPath (string) which is the project-relative path of the changed Go file.
func (ls *lifecycleService) handleUserPackageChange(ctx context.Context, relPath string) {
	ctx, l := logger_domain.From(ctx, log)
	l.Internal(ctx, "User Go package changed, rebuilding with a fresh interpreter",
		logger_domain.String(fieldPath, relPath))

	ls.interpretedOrchestrator.InvalidateUserPackages()
	ls.RequestRebuild(ctx, fmt.Sprintf("user-package-change:%s", relPath))
}

// handlePageRemoval cleans up after a removed or renamed-away .pk page.
//
// It drops the component's stale CSS @import dependency entry and, in dev-i mode, reloads
// the router so the removed page's route disappears and any page created by the matching
// rename registers. The entry point itself was already dropped by updateBuildContext.
//
// Takes relPath (string) which is the project-relative path of the removed page (e.g.
// "pages/old.pk").
func (ls *lifecycleService) handlePageRemoval(ctx context.Context, relPath string) {
	ctx, l := logger_domain.From(ctx, log)
	l.Internal(ctx, "Page removed, cleaning up dependencies and reloading routes",
		logger_domain.String(fieldPath, relPath))

	ls.forgetComponentStyles(relPath)

	if ls.publisher != nil {
		if err := ls.publisher.removePage(ctx, relPath); err != nil {
			l.Error(ctx, "Failed to reload routes after a page was removed", logger_domain.Error(err))
		}
	}
}

// handleAssetChange processes changes to asset files.
//
// Takes change (fileEvent) which provides the file event and its resolved paths.
func (ls *lifecycleService) handleAssetChange(ctx context.Context, change fileEvent) {
	ctx, l := logger_domain.From(ctx, log)

	l.Trace(ctx, "Asset file changed, processing via orchestrator pipeline.")

	switch change.event.Type {
	case lifecycle_dto.FileEventTypeCreate, lifecycle_dto.FileEventTypeWrite:
		ls.upsertAssetArtefact(ctx, change)
	case lifecycle_dto.FileEventTypeRemove, lifecycle_dto.FileEventTypeRename:
		ls.deleteAssetArtefact(ctx, change)
	default:
		l.Warn(ctx, "Unknown file event type for asset change",
			logger_domain.Int("event_type", int(change.event.Type)),
			logger_domain.String("path", change.event.Path))
		return
	}

	ls.clearSvgCacheIfNeeded(ctx, change)

	ls.notifyAssetReload(ctx, change.relPath)
}

// notifyAssetReload broadcasts a build-completion event so the browser live-reloads after
// an asset is reprocessed.
//
// It is a no-op outside dev and dev-i modes, where the notifier is nil.
//
// Takes relPath (string) which is the project-relative path of the changed asset (e.g.
// "lib/icon.svg").
func (ls *lifecycleService) notifyAssetReload(ctx context.Context, relPath string) {
	if ls.devEventNotifier == nil {
		return
	}
	ls.devEventNotifier.NotifyRebuildComplete(ctx, []string{relPath})
}

// clearSvgCacheIfNeeded clears the SVG cache when the changed file is an SVG.
//
// Takes change (fileEvent) which provides the file event and artefact ID.
func (ls *lifecycleService) clearSvgCacheIfNeeded(ctx context.Context, change fileEvent) {
	if ls.renderRegistryPort == nil {
		return
	}
	ext := strings.ToLower(filepath.Ext(change.event.Path))
	if ext == ".svg" {
		ls.renderRegistryPort.ClearSvgCache(ctx, change.artefactID)
	}
}

// clearComponentCacheIfNeeded clears the component cache for PKC files.
//
// Takes change (fileEvent) which provides the file event and relative path.
func (ls *lifecycleService) clearComponentCacheIfNeeded(ctx context.Context, change fileEvent) {
	if ls.renderRegistryPort == nil {
		return
	}
	ext := strings.ToLower(filepath.Ext(change.event.Path))
	if ext == ".pkc" {
		ctx, l := logger_domain.From(ctx, log)

		tagName := strings.TrimSuffix(filepath.Base(change.relPath), ext)
		l.Trace(ctx, "Clearing component cache for PKC file",
			logger_domain.String("tagName", tagName))
		ls.renderRegistryPort.ClearComponentCache(ctx, tagName)
	}
}

// upsertAssetArtefact creates or updates an asset while preserving its existing desired
// profiles.
//
// Takes change (fileEvent) which provides the file event and its resolved paths.
func (ls *lifecycleService) upsertAssetArtefact(ctx context.Context, change fileEvent) {
	ctx, l := logger_domain.From(ctx, log)

	if ls.registryBlobsReadOnly {
		l.Trace(ctx, "Registry blobs are read-only; skipping asset upsert (served from the embedded base)",
			logger_domain.String(fieldPath, change.relPath))
		return
	}

	file, err := ls.fs.Open(change.event.Path)
	if errors.Is(err, fs.ErrNotExist) {
		l.Trace(ctx, "Asset file no longer exists, ignoring the event (likely an editor or tool temporary file)",
			logger_domain.String(fieldPath, change.relPath))
		return
	}
	if err != nil {
		l.Error(ctx, "Failed to read updated asset file", logger_domain.Error(err))
		return
	}
	defer func() { _ = file.Close() }()

	profiles := assetprofile_domain.GetProfilesForFile(change.artefactID, ResolverModuleName(ls.resolver))
	normalisedID := assetprofile_domain.NormaliseAssetArtefactID(change.artefactID)
	_, err = ls.registryService.UpsertArtefact(ctx, normalisedID, change.relPath, file, "local_disk_cache", profiles,
		registry_domain.WithProfileMerge())
	if err != nil {
		l.Error(ctx, "Failed to upsert asset artefact", logger_domain.Error(err))
	}
}

// deleteAssetArtefact removes an asset artefact from the registry.
//
// Takes change (fileEvent) which provides the file event and artefact ID.
func (ls *lifecycleService) deleteAssetArtefact(ctx context.Context, change fileEvent) {
	ctx, l := logger_domain.From(ctx, log)

	normalisedID := assetprofile_domain.NormaliseAssetArtefactID(change.artefactID)
	err := ls.registryService.DeleteArtefact(ctx, normalisedID)
	if err != nil && !errors.Is(err, registry_domain.ErrArtefactNotFound) {
		l.Error(ctx, "Failed to delete asset artefact", logger_domain.Error(err))
	}
}

// updateBuildContext adds or removes entry points based on file events.
//
// Takes event (lifecycle_dto.FileEvent) which specifies the file system event that
// happened.
// Takes relPath (string) which is the path to the affected file, relative to the project
// root.
//
// Concurrency: A mutex protects build-context updates.
func (ls *lifecycleService) updateBuildContext(ctx context.Context, event lifecycle_dto.FileEvent, relPath string) {
	if ls.resolver == nil || !pathutil.HasSuffixFold(relPath, ".pk") {
		return
	}

	entryPoint, _, ok, err := ls.sourceClassifier().Classify(relPath)
	if err != nil {
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "Ignoring a source file whose name is not a valid entry point",
			logger_domain.String(fieldPath, relPath), logger_domain.Error(err))
		return
	}
	if !ok {
		return
	}

	ls.mu.Lock()
	defer ls.mu.Unlock()

	switch event.Type {
	case lifecycle_dto.FileEventTypeCreate:
		ls.addEntryPointIfNotExists(ctx, entryPoint)
	case lifecycle_dto.FileEventTypeRemove, lifecycle_dto.FileEventTypeRename:
		ls.removeEntryPoint(entryPoint.Path)
	case lifecycle_dto.FileEventTypeWrite:
	default:
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "Unknown file event type for component change",
			logger_domain.Int("event_type", int(event.Type)),
			logger_domain.String("path", entryPoint.Path))
	}
}

// addEntryPointIfNotExists adds an entry point if it is not already present.
//
// Callers must hold ls.mu.
//
// Takes entryPoint (annotator_dto.EntryPoint) which is the classified entry point.
func (ls *lifecycleService) addEntryPointIfNotExists(ctx context.Context, entryPoint annotator_dto.EntryPoint) {
	if slices.ContainsFunc(ls.entryPoints, func(existing annotator_dto.EntryPoint) bool {
		return existing.Path == entryPoint.Path
	}) {
		return
	}

	_, l := logger_domain.From(ctx, log)
	l.Trace(ctx, "New component file created, adding to entry points.",
		logger_domain.String(fieldPath, entryPoint.Path))
	ls.entryPoints = append(ls.entryPoints, entryPoint)
}

// removeEntryPoint removes an entry point by its path.
//
// Callers must hold ls.mu.
//
// Takes entryPointPath (string) which specifies the path of the entry point to remove.
func (ls *lifecycleService) removeEntryPoint(entryPointPath string) {
	newEntryPoints := make([]annotator_dto.EntryPoint, 0, len(ls.entryPoints))
	for _, ep := range ls.entryPoints {
		if ep.Path != entryPointPath {
			newEntryPoints = append(newEntryPoints, ep)
		}
	}
	ls.entryPoints = newEntryPoints
}

// targetedRebuildBatcher returns the batcher that turns source changes into targeted
// rebuilds, building it on first use.
//
// Returns *targetedRebuildBatcher which runs batches through executeTargetedRebuildBatch.
func (ls *lifecycleService) targetedRebuildBatcher() *targetedRebuildBatcher {
	ls.targetedRebuildsOnce.Do(func() {
		clk := ls.clock
		if clk == nil {
			clk = clock.RealClock()
		}
		ls.targetedRebuilds = newTargetedRebuildBatcher(clk, targetedRebuildBatchWindow,
			ls.tryStartRebuild, ls.finishRebuild, ls.executeTargetedRebuildBatch)
	})
	return ls.targetedRebuilds
}

// executeTargetedRebuildBatch rebuilds changed components, stylesheet importers, and
// their transitive dependents.
//
// A failed targeted build falls back to a full coordinator rebuild.
//
// Takes batch (*targetedRebuildBatch) which lists the changes to rebuild.
//
// Called by the batcher on its own goroutine, one batch at a time. The rebuild is
// cancelled if the service stops while it runs.
func (ls *lifecycleService) executeTargetedRebuildBatch(ctx context.Context, batch *targetedRebuildBatch) {
	ctx, cancel := ls.withLifetime(ctx)
	defer cancel()
	defer goroutine.RecoverPanic(ctx, "lifecycle.executeTargetedRebuildBatch")

	var allPaths []string
	add := func(path string) {
		if path != "" {
			allPaths = appendUnique(allPaths, path)
		}
	}
	for _, path := range slices.Concat(batch.changed, batch.styleImporters) {
		add(path)
		for _, dependent := range ls.interpretedOrchestrator.GetAffectedComponents(path) {
			add(dependent)
		}
	}

	ls.runTargetedRebuild(ctx, batch.label(), allPaths, batch.reloadRoutes)
}

// runTargetedRebuild rebuilds the entry points matching allPaths.
//
// An empty match or build failure triggers a full rebuild unless the build was
// invalidated or the service is stopping.
//
// Takes changedLabel (string) which labels the rebuild for logging and build causation.
// Takes allPaths ([]string) which are the project-relative paths to rebuild.
// Takes reloadRoutes (bool) which requests a router reload after recompilation so a newly
// created page becomes routable without a restart.
func (ls *lifecycleService) runTargetedRebuild(ctx context.Context, changedLabel string, allPaths []string, reloadRoutes bool) {
	ctx, l := logger_domain.From(ctx, log)

	targetedEntryPoints := ls.filterEntryPointsByPaths(allPaths)

	if len(targetedEntryPoints) == 0 {
		l.Warn(ctx, "No entry points found for targeted rebuild, falling back to full rebuild",
			logger_domain.String(fieldPath, changedLabel))
		ls.RequestRebuild(ctx, fmt.Sprintf("fallback-file-change:%s", changedLabel))
		return
	}

	l.Internal(ctx, "Starting targeted rebuild",
		logger_domain.String("changed", changedLabel),
		logger_domain.Int("affected_count", len(targetedEntryPoints)))

	outcome, err := ls.coordinatorService.GetOrBuildGeneration(ctx,
		coordinator_dto.NewTargetedBuild(targetedEntryPoints, ls.GetEntryPoints(), fmt.Sprintf("targeted:%s", changedLabel)))
	if errors.Is(err, coordinator_domain.ErrBuildInvalidated) || (err != nil && ctx.Err() != nil) {
		l.Internal(ctx, "Targeted rebuild abandoned; the build was invalidated or the service is stopping",
			logger_domain.String(fieldPath, changedLabel),
			logger_domain.Error(err))
		return
	}
	if err != nil {
		l.Error(ctx, "Targeted rebuild failed, falling back to full rebuild",
			logger_domain.String(fieldPath, changedLabel),
			logger_domain.Error(err))
		ls.RequestRebuild(ctx, fmt.Sprintf("fallback-file-change:%s", changedLabel))
		return
	}

	ls.publishBuild(ctx, newTargetedUpdate(outcome.Result, outcome.Generation, allPaths, reloadRoutes))

	l.Internal(ctx, "Targeted rebuild complete",
		logger_domain.String("changed", changedLabel))
}

// filterEntryPointsByPaths returns the subset of the lifecycle service's entry points
// whose paths match any of the given relative paths.
//
// Takes relPaths ([]string) which contains project-relative paths to match (e.g.
// "pages/login.pk").
//
// Returns []annotator_dto.EntryPoint which contains the matching entry points.
//
// Concurrency: A read lock protects access to ls.entryPoints.
func (ls *lifecycleService) filterEntryPointsByPaths(relPaths []string) []annotator_dto.EntryPoint {
	ls.mu.RLock()
	defer ls.mu.RUnlock()

	pathSet := make(map[string]bool, len(relPaths))
	var modulePrefix string
	if ls.resolver != nil {
		modulePrefix = ls.resolver.GetModuleName() + "/"
	}
	for _, p := range relPaths {
		pathSet[modulePrefix+p] = true
	}

	var filtered []annotator_dto.EntryPoint
	for _, ep := range ls.entryPoints {
		if pathSet[ep.Path] {
			filtered = append(filtered, ep)
		}
	}
	return filtered
}

// needsFreshInterpreter reports whether a Go source, go.mod, go.sum or vendor manifest
// change invalidates compiled user packages.
//
// Takes relPath (string) which is the project-relative path of the changed file.
//
// Returns bool which is true for those files.
func needsFreshInterpreter(relPath string) bool {
	return isGoSourceFile(relPath) || sourceset_domain.IsTypeUniverseFile(relPath)
}

// isGoSourceFile reports whether a project-relative path names a Go source file.
//
// Takes relPath (string) which is the path to classify.
//
// Returns bool which is true for files with a .go extension.
func isGoSourceFile(relPath string) bool {
	return strings.EqualFold(filepath.Ext(relPath), ".go")
}

// isRemovalEvent reports whether a file event type represents the disappearance of a file
// (a removal, or a rename away that the watcher could not resolve to a create).
//
// Takes eventType (lifecycle_dto.FileEventType) which is the event type to classify.
//
// Returns bool which is true for remove and rename events.
func isRemovalEvent(eventType lifecycle_dto.FileEventType) bool {
	return eventType == lifecycle_dto.FileEventTypeRemove || eventType == lifecycle_dto.FileEventTypeRename
}
