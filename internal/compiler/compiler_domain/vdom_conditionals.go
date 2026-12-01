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

package compiler_domain

import (
	"context"
	"fmt"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/esbuild/js_ast"
)

// processChainAwareChildren processes sibling nodes and groups if/else-if/else chains
// into single ternary expressions.
//
// Takes children ([]*ast_domain.TemplateNode) which contains the sibling nodes to
// process.
// Takes buildContext (*nodeBuildContext) which holds events, loop variables, boolean
// properties, and the module name for the build.
//
// Returns []js_ast.Expr which contains the JavaScript AST expressions for each processed
// child.
// Returns error when a child node cannot be processed.
func processChainAwareChildren(
	ctx context.Context,
	children []*ast_domain.TemplateNode,
	buildContext *nodeBuildContext,
) ([]js_ast.Expr, error) {
	if len(children) == 0 {
		return nil, nil
	}

	var childExprs []js_ast.Expr

	for i := 0; i < len(children); i++ {
		child := children[i]

		expression, skip, err := processChildNode(ctx, child, children, &i, buildContext)
		if err != nil {
			return nil, fmt.Errorf("processing child node: %w", err)
		}
		if skip {
			continue
		}
		if expression.Data != nil {
			childExprs = append(childExprs, expression)
		}
	}

	return childExprs, nil
}

// processChildNode handles a single child node, dealing with conditionals and normal
// nodes.
//
// Takes child (*ast_domain.TemplateNode) which is the node to handle.
// Takes children ([]*ast_domain.TemplateNode) which is the full list of sibling nodes,
// needed to handle conditional chains.
// Takes index (*int) which tracks the current position in the children list.
// Takes buildContext (*nodeBuildContext) which holds events, loop variables, boolean
// properties, and the module name for the build.
//
// Returns js_ast.Expr which is the built AST expression for the node.
// Returns bool which shows whether the node should be skipped.
// Returns error when building the node AST fails.
func processChildNode(
	ctx context.Context,
	child *ast_domain.TemplateNode,
	children []*ast_domain.TemplateNode,
	index *int,
	buildContext *nodeBuildContext,
) (js_ast.Expr, bool, error) {
	if child.GetDirective(ast_domain.DirectiveIf) != nil {
		return processConditionalChain(ctx, child, children, index, buildContext)
	}

	if child.GetDirective(ast_domain.DirectiveElseIf) != nil || child.GetDirective(ast_domain.DirectiveElse) != nil {
		return js_ast.Expr{}, true, nil
	}

	nodeExpr, err := buildNodeAST(ctx, child, buildContext)
	if err != nil {
		return js_ast.Expr{}, false, err
	}
	if isNull(nodeExpr) {
		return js_ast.Expr{}, true, nil
	}
	return nodeExpr, false, nil
}

// processConditionalChain handles a p-if node and its following else-if/else chain.
//
// Takes ifNode (*ast_domain.TemplateNode) which is the initial p-if node.
// Takes children ([]*ast_domain.TemplateNode) which contains sibling nodes to scan for
// else-if/else.
// Takes index (*int) which points to the current index, updated after processing.
// Takes buildContext (*nodeBuildContext) which holds events, loop variables, boolean
// properties, and the module name for the build.
//
// Returns js_ast.Expr which is the conditional chain as a ternary expression.
// Returns bool which is always false for conditional chains.
// Returns error when building the conditional chain AST fails.
func processConditionalChain(
	ctx context.Context,
	ifNode *ast_domain.TemplateNode,
	children []*ast_domain.TemplateNode,
	index *int,
	buildContext *nodeBuildContext,
) (js_ast.Expr, bool, error) {
	chain, resumeIndex := collectConditionalChain(ifNode, children, *index)

	chainExpr, err := buildConditionalChainAST(ctx, chain, buildContext)
	if err != nil {
		return js_ast.Expr{}, false, err
	}

	*index = resumeIndex - 1
	return chainExpr, false, nil
}

