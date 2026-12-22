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

import "piko.sh/piko/internal/daemon/daemon_frontend"

// FrameworkAssets returns this container's resolved framework bundle selection.
//
// The selection follows the container's core runtime build, the one knob for which bytes
// every framework URL answers with: production selects the minified bundles
// (ppframework.<name>.min.es.js) and every other build the unminified ones, so the
// content-addressed, stable and versioned URLs, their integrity hashes and the runtime
// version all name the same bytes.
func (c *Container) FrameworkAssets() *daemon_frontend.FrameworkAssets {
	c.frameworkOnce.Do(func() {
		c.frameworkAssets = daemon_frontend.NewFrameworkAssetsAt(c.coreRuntimeBuild == daemon_frontend.CoreRuntimeBuildProduction, c.frameworkURLMode, deref(c.GetServerConfig().Paths.DistServePath, daemon_frontend.DefaultDistPath))
	})
	return c.frameworkAssets
}

// WithFrameworkURLs selects the URLs emitted on full pages.
func WithFrameworkURLs(mode daemon_frontend.FrameworkURLMode) Option {
	return func(c *Container) { c.frameworkURLMode = mode }
}
