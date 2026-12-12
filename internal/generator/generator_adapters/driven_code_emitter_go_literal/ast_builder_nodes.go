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

package driven_code_emitter_go_literal

import (
	"context"

	goast "go/ast"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
)

// nodeEmissionParams groups parameters for creating a nodeEmissionContext. Field ordering
// is set for memory alignment.
type nodeEmissionParams struct {
	// Node is the template node to emit.
	Node *ast_domain.TemplateNode

	// ParentSliceExpression is the slice expression to which emitted nodes are appended.
	ParentSliceExpression goast.Expr

	// PartialScopeID is the CSS scope chain the node's parent hands its children. The node's
	// attribute plan derives the node's own scope from it.
	PartialScopeID string

	// MainComponentScope is the hashed name of the main component being built.
	MainComponentScope string

	// Siblings holds the sibling template nodes used during iteration.
	Siblings []*ast_domain.TemplateNode

	// Index is the position of this node among its siblings.
	Index int
}

// nodeEmissionContext holds the data needed to emit a single template node.
type nodeEmissionContext struct {
	// parentSliceExpr is the slice expression to which emitted nodes are added.
	parentSliceExpr goast.Expr

	// node is the template node being emitted.
	node *ast_domain.TemplateNode

	// partialScopeID holds the CSS scope chain the node's parent hands its children. The
	// node's attribute plan derives the node's own scope, and its `partial` attribute, from
	// it exactly once.
	partialScopeID string

	// mainComponentScope is the HashedName of the main component being generated. Used to
	// distinguish slotted content (same scope as main) from nested partial content
	// (different scope).
	mainComponentScope string

	// loopIterInfo holds pre-extracted loop iterable info for p-for nodes. When set, the
	// for_emitter uses this instead of re-emitting the collection expression, enabling
	// accurate child slice capacity and avoiding double-evaluation.
	loopIterInfo *LoopIterableInfo

	// siblings holds the sibling template nodes used during iteration.
	siblings []*ast_domain.TemplateNode

	// index is the position of the current node within its siblings.
	index int
}

// emitNode is the main recursive function that chooses which emitter to use.
//
// Takes emitCtx (*nodeEmissionContext) which provides the emission context.
//
// Returns statements ([]goast.Stmt) which contains the generated Go statements.
// Returns nodesConsumed (int) which shows how many nodes were used.
// Returns diagnostics ([]*ast_domain.Diagnostic) which holds any problems found.
func (b *astBuilder) emitNode(ctx context.Context, emitCtx *nodeEmissionContext) (statements []goast.Stmt, nodesConsumed int, diagnostics []*ast_domain.Diagnostic) {
	return b.emitNodeWithContext(ctx, emitCtx)
}

// emitNodeWithContext converts a node into Go AST statements using the given context.
//
// Takes emitCtx (*nodeEmissionContext) which provides the node and settings for the
// emission.
//
// Returns []goast.Stmt which contains the generated Go AST statements.
// Returns int which is the number of nodes that were processed.
// Returns []*ast_domain.Diagnostic which contains any errors found.
func (b *astBuilder) emitNodeWithContext(ctx context.Context, emitCtx *nodeEmissionContext) ([]goast.Stmt, int, []*ast_domain.Diagnostic) {
	if emitCtx.node.TagName == analysis.ContentTagName {
		return b.emitContentTag(ctx, emitCtx.node, emitCtx.parentSliceExpr)
	}

	return b.dispatchNodeEmission(ctx, emitCtx)
}

// emitStreamIslandNode emits a node inside a StreamIR OpTreeHole without re-emitting
// structural p-for, p-if, p-else-if, or p-else wrappers that StreamIR already lowered.
//
// Takes emitCtx (*nodeEmissionContext) which provides the node and emission context.
//
// Returns []goast.Stmt which contains the generated Go AST statements.
// Returns int which is the number of nodes processed.
// Returns []*ast_domain.Diagnostic which contains any errors found.
func (b *astBuilder) emitStreamIslandNode(ctx context.Context, emitCtx *nodeEmissionContext) ([]goast.Stmt, int, []*ast_domain.Diagnostic) {
	if emitCtx.node.TagName == analysis.ContentTagName {
		return b.emitContentTag(ctx, emitCtx.node, emitCtx.parentSliceExpr)
	}
	if forDir := emitCtx.node.GetDirective(ast_domain.DirectiveFor); forDir != nil {
		if _, ok := forDir.Expression.(*ast_domain.ForInExpression); !ok {
			return b.dispatchNodeEmission(ctx, emitCtx)
		}
	}
	if emitCtx.node.IsHoisted {
		return b.emitStaticNode(ctx, emitCtx.node, emitCtx.parentSliceExpr, emitCtx.partialScopeID)
	}
	if emitCtx.node.NodeType == ast_domain.NodeFragment {
		return b.emitFragment(ctx, emitCtx, emitCtx.node)
	}
	return b.emitDynamicNode(ctx, emitCtx.node, emitCtx.parentSliceExpr, emitCtx.partialScopeID)
}