// collectConditionalChain gathers all nodes in a p-if/p-else-if/p-else chain.
//
// Takes ifNode (*ast_domain.TemplateNode) which is the starting p-if node.
// Takes children ([]*ast_domain.TemplateNode) which contains all sibling nodes.
// Takes startIndex (int) which is the position of ifNode within children.
//
// Returns []*ast_domain.TemplateNode which contains all nodes in the chain.
// Returns int which is the index of the first sibling the caller must still process.
func collectConditionalChain(
	ifNode *ast_domain.TemplateNode,
	children []*ast_domain.TemplateNode,
	startIndex int,
) ([]*ast_domain.TemplateNode, int) {
	chain := []*ast_domain.TemplateNode{ifNode}
	resumeIndex := startIndex + 1

	for scanIndex := resumeIndex; scanIndex < len(children); scanIndex++ {
		sibling := children[scanIndex]

		if isInsignificantNode(sibling) {
			continue
		}
		if !isChainContinuation(sibling) {
			break
		}

		chain = append(chain, sibling)
		resumeIndex = scanIndex + 1
	}

	return chain, resumeIndex
}

// isInsignificantNode checks whether a node can be skipped while scanning for the rest of
// a conditional chain. Insignificant nodes are comments and text nodes holding only
// whitespace.
//
// The whitespace test goes through IsWhitespaceOnlyText so that interpolated text is
// never mistaken for whitespace. A parsed {{ }} node keeps its segments in RichText, and
// only that method reads every carrier.
//
// Takes node (*ast_domain.TemplateNode) which is the node to check.
//
// Returns bool which is true if the node is insignificant.
func isInsignificantNode(node *ast_domain.TemplateNode) bool {
	return node.NodeType == ast_domain.NodeComment || node.IsWhitespaceOnlyText()
}

// isChainContinuation checks if a node is part of a conditional chain (else-if or else).
//
// A node carrying p-if is always a chain head even when it also carries p-else or
// p-else-if, matching how the chain-linking pass treats it: that pass tests p-if first,
// so server-side rendering starts a new chain there. Absorbing such a node as an else
// branch would make the two renderers disagree and would silently ignore its condition.
//
// Takes node (*ast_domain.TemplateNode) which is the template node to check.
//
// Returns bool which is true if the node has an else-if or else directive.
func isChainContinuation(node *ast_domain.TemplateNode) bool {
	return node.GetDirective(ast_domain.DirectiveIf) == nil && (node.GetDirective(ast_domain.DirectiveElseIf) != nil || node.GetDirective(ast_domain.DirectiveElse) != nil)
}

// buildConditionalChainAST builds a nested JavaScript ternary expression from a slice of
// nodes that represent an if/else-if/else chain.
//
// Takes chain ([]*ast_domain.TemplateNode) which contains the conditional nodes to
// process.
// Takes buildContext (*nodeBuildContext) which holds events, loop variables, boolean
// properties, and the module name for the build.
//
// Returns js_ast.Expr which is the nested ternary expression.
// Returns error when building any conditional in the chain fails.
func buildConditionalChainAST(
	ctx context.Context,
	chain []*ast_domain.TemplateNode,
	buildContext *nodeBuildContext,
) (js_ast.Expr, error) {
	if len(chain) == 0 {
		return newNullLiteral(), nil
	}

	if len(chain) == 1 {
		return buildSingleConditional(ctx, chain[0], buildContext)
	}

	return buildChainedConditional(ctx, chain, buildContext)
}

