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

package lsp_domain

import (
	"context"
	goast "go/ast"
	"go/parser"
	"go/token"
	"testing"

	protocol "github.com/politepixels/golang-language-server"
	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/internal/sfcparser"
	"piko.sh/piko/internal/symboltable"
	"piko.sh/safeconv"
)

const (
	testPageHash    = "index_hash"
	testPartialHash = "card_hash"
)

func testModuleSnapshot(result *annotator_dto.ProjectAnnotationResult) *editorModuleSnapshot {
	return newEditorModuleSnapshot(annotator_domain.AssembleEditorAnalysis(result, annotator_domain.EditorAnalysisScope{}))
}

type testDocumentBuilder struct {
	document   *document
	annotation *annotator_dto.AnnotationResult
	scope      *annotator_dto.EditorScope
}

func newTestDocumentBuilder() *testDocumentBuilder {
	return &testDocumentBuilder{
		document: &document{},
	}
}

func (b *testDocumentBuilder) WithURI(uri protocol.DocumentURI) *testDocumentBuilder {
	b.document.URI = uri
	return b
}

func (b *testDocumentBuilder) WithContent(content string) *testDocumentBuilder {
	b.document.Content = []byte(content)
	return b
}

func (b *testDocumentBuilder) WithContentBytes(content []byte) *testDocumentBuilder {
	b.document.Content = content
	return b
}

func (b *testDocumentBuilder) WithDirty(dirty bool) *testDocumentBuilder {
	b.document.dirty = dirty
	return b
}

func testComponent(annotation *annotator_dto.AnnotationResult, scope *annotator_dto.EditorScope) *annotator_dto.EditorComponent {
	if annotation == nil && scope == nil {
		return nil
	}
	if annotation == nil {
		annotation = &annotator_dto.AnnotationResult{}
	}
	if scope != nil {
		annotation.EditorScopes = testScopeFrames(scope)
	}
	return &annotator_dto.EditorComponent{Annotation: annotation}
}

func testScopeFrames(scope *annotator_dto.EditorScope) *annotator_dto.EditorScopeFrames {
	return annotator_dto.NewEditorScopeFrames(annotator_dto.EditorScopeFrameKey{Component: "test"}, scope)
}

func (b *testDocumentBuilder) WithAnnotationResult(result *annotator_dto.AnnotationResult) *testDocumentBuilder {
	b.annotation = result
	return b
}

func (b *testDocumentBuilder) WithScope(scope *annotator_dto.EditorScope) *testDocumentBuilder {
	b.scope = scope
	return b
}

func (b *testDocumentBuilder) WithTypeInspector(ti TypeInspectorPort) *testDocumentBuilder {
	b.document.TypeInspector = ti
	return b
}

func (b *testDocumentBuilder) WithResolver(r resolver_domain.ResolverPort) *testDocumentBuilder {
	b.document.Resolver = r
	return b
}

func (b *testDocumentBuilder) WithProjectResult(pr *annotator_dto.ProjectAnnotationResult) *testDocumentBuilder {
	b.document.module = testModuleSnapshot(pr)
	return b
}

func (b *testDocumentBuilder) WithSFCResult(sfc *sfcparser.ParseResult) *testDocumentBuilder {
	b.document.SFCResult = sfc
	if sfc != nil {

		b.document.sfcOnce.Do(func() {})
	}
	return b
}

func (b *testDocumentBuilder) Build() *document {
	b.document.component = testComponent(b.annotation, b.scope)
	return b.document
}

func newTestNode(tagName string, line, column int) *ast_domain.TemplateNode {
	return &ast_domain.TemplateNode{
		TagName:  tagName,
		NodeType: ast_domain.NodeElement,
		Location: ast_domain.Location{
			Line:   safeconv.IntToInt32(line),
			Column: safeconv.IntToInt32(column),
		},
		OpeningTagRange: ast_domain.Range{
			Start: ast_domain.Location{Line: safeconv.IntToInt32(line), Column: safeconv.IntToInt32(column)},
			End:   ast_domain.Location{Line: safeconv.IntToInt32(line), Column: safeconv.IntToInt32(column + len(tagName) + 2)},
		},
		NodeRange: ast_domain.Range{
			Start: ast_domain.Location{Line: safeconv.IntToInt32(line), Column: safeconv.IntToInt32(column)},
			End:   ast_domain.Location{Line: safeconv.IntToInt32(line), Column: safeconv.IntToInt32(column + len(tagName)*2 + 5)},
		},
		ClosingTagRange: ast_domain.Range{
			Start: ast_domain.Location{Line: safeconv.IntToInt32(line), Column: safeconv.IntToInt32(column + len(tagName) + 3)},
			End:   ast_domain.Location{Line: safeconv.IntToInt32(line), Column: safeconv.IntToInt32(column + len(tagName)*2 + 5)},
		},
	}
}

