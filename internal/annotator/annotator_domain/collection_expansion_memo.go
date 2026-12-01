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
	"encoding/hex"
	"slices"

	"github.com/cespare/xxhash/v2"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/resolver/resolver_domain"
)

const (
	// defaultCollectionExpansionMemoLimit limits the number of cached collection expansions.
	defaultCollectionExpansionMemoLimit = 64
)

// collectionDirectiveOf builds the directive a collection component expands through.
//
// Takes parsedComp (*annotator_dto.ParsedComponent) which is the collection component.
// Takes resolver (resolver_domain.ResolverPort) which locates the project.
//
// Returns *collection_dto.CollectionDirectiveInfo which is the directive.
func (s *AnnotatorService) collectionDirectiveOf(parsedComp *annotator_dto.ParsedComponent, resolver resolver_domain.ResolverPort) *collection_dto.CollectionDirectiveInfo {
	return &collection_dto.CollectionDirectiveInfo{
		CacheConfig:       nil,
		Filters:           nil,
		ProviderName:      parsedComp.CollectionProvider,
		CollectionName:    parsedComp.CollectionName,
		LayoutPath:        parsedComp.SourcePath,
		RoutePath:         s.calculateBaseRoutePathWithResolver(parsedComp.SourcePath, resolver),
		BasePath:          resolver.GetBaseDir(),
		ContentModulePath: parsedComp.ContentModulePath,
		ParamName:         parsedComp.CollectionParamName,
	}
}

// expandCollectionMemoised expands a collection component, reusing the previous expansion
// while the directive and the collection's content digest are unchanged.
//
// Collections whose provider cannot digest them expand every time.
//
// Takes parsedComp (*annotator_dto.ParsedComponent) which is the collection component.
// Takes options (*annotationOptions) which provides the resolver override.
//
// Returns []annotator_dto.EntryPoint which holds the expansion.
// Returns error when expansion fails.
func (s *AnnotatorService) expandCollectionMemoised(
	ctx context.Context,
	parsedComp *annotator_dto.ParsedComponent,
	options *annotationOptions,
) ([]annotator_dto.EntryPoint, error) {
	ctx, l := logger_domain.From(ctx, log)
	resolver := s.getEffectiveResolver(options)
	key, memoised := s.collectionMemoKey(ctx, s.collectionDirectiveOf(parsedComp, resolver), resolver)
	if memoised {
		if entryPoints, hit := s.collectionMemo.Get(key); hit {
			return slices.Clone(entryPoints), nil
		}
	}
	entryPoints, err := s.expandSingleCollectionComponent(ctx, parsedComp, options)
	if err == nil && memoised {
		if putErr := s.collectionMemo.Put(key, slices.Clone(entryPoints)); putErr != nil {
			l.Warn(ctx, "Collection expansion could not be memoised; it is expanded afresh next build",
				logger_domain.String("collection", parsedComp.CollectionName), logger_domain.Error(putErr))
		}
	}
	return entryPoints, err
}

// collectionMemoKey identifies a directive by its fields, module and collection content
// digest.
//
// Takes directive (*collection_dto.CollectionDirectiveInfo) which is the directive.
// Takes resolver (resolver_domain.ResolverPort) which names the module.
//
// Returns string which is the key.
// Returns bool which is false when the collection cannot be memoised.
func (s *AnnotatorService) collectionMemoKey(
	ctx context.Context,
	directive *collection_dto.CollectionDirectiveInfo,
	resolver resolver_domain.ResolverPort,
) (string, bool) {
	ctx, l := logger_domain.From(ctx, log)
	if s.collectionService == nil || s.collectionMemo == nil {
		return "", false
	}
	version, versioned, err := s.collectionService.ContentVersion(ctx, directive)
	if err != nil {
		l.Warn(ctx, "Collection content could not be versioned; expanding it afresh",
			logger_domain.String("collection", directive.CollectionName), logger_domain.Error(err))
		return "", false
	}
	if !versioned {
		return "", false
	}
	identity, err := collection_dto.DirectiveIdentity(directive)
	if err != nil {
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "Collection directive has no identity; expanding it afresh",
			logger_domain.String("collection", directive.CollectionName), logger_domain.Error(err))
		return "", false
	}
	hasher := xxhash.New()
	for _, field := range []string{resolver.GetModuleName(), identity, version} {
		_, _ = hasher.WriteString(field)
		_, _ = hasher.WriteString("\x00")
	}
	return hex.EncodeToString(hasher.Sum(nil)), true
}
