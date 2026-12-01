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

// This file contains build notification handling, interpreted-mode runner management, and
// route reloading for the lifecycle service.

import (
	"context"
	"path/filepath"
	"strings"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/wdk/goroutine"
)

// handleBuildNotifications listens for build events from the coordinator.
//
// Takes notifications (<-chan coordinator_domain.BuildNotification) which provides the
// stream of build events to process.
func (ls *lifecycleService) handleBuildNotifications(ctx context.Context, notifications <-chan coordinator_domain.BuildNotification) {
	defer goroutine.RecoverPanic(ctx, "lifecycle.handleBuildNotifications")
	ctx, l := logger_domain.From(ctx, log)
	l.Internal(ctx, "Starting to listen for build notifications...")

	for {
		select {
		case <-ctx.Done():
			l.Trace(ctx, "Stopping build notification listener.")
			return
		case <-ls.stopChan:
			l.Trace(ctx, "Stop signal received, exiting notification handler.")
			return
		case notification, ok := <-notifications:
			if !ok {
				l.Warn(ctx, "Build notification channel was closed.")
				return
			}
			ls.processBuildNotification(ctx, notification)
		}
	}
}

// processBuildNotification handles a single build notification.
//
// Takes notification (coordinator_domain.BuildNotification) which holds the build result
// to process.
func (ls *lifecycleService) processBuildNotification(ctx context.Context, notification coordinator_domain.BuildNotification) {
	ctx, l := logger_domain.From(ctx, log)

	l.Trace(ctx, "Received new build result", logger_domain.String("causationID", notification.CausationID))

	if notification.Result == nil {
		l.Warn(ctx, "Build notification contained no result")
		return
	}

	if ls.generations.observe(notification.Generation) {
		ls.processAssetManifest(ctx, notification.Result)
	}

	if !notification.Targeted {
		ls.publishBuild(ctx, NewFullUpdate(notification.Result, notification.Generation))
	}

	ls.updateWatchedFilesFromBuild(ctx, notification.Result)
}

// updateWatchedFilesFromBuild updates the file watcher with asset paths from the build
// result. This means new assets are watched for hot-reload.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which contains the asset manifest
// from which to extract file paths.
func (ls *lifecycleService) updateWatchedFilesFromBuild(ctx context.Context, result *annotator_dto.ProjectAnnotationResult) {
	if ls.watcherAdapter == nil {
		return
	}

	ctx, l := logger_domain.From(ctx, log)

	var watched []string
	if result.FinalAssetManifest != nil {
		watched = ls.extractAssetPathsFromManifest(result)
	}

	watched = append(watched, ls.allWatchedStyleFiles()...)
	if len(watched) == 0 {
		return
	}

	if err := ls.watcherAdapter.UpdateWatchedFiles(ctx, watched); err != nil {
		l.Error(ctx, "Failed to update watched files after build", logger_domain.Error(err))
	}
}

// projectRelPath converts an absolute path to a slash-separated path relative to the
// project root, matching the form the file watcher reports (and the form asset paths
// use). The project root is the configured base directory resolved to an absolute path.
//
// Takes absPath (string) which is the absolute path to relativise.
//
// Returns string which is the slash-separated project-relative path, or "" if it lies
// outside the project root or cannot be relativised.
func (ls *lifecycleService) projectRelPath(absPath string) string {
	base := ls.pathsConfig.BaseDir
	if abs, err := filepath.Abs(base); err == nil {
		base = abs
	}
	rel, err := ls.fs.Rel(base, absPath)
	if err != nil || !filepath.IsLocal(rel) {
		return ""
	}
	return filepath.ToSlash(rel)
}

// absoluteProjectPath normalises an absolute or project-relative watcher path for
// stylesheet lookups.
//
// Takes p (string) which is the path to convert.
//
// Returns string which is the cleaned absolute path.
func (ls *lifecycleService) absoluteProjectPath(p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	base := ls.pathsConfig.BaseDir
	if abs, err := filepath.Abs(base); err == nil {
		base = abs
	}
	return filepath.Join(base, filepath.FromSlash(p))
}

