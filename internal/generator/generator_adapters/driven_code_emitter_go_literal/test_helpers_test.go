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
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/midend/midend_adapters"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/piko/internal/render/render_dto"
)

func emitThroughStage(
	ctx context.Context,
	t testing.TB,
	em generator_domain.CodeEmitterPort,
	result *annotator_dto.AnnotationResult,
	request generator_dto.GenerateRequest,
) ([]byte, []*ast_domain.Diagnostic, error) {
	t.Helper()
	return em.EmitCode(ctx, result, optimisedForRequest(context.WithoutCancel(ctx), t, result, request), request)
}

func optimisedForRequest(ctx context.Context, t testing.TB, result *annotator_dto.AnnotationResult, request generator_dto.GenerateRequest) *midend_dto.CompileResult {
	t.Helper()
	policy := generator_domain.MidendPolicyFromEmissionSettings(request.Policy.EmissionSettings)
	req := midend_dto.CompileRequest{
		Template:            result.AnnotatedAST,
		MainComponent:       &annotator_dto.VirtualComponent{HashedName: request.HashedName, IsPage: request.IsPage},
		Components:          nil,
		ClientScripts:       result.ClientScriptFacts,
		Invocations:         result.UniqueInvocations,
		Policy:              policy,
		Kind:                generator_dto.ComponentKindOf(request),
		ClientRuntimeActive: true,
	}
	if result.VirtualModule != nil {
		req.Components = result.VirtualModule.ComponentsByHash
		if component := result.VirtualModule.ComponentsByHash[request.HashedName]; component != nil {
			req.MainComponent = component
		}
	}
	renderer := midend_adapters.NewStaticRendererAdapter(render_domain.NewRenderOrchestrator(nil, nil, nil, nil))
	compiled, err := midend_domain.Compile(ctx, midend_domain.DefaultCompilerDependencies(renderer), req)
	require.NoError(t, err)
	return compiled
}

func materialised(t testing.TB, node *ast_domain.TemplateNode, req midend_dto.CompileRequest) *ast_domain.TemplateNode {
	t.Helper()
	req.Template = &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{node}}
	if req.MainComponent == nil {
		req.MainComponent = &annotator_dto.VirtualComponent{IsPage: true}
	}
	if req.Kind == 0 {
		req.Kind = midend_dto.ComponentPage
	}
	result, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), req)
	require.NoError(t, err)
	return result.Tree.Template.RootNodes[0]
}

func materialisedFor(t testing.TB, em *emitter, node *ast_domain.TemplateNode) *ast_domain.TemplateNode {
	t.Helper()
	req := midend_dto.CompileRequest{}
	if em.AnnotationResult != nil {
		req.ClientScripts = em.AnnotationResult.ClientScriptFacts
		if em.AnnotationResult.VirtualModule != nil {
			req.Components = em.AnnotationResult.VirtualModule.ComponentsByHash
		}
		if component, err := generator_domain.GetMainComponent(em.AnnotationResult); err == nil {
			asPage := *component
			asPage.IsPage = true
			req.MainComponent = &asPage
		}
	}
	return materialised(t, node, req)
}

func materialisedInScope(t testing.TB, node *ast_domain.TemplateNode, scopeID, _ string) *ast_domain.TemplateNode {
	t.Helper()
	return materialised(t, node, midend_dto.CompileRequest{
		MainComponent: &annotator_dto.VirtualComponent{HashedName: scopeID, IsPage: true},
	})
}

func prerenderedInScope(t testing.TB, renderer *render_domain.RenderOrchestrator, node *ast_domain.TemplateNode, scopeID, _ string) *ast_domain.TemplateNode {
	t.Helper()
	req := midend_dto.CompileRequest{
		Template:      &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{node}},
		MainComponent: &annotator_dto.VirtualComponent{HashedName: scopeID, IsPage: true},
		Policy:        policyForSettings(generator_dto.EmissionSettings{StaticHoisting: midend_dto.AllKinds, Prerendering: midend_dto.KindsOf(midend_dto.ComponentPage, midend_dto.ComponentPartial)}),
		Kind:          midend_dto.ComponentPage,
	}
	result, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(midend_adapters.NewStaticRendererAdapter(renderer)), req)
	require.NoError(t, err)
	return result.Tree.Template.RootNodes[0]
}

func previewedInScope(t testing.TB, node *ast_domain.TemplateNode, scopeID, _ string) *ast_domain.TemplateNode {
	t.Helper()
	result, err := midend_domain.PreparePreview(t.Context(), midend_dto.PreviewRequest{
		Template:      &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{node}},
		MainComponent: &annotator_dto.VirtualComponent{HashedName: scopeID, IsPage: true},
		Kind:          midend_dto.ComponentPage,
	})
	require.NoError(t, err)
	return result.Tree.Template.RootNodes[0]
}

