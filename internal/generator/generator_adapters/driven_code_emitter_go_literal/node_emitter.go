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
	"slices"
	"strings"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_dto"
)

const (
	// fieldNodeType is the field name that stores the node type in the AST struct.
	fieldNodeType = "NodeType"

	// fieldTagName is the field name for a node's tag name in the AST.
	fieldTagName = "TagName"

	// fieldTextContent is the AST field name for a node's text content.
	fieldTextContent = "TextContent"

	// fieldTextContentWriter is the struct field name for the text content writer.
	fieldTextContentWriter = "TextContentWriter"

	// fieldInnerHTML is the field name for setting a node's inner HTML content.
	fieldInnerHTML = "InnerHTML"

	// fieldAttributes is the field name for accessing node attributes.
	fieldAttributes = "Attributes"

	// fieldAttributeWriters is the field name for the attribute writers slice.
	fieldAttributeWriters = "AttributeWriters"

	// fieldChildren is the field name for accessing child elements of a node.
	fieldChildren = "Children"

	// fieldDirModel is the field name for the model directive.
	fieldDirModel = "DirModel"

	// fieldDirScaffold is the field name for accessing the scaffold directive.
	fieldDirScaffold = "DirScaffold"

	// runtimePackageName is the package name used when building AST references to the
	// generated runtime code.
	runtimePackageName = annotator_dto.CodegenRuntimeQualifier

	// arenaVarName is the variable name for the RenderArena used for pooled allocations.
	arenaVarName = "arena"

	// facadePackageName is the package name for the Piko facade in generated code.
	facadePackageName = annotator_dto.CodegenFacadeQualifier

	// maxCollectionInitStmts is the pre-allocation capacity for collection initialiser
	// statements (Attributes, AttributeWriters, Children).
	maxCollectionInitStmts = 3
)

// nodeEmitter generates Go AST statements to build a single dynamic
// ast_domain.TemplateNode at runtime. It delegates to attributeEmitter for attributes and
// astBuilder for child nodes.
type nodeEmitter struct {
	// emitter holds shared state and helper methods for code generation.
	emitter *emitter

	// expressionEmitter converts template expressions into Go AST expressions.
	expressionEmitter ExpressionEmitter

	// attributeEmitter creates attribute code for template nodes.
	attributeEmitter attributeEmitterPort

	// astBuilder provides access to the AST builder for emitting child nodes. Uses an
	// interface to break a circular dependency between types.
	astBuilder astBuilderPort
}

// getPartialScopeID returns the HashedName of the current component for CSS scoping.
// Works for both pages and partials.
//
// Returns string which is the hashed name, or empty if the main component cannot be
// found.
func (ne *nodeEmitter) getPartialScopeID() string {
	mainComp, err := generator_domain.GetMainComponent(ne.emitter.AnnotationResult)
	if err != nil {
		return ""
	}
	return mainComp.HashedName
}

// emit generates Go code for a template node and is the main entry point for this
// emitter.
//
// Takes node (*ast_domain.TemplateNode) which specifies the template node to process.
// Takes partialScopeID (string) which is the scope chain the node's parent hands its
// children. The attribute plan derives the node's own scope from it.
//
// Returns string which is the temporary variable name for the emitted node.
// Returns []goast.Stmt which contains the generated Go statements.
// Returns []*ast_domain.Diagnostic which contains any diagnostics found.
func (ne *nodeEmitter) emit(ctx context.Context, node *ast_domain.TemplateNode, partialScopeID string) (string, []goast.Stmt, []*ast_domain.Diagnostic) {
	statements := make([]goast.Stmt, 0, StatementSliceCapacity)
	var allDiags []*ast_domain.Diagnostic
	tempVarName := ne.emitter.nextTempName()
	tempVarIdent := cachedIdent(tempVarName)
	plan := ne.emitter.attributePlanOf(node, partialScopeID)

	statements = append(statements,
		ne.emitter.sourceMappingStmt(node),
		defineAndAssign(tempVarName, &goast.CallExpr{
			Fun: &goast.SelectorExpr{X: cachedIdent(arenaVarName), Sel: cachedIdent("GetNode")},
		}))

	basicStmts, basicDiags := ne.emitBasicProperties(tempVarIdent, node)
	statements = append(statements, basicStmts...)
	allDiags = append(allDiags, basicDiags...)

	var hasContentDirective bool
	var loopInfoByIndex map[int]*LoopIterableInfo

	if node.NodeType == ast_domain.NodeElement || node.NodeType == ast_domain.NodeFragment {
		extractStmts, loopInfo, extractDiags := ne.extractLoopIterables(node.Children)
		statements = append(statements, extractStmts...)
		allDiags = append(allDiags, extractDiags...)
		loopInfoByIndex = loopInfo

		elemStmts, elemDiags, hasContent := ne.emitElementSpecificCode(tempVarIdent, node, loopInfoByIndex, &plan)
		statements = append(statements, elemStmts...)
		allDiags = append(allDiags, elemDiags...)
		hasContentDirective = hasContent
	}

	if !hasContentDirective && node.NodeType != ast_domain.NodeText {
		childStmts, childDiags := ne.emitChildren(ctx, tempVarIdent, node, loopInfoByIndex, ne.emitter.childContextScopeID(node, plan.ScopeID))
		statements = append(statements, childStmts...)
		allDiags = append(allDiags, childDiags...)
	}

	return tempVarName, statements, allDiags
}

