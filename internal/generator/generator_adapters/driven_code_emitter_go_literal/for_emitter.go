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
	"fmt"
	goast "go/ast"
	"go/token"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/typefacts"
)

// forEmitter generates Go code for the `p-for` directive. It handles iteration over
// slices, arrays, strings, and maps, applying optimisations where possible.
type forEmitter struct {
	// emitter is the parent emitter that provides access to annotation results.
	emitter *emitter

	// expressionEmitter converts expressions to Go code, stored as interface for pooling.
	expressionEmitter ExpressionEmitter

	// astBuilder provides access to the main AST builder for creating code within loop
	// bodies.
	astBuilder astBuilderPort

	// currentPartialScopeID is the hashed name of the current partial used for CSS scoping.
	// It is set during emit and used by generateLoopBody.
	currentPartialScopeID string

	// currentMainComponentScope is the hashed name of the main component being built. It is
	// set during emit and used in generateLoopBody.
	currentMainComponentScope string
}

// emit is the primary entry point for this emitter. It is called by the astBuilder when
// it encounters a node with a `p-for` directive.
//
// Takes node (*ast_domain.TemplateNode) which contains the for directive to process.
// Takes parentSliceExpr (goast.Expr) which is the slice expression to append results to.
// Takes partialScopeID (string) which is the HashedName of the current partial for CSS
// scoping.
// Takes mainComponentScope (string) which is the HashedName of the main component being
// generated.
//
// Returns []goast.Stmt which contains the generated loop statements.
// Returns []*ast_domain.Diagnostic which contains any errors encountered during emission.
func (fe *forEmitter) emit(
	ctx context.Context,
	node *ast_domain.TemplateNode,
	parentSliceExpr goast.Expr,
	partialScopeID string,
	mainComponentScope string,
) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	fe.currentPartialScopeID = partialScopeID
	fe.currentMainComponentScope = mainComponentScope
	forExpr, ok := node.GetDirective(ast_domain.DirectiveFor).Expression.(*ast_domain.ForInExpression)
	if !ok {
		diagnostic := ast_domain.NewDiagnostic(
			ast_domain.Error,
			"Internal Emitter Error: p-for directive's expression was not a ForInExpr. The annotator may have failed.",
			node.GetDirective(ast_domain.DirectiveFor).RawExpression,
			node.GetDirective(ast_domain.DirectiveFor).Location,
			fe.emitter.computeRelativePath(*node.GetDirective(ast_domain.DirectiveFor).GoAnnotations.OriginalSourcePath),
		)
		return nil, []*ast_domain.Diagnostic{diagnostic}
	}

	collGoExpr, prereqStmts, collDiags := fe.expressionEmitter.emit(forExpr.Collection)
	collAnn := analysis.AnnotationFromExpression(forExpr.Collection)

	if collAnn != nil && collAnn.ResolvedType != nil {
		if isMapCollection(collAnn) {
			mapCtx := &mapLoopContext{
				node:            node,
				forExpr:         forExpr,
				mapGoExpr:       collGoExpr,
				collAnn:         collAnn,
				parentSliceExpr: parentSliceExpr,
			}
			mapLoopStmts, mapDiags := fe.emitDeterministicMapLoopWithContext(ctx, mapCtx)
			prereqStmts = append(prereqStmts, fe.emitter.directiveMappingStmt(node, node.GetDirective(ast_domain.DirectiveFor)))
			ifStmt := &goast.IfStmt{
				Cond: &goast.BinaryExpr{X: collGoExpr, Op: token.NEQ, Y: cachedIdent("nil")},
				Body: &goast.BlockStmt{List: mapLoopStmts},
			}
			return append(prereqStmts, ifStmt), append(collDiags, mapDiags...)
		}
	}

	loopCtx := &rangeLoopContext{
		node:            node,
		forExpr:         forExpr,
		collGoExpr:      collGoExpr,
		collAnn:         collAnn,
		parentSliceExpr: parentSliceExpr,
		prereqStmts:     prereqStmts,
	}
	statements, diagnostics := fe.emitStandardRangeLoopWithContext(ctx, loopCtx)
	return statements, append(collDiags, diagnostics...)
}

