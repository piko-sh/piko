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
	goast "go/ast"
	"go/token"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_dto"
)

const (
	// directWriterMethodSetName is the method name used to set the attribute name on a
	// direct writer.
	directWriterMethodSetName = "SetName"
)

// decomposeContext indicates how dynamic expressions should be handled during
// decomposition.
type decomposeContext uint8

const (
	// decomposeContextAttribute marks a standard HTML attribute context. Dynamic strings are
	// escaped to prevent cross-site scripting attacks.
	decomposeContextAttribute decomposeContext = iota

	// decomposeContextPKey indicates a p-key attribute context where dynamic strings,
	// floats, and unknown types are FNV-32 hashed. This produces bounded output length (8
	// chars), avoids HTML escaping issues, and handles float precision problems.
	decomposeContextPKey
)

// attributeEmitterPort generates code for HTML attributes.
type attributeEmitterPort interface {
	// emitSlots generates the render-time code for attribute slots of a node's plan, in the
	// order given.
	//
	// Takes nodeVar (*goast.Ident) which identifies the variable representing the current
	// node.
	// Takes node (*ast_domain.TemplateNode) which is the planned node.
	// Takes slots ([]midend_dto.AttributeSlot) which are the slots to emit.
	//
	// Returns []goast.Stmt which contains the generated statements.
	// Returns []*ast_domain.Diagnostic which contains any issues found during emission.
	emitSlots(nodeVar *goast.Ident, node *ast_domain.TemplateNode, slots []midend_dto.AttributeSlot) ([]goast.Stmt, []*ast_domain.Diagnostic)
}

// attributeEmitter generates the Attributes slice for a TemplateNode.
type attributeEmitter struct {
	// emitter holds the shared code generation state and helper methods.
	emitter *emitter

	// expressionEmitter converts template expressions to Go AST nodes.
	expressionEmitter ExpressionEmitter
}

var (
	_ attributeEmitterPort = (*attributeEmitter)(nil)
)

// emitSlots emits attributes in slot order, using literals for static slots.
//
// Takes nodeVar (*goast.Ident) which is the variable that refers to the node.
// Takes node (*ast_domain.TemplateNode) which is the planned node.
// Takes slots ([]midend_dto.AttributeSlot) which are the slots to emit.
//
// Returns []goast.Stmt which contains the generated attribute statements.
// Returns []*ast_domain.Diagnostic which contains any issues found during generation.
func (ae *attributeEmitter) emitSlots(nodeVar *goast.Ident, node *ast_domain.TemplateNode, slots []midend_dto.AttributeSlot) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	statements := make([]goast.Stmt, 0, len(slots))
	var diagnostics []*ast_domain.Diagnostic
	attributeSliceExpression := &goast.SelectorExpr{X: nodeVar, Sel: cachedIdent(fieldAttributes)}
	for i := range slots {
		slotStatements, slotDiagnostics := ae.emitSlot(nodeVar, attributeSliceExpression, node, &slots[i])
		statements = append(statements, slotStatements...)
		diagnostics = append(diagnostics, slotDiagnostics...)
	}
	return statements, diagnostics
}

// emitSlot generates the code for one attribute slot.
//
// Takes nodeVar (*goast.Ident) which is the variable that refers to the node.
// Takes attributeSliceExpression (goast.Expr) which is the node's Attributes slice.
// Takes node (*ast_domain.TemplateNode) which is the planned node.
// Takes slot (*midend_dto.AttributeSlot) which is the slot to emit.
//
// Returns []goast.Stmt which contains the generated statements.
// Returns []*ast_domain.Diagnostic which contains any issues found.
func (ae *attributeEmitter) emitSlot(
	nodeVar *goast.Ident,
	attributeSliceExpression goast.Expr,
	node *ast_domain.TemplateNode,
	slot *midend_dto.AttributeSlot,
) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	if slot.Kind == midend_dto.AttributeSlotStatic {
		return []goast.Stmt{appendToSlice(attributeSliceExpression, createHTMLAttributeLiteral(slot.Name, slot.Value))}, nil
	}
	switch slot.Source {
	case midend_dto.AttributeSourceKey:
		return ae.emitKeyWriterParts(nodeVar, slot.Key)
	case midend_dto.AttributeSourceBinding:
		if slot.Kind == midend_dto.AttributeSlotRuntime {
			return ae.emitBooleanAttribute(attributeSliceExpression, slot.Binding)
		}
		return ae.emitNonBooleanDynamicAttribute(nodeVar, slot.Binding, node.TagName)
	case midend_dto.AttributeSourceClass:
		return ae.emitClassAttribute(nodeVar, node)
	case midend_dto.AttributeSourceStyle:
		return ae.emitStyleAttribute(nodeVar, node)
	case midend_dto.AttributeSourceEvent:
		return ae.emitEventSlot(nodeVar, slot)
	case midend_dto.AttributeSourcePartialProps:
		return ae.emitPartialPropsSlot(attributeSliceExpression, slot), nil
	default:
		return nil, []*ast_domain.Diagnostic{ast_domain.NewDiagnostic(ast_domain.Error,
			"Internal Emitter Error: attribute "+slot.Name+" has no render-time emitter", slot.Name, node.Location, "")}
	}
}

