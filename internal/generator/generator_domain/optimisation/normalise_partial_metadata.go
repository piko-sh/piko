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
	"fmt"
	"slices"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

const (
	// contentTagName is the tag of the slot for a page's content, which is emitted in place
	// of the node and never carries partial metadata.
	contentTagName = "piko:content"
)

// normalisePartialMetadata adds partial, partial_name and partial_src to partial root
// elements.
//
// Top-level fragments forward their children. Later branches of a conditional chain do
// not count as roots. Nested partial roots carry both values, outer first, separated by
// spaces. Changed nodes and their ancestors are copied.
//
// Takes unit (*unit) which holds the copy to normalise and the component facts.
//
// Returns error when fragments written in their parent's place nest deeper than
// ast_domain.MaxCloneDepth.
func normalisePartialMetadata(unit *unit) error {
	if unit.mainComponent.IsPage {
		return nil
	}
	return addPartialMetadata(unit, unit.template.RootNodes, 0)
}

// addPartialMetadata replaces each root element among siblings by a copy carrying the
// partial attributes, descending into copies of the fragments written in their parent's
// place.
//
// Takes unit (*unit) which holds the component facts.
// Takes siblings ([]*ast_domain.TemplateNode) which is a root-level slice the copy owns.
// Takes depth (int) which is the fragment nesting depth of siblings.
//
// Returns error when the fragments nest deeper than ast_domain.MaxCloneDepth.
func addPartialMetadata(unit *unit, siblings []*ast_domain.TemplateNode, depth int) error {
	if depth > ast_domain.MaxCloneDepth {
		return fmt.Errorf("fragments nested %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	for index, node := range siblings {
		switch {
		case node.TagName == contentTagName || isLaterBranch(node):
			continue
		case node.NodeType == ast_domain.NodeElement:
			written := *node
			written.Attributes = withPartialMetadata(unit, node)
			siblings[index] = &written
		case writtenInParentPlace(node):
			written := *node
			written.Children = slices.Clone(node.Children)
			if err := addPartialMetadata(unit, written.Children, depth+1); err != nil {
				return err
			}
			siblings[index] = &written
		}
	}
	return nil
}

// withPartialMetadata returns a fresh attribute slice holding a root element's attributes
// followed by the partial attributes.
//
// Takes unit (*unit) which holds the component facts.
// Takes node (*ast_domain.TemplateNode) which is the root element.
//
// Returns []ast_domain.HTMLAttribute which is the new attribute slice.
func withPartialMetadata(unit *unit, node *ast_domain.TemplateNode) []ast_domain.HTMLAttribute {
	partialValue := unit.mainComponent.HashedName
	partialNameValue := unit.mainComponent.PartialName
	partialSrcValue := unit.mainComponent.PartialSrc
	if nested := nestedPartial(unit, node); nested != nil {
		partialValue += " " + nested.HashedName
		partialNameValue += " " + nested.PartialName
		if nested.IsPublic {
			partialSrcValue += " " + nested.PartialSrc
		}
	}
	attributes := make([]ast_domain.HTMLAttribute, len(node.Attributes), len(node.Attributes)+3)
	copy(attributes, node.Attributes)
	attributes = append(attributes, syntheticAttribute(partialAttrName, partialValue), syntheticAttribute(partialNameAttributeName, partialNameValue))
	if unit.mainComponent.IsPublic {
		attributes = append(attributes, syntheticAttribute(partialSourceAttributeName, partialSrcValue))
	}
	return attributes
}

// nestedPartial finds the partial whose root a root element also is.
//
// Takes unit (*unit) which holds the build's components.
// Takes node (*ast_domain.TemplateNode) which is the root element.
//
// Returns *annotator_dto.VirtualComponent which is the nested partial, or nil when the
// element invokes no known partial.
func nestedPartial(unit *unit, node *ast_domain.TemplateNode) *annotator_dto.VirtualComponent {
	if node.GoAnnotations == nil || node.GoAnnotations.PartialInfo == nil {
		return nil
	}
	return unit.components[node.GoAnnotations.PartialInfo.PartialPackageName]
}

// isLaterBranch reports whether a node is a p-else-if or p-else branch, which belongs to
// the chain of an earlier p-if.
//
// Takes node (*ast_domain.TemplateNode) which is the node to check.
//
// Returns bool which is true for a p-else-if or p-else branch.
func isLaterBranch(node *ast_domain.TemplateNode) bool {
	return node.GetDirective(ast_domain.DirectiveElseIf) != nil || node.GetDirective(ast_domain.DirectiveElse) != nil
}

// writtenInParentPlace identifies a fragment with no structural directive, partial
// invocation or dynamic attribute.
//
// Takes node (*ast_domain.TemplateNode) which is the node to check.
//
// Returns bool which is true for a fragment whose children take its place.
func writtenInParentPlace(node *ast_domain.TemplateNode) bool {
	return node.NodeType == ast_domain.NodeFragment &&
		node.GetDirective(ast_domain.DirectiveFor) == nil &&
		node.GetDirective(ast_domain.DirectiveIf) == nil &&
		(node.GoAnnotations == nil || node.GoAnnotations.PartialInfo == nil) &&
		len(node.DynamicAttributes()) == 0
}

// syntheticAttribute builds an attribute the stage adds, with no source position.
//
// Takes name (string) which is the attribute name.
// Takes value (string) which is the attribute value.
//
// Returns ast_domain.HTMLAttribute which is the attribute.
func syntheticAttribute(name, value string) ast_domain.HTMLAttribute {
	return ast_domain.HTMLAttribute{
		Name:           name,
		Value:          value,
		Location:       ast_domain.Location{},
		NameLocation:   ast_domain.Location{},
		AttributeRange: ast_domain.Range{},
	}
}