func addAttribute(node *ast_domain.TemplateNode, name, value string) {
	node.Attributes = append(node.Attributes, ast_domain.HTMLAttribute{
		Name:  name,
		Value: value,
		Location: ast_domain.Location{
			Line:   node.Location.Line,
			Column: node.Location.Column + safeconv.IntToInt32(len(node.TagName)) + 2,
		},
	})
}

func newTestAnnotatedAST(rootNodes ...*ast_domain.TemplateNode) *ast_domain.TemplateAST {
	return &ast_domain.TemplateAST{
		RootNodes: rootNodes,
	}
}

type mockClient struct {
	PublishDiagnosticsFunc func(ctx context.Context, params *protocol.PublishDiagnosticsParams) error
}

func (m *mockClient) PublishDiagnostics(ctx context.Context, params *protocol.PublishDiagnosticsParams) error {
	if m.PublishDiagnosticsFunc != nil {
		return m.PublishDiagnosticsFunc(ctx, params)
	}
	return nil
}

func (*mockClient) ShowMessage(_ context.Context, _ *protocol.ShowMessageParams) error {
	return nil
}

func (*mockClient) ShowMessageRequest(_ context.Context, _ *protocol.ShowMessageRequestParams) (*protocol.MessageActionItem, error) {
	return nil, nil
}

func (*mockClient) LogMessage(_ context.Context, _ *protocol.LogMessageParams) error {
	return nil
}

func (*mockClient) Telemetry(_ context.Context, _ any) error {
	return nil
}

func (*mockClient) RegisterCapability(_ context.Context, _ *protocol.RegistrationParams) error {
	return nil
}

func (*mockClient) UnregisterCapability(_ context.Context, _ *protocol.UnregistrationParams) error {
	return nil
}

func (*mockClient) ApplyEdit(_ context.Context, _ *protocol.ApplyWorkspaceEditParams) (*protocol.ApplyWorkspaceEditResponse, error) {
	return nil, nil
}

func (*mockClient) Configuration(_ context.Context, _ *protocol.ConfigurationParams) ([]any, error) {
	return nil, nil
}

func (*mockClient) WorkspaceFolders(_ context.Context) ([]protocol.WorkspaceFolder, error) {
	return nil, nil
}

func (*mockClient) WorkDoneProgressCreate(_ context.Context, _ *protocol.WorkDoneProgressCreateParams) error {
	return nil
}

func (*mockClient) Progress(_ context.Context, _ *protocol.ProgressParams) error {
	return nil
}

type mockTypeInspector struct {
	FindFieldInfoFunc          func(ctx context.Context, baseType goast.Expr, fieldName, importerPackagePath, importerFilePath string) *inspector_dto.FieldInfo
	FindMethodInfoFunc         func(ctx context.Context, baseType goast.Expr, methodName, importerPackagePath, importerFilePath string) *inspector_dto.Method
	FindFuncSignatureFunc      func(ctx context.Context, pkgAlias, functionName, importerPackagePath, importerFilePath string) *inspector_dto.FunctionSignature
	FindMethodSignatureFunc    func(ctx context.Context, baseType goast.Expr, methodName, importerPackagePath, importerFilePath string) *inspector_dto.FunctionSignature
	GetImplementationIndexFunc func(ctx context.Context) (*inspector_domain.ImplementationIndex, error)
	GetTypeHierarchyIndexFunc  func(ctx context.Context) (*inspector_domain.TypeHierarchyIndex, error)
	GetAllPackagesFunc         func() map[string]*inspector_dto.Package
	LookupNamedFunc            func(ctx context.Context, packagePath, typeName string) *inspector_dto.Type
}

