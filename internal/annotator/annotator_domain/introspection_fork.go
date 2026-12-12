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

package annotator_domain

import (
	"bytes"
	"context"
	"fmt"
	"maps"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/resolver/resolver_domain"
)

// IntrospectionSnapshot holds an immutable component graph, virtual module, and type
// resolver for a build.
type IntrospectionSnapshot struct {
	// ComponentGraph holds the parsed components and their source contents.
	ComponentGraph *annotator_dto.ComponentGraph

	// VirtualModule holds the virtual components built from ComponentGraph.
	VirtualModule *annotator_dto.VirtualModule

	// TypeResolver resolves types against VirtualModule.
	TypeResolver *TypeResolver
}

// refreshMutableComponentData refreshes changed templates, styles and translations across
// the whole project.
//
// The cache key covers all sources, including untargeted files. An unchanged snapshot is
// returned directly. Changed components are copied into a fork that shares their script
// data.
//
// Takes reader (FSReaderPort) which reads the component files.
// Takes resolver (resolver_domain.ResolverPort) which resolves imports when a body-only
// script edit re-virtualises its component.
// Takes cached (*IntrospectionSnapshot) which is the published introspection state.
//
// Returns *IntrospectionSnapshot which is cached when nothing changed, or a fork holding
// the refreshed components.
// Returns error when reading or parsing a component file fails.
func (s *AnnotatorService) refreshMutableComponentData(
	ctx context.Context,
	reader FSReaderPort,
	resolver resolver_domain.ResolverPort,
	cached *IntrospectionSnapshot,
) (*IntrospectionSnapshot, error) {
	return s.refreshChangedComponentData(ctx, reader, resolver, cached, nil)
}

// refreshChangedComponentData refreshes changed templates, styles, and translations like
// refreshMutableComponentData, without comparing the components the caller vouches for.
//
// Takes reader (FSReaderPort) which reads the component files.
// Takes resolver (resolver_domain.ResolverPort) which resolves imports when a body-only
// script edit re-virtualises its component.
// Takes cached (*IntrospectionSnapshot) which is the published introspection state.
// Takes unchanged (func(path string) bool) which reports the component files known to
// hold the cached content, so they are not compared, or nil to compare every component.
//
// Returns *IntrospectionSnapshot which is cached when nothing changed, or a fork holding
// the refreshed components.
// Returns error when reading or parsing a component file fails.
func (s *AnnotatorService) refreshChangedComponentData(
	ctx context.Context,
	reader FSReaderPort,
	resolver resolver_domain.ResolverPort,
	cached *IntrospectionSnapshot,
	unchanged func(path string) bool,
) (*IntrospectionSnapshot, error) {
	componentGraph := cached.ComponentGraph
	candidateCount := len(componentGraph.Components)
	ctx, span, l := log.Span(ctx, "refreshMutableComponentData",
		logger_domain.Int("component_count", candidateCount))
	defer span.End()

	edits, err := collectComponentEdits(ctx, reader, s.componentSourceFor(resolver), componentGraph, unchanged)
	if err != nil {
		return nil, err
	}
	refreshed, freshContents, bodyRefreshed := edits.refreshed, edits.freshContents, edits.bodyRefreshed

	if len(refreshed) == 0 {
		l.Internal(ctx, "No component content changed; reusing the cached introspection snapshot")
		return cached, nil
	}

	l.Internal(ctx, "Refreshed mutable content into a forked introspection snapshot",
		logger_domain.Int("refreshed_count", len(refreshed)),
		logger_domain.Int("body_refreshed_count", len(bodyRefreshed)))
	fork := forkIntrospectionSnapshot(cached, refreshed, freshContents)
	if err := refreshVirtualBodies(ctx, fork, resolver, s.virtualisationMemo, bodyRefreshed); err != nil {
		return nil, err
	}
	if fork.VirtualModule != nil {
		fork.VirtualModule.ClientRuntimeActive = computeProjectClientRuntimeActive(fork.VirtualModule, s.componentRegistry)
	}
	return fork, nil
}

// componentEdits are the components a fast-path refresh replaces.
type componentEdits struct {
	// refreshed maps a hashed name to its refreshed component.
	refreshed map[string]*annotator_dto.ParsedComponent

	// freshContents maps a source path to its new content.
	freshContents map[string][]byte

	// bodyRefreshed lists the hashed names whose script bodies changed.
	bodyRefreshed map[string]bool
}

