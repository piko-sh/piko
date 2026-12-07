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

package generator_domain

import (
	"fmt"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/generator/generator_dto"
)

// clientScriptTargetFor returns the target of a component's client script.
//
// A page, an error page, an email or a PDF owns its whole document, so its script is a
// page script. A component that is none of these is a partial, and the annotator gives
// every partial a partial name, wherever its source lives.
//
// Takes component (*annotator_dto.VirtualComponent) which is the component the script
// belongs to.
//
// Returns generator_dto.ClientScriptTarget which targets the component.
// Returns error which wraps generator_dto.ErrInvalidClientScriptTarget when the component
// is nil, has more than one document kind, is a document with a partial name, or is a
// partial without one.
func clientScriptTargetFor(component *annotator_dto.VirtualComponent) (generator_dto.ClientScriptTarget, error) {
	if component == nil {
		return generator_dto.ClientScriptTarget{}, fmt.Errorf("%w: no component", generator_dto.ErrInvalidClientScriptTarget)
	}

	documentKinds := countDocumentKinds(component)
	if documentKinds > 1 {
		return generator_dto.ClientScriptTarget{}, fmt.Errorf("%w: component %q has %d document kinds",
			generator_dto.ErrInvalidClientScriptTarget, component.HashedName, documentKinds)
	}

	target := generator_dto.PartialScriptTarget(component.PartialName)
	if documentKinds == 1 {
		target = generator_dto.ClientScriptTarget{
			Kind:        generator_dto.ClientScriptPage,
			PartialName: component.PartialName,
			ScopeToken:  "",
		}
	}

	if err := target.Validate(); err != nil {
		return generator_dto.ClientScriptTarget{}, fmt.Errorf("component %q: %w", component.HashedName, err)
	}
	return target, nil
}

// countDocumentKinds counts the kinds of whole document a component is marked as. An
// error page counts as a page.
//
// Takes component (*annotator_dto.VirtualComponent) which is the component to check.
//
// Returns int which is the number of document kinds set.
func countDocumentKinds(component *annotator_dto.VirtualComponent) int {
	count := 0
	for _, isKind := range []bool{component.IsPage || component.IsErrorPage, component.IsEmail, component.IsPdf} {
		if isKind {
			count++
		}
	}
	return count
}
