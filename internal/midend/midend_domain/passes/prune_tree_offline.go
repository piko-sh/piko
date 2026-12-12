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
	"strings"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_dto"
)

const (
	// attrPrefixPModal prefixes client-only p-modal attributes.
	attrPrefixPModal = "p-modal:"

	// attrPrefixPKNoRefresh prefixes client-only pk-no-refresh attributes.
	attrPrefixPKNoRefresh = "pk-no-refresh"
)

var (
	// offlinePrunedDirectives lists client-only directive slots stripped from offline Email
	// and PDF trees. All template control-flow, styling, and content directives remain
	// untouched.
	offlinePrunedDirectives = [...]ast_domain.DirectiveType{
		ast_domain.DirectiveOn,
		ast_domain.DirectiveEvent,
		ast_domain.DirectiveRef,
		ast_domain.DirectiveModel,
		ast_domain.DirectiveMemo,
		ast_domain.DirectiveTimeline,
		ast_domain.DirectiveContext,
		ast_domain.DirectiveScaffold,
	}
)

// pruneOfflineWalk holds mutable state for one offline Email/PDF tree pruning pass.
type pruneOfflineWalk struct {
	// alloc supplies copy-on-write storage for rewritten nodes and slices.
	alloc NodeAllocator

	// remarks collects optional compiler remarks.
	remarks *midend_dto.RemarkSink

	// pruned counts nodes whose client-only attributes or directives were stripped.
	pruned int
}

