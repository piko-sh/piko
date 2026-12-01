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

package annotator_dto

import (
	"piko.sh/piko/internal/ast/ast_domain"
)

// PageModalFacts records the modal names and selectors needed to check references after a
// page's tree is released.
type PageModalFacts struct {
	// Modals lists the modal names the expanded page declares, sorted.
	Modals []string

	// Selectors lists the modal selector attributes written on the expanded page, in tree
	// order.
	Selectors []ModalSelectorUse

	// HasDynamicModal is true when a modal name on the page is bound or written in raw HTML,
	// so no selector can be checked.
	HasDynamicModal bool
}

// ModalSelectorUse is one modal selector attribute written on a page.
type ModalSelectorUse struct {
	// SourcePath is the file the selector is written in, which may be a partial's.
	SourcePath string

	// Value is the selector as written.
	Value string

	// Location is where the selector is written.
	Location ast_domain.Location
}
