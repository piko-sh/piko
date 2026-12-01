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
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"path"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/internal/workbudget"
)

func newBudgetedTestAnnotatorService(t *testing.T, collectionService CollectionServicePort, budget *workbudget.Budget) *AnnotatorService {
	t.Helper()

	resolver := &resolver_domain.MockResolver{
		GetBaseDirFunc:    func() string { return "/project" },
		GetModuleNameFunc: func() string { return "example.com/project" },
		ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
			return importPath, nil
		},
	}

	return NewAnnotatorService(&AnnotatorServiceConfig{
		Resolver:          resolver,
		CollectionService: collectionService,
		InMemoryMode:      true,
	}, WithWorkBudget(budget))
}

func collectionTestGraph(componentCount int) (*annotator_dto.ComponentGraph, []annotator_dto.EntryPoint) {
	graph := &annotator_dto.ComponentGraph{
		Components:       map[string]*annotator_dto.ParsedComponent{},
		PathToHashedName: map[string]string{},
		HashedNameToPath: map[string]string{},
	}
	var entryPoints []annotator_dto.EntryPoint
	for index := range componentCount {
		sourcePath := fmt.Sprintf("/project/pages/section%02d/{slug}.pk", index)
		provider := "markdown"
		if index%5 == 3 {
			provider = "missing"
		}
		graph.Components[fmt.Sprintf("component_%02d", index)] = &annotator_dto.ParsedComponent{
			SourcePath:         sourcePath,
			HasCollection:      true,
			CollectionProvider: provider,
			CollectionName:     fmt.Sprintf("collection%02d", index),
		}
		entryPoints = append(entryPoints, annotator_dto.EntryPoint{Path: sourcePath, IsPage: true})
	}
	graph.Components["about"] = &annotator_dto.ParsedComponent{SourcePath: "/project/pages/about.pk"}
	entryPoints = append(entryPoints, annotator_dto.EntryPoint{Path: "/project/pages/about.pk", IsPage: true})
	return graph, entryPoints
}

func jitteredCollectionService() *MockCollectionService {
	return &MockCollectionService{
		ProcessCollectionDirectiveFunc: func(
			_ context.Context,
			directive *collection_dto.CollectionDirectiveInfo,
		) ([]*collection_dto.CollectionEntryPoint, error) {
			if directive.ProviderName == "missing" {
				return nil, fmt.Errorf("%w: unknown collection provider 'missing'", collection_dto.ErrProviderNotFound)
			}
			hasher := fnv.New32a()
			_, _ = hasher.Write([]byte(directive.CollectionName))
			for range hasher.Sum32() % 64 {
				runtime.Gosched()
			}
			var entryPoints []*collection_dto.CollectionEntryPoint
			for item := range 3 {
				entryPoints = append(entryPoints, &collection_dto.CollectionEntryPoint{
					Path:                 path.Join("/project/content", directive.CollectionName, fmt.Sprintf("item%d.md", item)),
					DynamicCollection:    directive.CollectionName,
					DynamicProvider:      directive.ProviderName,
					RoutePatternOverride: fmt.Sprintf("/%s/item%d", directive.CollectionName, item),
					IsPage:               true,
				})
			}
			return entryPoints, nil
		},
	}
}

func serialCollectionExpansion(
	t *testing.T,
	svc *AnnotatorService,
	graph *annotator_dto.ComponentGraph,
	entryPoints []annotator_dto.EntryPoint,
) ([]annotator_dto.EntryPoint, []string) {
	t.Helper()

	var expanded []annotator_dto.EntryPoint
	var diagnosticPaths []string
	covered := map[string]bool{}
	for _, parsedComp := range collectionComponentsBySourcePath(graph) {
		componentEPs, err := svc.expandSingleCollectionComponent(t.Context(), parsedComp, &annotationOptions{})
		if errors.Is(err, collection_dto.ErrProviderNotFound) {
			diagnosticPaths = append(diagnosticPaths, parsedComp.SourcePath)
			covered[parsedComp.SourcePath] = true
			continue
		}
		require.NoError(t, err)
		expanded = append(expanded, componentEPs...)
		covered[parsedComp.SourcePath] = true
	}
	for _, entryPoint := range entryPoints {
		if !covered[entryPoint.Path] {
			expanded = append(expanded, entryPoint)
		}
	}
	return expanded, diagnosticPaths
}

