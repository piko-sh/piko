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
	"strings"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_dto"
)

// computeCapabilities scans program.Ops and populates program.Capabilities and
// program.HoleCount.
//
// Takes program (*midend_dto.StreamProgram) which receives the capabilities and hole
// count in place.
// Takes hasCustomTags (bool) which reports whether any lowered element used a custom or
// dynamic element tag.
func computeCapabilities(program *midend_dto.StreamProgram, hasCustomTags bool) {
	var capabilities midend_dto.StreamCapabilities
	if hasCustomTags {
		capabilities = capabilities.With(midend_dto.CapHasCustomTags)
	}
	if len(program.StaticSVGSymbols) > 0 {
		capabilities = capabilities.With(midend_dto.CapUsesSVGSprite)
	}

	holeCount := 0
	for index := range program.Ops {
		op := &program.Ops[index]
		switch op.Kind {
		case midend_dto.OpTreeHole:
			holeCount++
			capabilities = capabilities.With(midend_dto.CapNeedsArena)
			capabilities = capabilities.With(scanHoleSubtreeCapabilities(op.Node, 0))
		case midend_dto.OpContentSlot:
			holeCount++
			capabilities = capabilities.With(midend_dto.CapNeedsArena)
		case midend_dto.OpDynamicSVGCall, midend_dto.OpRegisterSVGSymbols:
			capabilities = capabilities.With(midend_dto.CapUsesSVGSprite)
		case midend_dto.OpCSRFAttrs:
			capabilities = capabilities.With(midend_dto.CapNeedsCSRF)
		case midend_dto.OpComment:
			capabilities = capabilities.With(midend_dto.CapHasComments)
		case midend_dto.OpPartialCall:
			if int(op.MetaIndex) < len(program.PartialCalls) {
				meta := &program.PartialCalls[op.MetaIndex]
				if meta.RunsInBody && !meta.IsDefaultRender && !meta.ReturnsNilError {
					capabilities = capabilities.With(midend_dto.CapBodyCanFail)
				}
			}
		default:
		}
	}

	program.Capabilities = capabilities
	program.HoleCount = holeCount
}

// scanHoleSubtreeCapabilities inspects a tree-hole subtree for CSRF, SVG sprite or custom
// tag requirements so component capability masks stay exact even when a node falls back
// to OpTreeHole.
//
// Takes node (*ast_domain.TemplateNode) which is the hole subtree root.
// Takes depth (int) which bounds recursion against ast_domain.MaxCloneDepth.
//
// Returns midend_dto.StreamCapabilities which was detected inside the hole subtree.
func scanHoleSubtreeCapabilities(node *ast_domain.TemplateNode, depth int) midend_dto.StreamCapabilities {
	if node == nil || depth > ast_domain.MaxCloneDepth {
		return 0
	}
	var capabilities midend_dto.StreamCapabilities
	if node.GoAnnotations != nil && node.GoAnnotations.NeedsCSRF {
		capabilities = capabilities.With(midend_dto.CapNeedsCSRF)
	}
	if node.TagName == ast_domain.TagPikoSVG {
		capabilities = capabilities.With(midend_dto.CapUsesSVGSprite)
	}
	if isCustomTagName(node.TagName) {
		capabilities = capabilities.With(midend_dto.CapHasCustomTags)
	}
	if node.NodeType == ast_domain.NodeComment {
		capabilities = capabilities.With(midend_dto.CapHasComments)
	}
	for _, child := range node.Children {
		capabilities = capabilities.With(scanHoleSubtreeCapabilities(child, depth+1))
	}
	return capabilities
}

// isCustomTagName reports whether tagName is a custom web component tag (with a hyphen)
// or a dynamic piko:element tag.
//
// Takes tagName (string) which is the element tag name.
//
// Returns bool which is true for custom or dynamic tags.
func isCustomTagName(tagName string) bool {
	return tagName == analysis.PikoElementTagName || strings.Contains(tagName, "-")
}
