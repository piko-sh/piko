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

package passes

import (
	"fmt"
	"slices"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_dto"
)

const (
	// maxPartialRootAttributes is the maximum number of attributes added to a partial root
	// (partial, partial_name and partial_src).
	maxPartialRootAttributes = 3
)

// partialMetadataWalk holds state for one partial metadata normalisation run.
type partialMetadataWalk struct {
	// mainComponent is the component being compiled.
	mainComponent *annotator_dto.VirtualComponent

	// components maps hashed names to every component in the build.
	components map[string]*annotator_dto.VirtualComponent

	// remarks collects opt-in compiler remarks when enabled.
	remarks *midend_dto.RemarkSink

	// rewrites counts root elements decorated with partial metadata.
	rewrites int
}

// addToSiblings decorates root elements among siblings and descends into transparent
// fragments.
//
// Takes siblings ([]*ast_domain.TemplateNode) which is an owned sibling slice.
// Takes depth (int) which is the current fragment nesting depth.
//
// Returns error when depth exceeds ast_domain.MaxCloneDepth.
func (walk *partialMetadataWalk) addToSiblings(siblings []*ast_domain.TemplateNode, depth int) error {
	if depth > ast_domain.MaxCloneDepth {
		return fmt.Errorf("fragments nested %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	for index, node := range siblings {
		switch {
		case node == nil || node.TagName == analysis.ContentTagName || isLaterBranch(node):
			continue
		case node.NodeType == ast_domain.NodeElement:
			written := *node
			written.Attributes = walk.withPartialMetadata(node)
			siblings[index] = &written
			walk.rewrites++
			walk.recordRemark(node)
		case writtenInParentPlace(node):
			written := *node
			written.Children = slices.Clone(node.Children)
			if err := walk.addToSiblings(written.Children, depth+1); err != nil {
				return err
			}
			siblings[index] = &written
		}
	}
	return nil
}

// withPartialMetadata builds a fresh attribute slice containing node's attributes
// followed by partial, partial_name and optional partial_src.
//
// Takes node (*ast_domain.TemplateNode) which is the partial root element.
//
// Returns []ast_domain.HTMLAttribute which holds the combined attributes.
func (walk *partialMetadataWalk) withPartialMetadata(node *ast_domain.TemplateNode) []ast_domain.HTMLAttribute {
	partialValue := walk.mainComponent.HashedName
	partialNameValue := walk.mainComponent.PartialName
	partialSrcValue := walk.mainComponent.PartialSrc
	if nested := walk.nestedPartial(node); nested != nil {
		partialValue += " " + nested.HashedName
		partialNameValue += " " + nested.PartialName
		if nested.IsPublic {
			partialSrcValue += " " + nested.PartialSrc
		}
	}
	attributes := make([]ast_domain.HTMLAttribute, len(node.Attributes), len(node.Attributes)+maxPartialRootAttributes)
	copy(attributes, node.Attributes)
	attributes = append(
		attributes,
		syntheticAttribute(analysis.PartialAttributeName, partialValue),
		syntheticAttribute(analysis.PartialNameAttributeName, partialNameValue),
	)
	if walk.mainComponent.IsPublic {
		attributes = append(attributes, syntheticAttribute(analysis.PartialSourceAttributeName, partialSrcValue))
	}
	return attributes
}

// nestedPartial resolves the invoked partial when a root element is itself a partial
// invocation.
//
// Takes node (*ast_domain.TemplateNode) which is the root element.
//
// Returns *annotator_dto.VirtualComponent which is the nested component or nil.
func (walk *partialMetadataWalk) nestedPartial(node *ast_domain.TemplateNode) *annotator_dto.VirtualComponent {
	if node.GoAnnotations == nil || node.GoAnnotations.PartialInfo == nil {
		return nil
	}
	return walk.components[node.GoAnnotations.PartialInfo.PartialPackageName]
}

// recordRemark emits an opt-in remark when remark collection is enabled.
//
// Takes node (*ast_domain.TemplateNode) which is the rewritten root element.
func (walk *partialMetadataWalk) recordRemark(node *ast_domain.TemplateNode) {
	if !walk.remarks.Enabled() {
		return
	}
	addNodeRemark(
		walk.remarks,
		midend_dto.PassNormalisePartialMetadata,
		midend_dto.RemarkApplied,
		node,
		"partial-root-metadata",
		fmt.Sprintf("added partial metadata to <%s>", node.TagName),
	)
}

// NormalisePartialMetadata adds partial, partial_name and partial_src attributes to the
// root elements of non-page components.
//
// Takes template (*ast_domain.TemplateAST) which owns a private root slice.
// Takes mainComponent (*annotator_dto.VirtualComponent) which is the compiled component.
// Takes components (map[string]*annotator_dto.VirtualComponent) which maps hashed names
// to virtual components.
// Takes remarks (*midend_dto.RemarkSink) which collects optional remarks.
//
// Returns PassOutcome which summarises rewritten root elements.
// Returns error when transparent fragments nest deeper than ast_domain.MaxCloneDepth.
func NormalisePartialMetadata(
	template *ast_domain.TemplateAST,
	mainComponent *annotator_dto.VirtualComponent,
	components map[string]*annotator_dto.VirtualComponent,
	remarks *midend_dto.RemarkSink,
) (PassOutcome, error) {
	if template == nil || mainComponent == nil || mainComponent.IsPage {
		return PassOutcome{Rewrites: 0, Refused: 0, Changed: false}, nil
	}
	walk := &partialMetadataWalk{
		mainComponent: mainComponent,
		components:    components,
		remarks:       remarks,
		rewrites:      0,
	}
	if err := walk.addToSiblings(template.RootNodes, 0); err != nil {
		return PassOutcome{Rewrites: 0, Refused: 0, Changed: false}, err
	}
	return PassOutcome{
		Rewrites: walk.rewrites,
		Refused:  0,
		Changed:  walk.rewrites > 0,
	}, nil
}

// isLaterBranch reports whether node carries p-else-if or p-else.
//
// Takes node (*ast_domain.TemplateNode) which is the node to inspect.
//
// Returns bool which is true for continuation branches.
func isLaterBranch(node *ast_domain.TemplateNode) bool {
	return node.GetDirective(ast_domain.DirectiveElseIf) != nil || node.GetDirective(ast_domain.DirectiveElse) != nil
}

// writtenInParentPlace identifies a transparent fragment without structural directives,
// partial metadata or dynamic attributes.
//
// Takes node (*ast_domain.TemplateNode) which is the node to inspect.
//
// Returns bool which is true when node's children take its place.
func writtenInParentPlace(node *ast_domain.TemplateNode) bool {
	return node.NodeType == ast_domain.NodeFragment &&
		node.GetDirective(ast_domain.DirectiveFor) == nil &&
		node.GetDirective(ast_domain.DirectiveIf) == nil &&
		(node.GoAnnotations == nil || node.GoAnnotations.PartialInfo == nil) &&
		len(node.DynamicAttributes()) == 0
}