// emitElementSpecificCode handles all element and fragment-specific code generation.
//
// Takes tempVarIdent (*goast.Ident) which is the identifier for the temporary variable
// holding the element.
// Takes node (*ast_domain.TemplateNode) which is the template node to generate code for.
// Takes loopInfoByIndex (map[int]*LoopIterableInfo) which contains pre-extracted loop
// iterable info for p-for children, enabling accurate child slice capacity calculation.
// Takes plan (*midend_dto.AttributePlan) which is the node's attribute plan.
//
// Returns []goast.Stmt which contains the generated statements.
// Returns []*ast_domain.Diagnostic which contains any diagnostics encountered.
// Returns bool which indicates whether the node has a content directive.
func (ne *nodeEmitter) emitElementSpecificCode(
	tempVarIdent *goast.Ident,
	node *ast_domain.TemplateNode,
	loopInfoByIndex map[int]*LoopIterableInfo,
	plan *midend_dto.AttributePlan,
) ([]goast.Stmt, []*ast_domain.Diagnostic, bool) {
	statements := make([]goast.Stmt, 0, StatementSliceCapacity)
	allDiags := make([]*ast_domain.Diagnostic, 0, defaultDiagnosticCapacity)

	initStmts, slotsToEmit := ne.emitCollectionInitialisers(tempVarIdent, node, loopInfoByIndex, plan)
	statements = append(statements, initStmts...)

	attributeStatements, attributeDiagnostics := ne.attributeEmitter.emitSlots(tempVarIdent, node, slotsToEmit)
	statements = append(statements, attributeStatements...)
	allDiags = append(allDiags, attributeDiagnostics...)

	miscStmts, miscDiags := ne.emitMiscDirectives(tempVarIdent, node)
	statements = append(statements, miscStmts...)
	allDiags = append(allDiags, miscDiags...)

	hasContentDirective, contentStmts, contentDiags := ne.emitContentDirectives(tempVarIdent, node)
	statements = append(statements, contentStmts...)
	allDiags = append(allDiags, contentDiags...)

	return statements, allDiags, hasContentDirective
}

// emitChildren creates Go statements to emit all child nodes.
//
// Takes tempVarIdent (*goast.Ident) which is the temporary variable for the parent node.
// Takes node (*ast_domain.TemplateNode) which is the parent node whose children will be
// emitted.
// Takes loopInfoByIndex (map[int]*LoopIterableInfo) which holds loop data for p-for
// children. This is used by the node emission context in for_emitter.
// Takes partialScopeID (string) which is the scope chain the node hands its children.
//
// Returns []goast.Stmt which holds the generated statements for all children.
// Returns []*ast_domain.Diagnostic which holds any problems found during emission.
func (ne *nodeEmitter) emitChildren(
	ctx context.Context,
	tempVarIdent *goast.Ident,
	node *ast_domain.TemplateNode,
	loopInfoByIndex map[int]*LoopIterableInfo,
	partialScopeID string,
) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	statements := make([]goast.Stmt, 0, len(node.Children)*estimatedStmtsPerChild)
	var allDiags []*ast_domain.Diagnostic
	childSliceExpr := &goast.SelectorExpr{X: tempVarIdent, Sel: cachedIdent(fieldChildren)}

	i := 0
	for i < len(node.Children) {
		child := node.Children[i]
		if ctx.Err() != nil {
			diagnostic := ast_domain.NewDiagnostic(ast_domain.Warning, "Code generation cancelled.", "", child.Location, "")
			allDiags = append(allDiags, diagnostic)
			return statements, allDiags
		}

		childCtx := newNodeEmissionContext(nodeEmissionParams{
			Node:                  child,
			ParentSliceExpression: childSliceExpr,
			Index:                 i,
			Siblings:              node.Children,
			PartialScopeID:        partialScopeID,
			MainComponentScope:    ne.getPartialScopeID(),
		})

		if loopInfoByIndex != nil {
			if loopInfo, ok := loopInfoByIndex[i]; ok {
				childCtx.loopIterInfo = loopInfo
			}
		}

		childStmts, nodesConsumed, childDiags := ne.astBuilder.emitNode(ctx, childCtx)
		statements = append(statements, childStmts...)
		allDiags = append(allDiags, childDiags...)
		i += nodesConsumed
	}

	return statements, allDiags
}

// emitBasicProperties generates code to set simple fields like NodeType and TagName, and
// handles the logic for simple TextContent or complex RichText.
//
// Takes nodeVar (*goast.Ident) which identifies the node variable in the AST.
// Takes node (*ast_domain.TemplateNode) which provides the template node data.
//
// Returns []goast.Stmt which contains the generated assignment statements.
// Returns []*ast_domain.Diagnostic which contains any diagnostics from text content
// emission.
func (ne *nodeEmitter) emitBasicProperties(nodeVar *goast.Ident, node *ast_domain.TemplateNode) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	statements := []goast.Stmt{emitNodeType(nodeVar, node)}

	if node.TagName == "piko:element" {
		tagStmts, tagDiags := ne.emitPikoElementTagName(nodeVar, node)
		statements = append(statements, tagStmts...)
		textStmts, textDiags := ne.emitTextContent(nodeVar, node)
		statements = append(statements, textStmts...)
		return statements, append(tagDiags, textDiags...)
	}

	if node.TagName != "" {
		statements = append(statements, emitTagName(nodeVar, node.TagName))
	}

	textStmts, textDiags := ne.emitTextContent(nodeVar, node)
	statements = append(statements, textStmts...)

	return statements, textDiags
}