// emitPartialPropsSlot builds the partial_props attribute of a public partial invocation.
// Its value is computed at render time by pikoruntime.BuildPartialPropsQuery from the
// invocation's resolved props converted to strings.
//
// Takes attributeSliceExpression (goast.Expr) which is the node's Attributes slice.
// Takes slot (*midend_dto.AttributeSlot) which is the partial props slot.
//
// Returns []goast.Stmt which contains the attribute append statement, or nil when the
// partial has no query-bound primitive props.
func (*attributeEmitter) emitPartialPropsSlot(attributeSliceExpression goast.Expr, slot *midend_dto.AttributeSlot) []goast.Stmt {
	queryProps := extractPrimitiveQueryPropsFromComponent(slot.Partial)
	if len(queryProps) == 0 {
		return nil
	}

	propsVarName := "props_" + slot.InvocationKey
	pairArguments := make([]goast.Expr, 0, len(queryProps)*2)
	for _, queryProp := range queryProps {
		fieldAccess := &goast.SelectorExpr{
			X:   cachedIdent(propsVarName),
			Sel: cachedIdent(queryProp.GoFieldName),
		}
		pairArguments = append(pairArguments, strLit(queryProp.QueryParamName), buildPropToStringExpr(fieldAccess, getBaseTypeName(queryProp.TypeExpr)))
	}

	buildQueryCall := &goast.CallExpr{
		Fun:  &goast.SelectorExpr{X: cachedIdent(runtimePackageName), Sel: cachedIdent("BuildPartialPropsQuery")},
		Args: pairArguments,
	}

	partialPropsAttr := &goast.CompositeLit{
		Type: cachedIdent(qualifiedHTMLAttributeType),
		Elts: []goast.Expr{
			&goast.KeyValueExpr{Key: cachedIdent(FieldNameName), Value: strLit(slot.Name)},
			&goast.KeyValueExpr{Key: cachedIdent(FieldNameValue), Value: buildQueryCall},
		},
	}

	return []goast.Stmt{appendToSlice(attributeSliceExpression, partialPropsAttr)}
}

// emitNonBooleanDynamicAttribute writes a single non-boolean dynamic attribute using
// DirectWriter. It handles special cases for asset source path resolution and standard
// dynamic attribute writers.
//
// Takes nodeVar (*goast.Ident) which is the node variable for the output.
// Takes dynAttr (*ast_domain.DynamicAttribute) which is the attribute to write.
// Takes tagName (string) which decides if @ path resolution is needed.
//
// Returns []goast.Stmt which are the statements to write the attribute.
// Returns []*ast_domain.Diagnostic which are any problems found.
func (ae *attributeEmitter) emitNonBooleanDynamicAttribute(
	nodeVar *goast.Ident,
	dynAttr *ast_domain.DynamicAttribute,
	tagName string,
) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	ann := dynAttr.GoAnnotations
	if ann == nil {
		ann = analysis.AnnotationFromExpression(dynAttr.Expression)
	}

	if shouldResolveModulePath(tagName, dynAttr.Name) {
		return ae.emitAssetSrcAttribute(nodeVar, dynAttr)
	}

	return ae.emitDynamicAttributeWriter(nodeVar, dynAttr.Name, dynAttr.Expression, ann)
}

