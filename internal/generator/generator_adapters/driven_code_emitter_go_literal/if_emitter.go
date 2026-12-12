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
	"go/token"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
)

// ifEmitter generates Go code for conditional directive chains such as p-if, p-else-if,
// and p-else.
type ifEmitter struct {
	// emitter provides helper methods for building Go AST nodes.
	emitter *emitter

	// expressionEmitter converts template expressions into Go AST nodes.
	expressionEmitter ExpressionEmitter

	// astBuilder is the main code builder used to create nodes inside conditional block
	// bodies.
	astBuilder astBuilderPort

	// currentPartialScopeID is the HashedName of the current partial for CSS scoping, set
	// during emitChain to be used by buildConditionalBody.
	currentPartialScopeID string

	// currentMainComponentScope is the hashed name of the main component being built. It is
	// set during emitChain and used in buildConditionalBody.
	currentMainComponentScope string
}

// emitChain is the primary entry point for this emitter, called by the astBuilder when it
// encounters a node with a `p-if` directive. It generates a complete `if / else if /
// else` block by consuming the starting node and any subsequent, validly chained sibling
// nodes.
//
// Takes startNode (*ast_domain.TemplateNode) which is the node containing the p-if
// directive that starts the chain.
// Takes siblings ([]*ast_domain.TemplateNode) which contains all sibling nodes to scan
// for chained else-if and else directives.
// Takes currentNodeIndex (int) which is the index of startNode in siblings.
// Takes parentSliceExpr (goast.Expr) which is the parent slice expression for generating
// append statements.
// Takes partialScopeID (string) which is the HashedName of the current partial for CSS
// scoping.
// Takes mainComponentScope (string) which is the HashedName of the main component being
// generated.
//
// Returns []goast.Stmt which contains the prerequisite statements and the complete if
// statement chain.
// Returns int which is the number of sibling nodes consumed by this chain.
// Returns []*ast_domain.Diagnostic which contains any diagnostics generated during
// emission.
func (ie *ifEmitter) emitChain(
	ctx context.Context,
	startNode *ast_domain.TemplateNode,
	siblings []*ast_domain.TemplateNode,
	currentNodeIndex int,
	parentSliceExpr goast.Expr,
	partialScopeID string,
	mainComponentScope string,
) ([]goast.Stmt, int, []*ast_domain.Diagnostic) {
	ie.currentPartialScopeID = partialScopeID
	ie.currentMainComponentScope = mainComponentScope
	ifStmt, prereqStmts, nodesInChain, ifDiags := ie.buildIfBlock(ctx, startNode, parentSliceExpr)
	if ifStmt == nil {
		return prereqStmts, 1, ifDiags
	}

	allDiags := ifDiags
	currentIfStmt := ifStmt
	nodesConsumed := nodesInChain

	for scanIndex := currentNodeIndex + nodesInChain; scanIndex < len(siblings); scanIndex++ {
		sibling := siblings[scanIndex]

		if sibling.NodeType != ast_domain.NodeElement && sibling.NodeType != ast_domain.NodeFragment {
			if !isWhitespaceOrComment(sibling) {
				break
			}
			continue
		}

		if isChainedElseIf(sibling, startNode) {
			elseIfBlock, elseIfPrereqs, _, elseIfDiags := ie.buildElseIfBlock(ctx, sibling, parentSliceExpr)
			prereqStmts = append(prereqStmts, elseIfPrereqs...)
			allDiags = append(allDiags, elseIfDiags...)
			currentIfStmt.Else = elseIfBlock
			currentIfStmt = elseIfBlock
			nodesConsumed = scanIndex - currentNodeIndex + 1
			continue
		}

		if isChainedElse(sibling, startNode) {
			elseBlock, elsePrereqs, _, elseDiags := ie.buildElseBlock(ctx, sibling, parentSliceExpr)
			prereqStmts = append(prereqStmts, elsePrereqs...)
			allDiags = append(allDiags, elseDiags...)
			currentIfStmt.Else = elseBlock
			nodesConsumed = scanIndex - currentNodeIndex + 1
			break
		}
		break
	}

	prereqStmts = append(prereqStmts, ie.emitter.directiveMappingStmt(startNode, startNode.GetDirective(ast_domain.DirectiveIf)), ifStmt)
	return prereqStmts, nodesConsumed, allDiags
}

