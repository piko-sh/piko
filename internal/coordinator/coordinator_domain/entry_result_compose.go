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
	"maps"
	"slices"
	"sync"

	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/logger/logger_domain"
)

// entryResultCollector gathers the per-component diagnostics of one build.
//
// It keeps the diagnostics, not the events, so it never holds an annotated tree. A build
// whose trees are released persists each entry from its event as it arrives instead.
type entryResultCollector struct {
	// persister persists each event's entry as it arrives, or nil for a build whose result
	// is kept, which stores its entries once it completes.
	persister *eagerEntryPersister

	// diagnostics maps hashed names to their components' own diagnostics under mu.
	diagnostics map[string][]*ast_domain.Diagnostic

	// mu guards diagnostics.
	mu sync.Mutex
}

// newEntryResultCollector creates an empty collector.
//
// Takes persister (*eagerEntryPersister) which persists each entry as it arrives, or nil.
//
// Returns *entryResultCollector which is ready to receive events.
func newEntryResultCollector(persister *eagerEntryPersister) *entryResultCollector {
	return &entryResultCollector{
		persister:   persister,
		diagnostics: make(map[string][]*ast_domain.Diagnostic),
		mu:          sync.Mutex{},
	}
}

// sink returns the annotator sink that feeds the collector.
//
// Returns annotator_dto.AnnotatedComponentSink which records each event.
func (c *entryResultCollector) sink() annotator_dto.AnnotatedComponentSink {
	return annotator_dto.AnnotatedComponentSink{Deliver: c.deliver, FirstSourcePath: "", Generation: 0}
}

// deliver records one event's diagnostics and hands the event to the persister.
//
// Takes event (*annotator_dto.AnnotatedComponentEvent) which is recorded.
//
// Concurrency: Multiple annotation workers may call it concurrently.
func (c *entryResultCollector) deliver(event *annotator_dto.AnnotatedComponentEvent) {
	c.mu.Lock()
	c.diagnostics[event.HashedName] = slices.Clone(event.Diagnostics)
	c.mu.Unlock()
	c.persister.persist(event)
}

// diagnosticsOf returns the recorded diagnostics of a component.
//
// Takes hashedName (string) which names the component.
//
// Returns []*ast_domain.Diagnostic which holds the component's own diagnostics.
// Returns bool which is false when no event was recorded for the component.
//
// Concurrency: Safe for concurrent use.
func (c *entryResultCollector) diagnosticsOf(hashedName string) ([]*ast_domain.Diagnostic, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	diagnostics, ok := c.diagnostics[hashedName]
	return diagnostics, ok
}

// entryReusePlan records which components of a full build are served from the
// entry-result cache and which are annotated afresh.
type entryReusePlan struct {
	// stages completes the composed result.
	stages annotator_domain.ProjectWideStagesPort

	// collector gathers the fresh components' events.
	collector *entryResultCollector

	// keys maps hashed names to their entry-result keys.
	keys map[string]string

	// reused maps hashed names to the cached entries served for them.
	reused map[string]*entryResult

	// reannotate lists, sorted, the components annotated afresh.
	reannotate []string

	// durable is true when the keys identify results across processes, so annotation
	// persistence may serve and store them.
	durable bool
}

// entryReuseStages returns the project-wide stages for full non-editor builds that can
// reuse cached component results.
//
// Takes request (*coordinator_dto.BuildRequest) which is the build request.
//
// Returns annotator_domain.ProjectWideStagesPort which completes composed results.
// Returns bool which is false when the request does not take part.
func (s *coordinatorService) entryReuseStages(request *coordinator_dto.BuildRequest) (annotator_domain.ProjectWideStagesPort, bool) {
	if s.entryResults == nil || request.RequestKind() != coordinator_dto.RequestFull {
		return nil, false
	}
	stages, ok := s.annotator.(annotator_domain.ProjectWideStagesPort)
	return stages, ok
}

// entryKeySet holds a build's entry-result keys and whether they are durable.
type entryKeySet struct {
	// keys maps hashed names to entry-result keys.
	keys map[string]string

	// treeDemand says which components' trees a used-once build needs, or nil to request all
	// trees.
	treeDemand coordinator_dto.TreeDemand

	// durable is true when the keys identify results across processes.
	durable bool

	// usedOnce limits loaded entries to this build and skips persisted trees the consumer
	// does not need.
	usedOnce bool
}

