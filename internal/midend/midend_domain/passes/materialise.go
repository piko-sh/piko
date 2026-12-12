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
	"strings"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_dto"
)

const (
	// partialInfoSlotBound is the maximum slots added for partial metadata.
	partialInfoSlotBound = 3

	// refSlotBound is the maximum slots added for a p-ref directive.
	refSlotBound = 2

	// scopeAndKeySlotBound is the maximum slots added for scope and static key.
	scopeAndKeySlotBound = 2
)

// materialisationWalk holds state for one static attribute materialisation pass.
type materialisationWalk struct {
	// alloc supplies copy-on-write storage.
	alloc NodeAllocator

	// planner plans the static half of each node's attributes.
	planner *analysis.Planner

	// remarks collects optional compiler remarks.
	remarks *midend_dto.RemarkSink

	// plan is reused across nodes to avoid per-node slot slice allocations.
	plan midend_dto.AttributePlan

	// rewrites counts nodes modified during materialisation.
	rewrites int

	// previewMode preserves static class/style attributes and removes converted p-ref and
	// static event directives.
	previewMode bool
}

// rewriteNode materialises one node and its descendants via copy-on-write.
//
// Takes node (*ast_domain.TemplateNode) which is the current node.
// Takes contextScopeID (string) which is the parent context scope chain.
// Takes inRawText (bool) which reports whether node sits inside a raw-text element such
// as script or style.
// Takes depth (int) which is node's nesting depth.
//
// Returns *ast_domain.TemplateNode which is node unchanged or a copy.
// Returns error when depth exceeds ast_domain.MaxCloneDepth.
func (walk *materialisationWalk) rewriteNode(
	node *ast_domain.TemplateNode,
	contextScopeID string,
	inRawText bool,
	depth int,
) (*ast_domain.TemplateNode, error) {
	if node == nil {
		return nil, nil
	}
	if depth > ast_domain.MaxCloneDepth {
		return nil, fmt.Errorf("materialising a node %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	nodeInRawText := inRawText || isRawTextElement(node)
	walk.planner.PlanStatic(node, contextScopeID, &walk.plan)
	attributes, attributesChanged := walk.attributes(node, walk.plan.Slots)
	childScope := walk.planner.ChildContextScopeID(node, walk.plan.ScopeID)
	children, childrenChanged, err := walk.children(node, childScope, nodeInRawText, depth)
	if err != nil {
		return nil, err
	}
	text := node.TextContent
	if shouldEscapeNodeText(node, nodeInRawText) {
		text = ast_domain.EscapeStaticHTML(node.TextContent)
	}
	staticClass, staticStyle := walk.writtenStatics(node)
	convertsDirectives := walk.convertsRenderedDirectives(node)
	if !attributesChanged && !childrenChanged && text == node.TextContent && staticClass == "" && staticStyle == "" && !convertsDirectives {
		return node, nil
	}
	materialised := walk.alloc.Node(node)
	materialised.Attributes = attributes
	materialised.Children = children
	materialised.TextContent = text
	if staticClass != "" {
		writeClassMerge(materialised, staticClass)
	}
	if staticStyle != "" {
		writeStyleMerge(materialised, staticStyle)
	}
	if convertsDirectives {
		walk.clearConvertedDirectives(materialised)
	}
	if attributesChanged || text != node.TextContent || staticClass != "" || staticStyle != "" || convertsDirectives {
		walk.rewrites++
		walk.recordRemark(node)
	}
	return materialised, nil
}

// convertsRenderedDirectives reports whether a preview node carries p-ref or static event
// directives already represented by materialised attributes.
//
// Takes node (*ast_domain.TemplateNode) which is the node to inspect.
//
// Returns bool which is true when preview mode must clear converted directives.
func (walk *materialisationWalk) convertsRenderedDirectives(node *ast_domain.TemplateNode) bool {
	if !walk.previewMode || !analysis.IsPlannedNode(node) {
		return false
	}
	return analysis.HasRefAttribute(node) ||
		walk.hasStaticEventAttribute(node, node.OnEvents()) ||
		walk.hasStaticEventAttribute(node, node.CustomEvents())
}

// clearConvertedDirectives removes p-ref and static event directives already materialised
// onto attributes in preview mode.
//
// Takes node (*ast_domain.TemplateNode) which is a copied node.
func (walk *materialisationWalk) clearConvertedDirectives(node *ast_domain.TemplateNode) {
	if analysis.HasRefAttribute(node) {
		node.SetDirective(ast_domain.DirectiveRef, nil)
	}
	if walk.hasStaticEventAttribute(node, node.OnEvents()) {
		node.SetOnEvents(walk.withoutStaticEventAttributes(node, node.OnEvents()))
	}
	if walk.hasStaticEventAttribute(node, node.CustomEvents()) {
		node.SetCustomEvents(walk.withoutStaticEventAttributes(node, node.CustomEvents()))
	}
}

// hasStaticEventAttribute reports whether any handler in events materialises as a static
// attribute.
//
// Takes node (*ast_domain.TemplateNode) which carries events.
// Takes events (map[string][]ast_domain.Directive) which is one event group.
//
// Returns bool which is true when at least one handler is static.
func (walk *materialisationWalk) hasStaticEventAttribute(
	node *ast_domain.TemplateNode,
	events map[string][]ast_domain.Directive,
) bool {
	for _, handlers := range events {
		for index := range handlers {
			if walk.planner.EventIsStaticAttribute(&handlers[index], node) {
				return true
			}
		}
	}
	return false
}

// withoutStaticEventAttributes returns a copy of events omitting handlers that
// materialised into static attributes.
//
// Takes node (*ast_domain.TemplateNode) which carries events.
// Takes events (map[string][]ast_domain.Directive) which is one event group.
//
// Returns map[string][]ast_domain.Directive which holds remaining handlers, or nil.
func (walk *materialisationWalk) withoutStaticEventAttributes(
	node *ast_domain.TemplateNode,
	events map[string][]ast_domain.Directive,
) map[string][]ast_domain.Directive {
	remaining := make(map[string][]ast_domain.Directive, len(events))
	for eventName, handlers := range events {
		var kept []ast_domain.Directive
		for index := range handlers {
			if !walk.planner.EventIsStaticAttribute(&handlers[index], node) {
				kept = append(kept, handlers[index])
			}
		}
		if len(kept) > 0 {
			remaining[eventName] = kept
		}
	}
	if len(remaining) == 0 {
		return nil
	}
	return remaining
}

// attributes converts static plan slots into an attribute slice when they differ from
// node.Attributes.
//
// Takes node (*ast_domain.TemplateNode) which is the node.
// Takes slots ([]midend_dto.AttributeSlot) which are its planned static slots.
//
// Returns []ast_domain.HTMLAttribute which contains the materialised attributes, or the
// original attributes when unchanged.
// Returns bool which reports whether the attributes changed.
func (walk *materialisationWalk) attributes(
	node *ast_domain.TemplateNode,
	slots []midend_dto.AttributeSlot,
) ([]ast_domain.HTMLAttribute, bool) {
	if !analysis.IsPlannedNode(node) || slotsEqualAttributes(slots, node.Attributes) {
		return node.Attributes, false
	}
	if len(slots) == 0 {
		return nil, true
	}
	attributes := walk.alloc.AttributeSlice(len(slots))
	for index := range slots {
		attributes[index] = syntheticAttribute(slots[index].Name, slots[index].Value)
	}
	return attributes, true
}

// children materialises every child of node via copy-on-write.
//
// Takes node (*ast_domain.TemplateNode) which is the parent node.
// Takes childScopeID (string) which is the scope passed to children.
// Takes inRawText (bool) which reports whether children sit inside a raw-text element
// such as script or style.
// Takes depth (int) which is node's nesting depth.
//
// Returns []*ast_domain.TemplateNode which is the original slice if unchanged or a fresh
// slice if a child changed.
// Returns bool which reports whether any child changed.
// Returns error when nesting exceeds ast_domain.MaxCloneDepth.
func (walk *materialisationWalk) children(
	node *ast_domain.TemplateNode,
	childScopeID string,
	inRawText bool,
	depth int,
) ([]*ast_domain.TemplateNode, bool, error) {
	var fresh []*ast_domain.TemplateNode
	for index, child := range node.Children {
		materialised, err := walk.rewriteNode(child, childScopeID, inRawText, depth+1)
		if err != nil {
			return nil, false, err
		}
		if materialised == child && fresh == nil {
			continue
		}
		if fresh == nil {
			fresh = walk.alloc.ChildSlice(len(node.Children))
			copy(fresh, node.Children[:index])
		}
		fresh[index] = materialised
	}
	if fresh == nil {
		return node.Children, false, nil
	}
	return fresh, true, nil
}

// writtenStatics returns static class and style values that compiled writers merge at
// render time.
//
// Takes node (*ast_domain.TemplateNode) which is the node to inspect.
//
// Returns staticClass (string) which contains the class text owned by the writer.
// Returns staticStyle (string) which contains the style text owned by the writer.
func (walk *materialisationWalk) writtenStatics(node *ast_domain.TemplateNode) (staticClass, staticStyle string) {
	if walk.previewMode || !analysis.IsPlannedNode(node) {
		return "", ""
	}
	if analysis.HasClassWriter(node) {
		staticClass, _ = node.GetAttribute(analysis.AttributeNameClass)
	}
	if analysis.HasStyleWriter(node) {
		staticStyle, _ = node.GetAttribute(analysis.AttributeNameStyle)
	}
	return staticClass, staticStyle
}

// recordRemark emits an opt-in remark when a node is materialised.
//
// Takes node (*ast_domain.TemplateNode) which is the materialised node.
func (walk *materialisationWalk) recordRemark(node *ast_domain.TemplateNode) {
	if !walk.remarks.Enabled() {
		return
	}
	addNodeRemark(
		walk.remarks,
		midend_dto.PassMaterialiseStaticAttributes,
		midend_dto.RemarkApplied,
		node,
		"materialised-node",
		fmt.Sprintf("materialised static attributes on <%s>", node.TagName),
	)
}

// CountMaterialise bounds the copies static attribute materialisation allocates under
// root.
//
// Takes bounds (*SlabBounds) which accumulates copy bounds.
// Takes root (*ast_domain.TemplateNode) which is a root of the template.
//
// Returns error when template nesting exceeds ast_domain.MaxCloneDepth.
func CountMaterialise(bounds *SlabBounds, root *ast_domain.TemplateNode) error {
	return countMaterialiseRecursive(bounds, root, false, 0)
}

// MaterialiseStaticAttributes stores escaped static attributes in canonical order and
// escapes static text. Static class and style values owned by a runtime writer move into
// midend_dto.StaticMerge in compiled mode.
//
// Takes template (*ast_domain.TemplateAST) which owns a private root slice.
// Takes alloc (NodeAllocator) which supplies copy-on-write storage.
// Takes planContext (analysis.PlanContext) which holds component planning facts.
// Takes remarks (*midend_dto.RemarkSink) which collects optional remarks.
//
// Returns PassOutcome which summarises materialised nodes.
// Returns error when template nesting exceeds ast_domain.MaxCloneDepth.
func MaterialiseStaticAttributes(
	template *ast_domain.TemplateAST,
	alloc NodeAllocator,
	planContext analysis.PlanContext,
	remarks *midend_dto.RemarkSink,
) (PassOutcome, error) {
	if template == nil || len(template.RootNodes) == 0 {
		return PassOutcome{Rewrites: 0, Refused: 0, Changed: false}, nil
	}
	mainScope := ""
	if planContext.MainComponent != nil {
		mainScope = planContext.MainComponent.HashedName
	}
	walk := &materialisationWalk{
		alloc:   alloc,
		planner: analysis.NewPlanner(planContext),
		remarks: remarks,
		plan: midend_dto.AttributePlan{
			ScopeID:      "",
			Slots:        nil,
			StaticCount:  0,
			RuntimeCount: 0,
			WriterCount:  0,
		},
		rewrites:    0,
		previewMode: planContext.Mode == analysis.PlanModePreview,
	}
	changed := false
	for index, root := range template.RootNodes {
		materialised, err := walk.rewriteNode(root, mainScope, false, 0)
		if err != nil {
			return PassOutcome{Rewrites: 0, Refused: 0, Changed: false}, err
		}
		if materialised != root {
			changed = true
		}
		template.RootNodes[index] = materialised
	}
	return PassOutcome{
		Rewrites: walk.rewrites,
		Refused:  0,
		Changed:  changed,
	}, nil
}

// countMaterialiseRecursive adds materialisation copy bounds under node.
//
// Takes bounds (*SlabBounds) which accumulates copy bounds.
// Takes node (*ast_domain.TemplateNode) which is the subtree root.
// Takes inRawText (bool) which reports whether node sits inside a raw-text element such
// as script or style.
// Takes depth (int) which is node's nesting depth.
//
// Returns error when depth exceeds ast_domain.MaxCloneDepth.
func countMaterialiseRecursive(bounds *SlabBounds, node *ast_domain.TemplateNode, inRawText bool, depth int) error {
	if node == nil {
		return nil
	}
	if depth > ast_domain.MaxCloneDepth {
		return fmt.Errorf("materialising a node %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	nodeInRawText := inRawText || isRawTextElement(node)
	needsTextEscape := shouldEscapeNodeText(node, nodeInRawText) && ast_domain.NeedsStaticHTMLEscape(node.TextContent)
	if analysis.IsPlannedNode(node) || len(node.Children) > 0 || needsTextEscape {
		bounds.Nodes++
		bounds.Children += len(node.Children)
	}
	if analysis.IsPlannedNode(node) {
		bounds.Attributes += staticSlotBound(node)
	}
	for _, child := range node.Children {
		if err := countMaterialiseRecursive(bounds, child, nodeInRawText, depth+1); err != nil {
			return err
		}
	}
	return nil
}

// isRawTextElement identifies script and style elements.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
//
// Returns bool which reports whether node is an HTML raw-text element (script or style)
// whose text content must not be HTML-escaped.
func isRawTextElement(node *ast_domain.TemplateNode) bool {
	return node.NodeType == ast_domain.NodeElement &&
		(strings.EqualFold(node.TagName, "script") || strings.EqualFold(node.TagName, "style"))
}

// shouldEscapeNodeText checks which text needs escaping during materialisation.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes inRawText (bool) which reports whether an ancestor is a raw-text element.
//
// Returns bool which is true for text and element nodes outside raw-text content.
func shouldEscapeNodeText(node *ast_domain.TemplateNode, inRawText bool) bool {
	if inRawText {
		return false
	}
	return node.NodeType == ast_domain.NodeText || node.NodeType == ast_domain.NodeElement
}

// staticSlotBound computes an upper bound on static slots planned for node.
//
// Takes node (*ast_domain.TemplateNode) which is an element or fragment.
//
// Returns int which holds the upper bound.
func staticSlotBound(node *ast_domain.TemplateNode) int {
	bound := len(node.Attributes) + scopeAndKeySlotBound
	if node.GoAnnotations != nil && node.GoAnnotations.PartialInfo != nil {
		bound += partialInfoSlotBound
	}
	if node.GetDirective(ast_domain.DirectiveRef) != nil {
		bound += refSlotBound
	}
	if node.TagName == ast_domain.TagPikoImg {
		bound++
	}
	for _, handlers := range node.OnEvents() {
		bound += len(handlers)
	}
	for _, handlers := range node.CustomEvents() {
		bound += len(handlers)
	}
	return bound
}

// writeClassMerge wraps node's dynamic class expression with its raw static class inside
// a midend_dto.StaticMerge.
//
// Takes node (*ast_domain.TemplateNode) which is a copied node with a class writer.
// Takes static (string) which is the raw static class value.
func writeClassMerge(node *ast_domain.TemplateNode, static string) {
	replaceWriterExpression(
		node,
		ast_domain.DirectiveClass,
		analysis.AttributeNameClass,
		midend_dto.NewStaticMerge(static, *analysis.DynamicClassExpression(node)),
	)
}

// writeStyleMerge wraps node's dynamic style expression with its raw static style, or
// adds a synthetic DirectiveStyle carrying StaticMerge when only p-show writes style.
//
// Takes node (*ast_domain.TemplateNode) which is a copied node with a style writer.
// Takes static (string) which is the raw static style value.
func writeStyleMerge(node *ast_domain.TemplateNode, static string) {
	if slot := analysis.DynamicStyleExpression(node); slot != nil {
		replaceWriterExpression(
			node,
			ast_domain.DirectiveStyle,
			analysis.AttributeNameStyle,
			midend_dto.NewStaticMerge(static, *slot),
		)
		return
	}
	node.SetDirective(ast_domain.DirectiveStyle, &ast_domain.Directive{
		Expression:     midend_dto.NewStaticMerge(static, nil),
		ChainKey:       nil,
		GoAnnotations:  nil,
		Arg:            "",
		Modifier:       "",
		RawExpression:  "",
		EventModifiers: nil,
		Location:       node.Location,
		NameLocation:   node.Location,
		AttributeRange: ast_domain.Range{},
		ChainID:        0,
		Type:           ast_domain.DirectiveStyle,
		IsStaticEvent:  false,
	})
}

// slotsEqualAttributes reports whether slots match attributes in name, value and order.
//
// Takes slots ([]midend_dto.AttributeSlot) which are the planned static slots.
// Takes attributes ([]ast_domain.HTMLAttribute) which are existing attributes.
//
// Returns bool which is true when they are identical.
func slotsEqualAttributes(slots []midend_dto.AttributeSlot, attributes []ast_domain.HTMLAttribute) bool {
	if len(slots) != len(attributes) {
		return false
	}
	for index := range slots {
		if slots[index].Name != attributes[index].Name || slots[index].Value != attributes[index].Value {
			return false
		}
	}
	return true
}
