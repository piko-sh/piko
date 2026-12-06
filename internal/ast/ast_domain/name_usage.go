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

package ast_domain

import (
	"slices"
)

// ExpressionUsesName reports whether an expression reads a matching variable.
//
// Only the receiver in user.name is a variable read. Key paths in linked messages and
// names introduced by bindings do not count as reads.
//
// Takes expression (Expression) which is the expression to check. Nil reads nothing.
// Takes matches (func(name string) bool) which reports whether a name is one the caller
// tracks.
//
// Returns bool which is true for a matching read or when the walk exceeds maxWalkDepth.
func ExpressionUsesName(expression Expression, matches func(name string) bool) bool {
	return expressionUsesName(expression, matches, 0)
}

// UsesNames reports whether a subtree reads any of the given variables.
//
// A p-for reads its collection in the enclosing scope. Its item and index shadow matching
// names in the loop body. The effective key takes precedence over the node's own key. A
// tree deeper than maxWalkDepth counts as a match.
//
// Takes node (*TemplateNode) which is the root of the subtree to check.
// Takes names ([]string) which lists the variable names to look for.
//
// Returns bool which is true when the subtree reads one of the names.
func UsesNames(node *TemplateNode, names []string) bool {
	return nodeUsesNames(node, names, false, 0)
}

// LoopBodyUsesNames reports whether a p-for body reads any of the given variables.
//
// It skips the node's own loop declaration and checks nested scopes with UsesNames.
//
// Takes loopNode (*TemplateNode) which is the node carrying the p-for, or its body with
// the p-for already removed.
// Takes names ([]string) which lists the variable names to look for.
//
// Returns bool which is true when the loop body reads one of the names.
func LoopBodyUsesNames(loopNode *TemplateNode, names []string) bool {
	return nodeUsesNames(loopNode, names, true, 0)
}

// nodeUsesNames is the recursive core of UsesNames and LoopBodyUsesNames.
//
// Takes node (*TemplateNode) which is the node to check.
// Takes names ([]string) which lists the names still visible at this node.
// Takes ignoreOwnLoop (bool) which is true when the node's own p-for declares the names.
// Takes depth (int) which is the current recursion depth.
//
// Returns bool which is true when the node or a descendant reads one of the names.
func nodeUsesNames(node *TemplateNode, names []string, ignoreOwnLoop bool, depth int) bool {
	if node == nil || len(names) == 0 {
		return false
	}
	if depth > maxWalkDepth {
		return true
	}

	loopExpression := ownLoopExpression(node)
	bodyNames := names
	if loopExpression != nil && !ignoreOwnLoop {
		if ExpressionUsesName(loopExpression, nameMatcher(names)) {
			return true
		}
		bodyNames = withoutLoopVariables(names, loopExpression)
		if len(bodyNames) == 0 {
			return false
		}
	}

	if nodeExpressionsUseNames(node, loopExpression, bodyNames) {
		return true
	}
	for _, child := range node.Children {
		if nodeUsesNames(child, bodyNames, false, depth+1) {
			return true
		}
	}
	return false
}

// nodeExpressionsUseNames reports whether one of a node's own expressions, other than its
// p-for expression, reads one of the names.
//
// Takes node (*TemplateNode) which is the node whose expressions are checked.
// Takes loopExpression (Expression) which is the node's p-for expression to skip, or nil.
// Takes names ([]string) which lists the names to look for.
//
// Returns bool which is true when a node expression reads one of the names.
func nodeExpressionsUseNames(node *TemplateNode, loopExpression Expression, names []string) bool {
	matches := nameMatcher(names)
	if ExpressionUsesName(effectiveKey(node), matches) {
		return true
	}
	found := false
	visit := func(expression Expression) {
		if found || expression == nil || (loopExpression != nil && expression == loopExpression) {
			return
		}
		found = ExpressionUsesName(expression, matches)
	}
	walkDirectiveOnlyExpressions(node, visit)
	walkAttributeExpressions(node, visit)
	walkEventExpressions(node, visit)
	return found
}

// expressionUsesName checks one expression and its children for a matching read.
//
// Takes expression (Expression) which is the expression to check.
// Takes matches (func(name string) bool) which reports whether a name is tracked.
// Takes depth (int) which is the current recursion depth.
//
// Returns bool which is true when the expression reads a matching variable or is deeper
// than maxWalkDepth.
func expressionUsesName(expression Expression, matches func(name string) bool, depth int) bool {
	if isNilExpression(expression) {
		return false
	}
	if depth > maxWalkDepth {
		return true
	}

	var memberProperty Expression
	switch typed := expression.(type) {
	case *Identifier:
		return matches(typed.Name)
	case *LinkedMessageExpression:
		return false
	case *MemberExpression:
		if property, ok := typed.Property.(*Identifier); ok && !typed.Computed {
			memberProperty = property
		}
	}

	found := false
	forEachChildExpression(expression, func(child Expression, binding bool) {
		if found || binding || (memberProperty != nil && child == memberProperty) {
			return
		}
		found = expressionUsesName(child, matches, depth+1)
	})
	return found
}

// effectiveKey returns the key the renderer uses, including any loop-variable
// substitutions.
//
// Takes node (*TemplateNode) which is the node to inspect.
//
// Returns Expression which is the effective key, the node's key, or nil.
func effectiveKey(node *TemplateNode) Expression {
	if node.GoAnnotations != nil && node.GoAnnotations.EffectiveKeyExpression != nil {
		return node.GoAnnotations.EffectiveKeyExpression
	}
	return node.Key
}

// ownLoopExpression returns the for-in expression of a node's p-for directive.
//
// Takes node (*TemplateNode) which is the node to inspect.
//
// Returns Expression which is the p-for expression, or nil when the node has none.
func ownLoopExpression(node *TemplateNode) Expression {
	if node.GetDirective(DirectiveFor) == nil {
		return nil
	}
	return node.GetDirective(DirectiveFor).Expression
}

// withoutLoopVariables removes the variables a p-for declares from a list of names.
//
// Takes names ([]string) which lists the names visible outside the loop.
// Takes loopExpression (Expression) which is the p-for expression.
//
// Returns []string which lists the names still visible inside the loop. The input is
// returned unchanged when the loop shadows none of them.
func withoutLoopVariables(names []string, loopExpression Expression) []string {
	forIn, ok := loopExpression.(*ForInExpression)
	if !ok {
		return names
	}
	declares := func(name string) bool {
		return (forIn.ItemVariable != nil && forIn.ItemVariable.Name == name) ||
			(forIn.IndexVariable != nil && forIn.IndexVariable.Name == name)
	}
	if !slices.ContainsFunc(names, declares) {
		return names
	}
	return slices.DeleteFunc(slices.Clone(names), declares)
}

// nameMatcher returns a predicate reporting whether a name is in a list.
//
// Takes names ([]string) which lists the names to match.
//
// Returns func(string) bool which reports membership.
func nameMatcher(names []string) func(string) bool {
	return func(name string) bool {
		return slices.Contains(names, name)
	}
}