// collectComponentEdits reads the candidate components and refreshes those whose content
// changed.
//
// Takes reader (FSReaderPort) which reads the component files.
// Takes source (componentSource) which serves the edited contents' components and facts.
// Takes componentGraph (*annotator_dto.ComponentGraph) which is the cached graph.
// Takes unchanged (func(path string) bool) which reports the component files known to
// hold the cached content, or nil to compare every component.
//
// Returns componentEdits which holds the refreshed components.
// Returns error when reading or refreshing a component fails.
func collectComponentEdits(
	ctx context.Context,
	reader FSReaderPort,
	source componentSource,
	componentGraph *annotator_dto.ComponentGraph,
	unchanged func(path string) bool,
) (componentEdits, error) {
	ctx, l := logger_domain.From(ctx, log)
	edits := componentEdits{
		refreshed:     make(map[string]*annotator_dto.ParsedComponent),
		freshContents: make(map[string][]byte),
		bodyRefreshed: make(map[string]bool),
	}
	for hashedName, component := range componentGraph.Components {
		sourcePath := component.SourcePath
		if sourcePath == "" {
			l.Warn(ctx, "Component has no source path, skipping refresh",
				logger_domain.String("hashed_name", hashedName))
			continue
		}

		previous, known := componentGraph.AllSourceContents[sourcePath]
		if known && cachedContentHolds(ctx, reader, unchanged, sourcePath, previous) {
			continue
		}

		fileData, err := reader.ReadFile(ctx, sourcePath)
		if err != nil {
			return componentEdits{}, fmt.Errorf("failed to read component file '%s': %w", sourcePath, err)
		}
		if known && bytes.Equal(previous, fileData) {
			continue
		}

		refreshedComponent, bodyChanged, err := refreshComponent(ctx, source, component, previous, fileData)
		if err != nil {
			return componentEdits{}, err
		}
		if bodyChanged {
			edits.bodyRefreshed[hashedName] = true
		}
		edits.refreshed[hashedName] = refreshedComponent
		edits.freshContents[sourcePath] = fileData

		l.Trace(ctx, "Refreshed mutable data for component",
			logger_domain.String(logKeyPath, sourcePath),
			logger_domain.String("hashed_name", hashedName))
	}
	return edits, nil
}

// refreshComponent copies an edited component while retaining its cached classification.
//
// Template edits retain the cached script. Edits confined to function bodies use the new
// script. The shared component is never modified.
//
// Takes source (componentSource) which serves components and facts.
// Takes component (*annotator_dto.ParsedComponent) which is the snapshot's component.
// Takes previous ([]byte) which is the file the snapshot was built from, or nil.
// Takes fileData ([]byte) which is the edited file.
//
// Returns *annotator_dto.ParsedComponent which is the refreshed component.
// Returns bool which is true when the script's bodies changed and the component must be
// re-virtualised.
// Returns error which wraps ErrIntrospectionStale when introspection must run again.
func refreshComponent(
	ctx context.Context,
	source componentSource,
	component *annotator_dto.ParsedComponent,
	previous, fileData []byte,
) (*annotator_dto.ParsedComponent, bool, error) {
	if previous == nil || goScriptContent(previous) == goScriptContent(fileData) {
		refreshedComponent, err := reparseMutableComponentData(ctx, source, component, previous, fileData)
		return refreshedComponent, false, err
	}
	fresh, err := admitBodyRefresh(ctx, source, previous, fileData, component.SourcePath)
	if err != nil {
		return nil, false, err
	}
	refreshed := new(*fresh)
	refreshed.SourcePath = component.SourcePath
	refreshed.ModuleImportPath = component.ModuleImportPath
	refreshed.IsExternal = component.IsExternal
	refreshed.ComponentType = component.ComponentType
	return refreshed, true, nil
}

// componentSourceFor returns the service's component and facts source for the resolver's
// module.
//
// Takes resolver (resolver_domain.ResolverPort) which identifies the module.
//
// Returns componentSource which serves the refresh.
func (s *AnnotatorService) componentSourceFor(resolver resolver_domain.ResolverPort) componentSource {
	facts := s.componentFacts
	if facts == nil {
		facts = NewComponentFactsSource(s.cache, s.pathsConfig)
	}
	return componentSource{facts: facts, resolver: resolver}
}