func (m *mockTypeInspector) ResolveExprToNamedType(_ context.Context, _ goast.Expr, _, _ string) (*inspector_dto.Type, string) {
	return nil, ""
}

func (m *mockTypeInspector) LookupNamed(ctx context.Context, packagePath, typeName string) *inspector_dto.Type {
	if m.LookupNamedFunc != nil {
		return m.LookupNamedFunc(ctx, packagePath, typeName)
	}
	return nil
}

func (*mockTypeInspector) ResolveCanonicalNamedType(_ context.Context, _ goast.Expr, _ string) (*inspector_dto.Type, string, bool) {
	return nil, "", false
}

func (m *mockTypeInspector) FindFieldInfoCanonical(ctx context.Context, baseType goast.Expr, _, fieldName, importerPackagePath, importerFilePath string) *inspector_dto.FieldInfo {
	return m.FindFieldInfo(ctx, baseType, fieldName, importerPackagePath, importerFilePath)
}

func (m *mockTypeInspector) ResolveToUnderlyingAST(_ context.Context, typeExpr goast.Expr, _ string) goast.Expr {
	return typeExpr
}

func (m *mockTypeInspector) FindFieldInfo(ctx context.Context, baseType goast.Expr, fieldName, importerPackagePath, importerFilePath string) *inspector_dto.FieldInfo {
	if m.FindFieldInfoFunc != nil {
		return m.FindFieldInfoFunc(ctx, baseType, fieldName, importerPackagePath, importerFilePath)
	}
	return nil
}

func (m *mockTypeInspector) FindMethodInfoCanonical(ctx context.Context, baseType goast.Expr, _, methodName, importerPackagePath, importerFilePath string) *inspector_dto.Method {
	return m.FindMethodInfo(ctx, baseType, methodName, importerPackagePath, importerFilePath)
}

func (m *mockTypeInspector) FindMethodInfo(ctx context.Context, baseType goast.Expr, methodName, importerPackagePath, importerFilePath string) *inspector_dto.Method {
	if m.FindMethodInfoFunc != nil {
		return m.FindMethodInfoFunc(ctx, baseType, methodName, importerPackagePath, importerFilePath)
	}
	return nil
}

func (m *mockTypeInspector) FindFuncInfo(_ context.Context, _, _, _, _ string) *inspector_dto.Function {
	return nil
}

func (m *mockTypeInspector) FindFuncSignature(ctx context.Context, pkgAlias, functionName, importerPackagePath, importerFilePath string) *inspector_dto.FunctionSignature {
	if m.FindFuncSignatureFunc != nil {
		return m.FindFuncSignatureFunc(ctx, pkgAlias, functionName, importerPackagePath, importerFilePath)
	}
	return nil
}

func (m *mockTypeInspector) FindMethodSignature(ctx context.Context, baseType goast.Expr, methodName, importerPackagePath, importerFilePath string) *inspector_dto.FunctionSignature {
	if m.FindMethodSignatureFunc != nil {
		return m.FindMethodSignatureFunc(ctx, baseType, methodName, importerPackagePath, importerFilePath)
	}
	return nil
}

func (m *mockTypeInspector) GetImplementationIndex(ctx context.Context) (*inspector_domain.ImplementationIndex, error) {
	if m.GetImplementationIndexFunc != nil {
		return m.GetImplementationIndexFunc(ctx)
	}
	return nil, nil
}

func (m *mockTypeInspector) GetTypeHierarchyIndex(ctx context.Context) (*inspector_domain.TypeHierarchyIndex, error) {
	if m.GetTypeHierarchyIndexFunc != nil {
		return m.GetTypeHierarchyIndexFunc(ctx)
	}
	return nil, nil
}

func (m *mockTypeInspector) LookupPackage(_ context.Context, packagePath string) (*inspector_dto.Package, bool) {
	if m.GetAllPackagesFunc == nil {
		return nil, false
	}
	pkg, found := m.GetAllPackagesFunc()[packagePath]
	if !found || pkg == nil {
		return nil, false
	}
	return pkg, true
}

var (
	_ TypeInspectorPort = (*mockTypeInspector)(nil)
)