// emitPikoElementTagName compiles the dynamic :is expression on a <piko:element> node and
// emits a validated TagName assignment with runtime diagnostics for invalid targets.
//
// Takes nodeVar (*goast.Ident) which is the node variable to assign to.
// Takes node (*ast_domain.TemplateNode) which is the piko:element node.
//
// Returns []goast.Stmt which contains the generated statements.
// Returns []*ast_domain.Diagnostic which contains any compile-time issues.
func (ne *nodeEmitter) emitPikoElementTagName(nodeVar *goast.Ident, node *ast_domain.TemplateNode) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	var isAttr *ast_domain.DynamicAttribute
	for i := range node.DynamicAttributes() {
		if strings.EqualFold(node.DynamicAttributes()[i].Name, "is") {
			isAttr = &node.DynamicAttributes()[i]
			break
		}
	}
	if isAttr == nil {
		return nil, nil
	}

	valExpr, prereqStmts, expressionDiagnostics := ne.expressionEmitter.emit(isAttr.Expression)

	ann := isAttr.GoAnnotations
	if ann == nil {
		ann = analysis.AnnotationFromExpression(isAttr.Expression)
	}

	stringExpr := &goast.CallExpr{
		Fun:  &goast.SelectorExpr{X: cachedIdent("fmt"), Sel: cachedIdent("Sprint")},
		Args: []goast.Expr{valExpr},
	}

	sourcePath := ""
	if ann != nil && ann.OriginalSourcePath != nil {
		sourcePath = ne.emitter.computeRelativePath(*ann.OriginalSourcePath)
	}

	validateCall := &goast.CallExpr{
		Fun: &goast.SelectorExpr{X: cachedIdent(runtimePackageName), Sel: cachedIdent("ValidatePikoElementTagName")},
		Args: []goast.Expr{
			stringExpr,
			cachedIdent(DiagnosticsVarName),
			strLit(sourcePath),
			strLit(isAttr.RawExpression),
			intLit(int(isAttr.Location.Line)),
			intLit(int(isAttr.Location.Column)),
		},
	}

	assignStmt := &goast.AssignStmt{
		Lhs: []goast.Expr{
			&goast.SelectorExpr{X: nodeVar, Sel: cachedIdent(fieldTagName)},
			cachedIdent(DiagnosticsVarName),
		},
		Tok: token.ASSIGN,
		Rhs: []goast.Expr{validateCall},
	}

	prereqStmts = append(prereqStmts, assignStmt)
	return prereqStmts, expressionDiagnostics
}

// emitTextContent outputs either rich text or plain text content.
//
// Takes nodeVar (*goast.Ident) which is the node variable to assign to.
// Takes node (*ast_domain.TemplateNode) which holds the template node data.
//
// Returns []goast.Stmt which contains the generated statements, or nil if there is no
// text content.
// Returns []*ast_domain.Diagnostic which contains any issues found during rich text
// processing.
func (ne *nodeEmitter) emitTextContent(nodeVar *goast.Ident, node *ast_domain.TemplateNode) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	if len(node.RichText()) > 0 {
		return ne.emitRichText(nodeVar, node)
	}

	if node.TextContent == "" {
		return nil, nil
	}

	return []goast.Stmt{emitStaticTextContent(nodeVar, node.TextContent)}, nil
}

// buildRichTextWriter generates code that writes a node's RichText into an arena
// DirectWriter, escaping expressions at render time.
//
// Takes node (*ast_domain.TemplateNode) which contains the RichText parts to process.
//
// Returns *goast.Ident which is the writer variable.
// Returns []goast.Stmt which builds the writer.
// Returns []*ast_domain.Diagnostic which contains any errors found while processing the
// RichText parts.
func (ne *nodeEmitter) buildRichTextWriter(node *ast_domain.TemplateNode) (*goast.Ident, []goast.Stmt, []*ast_domain.Diagnostic) {
	dwIdent := cachedIdent(ne.emitter.nextTempName())

	var allDiags []*ast_domain.Diagnostic

	statements := []goast.Stmt{defineAndAssign(dwIdent.Name, &goast.CallExpr{
		Fun: &goast.SelectorExpr{X: cachedIdent(arenaVarName), Sel: cachedIdent("GetDirectWriter")},
	})}

	for _, part := range node.RichText() {
		partStmts, partDiags := ne.emitRichTextPartToWriter(dwIdent, part)
		statements = append(statements, partStmts...)
		allDiags = append(allDiags, partDiags...)
	}

	return dwIdent, statements, allDiags
}

