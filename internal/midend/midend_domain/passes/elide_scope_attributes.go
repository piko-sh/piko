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
	"html"
	"slices"
	"strings"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_dto"
)

const (
	// scopeAttrSeparator separates multiple scope tokens in a partial attribute.
	scopeAttrSeparator = " "

	// attrPartialMode marks a partial's synchronisation mode on its root element.
	attrPartialMode = "partial_mode"

	// attrPartialProps holds query-bound props for public partials.
	attrPartialProps = "partial_props"

	// attrSlot marks a slotted element placed into a named slot.
	attrSlot = "slot"

	// attrID is the HTML id attribute name.
	attrID = "id"

	// attrValue is the HTML value attribute name written by p-model.
	attrValue = "value"

	// attrChecked is the HTML checked attribute name written by p-model.
	attrChecked = "checked"

	// attrPModel is the p-model attribute name.
	attrPModel = "p-model"

	// attrSrcset is the srcset attribute name written for responsive piko:img nodes.
	attrSrcset = "srcset"

	// attrPrefixPOn prefixes serialised p-on event attributes.
	attrPrefixPOn = "p-on:"

	// attrPrefixPEvent prefixes serialised p-event custom event attributes.
	attrPrefixPEvent = "p-event:"

	// attrPrefixPTimeline prefixes serialised p-timeline attributes.
	attrPrefixPTimeline = "p-timeline:"

	// remarkCodeElidedScope is emitted when a partial attribute is removed.
	remarkCodeElidedScope = "elided-scope-attr"

	// remarkCodeTrimmedScope is emitted when a partial attribute is trimmed.
	remarkCodeTrimmedScope = "trimmed-scope-attr"

	// remarkCodeSelectorUnreachable is emitted when a styled scope token is elided because
	// no selector in its stylesheet can match the element.
	remarkCodeSelectorUnreachable = "scope-elided-selector-unreachable"
)

// scopeReachability describes whether a scope token is reachable by scoped CSS on a node.
type scopeReachability uint8

const (
	// scopeUnreachable indicates the scope has no styling rules.
	scopeUnreachable scopeReachability = iota

	// scopeSelectorUnreachable indicates the scope is styled but none of its selectors can
	// match the node.
	scopeSelectorUnreachable

	// scopeReachable indicates the node may match a scoped CSS rule for this scope.
	scopeReachable
)

// directiveAttrMapping maps a single-instance directive type to the HTML attribute names
// it can emit on the rendered element.
type directiveAttrMapping struct {
	// attrNames lists the lowercased HTML attribute names emitted by kind.
	attrNames []string

	// kind is the directive type checked on the node.
	kind ast_domain.DirectiveType
}

// ElideScopeOptions configures scope attribute elision.
type ElideScopeOptions struct {
	// MainScopeID is the main component's canonical hashed scope identifier.
	MainScopeID string

	// ScopedCSS lists styled component scope IDs and their conservative selector
	// reachability filters.
	ScopedCSS annotator_dto.ScopedCSSSummary

	// ClientRuntimeActive reports whether the project uses the Piko client runtime.
	ClientRuntimeActive bool
}

// scopeElisionWalk holds mutable state for one scope elision pass.
type scopeElisionWalk struct {
	// alloc supplies copy-on-write storage for rewritten nodes and slices.
	alloc NodeAllocator

	// remarks collects optional compiler remarks.
	remarks *midend_dto.RemarkSink

	// options holds the immutable scope elision configuration.
	options ElideScopeOptions

	// elided counts nodes whose partial attribute was removed or trimmed.
	elided int

	// kept counts nodes that retained at least one partial scope token.
	kept int
}

var (
	// directiveAttrMappings lists the HTML attributes emitted by single-instance directives.
	directiveAttrMappings = [...]directiveAttrMapping{
		{kind: ast_domain.DirectiveClass, attrNames: []string{analysis.AttributeNameClass}},
		{kind: ast_domain.DirectiveShow, attrNames: []string{analysis.AttributeNameStyle}},
		{kind: ast_domain.DirectiveStyle, attrNames: []string{analysis.AttributeNameStyle}},
		{kind: ast_domain.DirectiveModel, attrNames: []string{attrValue, attrChecked, attrPModel}},
		{kind: ast_domain.DirectiveRef, attrNames: []string{analysis.RefAttributeName}},
		{kind: ast_domain.DirectiveSlot, attrNames: []string{attrSlot}},
		{kind: ast_domain.DirectiveKey, attrNames: []string{analysis.AttributeNameKey}},
	}
)

