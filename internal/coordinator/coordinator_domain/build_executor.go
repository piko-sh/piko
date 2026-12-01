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
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	// defaultCacheWriteTimeout is the default time limit for writing to the cache.
	defaultCacheWriteTimeout = 10 * time.Second

	// attrCacheTier1Status is the span attribute key for the Tier 1 cache lookup status.
	attrCacheTier1Status = "cache.tier1.status"
)

// outputDiagnosticsIfPresent outputs build diagnostics using the set output port. Returns
// true if there were diagnostics, regardless of severity.
//
// Takes buildResult (*annotator_dto.ProjectAnnotationResult) which holds the diagnostics
// to output.
// Takes buildErr (error) which shows whether the build failed.
// Takes allSourceContents (map[string][]byte) which provides source code for context in
// diagnostic output.
//
// Returns bool which is true when diagnostics were present and output.
func (s *coordinatorService) outputDiagnosticsIfPresent(
	ctx context.Context,
	buildResult *annotator_dto.ProjectAnnotationResult,
	buildErr error,
	allSourceContents map[string][]byte,
) bool {
	ctx, l := logger_domain.From(ctx, log)
	if buildResult == nil || len(buildResult.AllDiagnostics) == 0 {
		return false
	}

	isError := buildErr != nil
	if isError {
		l.Error("Build failed with the following errors:", logger_domain.Int("diagnostic_count", len(buildResult.AllDiagnostics)))
	} else {
		l.Warn("Build succeeded with warnings:", logger_domain.Int("diagnostic_count", len(buildResult.AllDiagnostics)))
	}

	if s.diagnosticOutput != nil {
		s.diagnosticOutput.OutputDiagnostics(buildResult.AllDiagnostics, allSourceContents, isError)
	}
	return true
}

// handleSemanticError processes a semantic error and returns the partial build result.
// Semantic errors indicate user errors (syntax/type errors) but may still have a partial
// result that LSP features can use.
//
// Takes semanticErr (*annotator_domain.SemanticError) which contains the semantic error
// to process.
// Takes buildResult (*annotator_dto.ProjectAnnotationResult) which holds the partial
// build result, if available.
// Takes allSourceContents (map[string][]byte) which maps file paths to their source
// content.
// Takes compilationLogs (*annotator_domain.CompilationLogStore) which stores internal
// compiler logs.
// Takes request (*coordinator_dto.BuildRequest) which provides the original build request
// for status updates.
//
// Returns *annotator_dto.ProjectAnnotationResult which contains the partial build result
// with source contents attached, or nil if no result exists.
// Returns error when semantic errors occurred during the build.
func (s *coordinatorService) handleSemanticError(
	ctx context.Context,
	semanticErr *annotator_domain.SemanticError,
	buildResult *annotator_dto.ProjectAnnotationResult,
	allSourceContents map[string][]byte,
	compilationLogs *annotator_domain.CompilationLogStore,
	request *coordinator_dto.BuildRequest,
) (*annotator_dto.ProjectAnnotationResult, error) {
	ctx, l := logger_domain.From(ctx, log)
	if len(semanticErr.Diagnostics) > 0 {
		l.Error("Build failed with the following errors:", logger_domain.Int("diagnostic_count", len(semanticErr.Diagnostics)))
		if s.diagnosticOutput != nil {
			s.diagnosticOutput.OutputDiagnostics(semanticErr.Diagnostics, allSourceContents, true)
		}
		outputInternalCompilerLogs(semanticErr.Diagnostics, compilationLogs)
	}

	if buildResult != nil {
		buildResult.AllSourceContents = allSourceContents
		l.Warn("Returning partial build result despite errors", logger_domain.Int("component_count", len(buildResult.ComponentResults)))
	}
	statusResult := buildResult
	if request.IsTargeted() {
		statusResult = s.GetStatus().Result
	}
	s.updateStatus(ctx, stateFailed, statusResult, semanticErr, request.CausationID)
	return buildResult, semanticErr
}

