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
	"strings"

	"piko.sh/piko/internal/ast/ast_domain"
)

const (
	// scopeSeparator is the separator used to join multiple scope IDs in a scope chain for
	// CSS scoping.
	scopeSeparator = " "
)

// getEffectivePartialScopeID finds the correct scope ID for a node based on its link to
// the main component and parent scope.
//
// When a node has its own OriginalPackageAlias from a nested partial, this returns a
// combined scope with both the parent scope and the node scope, letting parent CSS style
// elements in nested partials using the [partial~=name] selector.
//
// Slotted content (content passed from the main component to a child partial's slot) does
// not inherit the receiver's scope. Slotted content has its OriginalPackageAlias equal to
// the main component scope.
//
// Takes node (*ast_domain.TemplateNode) which is the node to check for its own scope.
// Takes parentScopeID (string) which is the scope from the parent context.
// Takes mainComponentScope (string) which is the HashedName of the main component being
// built.
//
// Returns string which is the scope ID to use for this node.
func getEffectivePartialScopeID(node *ast_domain.TemplateNode, parentScopeID, mainComponentScope string) string {
	if node.GoAnnotations == nil || node.GoAnnotations.OriginalPackageAlias == nil {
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

	if getFirstScope(parentScopeID) == nodeScope {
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

// getFirstScope returns the first scope from a space-separated scope chain.
//
// Takes scopeChain (string) which is the list of scope IDs separated by spaces.
//
// Returns string which is the first scope, or an empty string if the chain is empty.
func getFirstScope(scopeChain string) string {
	if scopeChain == "" {
		return ""
	}
	if before, _, found := strings.Cut(scopeChain, scopeSeparator); found {
		return before
	}
	return scopeChain
}

// containsScope checks if a scope chain contains a given scope.
//
// Takes scopeChain (string) which is the scope IDs separated by spaces.
// Takes scope (string) which is the scope to find.
//
// Returns bool which is true if the scope is in the chain.
func containsScope(scopeChain, scope string) bool {
	for s := range strings.SplitSeq(scopeChain, scopeSeparator) {
		if s == scope {
			return true
		}
	}
	return false
}