// buildIfBlock creates the code for the first if statement in a chain.
//
// Takes node (*ast_domain.TemplateNode) which holds the template node with the if
// directive to process.
// Takes parentSliceExpr (goast.Expr) which is the parent slice expression for appending
// created statements.
//
// Returns *goast.IfStmt which is the created if statement, or nil if no directive exists.
// Returns []goast.Stmt which holds extra statements created during processing.
// Returns int which shows the number of nodes used by this block.
// Returns []*ast_domain.Diagnostic which holds any diagnostics made during code creation.
func (ie *ifEmitter) buildIfBlock(
	ctx context.Context,
	node *ast_domain.TemplateNode,
	parentSliceExpr goast.Expr,
) (*goast.IfStmt, []goast.Stmt, int, []*ast_domain.Diagnostic) {
	directive := node.GetDirective(ast_domain.DirectiveIf)
	if directive == nil {
		return nil, nil, 0, nil
	}
	return ie.buildConditionalIfStatement(ctx, node, parentSliceExpr, directive.Expression, func(n *ast_domain.TemplateNode) {
		n.SetDirective(ast_domain.DirectiveIf, nil)
	})
}

// buildElseIfBlock builds an if statement for use in an else branch.
//
// Takes node (*ast_domain.TemplateNode) which is the template node with the else-if
// directive.
// Takes parentSliceExpr (goast.Expr) which is the parent slice expression for context.
//
// Returns *goast.IfStmt which is the if statement for the else branch.
// Returns []goast.Stmt which holds extra statements from processing.
// Returns int which is the number of nodes used.
// Returns []*ast_domain.Diagnostic which holds any errors found.
func (ie *ifEmitter) buildElseIfBlock(
	ctx context.Context,
	node *ast_domain.TemplateNode,
	parentSliceExpr goast.Expr,
) (*goast.IfStmt, []goast.Stmt, int, []*ast_domain.Diagnostic) {
	directive := node.GetDirective(ast_domain.DirectiveElseIf)
	if directive == nil {
		return nil, nil, 0, nil
	}
	return ie.buildConditionalIfStatement(ctx, node, parentSliceExpr, directive.Expression, func(n *ast_domain.TemplateNode) {
		n.SetDirective(ast_domain.DirectiveElseIf, nil)
	})
}

// buildConditionalIfStatement builds the Go conditional for p-if or p-else-if.
//
// Takes node (*ast_domain.TemplateNode) which is the template node to process.
// Takes parentSliceExpr (goast.Expr) which identifies the generated node slice.
// Takes condExpr (ast_domain.Expression) which is the template condition.
// Takes clearDirective (func(*ast_domain.TemplateNode)) which clears the processed
// directive.
//
// Returns *goast.IfStmt which is the generated conditional.
// Returns []goast.Stmt which must run before the conditional.
// Returns int which counts the processed nodes.
// Returns []*ast_domain.Diagnostic which reports problems found during emission.
func (ie *ifEmitter) buildConditionalIfStatement(
	ctx context.Context,
	node *ast_domain.TemplateNode,
	parentSliceExpr goast.Expr,
	condExpr ast_domain.Expression,
	clearDirective func(*ast_domain.TemplateNode),
) (*goast.IfStmt, []goast.Stmt, int, []*ast_domain.Diagnostic) {
	condGoExpr, prereqStmts, condDiags := ie.expressionEmitter.emit(condExpr)
	condGoExpr = wrapInTruthinessCallIfNeeded(condGoExpr, condExpr)
	partialStmts, bodyStmts, bodyDiags := ie.buildConditionalBody(ctx, node, parentSliceExpr, clearDirective)
	condDiags = append(condDiags, bodyDiags...)

	if analysis.ConditionalIsPartialOwnRoot(node) {
		prereqStmts = append(partialStmts, prereqStmts...)
	} else {
		bodyStmts = append(partialStmts, bodyStmts...)
	}

	ifStmt := &goast.IfStmt{
		Cond: condGoExpr,
		Body: &goast.BlockStmt{List: bodyStmts},
	}
	return ifStmt, prereqStmts, 1, condDiags
}

