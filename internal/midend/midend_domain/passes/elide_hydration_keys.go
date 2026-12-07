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
	// attrNameID is the HTML id attribute providing native element identity.
	attrNameID = "id"

	// attrNameDataStableID is Piko's explicit stable element identity attribute.
	attrNameDataStableID = "data-stable-id"

	// attrNameContentEditable marks editable elements with browser caret/selection state.
	attrNameContentEditable = "contenteditable"

	// attrNameTabIndex marks focusable elements with browser focus state.
	attrNameTabIndex = "tabindex"

	// attrNameViewTransitionName marks elements participating in view transitions.
	attrNameViewTransitionName = "view-transition-name"

	// attrNameViewTransitionNameCamel is the camelCase CSS property spelling used in object
	// style bindings.
	attrNameViewTransitionNameCamel = "viewtransitionname"

	// attrNameStyle is the HTML inline style attribute inspected for view-transition-name.
	attrNameStyle = "style"

	// partialModeSyncValue marks a synchronised partial root.
	partialModeSyncValue = "sync"
)

var (
	// directivePreventsKeyElision exhaustively classifies every ast_domain.DirectiveType for
	// interactive web hydration key elision. DirectiveFor is handled separately so lone
	// index-keyed CollectionPositional loops can elide safely.
	directivePreventsKeyElision = map[ast_domain.DirectiveType]bool{
		ast_domain.DirectiveIf:       true,
		ast_domain.DirectiveElseIf:   true,
		ast_domain.DirectiveElse:     true,
		ast_domain.DirectiveFor:      false,
		ast_domain.DirectiveShow:     false,
		ast_domain.DirectiveBind:     false,
		ast_domain.DirectiveModel:    true,
		ast_domain.DirectiveOn:       true,
		ast_domain.DirectiveEvent:    true,
		ast_domain.DirectiveClass:    false,
		ast_domain.DirectiveStyle:    false,
		ast_domain.DirectiveText:     false,
		ast_domain.DirectiveHTML:     false,
		ast_domain.DirectiveRef:      true,
		ast_domain.DirectiveMemo:     true,
		ast_domain.DirectiveSlot:     true,
		ast_domain.DirectiveKey:      true,
		ast_domain.DirectiveContext:  true,
		ast_domain.DirectiveScaffold: true,
		ast_domain.DirectiveTimeline: true,
	}

	// statefulFocusableTags lists every HTML element with native browser state or
	// focusability that must keep p-key unless it carries id or data-stable-id.
	statefulFocusableTags = map[string]bool{
		"input":    true,
		"textarea": true,
		"select":   true,
		"button":   true,
		"details":  true,
		"dialog":   true,
		"video":    true,
		"audio":    true,
		"iframe":   true,
		"canvas":   true,
		"object":   true,
		"embed":    true,
	}
)

// ElideHydrationKeysOptions configures hydration key elision for Email, PDF, static Web
// and interactive Web components.
type ElideHydrationKeysOptions struct {
	// Kind identifies whether the component is a page, partial, email or PDF.
	Kind midend_dto.ComponentKind

	// ClientRuntimeActive reports whether the project uses the Piko client runtime.
	ClientRuntimeActive bool
}

// keyElisionWalk holds state for one hydration key elision pass.
type keyElisionWalk struct {
	// alloc supplies copy-on-write node, slice and annotation storage.
	alloc NodeAllocator

	// remarks collects optional compiler remarks.
	remarks *midend_dto.RemarkSink

	// elided counts nodes whose hydration key was removed.
	elided int

	// kept counts nodes whose hydration key is needed by the client runtime.
	kept int

	// nextChainID supplies fallback non-zero chain IDs if key elision runs on a tree without
	// pre-assigned ChainIDs.
	nextChainID uint32

	// elideAll is true for Email, PDF, and static sites without an active client runtime.
	elideAll bool
}

