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

package daemon_adapters

import (
	"context"
	"fmt"
	"slices"

	"piko.sh/piko/internal/cache/cache_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
)

const (
	// eventPayloadKeyArtefactID is the payload key holding the affected artefact ID on
	// registry artefact lifecycle events.
	eventPayloadKeyArtefactID = "artefactID"
)

// ArtefactInvalidator is implemented by components that cache data derived from a
// registry artefact and must drop it when the artefact changes, such as the render
// registry's parsed SVG and serve-path caches.
type ArtefactInvalidator interface {
	// InvalidateArtefact drops any cached data derived from the artefact.
	//
	// Takes artefactID (string) which identifies the artefact that changed.
	InvalidateArtefact(ctx context.Context, artefactID string)
}

// SubscribeArtefactMetadataInvalidation evicts artefact metadata and derived caches when
// registry lifecycle events arrive.
//
// Takes eventBus (orchestrator_domain.EventBus) which delivers registry artefact events.
// Takes cache (cache_domain.Cache) which is the shared artefact-metadata cache to evict
// from; it may be nil when only invalidators are wired.
// Takes invalidators (...ArtefactInvalidator) which are told about every affected
// artefact; nil entries are ignored. With no cache and no invalidators nothing is
// subscribed and nil is returned.
//
// Returns error when subscribing to any artefact topic fails.
func SubscribeArtefactMetadataInvalidation(
	ctx context.Context,
	eventBus orchestrator_domain.EventBus,
	cache cache_domain.Cache[string, *registry_dto.ArtefactMeta],
	invalidators ...ArtefactInvalidator,
) error {
	ctx, l := logger_domain.From(ctx, log)

	invalidators = slices.DeleteFunc(slices.Clone(invalidators), func(invalidator ArtefactInvalidator) bool {
		return invalidator == nil
	})

	if eventBus == nil || (cache == nil && len(invalidators) == 0) {
		l.Internal(ctx, "Artefact metadata cache invalidation not wired",
			logger_domain.Bool("hasEventBus", eventBus != nil),
			logger_domain.Bool("hasCache", cache != nil),
			logger_domain.Int("invalidatorCount", len(invalidators)))
		return nil
	}

	handler := newArtefactMetadataInvalidationHandler(cache, invalidators)
	for _, topic := range registry_domain.ArtefactTopics {
		if err := orchestrator_domain.SubscribeBroadcast(ctx, eventBus, topic, handler); err != nil {
			return fmt.Errorf("subscribing artefact metadata invalidation to topic %q: %w", topic, err)
		}
	}

	l.Internal(ctx, "Artefact metadata cache invalidation subscribed",
		logger_domain.Strings("topics", registry_domain.ArtefactTopics))
	return nil
}

// newArtefactMetadataInvalidationHandler builds an event handler that evicts the affected
// artefact from the shared metadata cache and tells every invalidator about it on each
// registry artefact lifecycle event.
//
// Takes cache (cache_domain.Cache) which is the shared artefact-metadata cache to evict
// from, or nil.
// Takes invalidators ([]ArtefactInvalidator) which are told about every affected
// artefact.
//
// Returns orchestrator_domain.EventHandler which invalidates the affected artefact ID.
func newArtefactMetadataInvalidationHandler(
	cache cache_domain.Cache[string, *registry_dto.ArtefactMeta],
	invalidators []ArtefactInvalidator,
) orchestrator_domain.EventHandler {
	return func(eventCtx context.Context, event orchestrator_domain.Event) error {
		eventCtx, l := logger_domain.From(eventCtx, log)

		artefactID, ok := event.Payload[eventPayloadKeyArtefactID].(string)
		if !ok || artefactID == "" {
			l.Trace(eventCtx, "Artefact event without artefact ID, skipping cache invalidation",
				logger_domain.String("eventType", string(event.Type)))
			return nil
		}

		for _, invalidator := range invalidators {
			invalidator.InvalidateArtefact(eventCtx, artefactID)
		}

		if cache == nil {
			return nil
		}

		if err := cache.Invalidate(eventCtx, artefactID); err != nil {
			l.Warn(eventCtx, "Failed to invalidate artefact metadata cache entry",
				logger_domain.String("artefactID", artefactID),
				logger_domain.String("eventType", string(event.Type)),
				logger_domain.Error(err))
			return nil
		}

		l.Trace(eventCtx, "Invalidated artefact metadata cache entry",
			logger_domain.String("artefactID", artefactID),
			logger_domain.String("eventType", string(event.Type)))
		return nil
	}
}