var (
	foldingSettings = generator_dto.EmissionSettings{FoldClassObjects: midend_dto.AllKinds, FoldStyleObjects: midend_dto.AllKinds}
)

func policyForSettings(settings generator_dto.EmissionSettings) midend_dto.Policy {
	return generator_domain.MidendPolicyFromEmissionSettings(settings)
}

func requireEmitter(t *testing.T) *emitter {
	t.Helper()
	em, ok := NewEmitter().(*emitter)
	require.True(t, ok, "NewEmitter should return *emitter")
	em.resetState()
	return em
}

func requireNodeEmitter(t *testing.T, em *emitter) *nodeEmitter {
	t.Helper()
	return em.astBuilder.nodeEmitter
}

func requireExpressionEmitter(t *testing.T, em *emitter) *expressionEmitter {
	t.Helper()
	ee, ok := em.astBuilder.expressionEmitter.(*expressionEmitter)
	require.True(t, ok, "astBuilder.expressionEmitter should be *expressionEmitter")
	return ee
}

func requireAttributeEmitter(t *testing.T, ne *nodeEmitter) *attributeEmitter {
	t.Helper()
	ae, ok := ne.attributeEmitter.(*attributeEmitter)
	require.True(t, ok, "nodeEmitter.attributeEmitter should be *attributeEmitter")
	return ae
}

func requireIdent(t *testing.T, expression goast.Expr, message string) *goast.Ident {
	t.Helper()
	identifier, ok := expression.(*goast.Ident)
	require.True(t, ok, "%s: expected *goast.Ident, got %T", message, expression)
	return identifier
}

func requireBasicLit(t *testing.T, expression goast.Expr, message string) *goast.BasicLit {
	t.Helper()
	lit, ok := expression.(*goast.BasicLit)
	require.True(t, ok, "%s: expected *goast.BasicLit, got %T", message, expression)
	return lit
}

func requireCallExpr(t *testing.T, expression goast.Expr, message string) *goast.CallExpr {
	t.Helper()
	call, ok := expression.(*goast.CallExpr)
	require.True(t, ok, "%s: expected *goast.CallExpr, got %T", message, expression)
	return call
}

func requireFuncLit(t *testing.T, expression goast.Expr, message string) *goast.FuncLit {
	t.Helper()
	functionLiteral, ok := expression.(*goast.FuncLit)
	require.True(t, ok, "%s: expected *goast.FuncLit, got %T", message, expression)
	return functionLiteral
}

func requireSelectorExpr(t *testing.T, expression goast.Expr, message string) *goast.SelectorExpr {
	t.Helper()
	selectorExpression, ok := expression.(*goast.SelectorExpr)
	require.True(t, ok, "%s: expected *goast.SelectorExpr, got %T", message, expression)
	return selectorExpression
}

func requireCompositeLit(t *testing.T, expression goast.Expr, message string) *goast.CompositeLit {
	t.Helper()
	comp, ok := expression.(*goast.CompositeLit)
	require.True(t, ok, "%s: expected *goast.CompositeLit, got %T", message, expression)
	return comp
}

func requireKeyValueExpr(t *testing.T, expression goast.Expr, message string) *goast.KeyValueExpr {
	t.Helper()
	kv, ok := expression.(*goast.KeyValueExpr)
	require.True(t, ok, "%s: expected *goast.KeyValueExpr, got %T", message, expression)
	return kv
}

func requireIfStmt(t *testing.T, statement goast.Stmt, message string) *goast.IfStmt {
	t.Helper()
	ifStmt, ok := statement.(*goast.IfStmt)
	require.True(t, ok, "%s: expected *goast.IfStmt, got %T", message, statement)
	return ifStmt
}

func requireReturnStmt(t *testing.T, statement goast.Stmt, message string) *goast.ReturnStmt {
	t.Helper()
	ret, ok := statement.(*goast.ReturnStmt)
	require.True(t, ok, "%s: expected *goast.ReturnStmt, got %T", message, statement)
	return ret
}

func requireBlockStmt(t *testing.T, statement goast.Stmt, message string) *goast.BlockStmt {
	t.Helper()
	block, ok := statement.(*goast.BlockStmt)
	require.True(t, ok, "%s: expected *goast.BlockStmt, got %T", message, statement)
	return block
}