// dispatchNodeEmission sends a template node to the right emitter based on its type and
// directives.
//
// Takes emitCtx (*nodeEmissionContext) which holds the current emission state and the
// node to emit.
//
// Returns []goast.Stmt which contains the generated Go statements.
// Returns int which shows how many sibling nodes were used.
// Returns []*ast_domain.Diagnostic which contains any issues found.
func (b *astBuilder) dispatchNodeEmission(
	ctx context.Context,
	emitCtx *nodeEmissionContext,
) ([]goast.Stmt, int, []*ast_domain.Diagnostic) {
	if emitCtx.node.GetDirective(ast_domain.DirectiveFor) != nil {
		if emitCtx.loopIterInfo != nil {
			statements, diagnostics := b.forEmitter.emitWithExtractedIterable(
				ctx, emitCtx.node, emitCtx.parentSliceExpr,
				emitCtx.loopIterInfo, emitCtx.partialScopeID, emitCtx.mainComponentScope,
			)
			return statements, 1, diagnostics
		}
		statements, diagnostics := b.forEmitter.emit(ctx, emitCtx.node, emitCtx.parentSliceExpr, emitCtx.partialScopeID, emitCtx.mainComponentScope)
		return statements, 1, diagnostics
	}

	if emitCtx.node.GetDirective(ast_domain.DirectiveIf) != nil {
		return b.ifEmitter.emitChain(ctx, emitCtx.node, emitCtx.siblings, emitCtx.index, emitCtx.parentSliceExpr, emitCtx.partialScopeID, emitCtx.mainComponentScope)
	}

	if isElseClauseNode(emitCtx.node) {
		return nil, 1, nil
	}

	if emitCtx.node.IsHoisted {
		return b.emitStaticNode(ctx, emitCtx.node, emitCtx.parentSliceExpr, emitCtx.partialScopeID)
	}

	if emitCtx.node.NodeType == ast_domain.NodeFragment {
		return b.emitFragment(ctx, emitCtx, emitCtx.node)
	}

	return b.emitDynamicNode(ctx, emitCtx.node, emitCtx.parentSliceExpr, emitCtx.partialScopeID)
}

// isElseClauseNode checks if a node is an else or else-if clause.
//
// Takes node (*ast_domain.TemplateNode) which is the node to check.
//
// Returns bool which is true if the node has an else or else-if directive.
func isElseClauseNode(node *ast_domain.TemplateNode) bool {
	return node.GetDirective(ast_domain.DirectiveElseIf) != nil || node.GetDirective(ast_domain.DirectiveElse) != nil
}

// emitStaticNode outputs a template node as a static node.
//
// Takes node (*ast_domain.TemplateNode) which is the template node to output.
// Takes parentSliceExpr (goast.Expr) which is the slice to append the node to.
// Takes partialScopeID (string) which is the current partial's HashedName for CSS
// scoping.
//
// Returns []goast.Stmt which contains the statements to append the static node.
// Returns int which is the count of nodes output.
// Returns []*ast_domain.Diagnostic which contains any diagnostics from registering the
// static node.
func (b *astBuilder) emitStaticNode(
	ctx context.Context,
	node *ast_domain.TemplateNode,
	parentSliceExpr goast.Expr,
	partialScopeID string,
) ([]goast.Stmt, int, []*ast_domain.Diagnostic) {
	staticVarIdent, staticDiags := b.staticEmitter.registerStaticNode(ctx, node, partialScopeID)
	statements := []goast.Stmt{appendToSlice(parentSliceExpr, staticVarIdent)}
	return statements, 1, staticDiags
}

