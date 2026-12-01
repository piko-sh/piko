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
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/logger/logger_domain"
)

// collectionExpansion is the outcome of expanding one collection component.
type collectionExpansion struct {
	// diagnostic is the warning raised when the component's provider is not registered, or
	// nil otherwise.
	diagnostic *ast_domain.Diagnostic

	// sourcePath is the collection component's source path.
	sourcePath string

	// entryPoints holds the entry points the component expanded into.
	entryPoints []annotator_dto.EntryPoint
}

// expandCollectionComponents expands every collection component in the graph in parallel,
// one budgeted task per component.
//
// Providers that do not declare themselves safe for concurrent calls are serialised by
// the collection service. Results come back sorted by source path, so the output does not
// depend on completion order.
//
// Takes componentGraph (*annotator_dto.ComponentGraph) which holds the parsed components.
// Takes options (*annotationOptions) which provides the resolver override.
//
// Returns []collectionExpansion which holds one result per collection component, sorted
// by source path.
// Returns error when a component fails for a reason other than a missing provider. The
// first such error cancels the remaining expansions.
func (s *AnnotatorService) expandCollectionComponents(
	ctx context.Context,
	componentGraph *annotator_dto.ComponentGraph,
	options *annotationOptions,
) ([]collectionExpansion, error) {
	components := collectionComponentsBySourcePath(componentGraph)
	expansions := make([]collectionExpansion, len(components))

	group, groupCtx := s.workBudget.NewGroup(ctx)
	for index, parsedComp := range components {
		group.Go(groupCtx, func(taskCtx context.Context) error {
			expansion, err := s.expandCollectionComponent(taskCtx, parsedComp, options)
			if err != nil {
				return err
			}
			expansions[index] = expansion
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return nil, err
	}
	return expansions, nil
}

// expandCollectionComponent expands one collection component, turning a missing provider
// into a warning diagnostic.
//
// Takes parsedComp (*annotator_dto.ParsedComponent) which is the collection component.
// Takes options (*annotationOptions) which provides the resolver override.
//
// Returns collectionExpansion which holds the entry points or the diagnostic.
// Returns error when expansion fails for a reason other than a missing provider.
func (s *AnnotatorService) expandCollectionComponent(
	ctx context.Context,
	parsedComp *annotator_dto.ParsedComponent,
	options *annotationOptions,
) (collectionExpansion, error) {
	ctx, l := logger_domain.From(ctx, log)
	componentEPs, err := s.expandCollectionMemoised(ctx, parsedComp, options)
	if err == nil {
		return collectionExpansion{diagnostic: nil, sourcePath: parsedComp.SourcePath, entryPoints: componentEPs}, nil
	}
	if !errors.Is(err, collection_dto.ErrProviderNotFound) {
		return collectionExpansion{}, fmt.Errorf("expanding collection component %q: %w", parsedComp.SourcePath, err)
	}

	l.Warn(ctx, "Skipping collection component: provider not registered",
		logger_domain.String(logKeyPath, parsedComp.SourcePath),
		logger_domain.String("provider", parsedComp.CollectionProvider),
		logger_domain.String("collection", parsedComp.CollectionName))

	return collectionExpansion{
		diagnostic:  providerNotFoundDiagnostic(parsedComp),
		sourcePath:  parsedComp.SourcePath,
		entryPoints: nil,
	}, nil
}

// collectionComponentsBySourcePath returns the graph's collection components sorted by
// source path.
//
// Takes componentGraph (*annotator_dto.ComponentGraph) which holds the parsed components.
//
// Returns []*annotator_dto.ParsedComponent which holds the collection components in
// source path order.
func collectionComponentsBySourcePath(componentGraph *annotator_dto.ComponentGraph) []*annotator_dto.ParsedComponent {
	var components []*annotator_dto.ParsedComponent
	for _, parsedComp := range componentGraph.Components {
		if parsedComp.HasCollection {
			components = append(components, parsedComp)
		}
	}
	slices.SortFunc(components, func(left, right *annotator_dto.ParsedComponent) int {
		return cmp.Compare(left.SourcePath, right.SourcePath)
	})
	return components
}