// siblings elides hydration keys across one sibling slice while preserving conditional
// chain links and checking sibling mobility.
//
// Takes nodes ([]*ast_domain.TemplateNode) which contains the siblings in document order.
// Takes depth (int) which records the current nesting depth.
// Takes parentIsCustomElement (bool) which reports whether the parent has a custom
// element tag.
//
// Returns []*ast_domain.TemplateNode which contains the rewritten siblings, or is nil
// when unchanged.
// Returns error which is non-nil when nesting exceeds ast_domain.MaxCloneDepth.
func (walk *keyElisionWalk) siblings(
	nodes []*ast_domain.TemplateNode,
	depth int,
	parentIsCustomElement bool,
) ([]*ast_domain.TemplateNode, error) {
	if depth > ast_domain.MaxCloneDepth {
		return nil, fmt.Errorf("eliding keys %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}

	elementCount, hasMobileSibling := analyseSiblingMobility(nodes)

	var activeIfKey string
	var activeChainID uint32
	var rewritten []*ast_domain.TemplateNode

	for index, original := range nodes {
		if original == nil {
			continue
		}
		var chainDirectiveType ast_domain.DirectiveType
		var chainID uint32
		activeIfKey, activeChainID, chainDirectiveType, chainID = walk.advanceChainState(original, activeIfKey, activeChainID)

		keepReason := ""
		if !walk.elideAll {
			keepReason = keepHydrationKeyReason(original, depth, elementCount, hasMobileSibling, parentIsCustomElement)
		}

		updated, err := walk.rewriteNode(original, depth, chainDirectiveType, chainID, keepReason)
		if err != nil {
			return nil, err
		}
		if updated != original && rewritten == nil {
			rewritten = walk.alloc.ChildSlice(len(nodes))
			copy(rewritten[:index], nodes[:index])
		}
		if rewritten != nil {
			rewritten[index] = updated
		}
	}
	return rewritten, nil
}

// advanceChainState tracks unlinked conditional chains across siblings so ChainID is
// preserved before keys are cleared.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes activeIfKey (string) which identifies the opening p-if branch.
// Takes activeChainID (uint32) which identifies the current conditional chain.
//
// Returns string which identifies the active opening branch.
// Returns uint32 which identifies the active chain.
// Returns ast_domain.DirectiveType which identifies the directive to stamp.
// Returns uint32 which is the ID to stamp, or zero when no stamp is needed.
func (walk *keyElisionWalk) advanceChainState(
	node *ast_domain.TemplateNode,
	activeIfKey string,
	activeChainID uint32,
) (string, uint32, ast_domain.DirectiveType, uint32) {
	if ifDir := node.GetDirective(ast_domain.DirectiveIf); ifDir != nil {
		if ifDir.ChainID == 0 && node.Key != nil {
			chainID := walk.nextChainID
			walk.nextChainID++
			return node.Key.String(), chainID, ast_domain.DirectiveIf, chainID
		}
		return "", 0, 0, 0
	}
	if elseIfDir := node.GetDirective(ast_domain.DirectiveElseIf); elseIfDir != nil {
		if activeChainID != 0 && elseIfDir.ChainID == 0 && elseIfDir.ChainKey != nil && elseIfDir.ChainKey.String() == activeIfKey {
			return activeIfKey, activeChainID, ast_domain.DirectiveElseIf, activeChainID
		}
		return "", 0, 0, 0
	}
	if elseDir := node.GetDirective(ast_domain.DirectiveElse); elseDir != nil {
		if activeChainID != 0 && elseDir.ChainID == 0 && elseDir.ChainKey != nil && elseDir.ChainKey.String() == activeIfKey {
			return "", 0, ast_domain.DirectiveElse, activeChainID
		}
		return "", 0, 0, 0
	}
	if analysis.IsIfChainTrivia(node) {
		return activeIfKey, activeChainID, 0, 0
	}
	return "", 0, 0, 0
}

// rewriteNode clears or preserves hydration keys on node and recurses into its children.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes depth (int) which records the current nesting depth.
// Takes chainDirectiveType (ast_domain.DirectiveType) which identifies the conditional
// directive to stamp.
// Takes chainID (uint32) which identifies the conditional chain.
// Takes keepReason (string) which identifies the rule requiring the key.
//
// Returns *ast_domain.TemplateNode which is the original node when unchanged or a
// rewritten copy.
// Returns error which is non-nil when nesting exceeds ast_domain.MaxCloneDepth.
func (walk *keyElisionWalk) rewriteNode(
	node *ast_domain.TemplateNode,
	depth int,
	chainDirectiveType ast_domain.DirectiveType,
	chainID uint32,
	keepReason string,
) (*ast_domain.TemplateNode, error) {
	if depth > ast_domain.MaxCloneDepth {
		return nil, fmt.Errorf("eliding the key of a node %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	var fresh []*ast_domain.TemplateNode
	if len(node.Children) > 0 {
		var err error
		fresh, err = walk.siblings(node.Children, depth+1, isCustomElementNode(node))
		if err != nil {
			return nil, err
		}
	}
	keyed := hasHydrationKey(node)
	shouldElide := keyed && keepReason == ""
	if keyed && !shouldElide {
		walk.kept++
		walk.recordKeptRemark(node, keepReason)
	}
	if fresh == nil && !shouldElide && chainID == 0 {
		return node, nil
	}
	copied := walk.alloc.Node(node)
	if fresh != nil {
		copied.Children = fresh
	}
	stampChainID(copied, chainDirectiveType, chainID)
	if shouldElide {
		walk.elided++
		clearHydrationKey(copied, walk.alloc)
		walk.recordRemark(node)
	}
	return copied, nil
}

// recordRemark emits an opt-in remark when a node's hydration key is elided.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
func (walk *keyElisionWalk) recordRemark(node *ast_domain.TemplateNode) {
	if !walk.remarks.Enabled() {
		return
	}
	addNodeRemark(
		walk.remarks,
		midend_dto.PassElideHydrationKeys,
		midend_dto.RemarkApplied,
		node,
		"elided-key",
		fmt.Sprintf("elided hydration key on <%s>", node.TagName),
	)
}

// recordKeptRemark emits an opt-in remark explaining why an interactive node retained its
// hydration key.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes reason (string) which identifies the rule requiring the key.
func (walk *keyElisionWalk) recordKeptRemark(node *ast_domain.TemplateNode, reason string) {
	if !walk.remarks.Enabled() {
		return
	}
	addNodeRemark(
		walk.remarks,
		midend_dto.PassElideHydrationKeys,
		midend_dto.RemarkSkipped,
		node,
		"kept-key-"+reason,
		fmt.Sprintf("kept hydration key on <%s> (%s)", node.TagName, reason),
	)
}

// CountElideHydrationKeys bounds the copies key elision allocates under root.
//
// Takes bounds (*SlabBounds) which accumulates copy bounds.
// Takes root (*ast_domain.TemplateNode) which is a root of the template.
//
// Returns error when template nesting exceeds ast_domain.MaxCloneDepth.
func CountElideHydrationKeys(bounds *SlabBounds, root *ast_domain.TemplateNode) error {
	_, err := countKeyElisionRecursive(bounds, root, 0)
	return err
}

// ElideHydrationKeys removes hydration keys (Key, DirectiveKey and
// EffectiveKeyExpression) from every node in template while preserving conditional chain
// membership via Directive.ChainID.
//
// Takes template (*ast_domain.TemplateAST) which owns a private root slice.
// Takes alloc (NodeAllocator) which supplies copy-on-write storage.
// Takes remarks (*midend_dto.RemarkSink) which collects optional remarks.
//
// Returns PassOutcome which summarises elided keys.
// Returns error when template nesting exceeds ast_domain.MaxCloneDepth.
func ElideHydrationKeys(
	template *ast_domain.TemplateAST,
	alloc NodeAllocator,
	remarks *midend_dto.RemarkSink,
) (PassOutcome, error) {
	return ElideHydrationKeysWithOptions(template, alloc, ElideHydrationKeysOptions{
		Kind:                midend_dto.ComponentEmail,
		ClientRuntimeActive: false,
	}, remarks)
}

// ElideHydrationKeysWithOptions removes keys from email, PDF and static web templates.
// Interactive templates retain keys needed to match elements during navigation.
//
// Takes template (*ast_domain.TemplateAST) which owns a private root slice.
// Takes alloc (NodeAllocator) which supplies copy-on-write storage.
// Takes options (ElideHydrationKeysOptions) which selects the component kind and client
// mode.
// Takes remarks (*midend_dto.RemarkSink) which collects optional remarks.
//
// Returns PassOutcome which counts elided keys and records kept keys.
// Returns error when template nesting exceeds ast_domain.MaxCloneDepth.
func ElideHydrationKeysWithOptions(
	template *ast_domain.TemplateAST,
	alloc NodeAllocator,
	options ElideHydrationKeysOptions,
	remarks *midend_dto.RemarkSink,
) (PassOutcome, error) {
	if template == nil || len(template.RootNodes) == 0 {
		return PassOutcome{Rewrites: 0, Refused: 0, Changed: false}, nil
	}
	elideAll := options.Kind == midend_dto.ComponentEmail ||
		options.Kind == midend_dto.ComponentPDF ||
		!options.ClientRuntimeActive
	walk := &keyElisionWalk{
		alloc:       alloc,
		remarks:     remarks,
		elided:      0,
		kept:        0,
		nextChainID: 1,
		elideAll:    elideAll,
	}
	rewrittenRoots, err := walk.siblings(template.RootNodes, 0, false)
	if err != nil {
		return PassOutcome{Rewrites: 0, Refused: 0, Changed: false}, err
	}
	if rewrittenRoots != nil {
		copy(template.RootNodes, rewrittenRoots)
	}
	return PassOutcome{
		Rewrites: walk.elided,
		Refused:  walk.kept,
		Changed:  walk.elided > 0 || rewrittenRoots != nil,
	}, nil
}

// stampChainID copies chainID onto the specified conditional directive when non-zero.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes directiveType (ast_domain.DirectiveType) which identifies the directive to stamp.
// Takes chainID (uint32) which identifies the conditional chain.
func stampChainID(node *ast_domain.TemplateNode, directiveType ast_domain.DirectiveType, chainID uint32) {
	if chainID == 0 {
		return
	}
	if existing := node.GetDirective(directiveType); existing != nil {
		directiveCopy := *existing
		directiveCopy.ChainID = chainID
		node.SetDirective(directiveType, &directiveCopy)
	}
}

// clearHydrationKey removes structural, authored and effective keys from node.
//
// Takes node (*ast_domain.TemplateNode) which is the writable node whose key is removed.
// Takes alloc (NodeAllocator) which provides copy-on-write storage.
func clearHydrationKey(node *ast_domain.TemplateNode, alloc NodeAllocator) {
	node.Key = nil
	node.SetDirective(ast_domain.DirectiveKey, nil)
	if node.GoAnnotations != nil && node.GoAnnotations.EffectiveKeyExpression != nil {
		node.GoAnnotations = alloc.Annotation(node.GoAnnotations)
		node.GoAnnotations.EffectiveKeyExpression = nil
	}
}

// analyseSiblingMobility checks whether siblings can change position between renders.
//
// Takes nodes ([]*ast_domain.TemplateNode) which contains the siblings in document order.
//
// Returns elementCount (int) which counts element and fragment siblings.
// Returns hasMobile (bool) which reports whether a conditional or non-lone loop can
// change sibling positions.
func analyseSiblingMobility(nodes []*ast_domain.TemplateNode) (elementCount int, hasMobile bool) {
	hasFor := false
	for _, sibling := range nodes {
		if sibling == nil {
			continue
		}
		if sibling.NodeType == ast_domain.NodeElement || sibling.NodeType == ast_domain.NodeFragment {
			elementCount++
		}
		if sibling.GetDirective(ast_domain.DirectiveIf) != nil ||
			sibling.GetDirective(ast_domain.DirectiveElseIf) != nil ||
			sibling.GetDirective(ast_domain.DirectiveElse) != nil {
			hasMobile = true
		}
		if sibling.GetDirective(ast_domain.DirectiveFor) != nil {
			hasFor = true
		}
	}
	if hasFor && elementCount > 1 {
		hasMobile = true
	}
	return elementCount, hasMobile
}

// keepHydrationKeyReason finds the first rule that requires a hydration key.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes depth (int) which records the current nesting depth.
// Takes elementSiblingCount (int) which counts elements in the sibling list.
// Takes hasMobileSibling (bool) which reports whether a sibling can move between renders.
// Takes parentIsCustomElement (bool) which reports whether the parent has a custom
// element tag.
//
// Returns string which identifies the first retention rule, or is empty when the key can
// be removed.
func keepHydrationKeyReason(
	node *ast_domain.TemplateNode,
	depth int,
	elementSiblingCount int,
	hasMobileSibling bool,
	parentIsCustomElement bool,
) string {
	if depth == 0 || isPartialRootElement(node) {
		return "root"
	}
	if hasMobileSibling {
		return "mobile-sibling"
	}
	if reason := loopOrConditionalKeepReason(node, elementSiblingCount); reason != "" {
		return reason
	}
	if reason := directiveOrTransitionKeepReason(node); reason != "" {
		return reason
	}
	if isClientBoundElement(node) {
		return "client-bound"
	}
	if isCustomElementNode(node) || parentIsCustomElement {
		return "custom-element"
	}
	if isStatefulOrFocusableWithoutStableID(node) {
		return "stateful-element"
	}
	return ""
}

// loopOrConditionalKeepReason checks whether a branch or loop needs its hydration key.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes elementSiblingCount (int) which counts elements in the sibling list.
//
// Returns string which identifies the loop or conditional retention rule, or is empty
// when neither applies.
func loopOrConditionalKeepReason(node *ast_domain.TemplateNode, elementSiblingCount int) string {
	if node.GetDirective(ast_domain.DirectiveIf) != nil ||
		node.GetDirective(ast_domain.DirectiveElseIf) != nil ||
		node.GetDirective(ast_domain.DirectiveElse) != nil {
		return "conditional"
	}
	forDir := node.GetDirective(ast_domain.DirectiveFor)
	if forDir == nil {
		return ""
	}
	if elementSiblingCount == 1 &&
		node.GetDirective(ast_domain.DirectiveKey) == nil &&
		isPositionalForCollection(forDir) {
		return ""
	}
	return "loop"
}

// isPositionalForCollection checks the annotated collection kind of a loop.
//
// Takes forDir (*ast_domain.Directive) which contains the loop directive.
//
// Returns bool which reports whether forDir iterates over a Go slice or array classified
// as CollectionPositional by the annotator.
func isPositionalForCollection(forDir *ast_domain.Directive) bool {
	if forDir == nil {
		return false
	}
	forExpr, ok := forDir.Expression.(*ast_domain.ForInExpression)
	if !ok || forExpr == nil || forExpr.Collection == nil {
		return false
	}
	annotation := analysis.AnnotationFromExpression(forExpr.Collection)
	return annotation != nil && annotation.CollectionKind == ast_domain.CollectionPositional
}

// directiveOrTransitionKeepReason checks whether a directive or view transition requires
// a key.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
//
// Returns string which identifies the retention rule, or is empty when none applies.
func directiveOrTransitionKeepReason(node *ast_domain.TemplateNode) string {
	if len(node.TimelineDirectives()) > 0 {
		return "timeline"
	}
	for dtype, prevents := range directivePreventsKeyElision {
		if prevents && node.GetDirective(dtype) != nil {
			return "directive"
		}
	}
	directives := node.Directives()
	for index := range directives {
		prevents, known := directivePreventsKeyElision[directives[index].Type]
		if !known || prevents {
			return "directive"
		}
	}
	if hasViewTransitionName(node) {
		return "view-transition"
	}
	return ""
}

// hasViewTransitionName checks static and dynamic sources of view transition names.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
//
// Returns bool which reports whether node declares view-transition-name in its static
// attributes, inline style, style directive, or dynamic bindings.
func hasViewTransitionName(node *ast_domain.TemplateNode) bool {
	if staticAttrsDeclareViewTransition(node.Attributes) {
		return true
	}
	if styleDir := node.GetDirective(ast_domain.DirectiveStyle); styleDir != nil &&
		styleExprMayDeclareViewTransition(styleDir.Expression, 0) {
		return true
	}
	return dynamicAttrsDeclareViewTransition(node.DynamicAttributes()) ||
		bindsDeclareViewTransition(node.Binds())
}

// staticAttrsDeclareViewTransition checks static attributes for view-transition-name or
// an inline style mentioning it.
//
// Takes attrs ([]ast_domain.HTMLAttribute) which contains the attributes to inspect.
//
// Returns bool which reports whether a static attribute sets a view transition name.
func staticAttrsDeclareViewTransition(attrs []ast_domain.HTMLAttribute) bool {
	for index := range attrs {
		attr := &attrs[index]
		if strings.EqualFold(attr.Name, attrNameViewTransitionName) {
			return true
		}
		if strings.EqualFold(attr.Name, attrNameStyle) && containsViewTransitionName(attr.Value) {
			return true
		}
	}
	return false
}

// dynamicAttrsDeclareViewTransition checks :attr bindings for view-transition-name or a
// dynamic :style expression that may set it.
//
// Takes attrs ([]ast_domain.DynamicAttribute) which contains the attributes to inspect.
//
// Returns bool which reports whether a dynamic attribute may set a view transition name.
func dynamicAttrsDeclareViewTransition(attrs []ast_domain.DynamicAttribute) bool {
	for index := range attrs {
		if dynamicAttrEntryDeclaresViewTransition(attrs[index].Name, attrs[index].Expression) {
			return true
		}
	}
	return false
}

// bindsDeclareViewTransition checks named p-bind:attr bindings for view-transition-name
// or a dynamic style expression that may set it.
//
// Takes binds (map[string]*ast_domain.Directive) which maps attribute names to binding
// directives.
//
// Returns bool which reports whether a bound attribute may set a view transition name.
func bindsDeclareViewTransition(binds map[string]*ast_domain.Directive) bool {
	for name, bindDir := range binds {
		if bindDir != nil && dynamicAttrEntryDeclaresViewTransition(name, bindDir.Expression) {
			return true
		}
	}
	return false
}

// dynamicAttrEntryDeclaresViewTransition checks one dynamic attribute name/expression
// pair.
//
// Takes name (string) which names the attribute to inspect.
// Takes expr (ast_domain.Expression) which supplies the expression to inspect.
//
// Returns bool which reports whether the attribute may set a view transition name.
func dynamicAttrEntryDeclaresViewTransition(name string, expr ast_domain.Expression) bool {
	if strings.EqualFold(name, attrNameViewTransitionName) {
		return true
	}
	return strings.EqualFold(name, attrNameStyle) && styleExprMayDeclareViewTransition(expr, 0)
}

// containsViewTransitionName searches style text for a view transition name.
//
// Takes value (string) which supplies the input value.
//
// Returns bool which reports whether value mentions view-transition-name in kebab-case or
// camelCase.
func containsViewTransitionName(value string) bool {
	lower := strings.ToLower(value)
	return strings.Contains(lower, attrNameViewTransitionName) ||
		strings.Contains(lower, attrNameViewTransitionNameCamel)
}

// styleExprMayDeclareViewTransition checks whether a style expression may set a
// transition name.
//
// Takes expr (ast_domain.Expression) which supplies the expression to inspect.
// Takes depth (int) which records the current nesting depth.
//
// Returns bool which is true for matching declarations, opaque expressions and
// expressions beyond the depth limit.
func styleExprMayDeclareViewTransition(expr ast_domain.Expression, depth int) bool {
	if expr == nil {
		return false
	}
	if depth > ast_domain.MaxCloneDepth {
		return true
	}
	switch typed := expr.(type) {
	case *ast_domain.StringLiteral:
		return containsViewTransitionName(typed.Value)
	case *ast_domain.ObjectLiteral:
		return objectLiteralDeclaresViewTransition(typed)
	case *midend_dto.StaticMerge:
		return containsViewTransitionName(typed.Static) ||
			styleExprMayDeclareViewTransition(typed.Dynamic, depth+1)
	case *midend_dto.StyleDeclarations:
		return styleDeclarationsContainViewTransition(typed)
	default:
		return true
	}
}

// objectLiteralDeclaresViewTransition checks the property names of a style object.
//
// Takes object (*ast_domain.ObjectLiteral) which supplies the object literal to inspect.
//
// Returns bool which reports whether any property key in object names
// view-transition-name.
func objectLiteralDeclaresViewTransition(object *ast_domain.ObjectLiteral) bool {
	for key := range object.Pairs {
		if containsViewTransitionName(key) {
			return true
		}
	}
	return false
}

// styleDeclarationsContainViewTransition checks the property names in folded style
// declarations.
//
// Takes decls (*midend_dto.StyleDeclarations) which contains the folded style
// declarations.
//
// Returns bool which reports whether any folded style declaration property names
// view-transition-name.
func styleDeclarationsContainViewTransition(decls *midend_dto.StyleDeclarations) bool {
	for index := range decls.Declarations {
		if containsViewTransitionName(decls.Declarations[index].Property) {
			return true
		}
	}
	return false
}

// isClientBoundElement checks whether the client runtime needs to identify an element.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
//
// Returns bool which reports whether node carries client bindings, events, refs, piko:a
// navigation hooks, sync partial mode, or pk-no-refresh markers.
func isClientBoundElement(node *ast_domain.TemplateNode) bool {
	if node == nil {
		return false
	}
	if node.TagName == ast_domain.TagPikoA || nodeHasRefOrEvents(node) || node.GetDirective(ast_domain.DirectiveModel) != nil {
		return true
	}
	if node.Binds()[""] != nil {
		return true
	}
	for index := range node.Attributes {
		attr := &node.Attributes[index]
		if attr.Name == ast_domain.TagPikoA ||
			strings.HasPrefix(attr.Name, attrPrefixPModal) ||
			strings.HasPrefix(attr.Name, attrPrefixPKNoRefresh) ||
			(attr.Name == attrPartialMode && attr.Value == partialModeSyncValue) {
			return true
		}
	}
	return false
}

// isCustomElementNode checks for a hyphenated element tag.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
//
// Returns bool which reports whether node is an element whose tag name contains a hyphen.
func isCustomElementNode(node *ast_domain.TemplateNode) bool {
	return node != nil && node.NodeType == ast_domain.NodeElement && strings.ContainsRune(node.TagName, '-')
}

// isStatefulOrFocusableWithoutStableID checks whether browser state needs a hydration
// key.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
//
// Returns bool which reports whether node is stateful or focusable and lacks a stable ID.
func isStatefulOrFocusableWithoutStableID(node *ast_domain.TemplateNode) bool {
	if node == nil || node.NodeType != ast_domain.NodeElement {
		return false
	}
	if hasStaticStableID(node) {
		return false
	}
	if statefulFocusableTags[strings.ToLower(node.TagName)] {
		return true
	}
	for index := range node.Attributes {
		name := node.Attributes[index].Name
		if strings.EqualFold(name, attrNameContentEditable) || strings.EqualFold(name, attrNameTabIndex) {
			return true
		}
	}
	for _, binding := range node.DynamicAttributes() {
		name := binding.Name
		if strings.EqualFold(name, attrNameContentEditable) || strings.EqualFold(name, attrNameTabIndex) {
			return true
		}
	}
	return false
}

// hasStaticStableID checks for an explicit stable identity.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
//
// Returns bool which reports whether node carries a non-empty static id or
// data-stable-id.
func hasStaticStableID(node *ast_domain.TemplateNode) bool {
	for index := range node.Attributes {
		attr := &node.Attributes[index]
		if (strings.EqualFold(attr.Name, attrNameID) || strings.EqualFold(attr.Name, attrNameDataStableID)) && attr.Value != "" {
			return true
		}
	}
	return false
}

// hasHydrationKey checks for a key on the node or its directives.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
//
// Returns bool which reports whether node carries any structural, effective or authored
// p-key.
func hasHydrationKey(node *ast_domain.TemplateNode) bool {
	return analysis.EffectiveKeyExpression(node) != nil || node.GetDirective(ast_domain.DirectiveKey) != nil
}

// countKeyElisionRecursive bounds copies allocated by key elision under node.
//
// Takes bounds (*SlabBounds) which accumulates upper bounds on copy-on-write storage.
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes depth (int) which records the current nesting depth.
//
// Returns bool which reports whether the subtree may require a copy.
// Returns error which is non-nil when nesting exceeds ast_domain.MaxCloneDepth.
func countKeyElisionRecursive(bounds *SlabBounds, node *ast_domain.TemplateNode, depth int) (bool, error) {
	if node == nil {
		return false, nil
	}
	if depth > ast_domain.MaxCloneDepth {
		return false, fmt.Errorf("counting key elision %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	changed := false
	for _, child := range node.Children {
		childChanged, err := countKeyElisionRecursive(bounds, child, depth+1)
		if err != nil {
			return false, err
		}
		if childChanged {
			changed = true
		}
	}
	if hasHydrationKey(node) {
		changed = true
		if node.GoAnnotations != nil && node.GoAnnotations.EffectiveKeyExpression != nil {
			bounds.Annotations++
		}
	}
	if changed {
		bounds.Nodes++
		bounds.Children += len(node.Children)
	}
	return changed, nil
}