// emitFragment creates Go AST statements for a fragment node.
//
// Takes emitCtx (*nodeEmissionContext) which provides the context for code generation.
// Takes nodeForEmission (*ast_domain.TemplateNode) which is the fragment node to process.
//
// Returns []goast.Stmt which contains the generated Go AST statements.
// Returns int which is the number of statements created.
// Returns []*ast_domain.Diagnostic which contains any errors or warnings.
func (b *astBuilder) emitFragment(
	ctx context.Context,
	emitCtx *nodeEmissionContext,
	nodeForEmission *ast_domain.TemplateNode,
) ([]goast.Stmt, int, []*ast_domain.Diagnostic) {
	if analysis.FragmentNeedsOwnNode(nodeForEmission) {
		return b.emitDynamicNode(ctx, nodeForEmission, emitCtx.parentSliceExpr, emitCtx.partialScopeID)
	}

	return b.emitFragmentChildren(ctx, emitCtx, nodeForEmission)
}

// emitFragmentChildren emits all children of a fragment node, handing them the scope the
// fragment would hand its children if it had a node of its own.
//
// Takes emitCtx (*nodeEmissionContext) which provides the emission context.
// Takes nodeForEmission (*ast_domain.TemplateNode) which is the fragment node whose
// children are emitted.
//
// Returns []goast.Stmt which contains the statements for all child nodes.
// Returns int which is the number of nodes consumed (always 1).
// Returns []*ast_domain.Diagnostic which contains any diagnostics from child emissions.
func (b *astBuilder) emitFragmentChildren(
	ctx context.Context,
	emitCtx *nodeEmissionContext,
	nodeForEmission *ast_domain.TemplateNode,
) ([]goast.Stmt, int, []*ast_domain.Diagnostic) {
	var allStmts []goast.Stmt
	var allDiags []*ast_domain.Diagnostic
	effectiveScope := analysis.EffectivePartialScopeID(nodeForEmission, emitCtx.partialScopeID, emitCtx.mainComponentScope)
	childScopeID := b.emitter.childContextScopeID(nodeForEmission, effectiveScope)

	i := 0
	for i < len(nodeForEmission.Children) {
		child := nodeForEmission.Children[i]
		childCtx := newNodeEmissionContext(nodeEmissionParams{
			Node:                  child,
			ParentSliceExpression: emitCtx.parentSliceExpr,
			Index:                 i,
			Siblings:              nodeForEmission.Children,
			PartialScopeID:        childScopeID,
			MainComponentScope:    emitCtx.mainComponentScope,
		})
		childStmts, consumed, childDiags := b.emitNode(ctx, childCtx)
		allStmts = append(allStmts, childStmts...)
		allDiags = append(allDiags, childDiags...)
		i += consumed
	}

	return allStmts, 1, allDiags
}

// emitDynamicNode creates statements for a dynamic template node.
//
// Takes node (*ast_domain.TemplateNode) which is the template node to process.
// Takes parentSliceExpr (goast.Expr) which is the slice to append the new node to.
// Takes partialScopeID (string) which is the current partial's HashedName for CSS
// scoping.
//
// Returns []goast.Stmt which contains the statements to create and append the node.
// Returns int which is the number of nodes created (always 1).
// Returns []*ast_domain.Diagnostic which contains any warnings or errors from processing.
func (b *astBuilder) emitDynamicNode(
	ctx context.Context,
	node *ast_domain.TemplateNode,
	parentSliceExpr goast.Expr,
	partialScopeID string,
) ([]goast.Stmt, int, []*ast_domain.Diagnostic) {
	nodeVarName, nodeStmts, nodeDiags := b.nodeEmitter.emit(ctx, node, partialScopeID)
	nodeStmts = append(nodeStmts, appendToSlice(parentSliceExpr, cachedIdent(nodeVarName)))
	return nodeStmts, 1, nodeDiags
}

// newNodeEmissionContext creates a context for template node emission.
//
// Takes params (nodeEmissionParams) which holds the emission settings.
//
// Returns *nodeEmissionContext which is ready for use in template output.
func newNodeEmissionContext(params nodeEmissionParams) *nodeEmissionContext {
	return &nodeEmissionContext{
		siblings:           params.Siblings,
		parentSliceExpr:    params.ParentSliceExpression,
		node:               params.Node,
		partialScopeID:     params.PartialScopeID,
		mainComponentScope: params.MainComponentScope,
		loopIterInfo:       nil,
		index:              params.Index,
	}
}
