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

package collection_domain

import (
	"context"
	"fmt"

	"piko.sh/piko/internal/collection/collection_dto"
)

// ContentVersionedProvider identifies changes to static collection content without
// fetching the collection.
type ContentVersionedProvider interface {
	// ContentVersion returns a digest that changes whenever the collection's content does.
	//
	// Takes collectionName (string) which names the collection.
	// Takes source (collection_dto.ContentSource) which locates the content.
	//
	// Returns string which is the digest.
	// Returns error when the content cannot be read.
	ContentVersion(ctx context.Context, collectionName string, source collection_dto.ContentSource) (string, error)
}

// ContentVersion finds the content digest of a static collection in the current project.
//
// External module collections and providers without static content versioning return an
// empty digest, false and no error. The same applies to an unregistered provider.
//
// Takes directive (*collection_dto.CollectionDirectiveInfo) which names the collection.
//
// Returns string which is the digest.
// Returns bool which reports whether the provider supplied a digest.
// Returns error which wraps collection_dto.ErrNilDirective for a nil directive, or the
// cause of a source or provider failure.
func (s *collectionService) ContentVersion(ctx context.Context, directive *collection_dto.CollectionDirectiveInfo) (string, bool, error) {
	if directive == nil {
		return "", false, fmt.Errorf("versioning collection content: %w", collection_dto.ErrNilDirective)
	}
	if directive.ContentModulePath != "" {
		return "", false, nil
	}
	provider, ok := s.registry.Get(directive.ProviderName)
	if !ok || provider.Type() != ProviderTypeStatic {
		return "", false, nil
	}
	versioned, ok := provider.(ContentVersionedProvider)
	if !ok {
		return "", false, nil
	}
	source, err := s.resolveContentSource(ctx, directive)
	if err != nil {
		return "", false, fmt.Errorf("resolving content source for collection %q: %w", directive.CollectionName, err)
	}
	version, err := versioned.ContentVersion(ctx, directive.CollectionName, source)
	if err != nil {
		return "", false, fmt.Errorf("versioning content of collection %q: %w", directive.CollectionName, err)
	}
	return version, true, nil
}