// tier1CacheResult holds the result of a tier 1 (introspection) cache lookup. Fields are
// ordered for optimal memory alignment.
type tier1CacheResult struct {
	// scriptHashes maps script paths to their content hashes.
	scriptHashes map[string]string

	// entry holds the cached introspection data to reuse in the fast path.
	entry *IntrospectionCacheEntry

	// introspectionHash is the cache key for introspection results.
	introspectionHash string

	// useFastPath indicates whether to skip the introspection step and reuse cached data.
	useFastPath bool
}

// checkTier1Cache attempts to retrieve cached introspection data for the fast path.
//
// Takes span (trace.Span) which records cache lookup metrics and status.
// Takes request (*coordinator_dto.BuildRequest) which contains entry points and actions
// to hash.
//
// Returns tier1CacheResult with useFastPath=true if a valid cache entry exists, or
// useFastPath=false when the cache misses, hash calculation fails, or script hashes have
// changed.
func (s *coordinatorService) checkTier1Cache(
	ctx context.Context,
	span trace.Span,
	request *coordinator_dto.BuildRequest,
) tier1CacheResult {
	ctx, l := logger_domain.From(ctx, log)
	introspectionHash, scriptHashes, hashErr := s.calculateIntrospectionHash(ctx, request)
	if hashErr != nil {
		l.Warn("Failed to calculate introspection hash, falling back to full build.", logger_domain.Error(hashErr))
		return tier1CacheResult{}
	}

	introspectionEntry, introspErr := s.introspectionCache.Get(ctx, introspectionHash)
	if introspErr != nil {
		if !errors.Is(introspErr, ErrCacheMiss) {
			l.ReportError(span, introspErr, "Tier 1 cache adapter returned an unexpected error")
			cacheErrorCount.Add(ctx, 1)
		} else {
			l.Trace("Tier 1 cache MISS.")
			span.SetAttributes(attribute.String(attrCacheTier1Status, "MISS"))
			introspectionCacheMissCount.Add(ctx, 1)
		}
		return tier1CacheResult{
			scriptHashes:      scriptHashes,
			entry:             nil,
			introspectionHash: introspectionHash,
			useFastPath:       false,
		}
	}

	if !introspectionEntry.MatchesScriptHashes(scriptHashes) {
		l.Warn("Tier 1 cache entry found but script hashes don't match. Invalidating entry.")
		return staleTier1Result(ctx, span, scriptHashes, introspectionHash)
	}

	if missing, ok := s.findUncoveredEntryPoint(ctx, introspectionEntry, request.IntrospectionEntryPoints(), request); !ok {
		l.Internal("Tier 1 cache entry does not cover every requested entry point. Treating it as stale.",
			logger_domain.String("missing_entry_point", missing))
		return staleTier1Result(ctx, span, scriptHashes, introspectionHash)
	}

	l.Trace("Tier 1 cache HIT (introspection cache). Using FAST PATH (skip Phase 1).")
	span.SetAttributes(attribute.String(attrCacheTier1Status, "HIT"))
	introspectionCacheHitCount.Add(ctx, 1)
	return tier1CacheResult{
		scriptHashes:      scriptHashes,
		entry:             introspectionEntry,
		introspectionHash: introspectionHash,
		useFastPath:       true,
	}
}