func parseGoSource(t *testing.T, src string) *goast.File {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "test.go", src, parser.AllErrors)
	if err != nil {
		t.Fatalf("parseGoSource: %v", err)
	}
	return f
}

func newTestNodeMultiLine(tagName string, startLine, startCol, endLine, endCol int) *ast_domain.TemplateNode {
	return &ast_domain.TemplateNode{
		TagName:  tagName,
		NodeType: ast_domain.NodeElement,
		Location: ast_domain.Location{
			Line:   safeconv.IntToInt32(startLine),
			Column: safeconv.IntToInt32(startCol),
		},
		OpeningTagRange: ast_domain.Range{
			Start: ast_domain.Location{Line: safeconv.IntToInt32(startLine), Column: safeconv.IntToInt32(startCol)},
			End:   ast_domain.Location{Line: safeconv.IntToInt32(startLine), Column: safeconv.IntToInt32(startCol + len(tagName) + 2)},
		},
		NodeRange: ast_domain.Range{
			Start: ast_domain.Location{Line: safeconv.IntToInt32(startLine), Column: safeconv.IntToInt32(startCol)},
			End:   ast_domain.Location{Line: safeconv.IntToInt32(endLine), Column: safeconv.IntToInt32(endCol)},
		},
		ClosingTagRange: ast_domain.Range{
			Start: ast_domain.Location{Line: safeconv.IntToInt32(endLine), Column: 1},
			End:   ast_domain.Location{Line: safeconv.IntToInt32(endLine), Column: safeconv.IntToInt32(endCol)},
		},
	}
}

func testPageAndPartialComponents() (*annotator_dto.VirtualComponent, *annotator_dto.VirtualComponent) {
	return &annotator_dto.VirtualComponent{HashedName: testPageHash, CanonicalGoPackagePath: "mod/pages", VirtualGoFilePath: "/v/index.go"},
		&annotator_dto.VirtualComponent{HashedName: testPartialHash, CanonicalGoPackagePath: "mod/partials", VirtualGoFilePath: "/v/card.go"}
}

func withTestComponents(virtualModule *annotator_dto.VirtualModule) *annotator_dto.VirtualModule {
	page, partial := testPageAndPartialComponents()
	virtualModule.ComponentsByHash = map[string]*annotator_dto.VirtualComponent{page.HashedName: page, partial.HashedName: partial}
	virtualModule.ComponentsByGoPath = map[string]*annotator_dto.VirtualComponent{page.CanonicalGoPackagePath: page, partial.CanonicalGoPackagePath: partial}
	return virtualModule
}

func testPageAndPartialFrames(pageSymbols, partialSymbols *symboltable.Table) *annotator_dto.EditorScopeFrames {
	page, partial := testPageAndPartialComponents()
	frames := annotator_dto.NewEditorScopeFrames(annotator_dto.EditorScopeFrameKey{Component: page.HashedName},
		&annotator_dto.EditorScope{Symbols: pageSymbols, CurrentGoFullPackagePath: page.CanonicalGoPackagePath, CurrentGoSourcePath: page.VirtualGoFilePath})
	frames.Record(annotator_dto.EditorScopeFrameKey{Component: partial.HashedName, InvocationKey: "inv"},
		&annotator_dto.EditorScope{Symbols: partialSymbols, CurrentGoFullPackagePath: partial.CanonicalGoPackagePath, CurrentGoSourcePath: partial.VirtualGoFilePath})
	return frames
}

func markTestOrigin(node *ast_domain.TemplateNode, hashedName, sourcePath string) *ast_domain.TemplateNode {
	node.GoAnnotations = &ast_domain.GoGeneratorAnnotation{}
	node.GoAnnotations.OriginalPackageAlias = new(hashedName)
	node.GoAnnotations.OriginalSourcePath = new(sourcePath)
	return node
}

func markTestPartialRoot(node *ast_domain.TemplateNode, sourcePath string) *ast_domain.TemplateNode {
	markTestOrigin(node, testPartialHash, sourcePath)
	node.GoAnnotations.PartialInfo = &ast_domain.PartialInvocationInfo{PartialPackageName: testPartialHash, InvocationKey: "inv"}
	return node
}
