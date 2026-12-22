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

package piko

import (
	"context"
	"fmt"

	"piko.sh/piko/components"
	"piko.sh/piko/internal/bootstrap"
	"piko.sh/piko/internal/daemon/daemon_frontend"
)

// prepareContainerForMode configures a new container for the requested mode and runs
// global setup.
//
// Takes container (*bootstrap.Container) which is the new container.
// Takes runMode (string) which is the requested mode.
//
// Returns error when the global setup fails.
func prepareContainerForMode(ctx context.Context, container *bootstrap.Container, runMode string) error {
	applyModeToContainer(container, runMode)
	if err := performGlobalSetup(ctx, container, isDevRunMode(runMode)); err != nil {
		return fmt.Errorf("performing global setup: %w", err)
	}
	return nil
}

// applyModeToContainer sets the SEO production flag for run modes and enables configured
// development features.
//
// Takes container (*bootstrap.Container) which is the new container.
// Takes runMode (string) which is the requested mode.
func applyModeToContainer(container *bootstrap.Container, runMode string) {
	if productionMode := seoProductionSignal(runMode); productionMode != nil {
		container.SetSEOProductionMode(*productionMode)
	}
	if !isDevRunMode(runMode) {
		return
	}
	if container.IsDevHotreloadEnabled() {
		container.AddFrontendModule(daemon_frontend.ModuleDev, nil)
	}
	if container.IsDevWidgetEnabled() {
		container.AddExternalComponents(components.Dev()...)
		container.FrameworkAssets().SetDevWidgetHTML("<piko-dev-widget></piko-dev-widget>")
	}
}

// isDevRunMode reports whether a mode serves development builds.
//
// Takes runMode (string) which names the mode to classify.
//
// Returns bool which is true for dev and dev-interpreted.
func isDevRunMode(runMode string) bool {
	return runMode == RunModeDev || runMode == RunModeDevInterpreted
}