// buildElseBlock generates the code for a final else block.
//
// Takes node (*ast_domain.TemplateNode) which contains the else directive.
// Takes parentSliceExpr (goast.Expr) which is the parent slice expression.
//
// Returns *goast.BlockStmt which contains the generated else block statements.
// Returns []goast.Stmt which is always nil for else blocks.
// Returns int which shows whether an else block was generated (1) or not (0).
// Returns []*ast_domain.Diagnostic which contains any errors from building the body.
func (ie *ifEmitter) buildElseBlock(
	ctx context.Context,
	node *ast_domain.TemplateNode,
	parentSliceExpr goast.Expr,
) (*goast.BlockStmt, []goast.Stmt, int, []*ast_domain.Diagnostic) {
	if node.GetDirective(ast_domain.DirectiveElse) == nil {
		return nil, nil, 0, nil
	}

	partialStmts, bodyStmts, bodyDiags := ie.buildConditionalBody(ctx, node, parentSliceExpr, func(n *ast_domain.TemplateNode) { n.SetDirective(ast_domain.DirectiveElse, nil) })
	return &goast.BlockStmt{List: append(partialStmts, bodyStmts...)}, nil, 1, bodyDiags
}

// buildConditionalBody creates the body statements for a conditional block. It uses the
// clone and modify pattern to avoid side effects on the original AST.
//
// A body the optimisation stage hoisted arrives as a wrapper fragment holding the marked
// body, which lowers like any fragment, so the branch appends the shared static node.
//
// Takes originalNode (*ast_domain.TemplateNode) which is the node to process.
// Takes parentSliceExpr (goast.Expr) which is the slice to append results to.
// Takes clearDirective (func(*ast_domain.TemplateNode)) which clears the directive from
// the node.
//
// Returns []goast.Stmt which contains the render-call statements for the partials
// governed by this branch (the caller decides whether these are hoisted above the if or
// placed at the top of the body).
// Returns []goast.Stmt which contains the branch body statements.
// Returns []*ast_domain.Diagnostic which contains any problems found.
func (ie *ifEmitter) buildConditionalBody(
	ctx context.Context,
	originalNode *ast_domain.TemplateNode,
	parentSliceExpr goast.Expr,
	clearDirective func(*ast_domain.TemplateNode),
) (partialStmts []goast.Stmt, bodyStmts []goast.Stmt, bodyDiags []*ast_domain.Diagnostic) {
	partialStmts, bodyDiags = ie.generateConditionalPartialCalls(originalNode)

	tempNode := originalNode.Clone()
	clearDirective(tempNode)
	tempNode.Children = originalNode.Children

	emitCtx := newNodeEmissionContext(nodeEmissionParams{
		Node:                  tempNode,
		ParentSliceExpression: parentSliceExpr,
		Index:                 0,
		Siblings:              []*ast_domain.TemplateNode{tempNode},
		PartialScopeID:        ie.currentPartialScopeID,
		MainComponentScope:    ie.currentMainComponentScope,
	})
	bodyStmts, _, emitDiags := ie.astBuilder.emitNode(ctx, emitCtx)
	return partialStmts, bodyStmts, append(bodyDiags, emitDiags...)
}

// generateConditionalPartialCalls renders the partials governed by a conditional branch.
//
// Each returned render-call statement declares a partial's output variable so the branch
// body can reference it. Partials nested under a deeper loop or conditional are excluded,
// as those inner scopes render their own partials. Nothing is returned when the branch
// governs no partials, leaving non-partial conditionals unchanged.
//
// Takes node (*ast_domain.TemplateNode) which is the conditional branch node.
//
// Returns []goast.Stmt which contains the partial render-call statements.
// Returns []*ast_domain.Diagnostic which contains any diagnostics produced.
func (ie *ifEmitter) generateConditionalPartialCalls(node *ast_domain.TemplateNode) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	if ie.emitter.AnnotationResult == nil {
		return nil, nil
	}

	governed := collectGovernedPartialInvocations(node, ie.emitter.AnnotationResult.UniqueInvocations)
	if len(governed) == 0 {
		return nil, nil
	}

	guardedKeys := ie.emitter.conditionallyGuardedKeys()
	invocations := make([]*annotator_dto.PartialInvocation, 0, len(governed))
	for _, invocation := range governed {
		if guardedKeys[invocation.InvocationKey] {
			invocations = append(invocations, invocation)
		}
	}
	if len(invocations) == 0 {
		return nil, nil
	}

	sortedInvocations, diagnostics := ie.astBuilder.topologicallySortInvocations(
		invocations,
		ie.emitter.AnnotationResult.VirtualModule,
	)

	var statements []goast.Stmt
	for _, invocation := range sortedInvocations {
		pInfo := partialInfoFromInvocation(invocation)
		renderStmts, renderDiags := ie.astBuilder.emitPartialRenderCall(pInfo, ie.emitter.AnnotationResult)
		statements = append(statements, renderStmts...)
		diagnostics = append(diagnostics, renderDiags...)
	}

	return statements, diagnostics
}