func requireImportSpec(t *testing.T, spec goast.Spec, message string) *goast.ImportSpec {
	t.Helper()
	imp, ok := spec.(*goast.ImportSpec)
	require.True(t, ok, "%s: expected *goast.ImportSpec, got %T", message, spec)
	return imp
}

func requireFuncDecl(t *testing.T, declaration goast.Decl, message string) *goast.FuncDecl {
	t.Helper()
	functionDeclaration, ok := declaration.(*goast.FuncDecl)
	require.True(t, ok, "%s: expected *goast.FuncDecl, got %T", message, declaration)
	return functionDeclaration
}

func requireAstImportSpec(t *testing.T, spec goast.Spec, message string) *goast.ImportSpec {
	t.Helper()
	imp, ok := spec.(*goast.ImportSpec)
	require.True(t, ok, "%s: expected *goast.ImportSpec, got %T", message, spec)
	return imp
}

func testPlanner(em *emitter, mainComponentScope string) *analysis.Planner {
	return analysis.NewPlanner(analysis.PlanContext{
		ClientScripts:          clientScriptFactsOf(em.AnnotationResult),
		MainComponent:          &annotator_dto.VirtualComponent{HashedName: mainComponentScope},
		Components:             em.AnnotationResult.VirtualModule.ComponentsByHash,
		PartialsWithQueryProps: nil,
		Mode:                   analysis.PlanModeCompiled,
	})
}

func partialInvocation(packageName string) *ast_domain.GoGeneratorAnnotation {
	return &ast_domain.GoGeneratorAnnotation{PartialInfo: &ast_domain.PartialInvocationInfo{PartialPackageName: packageName, InvocationKey: "card_1"}}
}

func staticActionDirective() ast_domain.Directive {
	return ast_domain.Directive{
		Type:          ast_domain.DirectiveOn,
		Modifier:      "action",
		IsStaticEvent: true,
		Expression: &ast_domain.CallExpression{
			Callee: &ast_domain.Identifier{Name: "save"},
			Args:   []ast_domain.Expression{&ast_domain.StringLiteral{Value: "café"}},
		},
	}
}

func sourcePathAnnotation(path string) *ast_domain.GoGeneratorAnnotation {
	return &ast_domain.GoGeneratorAnnotation{OriginalSourcePath: new(path)}
}

var (
	parityNodeTypesByName = map[string]ast_domain.NodeType{
		ast_domain.NodeElement.String():  ast_domain.NodeElement,
		ast_domain.NodeText.String():     ast_domain.NodeText,
		ast_domain.NodeComment.String():  ast_domain.NodeComment,
		ast_domain.NodeFragment.String(): ast_domain.NodeFragment,
		ast_domain.NodeRawHTML.String():  ast_domain.NodeRawHTML,
	}
)

type staticInitInterpreter struct {
	t               testing.TB
	nodes           map[string]*ast_domain.TemplateNode
	prerenderedHTML map[string][]byte
}

func newStaticInitInterpreter(t testing.TB) *staticInitInterpreter {
	t.Helper()
	return &staticInitInterpreter{
		t:               t,
		nodes:           map[string]*ast_domain.TemplateNode{},
		prerenderedHTML: map[string][]byte{},
	}
}

func (interpreter *staticInitInterpreter) run(statements []goast.Stmt) {
	for _, statement := range statements {
		assignment, ok := statement.(*goast.AssignStmt)
		require.True(interpreter.t, ok, "unsupported statement %T", statement)
		require.Len(interpreter.t, assignment.Lhs, 1)
		require.Len(interpreter.t, assignment.Rhs, 1)
		interpreter.assign(assignment.Lhs[0], assignment.Rhs[0])
	}
}

func (interpreter *staticInitInterpreter) assign(target goast.Expr, value goast.Expr) {
	switch typedTarget := target.(type) {
	case *goast.Ident:
		_, isAddress := value.(*goast.UnaryExpr)
		require.True(interpreter.t, isAddress, "unsupported node initialiser %T", value)
		interpreter.nodes[typedTarget.Name] = &ast_domain.TemplateNode{}
	case *goast.SelectorExpr:
		owner, ok := typedTarget.X.(*goast.Ident)
		require.True(interpreter.t, ok, "unsupported selector owner %T", typedTarget.X)
		interpreter.assignField(owner.Name, typedTarget.Sel.Name, value)
	default:
		require.FailNow(interpreter.t, "unsupported assignment target", "%T", target)
	}
}

