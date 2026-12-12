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
	"piko.sh/piko/internal/workbudget"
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
		l.Error(ctx, "Build failed with the following errors:", logger_domain.Int("diagnostic_count", len(buildResult.AllDiagnostics)))
	} else {
		l.Warn(ctx, "Build succeeded with warnings:", logger_domain.Int("diagnostic_count", len(buildResult.AllDiagnostics)))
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
// Takes semanticErr (*annotator_dto.SemanticError) which contains the semantic error to
// process.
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
	semanticErr *annotator_dto.SemanticError,
	buildResult *annotator_dto.ProjectAnnotationResult,
	allSourceContents map[string][]byte,
	compilationLogs *annotator_domain.CompilationLogStore,
	request *coordinator_dto.BuildRequest,
) (*annotator_dto.ProjectAnnotationResult, error) {
	ctx, l := logger_domain.From(ctx, log)
	if len(semanticErr.Diagnostics) > 0 {
		l.Error(ctx, "Build failed with the following errors:", logger_domain.Int("diagnostic_count", len(semanticErr.Diagnostics)))
		if s.diagnosticOutput != nil {
			s.diagnosticOutput.OutputDiagnostics(semanticErr.Diagnostics, allSourceContents, true)
		}
		outputInternalCompilerLogs(semanticErr.Diagnostics, compilationLogs)
	}

	if buildResult != nil {
		buildResult.AllSourceContents = allSourceContents
		l.Warn(ctx, "Returning partial build result despite errors", logger_domain.Int("component_count", len(buildResult.ComponentResults)))
	}
	statusResult := buildResult
	if request.IsTargeted() || !keepsResult(request) {
		statusResult = s.GetStatus().Result
	}
	s.updateStatus(ctx, stateFailed, statusResult, semanticErr, request.CausationID)
	return buildResult, semanticErr
}

// tier1CacheResult holds the result of a tier 1 (introspection) cache lookup. Fields are
// ordered for optimal memory alignment.
type tier1CacheResult struct {
	// entry holds the cached introspection data to reuse in the fast path.
	entry *IntrospectionCacheEntry

	// introspectionHash is the cache key for introspection results.
	introspectionHash string

	// contentBase is the source index version the build's sources reflect, recorded on the
	// entries the build stores, or zero when unknown.
	contentBase uint64

	// useFastPath indicates whether to skip the introspection step and reuse cached data.
	useFastPath bool
}