// findUncoveredEntryPoint checks whether a cached component graph covers every requested
// entry point.
//
// Unresolvable paths and virtual collection pages are excluded from the check. An entry
// without a graph is treated as covered.
//
// Takes entry (*IntrospectionCacheEntry) which is the Tier 1 entry to check.
// Takes entryPoints ([]annotator_dto.EntryPoint) which are the requested entry points.
// Takes request (*coordinator_dto.BuildRequest) which may carry a resolver override.
//
// Returns string which is the first entry point missing from the graph, or empty.
// Returns bool which is true when the entry covers every entry point.
func (s *coordinatorService) findUncoveredEntryPoint(
	ctx context.Context,
	entry *IntrospectionCacheEntry,
	entryPoints []annotator_dto.EntryPoint,
	request *coordinator_dto.BuildRequest,
) (string, bool) {
	if entry.ComponentGraph == nil {
		return "", true
	}

	resolver := s.getEffectiveResolver(request)
	for _, entryPoint := range entryPoints {
		if entryPoint.VirtualPageSource != nil {
			continue
		}

		resolvedPath := entryPoint.Path
		if !filepath.IsAbs(resolvedPath) {
			if resolver == nil {
				continue
			}
			resolved, err := resolver.ResolvePKPath(ctx, entryPoint.Path, "")
			if err != nil {
				continue
			}
			resolvedPath = resolved
		}

		if _, covered := entry.ComponentGraph.PathToHashedName[resolvedPath]; !covered {
			return entryPoint.Path, false
		}
	}
	return "", true
}

// executeSlowPathBuild runs introspection and annotation when both caches miss.
//
// Targeted builds cache introspection for all project entry points while restricting
// annotation to the requested subset.
//
// Takes span (trace.Span) which receives tracing events for the build.
// Takes request (*coordinator_dto.BuildRequest) which specifies the build parameters.
// Takes allSourceContents (map[string][]byte) which provides the source files to build.
// Takes inputHash (string) which identifies the build inputs for caching.
// Takes tier1Result (tier1CacheResult) which contains the tier 1 cache lookup result.
// Takes buildEpoch (uint64) which identifies the invalidation epoch used to reject stale
// cache writes.
//
// Returns *annotator_dto.ProjectAnnotationResult which contains the build annotations.
// Returns error when the annotation pipeline fails catastrophically.
func (s *coordinatorService) executeSlowPathBuild(
	ctx context.Context,
	span trace.Span,
	request *coordinator_dto.BuildRequest,
	allSourceContents map[string][]byte,
	inputHash string,
	tier1Result tier1CacheResult,
	buildEpoch uint64,
) (*annotator_dto.ProjectAnnotationResult, error) {
	ctx, l := logger_domain.From(ctx, log)
	l.Internal("Both cache tiers MISS. Starting SLOW PATH (full build with Phase 1 + Phase 2).")
	s.updateStatus(ctx, stateBuilding, s.GetStatus().Result, nil, request.CausationID)

	startTime := time.Now()
	annotatorOpts := snapshotReaderOptions(ctx)
	if request.FaultTolerant {
		annotatorOpts = append(annotatorOpts, annotator_domain.WithFaultTolerance())
	}
	if request.Resolver != nil {
		annotatorOpts = append(annotatorOpts, annotator_domain.WithResolver(request.Resolver))
	}
	if request.IsTargeted() {
		annotatorOpts = append(annotatorOpts, annotator_domain.WithChangedEntryPoints(request.EntryPoints))
	}
	phase1Result, buildErr := s.annotator.RunPhase1IntrospectionAndAnnotate(
		ctx, request.IntrospectionEntryPoints(), tier1Result.scriptHashes, annotatorOpts...)
	duration := time.Since(startTime)
	buildDuration.Record(ctx, float64(duration.Milliseconds()))
	buildCount.Add(ctx, 1)
	slowPathBuildCount.Add(ctx, 1)

	if phase1Result != nil {
		s.outputDiagnosticsIfPresent(ctx, phase1Result.Annotations, buildErr, allSourceContents)
	}

	if buildErr != nil {
		l.ReportError(span, buildErr, "Annotation pipeline failed")

		if semanticErr, ok := errors.AsType[*annotator_domain.SemanticError](buildErr); ok && phase1Result != nil {
			return s.handleSemanticError(ctx, semanticErr, phase1Result.Annotations, allSourceContents, phase1Result.Logs, request)
		}

		s.updateStatus(ctx, stateFailed, s.GetStatus().Result, buildErr, request.CausationID)
		return nil, buildErr
	}

	if phase1Result == nil {
		return nil, errors.New("unexpected nil annotation result")
	}

	phase1Result.Annotations.AllSourceContents = allSourceContents

	if s.invalidationEpoch.Load() == buildEpoch {
		s.cacheIntrospectionResults(ctx, tier1Result, phase1Result.ComponentGraph, phase1Result.VirtualModule, phase1Result.TypeResolver)
	}

	s.writeTier2Cache(ctx, span, inputHash, buildEpoch, phase1Result.Annotations)
	s.markReadyFor(ctx, phase1Result.Annotations, request)
	return phase1Result.Annotations, nil
}

