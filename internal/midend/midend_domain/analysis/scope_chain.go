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

package analysis

import (
	"fmt"
	"strings"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

const (
	// scopeSeparator joins multiple scope identifiers in a CSS scope chain.
	scopeSeparator = " "
)

// EffectivePartialScopeID computes the CSS scope chain for a node from its parent context
// scope and the main component scope.
//
// Takes node (*ast_domain.TemplateNode) which is the node to inspect.
// Takes parentScopeID (string) which is the scope inherited from the parent.
// Takes mainComponentScope (string) which is the main component's scope ID.
//
// Returns string which is the effective scope chain for node.
func EffectivePartialScopeID(node *ast_domain.TemplateNode, parentScopeID, mainComponentScope string) string {
	if node == nil || node.GoAnnotations == nil || node.GoAnnotations.OriginalPackageAlias == nil {
		return parentScopeID
	}
	nodeScope := *node.GoAnnotations.OriginalPackageAlias

	if nodeScope == mainComponentScope {
		if containsScope(parentScopeID, mainComponentScope) {
			return nodeScope
		}
		if parentScopeID != "" && parentScopeID != nodeScope {
			return parentScopeID + scopeSeparator + nodeScope
		}
		return nodeScope
	}

	if firstScope(parentScopeID) == nodeScope {
		return nodeScope
	}

	if containsScope(parentScopeID, nodeScope) {
		return parentScopeID
	}

	if parentScopeID != "" && parentScopeID != nodeScope {
		return nodeScope + scopeSeparator + parentScopeID
	}
	return nodeScope
}

// ChildContextScopeID computes the CSS scope chain inherited by a node's children.
// Partial invocations prepend the invoked partial's scope so parent CSS can still target
// nested elements.
//
// Takes node (*ast_domain.TemplateNode) which is the parent node.
// Takes scopeID (string) which is the parent's effective scope chain.
// Takes components (map[string]*annotator_dto.VirtualComponent) which maps hashed
// component names to their metadata.
//
// Returns string which is the scope chain passed to the node's children.
func ChildContextScopeID(
	node *ast_domain.TemplateNode,
	scopeID string,
	components map[string]*annotator_dto.VirtualComponent,
) string {
	if node == nil || node.GoAnnotations == nil || node.GoAnnotations.PartialInfo == nil {
		return scopeID
	}
	component := components[node.GoAnnotations.PartialInfo.PartialPackageName]
	if component == nil {
		return scopeID
	}
	childScope := component.HashedName
	if scopeID != "" && scopeID != childScope && !containsScope(scopeID, childScope) {
		return childScope + scopeSeparator + scopeID
	}
	return childScope
}

// firstScope returns the first scope identifier from a space-separated scope chain.
//
// Takes scopeChain (string) which is the space-separated scope chain.
//
// Returns string which is the leading scope, or empty when scopeChain is empty.
func firstScope(scopeChain string) string {
	if scopeChain == "" {
		return ""
	}
	if before, _, found := strings.Cut(scopeChain, scopeSeparator); found {
		return before
	}
	return scopeChain
}

// containsScope reports whether a space-separated scope chain contains scope.
//
// Takes scopeChain (string) which is the space-separated scope chain.
// Takes scope (string) which is the scope identifier to look up.
//
// Returns bool which is true when scope appears as a whole token in scopeChain.
func containsScope(scopeChain, scope string) bool {
	for token := range strings.SplitSeq(scopeChain, scopeSeparator) {
		if token == scope {
			return true
		}
	}
	return false
}

// BuildScopeChains computes the effective scope chain for every node in a template tree
// in one bounded walk.
//
// Takes template (*ast_domain.TemplateAST) which is the template to walk.
// Takes mainComponentScope (string) which is the main component's scope ID.
// Takes components (map[string]*annotator_dto.VirtualComponent) which maps hashed names
// to virtual components.
//
// Returns map[*ast_domain.TemplateNode]string which maps each node to its effective scope
// chain, or nil when template is nil.
// Returns error which is non-nil when template nesting exceeds ast_domain.MaxCloneDepth.
func BuildScopeChains(
	template *ast_domain.TemplateAST,
	mainComponentScope string,
	components map[string]*annotator_dto.VirtualComponent,
) (map[*ast_domain.TemplateNode]string, error) {
	if template == nil {
		return nil, nil
	}
	chains := make(map[*ast_domain.TemplateNode]string)
	for _, root := range template.RootNodes {
		if err := collectScopeChains(root, mainComponentScope, mainComponentScope, components, 0, chains); err != nil {
			return nil, err
		}
	}
	return chains, nil
}

// collectScopeChains records the effective scope of node and recurses into its children.
//
// Takes node (*ast_domain.TemplateNode) which is the current node.
// Takes contextScopeID (string) which is the parent context scope.
// Takes mainComponentScope (string) which is the main component scope.
// Takes components (map[string]*annotator_dto.VirtualComponent) which holds component
// metadata.
// Takes depth (int) which is the current nesting depth.
// Takes chains (map[*ast_domain.TemplateNode]string) which accumulates results.
//
// Returns error which is non-nil when depth exceeds ast_domain.MaxCloneDepth.
func collectScopeChains(
	node *ast_domain.TemplateNode,
	contextScopeID string,
	mainComponentScope string,
	components map[string]*annotator_dto.VirtualComponent,
	depth int,
	chains map[*ast_domain.TemplateNode]string,
) error {
	if node == nil {
		return nil
	}
	if depth > ast_domain.MaxCloneDepth {
		return fmt.Errorf("computing scope chains %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	effectiveScope := EffectivePartialScopeID(node, contextScopeID, mainComponentScope)
	chains[node] = effectiveScope
	childScope := ChildContextScopeID(node, effectiveScope, components)
	for _, child := range node.Children {
		if err := collectScopeChains(child, childScope, mainComponentScope, components, depth+1, chains); err != nil {
			return err
		}
	}
	return nil
}
