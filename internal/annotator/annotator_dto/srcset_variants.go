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
	"maps"
	"slices"

	"piko.sh/piko/internal/ast/ast_domain"
)

// SrcsetVariantReferences returns the image variants the component's srcsets reference,
// by the image's source path, each once, as the annotator recorded them.
//
// Returns map[string][]string which maps each image's source path to its variant keys, or
// nil when the result references none.
func (r *AnnotationResult) SrcsetVariantReferences() map[string][]string {
	if r == nil {
		return nil
	}
	return r.SrcsetVariants
}

// SrcsetVariantsOf reads the image variants an annotated template's srcsets reference, by
// the image's source path, each once and in the order first referenced.
//
// Takes tree (*ast_domain.TemplateAST) which is the annotated template, or nil.
//
// Returns map[string][]string which maps each image's source path to its variant keys, or
// nil when the template references none.
func SrcsetVariantsOf(tree *ast_domain.TemplateAST) map[string][]string {
	if tree == nil {
		return nil
	}
	var references map[string][]string
	tree.Walk(func(node *ast_domain.TemplateNode) bool {
		if node.GoAnnotations == nil || len(node.GoAnnotations.Srcset) == 0 {
			return true
		}
		if references == nil {
			references = make(map[string][]string)
		}
		src, _ := node.GetAttribute("src")
		for _, variant := range node.GoAnnotations.Srcset {
			if !slices.Contains(references[src], variant.VariantKey) {
				references[src] = append(references[src], variant.VariantKey)
			}
		}
		return true
	})
	return references
}

// MergeSrcsetVariantReferences gathers the srcset references of every component, each
// variant once per image, visiting the components in hashed-name order.
//
// Takes components (map[string]*AnnotationResult) which holds the components by hashed
// name.
//
// Returns map[string][]string which maps each image's source path to its variant keys.
func MergeSrcsetVariantReferences(components map[string]*AnnotationResult) map[string][]string {
	merged := make(map[string][]string)
	for _, hashedName := range slices.Sorted(maps.Keys(components)) {
		for src, variants := range components[hashedName].SrcsetVariantReferences() {
			for _, variant := range variants {
				if !slices.Contains(merged[src], variant) {
					merged[src] = append(merged[src], variant)
				}
			}
		}
	}
	return merged
}