// writeTier2Cache writes the build result to the Tier 2 cache if the build epoch has not
// been invalidated.
//
// Takes span (trace.Span) which records any cache write errors.
// Takes inputHash (string) which is the cache key for storing the result.
// Takes buildEpoch (uint64) which identifies the epoch to check for invalidation before
// writing.
// Takes annotations (*annotator_dto.ProjectAnnotationResult) which contains the build
// result to cache.
func (s *coordinatorService) writeTier2Cache(
	ctx context.Context,
	span trace.Span,
	inputHash string,
	buildEpoch uint64,
	annotations *annotator_dto.ProjectAnnotationResult,
) {
	_, l := logger_domain.From(ctx, log)
	if s.invalidationEpoch.Load() != buildEpoch {
		l.Internal("Skipping Tier 2 cache write - cache was invalidated during build.")
		return
	}
	if cacheErr := s.cache.Set(ctx, inputHash, annotations); cacheErr != nil {
		l.ReportError(span, cacheErr, "Failed to write build result to Tier 2 cache")
		cacheErrorCount.Add(ctx, 1)
		return
	}
	l.Internal("Successfully cached new build result to Tier 2.")
}

// cacheIntrospectionResults stores introspection results in the Tier 1 cache to
// accelerate subsequent builds.
//
// Takes tier1Result (tier1CacheResult) which provides the cache key and script hashes
// from the first processing step.
// Takes componentGraph (*annotator_dto.ComponentGraph) which contains the parsed
// component structure.
// Takes virtualModule (*annotator_dto.VirtualModule) which holds the module data to
// cache.
// Takes typeResolver (*annotator_domain.TypeResolver) which provides type resolution
// state to cache.
func (s *coordinatorService) cacheIntrospectionResults(
	ctx context.Context,
	tier1Result tier1CacheResult,
	componentGraph *annotator_dto.ComponentGraph,
	virtualModule *annotator_dto.VirtualModule,
	typeResolver *annotator_domain.TypeResolver,
) {
	ctx, l := logger_domain.From(ctx, log)
	if tier1Result.introspectionHash == "" || tier1Result.scriptHashes == nil {
		return
	}
	if componentGraph == nil || virtualModule == nil || typeResolver == nil {
		return
	}

	introspectionEntry := &IntrospectionCacheEntry{
		VirtualModule:  virtualModule,
		TypeResolver:   typeResolver,
		ComponentGraph: componentGraph,
		ScriptHashes:   tier1Result.scriptHashes,
		Timestamp:      time.Now(),
		Version:        1,
	}
	if cacheErr := s.introspectionCache.Set(ctx, tier1Result.introspectionHash, introspectionEntry); cacheErr != nil {
		l.Warn("Failed to write introspection results to Tier 1 cache", logger_domain.Error(cacheErr))
		cacheErrorCount.Add(ctx, 1)
	} else {
		l.Internal("Successfully cached introspection results to Tier 1 for future fast-path builds.")
	}
}