// emitWithExtractedIterable emits a p-for loop using a pre-extracted iterable variable.
//
// This is called when the parent node has already extracted the collection to a variable
// for accurate child slice capacity calculation. Using the pre-extracted variable avoids
// double-evaluation of collection expressions (important for method calls with side
// effects) and redundant code emission.
//
// Takes node (*ast_domain.TemplateNode) which is the template node containing the p-for
// directive.
// Takes parentSliceExpr (goast.Expr) which is the expression for the parent slice
// capacity calculation.
// Takes loopInfo (*LoopIterableInfo) which contains the extracted iterable variable name
// and type information.
// Takes partialScopeID (string) which is the HashedName of the current partial for CSS
// scoping.
// Takes mainComponentScope (string) which is the HashedName of the main component being
// generated.
//
// Returns []goast.Stmt which contains the generated loop statements.
// Returns []*ast_domain.Diagnostic which contains any errors encountered during emission.
func (fe *forEmitter) emitWithExtractedIterable(
	ctx context.Context,
	node *ast_domain.TemplateNode,
	parentSliceExpr goast.Expr,
	loopInfo *LoopIterableInfo,
	partialScopeID string,
	mainComponentScope string,
) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	fe.currentPartialScopeID = partialScopeID
	fe.currentMainComponentScope = mainComponentScope
	forExpr, ok := node.GetDirective(ast_domain.DirectiveFor).Expression.(*ast_domain.ForInExpression)
	if !ok {
		diagnostic := ast_domain.NewDiagnostic(
			ast_domain.Error,
			"Internal Emitter Error: p-for directive's expression was not a ForInExpr.",
			node.GetDirective(ast_domain.DirectiveFor).RawExpression,
			node.GetDirective(ast_domain.DirectiveFor).Location,
			fe.emitter.computeRelativePath(*node.GetDirective(ast_domain.DirectiveFor).GoAnnotations.OriginalSourcePath),
		)
		return nil, []*ast_domain.Diagnostic{diagnostic}
	}

	collGoExpr := cachedIdent(loopInfo.VarName)

	if loopInfo.CollectionAnn != nil && loopInfo.CollectionAnn.ResolvedType != nil {
		if isMapCollection(loopInfo.CollectionAnn) {
			mapCtx := &mapLoopContext{
				node:            node,
				forExpr:         forExpr,
				mapGoExpr:       collGoExpr,
				collAnn:         loopInfo.CollectionAnn,
				parentSliceExpr: parentSliceExpr,
			}
			mapLoopStmts, mapDiags := fe.emitDeterministicMapLoopWithContext(ctx, mapCtx)
			dirStmt := fe.emitter.directiveMappingStmt(node, node.GetDirective(ast_domain.DirectiveFor))
			if loopInfo.IsNillable {
				ifStmt := &goast.IfStmt{
					Cond: &goast.BinaryExpr{X: collGoExpr, Op: token.NEQ, Y: cachedIdent("nil")},
					Body: &goast.BlockStmt{List: mapLoopStmts},
				}
				return []goast.Stmt{dirStmt, ifStmt}, mapDiags
			}
			return append([]goast.Stmt{dirStmt}, mapLoopStmts...), mapDiags
		}
	}

	loopCtx := &rangeLoopContext{
		node:            node,
		forExpr:         forExpr,
		collGoExpr:      collGoExpr,
		collAnn:         loopInfo.CollectionAnn,
		parentSliceExpr: parentSliceExpr,
		prereqStmts:     nil,
	}
	return fe.emitStandardRangeLoopWithContext(ctx, loopCtx)
}

// rangeLoopContext holds the data needed to emit a standard range loop.
type rangeLoopContext struct {
	// node is the AST template node being processed for range loop emission.
	node *ast_domain.TemplateNode

	// forExpr is the for-in expression AST node being emitted.
	forExpr *ast_domain.ForInExpression

	// collGoExpr is the Go AST expression for the collection being iterated.
	collGoExpr goast.Expr

	// collAnn holds the annotation for the collection being ranged over.
	collAnn *ast_domain.GoGeneratorAnnotation

	// parentSliceExpr is the slice expression that holds the range target.
	parentSliceExpr goast.Expr

	// prereqStmts holds statements that must be added before the range loop.
	prereqStmts []goast.Stmt
}