// factsOnly selects the persisted entries a single-use build can load without their
// trees.
//
// Takes virtualModule (*annotator_dto.VirtualModule) which holds the components.
//
// Returns map[string]struct{} which holds the keys, or nil for a kept build or without a
// demand.
func (k entryKeySet) factsOnly(virtualModule *annotator_dto.VirtualModule) map[string]struct{} {
	if !k.usedOnce || k.treeDemand == nil {
		return nil
	}
	skipped := make(map[string]struct{})
	for hashedName, key := range k.keys {
		if component := virtualModule.ComponentsByHash[hashedName]; key != "" && component != nil && !k.treeDemand(key, component) {
			skipped[key] = struct{}{}
		}
	}
	return skipped
}

// planEntries splits a build's components into those served from the entry-result cache
// and those to annotate afresh.
//
// Takes stages (annotator_domain.ProjectWideStagesPort) which completes the result.
// Takes collector (*entryResultCollector) which gathers the fresh components' events.
// Takes keys (entryKeySet) which maps hashed names to entry-result keys.
// Takes virtualModule (*annotator_dto.VirtualModule) which holds the components.
// Takes contents (map[string][]byte) which holds the build's source contents.
// Takes snapshot (*sourceSnapshot) which is the build's source snapshot.
//
// Returns *entryReusePlan which records the split.
func (s *coordinatorService) planEntries(
	ctx context.Context,
	stages annotator_domain.ProjectWideStagesPort,
	collector *entryResultCollector,
	keys entryKeySet,
	virtualModule *annotator_dto.VirtualModule,
	contents map[string][]byte,
	snapshot *sourceSnapshot,
) *entryReusePlan {
	ctx, l := logger_domain.From(ctx, log)
	plan := &entryReusePlan{
		stages:     stages,
		collector:  collector,
		keys:       keys.keys,
		reused:     make(map[string]*entryResult),
		reannotate: nil,
		durable:    keys.durable,
	}
	hashedNames := slices.Sorted(maps.Keys(virtualModule.ComponentsByHash))
	var persisted map[string]*entryResult
	if plan.durable {
		persisted = s.loadPersistedEntries(ctx, plan.keys, hashedNames, keys.factsOnly(virtualModule))
		if !keys.usedOnce {
			for key, entry := range persisted {
				s.entryResults.put(key, entry)
			}
		}
	}
	for _, hashedName := range hashedNames {
		if cached, hit := s.reusableEntry(ctx, plan.keys[hashedName], persisted, contents, snapshot); hit {
			plan.reused[hashedName] = cached
			continue
		}
		plan.reannotate = append(plan.reannotate, hashedName)
	}
	l.Internal(ctx, "Planned per-entry annotation reuse",
		logger_domain.Int("reused", len(plan.reused)),
		logger_domain.Int("reannotated", len(plan.reannotate)))
	return plan
}

// loadPersistedEntries loads durable entries missing from the in-memory cache.
//
// Only callers retaining the build result may keep the entries.
//
// Takes keys (map[string]string) which maps hashed names to durable entry-result keys.
// Takes hashedNames ([]string) which lists the build's components.
// Takes factsOnly (map[string]struct{}) which holds the keys loaded without their trees.
//
// Returns map[string]*entryResult which maps keys to the loaded entries.
func (s *coordinatorService) loadPersistedEntries(
	ctx context.Context,
	keys map[string]string,
	hashedNames []string,
	factsOnly map[string]struct{},
) map[string]*entryResult {
	if !s.annotationPersistence.Persists() {
		return nil
	}
	missing := make([]string, 0, len(hashedNames))
	for _, hashedName := range hashedNames {
		if key := keys[hashedName]; key != "" && !s.entryResults.contains(key) {
			missing = append(missing, key)
		}
	}
	return s.annotationPersistence.loadAll(ctx, missing, factsOnly)
}