// importersOfStyle returns the project-relative paths of components that import the
// stylesheet at cssPath via CSS @import.
//
// Takes cssPath (string) which identifies the changed stylesheet by absolute or
// project-relative path.
//
// Returns []string which contains the importing components' relative paths (nil if none).
func (ls *lifecycleService) importersOfStyle(cssPath string) []string {
	if ls.styleDependencies == nil {
		return nil
	}
	var importers []string
	for _, component := range ls.styleDependencies.StyleImporters(ls.absoluteProjectPath(cssPath)) {
		if relPath := ls.projectRelPath(component); relPath != "" {
			importers = append(importers, relPath)
		}
	}
	return importers
}

// allWatchedStyleFiles returns imported stylesheets in the path form used by the file
// watcher.
//
// Returns []string which contains the stylesheet paths to watch (nil if none).
func (ls *lifecycleService) allWatchedStyleFiles() []string {
	if ls.styleDependencies == nil {
		return nil
	}
	var watched []string
	for _, stylesheet := range ls.styleDependencies.ImportedStylesheets() {
		if relPath := ls.projectRelPath(stylesheet); relPath != "" {
			watched = append(watched, ls.fs.Join(ls.pathsConfig.BaseDir, relPath))
		}
	}
	return watched
}

// forgetComponentStyles drops a removed component's stylesheet imports, so its
// stylesheets stop being watched before the next full build.
//
// Takes relPath (string) which is the component's project-relative source path.
func (ls *lifecycleService) forgetComponentStyles(relPath string) {
	if ls.styleDependencies != nil {
		ls.styleDependencies.ForgetComponentStyles(ls.absoluteProjectPath(relPath))
	}
}

// extractAssetPathsFromManifest converts asset manifest entries to absolute file paths.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which contains the asset manifest
// entries to convert.
//
// Returns []string which contains the absolute file paths for each asset.
func (ls *lifecycleService) extractAssetPathsFromManifest(result *annotator_dto.ProjectAnnotationResult) []string {
	baseDir := ls.pathsConfig.BaseDir

	var modulePrefix string
	if ls.resolver != nil {
		modulePrefix = ls.resolver.GetModuleName() + "/"
	}

	assetFiles := make([]string, 0, len(result.FinalAssetManifest))
	for _, asset := range result.FinalAssetManifest {
		relPath := asset.SourcePath
		if modulePrefix != "" {
			relPath = strings.TrimPrefix(asset.SourcePath, modulePrefix)
		}
		assetFiles = append(assetFiles, ls.fs.Join(baseDir, relPath))
	}

	return assetFiles
}

// processAssetManifest processes the asset manifest from a build result.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which contains the asset manifest
// to process.
func (ls *lifecycleService) processAssetManifest(ctx context.Context, result *annotator_dto.ProjectAnnotationResult) {
	if ls.assetPipeline == nil || len(result.FinalAssetManifest) == 0 {
		return
	}

	ctx, l := logger_domain.From(ctx, log)

	if err := ls.assetPipeline.ProcessBuildResult(ctx, result); err != nil {
		l.Error(ctx, "Failed to process asset manifest", logger_domain.Error(err))
	}
}

// publishBuild publishes a dev-i update and requests a full rebuild when a stale update
// may contain uncovered changes.
//
// Only one recovery request remains outstanding until the next full build reaches the
// publisher.
//
// Takes update (GenerationUpdate) which is the build to publish.
func (ls *lifecycleService) publishBuild(ctx context.Context, update GenerationUpdate) {
	if ls.publisher == nil {
		return
	}
	ctx, l := logger_domain.From(ctx, log)

	if !update.Targeted {
		ls.fullRecoveryPending.Store(false)
	}
	outcome, err := ls.publisher.Publish(ctx, update)
	if err != nil {
		l.Error(ctx, "Failed to publish a dev-i build; the previous build keeps serving",
			logger_domain.Uint64("generation", update.Generation.Seq),
			logger_domain.Error(err))
		return
	}
	if outcome.NeedsFullRebuild && ls.fullRecoveryPending.CompareAndSwap(false, true) {
		l.Internal(ctx, "Dropped a build overtaken by a newer one; rebuilding to recover its changes",
			logger_domain.Uint64("generation", update.Generation.Seq))
		ls.RequestRebuild(ctx, "superseded-build")
	}
}
