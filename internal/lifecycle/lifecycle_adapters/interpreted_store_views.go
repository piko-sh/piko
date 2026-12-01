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

package lifecycle_adapters

import (
	"fmt"

	"piko.sh/piko/internal/lifecycle/lifecycle_domain"
	"piko.sh/piko/internal/templater/templater_adapters"
	"piko.sh/piko/internal/templater/templater_domain"
)

// InterpretedStoreViews creates router manifest views for interpreted runners.
type InterpretedStoreViews struct{}

var (
	_ lifecycle_domain.StoreViewFactory = InterpretedStoreViews{}
)

// StoreView returns the manifest view of an interpreted runner.
//
// Takes runner (templater_domain.ManifestRunnerPort) which must be an interpreted runner.
//
// Returns templater_domain.ManifestStoreView which the router reads routes from.
// Returns error when runner is not an interpreted runner.
func (InterpretedStoreViews) StoreView(runner templater_domain.ManifestRunnerPort) (templater_domain.ManifestStoreView, error) {
	interpreted, ok := runner.(*templater_adapters.InterpretedManifestRunner)
	if !ok {
		return nil, fmt.Errorf("runner %T is not an interpreted manifest runner", runner)
	}
	return templater_adapters.NewInterpretedManifestStoreView(interpreted), nil
}