// reusableEntry returns a cached or just loaded entry whose stylesheets and static asset
// files are unchanged.
//
// Takes key (string) which is the entry-result key, or empty when it has none.
// Takes persisted (map[string]*entryResult) which holds the entries loaded from the store
// for this build, consulted before the in-memory cache.
// Takes contents (map[string][]byte) which holds the build's source contents.
// Takes snapshot (*sourceSnapshot) which is the build's source snapshot.
//
// Returns *entryResult which is the entry on a hit.
// Returns bool which is false on a miss.
func (s *coordinatorService) reusableEntry(
	ctx context.Context,
	key string,
	persisted map[string]*entryResult,
	contents map[string][]byte,
	snapshot *sourceSnapshot,
) (*entryResult, bool) {
	if key == "" {
		return nil, false
	}
	cached, hit := persisted[key]
	if !hit {
		cached, hit = s.entryResults.get(key)
	}
	if !hit {
		return nil, false
	}
	for path, digest := range cached.styleDigests {
		current, ok := s.stylesheetDigest(ctx, snapshot, contents, path)
		if !ok || current != digest {
			return nil, false
		}
	}
	if !s.assetsUnchanged(ctx, cached.assetIdentities) {
		return nil, false
	}
	return cached, true
}

// stylesheetDigest hashes a stylesheet as the build sees it.
//
// Takes snapshot (*sourceSnapshot) which is the build's source snapshot.
// Takes contents (map[string][]byte) which holds the build's source contents.
// Takes path (string) which is the stylesheet.
//
// Returns string which is the content hash.
// Returns bool which is false when the stylesheet cannot be read.
func (*coordinatorService) stylesheetDigest(ctx context.Context, snapshot *sourceSnapshot, contents map[string][]byte, path string) (string, bool) {
	if content, ok := contents[path]; ok {
		return hashBytes(content), true
	}
	if snapshot == nil {
		return "", false
	}
	content, err := snapshot.ReadFile(ctx, path)
	if err != nil {
		return "", false
	}
	return hashBytes(content), true
}

// composeEntryResults merges cached and newly annotated components and runs the
// project-wide checks.
//
// Each served result owns its header and shares its read-only AST with the cache.
// Diagnostics are collected in hashed-name order.
//
// Takes plan (*entryReusePlan) which is nil when the build does not reuse entries.
// Takes request (*coordinator_dto.BuildRequest) which supplies the error policy.
// Takes fresh (*annotator_dto.ProjectAnnotationResult) which holds the fresh components.
// Takes freshErr (error) which is the fresh annotation's error.
//
// Returns *annotator_dto.ProjectAnnotationResult which is the composed result, or fresh
// unchanged when there is no plan or the fresh annotation failed.
// Returns error which is the SemanticError of the composed result, or freshErr.
func composeEntryResults(
	ctx context.Context,
	plan *entryReusePlan,
	request *coordinator_dto.BuildRequest,
	fresh *annotator_dto.ProjectAnnotationResult,
	freshErr error,
) (*annotator_dto.ProjectAnnotationResult, error) {
	if plan == nil || freshErr != nil || fresh == nil || fresh.VirtualModule == nil {
		return fresh, freshErr
	}
	components := fresh.VirtualModule.ComponentsByHash
	composed := &annotator_dto.ProjectAnnotationResult{
		ComponentResults:        make(map[string]*annotator_dto.AnnotationResult, len(components)),
		AllSourceContents:       fresh.AllSourceContents,
		VirtualModule:           fresh.VirtualModule,
		Types:                   fresh.Types,
		AllDiagnostics:          nil,
		FinalAssetManifest:      nil,
		EntryKeys:               fresh.EntryKeys,
		AnnotatedComponentCount: len(components),
	}
	for _, hashedName := range slices.Sorted(maps.Keys(components)) {
		if cached, reused := plan.reused[hashedName]; reused {
			composed.ComponentResults[hashedName] = cloneEntryResult(cached.result, fresh.VirtualModule)
			composed.AllDiagnostics = append(composed.AllDiagnostics, cached.diagnostics...)
			continue
		}
		if diagnostics, recorded := plan.collector.diagnosticsOf(hashedName); recorded {
			composed.AllDiagnostics = append(composed.AllDiagnostics, diagnostics...)
		}
		if result, annotated := fresh.ComponentResults[hashedName]; annotated {
			composed.ComponentResults[hashedName] = result
		}
	}
	return composed, plan.stages.CompleteProjectResult(ctx, composed, request.FaultTolerant)
}

