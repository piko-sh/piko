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

package bootstrap

import (
	"context"

	"piko.sh/piko/internal/daemon/daemon_adapters"
	"piko.sh/piko/internal/lifecycle/lifecycle_adapters"
	"piko.sh/piko/internal/lifecycle/lifecycle_domain"
	"piko.sh/piko/internal/templater/templater_domain"
)

// routerManagerRoutes adapts the daemon's router manager to the lifecycle's route
// installer port.
type routerManagerRoutes struct {
	// manager builds and swaps routers.
	manager *daemon_adapters.RouterManager
}

// PrepareRoutes builds a router for a manifest without serving it.
//
// Takes store (templater_domain.ManifestStoreView) which describes the routes.
//
// Returns lifecycle_domain.RouteCommit which serves the router once committed.
// Returns error when the router cannot be built.
func (r routerManagerRoutes) PrepareRoutes(ctx context.Context, store templater_domain.ManifestStoreView) (lifecycle_domain.RouteCommit, error) {
	prepared, err := r.manager.PrepareRoutes(ctx, store)
	if err != nil {
		return nil, err
	}
	return prepared, nil
}

// newGenerationPublisher creates dev-i's publisher, the one path by which builds reach
// the runner, the router and connected browsers.
//
// Returns *lifecycle_domain.GenerationPublisher which publishes builds.
func (b *interpretedDaemonBuilder) newGenerationPublisher() *lifecycle_domain.GenerationPublisher {
	dependencies := lifecycle_domain.GenerationPublisherDependencies{
		Orchestrator: b.buildOrchestrator,
		Runners:      b.templaterService,
		Routes:       routerManagerRoutes{manager: b.routerManager},
		Views:        lifecycle_adapters.InterpretedStoreViews{},
		Notifier:     nil,
	}
	if b.devEventBroadcaster != nil {
		dependencies.Notifier = b.devEventBroadcaster
	}
	return lifecycle_domain.NewGenerationPublisher(dependencies)
}