// newIfEmitter creates a new emitter for if statements.
//
// Takes emitter (*emitter) which provides the base output methods.
// Takes expressionEmitter (ExpressionEmitter) which builds expressions.
// Takes astBuilder (astBuilderPort) which builds AST nodes.
//
// Returns *ifEmitter which is ready to output if statement code.
func newIfEmitter(emitter *emitter, expressionEmitter ExpressionEmitter, astBuilder astBuilderPort) *ifEmitter {
	return &ifEmitter{
		emitter:                   emitter,
		expressionEmitter:         expressionEmitter,
		astBuilder:                astBuilder,
		currentPartialScopeID:     "",
		currentMainComponentScope: "",
	}
}

// isChainedElseIf checks if a node is a chained else-if that belongs to the same
// conditional block as the start node.
//
// Takes node (*ast_domain.TemplateNode) which is the node to check.
// Takes startNode (*ast_domain.TemplateNode) which is the first node in the conditional
// chain.
//
// Returns bool which is true if the node is a chained else-if belonging to startNode's
// chain.
func isChainedElseIf(node, startNode *ast_domain.TemplateNode) bool {
	return isChainedBranch(node, startNode, ast_domain.DirectiveElseIf)
}

// isChainedElse checks whether a node is a chained else linked to startNode.
//
// Takes node (*ast_domain.TemplateNode) which is the node to check.
// Takes startNode (*ast_domain.TemplateNode) which is the node to match against.
//
// Returns bool which is true when the node has an else directive belonging to startNode's
// chain.
func isChainedElse(node, startNode *ast_domain.TemplateNode) bool {
	return isChainedBranch(node, startNode, ast_domain.DirectiveElse)
}

// isChainedBranch matches a branch by chain ID when both directives have IDs. Otherwise
// it compares the branch's chain key with the opening node's key.
//
// Takes node (*ast_domain.TemplateNode) which carries the candidate branch.
// Takes startNode (*ast_domain.TemplateNode) which opens the conditional chain.
// Takes directiveType (ast_domain.DirectiveType) which selects the branch directive to
// match.
//
// Returns bool which reports whether the directive belongs to the chain.
func isChainedBranch(node, startNode *ast_domain.TemplateNode, directiveType ast_domain.DirectiveType) bool {
	directive := node.GetDirective(directiveType)
	if directive == nil {
		return false
	}
	if ifDirective := startNode.GetDirective(ast_domain.DirectiveIf); ifDirective != nil && ifDirective.ChainID != 0 && directive.ChainID != 0 {
		return directive.ChainID == ifDirective.ChainID
	}
	return directive.ChainKey != nil && startNode.Key != nil && directive.ChainKey.String() == startNode.Key.String()
}

// isWhitespaceOrComment checks whether a template node contains only whitespace or is a
// comment node.
//
// Takes node (*TemplateNode) which is the template node to check.
//
// Returns bool which is true if the node is a comment or contains only whitespace text.
func isWhitespaceOrComment(node *ast_domain.TemplateNode) bool {
	return node.NodeType == ast_domain.NodeComment || node.IsWhitespaceOnlyText()
}

// wrapInTruthinessCallIfNeeded wraps a Go expression in a boolean check when needed. It
// uses type information to choose the right method.
//
// Takes condGoExpr (goast.Expr) which is the Go expression to wrap.
// Takes directiveExpr (ast_domain.Expression) which provides type details.
//
// Returns goast.Expr which is a boolean expression for use in if conditions.
func wrapInTruthinessCallIfNeeded(condGoExpr goast.Expr, directiveExpr ast_domain.Expression) goast.Expr {
	return emitTruthinessCheck(condGoExpr, analysis.AnnotationFromExpression(directiveExpr))
}