// cloneEntryResult copies a result header for the new build's virtual module while
// sharing the read-only annotated AST.
//
// Takes cached (*annotator_dto.AnnotationResult) which is the cached result.
// Takes virtualModule (*annotator_dto.VirtualModule) which is the build's module.
//
// Returns *annotator_dto.AnnotationResult which is the build's own result header. Its AST
// must not be written.
func cloneEntryResult(cached *annotator_dto.AnnotationResult, virtualModule *annotator_dto.VirtualModule) *annotator_dto.AnnotationResult {
	clone := *cached
	clone.VirtualModule = virtualModule
	clone.EditorScopes = nil
	return &clone
}

// storeEntryResults caches the freshly annotated components of a successful full build,
// and hands them to the background writer to persist when the keys are durable.
//
// Takes keys (entryKeySet) which maps hashed names to entry-result keys.
// Takes collector (*entryResultCollector) which holds the fresh components' events.
// Takes result (*annotator_dto.ProjectAnnotationResult) which is the final result.
// Takes contents (map[string][]byte) which holds the build's source contents.
// Takes buildEpoch (uint64) which must still be current for the write to happen.
// Takes snapshot (*sourceSnapshot) which is the build's source snapshot.
func (s *coordinatorService) storeEntryResults(
	ctx context.Context,
	keys entryKeySet,
	collector *entryResultCollector,
	result *annotator_dto.ProjectAnnotationResult,
	contents map[string][]byte,
	buildEpoch uint64,
	snapshot *sourceSnapshot,
) {
	ctx, l := logger_domain.From(ctx, log)
	if collector == nil || result == nil || !s.buildIsCurrent(ctx, buildEpoch) {
		return
	}
	stored := 0
	persisted := make(map[string]*entryResult)
	for _, hashedName := range slices.Sorted(maps.Keys(keys.keys)) {
		key := keys.keys[hashedName]
		diagnostics, recorded := collector.diagnosticsOf(hashedName)
		componentResult := result.ComponentResults[hashedName]
		if !recorded || componentResult == nil || componentResult.EditorScopes != nil || componentResult.TreeReleased {
			continue
		}
		styleDigests, ok := s.styleDigestsOf(ctx, componentResult, contents, snapshot)
		if !ok {
			continue
		}
		assetIdentities, ok := s.assetIdentitiesOf(ctx, componentResult)
		if !ok {
			continue
		}
		seam := entrySeamFactsOf(result.VirtualModule, hashedName)
		entry := &entryResult{
			result:              componentResult,
			styleDigests:        styleDigests,
			assetIdentities:     assetIdentities,
			shortScopeID:        seam.shortScopeID,
			closureFingerprint:  seam.closureFingerprint,
			diagnostics:         diagnostics,
			pureRenderSummary:   seam.pureRenderSummary,
			renderPurity:        seam.renderPurity,
			clientRuntimeActive: seam.clientRuntimeActive,
		}
		s.entryResults.put(key, entry)
		if keys.durable {
			persisted[key] = entry
		}
		stored++
	}
	s.persistWriter.enqueue(ctx, persisted)
	l.Trace(ctx, "Stored per-entry annotation results", logger_domain.Int("stored", stored))
}

// fitEntryResults bounds the entry-result cache to the versions it keeps of each
// component of the project a full build covered.
//
// Takes request (*coordinator_dto.BuildRequest) which is the build request.
// Takes result (*annotator_dto.ProjectAnnotationResult) which is the build's result.
func (s *coordinatorService) fitEntryResults(request *coordinator_dto.BuildRequest, result *annotator_dto.ProjectAnnotationResult) {
	if result == nil || result.VirtualModule == nil || !request.RequestKind().CoversProject() {
		return
	}
	s.entryResults.fitToProject(s.getEffectiveResolver(request).GetBaseDir(), len(result.VirtualModule.ComponentsByHash))
}