// emitRichText generates code to render RichText with mixed expressions. It uses
// DirectWriter for efficient rendering with HTML escaping at render time.
//
// Takes nodeVar (*goast.Ident) which identifies the node variable to assign the writer
// to.
// Takes node (*ast_domain.TemplateNode) which contains the RichText parts to process.
//
// Returns []goast.Stmt which contains the generated statements for rendering.
// Returns []*ast_domain.Diagnostic which contains any errors found while processing the
// RichText parts.
func (ne *nodeEmitter) emitRichText(nodeVar *goast.Ident, node *ast_domain.TemplateNode) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	dwIdent, statements, allDiags := ne.buildRichTextWriter(node)

	statements = append(statements, &goast.AssignStmt{
		Lhs: []goast.Expr{&goast.SelectorExpr{X: nodeVar, Sel: cachedIdent(fieldTextContentWriter)}},
		Tok: token.ASSIGN,
		Rhs: []goast.Expr{dwIdent},
	})

	return statements, allDiags
}

// emitRichTextPartToWriter emits a single RichText part to a DirectWriter.
//
// Literal parts use AppendString (trusted developer content, no escaping needed).
// Expression parts use AppendEscapeString for safety unless known to be safe types.
//
// Takes dwIdent (*goast.Ident) which identifies the DirectWriter variable.
// Takes part (ast_domain.TextPart) which is the text part to emit.
//
// Returns []goast.Stmt which contains the append statements for the text part.
// Returns []*ast_domain.Diagnostic which contains any issues found during emission.
func (ne *nodeEmitter) emitRichTextPartToWriter(dwIdent *goast.Ident, part ast_domain.TextPart) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	if part.IsLiteral {
		return []goast.Stmt{&goast.ExprStmt{X: &goast.CallExpr{
			Fun:  &goast.SelectorExpr{X: dwIdent, Sel: cachedIdent("AppendString")},
			Args: []goast.Expr{strLit(part.Literal)},
		}}}, nil
	}

	statements := make([]goast.Stmt, 0, smallEmissionStatementCapacity)
	diagnostics := make([]*ast_domain.Diagnostic, 0, 2)

	partGoExpr, partPrereqs, partDiags := ne.expressionEmitter.emit(part.Expression)
	statements = append(statements, partPrereqs...)
	diagnostics = append(diagnostics, partDiags...)

	partGoExpr = ne.expressionEmitter.valueToString(partGoExpr, part.GoAnnotations)

	if shouldSkipEscaping(part.GoAnnotations) {
		statements = append(statements, appendMarkupFree(dwIdent, partGoExpr))
	} else {
		statements = append(statements, &goast.ExprStmt{X: &goast.CallExpr{
			Fun:  &goast.SelectorExpr{X: dwIdent, Sel: cachedIdent("AppendEscapeString")},
			Args: []goast.Expr{partGoExpr},
		}})
	}

	return statements, diagnostics
}

// emitCollectionInitialisers sizes pooled slices for a node and shares static attribute
// slices when possible.
//
// Takes nodeVar (*goast.Ident) which is the node variable.
// Takes node (*ast_domain.TemplateNode) which provides the template structure.
// Takes loopInfoByIndex (map[int]*LoopIterableInfo) which maps loop indices to their
// iterable information for dynamic capacity calculation.
// Takes plan (*midend_dto.AttributePlan) which is the node's attribute plan.
//
// Returns []goast.Stmt which contains the slice initialisation statements.
// Returns []midend_dto.AttributeSlot which holds the slots still to emit as code.
func (ne *nodeEmitter) emitCollectionInitialisers(
	nodeVar *goast.Ident,
	node *ast_domain.TemplateNode,
	loopInfoByIndex map[int]*LoopIterableInfo,
	plan *midend_dto.AttributePlan,
) ([]goast.Stmt, []midend_dto.AttributeSlot) {
	statements, slotsToEmit := ne.emitAttributeInitialisers(nodeVar, node, plan)

	childCapacityExpr := ne.calculateChildCapacityExpr(node, loopInfoByIndex)
	if childCapacityExpr != nil {
		statements = append(statements, ne.createPooledSliceStmtsDynamic(nodeVar, fieldChildren, "GetChildSlice", childCapacityExpr)...)
	}

	return statements, slotsToEmit
}

// emitAttributeInitialisers sets up shared or pooled attributes and pooled writers.
//
// Takes nodeVar (*goast.Ident) which is the node variable.
// Takes node (*ast_domain.TemplateNode) which is the node.
// Takes plan (*midend_dto.AttributePlan) which is the node's attribute plan.
//
// Returns []goast.Stmt which holds the initialisation statements.
// Returns []midend_dto.AttributeSlot which are the slots still to emit.
func (ne *nodeEmitter) emitAttributeInitialisers(
	nodeVar *goast.Ident,
	node *ast_domain.TemplateNode,
	plan *midend_dto.AttributePlan,
) ([]goast.Stmt, []midend_dto.AttributeSlot) {
	statements := make([]goast.Stmt, 0, maxCollectionInitStmts)
	slotsToEmit := plan.Slots

	if canShareStaticSlice(plan, node.NodeType) && ne.emitter.staticEmitter != nil {
		statements = append(statements, createStaticSliceAssignment(nodeVar, fieldAttributes, ne.emitter.staticEmitter.registerStaticAttributes(node, plan.StaticEntries())))
		slotsToEmit = plan.RenderTimeSlots()
		ne.emitter.stats.staticAttributeSlices.Add(1)
	} else if capacity := attributeCapacity(plan); capacity > 0 {
		statements = append(statements, ne.createPooledSliceStmts(nodeVar, fieldAttributes, "GetAttrSlice", capacity)...)
		ne.emitter.stats.pooledAttributeSlices.Add(1)
	}

	if plan.WriterCount > 0 {
		statements = append(statements, ne.createPooledSliceStmts(nodeVar, fieldAttributeWriters, "GetAttrWriterSlice", plan.WriterCount)...)
	}

	return statements, slotsToEmit
}