func (interpreter *staticInitInterpreter) assignField(owner string, field string, value goast.Expr) {
	switch field {
	case "NodeType":
		selector, ok := value.(*goast.SelectorExpr)
		require.True(interpreter.t, ok)
		nodeType, known := parityNodeTypesByName[selector.Sel.Name]
		require.True(interpreter.t, known, "unknown node type %s", selector.Sel.Name)
		interpreter.node(owner).NodeType = nodeType
	case "IsHoisted":
		ident, ok := value.(*goast.Ident)
		require.True(interpreter.t, ok)
		interpreter.node(owner).IsHoisted = ident.Name == "true"
	case "TagName":
		interpreter.node(owner).TagName = interpreter.stringLiteral(value)
	case "TextContent":
		interpreter.node(owner).TextContent = interpreter.stringLiteral(value)
	case "Attributes":
		interpreter.assignAttributes(owner, value)
	case "Children":
		interpreter.assignChildren(owner, value)
	case "PrerenderedHTML":
		call, ok := value.(*goast.CallExpr)
		require.True(interpreter.t, ok)
		require.Len(interpreter.t, call.Args, 1)
		interpreter.prerenderedHTML[owner] = []byte(interpreter.stringLiteral(call.Args[0]))
	default:
		require.FailNow(interpreter.t, "unsupported field", "%s.%s", owner, field)
	}
}

func (interpreter *staticInitInterpreter) assignAttributes(owner string, value goast.Expr) {
	call, ok := value.(*goast.CallExpr)
	require.True(interpreter.t, ok)
	switch interpreter.callName(call) {
	case "make":
		interpreter.node(owner).Attributes = []ast_domain.HTMLAttribute{}
	case "append":
		require.Len(interpreter.t, call.Args, 2)
		literal, isLiteral := call.Args[1].(*goast.CompositeLit)
		require.True(interpreter.t, isLiteral)
		attribute := ast_domain.HTMLAttribute{}
		for _, element := range literal.Elts {
			keyValue, isKeyValue := element.(*goast.KeyValueExpr)
			require.True(interpreter.t, isKeyValue)
			key, isIdent := keyValue.Key.(*goast.Ident)
			require.True(interpreter.t, isIdent)
			switch key.Name {
			case FieldNameName:
				attribute.Name = interpreter.stringLiteral(keyValue.Value)
			case FieldNameValue:
				attribute.Value = interpreter.stringLiteral(keyValue.Value)
			default:
				require.FailNow(interpreter.t, "unsupported attribute field", key.Name)
			}
		}
		node := interpreter.node(owner)
		node.Attributes = append(node.Attributes, attribute)
	default:
		require.FailNow(interpreter.t, "unsupported attribute call", interpreter.callName(call))
	}
}

func (interpreter *staticInitInterpreter) assignChildren(owner string, value goast.Expr) {
	call, ok := value.(*goast.CallExpr)
	require.True(interpreter.t, ok)
	switch interpreter.callName(call) {
	case "make":
		interpreter.node(owner).Children = []*ast_domain.TemplateNode{}
	case "append":
		require.Len(interpreter.t, call.Args, 2)
		child, isIdent := call.Args[1].(*goast.Ident)
		require.True(interpreter.t, isIdent)
		node := interpreter.node(owner)
		node.Children = append(node.Children, interpreter.node(child.Name))
	default:
		require.FailNow(interpreter.t, "unsupported children call", interpreter.callName(call))
	}
}

func (interpreter *staticInitInterpreter) callName(call *goast.CallExpr) string {
	identifier, ok := call.Fun.(*goast.Ident)
	require.True(interpreter.t, ok, "unsupported call target %T", call.Fun)
	return identifier.Name
}

func (interpreter *staticInitInterpreter) stringLiteral(value goast.Expr) string {
	literal, ok := value.(*goast.BasicLit)
	require.True(interpreter.t, ok, "expected a string literal, got %T", value)
	unquoted, err := strconv.Unquote(literal.Value)
	require.NoError(interpreter.t, err)
	return unquoted
}

func (interpreter *staticInitInterpreter) node(name string) *ast_domain.TemplateNode {
	node, ok := interpreter.nodes[name]
	require.True(interpreter.t, ok, "node %s used before initialisation", name)
	return node
}

func buildParitySubtree(textValue string, attributeValue string) *ast_domain.TemplateNode {
	return &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "div",
		Attributes: []ast_domain.HTMLAttribute{
			{Name: "title", Value: attributeValue},
			{Name: "data-note", Value: textValue},
		},
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{IsStatic: true, IsFullyPrerenderable: true},
		Children: []*ast_domain.TemplateNode{
			{NodeType: ast_domain.NodeText, TextContent: textValue},
			{
				NodeType:   ast_domain.NodeElement,
				TagName:    "span",
				Attributes: []ast_domain.HTMLAttribute{{Name: "aria-label", Value: attributeValue}},
				Children: []*ast_domain.TemplateNode{
					{NodeType: ast_domain.NodeText, TextContent: attributeValue},
				},
			},
			{NodeType: ast_domain.NodeComment, TextContent: textValue},
		},
	}
}