// buildWaiter passes the result of a build back to callers that are waiting.
type buildWaiter struct {
	// err holds any error that occurred during the build.
	err error

	// result holds the annotation output after a build finishes; nil until done.
	result *annotator_dto.ProjectAnnotationResult

	// done signals when the build has finished; closed by notifyWaiters.
	done chan struct{}

	// signature is the content-independent target identity (buildRequestSignature) this
	// waiter awaits. notifyWaiters wakes every waiter whose signature matches the just-built
	// request, so a waiter whose exact-content build was coalesced away by a newer
	// same-target edit still receives the latest result instead of blocking until the build
	// wait deadline.
	signature string

	// generation is the generation of the build whose result the waiter received.
	generation coordinator_dto.BuildGeneration
}

// sourceContentsLoader reads build inputs on demand after an annotation cache miss.
//
// Returns map[string][]byte which maps source paths to their contents.
// Returns error when the build inputs cannot be read.
type sourceContentsLoader func(ctx context.Context) (map[string][]byte, error)

// executeBuild retrieves cached annotation or runs the build on the serial build loop.
//
// On an annotation cache miss, the build reuses cached type information when available.
//
// Takes inputHash (string) which identifies the unique build input for caching.
// Takes request (*coordinator_dto.BuildRequest) which contains the build configuration
// and source files to process.
// Takes loadContents (sourceContentsLoader) which reads the input files' contents on a
// Tier-2 miss.
//
// Returns *annotator_dto.ProjectAnnotationResult which contains the annotation data,
// possibly partial on semantic errors (fault-tolerant pattern).
// Returns error when the build fails, including errSourceChangedDuringBuild.
func (s *coordinatorService) executeBuild(
	ctx context.Context,
	inputHash string,
	request *coordinator_dto.BuildRequest,
	loadContents sourceContentsLoader,
) (*annotator_dto.ProjectAnnotationResult, error) {
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, _ := l.Span(ctx, "CoordinatorService.executeBuild")
	defer span.End()

	buildEpoch := s.invalidationEpoch.Load()
	ctx = withBuildEpoch(ctx, buildEpoch)
	return s.serveOrBuild(ctx, span, inputHash, request, loadContents, buildEpoch)
}

// serveOrBuild returns the Tier-2 cached result for an input hash, or builds it through
// the fast path when Tier 1 allows and the slow path otherwise.
//
// Takes span (trace.Span) which records the cache outcome.
// Takes inputHash (string) which is the Tier-2 key.
// Takes request (*coordinator_dto.BuildRequest) which is the build request.
// Takes loadContents (sourceContentsLoader) which reads the input files on a miss.
// Takes buildEpoch (uint64) which is the invalidation epoch the build started in.
//
// Returns *annotator_dto.ProjectAnnotationResult which contains the cached or newly built
// annotation.
// Returns error when reading the source inputs or building the project fails.
func (s *coordinatorService) serveOrBuild(
	ctx context.Context,
	span trace.Span,
	inputHash string,
	request *coordinator_dto.BuildRequest,
	loadContents sourceContentsLoader,
	buildEpoch uint64,
) (*annotator_dto.ProjectAnnotationResult, error) {
	ctx, l := logger_domain.From(ctx, log)
	cachedResult, err := s.cache.Get(ctx, inputHash)
	if err == nil {
		l.Trace("Tier 2 cache HIT (annotation cache). Returning complete result.")
		span.SetAttributes(attribute.String("cache.tier2.status", "HIT"))
		cacheHitCount.Add(ctx, 1)
		s.markReadyFor(ctx, cachedResult, request)
		return cachedResult, nil
	}
	if !errors.Is(err, ErrCacheMiss) {
		l.ReportError(span, err, "Tier 2 cache adapter returned an unexpected error")
		cacheErrorCount.Add(ctx, 1)
	}

	l.Trace("Tier 2 cache MISS. Checking Tier 1 (introspection cache)...")
	span.SetAttributes(attribute.String("cache.tier2.status", "MISS"))
	cacheMissCount.Add(ctx, 1)

	allSourceContents, err := loadContents(ctx)
	if err != nil {
		return nil, fmt.Errorf("reading build sources: %w", err)
	}

	tier1Result := s.checkTier1Cache(ctx, span, request)
	if tier1Result.useFastPath {
		result, err := s.executePartialBuild(ctx, tier1Result.entry, tier1Result.introspectionHash, request, allSourceContents, inputHash, buildEpoch)
		if !errors.Is(err, annotator_domain.ErrIntrospectionStale) {
			return result, err
		}
		s.recordFastPathFallback(ctx)
	}

	return s.executeSlowPathBuild(ctx, span, request, allSourceContents, inputHash, tier1Result, buildEpoch)
}

