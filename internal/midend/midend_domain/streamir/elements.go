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
	"context"
	"fmt"
	"slices"
	"strings"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/safeconv"
)

const (
	// classAttrOpenPrefix opens a folded HTML class attribute value.
	classAttrOpenPrefix = ` class="`

	// attrValueCloseQuote closes a double-quoted HTML attribute value.
	attrValueCloseQuote = `"`
)

// lowerSiblings lowers one slice of sibling template nodes into flat stream instructions.
//
// Takes siblings ([]*ast_domain.TemplateNode) which are the sibling nodes.
// Takes scopeID (string) which is the parent's child context scope chain.
// Takes inheritedAttrs ([]midend_dto.AttributeEntry) which are static attributes
// inherited from an enclosing fragment, or nil.
// Takes depth (int) which is the current recursion depth.
//
// Returns error which reports cancellation, excessive depth or instruction cap overflow.
func (state *lowerState) lowerSiblings(
	ctx context.Context,
	siblings []*ast_domain.TemplateNode,
	scopeID string,
	inheritedAttrs []midend_dto.AttributeEntry,
	depth int,
) error {
	if depth > ast_domain.MaxCloneDepth {
		return fmt.Errorf("lowering stream nodes %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	for index := 0; index < len(siblings); {
		if cause := context.Cause(ctx); cause != nil {
			return fmt.Errorf("stream lowering cancelled: %w", cause)
		}
		consumed, err := state.lowerSiblingAt(ctx, siblings, index, scopeID, inheritedAttrs, depth)
		if err != nil {
			return err
		}
		index += consumed
	}
	return nil
}

// lowerSiblingAt dispatches siblings[index] through structural directives or direct body
// lowering and returns the number of siblings consumed.
//
// Takes siblings ([]*ast_domain.TemplateNode) which are the sibling nodes.
// Takes index (int) which is the current sibling index.
// Takes scopeID (string) which is the parent's child context scope chain.
// Takes inheritedAttrs ([]midend_dto.AttributeEntry) which are inherited fragment
// attributes, or nil.
// Takes depth (int) which is the current recursion depth.
//
// Returns int which counts the siblings consumed.
// Returns error which reports a lowering failure.
func (state *lowerState) lowerSiblingAt(
	ctx context.Context,
	siblings []*ast_domain.TemplateNode,
	index int,
	scopeID string,
	inheritedAttrs []midend_dto.AttributeEntry,
	depth int,
) (int, error) {
	node := siblings[index]
	if node == nil {
		return 1, nil
	}
	if node.TagName != analysis.ContentTagName {
		if node.GetDirective(ast_domain.DirectiveFor) != nil {
			return 1, state.lowerForLoop(ctx, node, scopeID, inheritedAttrs, depth)
		}
		if node.GetDirective(ast_domain.DirectiveIf) != nil {
			return state.lowerIfChain(ctx, siblings, index, scopeID, inheritedAttrs, depth)
		}
		if isOrphanElseBranch(node) {
			return 1, nil
		}
	}
	return 1, state.lowerBodyNode(ctx, node, scopeID, inheritedAttrs, depth)
}

// lowerForLoop lowers a p-for node into OpForBegin, optional combined p-if guard,
// governed in-body partial calls, lowered node body and OpForEnd.
//
// Takes node (*ast_domain.TemplateNode) which carries DirectiveFor.
// Takes scopeID (string) which is the parent's child context scope chain.
// Takes inheritedAttrs ([]midend_dto.AttributeEntry) which are fragment attributes
// inherited by direct element children, or nil.
// Takes depth (int) which is the current recursion depth.
//
// Returns error which reports cancellation, depth overflow or instruction cap overflow.
func (state *lowerState) lowerForLoop(
	ctx context.Context,
	node *ast_domain.TemplateNode,
	scopeID string,
	inheritedAttrs []midend_dto.AttributeEntry,
	depth int,
) error {
	forDirective := node.GetDirective(ast_domain.DirectiveFor)
	forExpr, ok := forDirective.Expression.(*ast_domain.ForInExpression)
	if !ok {
		return state.emitTreeHole(node, "for-invalid-expression", "p-for directive expression is not a ForInExpression")
	}

	if err := state.emitForBegin(node, forExpr); err != nil {
		return err
	}
	state.sawConditionalBranch = true
	state.conditionalDepth++
	bodyErr := state.lowerForLoopBody(ctx, node, scopeID, inheritedAttrs, depth)
	state.conditionalDepth--
	if bodyErr != nil {
		return bodyErr
	}
	_, err := state.appendOp(controlBoundaryOp(midend_dto.OpForEnd, node))
	return err
}

// emitForBegin records StreamForMeta and emits OpForBegin for forExpr.
//
// Takes node (*ast_domain.TemplateNode) which carries DirectiveFor.
// Takes forExpr (*ast_domain.ForInExpression) which describes the loop header.
//
// Returns error which wraps midend_dto.ErrStreamOpLimitExceeded at the instruction limit.
func (state *lowerState) emitForBegin(node *ast_domain.TemplateNode, forExpr *ast_domain.ForInExpression) error {
	collAnnotation := analysis.AnnotationFromExpression(forExpr.Collection)
	indexVar, itemVar := loopVariableNames(node, forExpr)
	isMap, isIntRange := classifyLoopCollection(forExpr.Collection, collAnnotation)

	metaIndex := safeconv.IntToUint32(len(state.forMetas))
	state.forMetas = append(state.forMetas, midend_dto.StreamForMeta{
		Iterable:           forExpr.Collection,
		IterableAnnotation: collAnnotation,
		ItemVar:            itemVar,
		IndexVar:           indexVar,
		StaticBodyBytes:    0,
		IsIntRange:         isIntRange,
		IsMap:              isMap,
		HasIndex:           forExpr.IndexVariable != nil,
	})
	_, err := state.appendOp(midend_dto.StreamOp{
		Expr:           forExpr.Collection,
		ExprAnnotation: collAnnotation,
		Node:           node,
		Name:           "",
		TextOffset:     0,
		TextLength:     0,
		MetaIndex:      metaIndex,
		MatchIndex:     0,
		Kind:           midend_dto.OpForBegin,
		Format:         0,
		LetKind:        0,
		Flags:          0,
	})
	return err
}

// lowerForLoopBody lowers the body inside a p-for loop, wrapping it in OpIfBegin/OpIfEnd
// when the same node also carries a p-if directive.
//
// Takes node (*ast_domain.TemplateNode) which is the loop root node.
// Takes scopeID (string) which is the parent's child context scope chain.
// Takes inheritedAttrs ([]midend_dto.AttributeEntry) which are inherited fragment
// attributes, or nil.
// Takes depth (int) which is the current recursion depth.
//
// Returns error which reports cancellation, depth overflow or instruction cap overflow.
func (state *lowerState) lowerForLoopBody(
	ctx context.Context,
	node *ast_domain.TemplateNode,
	scopeID string,
	inheritedAttrs []midend_dto.AttributeEntry,
	depth int,
) error {
	ifDirective := node.GetDirective(ast_domain.DirectiveIf)
	excludeKey := ""
	if ifDirective != nil && analysis.ConditionalIsPartialOwnRoot(node) {
		var err error
		excludeKey, err = state.emitOwnPartialCallBeforeIf(node)
		if err != nil {
			return err
		}
	}
	if ifDirective != nil {
		if _, err := state.appendOp(conditionalBranchOp(midend_dto.OpIfBegin, ifDirective, node)); err != nil {
			return err
		}
	}
	if err := state.emitGovernedPartialCalls(node, true, excludeKey); err != nil {
		return err
	}
	if err := state.lowerBodyNode(ctx, node, scopeID, inheritedAttrs, depth); err != nil {
		return err
	}
	if ifDirective != nil {
		_, err := state.appendOp(controlBoundaryOp(midend_dto.OpIfEnd, node))
		return err
	}
	return nil
}

// lowerIfChain lowers a p-if, p-else-if and p-else chain starting at
// siblings[startIndex], matching TargetTree's trivia-skipping semantics.
//
// Takes siblings ([]*ast_domain.TemplateNode) which is the sibling slice.
// Takes startIndex (int) which is the index of the p-if node.
// Takes scopeID (string) which is the parent's child context scope chain.
// Takes inheritedAttrs ([]midend_dto.AttributeEntry) which are inherited fragment
// attributes, or nil.
// Takes depth (int) which is the current recursion depth.
//
// Returns int which is the number of sibling entries consumed by the chain.
// Returns error which reports cancellation, depth overflow or instruction cap overflow.
func (state *lowerState) lowerIfChain(
	ctx context.Context,
	siblings []*ast_domain.TemplateNode,
	startIndex int,
	scopeID string,
	inheritedAttrs []midend_dto.AttributeEntry,
	depth int,
) (int, error) {
	startNode := siblings[startIndex]
	state.sawConditionalBranch = true
	state.conditionalDepth++
	defer func() { state.conditionalDepth-- }()
	if err := state.lowerConditionalBranch(ctx, midend_dto.OpIfBegin, startNode.GetDirective(ast_domain.DirectiveIf), startNode, scopeID, inheritedAttrs, depth); err != nil {
		return 0, err
	}

	consumed, err := state.lowerIfTailBranches(ctx, startNode, siblings, startIndex, scopeID, inheritedAttrs, depth)
	if err != nil {
		return 0, err
	}
	if _, err := state.appendOp(controlBoundaryOp(midend_dto.OpIfEnd, startNode)); err != nil {
		return 0, err
	}
	return consumed, nil
}

// lowerIfTailBranches scans siblings after startIndex for chained p-else-if and p-else
// branches, consuming interstitial trivia only when a branch follows.
//
// Takes startNode (*ast_domain.TemplateNode) which is the chain's p-if node.
// Takes siblings ([]*ast_domain.TemplateNode) which is the sibling slice.
// Takes startIndex (int) which is the index of startNode.
// Takes scopeID (string) which is the parent's child context scope chain.
// Takes inheritedAttrs ([]midend_dto.AttributeEntry) which are inherited fragment
// attributes, or nil.
// Takes depth (int) which is the current recursion depth.
//
// Returns int which is the total number of sibling entries consumed.
// Returns error which reports cancellation, depth overflow or instruction cap overflow.
func (state *lowerState) lowerIfTailBranches(
	ctx context.Context,
	startNode *ast_domain.TemplateNode,
	siblings []*ast_domain.TemplateNode,
	startIndex int,
	scopeID string,
	inheritedAttrs []midend_dto.AttributeEntry,
	depth int,
) (int, error) {
	consumed := 1
	for scanIndex := startIndex + 1; scanIndex < len(siblings); scanIndex++ {
		sibling := siblings[scanIndex]
		if sibling == nil || analysis.IsIfChainTrivia(sibling) {
			continue
		}
		branchKind, branchDir := matchIfTailBranch(startNode, sibling)
		if branchDir == nil {
			break
		}
		if err := state.lowerConditionalBranch(ctx, branchKind, branchDir, sibling, scopeID, inheritedAttrs, depth); err != nil {
			return 0, err
		}
		consumed = scanIndex - startIndex + 1
		if branchKind == midend_dto.OpElse {
			break
		}
	}
	return consumed, nil
}

// lowerConditionalBranch emits one OpIfBegin, OpElseIf or OpElse header, its governed
// partial calls and its lowered branch body.
//
// Takes kind (midend_dto.StreamOpKind) which selects the branch op kind.
// Takes directive (*ast_domain.Directive) which supplies the branch condition.
// Takes node (*ast_domain.TemplateNode) which is the branch node.
// Takes scopeID (string) which is the parent's child context scope chain.
// Takes inheritedAttrs ([]midend_dto.AttributeEntry) which are inherited fragment
// attributes, or nil.
// Takes depth (int) which is the current recursion depth.
//
// Returns error which reports cancellation, depth overflow or instruction cap overflow.
func (state *lowerState) lowerConditionalBranch(
	ctx context.Context,
	kind midend_dto.StreamOpKind,
	directive *ast_domain.Directive,
	node *ast_domain.TemplateNode,
	scopeID string,
	inheritedAttrs []midend_dto.AttributeEntry,
	depth int,
) error {
	excludeKey := ""
	if analysis.ConditionalIsPartialOwnRoot(node) {
		if kind == midend_dto.OpIfBegin {
			var err error
			excludeKey, err = state.emitOwnPartialCallBeforeIf(node)
			if err != nil {
				return err
			}
		} else if node.GoAnnotations != nil && node.GoAnnotations.PartialInfo != nil {
			excludeKey = node.GoAnnotations.PartialInfo.InvocationKey
		}
	}
	if _, err := state.appendOp(conditionalBranchOp(kind, directive, node)); err != nil {
		return err
	}
	if err := state.emitGovernedPartialCalls(node, false, excludeKey); err != nil {
		return err
	}
	return state.lowerBodyNode(ctx, node, scopeID, inheritedAttrs, depth)
}

// lowerBodyNode lowers node's own representation without considering any structural p-for
// or p-if directive on it.
//
// Takes node (*ast_domain.TemplateNode) which is the node to lower.
// Takes scopeID (string) which is the parent's child context scope chain.
// Takes inheritedAttrs ([]midend_dto.AttributeEntry) which are inherited fragment
// attributes, or nil.
// Takes depth (int) which is the current recursion depth.
//
// Returns error which reports cancellation, depth overflow or instruction cap overflow.
func (state *lowerState) lowerBodyNode(
	ctx context.Context,
	node *ast_domain.TemplateNode,
	scopeID string,
	inheritedAttrs []midend_dto.AttributeEntry,
	depth int,
) error {
	if node.TagName == analysis.ContentTagName {
		_, err := state.appendOp(controlBoundaryOp(midend_dto.OpContentSlot, node))
		return err
	}

	if len(node.PrerenderedHTML) > 0 {
		return state.emitLiteral(string(node.PrerenderedHTML))
	}

	switch node.NodeType {
	case ast_domain.NodeText:
		return state.lowerTextNode(node)
	case ast_domain.NodeComment:
		return state.lowerCommentNode(node)
	case ast_domain.NodeRawHTML:
		return state.emitLiteral(node.TextContent)
	case ast_domain.NodeFragment:
		return state.lowerFragmentNode(ctx, node, scopeID, inheritedAttrs, depth)
	case ast_domain.NodeElement:
		return state.lowerElementNode(ctx, node, scopeID, inheritedAttrs, depth)
	default:
		detail := ""
		if state.input.Remarks.Enabled() {
			detail = fmt.Sprintf("unsupported template node type %d", node.NodeType)
		}
		return state.emitTreeHole(node, "unsupported-node-type", detail)
	}
}

// lowerTextNode lowers a text node into static OpLiteral and typed OpWriteExpr ops.
//
// Takes node (*ast_domain.TemplateNode) which is a NodeText node.
//
// Returns error which reports op or static text cap overflow.
func (state *lowerState) lowerTextNode(node *ast_domain.TemplateNode) error {
	if node.TextContentWriter != nil {
		return state.emitTreeHole(node, "prebuilt-text-writer", "text node carries a pre-built runtime DirectWriter")
	}
	if len(node.RichText()) > 0 {
		return state.lowerRichText(node)
	}
	return state.emitLiteral(node.TextContent)
}

// lowerRichText lowers a node's RichText interpolation segments into OpLiteral and
// OpWriteExpr ops.
//
// Takes node (*ast_domain.TemplateNode) which holds non-empty RichText parts.
//
// Returns error which reports op or static text cap overflow.
func (state *lowerState) lowerRichText(node *ast_domain.TemplateNode) error {
	for _, part := range node.RichText() {
		if part.IsLiteral {
			if err := state.emitLiteral(part.Literal); err != nil {
				return err
			}
			continue
		}
		annotation := part.GoAnnotations
		if annotation == nil {
			annotation = analysis.AnnotationFromExpression(part.Expression)
		}
		format := exprFormatForValue(part.Expression, annotation)
		if _, err := state.appendOp(midend_dto.StreamOp{
			Expr:           part.Expression,
			ExprAnnotation: annotation,
			Node:           node,
			Name:           "",
			TextOffset:     0,
			TextLength:     0,
			MetaIndex:      0,
			MatchIndex:     0,
			Kind:           midend_dto.OpWriteExpr,
			Format:         format,
			LetKind:        0,
			Flags:          0,
		}); err != nil {
			return err
		}
	}
	return nil
}

// lowerCommentNode lowers a comment node into OpComment unless comments are stripped at
// compile time by policy.
//
// Takes node (*ast_domain.TemplateNode) which is a NodeComment node.
//
// Returns error which reports op or static text cap overflow.
func (state *lowerState) lowerCommentNode(node *ast_domain.TemplateNode) error {
	if state.input.Policy.StripHTMLComments {
		return nil
	}
	offset, length, err := state.appendTextSpan(node.TextContent)
	if err != nil {
		return err
	}
	_, err = state.appendOp(midend_dto.StreamOp{
		Expr:           nil,
		ExprAnnotation: nil,
		Node:           node,
		Name:           "",
		TextOffset:     offset,
		TextLength:     length,
		MetaIndex:      0,
		MatchIndex:     0,
		Kind:           midend_dto.OpComment,
		Format:         0,
		LetKind:        0,
		Flags:          0,
	})
	return err
}

// lowerFragmentNode flattens a fragment node, propagating its static attributes to direct
// child elements identically to TargetTree's renderFragmentChild.
//
// Takes node (*ast_domain.TemplateNode) which is a NodeFragment node.
// Takes scopeID (string) which is the parent's child context scope chain.
// Takes inheritedAttrs ([]midend_dto.AttributeEntry) which are static attributes from an
// enclosing fragment, or nil.
// Takes depth (int) which is the current recursion depth.
//
// Returns error which reports cancellation, depth overflow or instruction cap overflow.
func (state *lowerState) lowerFragmentNode(
	ctx context.Context,
	node *ast_domain.TemplateNode,
	scopeID string,
	inheritedAttrs []midend_dto.AttributeEntry,
	depth int,
) error {
	plan := state.planFor(node, scopeID)
	childScope := state.planner.ChildContextScopeID(node, plan.ScopeID)
	if !analysis.FragmentNeedsOwnNode(node) {
		return state.lowerSiblings(ctx, node.Children, childScope, inheritedAttrs, depth+1)
	}
	if !plan.IsFullyStatic() {
		return state.emitTreeHole(node, "fragment-dynamic-attrs", "fragment carries render-time attributes that must inherit dynamically")
	}
	staticAttrs := plan.StaticEntries()
	if len(staticAttrs) > 0 && state.fragmentDirectChildNeedsTreeHole(node.Children, childScope, 0) {
		return state.emitTreeHole(node, "fragment-inherited-child-hole", "fragment carries static attributes inherited by a child requiring runtime tree rendering")
	}
	return state.lowerSiblings(ctx, node.Children, childScope, staticAttrs, depth+1)
}

// lowerElementNode dispatches special piko:* tags or lowers a standard HTML element
// directly into flat stream operations.
//
// Takes node (*ast_domain.TemplateNode) which is a NodeElement node.
// Takes scopeID (string) which is the parent's child context scope chain.
// Takes inheritedAttrs ([]midend_dto.AttributeEntry) which are static attributes
// inherited from an enclosing fragment, or nil.
// Takes depth (int) which is the current recursion depth.
//
// Returns error which reports cancellation, depth overflow or instruction cap overflow.
func (state *lowerState) lowerElementNode(
	ctx context.Context,
	node *ast_domain.TemplateNode,
	scopeID string,
	inheritedAttrs []midend_dto.AttributeEntry,
	depth int,
) error {
	switch node.TagName {
	case ast_domain.TagPikoSVG:
		return state.lowerPikoSVG(node, scopeID)
	case ast_domain.TagPikoA:
		return state.lowerPikoA(ctx, node, scopeID, depth)
	case ast_domain.TagPikoImg:
		return state.lowerPikoImg(node, scopeID)
	case analysis.PikoElementTagName:
		state.hasCustomTags = true
		return state.emitTreeHole(node, "dynamic-piko-element", "piko:element resolves its tag name at request time")
	}

	if node.TagName == "" || strings.Contains(node.TagName, ":") {
		detail := ""
		if state.input.Remarks.Enabled() {
			detail = fmt.Sprintf("tag <%s> requires runtime tree rendering", node.TagName)
		}
		return state.emitTreeHole(node, "piko-runtime-tag", detail)
	}

	if isCustomTagName(node.TagName) {
		state.hasCustomTags = true
	}

	if reasonCode, detail := standardElementHoleReason(node, state.input.Remarks.Enabled()); reasonCode != "" {
		return state.emitTreeHole(node, reasonCode, detail)
	}

	plan := state.planFor(node, scopeID)
	if hasPartialPropsSlot(plan) {
		return state.emitTreeHole(node, "partial-props-runtime", "public partial root emits runtime partial_props query attribute")
	}

	if err := state.emitModelDirective(node); err != nil {
		return err
	}
	if err := state.emitLiteral("<" + node.TagName); err != nil {
		return err
	}
	if err := state.emitPlannedAttributes(node, plan, inheritedAttrs); err != nil {
		return err
	}
	if ast_domain.ElementSelfCloses(node) {
		return state.emitLiteral(" />")
	}
	if err := state.emitLiteral(">"); err != nil {
		return err
	}

	childScope := state.planner.ChildContextScopeID(node, plan.ScopeID)
	if err := state.lowerElementContent(ctx, node, childScope, depth); err != nil {
		return err
	}
	return state.emitLiteral("</" + node.TagName + ">")
}

// emitModelDirective lowers p-model into a discarded OpLet binding so the expression
// stays evaluated without altering HTML output, matching TargetTree.
//
// Takes node (*ast_domain.TemplateNode) which may carry DirectiveModel.
//
// Returns error which wraps midend_dto.ErrStreamOpLimitExceeded at the instruction limit.
func (state *lowerState) emitModelDirective(node *ast_domain.TemplateNode) error {
	modelDirective := node.GetDirective(ast_domain.DirectiveModel)
	if modelDirective == nil || modelDirective.Expression == nil {
		return nil
	}
	_, err := state.appendOp(midend_dto.StreamOp{
		Expr:           modelDirective.Expression,
		ExprAnnotation: directiveAnnotation(modelDirective),
		Node:           node,
		Name:           "_",
		TextOffset:     0,
		TextLength:     0,
		MetaIndex:      0,
		MatchIndex:     0,
		Kind:           midend_dto.OpLet,
		Format:         0,
		LetKind:        midend_dto.LetKindExpr,
		Flags:          0,
	})
	return err
}

// emitPlannedAttributes writes an element's static, inherited, boolean runtime, CSRF and
// dynamic writer attributes in TargetTree's exact byte order.
//
// Takes node (*ast_domain.TemplateNode) which is the element.
// Takes plan (*midend_dto.AttributePlan) which lists all attribute slots.
// Takes inheritedAttrs ([]midend_dto.AttributeEntry) which are static attributes
// inherited from an enclosing fragment, or nil.
//
// Returns error which reports op or static text cap overflow.
func (state *lowerState) emitPlannedAttributes(
	node *ast_domain.TemplateNode,
	plan *midend_dto.AttributePlan,
	inheritedAttrs []midend_dto.AttributeEntry,
) error {
	if err := state.emitStaticAndInheritedAttrs(plan, inheritedAttrs); err != nil {
		return err
	}
	if err := state.emitRuntimeBoolAttrs(node, plan, nil); err != nil {
		return err
	}
	if err := state.emitCSRFAttrOp(node); err != nil {
		return err
	}
	return state.emitWriterSlots(node, plan, nil, false)
}

// emitStaticAndInheritedAttrs writes static slots followed by non-overridden inherited
// fragment attributes as one OpLiteral.
//
// Takes plan (*midend_dto.AttributePlan) which holds static and writer slots.
// Takes inheritedAttrs ([]midend_dto.AttributeEntry) which are inherited from a fragment,
// or nil.
//
// Returns error which reports op or static text cap overflow.
func (state *lowerState) emitStaticAndInheritedAttrs(
	plan *midend_dto.AttributePlan,
	inheritedAttrs []midend_dto.AttributeEntry,
) error {
	writerNames := collectWriterSlotNames(plan)
	var staticBuf strings.Builder
	staticNames := make([]string, 0, plan.StaticCount)
	for index := range plan.Slots {
		slot := &plan.Slots[index]
		if slot.Kind != midend_dto.AttributeSlotStatic || writerNames[slot.Name] {
			continue
		}
		staticNames = append(staticNames, slot.Name)
		appendFormattedStaticAttr(&staticBuf, slot.Name, slot.Value)
	}
	for _, inherited := range inheritedAttrs {
		if writerNames[inherited.Name] || slices.Contains(staticNames, inherited.Name) {
			continue
		}
		appendFormattedStaticAttr(&staticBuf, inherited.Name, inherited.Value)
	}
	return state.emitLiteral(staticBuf.String())
}

// emitRuntimeBoolAttrs emits OpBoolAttr for every runtime boolean binding slot not
// excluded by skipName.
//
// Takes node (*ast_domain.TemplateNode) which owns the bindings.
// Takes plan (*midend_dto.AttributePlan) which lists all planned slots.
// Takes skipName (func(string) bool) which filters excluded names, or nil.
//
// Returns error which wraps midend_dto.ErrStreamOpLimitExceeded at the instruction limit.
func (state *lowerState) emitRuntimeBoolAttrs(
	node *ast_domain.TemplateNode,
	plan *midend_dto.AttributePlan,
	skipName func(string) bool,
) error {
	for index := range plan.Slots {
		slot := &plan.Slots[index]
		if slot.Kind != midend_dto.AttributeSlotRuntime || slot.Source != midend_dto.AttributeSourceBinding || slot.Binding == nil {
			continue
		}
		if skipName != nil && skipName(slot.Name) {
			continue
		}
		if err := state.emitBoolAttrSlot(node, slot.Binding); err != nil {
			return err
		}
	}
	return nil
}

// emitCSRFAttrOp emits OpCSRFAttrs when node requires request-time CSRF attributes.
//
// Takes node (*ast_domain.TemplateNode) which may carry NeedsCSRF.
//
// Returns error which wraps midend_dto.ErrStreamOpLimitExceeded at the instruction limit.
func (state *lowerState) emitCSRFAttrOp(node *ast_domain.TemplateNode) error {
	if node.GoAnnotations == nil || !node.GoAnnotations.NeedsCSRF {
		return nil
	}
	_, err := state.appendOp(controlBoundaryOp(midend_dto.OpCSRFAttrs, node))
	return err
}

// emitWriterSlots lowers every AttributeSlotWriter in plan, optionally skipping excluded
// attribute names or dynamic class slots already emitted earlier.
//
// Takes node (*ast_domain.TemplateNode) which owns the slots.
// Takes plan (*midend_dto.AttributePlan) which lists all planned slots.
// Takes skipName (func(string) bool) which filters excluded names, or nil.
// Takes skipClass (bool) which omits AttributeSourceClass when true.
//
// Returns error which reports op or static text cap overflow.
func (state *lowerState) emitWriterSlots(
	node *ast_domain.TemplateNode,
	plan *midend_dto.AttributePlan,
	skipName func(string) bool,
	skipClass bool,
) error {
	for index := range plan.Slots {
		slot := &plan.Slots[index]
		if slot.Kind != midend_dto.AttributeSlotWriter {
			continue
		}
		if skipClass && slot.Source == midend_dto.AttributeSourceClass {
			continue
		}
		if skipName != nil && skipName(slot.Name) {
			continue
		}
		if err := state.emitWriterSlot(node, slot); err != nil {
			return err
		}
	}
	return nil
}

// emitBoolAttrSlot appends an OpBoolAttr instruction for a boolean binding.
//
// Takes node (*ast_domain.TemplateNode) which owns the binding.
// Takes binding (*ast_domain.DynamicAttribute) which holds the attribute name and boolean
// expression.
//
// Returns error which wraps midend_dto.ErrStreamOpLimitExceeded at the instruction limit.
func (state *lowerState) emitBoolAttrSlot(node *ast_domain.TemplateNode, binding *ast_domain.DynamicAttribute) error {
	annotation := binding.GoAnnotations
	if annotation == nil {
		annotation = analysis.AnnotationFromExpression(binding.Expression)
	}
	_, err := state.appendOp(midend_dto.StreamOp{
		Expr:           binding.Expression,
		ExprAnnotation: annotation,
		Node:           node,
		Name:           binding.Name,
		TextOffset:     0,
		TextLength:     0,
		MetaIndex:      0,
		MatchIndex:     0,
		Kind:           midend_dto.OpBoolAttr,
		Format:         midend_dto.ExprFormatBool,
		LetKind:        0,
		Flags:          0,
	})
	return err
}

// emitWriterSlot lowers one render-time writer attribute slot into flat stream
// instructions.
//
// Takes node (*ast_domain.TemplateNode) which owns the slot.
// Takes slot (*midend_dto.AttributeSlot) which describes the dynamic attribute.
//
// Returns error which reports op or static text cap overflow.
func (state *lowerState) emitWriterSlot(node *ast_domain.TemplateNode, slot *midend_dto.AttributeSlot) error {
	switch slot.Source {
	case midend_dto.AttributeSourceKey:
		return state.emitDynamicAttributeValue(node, analysis.AttributeNameKey, slot.Key, nil, true)
	case midend_dto.AttributeSourceBinding:
		if slot.Binding == nil {
			return nil
		}
		return state.emitDynamicAttributeValue(node, slot.Binding.Name, slot.Binding.Expression, slot.Binding.GoAnnotations, false)
	case midend_dto.AttributeSourceClass:
		return state.emitClassDynamicOp(node)
	case midend_dto.AttributeSourceStyle:
		return state.emitStyleDynamicOp(node)
	case midend_dto.AttributeSourceEvent:
		return state.emitEventDynamicOp(node, slot)
	default:
		return nil
	}
}

// emitDynamicAttributeValue emits ` name="` + decomposed value parts + `"` for a dynamic
// attribute or dynamic p-key.
//
// Takes node (*ast_domain.TemplateNode) which owns the attribute.
// Takes name (string) which is the HTML attribute name.
// Takes expr (ast_domain.Expression) which produces the attribute value.
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which may be nil.
// Takes isKey (bool) which selects p-key FNV hashing semantics when true.
//
// Returns error which reports op or static text cap overflow.
func (state *lowerState) emitDynamicAttributeValue(
	node *ast_domain.TemplateNode,
	name string,
	expr ast_domain.Expression,
	annotation *ast_domain.GoGeneratorAnnotation,
	isKey bool,
) error {
	if expr == nil {
		return nil
	}
	if err := state.emitLiteral(" " + name + `="`); err != nil {
		return err
	}
	if err := state.emitDecomposedExpr(node, expr, annotation, isKey, 0); err != nil {
		return err
	}
	return state.emitLiteral(`"`)
}

// emitDecomposedExpr decomposes template literals and string additions into direct
// OpLiteral and typed OpWriteExpr instructions so attributes avoid runtime string
// concatenation.
//
// Takes node (*ast_domain.TemplateNode) which is the originating node.
// Takes expr (ast_domain.Expression) which is the expression to decompose.
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which supplies type info.
// Takes isKey (bool) which selects p-key FNV formatting when true.
// Takes depth (int) which bounds expression decomposition recursion.
//
// Returns error which reports depth, op or static text cap overflow.
func (state *lowerState) emitDecomposedExpr(
	node *ast_domain.TemplateNode,
	expr ast_domain.Expression,
	annotation *ast_domain.GoGeneratorAnnotation,
	isKey bool,
	depth int,
) error {
	if expr == nil {
		return nil
	}
	if depth > ast_domain.MaxCloneDepth {
		return fmt.Errorf("decomposing expression %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	switch typed := expr.(type) {
	case *ast_domain.StringLiteral:
		return state.emitLiteral(string(ast_domain.AppendHTMLEscaped(nil, typed.Value)))
	case *ast_domain.TemplateLiteral:
		return state.emitTemplateLiteralParts(node, typed, isKey, depth)
	case *ast_domain.BinaryExpression:
		if typed.Operator == "+" && isStringConcatExpression(typed, annotation) {
			return state.emitStringConcatParts(node, typed, isKey, depth)
		}
	}
	return state.emitWriteExpr(node, expr, annotation, isKey)
}

// emitTemplateLiteralParts lowers each part of templateLiteral recursively.
//
// Takes node (*ast_domain.TemplateNode) which is the originating node.
// Takes templateLiteral (*ast_domain.TemplateLiteral) which holds the parts.
// Takes isKey (bool) which selects p-key FNV formatting when true.
// Takes depth (int) which is the current decomposition depth.
//
// Returns error which reports depth, op or static text cap overflow.
func (state *lowerState) emitTemplateLiteralParts(
	node *ast_domain.TemplateNode,
	templateLiteral *ast_domain.TemplateLiteral,
	isKey bool,
	depth int,
) error {
	for _, part := range templateLiteral.Parts {
		if part.IsLiteral {
			if err := state.emitLiteral(string(ast_domain.AppendHTMLEscaped(nil, part.Literal))); err != nil {
				return err
			}
			continue
		}
		partAnn := analysis.AnnotationFromExpression(part.Expression)
		if err := state.emitDecomposedExpr(node, part.Expression, partAnn, isKey, depth+1); err != nil {
			return err
		}
	}
	return nil
}

// emitStringConcatParts lowers both sides of a string '+' concatenation.
//
// Takes node (*ast_domain.TemplateNode) which is the originating node.
// Takes binary (*ast_domain.BinaryExpression) which is the concatenation.
// Takes isKey (bool) which selects p-key FNV formatting when true.
// Takes depth (int) which is the current decomposition depth.
//
// Returns error which reports depth, op or static text cap overflow.
func (state *lowerState) emitStringConcatParts(
	node *ast_domain.TemplateNode,
	binary *ast_domain.BinaryExpression,
	isKey bool,
	depth int,
) error {
	leftAnn := analysis.AnnotationFromExpression(binary.Left)
	if err := state.emitDecomposedExpr(node, binary.Left, leftAnn, isKey, depth+1); err != nil {
		return err
	}
	rightAnn := analysis.AnnotationFromExpression(binary.Right)
	return state.emitDecomposedExpr(node, binary.Right, rightAnn, isKey, depth+1)
}

// emitWriteExpr appends a single typed OpWriteExpr instruction for expr.
//
// Takes node (*ast_domain.TemplateNode) which is the originating node.
// Takes expr (ast_domain.Expression) which is the expression to format.
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which supplies type info.
// Takes isKey (bool) which selects p-key FNV formatting when true.
//
// Returns error which wraps midend_dto.ErrStreamOpLimitExceeded at the instruction limit.
func (state *lowerState) emitWriteExpr(
	node *ast_domain.TemplateNode,
	expr ast_domain.Expression,
	annotation *ast_domain.GoGeneratorAnnotation,
	isKey bool,
) error {
	if annotation == nil {
		annotation = analysis.AnnotationFromExpression(expr)
	}
	format := exprFormatForValue(expr, annotation)
	if isKey {
		format = exprFormatForKey(expr, annotation)
	}
	_, err := state.appendOp(midend_dto.StreamOp{
		Expr:           expr,
		ExprAnnotation: annotation,
		Node:           node,
		Name:           "",
		TextOffset:     0,
		TextLength:     0,
		MetaIndex:      0,
		MatchIndex:     0,
		Kind:           midend_dto.OpWriteExpr,
		Format:         format,
		LetKind:        0,
		Flags:          0,
	})
	return err
}

// emitClassDynamicOp lowers a dynamic or folded class attribute into OpClassDynamic and
// its StreamAttrMeta entry.
//
// Takes node (*ast_domain.TemplateNode) which has a class writer.
//
// Returns error which wraps midend_dto.ErrStreamOpLimitExceeded at the instruction limit.
func (state *lowerState) emitClassDynamicOp(node *ast_domain.TemplateNode) error {
	staticClass, dynamicSlot := analysis.WrittenClass(node)
	if dynamicSlot == nil {
		return nil
	}
	expr := *dynamicSlot
	if literal, ok := expr.(*ast_domain.StringLiteral); ok {
		return state.emitFoldedStaticClass(staticClass, literal.Value)
	}
	var classParts *midend_dto.ClassParts
	var annotation *ast_domain.GoGeneratorAnnotation
	if folded, ok := expr.(*midend_dto.ClassParts); ok {
		if staticHTML, allConst := foldConstantClassParts(folded); allConst {
			return state.emitLiteral(staticHTML)
		}
		classParts = folded
		staticClass = folded.Static
		annotation = folded.GoAnnotations
	} else {
		annotation = analysis.AnnotationFromExpression(expr)
	}

	metaIndex := safeconv.IntToUint32(len(state.attrMetas))
	state.attrMetas = append(state.attrMetas, midend_dto.StreamAttrMeta{
		ShowExpr:          nil,
		ClassParts:        classParts,
		StyleDeclarations: nil,
		EventDirective:    nil,
		Name:              analysis.AttributeNameClass,
		StaticValue:       staticClass,
		Prefix:            "",
		Suffix:            "",
	})
	_, err := state.appendOp(midend_dto.StreamOp{
		Expr:           expr,
		ExprAnnotation: annotation,
		Node:           node,
		Name:           analysis.AttributeNameClass,
		TextOffset:     0,
		TextLength:     0,
		MetaIndex:      metaIndex,
		MatchIndex:     0,
		Kind:           midend_dto.OpClassDynamic,
		Format:         0,
		LetKind:        0,
		Flags:          0,
	})
	return err
}

// emitFoldedStaticClass emits a compile-time constant dynamic class attribute merged with
// any static class prefix as one static OpLiteral, matching the runtime
// generator_helpers.AppendMergedClassAttrStrings byte-for-byte: tokens are split on ASCII
// whitespace and control bytes, duplicates keep their first position, and no attribute is
// written when no token remains.
//
// Takes staticClass (string) which is the raw static class attribute, or empty.
// Takes dynamicClass (string) which is the folded dynamic class literal value.
//
// Returns error which reports op or static text cap overflow.
func (state *lowerState) emitFoldedStaticClass(staticClass, dynamicClass string) error {
	attribute := appendNormalisedClassLiteral(nil, staticClass, dynamicClass)
	if len(attribute) == 0 {
		return nil
	}
	return state.emitLiteral(string(attribute))
}

// emitStyleDynamicOp lowers a dynamic style, folded StyleDeclarations or p-show attribute
// into OpStyleDynamic and its StreamAttrMeta entry.
//
// Takes node (*ast_domain.TemplateNode) which has a style writer or p-show.
//
// Returns error which wraps midend_dto.ErrStreamOpLimitExceeded at the instruction limit.
func (state *lowerState) emitStyleDynamicOp(node *ast_domain.TemplateNode) error {
	staticStyle, dynamicSlot := analysis.WrittenStyle(node)
	var expr ast_domain.Expression
	var styleDeclarations *midend_dto.StyleDeclarations
	var annotation *ast_domain.GoGeneratorAnnotation
	if dynamicSlot != nil {
		expr = *dynamicSlot
		if folded, ok := expr.(*midend_dto.StyleDeclarations); ok {
			styleDeclarations = folded
			annotation = folded.GoAnnotations
		} else {
			annotation = analysis.AnnotationFromExpression(expr)
		}
	}
	var showExpr ast_domain.Expression
	if showDir := node.GetDirective(ast_domain.DirectiveShow); showDir != nil {
		showExpr = showDir.Expression
	}

	metaIndex := safeconv.IntToUint32(len(state.attrMetas))
	state.attrMetas = append(state.attrMetas, midend_dto.StreamAttrMeta{
		ShowExpr:          showExpr,
		ClassParts:        nil,
		StyleDeclarations: styleDeclarations,
		EventDirective:    nil,
		Name:              analysis.AttributeNameStyle,
		StaticValue:       staticStyle,
		Prefix:            "",
		Suffix:            "",
	})
	_, err := state.appendOp(midend_dto.StreamOp{
		Expr:           expr,
		ExprAnnotation: annotation,
		Node:           node,
		Name:           analysis.AttributeNameStyle,
		TextOffset:     0,
		TextLength:     0,
		MetaIndex:      metaIndex,
		MatchIndex:     0,
		Kind:           midend_dto.OpStyleDynamic,
		Format:         0,
		LetKind:        0,
		Flags:          0,
	})
	return err
}

// emitEventDynamicOp lowers a dynamic p-on or p-event attribute into OpEventAttrDynamic
// and its StreamAttrMeta entry.
//
// Takes node (*ast_domain.TemplateNode) which owns the event directive.
// Takes slot (*midend_dto.AttributeSlot) which carries the attribute name and event
// directive.
//
// Returns error which wraps midend_dto.ErrStreamOpLimitExceeded at the instruction limit.
func (state *lowerState) emitEventDynamicOp(node *ast_domain.TemplateNode, slot *midend_dto.AttributeSlot) error {
	var expr ast_domain.Expression
	var annotation *ast_domain.GoGeneratorAnnotation
	if slot.Event != nil {
		expr = slot.Event.Expression
		annotation = directiveAnnotation(slot.Event)
	}
	metaIndex := safeconv.IntToUint32(len(state.attrMetas))
	state.attrMetas = append(state.attrMetas, midend_dto.StreamAttrMeta{
		ShowExpr:          nil,
		ClassParts:        nil,
		StyleDeclarations: nil,
		EventDirective:    slot.Event,
		Name:              slot.Name,
		StaticValue:       "",
		Prefix:            "",
		Suffix:            "",
	})
	_, err := state.appendOp(midend_dto.StreamOp{
		Expr:           expr,
		ExprAnnotation: annotation,
		Node:           node,
		Name:           slot.Name,
		TextOffset:     0,
		TextLength:     0,
		MetaIndex:      metaIndex,
		MatchIndex:     0,
		Kind:           midend_dto.OpEventAttrDynamic,
		Format:         0,
		LetKind:        0,
		Flags:          0,
	})
	return err
}

// lowerElementContent lowers the body of a non-void element, honouring the exact content
// priority of TargetTree: p-text, p-html, InnerHTML, RichText, TextContent, then
// Children.
//
// Takes node (*ast_domain.TemplateNode) which is the element.
// Takes childScope (string) which is the scope chain passed to child nodes.
// Takes depth (int) which is the current recursion depth.
//
// Returns error which reports cancellation, depth overflow or instruction cap overflow.
func (state *lowerState) lowerElementContent(
	ctx context.Context,
	node *ast_domain.TemplateNode,
	childScope string,
	depth int,
) error {
	if textDir := node.GetDirective(ast_domain.DirectiveText); textDir != nil {
		return state.emitWriteExpr(node, textDir.Expression, directiveAnnotation(textDir), false)
	}
	if htmlDir := node.GetDirective(ast_domain.DirectiveHTML); htmlDir != nil {
		_, err := state.appendOp(midend_dto.StreamOp{
			Expr:           htmlDir.Expression,
			ExprAnnotation: directiveAnnotation(htmlDir),
			Node:           node,
			Name:           "",
			TextOffset:     0,
			TextLength:     0,
			MetaIndex:      0,
			MatchIndex:     0,
			Kind:           midend_dto.OpWriteExpr,
			Format:         midend_dto.ExprFormatRawString,
			LetKind:        0,
			Flags:          0,
		})
		return err
	}
	if node.InnerHTML != "" {
		return state.emitLiteral(node.InnerHTML)
	}
	if len(node.RichText()) > 0 {
		return state.lowerRichText(node)
	}
	if node.TextContent != "" {
		return state.emitLiteral(node.TextContent)
	}
	if len(node.Children) == 0 {
		return nil
	}
	return state.lowerSiblings(ctx, node.Children, childScope, nil, depth+1)
}

// isOrphanElseBranch reports whether node carries p-else-if or p-else outside an active
// conditional chain.
//
// Takes node (*ast_domain.TemplateNode) which is the node to check.
//
// Returns bool which is true for p-else-if or p-else nodes.
func isOrphanElseBranch(node *ast_domain.TemplateNode) bool {
	return node.GetDirective(ast_domain.DirectiveElseIf) != nil || node.GetDirective(ast_domain.DirectiveElse) != nil
}

// matchIfTailBranch checks whether sibling is a p-else-if or p-else branch chained to
// startNode.
//
// Takes startNode (*ast_domain.TemplateNode) which is the chain's p-if node.
// Takes sibling (*ast_domain.TemplateNode) which is the candidate sibling.
//
// Returns midend_dto.StreamOpKind which identifies the branch instruction.
// Returns *ast_domain.Directive which holds the matching directive, or nil when the chain
// ends.
func matchIfTailBranch(
	startNode *ast_domain.TemplateNode,
	sibling *ast_domain.TemplateNode,
) (midend_dto.StreamOpKind, *ast_domain.Directive) {
	if sibling.NodeType != ast_domain.NodeElement && sibling.NodeType != ast_domain.NodeFragment {
		return 0, nil
	}
	if elseIfDir := sibling.GetDirective(ast_domain.DirectiveElseIf); elseIfDir != nil && analysis.BranchMatchesChain(startNode, elseIfDir) {
		return midend_dto.OpElseIf, elseIfDir
	}
	if elseDir := sibling.GetDirective(ast_domain.DirectiveElse); elseDir != nil && analysis.BranchMatchesChain(startNode, elseDir) {
		return midend_dto.OpElse, elseDir
	}
	return 0, nil
}

// conditionalBranchOp builds an OpIfBegin, OpElseIf or OpElse instruction.
//
// Takes kind (midend_dto.StreamOpKind) which selects the branch op.
// Takes directive (*ast_domain.Directive) which carries the condition, or nil.
// Takes node (*ast_domain.TemplateNode) which is the originating node.
//
// Returns midend_dto.StreamOp which is ready to append.
func conditionalBranchOp(
	kind midend_dto.StreamOpKind,
	directive *ast_domain.Directive,
	node *ast_domain.TemplateNode,
) midend_dto.StreamOp {
	var expr ast_domain.Expression
	var annotation *ast_domain.GoGeneratorAnnotation
	if kind != midend_dto.OpElse && directive != nil {
		expr = directive.Expression
		annotation = directiveAnnotation(directive)
	}
	return midend_dto.StreamOp{
		Expr:           expr,
		ExprAnnotation: annotation,
		Node:           node,
		Name:           "",
		TextOffset:     0,
		TextLength:     0,
		MetaIndex:      0,
		MatchIndex:     0,
		Kind:           kind,
		Format:         0,
		LetKind:        0,
		Flags:          0,
	}
}

// controlBoundaryOp builds a node-attributed control or marker instruction with no
// expression or text payload.
//
// Takes kind (midend_dto.StreamOpKind) which is the instruction kind.
// Takes node (*ast_domain.TemplateNode) which is the originating node.
//
// Returns midend_dto.StreamOp which is ready to append.
func controlBoundaryOp(kind midend_dto.StreamOpKind, node *ast_domain.TemplateNode) midend_dto.StreamOp {
	return midend_dto.StreamOp{
		Expr:           nil,
		ExprAnnotation: nil,
		Node:           node,
		Name:           "",
		TextOffset:     0,
		TextLength:     0,
		MetaIndex:      0,
		MatchIndex:     0,
		Kind:           kind,
		Format:         0,
		LetKind:        0,
		Flags:          0,
	}
}

// standardElementHoleReason returns a non-empty fallback code and detail when node uses a
// construct that must stay on the tree hole path.
//
// Takes node (*ast_domain.TemplateNode) which is a standard element node.
// Takes wantDetail (bool) which controls formatting of fallback remark details.
//
// Returns code (string) which identifies the fallback, or is empty for direct lowering.
// Returns detail (string) which explains the fallback.
func standardElementHoleReason(node *ast_domain.TemplateNode, wantDetail bool) (code string, detail string) {
	if node.TextContentWriter != nil {
		return "prebuilt-text-writer", "element carries a pre-built runtime DirectWriter"
	}
	if node.GetDirective(ast_domain.DirectiveScaffold) != nil {
		return "p-scaffold-directive", "element carries p-scaffold directive"
	}
	if ast_domain.SelfClosesWhenEmpty(node.TagName) && hasPotentialElementContent(node) {
		if wantDetail {
			return "svg-shape-dynamic-content", fmt.Sprintf("SVG shape <%s> has dynamic or child content", node.TagName)
		}
		return "svg-shape-dynamic-content", ""
	}
	return "", ""
}

// hasPotentialElementContent reports whether an SVG shape element carries any child, text
// or content directive that may render content at runtime.
//
// Takes node (*ast_domain.TemplateNode) which is the element to inspect.
//
// Returns bool which is true when the element is not guaranteed empty.
func hasPotentialElementContent(node *ast_domain.TemplateNode) bool {
	return len(node.Children) > 0 ||
		len(node.RichText()) > 0 ||
		node.InnerHTML != "" ||
		node.TextContent != "" ||
		node.GetDirective(ast_domain.DirectiveText) != nil ||
		node.GetDirective(ast_domain.DirectiveHTML) != nil
}

// hasPartialPropsSlot reports whether plan contains a runtime partial_props slot.
//
// Takes plan (*midend_dto.AttributePlan) which is the element's attribute plan.
//
// Returns bool which is true when a partial_props slot is present.
func hasPartialPropsSlot(plan *midend_dto.AttributePlan) bool {
	if plan == nil {
		return false
	}
	for index := range plan.Slots {
		if plan.Slots[index].Source == midend_dto.AttributeSourcePartialProps {
			return true
		}
	}
	return false
}

// collectWriterSlotNames returns the set of attribute names owned by writer slots in plan
// so matching static or inherited attributes are skipped.
//
// Takes plan (*midend_dto.AttributePlan) which lists all planned slots.
//
// Returns map[string]bool which contains every writer slot name, or nil when none.
func collectWriterSlotNames(plan *midend_dto.AttributePlan) map[string]bool {
	if plan == nil || plan.WriterCount == 0 {
		return nil
	}
	names := make(map[string]bool, plan.WriterCount)
	for index := range plan.Slots {
		if plan.Slots[index].Kind == midend_dto.AttributeSlotWriter {
			names[plan.Slots[index].Name] = true
		}
	}
	return names
}

// appendFormattedStaticAttr appends ` name="value"` into builder using an already-escaped
// value.
//
// Takes builder (*strings.Builder) which receives the formatted attribute.
// Takes name (string) which is the attribute name.
// Takes value (string) which is the escaped attribute value.
func appendFormattedStaticAttr(builder *strings.Builder, name, value string) {
	builder.WriteByte(' ')
	builder.WriteString(name)
	builder.WriteString(`="`)
	builder.WriteString(value)
	builder.WriteByte('"')
}

// foldConstantClassParts renders ClassParts into a static class attribute string when
// every conditional part carries a constant BooleanLiteral.
//
// Takes folded (*midend_dto.ClassParts) which holds static and conditional class parts.
//
// Returns string which contains the folded HTML attribute.
// Returns bool which reports whether all conditions are constant.
func foldConstantClassParts(folded *midend_dto.ClassParts) (string, bool) {
	if folded == nil {
		return "", false
	}
	for index := range folded.Parts {
		if _, ok := folded.Parts[index].Condition.(*ast_domain.BooleanLiteral); !ok {
			return "", false
		}
	}

	var builder strings.Builder
	started := false
	if folded.Static != "" {
		builder.WriteString(classAttrOpenPrefix)
		builder.Write(ast_domain.AppendHTMLEscaped(nil, folded.Static))
		started = true
	}
	for index := range folded.Parts {
		cond, ok := folded.Parts[index].Condition.(*ast_domain.BooleanLiteral)
		if !ok {
			return "", false
		}
		if !cond.Value {
			continue
		}
		if started {
			builder.WriteByte(' ')
		} else {
			builder.WriteString(classAttrOpenPrefix)
			started = true
		}
		builder.Write(ast_domain.AppendHTMLEscaped(nil, folded.Parts[index].Class))
	}
	if !started {
		return "", true
	}
	builder.WriteByte('"')
	return builder.String(), true
}