// emitStandardRangeLoopWithContext builds the range loop statements.
//
// Takes loopCtx (*rangeLoopContext) which holds the loop settings and state.
//
// Returns []goast.Stmt which contains the generated loop statements.
// Returns []*ast_domain.Diagnostic which contains any issues found.
func (fe *forEmitter) emitStandardRangeLoopWithContext(ctx context.Context, loopCtx *rangeLoopContext) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	idxVarName, itemVarName := fe.determineLoopVarNames(loopCtx.node, loopCtx.forExpr)
	bodyStmts, bodyDiags := fe.buildLoopBody(ctx, loopCtx.node, loopCtx.parentSliceExpr)

	bodyStmts, prereqStmts, combinedDiags := fe.wrapBodyWithConditional(
		loopCtx.node,
		bodyStmts,
		bodyDiags,
		loopCtx.prereqStmts,
	)

	prereqStmts = append(prereqStmts, fe.emitter.directiveMappingStmt(loopCtx.node, loopCtx.node.GetDirective(ast_domain.DirectiveFor)))

	rangeStmt := rangeStatement(idxVarName, itemVarName, loopCtx.collGoExpr, bodyStmts)

	if fe.collectionNeedsNilCheck(loopCtx.collAnn) {
		ifStmt := &goast.IfStmt{
			Cond: &goast.BinaryExpr{X: loopCtx.collGoExpr, Op: token.NEQ, Y: cachedIdent("nil")},
			Body: &goast.BlockStmt{List: []goast.Stmt{rangeStmt}},
		}
		return append(prereqStmts, ifStmt), combinedDiags
	}

	return append(prereqStmts, rangeStmt), combinedDiags
}

// determineLoopVarNames determines the appropriate variable names for loop index and
// item.
//
// Takes node (*ast_domain.TemplateNode) which is the template subtree to check for
// variable usage.
// Takes forExpr (*ast_domain.ForInExpression) which contains the loop variable
// definitions.
//
// Returns idxVarName (string) which is the index variable name or blank identifier if
// unused.
// Returns itemVarName (string) which is the item variable name or blank identifier if
// unused.
func (*forEmitter) determineLoopVarNames(
	node *ast_domain.TemplateNode,
	forExpr *ast_domain.ForInExpression,
) (idxVarName string, itemVarName string) {
	isIndexUsed := forExpr.IndexVariable != nil && ast_domain.LoopBodyUsesNames(node, []string{forExpr.IndexVariable.Name})

	isItemUsed := forExpr.ItemVariable != nil && ast_domain.LoopBodyUsesNames(node, []string{forExpr.ItemVariable.Name})

	idxVarName = BlankIdentifier
	if isIndexUsed {
		idxVarName = forExpr.IndexVariable.Name
	}

	itemVarName = BlankIdentifier
	if isItemUsed {
		itemVarName = forExpr.ItemVariable.Name
	}

	return idxVarName, itemVarName
}

// wrapBodyWithConditional wraps loop body statements with a p-if condition if present.
//
// Takes node (*ast_domain.TemplateNode) which contains the template node with optional
// p-if directive.
// Takes bodyStmts ([]goast.Stmt) which contains the loop body statements to wrap.
// Takes bodyDiags ([]*ast_domain.Diagnostic) which contains diagnostics from body
// processing.
// Takes prereqStmts ([]goast.Stmt) which contains prerequisite statements to execute
// before the body.
//
// Returns wrappedBodyStmts ([]goast.Stmt) which contains the body statements, wrapped in
// an if statement when a p-if directive exists.
// Returns updatedPrereqStmts ([]goast.Stmt) which contains the prerequisite statements
// with any condition prerequisites appended.
// Returns allDiags ([]*ast_domain.Diagnostic) which contains all diagnostics including
// any from condition processing.
func (fe *forEmitter) wrapBodyWithConditional(
	node *ast_domain.TemplateNode,
	bodyStmts []goast.Stmt,
	bodyDiags []*ast_domain.Diagnostic,
	prereqStmts []goast.Stmt,
) (wrappedBodyStmts []goast.Stmt, updatedPrereqStmts []goast.Stmt, allDiags []*ast_domain.Diagnostic) {
	if node.GetDirective(ast_domain.DirectiveIf) == nil {
		return bodyStmts, prereqStmts, bodyDiags
	}

	ifCondGoExpr, ifPrereqs, ifDiags := fe.expressionEmitter.emit(node.GetDirective(ast_domain.DirectiveIf).Expression)
	ifCondGoExpr = wrapInTruthinessCallIfNeeded(ifCondGoExpr, node.GetDirective(ast_domain.DirectiveIf).Expression)
	prereqStmts = append(prereqStmts, ifPrereqs...)
	bodyDiags = append(bodyDiags, ifDiags...)

	ifStmt := &goast.IfStmt{
		Cond: ifCondGoExpr,
		Body: &goast.BlockStmt{List: bodyStmts},
	}

	return []goast.Stmt{fe.emitter.directiveMappingStmt(node, node.GetDirective(ast_domain.DirectiveIf)), ifStmt}, prereqStmts, bodyDiags
}