// forkIntrospectionSnapshot replaces refreshed components in a copy of the cached
// snapshot.
//
// The fork copies mutable maps and components and shares the remaining immutable state.
//
// Takes cached (*IntrospectionSnapshot) which is the published snapshot to fork.
// Takes refreshed (map[string]*annotator_dto.ParsedComponent) which maps hashed names to
// refreshed components.
// Takes freshContents (map[string][]byte) which maps source paths to the file contents
// the refreshed components were parsed from.
//
// Returns *IntrospectionSnapshot which is the fork.
func forkIntrospectionSnapshot(
	cached *IntrospectionSnapshot,
	refreshed map[string]*annotator_dto.ParsedComponent,
	freshContents map[string][]byte,
) *IntrospectionSnapshot {
	graph := new(*cached.ComponentGraph)
	graph.Components = maps.Clone(cached.ComponentGraph.Components)
	maps.Copy(graph.Components, refreshed)
	graph.AllSourceContents = make(map[string][]byte, len(cached.ComponentGraph.AllSourceContents)+len(freshContents))
	maps.Copy(graph.AllSourceContents, cached.ComponentGraph.AllSourceContents)
	maps.Copy(graph.AllSourceContents, freshContents)

	fork := &IntrospectionSnapshot{
		ComponentGraph: graph,
		VirtualModule:  nil,
		TypeResolver:   cached.TypeResolver,
	}
	if cached.VirtualModule == nil {
		return fork
	}

	virtualModule := new(*cached.VirtualModule)
	virtualModule.ComponentsByHash = maps.Clone(cached.VirtualModule.ComponentsByHash)
	virtualModule.ComponentsByGoPath = maps.Clone(cached.VirtualModule.ComponentsByGoPath)
	if cached.VirtualModule.Graph == cached.ComponentGraph {
		virtualModule.Graph = graph
	}

	for hashedName, component := range refreshed {
		cachedVirtual, ok := virtualModule.ComponentsByHash[hashedName]
		if !ok || cachedVirtual == nil {
			continue
		}
		forkedVirtual := new(*cachedVirtual)
		forkedVirtual.Source = component
		virtualModule.ComponentsByHash[hashedName] = forkedVirtual
		if virtualModule.ComponentsByGoPath[cachedVirtual.CanonicalGoPackagePath] == cachedVirtual {
			virtualModule.ComponentsByGoPath[cachedVirtual.CanonicalGoPackagePath] = forkedVirtual
		}
	}

	fork.VirtualModule = virtualModule
	if cached.TypeResolver != nil {
		fork.TypeResolver = cached.TypeResolver.WithVirtualModule(virtualModule)
	}
	return fork
}

// contentChangeReader is a reader that can tell, without reading, whether a file still
// holds given content, such as a build snapshot that already hashed its inputs.
type contentChangeReader interface {
	// ContentUnchanged reports whether a file's current content equals previous.
	//
	// Takes path (string) which is the file.
	// Takes previous ([]byte) which is the content to compare with.
	//
	// Returns bool which is true only when the content is known to be unchanged.
	ContentUnchanged(ctx context.Context, path string, previous []byte) bool
}

// cachedContentHolds reports whether a component file is known to still hold its cached
// content, from the caller's knowledge or the reader's, sparing the read.
//
// Takes reader (FSReaderPort) which reads the component files.
// Takes unchanged (func(path string) bool) which reports files the caller knows are
// unchanged, or nil.
// Takes path (string) which is the component file.
// Takes previous ([]byte) which is its content when the snapshot was built.
//
// Returns bool which is false when neither can tell.
func cachedContentHolds(ctx context.Context, reader FSReaderPort, unchanged func(path string) bool, path string, previous []byte) bool {
	if unchanged != nil && unchanged(path) {
		return true
	}
	return contentUnchanged(ctx, reader, path, previous)
}

// contentUnchanged reports whether the reader can vouch that a component file still holds
// its previous content, sparing the read.
//
// Takes reader (FSReaderPort) which reads the component files.
// Takes path (string) which is the component file.
// Takes previous ([]byte) which is its content when the snapshot was built.
//
// Returns bool which is false when the reader cannot tell.
func contentUnchanged(ctx context.Context, reader FSReaderPort, path string, previous []byte) bool {
	changeReader, ok := reader.(contentChangeReader)
	return ok && changeReader.ContentUnchanged(ctx, path, previous)
}