// emitTruthinessCheck emits the boolean test for a Go expression.
//
// Known types use comparisons for their zero or empty values. Expressions without a known
// check use pikoruntime.EvaluateTruthiness.
//
// Takes goExpr (goast.Expr) which is the expression to test.
// Takes ann (*ast_domain.GoGeneratorAnnotation) which supplies the resolved type.
//
// Returns goast.Expr which evaluates the expression's truthiness.
func emitTruthinessCheck(goExpr goast.Expr, ann *ast_domain.GoGeneratorAnnotation) goast.Expr {
	if ann == nil || ann.ResolvedType == nil || ann.ResolvedType.TypeExpression == nil {
		return wrapInTruthinessCall(goExpr)
	}

	typeExpr := ann.ResolvedType.TypeExpression

	if isBoolType(typeExpr) {
		return goExpr
	}
	if isNumeric(ann.ResolvedType) {
		return emitNotEqualZero(goExpr)
	}
	if isExpressionStringType(ann.ResolvedType) {
		return emitNotEqualEmptyString(goExpr)
	}
	if result := emitTruthinessForCompositeType(goExpr, typeExpr); result != nil {
		return result
	}

	return wrapInTruthinessCall(goExpr)
}

// emitNotEqualZero creates an expression that compares a value against zero.
//
// Takes goExpr (goast.Expr) which is the expression to compare against zero.
//
// Returns *goast.BinaryExpr which is the != 0 comparison for numeric checks.
func emitNotEqualZero(goExpr goast.Expr) *goast.BinaryExpr {
	return &goast.BinaryExpr{X: goExpr, Op: token.NEQ, Y: intLit(0)}
}

// emitNotEqualEmptyString creates an expression that checks if a string is not empty
// (expr != "").
//
// Takes goExpr (goast.Expr) which is the expression to compare against an empty string.
//
// Returns *goast.BinaryExpr which is the inequality comparison.
func emitNotEqualEmptyString(goExpr goast.Expr) *goast.BinaryExpr {
	return &goast.BinaryExpr{X: goExpr, Op: token.NEQ, Y: strLit("")}
}

// emitNotEqualNil builds an expr != nil comparison for pointer or interface truthiness
// checks.
//
// Takes goExpr (goast.Expr) which is the expression to compare against nil.
//
// Returns *goast.BinaryExpr which is the inequality comparison.
func emitNotEqualNil(goExpr goast.Expr) *goast.BinaryExpr {
	return &goast.BinaryExpr{X: goExpr, Op: token.NEQ, Y: cachedIdent(nilLiteral)}
}

// emitLenGreaterThanZero creates a len(expr) > 0 comparison for checking if a slice or
// map is not empty.
//
// Takes goExpr (goast.Expr) which is the expression to check.
//
// Returns *goast.BinaryExpr which is the len(goExpr) > 0 comparison.
func emitLenGreaterThanZero(goExpr goast.Expr) *goast.BinaryExpr {
	return &goast.BinaryExpr{
		X:  &goast.CallExpr{Fun: cachedIdent("len"), Args: []goast.Expr{goExpr}},
		Op: token.GTR,
		Y:  intLit(0),
	}
}

// emitTruthinessForCompositeType builds a truthiness check for composite types such as
// arrays, slices, maps, pointers, interfaces, functions, and channels.
//
// Takes goExpr (goast.Expr) which is the expression to check.
// Takes typeExpr (goast.Expr) which is the type used to decide how to check.
//
// Returns goast.Expr which is the truthiness check expression, or nil if the type is not
// a composite type that can be checked.
func emitTruthinessForCompositeType(goExpr goast.Expr, typeExpr goast.Expr) goast.Expr {
	switch t := typeExpr.(type) {
	case *goast.ArrayType:
		if t.Len == nil {
			return emitLenGreaterThanZero(goExpr)
		}
		return cachedIdent("true")
	case *goast.MapType:
		return emitLenGreaterThanZero(goExpr)
	case *goast.StarExpr, *goast.InterfaceType, *goast.FuncType, *goast.ChanType:
		return emitNotEqualNil(goExpr)
	}
	return nil
}