// collectionNeedsNilCheck determines if a collection requires a nil check before
// iteration.
//
// Takes collAnn (*ast_domain.GoGeneratorAnnotation) which specifies the collection
// annotation to check.
//
// Returns bool which is true when the collection type can be nil.
func (*forEmitter) collectionNeedsNilCheck(collAnn *ast_domain.GoGeneratorAnnotation) bool {
	return collAnn != nil && collAnn.ResolvedType != nil && isNillableType(collAnn.ResolvedType)
}

// mapLoopContext holds the state needed to emit a map loop in Go code.
type mapLoopContext struct {
	// node is the template AST node for the current loop.
	node *ast_domain.TemplateNode

	// forExpr is the for-in expression AST node that holds the loop variables.
	forExpr *ast_domain.ForInExpression

	// mapGoExpr is the Go expression for the map being iterated over.
	mapGoExpr goast.Expr

	// collAnn holds the annotation for the collection being iterated.
	collAnn *ast_domain.GoGeneratorAnnotation

	// parentSliceExpr is the slice expression that holds the sorted map keys.
	parentSliceExpr goast.Expr
}

// emitDeterministicMapLoopWithContext creates the loop statements for iterating over a
// map in sorted key order.
//
// Takes mapCtx (*mapLoopContext) which holds the map loop settings.
//
// Returns []goast.Stmt which contains the generated loop statements.
// Returns []*ast_domain.Diagnostic which contains any issues found during code
// generation.
func (fe *forEmitter) emitDeterministicMapLoopWithContext(ctx context.Context, mapCtx *mapLoopContext) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	if mapCtx == nil || mapCtx.collAnn == nil || mapCtx.collAnn.ResolvedType == nil {
		return nil, []*ast_domain.Diagnostic{ast_domain.NewDiagnostic(
			ast_domain.Error,
			"internal emitter error: deterministic map loop called without resolved map type",
			"",
			ast_domain.Location{},
			fe.sourcePath(),
		)}
	}
	if !isMapCollection(mapCtx.collAnn) {
		return nil, []*ast_domain.Diagnostic{ast_domain.NewDiagnostic(
			ast_domain.Error,
			fmt.Sprintf("internal emitter error: deterministic map loop called with non-map type: %T", mapCtx.collAnn.ResolvedType.TypeExpression),
			"",
			mapCtx.node.Location,
			fe.sourcePath(),
		)}
	}
	var keyType goast.Expr
	if mapType, isMapLiteralType := mapCtx.collAnn.ResolvedType.TypeExpression.(*goast.MapType); isMapLiteralType {
		keyType = mapType.Key
	}

	keyVarName := determineMapKeyVarName(mapCtx.node, mapCtx.forExpr)

	var statements []goast.Stmt
	statements = append(statements, fe.buildMapKeyExtraction(mapCtx.mapGoExpr, keyType)...)
	bodyStmts, bodyDiags := fe.buildMapLoopBody(ctx, mapCtx.node, mapCtx.forExpr, mapCtx.mapGoExpr, mapCtx.parentSliceExpr, keyVarName)

	var allPrereqs []goast.Stmt
	if mapCtx.node.GetDirective(ast_domain.DirectiveIf) != nil {
		ifCondGoExpr, ifPrereqs, ifDiags := fe.expressionEmitter.emit(mapCtx.node.GetDirective(ast_domain.DirectiveIf).Expression)
		ifCondGoExpr = wrapInTruthinessCallIfNeeded(ifCondGoExpr, mapCtx.node.GetDirective(ast_domain.DirectiveIf).Expression)
		allPrereqs = append(allPrereqs, ifPrereqs...)
		bodyDiags = append(bodyDiags, ifDiags...)

		ifStmt := &goast.IfStmt{
			Cond: ifCondGoExpr,
			Body: &goast.BlockStmt{List: bodyStmts},
		}
		bodyStmts = []goast.Stmt{ifStmt}
	}

	statements = append(allPrereqs, statements...)
	statements = append(statements, rangeStatement(BlankIdentifier, keyVarName, cachedIdent("sortedKeys"), bodyStmts))

	return statements, bodyDiags
}

