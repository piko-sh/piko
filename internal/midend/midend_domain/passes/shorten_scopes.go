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

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_dto"
)

// shortenScopesWalk holds mutable state for one scope shortening pass.
type shortenScopesWalk struct {
	// alloc supplies copy-on-write storage for rewritten nodes and slices.
	alloc NodeAllocator

	// scopeTable maps canonical hashed names to short 5-byte tokens, or nil.
	scopeTable *annotator_dto.ScopeTable

	// components supplies fallback EffectiveScopeID lookup when scopeTable is nil.
	components map[string]*annotator_dto.VirtualComponent

	// remarks collects optional compiler remarks.
	remarks *midend_dto.RemarkSink

	// rewritten counts elements whose partial attribute was shortened.
	rewritten int
}

// rewriteNode shortens any partial attribute on node and recurses into its children.
//
// Takes node (*ast_domain.TemplateNode) which supplies the template node to inspect.
// Takes depth (int) which records the current nesting depth.
//
// Returns *ast_domain.TemplateNode which is the original node when unchanged or a
// rewritten copy.
// Returns error which is non-nil when nesting exceeds ast_domain.MaxCloneDepth.
func (walk *shortenScopesWalk) rewriteNode(node *ast_domain.TemplateNode, depth int) (*ast_domain.TemplateNode, error) {
	if node == nil {
		return nil, nil
	}
	if depth > ast_domain.MaxCloneDepth {
		return nil, fmt.Errorf("shortening scopes %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	freshChildren, err := rewriteChildren(walk.alloc, node, depth, walk.rewriteNode)
	if err != nil {
		return nil, err
	}

	partialIndex, partialValue := findAttribute(node.Attributes, analysis.PartialAttributeName)
	shortenedValue := ""
	attrChanged := false
	if partialIndex >= 0 && partialValue != "" {
		shortenedValue, attrChanged = walk.shortenScopeChain(partialValue)
	}

	if !attrChanged && freshChildren == nil {
		return node, nil
	}

	copied := walk.alloc.Node(node)
	if freshChildren != nil {
		copied.Children = freshChildren
	}
	if attrChanged {
		walk.rewritten++
		copied.Attributes = replaceOrRemoveAttribute(walk.alloc, node.Attributes, partialIndex, shortenedValue)
		if walk.remarks.Enabled() {
			addNodeRemark(
				walk.remarks,
				midend_dto.PassShortenScopes,
				midend_dto.RemarkApplied,
				node,
				"shortened-scope",
				fmt.Sprintf("shortened partial=%q to %q", partialValue, shortenedValue),
			)
		}
	}
	return copied, nil
}

// shortenScopeChain rewrites every known scope token in a space-separated scope chain.
//
// Takes chain (string) which contains the space-separated scope tokens.
//
// Returns string which contains the shortened chain, or the original chain when
// unchanged.
// Returns bool which reports whether any token changed.
func (walk *shortenScopesWalk) shortenScopeChain(chain string) (string, bool) {
	tokens := splitScopeTokens(chain)
	if len(tokens) == 0 {
		return chain, false
	}
	changed := false
	for index, token := range tokens {
		shortToken := walk.resolveShortToken(token)
		if shortToken != "" && shortToken != token {
			tokens[index] = shortToken
			changed = true
		}
	}
	if !changed {
		return chain, false
	}
	return strings.Join(tokens, scopeAttrSeparator), true
}

// resolveShortToken maps one canonical hashed scope name to its short scope token.
//
// Takes hashedName (string) which names the original component scope.
//
// Returns string which is the resolved token, or the original name when unknown.
func (walk *shortenScopesWalk) resolveShortToken(hashedName string) string {
	return annotator_dto.ResolveShortScopeToken(hashedName, walk.scopeTable, walk.components)
}

// CountShortenScopes bounds the copies PassShortenScopes allocates under root.
//
// Takes bounds (*SlabBounds) which accumulates copy bounds.
// Takes root (*ast_domain.TemplateNode) which is a root of the template.
//
// Returns error when template nesting exceeds ast_domain.MaxCloneDepth.
func CountShortenScopes(bounds *SlabBounds, root *ast_domain.TemplateNode) error {
	_, err := countScopeElisionRecursive(bounds, root, 0)
	return err
}

// ShortenScopes replaces known scope names in partial attributes with short tokens.
// Component metadata provides a fallback when the scope table has no matching token.
//
// Takes template (*ast_domain.TemplateAST) which owns a private root slice.
// Takes alloc (NodeAllocator) which supplies copy-on-write storage.
// Takes scopeTable (*annotator_dto.ScopeTable) which holds the project scope map.
// Takes components (map[string]*annotator_dto.VirtualComponent) which supplies fallback
// short scope lookups.
// Takes remarks (*midend_dto.RemarkSink) which collects optional remarks.
//
// Returns PassOutcome which summarises rewritten elements.
// Returns error when template nesting exceeds ast_domain.MaxCloneDepth.
func ShortenScopes(
	template *ast_domain.TemplateAST,
	alloc NodeAllocator,
	scopeTable *annotator_dto.ScopeTable,
	components map[string]*annotator_dto.VirtualComponent,
	remarks *midend_dto.RemarkSink,
) (PassOutcome, error) {
	if template == nil || len(template.RootNodes) == 0 {
		return PassOutcome{Rewrites: 0, Refused: 0, Changed: false}, nil
	}
	if scopeTable == nil && len(components) == 0 {
		return PassOutcome{Rewrites: 0, Refused: 0, Changed: false}, nil
	}
	walk := &shortenScopesWalk{
		alloc:      alloc,
		scopeTable: scopeTable,
		components: components,
		remarks:    remarks,
		rewritten:  0,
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
		Rewrites: walk.rewritten,
		Refused:  0,
		Changed:  changed,
	}, nil
}