// calculateChildCapacityExpr builds the capacity expression for a children slice. Returns
// nil if there are no children, a static integer literal if all children are static, or a
// dynamic expression that sums the static count with len calls for each loop iterable.
//
// Takes node (*ast_domain.TemplateNode) which contains the children to count.
// Takes loopInfoByIndex (map[int]*LoopIterableInfo) which maps child indices to their
// loop iterable information.
//
// Returns goast.Expr which is the capacity expression, or nil if there are no children.
func (*nodeEmitter) calculateChildCapacityExpr(
	node *ast_domain.TemplateNode,
	loopInfoByIndex map[int]*LoopIterableInfo,
) goast.Expr {
	numChildren := len(node.Children)
	if numChildren == 0 {
		return nil
	}

	if len(loopInfoByIndex) == 0 {
		return intLit(numChildren)
	}

	staticCount := 0
	for i := range node.Children {
		if _, hasLoopInfo := loopInfoByIndex[i]; !hasLoopInfo {
			staticCount++
		}
	}

	var expression goast.Expr
	if staticCount > 0 {
		expression = intLit(staticCount)
	}

	sortedIdxs := make([]int, 0, len(loopInfoByIndex))
	for index := range loopInfoByIndex {
		sortedIdxs = append(sortedIdxs, index)
	}
	slices.Sort(sortedIdxs)

	for _, index := range sortedIdxs {
		loopInfo := loopInfoByIndex[index]
		lenCall := &goast.CallExpr{
			Fun:  cachedIdent("len"),
			Args: []goast.Expr{cachedIdent(loopInfo.VarName)},
		}

		if expression == nil {
			expression = lenCall
		} else {
			expression = &goast.BinaryExpr{
				X:  expression,
				Op: token.ADD,
				Y:  lenCall,
			}
		}
	}

	return expression
}

// extractLoopIterables scans children for p-for directives and extracts their collection
// expressions to variables. This enables accurate child slice capacity calculation and
// guarantees collection expressions (which may be method calls) are only evaluated once.
//
// Takes children ([]*ast_domain.TemplateNode) which contains the child nodes to scan for
// p-for directives.
//
// Returns extractStmts ([]goast.Stmt) which contains assignment statements like
// `loopIter_1 := pageData.Items`.
// Returns loopInfoByIndex (map[int]*LoopIterableInfo) which maps child index to
// LoopIterableInfo for children with p-for directives.
// Returns diagnostics ([]*ast_domain.Diagnostic) which contains any diagnostics from
// expression emission.
func (ne *nodeEmitter) extractLoopIterables(
	children []*ast_domain.TemplateNode,
) (extractStmts []goast.Stmt, loopInfoByIndex map[int]*LoopIterableInfo, diagnostics []*ast_domain.Diagnostic) {
	loopInfoByIndex = make(map[int]*LoopIterableInfo)

	for i, child := range children {
		if child.GetDirective(ast_domain.DirectiveFor) == nil {
			continue
		}

		forExpr, ok := child.GetDirective(ast_domain.DirectiveFor).Expression.(*ast_domain.ForInExpression)
		if !ok {
			continue
		}

		varName := ne.emitter.nextLoopIterName()

		collGoExpr, prereqStmts, collDiags := ne.expressionEmitter.emit(forExpr.Collection)
		extractStmts = append(extractStmts, prereqStmts...)
		diagnostics = append(diagnostics, collDiags...)

		extractStmts = append(extractStmts, defineAndAssign(varName, collGoExpr))

		collAnn := analysis.AnnotationFromExpression(forExpr.Collection)
		isNillable := collAnn == nil || isNillableType(collAnn.ResolvedType)

		loopInfoByIndex[i] = &LoopIterableInfo{
			VarName:              varName,
			CollectionExpression: collGoExpr,
			CollectionAnn:        collAnn,
			IsNillable:           isNillable,
		}
	}

	return extractStmts, loopInfoByIndex, diagnostics
}

// createPooledSliceStmts creates statements that retrieve a slice from the arena and
// assign it to a node field.
//
// Generates code like: _, sliceVar := arena.GetAttrSlice(capacity) nodeVar.Attributes =
// sliceVar
//
// Takes nodeVar (*goast.Ident) which is the variable to assign the slice to.
// Takes fieldName (string) which is the field name on the node variable.
// Takes poolFunc (string) which is the arena pool function name to call.
// Takes capacity (int) which is the initial capacity for the pooled slice.
//
// Returns []goast.Stmt which contains the built statements.
func (ne *nodeEmitter) createPooledSliceStmts(nodeVar *goast.Ident, fieldName string, poolFunc string, capacity int) []goast.Stmt {
	return ne.createPooledSliceStmtsDynamic(nodeVar, fieldName, poolFunc, intLit(capacity))
}

