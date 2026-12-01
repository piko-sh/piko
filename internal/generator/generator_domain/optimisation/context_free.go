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
	"piko.sh/piko/internal/ast/ast_domain"
)

var (
	// renderTimeElementTags lists tags whose HTML depends on request-time services or
	// settings.
	renderTimeElementTags = map[string]bool{
		ast_domain.TagPikoSVG:     true,
		ast_domain.TagPikoA:       true,
		ast_domain.TagPikoImg:     true,
		ast_domain.TagPikoVideo:   true,
		ast_domain.TagPikoPicture: true,
		ast_domain.TagPikoCaptcha: true,
	}
)

// FragmentNeedsOwnNode reports whether a fragment is lowered as a node of its own rather
// than having its children lowered in its place.
//
// Takes node (*ast_domain.TemplateNode) which is the fragment to check.
//
// Returns bool which is true when the fragment invokes a partial or has dynamic
// attributes.
func FragmentNeedsOwnNode(node *ast_domain.TemplateNode) bool {
	return (node.GoAnnotations != nil && node.GoAnnotations.PartialInfo != nil) ||
		len(node.DynamicAttributes()) > 0
}

// writesWithoutContext reports whether a static subtree can render without request-time
// services or attributes inherited from a fragment. The parent is the nearest ancestor
// emitted as a node.
//
// Takes node (*ast_domain.TemplateNode) which is the subtree root.
// Takes parent (*ast_domain.TemplateNode) which is the nearest ancestor lowered as a node
// of its own, or nil at the template's top level.
//
// Returns bool which is true when the subtree can be rendered at build time.
func writesWithoutContext(node, parent *ast_domain.TemplateNode) bool {
	if parent != nil && parent.NodeType == ast_domain.NodeFragment {
		return false
	}
	return !holdsRenderTimeElement(node, 0)
}

// lowersAsOwnNode reports whether the emitter creates a node to contain the children.
//
// Takes node (*ast_domain.TemplateNode) which is the node.
//
// Returns bool which is false only for a fragment lowered in its parent's place.
func lowersAsOwnNode(node *ast_domain.TemplateNode) bool {
	return node.NodeType != ast_domain.NodeFragment || FragmentNeedsOwnNode(node)
}

// holdsRenderTimeElement reports whether a subtree holds a tag the renderer writes from
// request-time services.
//
// Takes node (*ast_domain.TemplateNode) which is the non-nil subtree root.
// Takes depth (int) which is its depth below the subtree being checked.
//
// Returns bool which is true for a request-time tag or when the search exceeds
// ast_domain.MaxCloneDepth.
func holdsRenderTimeElement(node *ast_domain.TemplateNode, depth int) bool {
	if depth > ast_domain.MaxCloneDepth {
		return true
	}
	if renderTimeElementTags[node.TagName] {
		return true
	}
	for _, child := range node.Children {
		if holdsRenderTimeElement(child, depth+1) {
			return true
		}
	}
	return false
}