// walkSiblings processes one sibling slice, tracking the first non-[slot] child anchor
// when the parent is a reloadable partial root carrying styled parent scopes.
//
// Takes nodes ([]*ast_domain.TemplateNode) which contains the siblings in document order.
// Takes parentOwner (string) which identifies the enclosing element's scope.
// Takes anchorParentScopes ([]string) which lists the parent scopes required on a reload
// anchor.
// Takes depth (int) which records the current nesting depth.
//
// Returns []*ast_domain.TemplateNode which contains the rewritten siblings, or is nil
// when unchanged.
// Returns error which is non-nil when nesting exceeds ast_domain.MaxCloneDepth.
func (walk *scopeElisionWalk) walkSiblings(
	nodes []*ast_domain.TemplateNode,
	parentOwner string,
	anchorParentScopes []string,
	depth int,
) ([]*ast_domain.TemplateNode, error) {
	if depth > ast_domain.MaxCloneDepth {
		return nil, fmt.Errorf("eliding scope attributes %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	var rewritten []*ast_domain.TemplateNode
	anchorAssigned := false

	for index, original := range nodes {
		if original == nil {
			continue
		}
		nodeAnchorScopes := selectReloadAnchorScopes(original, anchorParentScopes, &anchorAssigned)

		updated, err := walk.rewriteNode(original, parentOwner, nodeAnchorScopes, depth)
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

// rewriteNode trims or removes the partial attribute on node and recurses into its
// children.
//
// A scope token is kept when the client runtime needs it or when scoped CSS may match the
// node. These tokens always stay:
//   - the own scope of a partial root
//   - a styled parent scope on a partial root or its reload anchor
//
// With an active client runtime these tokens stay as well:
//   - the own scope of a top-level element
//   - the own scope of an element whose scope differs from its parent's
//   - the own scope of an element with refs or events
//   - every scope of an element with events and several scopes
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes parentOwner (string) which identifies the enclosing element's scope.
// Takes anchorParentScopes ([]string) which lists the parent scopes required on a reload
// anchor.
// Takes depth (int) which records the current nesting depth.
//
// Returns *ast_domain.TemplateNode which is the original node when unchanged or a
// rewritten copy.
// Returns error which is non-nil when nesting exceeds ast_domain.MaxCloneDepth.
func (walk *scopeElisionWalk) rewriteNode(
	node *ast_domain.TemplateNode,
	parentOwner string,
	anchorParentScopes []string,
	depth int,
) (*ast_domain.TemplateNode, error) {
	partialAttrIndex, partialValue := findAttribute(node.Attributes, analysis.PartialAttributeName)
	tokens := splitScopeTokens(partialValue)
	currentOwner := nodeOwnerScope(node, tokens)

	childAnchorScopes := reloadAnchorParentScopes(node, tokens, walk.options.ScopedCSS)

	var freshChildren []*ast_domain.TemplateNode
	if len(node.Children) > 0 {
		childOwner := currentOwner
		if childOwner == "" {
			childOwner = parentOwner
		}
		var err error
		freshChildren, err = walk.walkSiblings(node.Children, childOwner, childAnchorScopes, depth+1)
		if err != nil {
			return nil, err
		}
	}

	if partialAttrIndex < 0 {
		if freshChildren == nil {
			return node, nil
		}
		copied := walk.alloc.Node(node)
		copied.Children = freshChildren
		return copied, nil
	}

	keptValue, selectorElided := walk.filterScopeTokens(node, tokens, parentOwner, anchorParentScopes, depth)
	if keptValue != "" {
		walk.kept++
	}
	if keptValue == partialValue {
		if freshChildren == nil {
			return node, nil
		}
		copied := walk.alloc.Node(node)
		copied.Children = freshChildren
		return copied, nil
	}

	walk.elided++
	copied := walk.alloc.Node(node)
	if freshChildren != nil {
		copied.Children = freshChildren
	}
	copied.Attributes = replaceOrRemoveAttribute(walk.alloc, node.Attributes, partialAttrIndex, keptValue)
	walk.recordRemark(node, partialValue, keptValue, selectorElided)
	return copied, nil
}

// filterScopeTokens selects the scope tokens required by the client or scoped CSS.
// Slotted events retain every scope so lookup can reach child and parent handlers.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes tokens ([]string) which contains the scope tokens in attribute order.
// Takes parentOwner (string) which identifies the enclosing element's scope.
// Takes anchorParentScopes ([]string) which lists the parent scopes required on a reload
// anchor.
// Takes depth (int) which records the current nesting depth.
//
// Returns string which contains the retained scope tokens in order.
// Returns bool which reports whether selector matching ruled out a styled scope.
func (walk *scopeElisionWalk) filterScopeTokens(
	node *ast_domain.TemplateNode,
	tokens []string,
	parentOwner string,
	anchorParentScopes []string,
	depth int,
) (string, bool) {
	if len(tokens) == 0 {
		return "", false
	}
	ownerScope := nodeOwnerScope(node, tokens)

	if walk.options.ClientRuntimeActive && len(tokens) > 1 && nodeHasClientEvents(node) {
		return strings.Join(tokens, scopeAttrSeparator), false
	}

	isPartialRoot := isPartialRootElement(node)
	kept := make([]string, 0, len(tokens))
	selectorElided := false

	for _, token := range tokens {
		if token == ownerScope {
			if walk.keepSelfByInvariant(node, ownerScope, parentOwner, depth, isPartialRoot) {
				kept = append(kept, token)
				continue
			}
		} else if walk.keepParentByInvariant(token, anchorParentScopes, isPartialRoot) {
			kept = append(kept, token)
			continue
		}
		kept, selectorElided = walk.appendIfReachable(node, token, kept, selectorElided)
	}
	if len(kept) == 0 {
		return "", selectorElided
	}
	return strings.Join(kept, scopeAttrSeparator), selectorElided
}

// keepSelfByInvariant checks whether the client needs the element's own scope.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes selfScope (string) which identifies the element's own scope.
// Takes parentOwner (string) which identifies the enclosing element's scope.
// Takes depth (int) which records the current nesting depth.
// Takes isPartialRoot (bool) which reports whether the element starts a partial.
//
// Returns bool which reports whether the partial root, scope boundary or binding needs
// its owner token.
func (walk *scopeElisionWalk) keepSelfByInvariant(
	node *ast_domain.TemplateNode,
	selfScope string,
	parentOwner string,
	depth int,
	isPartialRoot bool,
) bool {
	if isPartialRoot {
		return true
	}
	if !walk.options.ClientRuntimeActive {
		return false
	}
	return depth == 0 || (parentOwner != "" && selfScope != parentOwner) || nodeHasRefOrEvents(node)
}

// keepParentByInvariant checks whether inherited scope must survive CSS filtering.
//
// Takes token (string) which names the parent scope to check.
// Takes anchorParentScopes ([]string) which lists the parent scopes required on a reload
// anchor.
// Takes isPartialRoot (bool) which reports whether the element starts a partial.
//
// Returns bool which reports whether an anchor or styled partial root needs the parent
// token.
func (walk *scopeElisionWalk) keepParentByInvariant(
	token string,
	anchorParentScopes []string,
	isPartialRoot bool,
) bool {
	if slices.Contains(anchorParentScopes, token) {
		return true
	}
	return isPartialRoot && walk.options.ScopedCSS.HasStyledScope(token)
}

// appendIfReachable retains a scope when its CSS may apply to the node.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes scopeID (string) which identifies the component scope.
// Takes kept ([]string) which contains the tokens retained so far.
// Takes selectorElided (bool) which records whether selector matching has already ruled out
// a styled scope.
//
// Returns []string which contains the retained tokens.
// Returns bool which reports whether selector matching ruled out any styled scope so far.
func (walk *scopeElisionWalk) appendIfReachable(
	node *ast_domain.TemplateNode,
	scopeID string,
	kept []string,
	selectorElided bool,
) ([]string, bool) {
	switch walk.scopeReachableForCSS(node, scopeID) {
	case scopeReachable:
		return append(kept, scopeID), selectorElided
	case scopeSelectorUnreachable:
		return kept, true
	default:
		return kept, selectorElided
	}
}

// scopeReachableForCSS classifies a scope using its selector filter and styling metadata.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes scopeID (string) which identifies the component scope.
//
// Returns scopeReachability which distinguishes reachable scopes, unstyled scopes and
// selector mismatches.
func (walk *scopeElisionWalk) scopeReachableForCSS(node *ast_domain.TemplateNode, scopeID string) scopeReachability {
	filter, hasFilter := walk.options.ScopedCSS.FilterFor(scopeID)
	if !hasFilter {
		if walk.options.ScopedCSS.HasStyledScope(scopeID) {
			return scopeReachable
		}
		return scopeUnreachable
	}
	if filter.MatchAll || elementMayMatchScopeFilter(node, filter) {
		return scopeReachable
	}
	if walk.options.ScopedCSS.HasStyledScope(scopeID) {
		return scopeSelectorUnreachable
	}
	return scopeUnreachable
}

// recordRemark emits an opt-in remark when a node's partial attribute is removed or
// trimmed.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes before (string) which contains the original scope tokens.
// Takes after (string) which contains the remaining scope tokens.
// Takes selectorElided (bool) which records whether selector matching has already ruled out
// a styled scope.
func (walk *scopeElisionWalk) recordRemark(node *ast_domain.TemplateNode, before, after string, selectorElided bool) {
	if !walk.remarks.Enabled() {
		return
	}
	code := remarkCodeElidedScope
	detail := fmt.Sprintf("elided partial=%q on <%s>", before, node.TagName)
	if after != "" {
		code = remarkCodeTrimmedScope
		detail = fmt.Sprintf("trimmed partial=%q to %q on <%s>", before, after, node.TagName)
	}
	if selectorElided {
		code = remarkCodeSelectorUnreachable
		if after == "" {
			detail = fmt.Sprintf("elided unreachable scoped partial=%q on <%s>", before, node.TagName)
		} else {
			detail = fmt.Sprintf("trimmed unreachable scoped partial=%q to %q on <%s>", before, after, node.TagName)
		}
	}
	addNodeRemark(walk.remarks, midend_dto.PassElideScopeAttributes, midend_dto.RemarkApplied, node, code, detail)
}

// nodeOwnerScope selects the original package alias when it matches a scope token.
//
// Slotted content can inherit another component's scope. When the alias is absent or
// unmatched, the first token determines ownership.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes tokens ([]string) which contains the scope tokens in attribute order.
//
// Returns string which is the owning scope token, or empty when tokens is empty.
func nodeOwnerScope(node *ast_domain.TemplateNode, tokens []string) string {
	if len(tokens) == 0 {
		return ""
	}
	if node != nil && node.GoAnnotations != nil && node.GoAnnotations.OriginalPackageAlias != nil {
		if alias := *node.GoAnnotations.OriginalPackageAlias; alias != "" && slices.Contains(tokens, alias) {
			return alias
		}
	}
	return tokens[0]
}

// CountElideScopeAttributes bounds the copies scope elision allocates under root.
//
// Takes bounds (*SlabBounds) which accumulates copy bounds.
// Takes root (*ast_domain.TemplateNode) which is a root of the template.
//
// Returns error when template nesting exceeds ast_domain.MaxCloneDepth.
func CountElideScopeAttributes(bounds *SlabBounds, root *ast_domain.TemplateNode) error {
	_, err := countScopeElisionRecursive(bounds, root, 0)
	return err
}

// ElideScopeAttributes removes scope tokens that client behaviour and scoped CSS do not
// need.
//
// Partial roots retain their own scope and styled parent scopes. With the client runtime
// active, top-level elements, scope boundaries, refs and slotted handlers keep the tokens
// needed for lookup. Reload anchors retain styled parent scopes. A styled scope stays
// when its selector may match or no selector filter is available.
//
// Takes template (*ast_domain.TemplateAST) which owns a private root slice.
// Takes alloc (NodeAllocator) which supplies copy-on-write storage.
// Takes options (ElideScopeOptions) which supplies ScopedCSS and client runtime state.
// Takes remarks (*midend_dto.RemarkSink) which collects optional remarks.
//
// Returns PassOutcome which counts elided/trimmed nodes and records nodes retaining a
// partial attribute.
// Returns error when template nesting exceeds ast_domain.MaxCloneDepth.
func ElideScopeAttributes(
	template *ast_domain.TemplateAST,
	alloc NodeAllocator,
	options ElideScopeOptions,
	remarks *midend_dto.RemarkSink,
) (PassOutcome, error) {
	if template == nil || len(template.RootNodes) == 0 {
		return PassOutcome{Rewrites: 0, Refused: 0, Changed: false}, nil
	}
	walk := &scopeElisionWalk{
		alloc:   alloc,
		remarks: remarks,
		options: options,
		elided:  0,
		kept:    0,
	}
	rewritten, err := walk.walkSiblings(template.RootNodes, "", nil, 0)
	if err != nil {
		return PassOutcome{Rewrites: 0, Refused: 0, Changed: false}, err
	}
	if rewritten != nil {
		copy(template.RootNodes, rewritten)
	}
	return PassOutcome{
		Rewrites: walk.elided,
		Refused:  walk.kept,
		Changed:  rewritten != nil,
	}, nil
}

// elementMayMatchScopeFilter conservatively reports whether node can match any guard in
// filter. A false result guarantees no scoped CSS rule represented by filter can match
// node at render time.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes filter (annotator_dto.ScopeSelectorFilter) which describes the scope's selector
// constraints.
//
// Returns bool which reports whether a selector guard may match node.
func elementMayMatchScopeFilter(node *ast_domain.TemplateNode, filter annotator_dto.ScopeSelectorFilter) bool {
	if node == nil || node.NodeType != ast_domain.NodeElement {
		return false
	}
	if len(filter.Tags) == 0 && len(filter.Classes) == 0 && len(filter.IDs) == 0 && len(filter.AttrNames) == 0 {
		return false
	}
	if nodeHasOpaqueRenderSurface(node, filter) {
		return true
	}
	if len(filter.Tags) > 0 && elementMatchesTagFilter(node, filter.Tags) {
		return true
	}
	if len(filter.Classes) > 0 && elementMatchesClassFilter(node, filter.Classes) {
		return true
	}
	if len(filter.IDs) > 0 && elementMatchesIDFilter(node, filter.IDs) {
		return true
	}
	if len(filter.AttrNames) > 0 && elementMatchesAttrNameFilter(node, filter.AttrNames) {
		return true
	}
	return false
}

// nodeHasOpaqueRenderSurface checks for render-time markup the selector filter cannot
// rule out.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes filter (annotator_dto.ScopeSelectorFilter) which describes the scope's selector
// constraints.
//
// Returns bool which reports whether unknown tags or attributes could match the filter.
func nodeHasOpaqueRenderSurface(node *ast_domain.TemplateNode, filter annotator_dto.ScopeSelectorFilter) bool {
	tagName := strings.ToLower(node.TagName)
	if tagName == ast_domain.TagPikoCaptcha {
		return true
	}
	hasAttrLikeGuards := len(filter.Classes) > 0 || len(filter.IDs) > 0 || len(filter.AttrNames) > 0
	if !hasAttrLikeGuards {
		return false
	}
	if tagName == ast_domain.TagPikoSVG {
		return true
	}
	_, hasSpreadBind := node.Binds()[""]
	return hasSpreadBind
}

// elementMatchesTagFilter checks the tag names the node can render.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes tags ([]string) which lists the tag names in the selector filter.
//
// Returns bool which reports whether node's rendered HTML tag name can match any
// lowercased sorted tag name in tags.
func elementMatchesTagFilter(node *ast_domain.TemplateNode, tags []string) bool {
	tagName := strings.ToLower(node.TagName)
	switch tagName {
	case analysis.PikoElementTagName, ast_domain.TagPikoCaptcha:
		return true
	case ast_domain.TagPikoA:
		tagName = "a"
	case ast_domain.TagPikoImg:
		_, imgFound := slices.BinarySearch(tags, "img")
		_, picFound := slices.BinarySearch(tags, "picture")
		return imgFound || picFound
	case ast_domain.TagPikoSVG:
		tagName = "svg"
	case ast_domain.TagPikoVideo:
		tagName = "video"
	case ast_domain.TagPikoPicture:
		tagName = "picture"
	}
	_, found := slices.BinarySearch(tags, tagName)
	return found
}

// elementMatchesClassFilter checks static and dynamic classes against the selector
// filter.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes classes ([]string) which lists the class names in the selector filter.
//
// Returns bool which reports whether node has a dynamic class binding or any static CSS
// class token present in the sorted classes slice.
func elementMatchesClassFilter(node *ast_domain.TemplateNode, classes []string) bool {
	if nodeHasDynamicClass(node) {
		return true
	}
	for index := range node.Attributes {
		if !strings.EqualFold(node.Attributes[index].Name, analysis.AttributeNameClass) {
			continue
		}
		rawValue := unescapeStaticAttrValue(node.Attributes[index].Value)
		for className := range strings.FieldsSeq(rawValue) {
			if _, found := slices.BinarySearch(classes, className); found {
				return true
			}
		}
	}
	return false
}

// elementMatchesIDFilter checks static and dynamic IDs against the selector filter.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes ids ([]string) which lists the IDs in the selector filter.
//
// Returns bool which reports whether node has a dynamic id binding or a static id
// attribute value present in the sorted ids slice.
func elementMatchesIDFilter(node *ast_domain.TemplateNode, ids []string) bool {
	if nodeHasDynamicAttributeName(node, attrID) {
		return true
	}
	for index := range node.Attributes {
		if !strings.EqualFold(node.Attributes[index].Name, attrID) {
			continue
		}
		rawValue := unescapeStaticAttrValue(node.Attributes[index].Value)
		if _, found := slices.BinarySearch(ids, rawValue); found {
			return true
		}
	}
	return false
}

// unescapeStaticAttrValue decodes HTML entities when present so materialised static
// attributes compare cleanly against unescaped CSS selector tokens.
//
// Takes value (string) which supplies the input value.
//
// Returns string which contains the decoded attribute value.
func unescapeStaticAttrValue(value string) string {
	if !strings.ContainsRune(value, '&') {
		return value
	}
	return html.UnescapeString(value)
}

// elementMatchesAttrNameFilter checks which attribute names the node can render.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes attrNames ([]string) which lists sorted lowercase attribute names from the
// selector filter.
//
// Returns bool which reports whether any static, dynamic, bound, writer, or
// directive-emitted attribute on node matches a lowercased sorted name in attrNames.
func elementMatchesAttrNameFilter(node *ast_domain.TemplateNode, attrNames []string) bool {
	for index := range node.Attributes {
		if containsSortedLower(attrNames, node.Attributes[index].Name) {
			return true
		}
	}
	dynamicAttrs := node.DynamicAttributes()
	for index := range dynamicAttrs {
		if containsSortedLower(attrNames, dynamicAttrs[index].Name) {
			return true
		}
	}
	for name := range node.Binds() {
		if name == "" || containsSortedLower(attrNames, name) {
			return true
		}
	}
	for _, writer := range node.AttributeWriters {
		if writer != nil && containsSortedLower(attrNames, writer.Name) {
			return true
		}
	}
	return elementMatchesDirectiveAttrs(node, attrNames) || elementMatchesMetadataAttrs(node, attrNames)
}

// elementMatchesDirectiveAttrs checks attributes emitted by directives against the
// filter.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes attrNames ([]string) which lists sorted lowercase attribute names from the
// selector filter.
//
// Returns bool which reports whether any directive on node emits an HTML attribute whose
// lowercased name appears in attrNames.
func elementMatchesDirectiveAttrs(node *ast_domain.TemplateNode, attrNames []string) bool {
	if analysis.EffectiveKeyExpression(node) != nil && containsSortedLower(attrNames, analysis.AttributeNameKey) {
		return true
	}
	for index := range directiveAttrMappings {
		mapping := &directiveAttrMappings[index]
		if node.GetDirective(mapping.kind) != nil && anyAttrInFilter(mapping.attrNames, attrNames) {
			return true
		}
	}
	if eventMapMatchesAttrFilter(node.OnEvents(), attrPrefixPOn, attrNames) ||
		eventMapMatchesAttrFilter(node.CustomEvents(), attrPrefixPEvent, attrNames) {
		return true
	}
	for arg := range node.TimelineDirectives() {
		if containsSortedLower(attrNames, attrPrefixPTimeline+arg) {
			return true
		}
	}
	return rawDirectivesMatchAttrFilter(node.Directives(), attrNames)
}

// anyAttrInFilter looks up candidate attribute names in the selector filter.
//
// Takes candidates ([]string) which lists possible attribute names.
// Takes attrNames ([]string) which lists sorted lowercase attribute names from the
// selector filter.
//
// Returns bool which reports whether any candidate attribute name exists in the sorted
// lowercased attrNames slice.
func anyAttrInFilter(candidates, attrNames []string) bool {
	for _, candidate := range candidates {
		if containsSortedLower(attrNames, candidate) {
			return true
		}
	}
	return false
}

// elementMatchesMetadataAttrs checks generated metadata against the attribute filter.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes attrNames ([]string) which lists sorted lowercase attribute names from the
// selector filter.
//
// Returns bool which reports whether generated metadata attributes on node match any
// lowercased sorted attribute name in attrNames.
func elementMatchesMetadataAttrs(node *ast_domain.TemplateNode, attrNames []string) bool {
	if strings.EqualFold(node.TagName, ast_domain.TagPikoA) &&
		containsSortedLower(attrNames, ast_domain.TagPikoA) {
		return true
	}
	if node.GoAnnotations == nil {
		return false
	}
	if node.GoAnnotations.PartialInfo != nil &&
		(containsSortedLower(attrNames, analysis.PartialNameAttributeName) ||
			containsSortedLower(attrNames, analysis.PartialSourceAttributeName) ||
			containsSortedLower(attrNames, attrPartialProps)) {
		return true
	}
	if strings.EqualFold(node.TagName, ast_domain.TagPikoImg) &&
		len(node.GoAnnotations.Srcset) > 0 &&
		containsSortedLower(attrNames, attrSrcset) {
		return true
	}
	return false
}

// eventMapMatchesAttrFilter checks attribute names emitted by event handlers.
//
// Takes events (map[string][]ast_domain.Directive) which maps event names to their
// handlers.
// Takes prefix (string) which supplies the event attribute name prefix.
// Takes attrNames ([]string) which lists sorted lowercase attribute names from the
// selector filter.
//
// Returns bool which reports whether any serialised event attribute produced from events
// matches a lowercased sorted attribute name in attrNames.
func eventMapMatchesAttrFilter(
	events map[string][]ast_domain.Directive,
	prefix string,
	attrNames []string,
) bool {
	for eventName, handlers := range events {
		if containsSortedLower(attrNames, prefix+eventName) {
			return true
		}
		for index := range handlers {
			fullName := analysis.BuildEventAttributeName(prefix, eventName, handlers[index].EventModifiers)
			if containsSortedLower(attrNames, fullName) {
				return true
			}
		}
	}
	return false
}

// rawDirectivesMatchAttrFilter checks unslotted directives against attrNames.
//
// Takes directives ([]ast_domain.Directive) which contains the directives to inspect.
// Takes attrNames ([]string) which lists sorted lowercase attribute names from the
// selector filter.
//
// Returns bool which reports whether a directive can emit an attribute named in the
// filter.
func rawDirectivesMatchAttrFilter(directives []ast_domain.Directive, attrNames []string) bool {
	for index := range directives {
		directive := &directives[index]
		baseName := ast_domain.DirectiveTypeToName[directive.Type]
		if baseName == "" {
			continue
		}
		if directive.Arg != "" {
			if containsSortedLower(attrNames, baseName+":"+directive.Arg) {
				return true
			}
			continue
		}
		if containsSortedLower(attrNames, baseName) {
			return true
		}
	}
	return false
}

// nodeHasDynamicClass checks for runtime class writers.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
//
// Returns bool which reports whether node carries any dynamic class binding.
func nodeHasDynamicClass(node *ast_domain.TemplateNode) bool {
	if node.GetDirective(ast_domain.DirectiveClass) != nil {
		return true
	}
	return nodeHasDynamicAttributeName(node, analysis.AttributeNameClass)
}

// nodeHasDynamicAttributeName checks runtime writers for a named attribute.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes targetName (string) which names the attribute to find.
//
// Returns bool which reports whether node carries a dynamic attribute, p-bind entry, or
// attribute writer matching targetName (case-insensitively).
func nodeHasDynamicAttributeName(node *ast_domain.TemplateNode, targetName string) bool {
	dynamicAttrs := node.DynamicAttributes()
	for index := range dynamicAttrs {
		if strings.EqualFold(dynamicAttrs[index].Name, targetName) {
			return true
		}
	}
	for name := range node.Binds() {
		if strings.EqualFold(name, targetName) {
			return true
		}
	}
	for _, writer := range node.AttributeWriters {
		if writer != nil && strings.EqualFold(writer.Name, targetName) {
			return true
		}
	}
	return false
}

// containsSortedLower looks up a name without regard to case.
//
// Takes sortedLower ([]string) which contains sorted lowercase names.
// Takes name (string) which names the attribute to inspect.
//
// Returns bool which reports whether the lowercase name matches. Empty names never match.
func containsSortedLower(sortedLower []string, name string) bool {
	if name == "" {
		return false
	}
	_, found := slices.BinarySearch(sortedLower, strings.ToLower(name))
	return found
}

// reloadAnchorParentScopes returns the styled parent scopes of a reloadable partial root
// that must be anchored on its first non-[slot] direct child (Invariant 4).
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes tokens ([]string) which contains the scope tokens in attribute order.
// Takes scopedCSS (annotator_dto.ScopedCSSSummary) which describes the styled scopes and
// selector filters.
//
// Returns []string which lists styled parent scopes to anchor, or is nil when none apply.
func reloadAnchorParentScopes(
	node *ast_domain.TemplateNode,
	tokens []string,
	scopedCSS annotator_dto.ScopedCSSSummary,
) []string {
	if len(tokens) <= 1 || !isPartialRootElement(node) {
		return nil
	}
	var styledParents []string
	for _, token := range tokens[1:] {
		if scopedCSS.HasStyledScope(token) {
			styledParents = append(styledParents, token)
		}
	}
	return styledParents
}

// isPartialRootElement checks for partial root metadata.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
//
// Returns bool which reports whether node is the root element of a partial invocation.
func isPartialRootElement(node *ast_domain.TemplateNode) bool {
	if node == nil || node.NodeType != ast_domain.NodeElement {
		return false
	}
	if node.GoAnnotations != nil && node.GoAnnotations.PartialInfo != nil {
		return true
	}
	for index := range node.Attributes {
		name := node.Attributes[index].Name
		if name == analysis.PartialNameAttributeName ||
			name == analysis.PartialSourceAttributeName ||
			name == attrPartialMode {
			return true
		}
	}
	return false
}

// isEligibleReloadAnchor checks whether a child can carry inherited scopes for reload.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
//
// Returns bool which reports whether node is an element without a slot attribute or
// directive.
func isEligibleReloadAnchor(node *ast_domain.TemplateNode) bool {
	if node == nil || node.NodeType != ast_domain.NodeElement {
		return false
	}
	if node.GetDirective(ast_domain.DirectiveSlot) != nil {
		return false
	}
	index, _ := findAttribute(node.Attributes, attrSlot)
	return index < 0
}

// selectReloadAnchorScopes assigns anchorParentScopes to eligible siblings until the
// first unconditional, non-loop anchor element is reached.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes anchorParentScopes ([]string) which lists the parent scopes required on a reload
// anchor.
// Takes anchorAssigned (*bool) which records whether an unconditional reload anchor has
// been found.
//
// Returns []string which is the supplied parent scope slice when the node can serve as an
// anchor, or nil otherwise.
func selectReloadAnchorScopes(
	node *ast_domain.TemplateNode,
	anchorParentScopes []string,
	anchorAssigned *bool,
) []string {
	if *anchorAssigned || len(anchorParentScopes) == 0 || !isEligibleReloadAnchor(node) {
		return nil
	}
	if isUnconditionalAnchor(node) {
		*anchorAssigned = true
	}
	return anchorParentScopes
}

// isUnconditionalAnchor checks whether a reload anchor always renders.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
//
// Returns bool which reports whether the element has no loop or conditional directive.
func isUnconditionalAnchor(node *ast_domain.TemplateNode) bool {
	if node == nil {
		return false
	}
	return node.GetDirective(ast_domain.DirectiveIf) == nil &&
		node.GetDirective(ast_domain.DirectiveElseIf) == nil &&
		node.GetDirective(ast_domain.DirectiveElse) == nil &&
		node.GetDirective(ast_domain.DirectiveFor) == nil
}

// nodeHasRefOrEvents checks for client references and event handlers.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
//
// Returns bool which reports whether node carries p-ref or client event handlers.
func nodeHasRefOrEvents(node *ast_domain.TemplateNode) bool {
	if node == nil {
		return false
	}
	if analysis.HasRefAttribute(node) || nodeHasClientEvents(node) {
		return true
	}
	index, _ := findAttribute(node.Attributes, analysis.RefAttributeName)
	return index >= 0
}

// nodeHasClientEvents checks for event handlers on a template node.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
//
// Returns bool which reports whether the node carries a client event handler.
func nodeHasClientEvents(node *ast_domain.TemplateNode) bool {
	if node == nil {
		return false
	}
	if len(node.OnEvents()) > 0 || len(node.CustomEvents()) > 0 {
		return true
	}
	for index := range node.Attributes {
		name := node.Attributes[index].Name
		if strings.HasPrefix(name, attrPrefixPOn) || strings.HasPrefix(name, attrPrefixPEvent) {
			return true
		}
	}
	return false
}

// findAttribute returns the index and value of the first attribute named name, or -1.
//
// Takes attrs ([]ast_domain.HTMLAttribute) which contains the attributes to inspect.
// Takes name (string) which names the attribute to inspect.
//
// Returns int which is the first matching index, or -1 when absent.
// Returns string which is the attribute value, or empty when absent.
func findAttribute(attrs []ast_domain.HTMLAttribute, name string) (int, string) {
	for index := range attrs {
		if attrs[index].Name == name {
			return index, attrs[index].Value
		}
	}
	return -1, ""
}

// splitScopeTokens splits a space-separated partial scope attribute into non-empty
// tokens.
//
// Takes value (string) which supplies the input value.
//
// Returns []string which lists the non-empty scope tokens in order.
func splitScopeTokens(value string) []string {
	if value == "" {
		return nil
	}
	return strings.Fields(value)
}

// replaceOrRemoveAttribute returns a freshly allocated attribute slice with attrs[index]
// updated to newValue, or removed when newValue is empty.
//
// Takes alloc (NodeAllocator) which provides copy-on-write storage.
// Takes attrs ([]ast_domain.HTMLAttribute) which contains the attributes to inspect.
// Takes index (int) which identifies the attribute to change.
// Takes newValue (string) which replaces the attribute value or removes the attribute
// when empty.
//
// Returns []ast_domain.HTMLAttribute which contains the updated attributes.
func replaceOrRemoveAttribute(
	alloc NodeAllocator,
	attrs []ast_domain.HTMLAttribute,
	index int,
	newValue string,
) []ast_domain.HTMLAttribute {
	if newValue == "" {
		if len(attrs) <= 1 {
			return nil
		}
		fresh := alloc.AttributeSlice(len(attrs) - 1)
		copy(fresh[:index], attrs[:index])
		copy(fresh[index:], attrs[index+1:])
		return fresh
	}
	fresh := alloc.AttributeSlice(len(attrs))
	copy(fresh, attrs)
	fresh[index].Value = newValue
	return fresh
}

// countScopeElisionRecursive bounds copies allocated by scope elision under node.
//
// Takes bounds (*SlabBounds) which accumulates upper bounds on copy-on-write storage.
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes depth (int) which records the current nesting depth.
//
// Returns bool which reports whether the subtree may require a copy.
// Returns error which is non-nil when nesting exceeds ast_domain.MaxCloneDepth.
func countScopeElisionRecursive(bounds *SlabBounds, node *ast_domain.TemplateNode, depth int) (bool, error) {
	if node == nil {
		return false, nil
	}
	if depth > ast_domain.MaxCloneDepth {
		return false, fmt.Errorf("counting scope elision %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	changed := false
	for _, child := range node.Children {
		childChanged, err := countScopeElisionRecursive(bounds, child, depth+1)
		if err != nil {
			return false, err
		}
		if childChanged {
			changed = true
		}
	}
	if index, _ := findAttribute(node.Attributes, analysis.PartialAttributeName); index >= 0 {
		changed = true
		bounds.Attributes += len(node.Attributes)
	}
	if changed {
		bounds.Nodes++
		bounds.Children += len(node.Children)
	}
	return changed, nil
}