// executePartialBuild implements the fast path for template-only changes. It skips the
// expensive type introspection step and jumps directly to the annotation step using
// cached introspection data.
//
// Takes introspectionEntry (*IntrospectionCacheEntry) which provides the cached type
// introspection data from a previous full build.
// Takes introspectionHash (string) which is the Tier 1 key the entry was found under; the
// refreshed snapshot is stored there. Empty disables the store.
// Takes request (*coordinator_dto.BuildRequest) which specifies the build configuration
// and actions to perform.
// Takes allSourceContents (map[string][]byte) which contains the source file contents
// keyed by path.
// Takes fullHash (string) which identifies the cache key for storing results.
// Takes buildEpoch (uint64) which identifies the invalidation epoch used to reject stale
// cache writes.
//
// Returns *annotator_dto.ProjectAnnotationResult which contains the annotated project
// output.
// Returns error when the annotation pipeline fails or artefact generation fails.
func (s *coordinatorService) executePartialBuild(
	ctx context.Context,
	introspectionEntry *IntrospectionCacheEntry,
	introspectionHash string,
	request *coordinator_dto.BuildRequest,
	allSourceContents map[string][]byte,
	fullHash string,
	buildEpoch uint64,
) (*annotator_dto.ProjectAnnotationResult, error) {
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, "CoordinatorService.executePartialBuild")
	defer span.End()

	l.Internal("Starting FAST PATH build (reusing cached introspection, only running Phase 2).")
	s.updateStatus(ctx, stateBuilding, s.GetStatus().Result, nil, request.CausationID)

	startTime := time.Now()
	annotatorOpts := s.buildPartialAnnotatorOptions(ctx, request, introspectionEntry)

	buildResult, snapshot, compilationLogs, buildErr := s.annotator.AnnotateProjectWithCachedIntrospection(
		ctx,
		introspectionEntry.ComponentGraph,
		introspectionEntry.VirtualModule,
		introspectionEntry.TypeResolver,
		annotatorOpts...,
	)
	duration := time.Since(startTime)
	partialBuildDuration.Record(ctx, float64(duration.Milliseconds()))
	fastPathBuildCount.Add(ctx, 1)

	l.Internal("FAST PATH build completed.", logger_domain.Int64("duration_ms", duration.Milliseconds()))

	if errors.Is(buildErr, annotator_domain.ErrIntrospectionStale) {
		l.Internal("FAST PATH declined: the edit changed an input of type introspection.")
		return nil, buildErr
	}

	s.outputDiagnosticsIfPresent(ctx, buildResult, buildErr, allSourceContents)

	if buildErr != nil {
		l.ReportError(span, buildErr, "Fast path annotation pipeline failed")

		if semanticErr, ok := errors.AsType[*annotator_domain.SemanticError](buildErr); ok {
			return s.handleSemanticError(ctx, semanticErr, buildResult, allSourceContents, compilationLogs, request)
		}

		s.updateStatus(ctx, stateFailed, s.GetStatus().Result, buildErr, request.CausationID)
		return nil, buildErr
	}

	s.storeRefreshedIntrospection(ctx, introspectionHash, introspectionEntry, snapshot, buildEpoch)

	buildResult.AllSourceContents = allSourceContents

	if s.invalidationEpoch.Load() == buildEpoch {
		if cacheErr := s.cache.Set(ctx, fullHash, buildResult); cacheErr != nil {
			l.ReportError(span, cacheErr, "Failed to write fast path build result to Tier 2 cache")
			cacheErrorCount.Add(ctx, 1)
		} else {
			l.Internal("Successfully cached fast path build result to Tier 2.")
		}
	} else {
		l.Internal("Skipping Tier 2 cache write - cache was invalidated during build.")
	}

	s.markReadyFor(ctx, buildResult, request)
	return buildResult, nil
}

