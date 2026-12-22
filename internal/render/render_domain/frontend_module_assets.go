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

package render_domain

import "piko.sh/piko/internal/daemon/daemon_frontend"

// WithFrameworkAssets uses the same URL selection and integrity data as the HTTP server.
//
// Takes assets (*daemon_frontend.FrameworkAssets) which is the server's framework asset
// store.
//
// Returns RenderOrchestratorOption which sets the store on the orchestrator.
func WithFrameworkAssets(assets *daemon_frontend.FrameworkAssets) RenderOrchestratorOption {
	return func(ro *RenderOrchestrator) { ro.frameworkAssets = daemon_frontend.OrDefault(assets) }
}