// checkTier1Cache attempts to retrieve cached introspection data for the fast path.
//
// Takes span (trace.Span) which records cache lookup metrics and status.
// Takes request (*coordinator_dto.BuildRequest) which contains entry points and actions
// to hash.
// Takes snapshot (*sourceSnapshot) which is the build's source snapshot.
//
// Returns tier1CacheResult with useFastPath=true if a valid cache entry exists, or
// useFastPath=false when the cache misses, hash calculation fails, or script hashes have
// changed.
func (s *coordinatorService) checkTier1Cache(
	ctx context.Context,
	span trace.Span,
	request *coordinator_dto.BuildRequest,
	snapshot *sourceSnapshot,
) tier1CacheResult {
	ctx, l := logger_domain.From(ctx, log)
	introspectionHash, hashErr := s.calculateIntrospectionHash(ctx, request, snapshot)
	if hashErr != nil {
		l.Warn(ctx, "Failed to calculate introspection hash, falling back to full build.", logger_domain.Error(hashErr))
		return tier1CacheResult{}
	}

	introspectionEntry, introspErr := s.introspectionCache.Get(ctx, introspectionHash)
	if introspErr != nil {
		if !errors.Is(introspErr, ErrCacheMiss) {
			l.ReportError(ctx, span, introspErr, "Tier 1 cache adapter returned an unexpected error")
			cacheErrorCount.Add(ctx, 1)
		} else {
			l.Trace(ctx, "Tier 1 cache MISS.")
			span.SetAttributes(attribute.String(attrCacheTier1Status, "MISS"))
			introspectionCacheMissCount.Add(ctx, 1)
		}
		return tier1CacheResult{
			entry:             nil,
			introspectionHash: introspectionHash,
			contentBase:       0,
			useFastPath:       false,
		}
	}

	if missing, ok := s.findUncoveredEntryPoint(ctx, introspectionEntry, request.IntrospectionEntryPoints(), request); !ok {
		l.Internal(ctx, "Tier 1 cache entry does not cover every requested entry point. Treating it as stale.",
			logger_domain.String("missing_entry_point", missing))
		return staleTier1Result(ctx, span, introspectionHash)
	}

	l.Trace(ctx, "Tier 1 cache HIT (introspection cache). Using FAST PATH (skip Phase 1).")
	span.SetAttributes(attribute.String(attrCacheTier1Status, "HIT"))
	introspectionCacheHitCount.Add(ctx, 1)
	return tier1CacheResult{
		entry:             introspectionEntry,
		introspectionHash: introspectionHash,
		contentBase:       0,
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
// The build's span is taken from ctx.
//
// Takes request (*coordinator_dto.BuildRequest) which specifies the build parameters.
// Takes allSourceContents (map[string][]byte) which provides the source files to build.
// Takes inputHash (string) which identifies the build inputs for caching.
// Takes tier1Result (tier1CacheResult) which contains the tier 1 cache lookup result.
// Takes buildEpoch (uint64) which identifies the invalidation epoch used to reject stale
// cache writes.
// Takes snapshot (*sourceSnapshot) which is the build's source snapshot.
//
// Returns *annotator_dto.ProjectAnnotationResult which contains the build annotations.
// Returns error when the annotation pipeline fails catastrophically.
func (s *coordinatorService) executeSlowPathBuild(
	ctx context.Context,
	request *coordinator_dto.BuildRequest,
	allSourceContents map[string][]byte,
	inputHash string,
	tier1Result tier1CacheResult,
	buildEpoch uint64,
	snapshot *sourceSnapshot,
) (*annotator_dto.ProjectAnnotationResult, error) {
	span := trace.SpanFromContext(ctx)
	ctx, l := logger_domain.From(ctx, log)
	l.Internal(ctx, "Both cache tiers MISS. Starting SLOW PATH (full build with Phase 1 + Phase 2).")
	s.updateStatus(ctx, stateBuilding, s.GetStatus().Result, nil, request.CausationID)

	startTime := time.Now()
	entryReuse := s.newSlowPathEntryReuse(ctx, request, snapshot, allSourceContents, tier1Result.introspectionHash)
	annotatorOpts := slowPathAnnotatorOptions(snapshot, request, entryReuse.entryCollector(), entryReuse.entryKeyStamp())
	annotatorOpts = append(annotatorOpts, entryReuse.annotationOptions()...)
	phase1Result, buildErr := s.annotator.RunPhase1IntrospectionAndAnnotate(
		ctx, request.IntrospectionEntryPoints(), annotatorOpts...)
	if buildErr == nil && (phase1Result == nil || phase1Result.Annotations == nil) {
		phase1Result, buildErr = nil, errNilAnnotationResult
	}
	duration := time.Since(startTime)
	buildDuration.Record(ctx, float64(duration.Milliseconds()))
	buildCount.Add(ctx, 1)
	slowPathBuildCount.Add(ctx, 1)

	if phase1Result != nil {
		phase1Result.Annotations, buildErr = entryReuse.compose(ctx, phase1Result.Annotations, buildErr)
		entryReuse.recordEntryKeys(ctx, phase1Result)
		s.outputDiagnosticsIfPresent(ctx, phase1Result.Annotations, buildErr, allSourceContents)
	}

	if buildErr != nil {
		l.ReportError(ctx, span, buildErr, "Annotation pipeline failed")

		if semanticErr, ok := errors.AsType[*annotator_dto.SemanticError](buildErr); ok && phase1Result != nil {
			return s.handleSemanticError(ctx, semanticErr, phase1Result.Annotations, allSourceContents, phase1Result.Logs, request)
		}

		s.updateStatus(ctx, stateFailed, s.GetStatus().Result, buildErr, request.CausationID)
		return nil, buildErr
	}

	phase1Result.Annotations.AllSourceContents = allSourceContents

	if s.buildIsCurrent(ctx, buildEpoch) {
		s.cacheIntrospectionResults(ctx, tier1Result, phase1Result.ComponentGraph, phase1Result.VirtualModule, phase1Result.TypeResolver)
	}

	if keepsResult(request) {
		s.writeTier2Cache(ctx, span, inputHash, buildEpoch, phase1Result.Annotations)
	}
	if entryReuse != nil {
		s.storeEntryResults(ctx, entryReuse.keysFor(ctx, phase1Result), entryReuse.collector,
			phase1Result.Annotations, allSourceContents, buildEpoch, snapshot)
		s.fitEntryResults(request, phase1Result.Annotations)
	}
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
	if !s.buildIsCurrent(ctx, buildEpoch) {
		l.Internal(ctx, "Skipping Tier 2 cache write - cache was invalidated during build.")
		return
	}
	if cacheErr := s.cache.Set(ctx, inputHash, annotations); cacheErr != nil {
		l.ReportError(ctx, span, cacheErr, "Failed to write build result to Tier 2 cache")
		cacheErrorCount.Add(ctx, 1)
		return
	}
	l.Internal(ctx, "Successfully cached new build result to Tier 2.")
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
	if tier1Result.introspectionHash == "" {
		return
	}
	if componentGraph == nil || virtualModule == nil || typeResolver == nil {
		return
	}

	introspectionEntry := newIntrospectionCacheEntry(virtualModule, typeResolver, componentGraph)
	introspectionEntry.ContentBase = tier1Result.contentBase
	if cacheErr := s.introspectionCache.Set(ctx, tier1Result.introspectionHash, introspectionEntry); cacheErr != nil {
		l.Warn(ctx, "Failed to write introspection results to Tier 1 cache", logger_domain.Error(cacheErr))
		cacheErrorCount.Add(ctx, 1)
	} else {
		l.Internal(ctx, "Successfully cached introspection results to Tier 1 for future fast-path builds.")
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

	// callers counts requests sharing the waiter under waitersMu.
	callers int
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
// Takes snapshot (*sourceSnapshot) which is the build's source snapshot.
//
// Returns *annotator_dto.ProjectAnnotationResult which contains the annotation data,
// possibly partial on semantic errors (fault-tolerant pattern).
// Returns error when the build fails, including errSourceChangedDuringBuild.
func (s *coordinatorService) executeBuild(
	ctx context.Context,
	inputHash string,
	request *coordinator_dto.BuildRequest,
	loadContents sourceContentsLoader,
	snapshot *sourceSnapshot,
) (*annotator_dto.ProjectAnnotationResult, error) {
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, _ := l.Span(ctx, "CoordinatorService.executeBuild")
	defer span.End()

	defer reportBuildStats(snapshot, request)
	buildEpoch := s.invalidationEpoch.Load()
	ctx = withBuildEpoch(ctx, buildEpoch)
	ctx = workbudget.WithPriority(ctx, requestPriority(request))
	return s.serveOrBuild(ctx, span, inputHash, request, loadContents, buildEpoch, snapshot)
}

// serveOrBuild returns the Tier-2 cached result for an input hash, or builds it through
// the fast path when Tier 1 allows and the slow path otherwise.
//
// Takes span (trace.Span) which records the cache outcome.
// Takes inputHash (string) which is the Tier-2 key.
// Takes request (*coordinator_dto.BuildRequest) which is the build request.
// Takes loadContents (sourceContentsLoader) which reads the input files on a miss.
// Takes buildEpoch (uint64) which is the invalidation epoch the build started in.
// Takes snapshot (*sourceSnapshot) which is the build's source snapshot.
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
	snapshot *sourceSnapshot,
) (*annotator_dto.ProjectAnnotationResult, error) {
	ctx, l := logger_domain.From(ctx, log)
	cachedResult, err := s.cache.Get(ctx, inputHash)
	if err == nil {
		l.Trace(ctx, "Tier 2 cache HIT (annotation cache). Returning complete result.")
		span.SetAttributes(attribute.String("cache.tier2.status", "HIT"))
		cacheHitCount.Add(ctx, 1)
		statsOf(snapshot).tier2Hits.Add(1)
		s.markReadyFor(ctx, cachedResult, request)
		return cachedResult, nil
	}
	if !errors.Is(err, ErrCacheMiss) {
		l.ReportError(ctx, span, err, "Tier 2 cache adapter returned an unexpected error")
		cacheErrorCount.Add(ctx, 1)
	}

	l.Trace(ctx, "Tier 2 cache MISS. Checking Tier 1 (introspection cache)...")
	span.SetAttributes(attribute.String("cache.tier2.status", "MISS"))
	cacheMissCount.Add(ctx, 1)
	statsOf(snapshot).tier2Misses.Add(1)

	allSourceContents, err := loadContents(ctx)
	if err != nil {
		return nil, fmt.Errorf("reading build sources: %w", err)
	}

	tier1Result := s.checkTier1Cache(ctx, span, request, snapshot)
	tier1Result.contentBase = snapshot.contentBase(s.sourceIndex)
	recordTier1Outcome(snapshot, tier1Result.useFastPath)
	if tier1Result.useFastPath {
		result, err := s.executePartialBuild(ctx, tier1Result, request, allSourceContents, inputHash, buildEpoch, snapshot)
		if !errors.Is(err, annotator_domain.ErrIntrospectionStale) {
			return result, err
		}
		s.recordFastPathFallback(ctx)
	}

	return s.executeSlowPathBuild(ctx, request, allSourceContents, inputHash, tier1Result, buildEpoch, snapshot)
}

// annotateWithCachedIntrospection annotates components using cached introspection and
// reports an error if the annotator returns neither a result nor an error.
//
// Takes introspectionEntry (*IntrospectionCacheEntry) which holds the cached
// introspection.
// Takes annotatorOpts ([]annotator_domain.AnnotationOption) which configure the run.
//
// Returns *annotator_dto.ProjectAnnotationResult which is the annotation result.
// Returns *annotator_domain.IntrospectionSnapshot which is the refreshed introspection.
// Returns *annotator_domain.CompilationLogStore which holds the run's logs.
// Returns error when annotation fails or produced no result.
func (s *coordinatorService) annotateWithCachedIntrospection(
	ctx context.Context,
	introspectionEntry *IntrospectionCacheEntry,
	annotatorOpts []annotator_domain.AnnotationOption,
) (*annotator_dto.ProjectAnnotationResult, *annotator_domain.IntrospectionSnapshot, *annotator_domain.CompilationLogStore, error) {
	buildResult, snapshot, compilationLogs, buildErr := s.annotator.AnnotateProjectWithCachedIntrospection(
		ctx,
		introspectionEntry.ComponentGraph,
		introspectionEntry.VirtualModule,
		introspectionEntry.TypeResolver,
		annotatorOpts...,
	)
	if buildErr == nil && buildResult == nil {
		buildErr = errNilAnnotationResult
	}
	return buildResult, snapshot, compilationLogs, buildErr
}

// executePartialBuild implements the fast path for template-only changes. It skips the
// expensive type introspection step and jumps directly to the annotation step using
// cached introspection data.
//
// Takes tier1Result (tier1CacheResult) which holds the cached type introspection data
// from a previous full build and the Tier 1 key it was found under. The refreshed
// snapshot is stored there, and an empty key disables the store.
// Takes request (*coordinator_dto.BuildRequest) which specifies the build configuration
// and actions to perform.
// Takes allSourceContents (map[string][]byte) which contains the source file contents
// keyed by path.
// Takes fullHash (string) which identifies the cache key for storing results.
// Takes buildEpoch (uint64) which identifies the invalidation epoch used to reject stale
// cache writes.
// Takes sources (*sourceSnapshot) which is the build's source snapshot.
//
// Returns *annotator_dto.ProjectAnnotationResult which contains the annotated project
// output.
// Returns error when the annotation pipeline fails or artefact generation fails.
func (s *coordinatorService) executePartialBuild(
	ctx context.Context,
	tier1Result tier1CacheResult,
	request *coordinator_dto.BuildRequest,
	allSourceContents map[string][]byte,
	fullHash string,
	buildEpoch uint64,
	sources *sourceSnapshot,
) (*annotator_dto.ProjectAnnotationResult, error) {
	introspectionEntry, introspectionHash := tier1Result.entry, tier1Result.introspectionHash
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, "CoordinatorService.executePartialBuild")
	defer span.End()

	l.Internal(ctx, "Starting FAST PATH build (reusing cached introspection, only running Phase 2).")
	s.updateStatus(ctx, stateBuilding, s.GetStatus().Result, nil, request.CausationID)

	startTime := time.Now()
	entryReuse := s.newFastPathEntryReuse(ctx, request, introspectionEntry, sources, allSourceContents, introspectionHash)
	annotatorOpts := s.fastPathAnnotatorOptions(ctx, sources, request, tier1Result, entryReuse)

	buildResult, snapshot, compilationLogs, buildErr := s.annotateWithCachedIntrospection(ctx, introspectionEntry, annotatorOpts)
	duration := time.Since(startTime)
	partialBuildDuration.Record(ctx, float64(duration.Milliseconds()))
	fastPathBuildCount.Add(ctx, 1)

	l.Internal(ctx, "FAST PATH build completed.", logger_domain.Int64("duration_ms", duration.Milliseconds()))

	if errors.Is(buildErr, annotator_domain.ErrIntrospectionStale) {
		l.Internal(ctx, "FAST PATH declined: the edit changed an input of type introspection.")
		return nil, buildErr
	}

	buildResult, buildErr = entryReuse.compose(ctx, buildResult, buildErr)
	entryReuse.recordEntryKeysForSnapshot(ctx, buildResult, snapshot, introspectionEntry)

	s.outputDiagnosticsIfPresent(ctx, buildResult, buildErr, allSourceContents)

	if buildErr != nil {
		l.ReportError(ctx, span, buildErr, "Fast path annotation pipeline failed")

		if semanticErr, ok := errors.AsType[*annotator_dto.SemanticError](buildErr); ok {
			return s.handleSemanticError(ctx, semanticErr, buildResult, allSourceContents, compilationLogs, request)
		}

		s.updateStatus(ctx, stateFailed, s.GetStatus().Result, buildErr, request.CausationID)
		return nil, buildErr
	}

	s.storeRefreshedIntrospection(ctx, introspectionHash, introspectionEntry, snapshot, tier1Result.contentBase, buildEpoch)

	buildResult.AllSourceContents = allSourceContents

	if keepsResult(request) {
		s.writeTier2Cache(ctx, span, fullHash, buildEpoch, buildResult)
	}

	if entryReuse != nil {
		s.storeEntryResults(ctx, entryReuse.keysForSnapshot(ctx, snapshot, introspectionEntry),
			entryReuse.collector, buildResult, allSourceContents, buildEpoch, sources)
		s.fitEntryResults(request, buildResult)
	}
	s.markReadyFor(ctx, buildResult, request)
	return buildResult, nil
}

// fastPathAnnotatorOptions combines partial-build and entry-reuse options with the files
// known to match cached content.
//
// Takes snapshot (*sourceSnapshot) which is the build's source snapshot.
// Takes request (*coordinator_dto.BuildRequest) which supplies the build configuration.
// Takes tier1Result (tier1CacheResult) which holds the cached entry and the version the
// build's sources reflect.
// Takes entryReuse (*slowPathEntryReuse) which coordinates deferred entry reuse, or nil.
//
// Returns []annotator_domain.AnnotationOption which contains the assembled options.
func (s *coordinatorService) fastPathAnnotatorOptions(
	ctx context.Context,
	snapshot *sourceSnapshot,
	request *coordinator_dto.BuildRequest,
	tier1Result tier1CacheResult,
	entryReuse *slowPathEntryReuse,
) []annotator_domain.AnnotationOption {
	annotatorOpts := s.buildPartialAnnotatorOptions(ctx, snapshot, request, tier1Result.entry, entryReuse == nil, entryReuse.entryKeyStamp())
	if collector := entryReuse.entryCollector(); collector != nil {
		annotatorOpts = append(annotatorOpts, annotator_domain.WithAnnotatedComponentSink(collector.sink()))
	}
	annotatorOpts = append(annotatorOpts, entryReuse.annotationOptions()...)
	if unchanged := unchangedSinceCached(ctx, request, tier1Result.entry, snapshot, tier1Result.contentBase); unchanged != nil {
		annotatorOpts = append(annotatorOpts, annotator_domain.WithUnchangedSinceCached(unchanged))
	}
	return annotatorOpts
}

// slowPathAnnotatorOptions assembles the annotator options of a slow-path build.
//
// Takes snapshot (*sourceSnapshot) which is the build's source snapshot.
// Takes request (*coordinator_dto.BuildRequest) which supplies the build configuration.
// Takes entryCollector (*entryResultCollector) which gathers per-entry results to seed
// the entry-result cache, or nil.
// Takes stamp (*entryKeyStamp) which stamps the request's events with their entry keys,
// or nil.
//
// Returns []annotator_domain.AnnotationOption which contains the assembled options.
func slowPathAnnotatorOptions(
	snapshot *sourceSnapshot,
	request *coordinator_dto.BuildRequest,
	entryCollector *entryResultCollector,
	stamp *entryKeyStamp,
) []annotator_domain.AnnotationOption {
	annotatorOpts := snapshotReaderOptions(snapshot)
	if request.FaultTolerant {
		annotatorOpts = append(annotatorOpts, annotator_domain.WithFaultTolerance())
	}
	if request.RequestKind().IsEditor() {
		annotatorOpts = append(annotatorOpts, annotator_domain.WithEditorScopes())
	}
	if request.Resolver != nil {
		annotatorOpts = append(annotatorOpts, annotator_domain.WithResolver(request.Resolver))
	}
	if request.IsTargeted() {
		annotatorOpts = append(annotatorOpts, annotator_domain.WithChangedEntryPoints(request.EntryPoints))
	}
	annotatorOpts = append(annotatorOpts, requestSinkOptions(request, stamp)...)
	annotatorOpts = append(annotatorOpts, treeRetentionOptions(request)...)
	annotatorOpts = append(annotatorOpts, templateReleaseOption(request))
	if entryCollector != nil {
		annotatorOpts = append(annotatorOpts, annotator_domain.WithAnnotatedComponentSink(entryCollector.sink()))
	}
	return annotatorOpts
}

// requestSinkOptions returns the option that delivers per-component events to the
// request's sink, or none when the request has no sink.
//
// Takes request (*coordinator_dto.BuildRequest) which may carry a sink.
// Takes stamp (*entryKeyStamp) which stamps each event with its entry key, or nil.
//
// Returns []annotator_domain.AnnotationOption which holds at most one option.
func requestSinkOptions(request *coordinator_dto.BuildRequest, stamp *entryKeyStamp) []annotator_domain.AnnotationOption {
	if request == nil || request.ComponentSink.Deliver == nil {
		return nil
	}
	return []annotator_domain.AnnotationOption{annotator_domain.WithAnnotatedComponentSink(stamp.stampedSink(request.ComponentSink))}
}

// treeRetentionOptions selects which annotated trees the build keeps.
//
// Full editor analyses use the request's retention policy. A single-use build with a sink
// can release every consumed tree. Cached results keep all trees.
//
// Takes request (*coordinator_dto.BuildRequest) which may carry a retention.
//
// Returns []annotator_domain.AnnotationOption which holds at most one option.
func treeRetentionOptions(request *coordinator_dto.BuildRequest) []annotator_domain.AnnotationOption {
	if request == nil {
		return nil
	}
	if request.Lifetime.UsedOnce() && request.ComponentSink.Deliver != nil {
		return []annotator_domain.AnnotationOption{annotator_domain.WithTreeRetention(annotator_dto.ReleaseEveryTree())}
	}
	if request.TreeRetention.KeepsEveryTree() || !request.RequestKind().IsEditor() || keepsResult(request) {
		return nil
	}
	return []annotator_domain.AnnotationOption{annotator_domain.WithTreeRetention(request.TreeRetention)}
}

// templateReleaseOption releases parsed templates after annotation unless a component
// imports them or the request's retention policy keeps them.
//
// Takes request (*coordinator_dto.BuildRequest) which may carry a parse retention.
//
// Returns annotator_domain.AnnotationOption which applies the release.
func templateReleaseOption(request *coordinator_dto.BuildRequest) annotator_domain.AnnotationOption {
	if request == nil {
		return annotator_domain.WithTemplateRelease(annotator_dto.ParseRetention{})
	}
	return annotator_domain.WithTemplateRelease(request.ParseRetention)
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
// An unchanged snapshot is stored again only to record a new known content base, so the
// next change set can start from it.
//
// Takes introspectionHash (string) which is the Tier 1 key to store under.
// Takes cached (*IntrospectionCacheEntry) which is the entry the build started from.
// Takes snapshot (*annotator_domain.IntrospectionSnapshot) which is the state the build
// ran against.
// Takes contentBase (uint64) which is the source index version the build's sources
// reflect, or zero when unknown.
// Takes buildEpoch (uint64) which must still be current for the write to happen.
func (s *coordinatorService) storeRefreshedIntrospection(
	ctx context.Context,
	introspectionHash string,
	cached *IntrospectionCacheEntry,
	snapshot *annotator_domain.IntrospectionSnapshot,
	contentBase uint64,
	buildEpoch uint64,
) {
	if introspectionHash == "" || cached == nil || snapshot == nil {
		return
	}
	if snapshot.ComponentGraph == nil || snapshot.VirtualModule == nil || snapshot.TypeResolver == nil {
		return
	}
	unchanged := snapshot.ComponentGraph == cached.ComponentGraph && snapshot.VirtualModule == cached.VirtualModule
	if unchanged && (contentBase == 0 || contentBase == cached.ContentBase) {
		return
	}

	_, l := logger_domain.From(ctx, log)
	if !s.buildIsCurrent(ctx, buildEpoch) {
		l.Internal(ctx, "Skipping Tier 1 refresh - cache was invalidated during build.")
		return
	}

	refreshed := &IntrospectionCacheEntry{
		VirtualModule:  snapshot.VirtualModule,
		TypeResolver:   snapshot.TypeResolver,
		ComponentGraph: snapshot.ComponentGraph,
		Timestamp:      time.Now(),
		Version:        cached.Version,
		ContentBase:    contentBase,
	}
	if err := s.introspectionCache.Set(ctx, introspectionHash, refreshed); err != nil {
		l.Warn(ctx, "Failed to store the refreshed introspection snapshot in Tier 1", logger_domain.Error(err))
		cacheErrorCount.Add(ctx, 1)
		return
	}
	l.Internal(ctx, "Stored the refreshed introspection snapshot in Tier 1.")
}

// buildPartialAnnotatorOptions assembles annotator options for a partial (fast-path)
// build, including fault tolerance, resolver overrides, and targeted component scoping.
//
// Takes snapshot (*sourceSnapshot) which is the build's source snapshot.
// Takes request (*coordinator_dto.BuildRequest) which supplies the build configuration.
// Takes introspectionEntry (*IntrospectionCacheEntry) which provides the cached component
// graph used to scope the partial build.
// Takes scopeToEntryPoints (bool) which scopes the build to the request's entry points,
// or false when per-entry reuse selects the components instead.
// Takes stamp (*entryKeyStamp) which stamps the request's events with their entry keys,
// or nil.
//
// Returns []annotator_domain.AnnotationOption which contains the assembled options.
func (s *coordinatorService) buildPartialAnnotatorOptions(
	ctx context.Context,
	snapshot *sourceSnapshot,
	request *coordinator_dto.BuildRequest,
	introspectionEntry *IntrospectionCacheEntry,
	scopeToEntryPoints bool,
	stamp *entryKeyStamp,
) []annotator_domain.AnnotationOption {
	_, l := logger_domain.From(ctx, log)
	opts := snapshotReaderOptions(snapshot)
	if request.FaultTolerant {
		opts = append(opts, annotator_domain.WithFaultTolerance())
	}
	if request.RequestKind().IsEditor() {
		opts = append(opts, annotator_domain.WithEditorScopes())
	}
	if request.Resolver != nil {
		opts = append(opts, annotator_domain.WithResolver(request.Resolver))
	}
	opts = append(opts, requestSinkOptions(request, stamp)...)
	opts = append(opts, treeRetentionOptions(request)...)
	opts = append(opts, templateReleaseOption(request))

	if scopeToEntryPoints && len(request.EntryPoints) > 0 && len(request.EntryPoints) < len(introspectionEntry.ComponentGraph.Components) {
		changedHashedNames := s.resolveEntryPointsToHashedNames(ctx, request.EntryPoints, introspectionEntry.ComponentGraph)
		if len(changedHashedNames) > 0 {
			l.Internal(ctx, "Scoping fast-path build to targeted components",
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
// Takes introspectionHash (string) which is the cache key for introspection results.
//
// Returns tier1CacheResult which keeps the hashes for the slow path but disables the fast
// path.
func staleTier1Result(
	ctx context.Context,
	span trace.Span,
	introspectionHash string,
) tier1CacheResult {
	span.SetAttributes(attribute.String(attrCacheTier1Status, "STALE"))
	introspectionCacheMissCount.Add(ctx, 1)
	return tier1CacheResult{
		entry:             nil,
		introspectionHash: introspectionHash,
		contentBase:       0,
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