// determineMapKeyVarName returns the variable each sorted map key is bound to.
//
// The key is named when the template's index variable is read, or when the item variable
// is read, because the body then looks the item up by key. When neither is read the key
// is blank and the loop is a bare `for range`.
//
// Takes node (*ast_domain.TemplateNode) which is the loop node.
// Takes forExpr (*ast_domain.ForInExpression) which holds the loop variables.
//
// Returns string which is the key variable name, or BlankIdentifier when no key is
// needed.
func determineMapKeyVarName(node *ast_domain.TemplateNode, forExpr *ast_domain.ForInExpression) string {
	if forExpr.IndexVariable != nil && ast_domain.LoopBodyUsesNames(node, []string{forExpr.IndexVariable.Name}) {
		return forExpr.IndexVariable.Name
	}
	if forExpr.ItemVariable == nil || !ast_domain.LoopBodyUsesNames(node, []string{forExpr.ItemVariable.Name}) {
		return BlankIdentifier
	}
	if forExpr.IndexVariable != nil && forExpr.IndexVariable.Name != BlankIdentifier {
		return forExpr.IndexVariable.Name
	}
	return mapKeyFallbackVarName
}

// buildLoopBody generates the Go statements for the body of a for-loop. It detects if any
// partials are invoked within the loop body whose props depend on the loop's variables
// and generates the Render() calls for those partials inside the loop, ensuring the loop
// variables are in scope.
//
// Takes originalNode (*ast_domain.TemplateNode) which is the template node being
// processed.
// Takes parentSliceExpr (goast.Expr) which is the slice expression being iterated over.
//
// Returns []goast.Stmt which contains the generated loop body statements.
// Returns []*ast_domain.Diagnostic which contains any diagnostics from code generation.
func (fe *forEmitter) buildLoopBody(
	ctx context.Context,
	originalNode *ast_domain.TemplateNode,
	parentSliceExpr goast.Expr,
) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	partialStmts, partialDiags := fe.generateLoopDependentPartialCalls(originalNode)
	bodyStmts, bodyDiags := fe.generateLoopItemCode(ctx, originalNode, parentSliceExpr)

	partialStmts = append(partialStmts, bodyStmts...)
	partialDiags = append(partialDiags, bodyDiags...)

	return partialStmts, partialDiags
}

// generateLoopDependentPartialCalls finds and generates render calls for loop-dependent
// partials.
//
// Takes originalNode (*ast_domain.TemplateNode) which is the template node containing the
// loop to search for partial invocations.
//
// Returns []goast.Stmt which contains the generated render call statements.
// Returns []*ast_domain.Diagnostic which contains any diagnostics from sorting or
// generating the partial calls.
func (fe *forEmitter) generateLoopDependentPartialCalls(
	originalNode *ast_domain.TemplateNode,
) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	if fe.emitter.AnnotationResult == nil {
		return nil, nil
	}

	allInvocations := collectGovernedPartialInvocations(originalNode, fe.emitter.AnnotationResult.UniqueInvocations)
	if len(allInvocations) == 0 {
		return nil, nil
	}

	sortedInvocations, sortDiags := fe.astBuilder.topologicallySortInvocations(
		allInvocations,
		fe.emitter.AnnotationResult.VirtualModule,
	)

	invocationsByKey := make(map[string]*annotator_dto.PartialInvocation, len(sortedInvocations))
	for _, inv := range sortedInvocations {
		invocationsByKey[inv.InvocationKey] = inv
	}

	guardedKeys := fe.emitter.conditionallyGuardedKeys()

	var statements []goast.Stmt
	var diagnostics []*ast_domain.Diagnostic
	diagnostics = append(diagnostics, sortDiags...)

	for _, invocation := range sortedInvocations {
		visited := make(map[string]bool)

		if !isInvocationLoopDependentRecursive(invocation, invocationsByKey, visited) && !guardedKeys[invocation.InvocationKey] {
			continue
		}

		renderStmts, renderDiags := fe.generatePartialRenderCall(invocation)
		statements = append(statements, renderStmts...)
		diagnostics = append(diagnostics, renderDiags...)
	}

	return statements, diagnostics
}

