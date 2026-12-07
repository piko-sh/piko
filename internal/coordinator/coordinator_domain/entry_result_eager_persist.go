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
	"slices"
	"sync/atomic"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
)

// eagerEntryPersister persists the entry of each freshly annotated component of a
// used-once build as its event arrives, while the event still holds the annotated tree
// that the build releases once the event has been delivered.
//
// A build whose result is kept stores its entries once it completes instead, from the
// result it keeps.
type eagerEntryPersister struct {
	// keys holds the build's entry-result keys once they are known.
	keys atomic.Pointer[entryKeySet]

	// store persists one component's entry under its key.
	store func(key string, event *annotator_dto.AnnotatedComponentEvent)
}

// newEagerEntryPersister returns the persister of a used-once build whose entries the
// coordinator persists, or nil for any other build.
//
// Takes request (*coordinator_dto.BuildRequest) which is the build request.
// Takes contents (map[string][]byte) which holds the build's source contents.
// Takes snapshot (*sourceSnapshot) which is the build's source snapshot.
//
// Returns *eagerEntryPersister which is nil when the build keeps its result or nothing is
// persisted.
func (s *coordinatorService) newEagerEntryPersister(
	ctx context.Context,
	request *coordinator_dto.BuildRequest,
	contents map[string][]byte,
	snapshot *sourceSnapshot,
) *eagerEntryPersister {
	if request == nil || !request.Lifetime.UsedOnce() || !s.annotationPersistence.Persists() {
		return nil
	}
	return &eagerEntryPersister{
		keys: atomic.Pointer[entryKeySet]{},
		store: func(key string, event *annotator_dto.AnnotatedComponentEvent) {
			s.persistEntryOfEvent(ctx, key, event, contents, snapshot)
		},
	}
}

// setKeys records the build's entry-result keys, before any component is annotated.
//
// Takes keys (entryKeySet) which maps hashed names to keys and says whether they are
// durable.
func (p *eagerEntryPersister) setKeys(keys entryKeySet) {
	if p == nil {
		return
	}
	p.keys.Store(&keys)
}

// persist writes an annotation entry from any annotation worker, skipping entries without
// a known key.
//
// Takes event (*annotator_dto.AnnotatedComponentEvent) which reports an annotated
// component with its tree.
func (p *eagerEntryPersister) persist(event *annotator_dto.AnnotatedComponentEvent) {
	if p == nil || event == nil || event.Result == nil {
		return
	}
	keys := p.keys.Load()
	if keys == nil || !keys.durable {
		return
	}
	if key := keys.keys[event.HashedName]; key != "" {
		p.store(key, event)
	}
}

// persistEntryOfEvent persists one component's entry from its event.
//
// Takes key (string) which is the component's durable entry-result key.
// Takes event (*annotator_dto.AnnotatedComponentEvent) which holds the component's result
// with its tree, read and never written.
// Takes contents (map[string][]byte) which holds the build's source contents.
// Takes snapshot (*sourceSnapshot) which is the build's source snapshot.
func (s *coordinatorService) persistEntryOfEvent(
	ctx context.Context,
	key string,
	event *annotator_dto.AnnotatedComponentEvent,
	contents map[string][]byte,
	snapshot *sourceSnapshot,
) {
	result := event.Result
	if result.AnnotatedAST == nil || result.EditorScopes != nil {
		return
	}
	styleDigests, ok := s.styleDigestsOf(ctx, result, contents, snapshot)
	if !ok {
		return
	}
	assetIdentities, ok := s.assetIdentitiesOf(ctx, result)
	if !ok {
		return
	}
	seam := entrySeamFactsOf(result.VirtualModule, event.HashedName)
	s.annotationPersistence.persist(ctx, key, &entryResult{
		result:              result,
		styleDigests:        styleDigests,
		assetIdentities:     assetIdentities,
		shortScopeID:        seam.shortScopeID,
		closureFingerprint:  seam.closureFingerprint,
		diagnostics:         slices.Clone(event.Diagnostics),
		pureRenderSummary:   seam.pureRenderSummary,
		renderPurity:        seam.renderPurity,
		clientRuntimeActive: seam.clientRuntimeActive,
	})
}