func TestParallelCollectionExpansionEqualsSerialOverTwentyRuns(t *testing.T) {
	t.Parallel()

	graph, entryPoints := collectionTestGraph(16)
	budget := workbudget.New(4, 0)
	svc := newBudgetedTestAnnotatorService(t, jitteredCollectionService(), budget)
	expectedEntryPoints, expectedDiagnosticPaths := serialCollectionExpansion(t, svc, graph, entryPoints)
	require.Len(t, expectedDiagnosticPaths, 3)

	for run := range 20 {
		expanded, diagnostics, err := svc.expandCollectionDirectives(t.Context(), graph, entryPoints, &annotationOptions{})
		require.NoError(t, err, "run %d", run)
		require.Equal(t, expectedEntryPoints, expanded, "run %d", run)
		diagnosticPaths := make([]string, 0, len(diagnostics))
		for _, diagnostic := range diagnostics {
			assert.Equal(t, annotator_dto.CodeCollectionProviderNotFound, diagnostic.Code)
			diagnosticPaths = append(diagnosticPaths, diagnostic.SourcePath)
		}
		require.Equal(t, expectedDiagnosticPaths, diagnosticPaths, "run %d", run)
	}

	stats := budget.Stats()
	assert.LessOrEqual(t, stats.PeakInUse, 4)
	assert.Equal(t, uint64(20*16), stats.BackgroundAcquired)
	assert.Equal(t, 0, stats.InUse)
}

func TestParallelCollectionExpansionReturnsFirstOtherErrorAndCancels(t *testing.T) {
	t.Parallel()

	graph, entryPoints := collectionTestGraph(8)
	var cancelled atomic.Int64
	collectionService := &MockCollectionService{
		ProcessCollectionDirectiveFunc: func(
			ctx context.Context,
			directive *collection_dto.CollectionDirectiveInfo,
		) ([]*collection_dto.CollectionEntryPoint, error) {
			if directive.CollectionName == "collection05" {
				return nil, errors.New("network timeout fetching content")
			}
			<-ctx.Done()
			cancelled.Add(1)
			return nil, ctx.Err()
		},
	}
	svc := newBudgetedTestAnnotatorService(t, collectionService, workbudget.New(8, 0))

	_, diagnostics, err := svc.expandCollectionDirectives(t.Context(), graph, entryPoints, &annotationOptions{})
	require.Error(t, err)
	assert.Equal(t, `expanding collection component "/project/pages/section05/{slug}.pk": expanding collection directive for /project/pages/section05/{slug}.pk: network timeout fetching content`, err.Error())
	assert.Nil(t, diagnostics)
	assert.Positive(t, cancelled.Load())
}

func TestParallelCollectionExpansionWithoutBudgetKeepsSemantics(t *testing.T) {
	t.Parallel()

	graph, entryPoints := collectionTestGraph(6)
	svc := newTestAnnotatorService(t, jitteredCollectionService())
	expectedEntryPoints, expectedDiagnosticPaths := serialCollectionExpansion(t, svc, graph, entryPoints)

	expanded, diagnostics, err := svc.expandCollectionDirectives(t.Context(), graph, entryPoints, &annotationOptions{})
	require.NoError(t, err)
	assert.Equal(t, expectedEntryPoints, expanded)
	require.Len(t, diagnostics, len(expectedDiagnosticPaths))
}

func TestParallelCollectionExpansionRunsAtTheContextPriority(t *testing.T) {
	t.Parallel()

	graph, entryPoints := collectionTestGraph(4)
	budget := workbudget.New(2, 1)
	svc := newBudgetedTestAnnotatorService(t, jitteredCollectionService(), budget)

	ctx := workbudget.WithPriority(t.Context(), workbudget.PriorityEditor)
	_, _, err := svc.expandCollectionDirectives(ctx, graph, entryPoints, &annotationOptions{})
	require.NoError(t, err)
	assert.Equal(t, uint64(4), budget.Stats().EditorAcquired)
	assert.Equal(t, uint64(0), budget.Stats().BackgroundAcquired)
}

func TestAnnotationWorkerPoolClosesResultsWhenCancelled(t *testing.T) {
	t.Parallel()

	svc := newBudgetedTestAnnotatorService(t, nil, workbudget.New(2, 0))
	components := map[string]*annotator_dto.VirtualComponent{
		"comp_a": {HashedName: "comp_a", Source: &annotator_dto.ParsedComponent{SourcePath: "/project/pages/a.pk"}},
		"comp_b": {HashedName: "comp_b", Source: &annotator_dto.ParsedComponent{SourcePath: "/project/pages/b.pk"}},
	}
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(errors.New("build abandoned"))

	results := svc.runAnnotationWorkerPool(ctx, components, &annotationWorkerConfig{})
	received := 0
	for range results {
		received++
	}
	assert.Equal(t, 1, received)
}

func TestAnnotationWorkerPoolClosesResultsWithNoComponents(t *testing.T) {
	t.Parallel()

	svc := newBudgetedTestAnnotatorService(t, nil, nil)
	results := svc.runAnnotationWorkerPool(t.Context(), map[string]*annotator_dto.VirtualComponent{}, &annotationWorkerConfig{})
	_, open := <-results
	assert.False(t, open)
}