// emitBooleanAttribute generates code for boolean attributes that are added only when a
// condition is true. Boolean attributes appear in HTML when the value is true and are
// absent when false (e.g., <input disabled>).
//
// Takes attributeSlice (goast.Expr) which is the slice to append the attribute to.
// Takes dynAttr (*ast_domain.DynamicAttribute) which provides the attribute name and
// boolean expression.
//
// Returns []goast.Stmt which contains the setup statements and the conditional append.
// Returns []*ast_domain.Diagnostic which contains any issues found when processing the
// expression.
func (ae *attributeEmitter) emitBooleanAttribute(
	attributeSlice goast.Expr,
	dynAttr *ast_domain.DynamicAttribute,
) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	valGoExpr, prereqStmts, expressionDiagnostics := ae.expressionEmitter.emit(dynAttr.Expression)

	attributeLiteral := &goast.CompositeLit{
		Type: cachedIdent(qualifiedHTMLAttributeType),
		Elts: []goast.Expr{
			&goast.KeyValueExpr{Key: cachedIdent(FieldNameName), Value: strLit(dynAttr.Name)},
			&goast.KeyValueExpr{Key: cachedIdent(FieldNameValue), Value: strLit("")},
		},
	}
	ifStmt := &goast.IfStmt{
		Cond: valGoExpr,
		Body: &goast.BlockStmt{List: []goast.Stmt{appendToSlice(attributeSlice, attributeLiteral)}},
	}
	return append(prereqStmts, ifStmt), expressionDiagnostics
}

// emitAssetSrcAttribute generates code for src attributes on asset elements (piko:svg,
// piko:img, pml-img).
//
// The generated code handles module path resolution for @/ alias support and uses
// DirectWriter via AttributeWriters. A template-literal src of two to four parts is
// joined and resolved straight into an arena buffer, so no intermediate string is
// allocated. Other sources are converted to a string and resolved with ResolveModulePath.
//
// Takes nodeVar (*goast.Ident) which represents the node variable.
// Takes dynAttr (*ast_domain.DynamicAttribute) which defines the attribute.
//
// Returns []goast.Stmt which contains the generated statements.
// Returns []*ast_domain.Diagnostic which contains any emission diagnostics.
func (ae *attributeEmitter) emitAssetSrcAttribute(
	nodeVar *goast.Ident,
	dynAttr *ast_domain.DynamicAttribute,
) ([]goast.Stmt, []*ast_domain.Diagnostic) {
	dwVar := ae.emitter.nextTempName()
	dwIdent := cachedIdent(dwVar)

	diagnostics := make([]*ast_domain.Diagnostic, 0, defaultDiagnosticCapacity)

	statements := make([]goast.Stmt, 0, directWriterStatementCapacity)
	statements = append(statements,
		defineAndAssign(dwVar, &goast.CallExpr{
			Fun: &goast.SelectorExpr{X: cachedIdent(arenaVarName), Sel: cachedIdent("GetDirectWriter")},
		}),
		&goast.ExprStmt{X: &goast.CallExpr{
			Fun:  &goast.SelectorExpr{X: dwIdent, Sel: cachedIdent(directWriterMethodSetName)},
			Args: []goast.Expr{strLit(dynAttr.Name)},
		}},
	)

	if template, ok := dynAttr.Expression.(*ast_domain.TemplateLiteral); ok {
		if helperName, fixedArity := selectResolveModulePathBytesHelper(countTemplateLiteralParts(template)); fixedArity {
			parts, partPrereqs, partDiagnostics := ae.expressionEmitter.emitTemplateLiteralParts(template)
			statements = append(statements, partPrereqs...)
			diagnostics = append(diagnostics, partDiagnostics...)
			helperArgs := make([]goast.Expr, 0, len(parts)+1)
			helperArgs = append(helperArgs, strLit(ae.emitter.config.ModuleName))
			helperArgs = append(helperArgs, parts...)
			statements = append(statements,
				&goast.ExprStmt{X: &goast.CallExpr{
					Fun:  &goast.SelectorExpr{X: dwIdent, Sel: cachedIdent("AppendPooledBytes")},
					Args: []goast.Expr{callHelperArena(helperName, helperArgs...)},
				}},
				appendToSlice(&goast.SelectorExpr{X: nodeVar, Sel: cachedIdent(fieldAttributeWriters)}, dwIdent),
			)
			return statements, diagnostics
		}
	}

	valGoExpr, prereqs, expressionDiagnostics := ae.expressionEmitter.emit(dynAttr.Expression)
	statements = append(statements, prereqs...)
	diagnostics = append(diagnostics, expressionDiagnostics...)

	stringValExpr := ae.expressionEmitter.valueToString(valGoExpr, dynAttr.GoAnnotations)
	stringValExpr = ae.wrapWithModulePathResolver(stringValExpr)

	statements = append(statements,
		&goast.ExprStmt{X: &goast.CallExpr{
			Fun:  &goast.SelectorExpr{X: dwIdent, Sel: cachedIdent("AppendString")},
			Args: []goast.Expr{stringValExpr},
		}},
		appendToSlice(&goast.SelectorExpr{X: nodeVar, Sel: cachedIdent(fieldAttributeWriters)}, dwIdent),
	)

	return statements, diagnostics
}

