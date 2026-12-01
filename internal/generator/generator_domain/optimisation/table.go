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

package optimisation

import (
	"piko.sh/piko/internal/generator/generator_dto"
)

var (
	// passes is the optimisation table, the only list of rows. Rows run in table order, and
	// a row may only require an earlier one.
	passes = [passCount]pass{
		HoistStaticSubtrees: {
			rewrite:  hoistStaticSubtrees,
			name:     "hoist-static-subtrees",
			setting:  func(settings generator_dto.EmissionSettings) bool { return settings.StaticHoisting },
			requires: nil,
			excludes: 0,
		},
		PrerenderStaticSubtrees: {
			rewrite:  prerenderStaticSubtrees,
			name:     "prerender-static-subtrees",
			setting:  func(settings generator_dto.EmissionSettings) bool { return settings.Prerendering },
			requires: []PassName{HoistStaticSubtrees},
			excludes: kinds(ComponentEmail, ComponentPDF),
		},
		FoldClassObjects: {
			rewrite:  foldClassObjects,
			name:     "fold-class-objects",
			setting:  func(settings generator_dto.EmissionSettings) bool { return settings.FoldClassObjects },
			requires: nil,
			excludes: 0,
		},
		FoldStyleObjects: {
			rewrite:  foldStyleObjects,
			name:     "fold-style-objects",
			setting:  func(settings generator_dto.EmissionSettings) bool { return settings.FoldStyleObjects },
			requires: nil,
			excludes: 0,
		},
	}
)