// generatePartialRenderCall creates the render call for a partial invocation.
//
// Takes invocation (*annotator_dto.PartialInvocation) which provides the details of the
// partial to render.
//
// Returns []goast.Stmt which contains the generated statements for the call.
// Returns []*ast_domain.Diagnostic which contains any issues found during generation.
func (fe *forEmitter) generatePartialRenderCall(
	invocation *annotator_dto.PartialInvocation,
) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	pInfo := partialInfoFromInvocation(invocation)
	return fe.astBuilder.emitPartialRenderCall(pInfo, fe.emitter.AnnotationResult)
}

// generateLoopItemCode creates the code for a single loop item.
//
// A body the optimisation stage hoisted arrives as a wrapper fragment holding the marked
// body, which lowers like any fragment, so each iteration appends the shared static node.
//
// Takes originalNode (*ast_domain.TemplateNode) which is the template node being
// processed.
// Takes parentSliceExpr (goast.Expr) which is the parent slice expression for adding
// results.
//
// Returns []goast.Stmt which contains the loop body statements.
// Returns []*ast_domain.Diagnostic which contains any errors found during code creation.
func (fe *forEmitter) generateLoopItemCode(
	ctx context.Context,
	originalNode *ast_domain.TemplateNode,
	parentSliceExpr goast.Expr,
) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	tempNode := fe.prepareLoopItemNode(originalNode)

	emitCtx := newNodeEmissionContext(nodeEmissionParams{
		Node:                  tempNode,
		ParentSliceExpression: parentSliceExpr,
		Index:                 0,
		Siblings:              []*ast_domain.TemplateNode{tempNode},
		PartialScopeID:        fe.currentPartialScopeID,
		MainComponentScope:    fe.currentMainComponentScope,
	})
	statements, _, diagnostics := fe.astBuilder.emitNode(ctx, emitCtx)
	return statements, diagnostics
}

// prepareLoopItemNode creates a clone of the node with loop directives removed.
//
// Takes originalNode (*ast_domain.TemplateNode) which is the node to clone.
//
// Returns *ast_domain.TemplateNode which is the cloned node without loop or conditional
// directives but with the original children preserved.
func (*forEmitter) prepareLoopItemNode(originalNode *ast_domain.TemplateNode) *ast_domain.TemplateNode {
	tempNode := originalNode.Clone()
	tempNode.SetDirective(ast_domain.DirectiveFor, nil)
	tempNode.SetDirective(ast_domain.DirectiveIf, nil)
	tempNode.Children = originalNode.Children
	return tempNode
}