// recordFastPathFallback counts a fast path build that fell back to the slow path.
func (s *coordinatorService) recordFastPathFallback(ctx context.Context) {
	s.fastPathFallbacks.Add(1)
	fastPathFallbackCount.Add(ctx, 1)
}

// FastPathFallbacks counts builds that repeated introspection after detecting stale type
// information.
//
// Returns uint64 which is the count since the coordinator started.
func (s *coordinatorService) FastPathFallbacks() uint64 {
	return s.fastPathFallbacks.Load()
}

// storeRefreshedIntrospection replaces a cached snapshot with a refreshed fork without
// modifying state held by earlier readers.
//
// Takes introspectionHash (string) which is the Tier 1 key to store under.
// Takes cached (*IntrospectionCacheEntry) which is the entry the build started from.
// Takes snapshot (*annotator_domain.IntrospectionSnapshot) which is the state the build
// ran against.
// Takes buildEpoch (uint64) which must still be current for the write to happen.
func (s *coordinatorService) storeRefreshedIntrospection(
	ctx context.Context,
	introspectionHash string,
	cached *IntrospectionCacheEntry,
	snapshot *annotator_domain.IntrospectionSnapshot,
	buildEpoch uint64,
) {
	if introspectionHash == "" || cached == nil || snapshot == nil {
		return
	}
	if snapshot.ComponentGraph == nil || snapshot.VirtualModule == nil || snapshot.TypeResolver == nil {
		return
	}
	if snapshot.ComponentGraph == cached.ComponentGraph && snapshot.VirtualModule == cached.VirtualModule {
		return
	}

	_, l := logger_domain.From(ctx, log)
	if s.invalidationEpoch.Load() != buildEpoch {
		l.Internal("Skipping Tier 1 refresh - cache was invalidated during build.")
		return
	}

	refreshed := &IntrospectionCacheEntry{
		VirtualModule:  snapshot.VirtualModule,
		TypeResolver:   snapshot.TypeResolver,
		ComponentGraph: snapshot.ComponentGraph,
		ScriptHashes:   cached.ScriptHashes,
		Timestamp:      time.Now(),
		Version:        cached.Version,
	}
	if err := s.introspectionCache.Set(ctx, introspectionHash, refreshed); err != nil {
		l.Warn("Failed to store the refreshed introspection snapshot in Tier 1", logger_domain.Error(err))
		cacheErrorCount.Add(ctx, 1)
		return
	}
	l.Internal("Stored the refreshed introspection snapshot in Tier 1.")
}

// buildPartialAnnotatorOptions assembles annotator options for a partial (fast-path)
// build, including fault tolerance, resolver overrides, and targeted component scoping.
//
// Takes request (*coordinator_dto.BuildRequest) which supplies the build configuration.
// Takes introspectionEntry (*IntrospectionCacheEntry) which provides the cached component
// graph used to scope the partial build.
//
// Returns []annotator_domain.AnnotationOption which contains the assembled options.
func (s *coordinatorService) buildPartialAnnotatorOptions(
	ctx context.Context,
	request *coordinator_dto.BuildRequest,
	introspectionEntry *IntrospectionCacheEntry,
) []annotator_domain.AnnotationOption {
	_, l := logger_domain.From(ctx, log)
	opts := snapshotReaderOptions(ctx)
	if request.FaultTolerant {
		opts = append(opts, annotator_domain.WithFaultTolerance())
	}
	if request.Resolver != nil {
		opts = append(opts, annotator_domain.WithResolver(request.Resolver))
	}

	if len(request.EntryPoints) > 0 && len(request.EntryPoints) < len(introspectionEntry.ComponentGraph.Components) {
		changedHashedNames := s.resolveEntryPointsToHashedNames(ctx, request.EntryPoints, introspectionEntry.ComponentGraph)
		if len(changedHashedNames) > 0 {
			l.Internal("Scoping fast-path build to targeted components",
				logger_domain.Int("targeted", len(changedHashedNames)),
				logger_domain.Int("total", len(introspectionEntry.ComponentGraph.Components)))
			opts = append(opts, annotator_domain.WithChangedComponents(changedHashedNames))
		}
	}

	return opts
}

