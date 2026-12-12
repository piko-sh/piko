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

package generator_dto

import (
	"piko.sh/piko/internal/midend/midend_dto"
)

// ComponentKindOf names the kind of component a generation request emits.
//
// Takes request (GenerateRequest) which describes the component.
//
// Returns midend_dto.ComponentKind which is email or PDF before page, and partial for the
// rest.
func ComponentKindOf(request GenerateRequest) midend_dto.ComponentKind {
	switch {
	case request.IsEmail:
		return midend_dto.ComponentEmail
	case request.IsPdf:
		return midend_dto.ComponentPDF
	case request.IsPage:
		return midend_dto.ComponentPage
	default:
		return midend_dto.ComponentPartial
	}
}