// styleDigestsOf hashes the stylesheets a component imported through CSS @import.
//
// Takes componentResult (*annotator_dto.AnnotationResult) which lists the stylesheets.
// Takes contents (map[string][]byte) which holds the build's source contents.
// Takes snapshot (*sourceSnapshot) which is the build's source snapshot.
//
// Returns map[string]string which maps stylesheet paths to content hashes.
// Returns bool which is false when a stylesheet cannot be read.
func (s *coordinatorService) styleDigestsOf(
	ctx context.Context,
	componentResult *annotator_dto.AnnotationResult,
	contents map[string][]byte,
	snapshot *sourceSnapshot,
) (map[string]string, bool) {
	digests := make(map[string]string, len(componentResult.ImportedStylePaths))
	for _, path := range componentResult.ImportedStylePaths {
		digest, ok := s.stylesheetDigest(ctx, snapshot, contents, path)
		if !ok {
			return nil, false
		}
		digests[path] = digest
	}
	return digests, true
}

// slowPathEntryReuse lets a slow-path full build serve from the entry-result cache the
// components whose closure and surface key are unchanged, once introspection has built
// the virtual module and its type facts, and seeds the cache with the others.
type slowPathEntryReuse struct {
	// service owns the entry-result cache.
	service *coordinatorService

	// request is the build request.
	request *coordinator_dto.BuildRequest

	// snapshot is the build's source snapshot.
	snapshot *sourceSnapshot

	// stages completes a composed result.
	stages annotator_domain.ProjectWideStagesPort

	// collector gathers the annotated components' events.
	collector *entryResultCollector

	// plan is the reuse the planner chose, or nil while every component is annotated.
	plan *entryReusePlan

	// contents holds the build's source contents.
	contents map[string][]byte

	// keys maps hashed names to entry-result keys once the planner computed them.
	keys map[string]string

	// stamp stamps the request's events with the keys once the planner computed them.
	stamp *entryKeyStamp

	// tier1Key is the build's introspection key.
	tier1Key string

	// durable is true once the planner computed durable keys.
	durable bool
}

// newSlowPathEntryReuse prepares entry reuse for a slow-path build.
//
// Takes request (*coordinator_dto.BuildRequest) which is the build request.
// Takes snapshot (*sourceSnapshot) which is the build's source snapshot.
// Takes contents (map[string][]byte) which holds the build's source contents.
// Takes tier1Key (string) which is the build's introspection key.
//
// Returns *slowPathEntryReuse which is nil when the request does not take part.
func (s *coordinatorService) newSlowPathEntryReuse(
	ctx context.Context,
	request *coordinator_dto.BuildRequest,
	snapshot *sourceSnapshot,
	contents map[string][]byte,
	tier1Key string,
) *slowPathEntryReuse {
	stages, ok := s.entryReuseStages(request)
	if !ok {
		return nil
	}
	return &slowPathEntryReuse{
		service:   s,
		request:   request,
		snapshot:  snapshot,
		stages:    stages,
		collector: newEntryResultCollector(s.newEagerEntryPersister(ctx, request, contents, snapshot)),
		plan:      nil,
		contents:  contents,
		keys:      nil,
		durable:   false,
		stamp:     newEntryKeyStamp(nil),
		tier1Key:  tier1Key,
	}
}

// entryKeyStamp returns the stamp that carries the planned keys to the request's events.
//
// Returns *entryKeyStamp which is nil when the build does not take part.
func (r *slowPathEntryReuse) entryKeyStamp() *entryKeyStamp {
	if r == nil {
		return nil
	}
	return r.stamp
}

// recordEntryKeys sets the build's entry keys on its result, computing them when the
// planner was not consulted.
//
// Takes phase1Result (*annotator_domain.Phase1Result) which holds the build's result.
func (r *slowPathEntryReuse) recordEntryKeys(ctx context.Context, phase1Result *annotator_domain.Phase1Result) {
	if r == nil || phase1Result == nil || phase1Result.Annotations == nil {
		return
	}
	keySet := r.keysFor(ctx, phase1Result)
	r.keys = keySet.keys
	r.durable = keySet.durable
	phase1Result.Annotations.EntryKeys = r.keys
}

// entryCollector returns the collector that seeds the entry-result cache.
//
// Returns *entryResultCollector which is nil when the build does not take part.
func (r *slowPathEntryReuse) entryCollector() *entryResultCollector {
	if r == nil {
		return nil
	}
	return r.collector
}