// buildSingleConditional handles a standalone p-if directive.
//
// Takes node (*ast_domain.TemplateNode) which is the template node to process.
// Takes buildContext (*nodeBuildContext) which holds events, loop variables, boolean
// properties, and the module name for the build.
//
// Returns js_ast.Expr which is the conditional expression for the virtual DOM.
// Returns error when expression transformation or node building fails.
func buildSingleConditional(
	ctx context.Context,
	node *ast_domain.TemplateNode,
	buildContext *nodeBuildContext,
) (js_ast.Expr, error) {
	if node.GetDirective(ast_domain.DirectiveIf) == nil {
		return newNullLiteral(), nil
	}

	condJS, err := transformOurASTtoJSAST(node.GetDirective(ast_domain.DirectiveIf).Expression, buildContext.events.getRegistry())
	if err != nil {
		return js_ast.Expr{}, err
	}

	clone := cloneNode(node)
	clone.SetDirective(ast_domain.DirectiveIf, nil)
	consequentExpr, err := buildNodeAST(ctx, clone, buildContext)
	if err != nil {
		return js_ast.Expr{}, err
	}

	return js_ast.Expr{Data: &js_ast.EIf{
		Test: condJS,
		Yes:  consequentExpr,
		No:   newNullLiteral(),
	}}, nil
}

// buildChainedConditional builds a chained ternary for if/else-if/else.
//
// Takes chain ([]*ast_domain.TemplateNode) which contains the conditional nodes to chain
// together.
// Takes buildContext (*nodeBuildContext) which holds events, loop variables, boolean
// properties, and the module name for the build.
//
// Returns js_ast.Expr which is the chained ternary expression.
// Returns error when building any node in the chain fails.
func buildChainedConditional(
	ctx context.Context,
	chain []*ast_domain.TemplateNode,
	buildContext *nodeBuildContext,
) (js_ast.Expr, error) {
	lastNode := chain[len(chain)-1]
	var ternaryExpr js_ast.Expr

	if lastNode.GetDirective(ast_domain.DirectiveElse) != nil {
		clone := cloneNode(lastNode)
		clone.SetDirective(ast_domain.DirectiveElse, nil)
		elseExpr, err := buildNodeAST(ctx, clone, buildContext)
		if err != nil {
			return js_ast.Expr{}, err
		}
		ternaryExpr = elseExpr
	} else {
		ternaryExpr = newNullLiteral()
	}

	for i := len(chain) - 2; i >= 0; i-- {
		node := chain[i]
		var err error
		ternaryExpr, err = wrapNodeInTernary(ctx, node, ternaryExpr, buildContext)
		if err != nil {
			return js_ast.Expr{}, err
		}
	}

	return ternaryExpr, nil
}

// wrapNodeInTernary wraps a node in a ternary expression.
//
// Takes node (*ast_domain.TemplateNode) which is the template node to wrap.
// Takes alternate (js_ast.Expr) which is the fallback expression for the else branch.
// Takes buildContext (*nodeBuildContext) which holds events, loop variables, boolean
// properties, and the module name for the build.
//
// Returns js_ast.Expr which is the resulting ternary expression.
// Returns error when the conditional expression cannot be transformed.
func wrapNodeInTernary(
	ctx context.Context,
	node *ast_domain.TemplateNode,
	alternate js_ast.Expr,
	buildContext *nodeBuildContext,
) (js_ast.Expr, error) {
	var condDirective *ast_domain.Directive

	if node.GetDirective(ast_domain.DirectiveIf) != nil {
		condDirective = node.GetDirective(ast_domain.DirectiveIf)
	} else if node.GetDirective(ast_domain.DirectiveElseIf) != nil {
		condDirective = node.GetDirective(ast_domain.DirectiveElseIf)
	} else {
		return alternate, nil
	}

	condJS, err := transformOurASTtoJSAST(condDirective.Expression, buildContext.events.getRegistry())
	if err != nil {
		return js_ast.Expr{}, fmt.Errorf("failed to transform conditional expression '%s': %w", condDirective.RawExpression, err)
	}

	clone := cloneNode(node)
	clone.SetDirective(ast_domain.DirectiveIf, nil)
	clone.SetDirective(ast_domain.DirectiveElseIf, nil)
	consequentExpr, err := buildNodeAST(ctx, clone, buildContext)
	if err != nil {
		return js_ast.Expr{}, err
	}

	return js_ast.Expr{Data: &js_ast.EIf{
		Test: condJS,
		Yes:  consequentExpr,
		No:   alternate,
	}}, nil
}
