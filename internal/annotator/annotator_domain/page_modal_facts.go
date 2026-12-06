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

package annotator_domain

import (
	"maps"
	"slices"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

// recordTreeFacts records on a finished component's result the facts later stages read
// from its tree, so they are computed once and travel with the result even when the tree
// is released or the result is persisted.
//
// Takes result (*annotator_dto.AnnotationResult) which is the component's result, or nil.
// It is changed before it is shared.
// Takes component (*annotator_dto.VirtualComponent) which the result belongs to.
func recordTreeFacts(result *annotator_dto.AnnotationResult, component *annotator_dto.VirtualComponent) {
	if result == nil || result.AnnotatedAST == nil {
		return
	}
	result.SrcsetVariants = annotator_dto.SrcsetVariantsOf(result.AnnotatedAST)
	if isPageComponent(component) && component.Source != nil {
		result.ModalFacts = readPageModalFacts(result.AnnotatedAST, component.Source.SourcePath)
	}
}

// readPageModalFacts reads the modal names a page's expanded template declares and the
// modal selectors it writes.
//
// Takes tree (*ast_domain.TemplateAST) which is the page's expanded template.
// Takes pageSourcePath (string) which names the file of nodes that record none.
//
// Returns *annotator_dto.PageModalFacts which holds the facts.
func readPageModalFacts(tree *ast_domain.TemplateAST, pageSourcePath string) *annotator_dto.PageModalFacts {
	names := newTemplateNames()
	names.addTree(tree)
	facts := &annotator_dto.PageModalFacts{
		Modals:          slices.Sorted(maps.Keys(names.modals)),
		Selectors:       nil,
		HasDynamicModal: names.hasDynamicModal,
	}
	tree.Walk(func(node *ast_domain.TemplateNode) bool {
		for index := range node.Attributes {
			attribute := &node.Attributes[index]
			if !isModalSelectorAttribute(attribute.Name) {
				continue
			}
			facts.Selectors = append(facts.Selectors, annotator_dto.ModalSelectorUse{
				SourcePath: nodeSourcePath(node, pageSourcePath),
				Value:      attribute.Value,
				Location:   attribute.Location,
			})
		}
		return true
	})
	return facts
}
