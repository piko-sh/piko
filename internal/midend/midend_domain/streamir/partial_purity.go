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

package streamir

import (
	"piko.sh/piko/internal/annotator/annotator_dto"
)

// resolvePartialPurity returns the strictly syntactic RenderPurityFacts computed by the
// annotator for component, defaulting to conservative false values when component is nil.
//
// Takes component (*annotator_dto.VirtualComponent) which is the invoked partial.
//
// Returns annotator_dto.RenderPurityFacts which guides call, metadata and error-check
// elision.
func resolvePartialPurity(component *annotator_dto.VirtualComponent) annotator_dto.RenderPurityFacts {
	if component == nil {
		return annotator_dto.RenderPurityFacts{
			SafeStringFields: nil,
			IsDefaultRender:  false,
			ReturnsEmptyMeta: false,
			ReturnsNilError:  false,
			IsSideEffectFree: false,
		}
	}
	return component.RenderPurity
}