// annotationOptions returns the option that lets the annotator consult the planner.
//
// Returns []annotator_domain.AnnotationOption which is empty when the build does not take
// part.
func (r *slowPathEntryReuse) annotationOptions() []annotator_domain.AnnotationOption {
	if r == nil {
		return nil
	}
	return []annotator_domain.AnnotationOption{annotator_domain.WithEntryReusePlanner(r.planEntries)}
}

// planEntries keys the build's components and chooses those to annotate.
//
// Takes virtualModule (*annotator_dto.VirtualModule) which holds every component.
// Takes typeFacts (annotator_dto.TypeFacts) which are the build's type facts.
//
// Returns []string which lists the components to annotate.
// Returns bool which is false when no component can be served from the cache, so the
// build annotates every component as usual.
func (r *slowPathEntryReuse) planEntries(
	ctx context.Context,
	virtualModule *annotator_dto.VirtualModule,
	typeFacts annotator_dto.TypeFacts,
) ([]string, bool) {
	r.keys, r.durable = r.service.entryKeysFor(ctx, r.request, r.snapshot, virtualModule, typeFacts, r.tier1Key, r.contents)
	r.stamp.set(r.keys)
	keySet := entryKeySet{keys: r.keys, durable: r.durable, usedOnce: r.request.Lifetime.UsedOnce(), treeDemand: r.request.TreeDemand}
	r.collector.persister.setKeys(keySet)
	plan := r.service.planEntries(ctx, r.stages, r.collector, keySet, virtualModule, r.contents, r.snapshot)
	if len(plan.reused) == 0 {
		return nil, false
	}
	r.plan = plan
	return plan.reannotate, true
}

// compose merges the served and annotated components when the planner chose reuse, and
// checks the composed result against a forced slow path when the shadow is on.
//
// Takes fresh (*annotator_dto.ProjectAnnotationResult) which holds the annotated
// components.
// Takes freshErr (error) which is the annotation's error.
//
// Returns *annotator_dto.ProjectAnnotationResult which is the composed result, or fresh
// unchanged without reuse.
// Returns error which is the composed result's error, a shadow mismatch, or freshErr.
func (r *slowPathEntryReuse) compose(
	ctx context.Context,
	fresh *annotator_dto.ProjectAnnotationResult,
	freshErr error,
) (*annotator_dto.ProjectAnnotationResult, error) {
	if r == nil || r.plan == nil {
		return fresh, freshErr
	}
	return composeEntryResults(ctx, r.plan, r.request, fresh, freshErr)
}

// keysFor returns the entry-result keys to store the build's annotated components under,
// computing them when the planner was not consulted.
//
// Takes phase1Result (*annotator_domain.Phase1Result) which holds the build's virtual
// module and type facts.
//
// Returns entryKeySet which maps hashed names to keys and says whether they are durable.
func (r *slowPathEntryReuse) keysFor(ctx context.Context, phase1Result *annotator_domain.Phase1Result) entryKeySet {
	if r.keys != nil || phase1Result == nil {
		return entryKeySet{keys: r.keys, durable: r.durable, usedOnce: r.request.Lifetime.UsedOnce(), treeDemand: r.request.TreeDemand}
	}
	keys, durable := r.service.entryKeysFor(ctx, r.request, r.snapshot, phase1Result.VirtualModule,
		typeFactsOf(phase1Result.TypeResolver), r.tier1Key, r.contents)
	return entryKeySet{keys: keys, durable: durable, usedOnce: r.request.Lifetime.UsedOnce(), treeDemand: r.request.TreeDemand}
}

// newFastPathEntryReuse prepares callback-driven entry reuse for a fast-path full build.
// Reuse planning runs inside the annotator after refreshChangedComponentData updates
// ClientRuntimeActive and component metadata on the forked virtual module.
//
// Takes request (*coordinator_dto.BuildRequest) which is the build request.
// Takes introspectionEntry (*IntrospectionCacheEntry) which holds the cached components.
// Takes snapshot (*sourceSnapshot) which is the build's source snapshot.
// Takes contents (map[string][]byte) which holds the build's source contents.
// Takes tier1Key (string) which is the build's introspection key.
//
// Returns *slowPathEntryReuse which is nil when the request does not take part.
func (s *coordinatorService) newFastPathEntryReuse(
	ctx context.Context,
	request *coordinator_dto.BuildRequest,
	introspectionEntry *IntrospectionCacheEntry,
	snapshot *sourceSnapshot,
	contents map[string][]byte,
	tier1Key string,
) *slowPathEntryReuse {
	if introspectionEntry == nil || introspectionEntry.VirtualModule == nil || namesASubset(request, introspectionEntry) {
		return nil
	}
	return s.newSlowPathEntryReuse(ctx, request, snapshot, contents, tier1Key)
}