func buildScopedParitySubtree(textValue string, attributeValue string) *ast_domain.TemplateNode {
	return (&ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "section",
		Key:      &ast_domain.StringLiteral{Value: "r.0"},
		Attributes: []ast_domain.HTMLAttribute{
			{Name: "class", Value: "card"},
			{Name: "title", Value: attributeValue},
		},
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{
			IsStatic:               true,
			IsFullyPrerenderable:   true,
			EffectiveKeyExpression: &ast_domain.StringLiteral{Value: "r.0:" + attributeValue},
		},
		Children: []*ast_domain.TemplateNode{
			(&ast_domain.TemplateNode{
				NodeType:   ast_domain.NodeElement,
				TagName:    "p",
				Key:        &ast_domain.StringLiteral{Value: "r.0:0"},
				Attributes: []ast_domain.HTMLAttribute{{Name: "id", Value: "intro"}},
				Children: []*ast_domain.TemplateNode{
					{NodeType: ast_domain.NodeText, TextContent: textValue},
				},
			}).SetDirective(ast_domain.DirectiveRef, &ast_domain.Directive{
				Type:          ast_domain.DirectiveRef,
				RawExpression: "intro",
			}),
			{NodeType: ast_domain.NodeText, TextContent: textValue},
		},
	}).SetDirective(ast_domain.DirectiveRef, &ast_domain.Directive{
		Type:          ast_domain.DirectiveRef,
		RawExpression: "card" + attributeValue,
	})
}

func renderHoistedSubtree(t testing.TB, renderer *render_domain.RenderOrchestrator, node *ast_domain.TemplateNode) string {
	t.Helper()
	return renderHoistedScopedSubtree(t, renderer, node, "", "")
}

func renderHoistedScopedSubtree(t testing.TB, renderer *render_domain.RenderOrchestrator, node *ast_domain.TemplateNode, partialScopeID string, componentHash string) string {
	t.Helper()
	return renderHoistedForm(t, renderer, materialisedInScope(t, node, partialScopeID, componentHash), partialScopeID, componentHash)
}

func renderHoistedForm(t testing.TB, renderer *render_domain.RenderOrchestrator, staged *ast_domain.TemplateNode, partialScopeID string, componentHash string) string {
	t.Helper()
	emitter := createTestEmitter()
	emitter.config.HashedName = componentHash
	emitter.attributePlanner = testPlanner(emitter, partialScopeID)
	staticEmitter := newStaticEmitter(emitter)
	identifier, diagnostics := staticEmitter.registerStaticNode(t.Context(), staged, partialScopeID)
	require.Empty(t, diagnostics)

	interpreter := newStaticInitInterpreter(t)
	interpreter.run(staticEmitter.initFunctionStatements)
	_, wasPrerendered := interpreter.prerenderedHTML[identifier.Name]
	require.False(t, wasPrerendered)

	rendered, err := renderer.RenderStaticNode(t.Context(), interpreter.node(identifier.Name), render_dto.StaticRenderOptions{})
	require.NoError(t, err)
	return string(rendered)
}

func renderPrerenderedSubtree(t testing.TB, renderer *render_domain.RenderOrchestrator, node *ast_domain.TemplateNode) string {
	t.Helper()
	return renderPrerenderedScopedSubtree(t, renderer, node, "", "")
}

func renderPrerenderedScopedSubtree(t testing.TB, renderer *render_domain.RenderOrchestrator, node *ast_domain.TemplateNode, partialScopeID string, componentHash string) string {
	t.Helper()
	emitter := createTestEmitter()
	emitter.config.HashedName = componentHash
	emitter.attributePlanner = testPlanner(emitter, partialScopeID)
	staticEmitter := newStaticEmitter(emitter)
	folded := prerenderedInScope(t, renderer, node, partialScopeID, componentHash)
	identifier, diagnostics := staticEmitter.registerStaticNode(t.Context(), folded, partialScopeID)
	require.Empty(t, diagnostics)

	interpreter := newStaticInitInterpreter(t)
	interpreter.run(staticEmitter.initFunctionStatements)
	prerendered, ok := interpreter.prerenderedHTML[identifier.Name]
	require.True(t, ok, "the subtree was not prerendered")
	return string(prerendered)
}