// buildMapLoopBody creates the statements for the loop body when iterating over a map
// with sorted keys.
//
// Takes node (*ast_domain.TemplateNode) which is the template node to process.
// Takes forExpr (*ast_domain.ForInExpression) which holds the loop variable details.
// Takes mapGoExpr (goast.Expr) which is the Go expression for the map.
// Takes parentSliceExpr (goast.Expr) which is the parent slice to append to.
// Takes keyVarName (string) which is the variable each sorted key is bound to, shared
// with the range clause so the item lookup never reads an unbound key.
//
// Returns []goast.Stmt which contains the loop body statements.
// Returns []*ast_domain.Diagnostic which contains any issues found.
func (fe *forEmitter) buildMapLoopBody(
	ctx context.Context,
	node *ast_domain.TemplateNode,
	forExpr *ast_domain.ForInExpression,
	mapGoExpr goast.Expr,
	parentSliceExpr goast.Expr,
	keyVarName string,
) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	var bodyStmts []goast.Stmt

	isItemUsed := forExpr.ItemVariable != nil && ast_domain.LoopBodyUsesNames(node, []string{forExpr.ItemVariable.Name})
	if isItemUsed {
		bodyStmts = append(bodyStmts, defineAndAssign(forExpr.ItemVariable.Name, &goast.IndexExpr{
			X:     mapGoExpr,
			Index: cachedIdent(keyVarName),
		}))
	}

	nodeCreationStmts, nodeDiags := fe.buildLoopBody(ctx, node, parentSliceExpr)
	bodyStmts = append(bodyStmts, nodeCreationStmts...)

	return bodyStmts, nodeDiags
}

// buildMapKeyExtraction emits statements that collect and sort map keys.
//
// Predeclared string and numeric keys sort directly. Other keys and named maps whose key
// type is unknown use runtime.SortedMapKeys.
//
// Takes mapGoExpr (goast.Expr) which evaluates to the map.
// Takes keyType (goast.Expr) which specifies the key type when known.
//
// Returns []goast.Stmt which extracts keys in sorted order.
func (fe *forEmitter) buildMapKeyExtraction(mapGoExpr goast.Expr, keyType goast.Expr) []goast.Stmt {
	sortedKeysVar := cachedIdent("sortedKeys")
	if keyType == nil || (!isStringType(keyType) && !isOrderedNumericKeyType(keyType)) {
		return []goast.Stmt{defineAndAssign(sortedKeysVar.Name, callHelper(helperSortedMapKeys, mapGoExpr))}
	}
	makeKeysStmt := defineAndAssign(sortedKeysVar.Name, &goast.CallExpr{
		Fun:  cachedIdent(MakeFuncName),
		Args: []goast.Expr{&goast.ArrayType{Elt: keyType}, intLit(0), &goast.CallExpr{Fun: cachedIdent("len"), Args: []goast.Expr{mapGoExpr}}},
	})
	extractKeysLoop := &goast.RangeStmt{
		Key:  cachedIdent("k"),
		Tok:  token.DEFINE,
		X:    mapGoExpr,
		Body: &goast.BlockStmt{List: []goast.Stmt{appendToSlice(sortedKeysVar, cachedIdent("k"))}},
	}
	statements := []goast.Stmt{makeKeysStmt, extractKeysLoop}
	switch {
	case isStringType(keyType):
		statements = append(statements, &goast.ExprStmt{
			X: &goast.CallExpr{
				Fun:  &goast.SelectorExpr{X: cachedIdent("sort"), Sel: cachedIdent("Strings")},
				Args: []goast.Expr{sortedKeysVar},
			},
		})
	case isOrderedNumericKeyType(keyType):
		statements = append(statements, fe.buildNumericKeySort(sortedKeysVar))
	}
	return statements
}

// buildNumericKeySort builds `slices.Sort(sortedKeys)` so a map with numeric keys renders
// in a deterministic order on every request, including total ordering for floating-point
// NaN values.
//
// Takes sortedKeysVar (*goast.Ident) which names the key slice.
//
// Returns goast.Stmt which is the sort call.
func (fe *forEmitter) buildNumericKeySort(sortedKeysVar *goast.Ident) goast.Stmt {
	const slicesPackage = "slices"
	slicesAlias := slicesPackage
	if fe.emitter != nil && fe.emitter.ctx != nil {
		fe.emitter.addImport(slicesPackage, slicesPackage)
		if resolved := fe.emitter.getImportAlias(slicesPackage); resolved != "" {
			slicesAlias = resolved
		}
	}
	return &goast.ExprStmt{X: &goast.CallExpr{
		Fun:  &goast.SelectorExpr{X: cachedIdent(slicesAlias), Sel: cachedIdent("Sort")},
		Args: []goast.Expr{sortedKeysVar},
	}}
}

// sourcePath returns the current component source path when an emitter is attached.
//
// Returns string which holds the component source path or an empty string without an
// emitter.
func (fe *forEmitter) sourcePath() string {
	if fe.emitter == nil {
		return ""
	}
	return fe.emitter.config.SourcePath
}