// recordEntryKeysForSnapshot sets the build's entry keys on result using the refreshed
// introspection snapshot when the planner was not consulted.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which receives the keys.
// Takes snapshot (*annotator_domain.IntrospectionSnapshot) which is the refreshed fork,
// or nil.
// Takes fallback (*IntrospectionCacheEntry) which supplies cached introspection when
// snapshot is nil.
func (r *slowPathEntryReuse) recordEntryKeysForSnapshot(
	ctx context.Context,
	result *annotator_dto.ProjectAnnotationResult,
	snapshot *annotator_domain.IntrospectionSnapshot,
	fallback *IntrospectionCacheEntry,
) {
	if r == nil || result == nil {
		return
	}
	keySet := r.keysForSnapshot(ctx, snapshot, fallback)
	r.keys = keySet.keys
	r.durable = keySet.durable
	result.EntryKeys = r.keys
}

// keysForSnapshot returns the entry-result keys to store a fast-path build's annotated
// components under, falling back to snapshot or cached introspection when the planner was
// not consulted.
//
// Takes snapshot (*annotator_domain.IntrospectionSnapshot) which is the refreshed fork,
// or nil.
// Takes fallback (*IntrospectionCacheEntry) which supplies cached introspection when
// snapshot is nil.
//
// Returns entryKeySet which maps hashed names to keys and says whether they are durable.
func (r *slowPathEntryReuse) keysForSnapshot(
	ctx context.Context,
	snapshot *annotator_domain.IntrospectionSnapshot,
	fallback *IntrospectionCacheEntry,
) entryKeySet {
	if r.keys != nil {
		return entryKeySet{keys: r.keys, durable: r.durable, usedOnce: r.request.Lifetime.UsedOnce(), treeDemand: r.request.TreeDemand}
	}
	var virtualModule *annotator_dto.VirtualModule
	var typeResolver *annotator_domain.TypeResolver
	if snapshot != nil && snapshot.VirtualModule != nil {
		virtualModule = snapshot.VirtualModule
		typeResolver = snapshot.TypeResolver
	} else if fallback != nil {
		virtualModule = fallback.VirtualModule
		typeResolver = fallback.TypeResolver
	}
	if virtualModule == nil {
		return entryKeySet{keys: nil, durable: false, usedOnce: r.request.Lifetime.UsedOnce(), treeDemand: r.request.TreeDemand}
	}
	keys, durable := r.service.entryKeysFor(ctx, r.request, r.snapshot, virtualModule,
		typeFactsOf(typeResolver), r.tier1Key, r.contents)
	return entryKeySet{keys: keys, durable: durable, usedOnce: r.request.Lifetime.UsedOnce(), treeDemand: r.request.TreeDemand}
}

// typeFactsOf returns a resolver's type facts.
//
// Takes resolver (*annotator_domain.TypeResolver) which may be nil.
//
// Returns annotator_dto.TypeFacts which is nil when the resolver has none.
func typeFactsOf(resolver *annotator_domain.TypeResolver) annotator_dto.TypeFacts {
	if resolver == nil {
		return nil
	}
	return resolver.TypeFacts()
}

// namesASubset reports whether a full request names fewer entry points than the cached
// graph holds. Such a build annotates only its entries, as the slow path does, so it
// takes the scoped fast path instead of composing every component.
//
// Takes request (*coordinator_dto.BuildRequest) which is the build request.
// Takes introspectionEntry (*IntrospectionCacheEntry) which holds the cached graph.
//
// Returns bool which is true for a subset request.
func namesASubset(request *coordinator_dto.BuildRequest, introspectionEntry *IntrospectionCacheEntry) bool {
	graph := introspectionEntry.ComponentGraph
	return graph != nil && len(request.EntryPoints) < len(graph.Components)
}