// createPooledSliceStmtsDynamic creates assignment statements that get a pooled slice
// with a dynamic capacity from the arena.
//
// Generates code like: _, sliceVar := arena.GetChildSlice(staticCount + len(loopIter_1))
// nodeVar.Children = sliceVar The arena handles all slice lifecycle management internally
// - no pool pointer tracking is needed on the node.
//
// Takes nodeVar (*goast.Ident) which is the variable to assign the slice to.
// Takes fieldName (string) which is the field name on the node variable.
// Takes poolFunc (string) which is the arena pool function to call.
// Takes capacityExpr (goast.Expr) which is the expression for the slice size.
//
// Returns []goast.Stmt which contains the generated statements.
func (ne *nodeEmitter) createPooledSliceStmtsDynamic(nodeVar *goast.Ident, fieldName string, poolFunc string, capacityExpr goast.Expr) []goast.Stmt {
	sliceVarName := ne.emitter.nextTempName() + "Slice"
	sliceVar := cachedIdent(sliceVarName)

	defineStmt := &goast.AssignStmt{
		Lhs: []goast.Expr{cachedIdent("_"), sliceVar},
		Tok: token.DEFINE,
		Rhs: []goast.Expr{&goast.CallExpr{
			Fun: &goast.SelectorExpr{
				X:   cachedIdent(arenaVarName),
				Sel: cachedIdent(poolFunc),
			},
			Args: []goast.Expr{capacityExpr},
		}},
	}

	assignSliceStmt := &goast.AssignStmt{
		Lhs: []goast.Expr{&goast.SelectorExpr{X: nodeVar, Sel: cachedIdent(fieldName)}},
		Tok: token.ASSIGN,
		Rhs: []goast.Expr{sliceVar},
	}

	return []goast.Stmt{defineStmt, assignSliceStmt}
}

// emitContentDirectives handles p-text and p-html directives, which overwrite child
// content.
//
// p-text uses TextContentWriter for zero-allocation rendering with HTML escaping at
// render time. p-html uses InnerHTML directly (no escaping - intentionally raw HTML).
//
// Takes nodeVar (*goast.Ident) which is the variable referencing the DOM node.
// Takes node (*ast_domain.TemplateNode) which contains the directive to emit.
//
// Returns bool which indicates whether a directive was processed.
// Returns []goast.Stmt which contains the generated statements.
// Returns []*ast_domain.Diagnostic which contains any diagnostics raised.
func (ne *nodeEmitter) emitContentDirectives(nodeVar *goast.Ident, node *ast_domain.TemplateNode) (bool, []goast.Stmt, []*ast_domain.Diagnostic) {
	if node.GetDirective(ast_domain.DirectiveText) != nil {
		return ne.emitPTextDirective(nodeVar, node.GetDirective(ast_domain.DirectiveText))
	}
	if node.GetDirective(ast_domain.DirectiveHTML) != nil {
		return ne.emitPHTMLDirective(nodeVar, node.GetDirective(ast_domain.DirectiveHTML))
	}
	return false, nil, nil
}

// emitPTextDirective handles the p-text directive using TextContentWriter for rendering
// without memory allocation.
//
// Takes nodeVar (*goast.Ident) which identifies the target node variable.
// Takes directive (*ast_domain.Directive) which specifies the text directive to emit.
//
// Returns bool which indicates whether the directive was processed.
// Returns []goast.Stmt which contains the generated Go statements.
// Returns []*ast_domain.Diagnostic which holds any issues found during emission.
func (ne *nodeEmitter) emitPTextDirective(nodeVar *goast.Ident, directive *ast_domain.Directive) (bool, []goast.Stmt, []*ast_domain.Diagnostic) {
	valGoExpr, prereqs, expressionDiagnostics := ne.expressionEmitter.emit(directive.Expression)

	dwStmts := ne.buildTextContentWriterStmts(nodeVar, valGoExpr, directive.GoAnnotations)

	if ann := directive.GoAnnotations; ann != nil && ann.ResolvedType != nil && isNillableType(ann.ResolvedType) {
		ifStmt := &goast.IfStmt{
			Cond: &goast.BinaryExpr{X: valGoExpr, Op: token.NEQ, Y: cachedIdent("nil")},
			Body: &goast.BlockStmt{List: dwStmts},
		}
		return true, append(prereqs, ifStmt), expressionDiagnostics
	}

	return true, append(prereqs, dwStmts...), expressionDiagnostics
}

