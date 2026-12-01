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

package lifecycle_domain

import (
	"context"

	"piko.sh/piko/internal/templater/templater_domain"
)

// RunnerInstaller installs the runner that renders pages.
type RunnerInstaller interface {
	// SetRunner makes runner the one every render uses.
	//
	// Takes runner (templater_domain.ManifestRunnerPort) which renders pages.
	SetRunner(runner templater_domain.ManifestRunnerPort)
}

// RouteInstaller builds a router for a manifest without serving it yet.
type RouteInstaller interface {
	// PrepareRoutes builds a router for the manifest the store describes.
	//
	// Takes store (templater_domain.ManifestStoreView) which describes the routes.
	//
	// Returns RouteCommit which can install or discard the prepared router.
	// Returns error when route preparation fails, leaving the current router installed.
	PrepareRoutes(ctx context.Context, store templater_domain.ManifestStoreView) (RouteCommit, error)
}

// RouteCommit is a built router waiting to replace the one being served.
type RouteCommit interface {
	// Commit installs the prepared router for new requests. Requests in progress keep their
	// original router.
	//
	// Returns error when the router can no longer be installed, such as after shutdown.
	Commit(ctx context.Context) error

	// Discard releases a router that will never be committed.
	Discard()
}

// RebuildNotifier tells connected browsers that a rebuild is live.
type RebuildNotifier interface {
	// NotifyRebuildComplete tells connected browsers which routes a rebuild affected.
	//
	// Takes affectedPaths ([]string) which lists the project-relative paths of rebuilt
	// components.
	NotifyRebuildComplete(ctx context.Context, affectedPaths []string)
}

// StoreViewFactory gives the router its view of a runner's manifest.
type StoreViewFactory interface {
	// StoreView returns the manifest view of runner.
	//
	// Takes runner (templater_domain.ManifestRunnerPort) which holds the manifest.
	//
	// Returns templater_domain.ManifestStoreView which the router reads routes from.
	// Returns error when runner has no manifest view.
	StoreView(runner templater_domain.ManifestRunnerPort) (templater_domain.ManifestStoreView, error)
}