// resolveEntryPointsToHashedNames converts entry point paths to the hashed names used in
// the component graph.
//
// Entry point paths may be relative (e.g. "pages/main.pk") or module-prefixed (e.g.
// "mymodule/pages/main.pk"). Both forms are resolved to absolute paths and matched
// against PathToHashedName.
//
// Takes entryPoints ([]annotator_dto.EntryPoint) which lists the entry points to resolve.
// Takes graph (*annotator_dto.ComponentGraph) which maps paths to hashed names.
//
// Returns []string which contains the resolved hashed names.
func (s *coordinatorService) resolveEntryPointsToHashedNames(
	_ context.Context,
	entryPoints []annotator_dto.EntryPoint,
	graph *annotator_dto.ComponentGraph,
) []string {
	baseDir := s.resolver.GetBaseDir()
	moduleName := s.resolver.GetModuleName()
	result := make([]string, 0, len(entryPoints))

	for _, ep := range entryPoints {
		path := ep.Path
		if moduleName != "" {
			path = strings.TrimPrefix(path, moduleName+"/")
		}
		absPath := filepath.Join(baseDir, path)

		if hashedName, ok := graph.PathToHashedName[absPath]; ok {
			result = append(result, hashedName)
		}
	}
	return result
}

// staleTier1Result records a stale Tier 1 cache entry and returns a result that sends the
// build down the slow path.
//
// Takes span (trace.Span) which records the STALE cache status.
// Takes scriptHashes (map[string]string) which maps script paths to their content hashes.
// Takes introspectionHash (string) which is the cache key for introspection results.
//
// Returns tier1CacheResult which keeps the hashes for the slow path but disables the fast
// path.
func staleTier1Result(
	ctx context.Context,
	span trace.Span,
	scriptHashes map[string]string,
	introspectionHash string,
) tier1CacheResult {
	span.SetAttributes(attribute.String(attrCacheTier1Status, "STALE"))
	introspectionCacheMissCount.Add(ctx, 1)
	return tier1CacheResult{
		scriptHashes:      scriptHashes,
		entry:             nil,
		introspectionHash: introspectionHash,
		useFastPath:       false,
	}
}

// outputInternalCompilerLogs writes internal compiler logs to stderr for debugging. This
// always writes to stderr, not to the set output, as it is only meant for internal
// debugging.
//
// Takes diagnostics ([]*ast_domain.Diagnostic) which provides the list of diagnostics to
// check for compiler logs.
// Takes compilationLogs (*annotator_domain.CompilationLogStore) which stores the internal
// compiler logs to output.
func outputInternalCompilerLogs(diagnostics []*ast_domain.Diagnostic, compilationLogs *annotator_domain.CompilationLogStore) {
	if len(diagnostics) == 0 {
		return
	}
	firstErrorFile := diagnostics[0].SourcePath
	logs, found := compilationLogs.GetLogs(firstErrorFile)
	if !found {
		return
	}
	_, _ = fmt.Fprintf(os.Stderr, "\n--- Internal compiler logs for %s ---\n", firstErrorFile)
	_, _ = fmt.Fprintln(os.Stderr, logs)
	_, _ = fmt.Fprintln(os.Stderr, "--- End of internal logs ---")
}