// buildTextContentWriterStmts creates statements that set up a DirectWriter for plain
// text content.
//
// Takes nodeVar (*goast.Ident) which is the AST node to assign the writer to.
// Takes valGoExpr (goast.Expr) which is the value to write.
// Takes ann (*ast_domain.GoGeneratorAnnotation) which controls escaping.
//
// Returns []goast.Stmt which gets a DirectWriter from the pool, adds the value, and
// assigns it to the node.
func (ne *nodeEmitter) buildTextContentWriterStmts(
	nodeVar *goast.Ident,
	valGoExpr goast.Expr,
	ann *ast_domain.GoGeneratorAnnotation,
) []goast.Stmt {
	dwVar := ne.emitter.nextTempName()
	dwIdent := cachedIdent(dwVar)

	stringValExpr := ne.expressionEmitter.valueToString(valGoExpr, ann)

	var appendStatement goast.Stmt = &goast.ExprStmt{X: &goast.CallExpr{
		Fun:  &goast.SelectorExpr{X: dwIdent, Sel: cachedIdent("AppendEscapeString")},
		Args: []goast.Expr{stringValExpr},
	}}
	if shouldSkipEscaping(ann) {
		appendStatement = appendMarkupFree(dwIdent, stringValExpr)
	}

	return []goast.Stmt{
		defineAndAssign(dwVar, &goast.CallExpr{
			Fun: &goast.SelectorExpr{X: cachedIdent(arenaVarName), Sel: cachedIdent("GetDirectWriter")},
		}),
		appendStatement,
		&goast.AssignStmt{
			Lhs: []goast.Expr{&goast.SelectorExpr{X: nodeVar, Sel: cachedIdent(fieldTextContentWriter)}},
			Tok: token.ASSIGN,
			Rhs: []goast.Expr{dwIdent},
		},
	}
}

// emitPHTMLDirective handles the p-html directive by setting InnerHTML with no escaping,
// for use when raw HTML output is intended.
//
// Takes nodeVar (*goast.Ident) which identifies the DOM node variable.
// Takes directive (*ast_domain.Directive) which contains the p-html directive.
//
// Returns bool which indicates whether the directive was handled.
// Returns []goast.Stmt which contains the generated assignment statements.
// Returns []*ast_domain.Diagnostic which contains any diagnostics from expression
// processing.
func (ne *nodeEmitter) emitPHTMLDirective(nodeVar *goast.Ident, directive *ast_domain.Directive) (bool, []goast.Stmt, []*ast_domain.Diagnostic) {
	valGoExpr, prereqStmts, expressionDiagnostics := ne.expressionEmitter.emit(directive.Expression)
	stringValExpr := ne.expressionEmitter.valueToString(valGoExpr, directive.GoAnnotations)

	assignment := &goast.AssignStmt{
		Lhs: []goast.Expr{&goast.SelectorExpr{X: nodeVar, Sel: cachedIdent(fieldInnerHTML)}},
		Tok: token.ASSIGN,
		Rhs: []goast.Expr{stringValExpr},
	}

	if ann := directive.GoAnnotations; ann != nil && ann.ResolvedType != nil && isNillableType(ann.ResolvedType) {
		ifStmt := &goast.IfStmt{
			Cond: &goast.BinaryExpr{X: valGoExpr, Op: token.NEQ, Y: cachedIdent("nil")},
			Body: &goast.BlockStmt{List: []goast.Stmt{assignment}},
		}
		return true, append(prereqStmts, ifStmt), expressionDiagnostics
	}

	return true, append(prereqStmts, assignment), expressionDiagnostics
}

// emitMiscDirectives emits node flags and directives, with p-model before p-scaffold. The
// attribute plan supplies p-ref as a static string.
//
// Takes nodeVar (*goast.Ident) which identifies the node variable to assign to.
// Takes node (*ast_domain.TemplateNode) which provides the template node with directives.
//
// Returns []goast.Stmt which contains the generated assignment statements.
// Returns []*ast_domain.Diagnostic which contains any diagnostics from expression
// emission.
func (ne *nodeEmitter) emitMiscDirectives(nodeVar *goast.Ident, node *ast_domain.TemplateNode) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	statements := make([]goast.Stmt, 0, MiscDirectiveCapacity)
	var allDiags []*ast_domain.Diagnostic
	directives := []struct {
		directive *ast_domain.Directive
		fieldName string
	}{
		{directive: node.GetDirective(ast_domain.DirectiveModel), fieldName: fieldDirModel},
		{directive: node.GetDirective(ast_domain.DirectiveScaffold), fieldName: fieldDirScaffold},
	}

	for _, entry := range directives {
		directive, fieldName := entry.directive, entry.fieldName
		if directive != nil && directive.Expression != nil {
			value, prereqs, diagnostics := ne.expressionEmitter.emit(directive.Expression)
			statements = append(statements, prereqs...)
			allDiags = append(allDiags, diagnostics...)
			assignment := &goast.AssignStmt{
				Lhs: []goast.Expr{&goast.SelectorExpr{X: nodeVar, Sel: cachedIdent(fieldName)}},
				Tok: token.ASSIGN,
				Rhs: []goast.Expr{value},
			}
			statements = append(statements, assignment)
		}
	}

	if node.GoAnnotations != nil && node.GoAnnotations.NeedsCSRF {
		statements = append(statements,
			&goast.AssignStmt{
				Lhs: []goast.Expr{&goast.SelectorExpr{X: nodeVar, Sel: cachedIdent("RuntimeAnnotations")}},
				Tok: token.ASSIGN,
				Rhs: []goast.Expr{&goast.CallExpr{
					Fun: &goast.SelectorExpr{X: cachedIdent(arenaVarName), Sel: cachedIdent("GetRuntimeAnnotation")},
				}},
			},
			&goast.AssignStmt{
				Lhs: []goast.Expr{&goast.SelectorExpr{
					X:   &goast.SelectorExpr{X: nodeVar, Sel: cachedIdent("RuntimeAnnotations")},
					Sel: cachedIdent("NeedsCSRF"),
				}},
				Tok: token.ASSIGN,
				Rhs: []goast.Expr{cachedIdent("true")},
			},
		)
	}
	return statements, allDiags
}