// isOrderedNumericKeyType reports whether a map key type is a predeclared integer or
// float type, which can be ordered with <.
//
// Takes keyType (goast.Expr) which is the map's key type.
//
// Returns bool which is true for a predeclared numeric type.
func isOrderedNumericKeyType(keyType goast.Expr) bool {
	identifier, isIdent := keyType.(*goast.Ident)
	if !isIdent {
		return false
	}
	switch typefacts.BasicKind(identifier.Name) {
	case typefacts.KindSignedInteger, typefacts.KindUnsignedInteger, typefacts.KindFloat:
		return true
	default:
		return false
	}
}

// newForEmitter creates a new emitter for p-for loops.
//
// Takes emitter (*emitter) which provides the base emitter functions.
// Takes expressionEmitter (ExpressionEmitter) which handles expression output.
// Takes astBuilder (astBuilderPort) which builds AST nodes.
//
// Returns *forEmitter which is the configured loop emitter ready for use.
func newForEmitter(emitter *emitter, expressionEmitter ExpressionEmitter, astBuilder astBuilderPort) *forEmitter {
	return &forEmitter{
		emitter:                   emitter,
		expressionEmitter:         expressionEmitter,
		astBuilder:                astBuilder,
		currentPartialScopeID:     "",
		currentMainComponentScope: "",
	}
}

// isInvocationLoopDependentRecursive checks if an invocation depends on loop variables.
// This can be direct (through its props) or indirect (through its dependencies, such as a
// nested partial whose parent is inside a p-for loop).
//
// Takes invocation (*annotator_dto.PartialInvocation) which is the invocation to check.
// Takes invocationsByKey (map[string]*annotator_dto.PartialInvocation) which maps
// invocation keys to their invocations for looking up dependencies.
// Takes visited (map[string]bool) which tracks invocation keys that have already been
// checked to prevent infinite recursion in circular dependencies.
//
// Returns bool which is true if any passed prop depends on a loop variable, or if any
// dependency depends on a loop variable.
func isInvocationLoopDependentRecursive(
	invocation *annotator_dto.PartialInvocation,
	invocationsByKey map[string]*annotator_dto.PartialInvocation,
	visited map[string]bool,
) bool {
	if visited[invocation.InvocationKey] {
		return false
	}
	visited[invocation.InvocationKey] = true

	for _, propVal := range invocation.PassedProps {
		if propVal.IsLoopDependent {
			return true
		}
	}

	for _, depKey := range invocation.DependsOn {
		depInvocation, ok := invocationsByKey[depKey]
		if !ok {
			continue
		}
		if isInvocationLoopDependentRecursive(depInvocation, invocationsByKey, visited) {
			return true
		}
	}

	return false
}

// rangeStatement builds a range loop over a collection that binds the given key and value
// names, and binds neither when both are blank, since Go rejects `for _, _ := range`.
//
// Takes key (string) which is the key variable name or the blank identifier.
// Takes value (string) which is the value variable name or the blank identifier.
// Takes collection (goast.Expr) which is the ranged expression.
// Takes body ([]goast.Stmt) which is the loop body.
//
// Returns *goast.RangeStmt which is the loop.
func rangeStatement(key, value string, collection goast.Expr, body []goast.Stmt) *goast.RangeStmt {
	statement := &goast.RangeStmt{X: collection, Body: &goast.BlockStmt{List: body}}
	if key == BlankIdentifier && value == BlankIdentifier {
		return statement
	}
	statement.Key, statement.Value, statement.Tok = cachedIdent(key), cachedIdent(value), token.DEFINE
	return statement
}

// isMapCollection checks whether a p-for expression iterates a map.
//
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which describes the collection.
//
// Returns bool which reports whether the type is a map literal or a named map.
func isMapCollection(annotation *ast_domain.GoGeneratorAnnotation) bool {
	if annotation == nil {
		return false
	}
	if annotation.CollectionKind == ast_domain.CollectionMap {
		return true
	}
	if annotation.ResolvedType == nil {
		return false
	}
	_, isMapLiteralType := annotation.ResolvedType.TypeExpression.(*goast.MapType)
	return isMapLiteralType
}