// rewriteNode strips client-only attributes and directives from node while keeping
// partial= and all offline rendering fields intact.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes depth (int) which records the current nesting depth.
//
// Returns *ast_domain.TemplateNode which is the original node when unchanged or a
// rewritten copy.
// Returns error which is non-nil when nesting exceeds ast_domain.MaxCloneDepth.
func (walk *pruneOfflineWalk) rewriteNode(node *ast_domain.TemplateNode, depth int) (*ast_domain.TemplateNode, error) {
	if node == nil {
		return nil, nil
	}
	if depth > ast_domain.MaxCloneDepth {
		return nil, fmt.Errorf("pruning offline tree %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	freshChildren, err := rewriteChildren(walk.alloc, node, depth, walk.rewriteNode)
	if err != nil {
		return nil, err
	}

	hasPrunedAttrs := hasOfflinePrunableAttr(node.Attributes)
	hasPrunedDirs := hasOfflinePrunableDirectives(node)
	if !hasPrunedAttrs && !hasPrunedDirs && freshChildren == nil {
		return node, nil
	}

	copied := walk.alloc.Node(node)
	if freshChildren != nil {
		copied.Children = freshChildren
	}
	if hasPrunedAttrs {
		copied.Attributes = filterOfflineAttributes(walk.alloc, node.Attributes)
	}
	if hasPrunedDirs {
		clearOfflinePrunableDirectives(copied)
	}
	if hasPrunedAttrs || hasPrunedDirs {
		walk.pruned++
		if walk.remarks.Enabled() {
			addNodeRemark(
				walk.remarks,
				midend_dto.PassPruneTreeOffline,
				midend_dto.RemarkApplied,
				node,
				"pruned-offline-node",
				fmt.Sprintf("pruned client-only metadata from <%s>", node.TagName),
			)
		}
	}
	return copied, nil
}

// CountPruneTreeOffline bounds the copies PassPruneTreeOffline allocates under root.
//
// Takes bounds (*SlabBounds) which accumulates copy bounds.
// Takes root (*ast_domain.TemplateNode) which is a root of the template.
//
// Returns error when template nesting exceeds ast_domain.MaxCloneDepth.
func CountPruneTreeOffline(bounds *SlabBounds, root *ast_domain.TemplateNode) error {
	_, err := countPruneOfflineRecursive(bounds, root, 0)
	return err
}

// PruneTreeOffline removes client-only directives and attributes from email and PDF
// templates. The partial attribute remains available for scoped CSS matching.
//
// Takes template (*ast_domain.TemplateAST) which owns a private root slice.
// Takes alloc (NodeAllocator) which supplies copy-on-write storage.
// Takes remarks (*midend_dto.RemarkSink) which collects optional remarks.
//
// Returns PassOutcome which summarises pruned nodes.
// Returns error when template nesting exceeds ast_domain.MaxCloneDepth.
func PruneTreeOffline(
	template *ast_domain.TemplateAST,
	alloc NodeAllocator,
	remarks *midend_dto.RemarkSink,
) (PassOutcome, error) {
	if template == nil || len(template.RootNodes) == 0 {
		return PassOutcome{Rewrites: 0, Refused: 0, Changed: false}, nil
	}
	walk := &pruneOfflineWalk{
		alloc:   alloc,
		remarks: remarks,
		pruned:  0,
	}
	changed := false
	for index, root := range template.RootNodes {
		updated, err := walk.rewriteNode(root, 0)
		if err != nil {
			return PassOutcome{Rewrites: 0, Refused: 0, Changed: false}, err
		}
		if updated != root {
			changed = true
			template.RootNodes[index] = updated
		}
	}
	return PassOutcome{
		Rewrites: walk.pruned,
		Refused:  0,
		Changed:  changed,
	}, nil
}

// isOfflinePrunableAttr checks whether offline rendering can omit an attribute.
//
// Takes name (string) which names the attribute to inspect.
//
// Returns bool which reports whether name identifies client-only metadata.
func isOfflinePrunableAttr(name string) bool {
	if name == analysis.PartialAttributeName {
		return false
	}
	if name == analysis.PartialNameAttributeName ||
		name == analysis.PartialSourceAttributeName ||
		name == attrPartialMode ||
		name == analysis.RefAttributeName {
		return true
	}
	return strings.HasPrefix(name, attrPrefixPOn) ||
		strings.HasPrefix(name, attrPrefixPEvent) ||
		strings.HasPrefix(name, attrPrefixPModal) ||
		strings.HasPrefix(name, attrPrefixPKNoRefresh)
}

// hasOfflinePrunableAttr checks an attribute list for client-only metadata.
//
// Takes attrs ([]ast_domain.HTMLAttribute) which contains the attributes to inspect.
//
// Returns bool which reports whether attrs contains any prunable client-only attribute.
func hasOfflinePrunableAttr(attrs []ast_domain.HTMLAttribute) bool {
	for index := range attrs {
		if isOfflinePrunableAttr(attrs[index].Name) {
			return true
		}
	}
	return false
}

// filterOfflineAttributes returns a fresh slice keeping only attributes needed for
// offline Email/PDF rendering.
//
// Takes alloc (NodeAllocator) which provides copy-on-write storage.
// Takes attrs ([]ast_domain.HTMLAttribute) which contains the attributes to inspect.
//
// Returns []ast_domain.HTMLAttribute which contains the retained attributes, or is nil
// when none remain.
func filterOfflineAttributes(alloc NodeAllocator, attrs []ast_domain.HTMLAttribute) []ast_domain.HTMLAttribute {
	keptCount := 0
	for index := range attrs {
		if !isOfflinePrunableAttr(attrs[index].Name) {
			keptCount++
		}
	}
	if keptCount == 0 {
		return nil
	}
	fresh := alloc.AttributeSlice(keptCount)
	writeIndex := 0
	for index := range attrs {
		if !isOfflinePrunableAttr(attrs[index].Name) {
			fresh[writeIndex] = attrs[index]
			writeIndex++
		}
	}
	return fresh
}

// isOfflinePrunedDirectiveType classifies directives for offline rendering.
//
// Takes dtype (ast_domain.DirectiveType) which identifies the directive kind.
//
// Returns bool which reports whether offline rendering can drop the directive.
func isOfflinePrunedDirectiveType(dtype ast_domain.DirectiveType) bool {
	return slices.Contains(offlinePrunedDirectives[:], dtype)
}

// hasOfflinePrunableDirectives checks a node for directives used only by the client.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
//
// Returns bool which reports whether node carries client-only directives.
func hasOfflinePrunableDirectives(node *ast_domain.TemplateNode) bool {
	if len(node.OnEvents()) > 0 || len(node.CustomEvents()) > 0 || len(node.TimelineDirectives()) > 0 {
		return true
	}
	for _, dtype := range offlinePrunedDirectives {
		if node.GetDirective(dtype) != nil {
			return true
		}
	}
	rawDirectives := node.Directives()
	for index := range rawDirectives {
		if isOfflinePrunedDirectiveType(rawDirectives[index].Type) {
			return true
		}
	}
	return false
}

// clearOfflinePrunableDirectives clears client-only directives from node.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
func clearOfflinePrunableDirectives(node *ast_domain.TemplateNode) {
	if len(node.OnEvents()) > 0 {
		node.SetOnEvents(nil)
	}
	if len(node.CustomEvents()) > 0 {
		node.SetCustomEvents(nil)
	}
	if len(node.TimelineDirectives()) > 0 {
		node.SetTimelineDirectives(nil)
	}
	for _, dtype := range offlinePrunedDirectives {
		if node.GetDirective(dtype) != nil {
			node.SetDirective(dtype, nil)
		}
	}
	rawDirectives := node.Directives()
	if len(rawDirectives) == 0 {
		return
	}
	hasPruned := false
	for index := range rawDirectives {
		if isOfflinePrunedDirectiveType(rawDirectives[index].Type) {
			hasPruned = true
			break
		}
	}
	if !hasPruned {
		return
	}
	kept := make([]ast_domain.Directive, 0, len(rawDirectives))
	for index := range rawDirectives {
		if !isOfflinePrunedDirectiveType(rawDirectives[index].Type) {
			kept = append(kept, rawDirectives[index])
		}
	}
	if len(kept) == 0 {
		node.SetDirectives(nil)
		return
	}
	node.SetDirectives(kept)
}

// countPruneOfflineRecursive bounds copies allocated by offline pruning under node.
//
// Takes bounds (*SlabBounds) which accumulates upper bounds on copy-on-write storage.
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes depth (int) which records the current nesting depth.
//
// Returns bool which reports whether the subtree may require a copy.
// Returns error which is non-nil when nesting exceeds ast_domain.MaxCloneDepth.
func countPruneOfflineRecursive(bounds *SlabBounds, node *ast_domain.TemplateNode, depth int) (bool, error) {
	if node == nil {
		return false, nil
	}
	if depth > ast_domain.MaxCloneDepth {
		return false, fmt.Errorf("counting offline prune %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	changed := false
	for _, child := range node.Children {
		childChanged, err := countPruneOfflineRecursive(bounds, child, depth+1)
		if err != nil {
			return false, err
		}
		if childChanged {
			changed = true
		}
	}
	if hasOfflinePrunableAttr(node.Attributes) {
		changed = true
		bounds.Attributes += len(node.Attributes)
	}
	if hasOfflinePrunableDirectives(node) {
		changed = true
	}
	if changed {
		bounds.Nodes++
		bounds.Children += len(node.Children)
	}
	return changed, nil
}