// buildDirectWriterBlock creates an if-statement that initialises a DirectWriter, sets
// its attribute name, appends a value from a buffer, and adds it to the node's
// AttributeWriters slice.
//
// Takes nodeVar (*goast.Ident) which identifies the node to receive the attribute writer.
// Takes attributeName (string) which specifies the name to assign to the DirectWriter.
// Takes bufferPointerIdent (*goast.Ident) which points to the buffer containing the value
// to append.
// Takes appendMethodName (string) which specifies the method to use for appending the
// buffer value.
//
// Returns *goast.IfStmt which wraps the DirectWriter setup in a nil check.
func (ae *attributeEmitter) buildDirectWriterBlock(
	nodeVar *goast.Ident,
	attributeName string,
	bufferPointerIdent *goast.Ident,
	appendMethodName string,
) *goast.IfStmt {
	dwVar := ae.emitter.nextTempName()
	dwIdent := cachedIdent(dwVar)

	body := []goast.Stmt{
		defineAndAssign(dwVar, &goast.CallExpr{
			Fun: &goast.SelectorExpr{X: cachedIdent(arenaVarName), Sel: cachedIdent("GetDirectWriter")},
		}),
		&goast.ExprStmt{X: &goast.CallExpr{
			Fun:  &goast.SelectorExpr{X: dwIdent, Sel: cachedIdent(directWriterMethodSetName)},
			Args: []goast.Expr{strLit(attributeName)},
		}},
		&goast.ExprStmt{X: &goast.CallExpr{
			Fun:  &goast.SelectorExpr{X: dwIdent, Sel: cachedIdent(appendMethodName)},
			Args: []goast.Expr{bufferPointerIdent},
		}},
		appendToSlice(&goast.SelectorExpr{X: nodeVar, Sel: cachedIdent(fieldAttributeWriters)}, dwIdent),
	}

	return &goast.IfStmt{
		Cond: &goast.BinaryExpr{
			X:  bufferPointerIdent,
			Op: token.NEQ,
			Y:  cachedIdent("nil"),
		},
		Body: &goast.BlockStmt{List: body},
	}
}

// newAttributeEmitter creates an emitter for attribute nodes.
//
// Takes emitter (*emitter) which provides the base emission functions.
// Takes expressionEmitter (ExpressionEmitter) which handles expression output.
//
// Returns *attributeEmitter which is ready to emit attribute nodes.
func newAttributeEmitter(emitter *emitter, expressionEmitter ExpressionEmitter) *attributeEmitter {
	return &attributeEmitter{
		emitter:           emitter,
		expressionEmitter: expressionEmitter,
	}
}

// countTemplateLiteralParts counts interpolations and nonempty literal segments.
//
// Takes template (*ast_domain.TemplateLiteral) which is the template literal.
//
// Returns int which is the number of emitted parts.
func countTemplateLiteralParts(template *ast_domain.TemplateLiteral) int {
	count := 0
	for _, part := range template.Parts {
		if !part.IsLiteral || part.Literal != "" {
			count++
		}
	}
	return count
}