// newNodeEmitter creates a node emitter with the given parts.
//
// Takes emitter (*emitter) which handles writing output.
// Takes expressionEmitter (ExpressionEmitter) which writes expressions.
// Takes attributeEmitter (attributeEmitterPort) which writes attributes.
// Takes astBuilder (astBuilderPort) which builds AST nodes.
//
// Returns *nodeEmitter which is ready to emit nodes.
func newNodeEmitter(emitter *emitter, expressionEmitter ExpressionEmitter, attributeEmitter attributeEmitterPort, astBuilder astBuilderPort) *nodeEmitter {
	return &nodeEmitter{
		emitter:           emitter,
		expressionEmitter: expressionEmitter,
		attributeEmitter:  attributeEmitter,
		astBuilder:        astBuilder,
	}
}

// emitNodeType creates an assignment statement that sets the type field of a node.
//
// Takes nodeVar (*goast.Ident) which is the node variable to assign to.
// Takes node (*ast_domain.TemplateNode) which provides the node type value.
//
// Returns goast.Stmt which is the assignment statement for the node type.
func emitNodeType(nodeVar *goast.Ident, node *ast_domain.TemplateNode) goast.Stmt {
	return &goast.AssignStmt{
		Lhs: []goast.Expr{&goast.SelectorExpr{X: nodeVar, Sel: cachedIdent(fieldNodeType)}},
		Tok: token.ASSIGN,
		Rhs: []goast.Expr{&goast.SelectorExpr{X: cachedIdent(runtimePackageName), Sel: cachedIdent(node.NodeType.String())}},
	}
}

// emitTagName creates an assignment statement that sets the TagName field.
//
// Takes nodeVar (*goast.Ident) which is the variable to assign to.
// Takes tagName (string) which is the tag name value to assign.
//
// Returns goast.Stmt which is the assignment statement for the TagName field.
func emitTagName(nodeVar *goast.Ident, tagName string) goast.Stmt {
	return &goast.AssignStmt{
		Lhs: []goast.Expr{&goast.SelectorExpr{X: nodeVar, Sel: cachedIdent(fieldTagName)}},
		Tok: token.ASSIGN,
		Rhs: []goast.Expr{strLit(tagName)},
	}
}

// emitStaticTextContent creates an assignment statement for static text.
//
// Takes nodeVar (*goast.Ident) which is the variable for the node.
// Takes textContent (string) which is the text to assign, already escaped by the
// optimisation stage.
//
// Returns goast.Stmt which is the assignment statement for the text content.
func emitStaticTextContent(nodeVar *goast.Ident, textContent string) goast.Stmt {
	return &goast.AssignStmt{
		Lhs: []goast.Expr{&goast.SelectorExpr{X: nodeVar, Sel: cachedIdent(fieldTextContent)}},
		Tok: token.ASSIGN,
		Rhs: []goast.Expr{strLit(textContent)},
	}
}

// createStaticSliceAssignment creates an assignment statement that sets a field to a
// package-level static slice variable. Produces code like: nodeVar.fieldName =
// staticVarName.
//
// Takes nodeVar (*goast.Ident) which is the variable to assign to.
// Takes fieldName (string) which is the field name on the node variable.
// Takes staticVarName (string) which is the name of the static variable.
//
// Returns *goast.AssignStmt which is the built assignment statement.
func createStaticSliceAssignment(nodeVar *goast.Ident, fieldName string, staticVarName string) *goast.AssignStmt {
	return &goast.AssignStmt{
		Lhs: []goast.Expr{&goast.SelectorExpr{X: nodeVar, Sel: cachedIdent(fieldName)}},
		Tok: token.ASSIGN,
		Rhs: []goast.Expr{cachedIdent(staticVarName)},
	}
}

// findAttributeValue returns the value of an attribute with the given name.
//
// Takes attributes ([]ast_domain.HTMLAttribute) which is the list to search.
// Takes name (string) which is the attribute name to find.
//
// Returns string which is the attribute value, or empty if not found.
func findAttributeValue(attributes []ast_domain.HTMLAttribute, name string) string {
	for i := range attributes {
		if attributes[i].Name == name {
			return attributes[i].Value
		}
	}
	return ""
}

// appendMarkupFree returns the statement that writes a value needing no escaping to a
// DirectWriter, through the typed append when the value is a strconv conversion, so the
// number is formatted into the output instead of into a string first.
//
// Takes dwVar (*goast.Ident) which is the DirectWriter variable.
// Takes expression (goast.Expr) which is the value as a string expression.
//
// Returns goast.Stmt which is the append statement.
func appendMarkupFree(dwVar *goast.Ident, expression goast.Expr) goast.Stmt {
	if call, ok := expression.(*goast.CallExpr); ok {
		if statement := typedAppend(dwVar, call); statement != nil {
			return statement
		}
	}
	return &goast.ExprStmt{X: &goast.CallExpr{
		Fun:  &goast.SelectorExpr{X: dwVar, Sel: cachedIdent("AppendString")},
		Args: []goast.Expr{expression},
	}}
}
