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
	"go/parser"
	"go/token"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_domain/optimisation"
	"piko.sh/piko/internal/pml/pml_domain"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/piko/internal/render/render_dto"
	"piko.sh/piko/internal/sfcparser"
	"piko.sh/piko/internal/templater/templater_dto"
)

func TestNewStaticEmitter(t *testing.T) {
	em := &emitter{}
	se := newStaticEmitter(em)

	require.NotNil(t, se, "newStaticEmitter returned nil")

	if se.emitter != em {
		t.Error("Static emitter not linked to parent emitter")
	}

	if se.staticNodeCache == nil {
		t.Error("staticNodeCache not initialised")
	}

	if se.allStaticVarDecls == nil {
		t.Error("allStaticVarDecls not initialised")
	}

	if se.initFunctionStatements == nil {
		t.Error("initFunctionStatements not initialised")
	}
}

func TestRegisterStaticNode_SimpleTextNode(t *testing.T) {
	ctx := context.Background()
	em := createTestEmitter()
	se := newStaticEmitter(em)

	node := &ast_domain.TemplateNode{
		NodeType:    ast_domain.NodeText,
		TextContent: "Hello World",
		Location:    ast_domain.Location{Line: 1, Column: 1},
	}

	identifier, diagnostics := se.registerStaticNode(ctx, node, "")

	require.NotNil(t, identifier, "registerStaticNode returned nil identifier")

	if len(diagnostics) > 0 {
		t.Errorf("Expected no diagnostics, got: %d", len(diagnostics))
	}

	if len(se.staticNodeCache) != 1 {
		t.Errorf("Expected 1 entry in cache, got: %d", len(se.staticNodeCache))
	}

	if len(se.allStaticVarDecls) != 1 {
		t.Errorf("Expected 1 variable declaration, got: %d", len(se.allStaticVarDecls))
	}

	if len(se.initFunctionStatements) == 0 {
		t.Error("Expected init statements to be generated")
	}
}

func TestRegisterStaticNode_Deduplication(t *testing.T) {
	ctx := context.Background()
	em := createTestEmitter()
	se := newStaticEmitter(em)

	node1 := &ast_domain.TemplateNode{
		NodeType:    ast_domain.NodeText,
		TextContent: "Same Content",
		Location:    ast_domain.Location{Line: 1, Column: 1},
	}

	node2 := &ast_domain.TemplateNode{
		NodeType:    ast_domain.NodeText,
		TextContent: "Same Content",
		Location:    ast_domain.Location{Line: 1, Column: 1},
	}

	ident1, _ := se.registerStaticNode(ctx, node1, "")
	ident2, _ := se.registerStaticNode(ctx, node2, "")

	if ident1.Name != ident2.Name {
		t.Errorf("Expected same identifier for identical nodes, got: %s and %s", ident1.Name, ident2.Name)
	}

	if len(se.staticNodeCache) != 1 {
		t.Errorf("Expected 1 cache entry for deduplicated nodes, got: %d", len(se.staticNodeCache))
	}
}

func TestRegisterStaticNode_LowersTheFormTheStageLeft(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name                  string
		prerendered           []bool
		wantDistinctVariables bool
	}{
		{name: "a node carrying bytes becomes a stub that writes them", prerendered: []bool{true}},
		{name: "a node without bytes is built in the init function", prerendered: []bool{false}},
		{name: "both forms of one subtree never share a variable", prerendered: []bool{true, false}, wantDistinctVariables: true},
		{name: "one prerendered subtree registered twice shares its variable", prerendered: []bool{true, true}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			emitter := createTestEmitter()
			emitter.attributePlanner = testPlanner(emitter, "")
			staticEmitter := newStaticEmitter(emitter)

			identifiers := make([]string, 0, len(testCase.prerendered))
			for _, prerendered := range testCase.prerendered {
				node := materialisedInScope(t, buildParitySubtree("Hello", "greeting"), "", "")
				if prerendered {
					node.PrerenderedHTML = []byte("<div>bytes</div>")
				}
				identifier, diagnostics := staticEmitter.registerStaticNode(t.Context(), node, "")
				require.Empty(t, diagnostics)
				identifiers = append(identifiers, identifier.Name)
			}

			interpreter := newStaticInitInterpreter(t)
			interpreter.run(staticEmitter.initFunctionStatements)
			for index, identifier := range identifiers {
				bytes, prerendered := interpreter.prerenderedHTML[identifier]
				assert.Equal(t, testCase.prerendered[index], prerendered, "registration %d", index)
				if prerendered {
					assert.Equal(t, "<div>bytes</div>", string(bytes))
					assert.Empty(t, interpreter.node(identifier).TagName, "a stub carries only its node type and bytes")
				} else {
					assert.Equal(t, "div", interpreter.node(identifier).TagName)
				}
			}
			assert.Equal(t, testCase.wantDistinctVariables, identifiers[0] != identifiers[len(identifiers)-1])
		})
	}
}

func TestRegisterStaticNode_DifferentNodes(t *testing.T) {
	ctx := context.Background()
	em := createTestEmitter()
	se := newStaticEmitter(em)

	node1 := &ast_domain.TemplateNode{
		NodeType:    ast_domain.NodeText,
		TextContent: "First",
		Location:    ast_domain.Location{Line: 1, Column: 1},
	}

	node2 := &ast_domain.TemplateNode{
		NodeType:    ast_domain.NodeText,
		TextContent: "Second",
		Location:    ast_domain.Location{Line: 2, Column: 1},
	}

	ident1, _ := se.registerStaticNode(ctx, node1, "")
	ident2, _ := se.registerStaticNode(ctx, node2, "")

	if ident1.Name == ident2.Name {
		t.Error("Expected different identifiers for different nodes")
	}

	if len(se.staticNodeCache) != 2 {
		t.Errorf("Expected 2 cache entries, got: %d", len(se.staticNodeCache))
	}
}

func TestRegisterStaticNode_ElementWithAttributes(t *testing.T) {
	ctx := context.Background()
	em := createTestEmitter()
	se := newStaticEmitter(em)

	node := &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "div",
		Attributes: []ast_domain.HTMLAttribute{
			{Name: "class", Value: "container"},
			{Name: "id", Value: "main"},
		},
		Location: ast_domain.Location{Line: 1, Column: 1},
	}

	identifier, diagnostics := se.registerStaticNode(ctx, node, "")

	require.NotNil(t, identifier, "registerStaticNode returned nil identifier")

	if len(diagnostics) > 0 {
		t.Errorf("Unexpected diagnostics: %v", diagnostics)
	}

	foundAttributeInit := false
	for _, statement := range se.initFunctionStatements {
		if assignStmt, ok := statement.(*goast.AssignStmt); ok {
			for _, leftHandSide := range assignStmt.Lhs {
				if selExpr, ok := leftHandSide.(*goast.SelectorExpr); ok {
					if selExpr.Sel.Name == "Attributes" {
						foundAttributeInit = true
						break
					}
				}
			}
		}
	}

	if !foundAttributeInit {
		t.Error("Expected Attributes initialisation in init statements")
	}
}

func TestRegisterStaticNode_ElementWithChildren(t *testing.T) {
	ctx := context.Background()
	em := createTestEmitter()
	se := newStaticEmitter(em)

	node := &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "div",
		Children: []*ast_domain.TemplateNode{
			{
				NodeType:    ast_domain.NodeText,
				TextContent: "Child text",
				Location:    ast_domain.Location{Line: 2, Column: 1},
			},
		},
		Location: ast_domain.Location{Line: 1, Column: 1},
	}

	identifier, diagnostics := se.registerStaticNode(ctx, node, "")

	require.NotNil(t, identifier, "registerStaticNode returned nil identifier")

	if len(diagnostics) > 0 {
		t.Errorf("Unexpected diagnostics: %v", diagnostics)
	}

	if len(se.allStaticVarDecls) < 2 {
		t.Errorf("Expected at least 2 variable declarations (parent + child), got: %d", len(se.allStaticVarDecls))
	}
}

func TestRegisterStaticNode_WithKey(t *testing.T) {
	ctx := context.Background()
	em := createTestEmitter()
	se := newStaticEmitter(em)

	keyExpr := &ast_domain.StringLiteral{
		Value:            "item-1",
		GoAnnotations:    nil,
		RelativeLocation: ast_domain.Location{},
		SourceLength:     0,
	}

	node := &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "div",
		Key:      keyExpr,
		Location: ast_domain.Location{Line: 1, Column: 1},
	}

	identifier, diagnostics := se.registerStaticNode(ctx, materialisedFor(t, em, node), "")

	require.NotNil(t, identifier, "registerStaticNode returned nil identifier")

	if len(diagnostics) > 0 {
		t.Errorf("Unexpected diagnostics: %v", diagnostics)
	}

	foundKeyAttribute := false
	for _, statement := range se.initFunctionStatements {
		if assignStmt, ok := statement.(*goast.AssignStmt); ok {
			if len(assignStmt.Rhs) > 0 {
				if callExpr, ok := assignStmt.Rhs[0].(*goast.CallExpr); ok {
					if identifier, ok := callExpr.Fun.(*goast.Ident); ok {
						if identifier.Name == "append" {

							if len(callExpr.Args) > 1 {
								foundKeyAttribute = true
								break
							}
						}
					}
				}
			}
		}
	}

	if !foundKeyAttribute {
		t.Error("Expected p-key attribute in init statements")
	}
}

func TestRegisterStaticNode_WithInvalidKey(t *testing.T) {
	ctx := context.Background()
	em := createTestEmitter()
	se := newStaticEmitter(em)

	keyExpr := &ast_domain.Identifier{
		Name:             "dynamicKey",
		GoAnnotations:    nil,
		RelativeLocation: ast_domain.Location{},
		SourceLength:     0,
	}

	node := &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "div",
		Key:      keyExpr,
		Location: ast_domain.Location{Line: 1, Column: 1},
	}

	_, diagnostics := se.registerStaticNode(ctx, node, "")

	if len(diagnostics) == 0 {
		t.Error("Expected diagnostic for non-literal key in static node")
	}

	foundKeyError := false
	for _, diagnostic := range diagnostics {
		if diagnostic.Severity == ast_domain.Error {
			foundKeyError = true
			break
		}
	}

	if !foundKeyError {
		t.Error("Expected error diagnostic for invalid key")
	}
}

func TestBuildDeclarations(t *testing.T) {
	ctx := context.Background()
	em := createTestEmitter()
	se := newStaticEmitter(em)

	node1 := createMockTemplateNode(ast_domain.NodeText, "", "Text 1")
	node2 := createMockTemplateNode(ast_domain.NodeText, "", "Text 2")

	se.registerStaticNode(ctx, node1, "")
	se.registerStaticNode(ctx, node2, "")

	declaration := se.buildDeclarations()

	require.NotNil(t, declaration, "buildDeclarations returned nil")

	genDecl, ok := declaration.(*goast.GenDecl)
	if !ok {
		t.Fatalf("Expected *goast.GenDecl, got: %T", declaration)
	}

	if genDecl.Tok != token.VAR {
		t.Error("Declaration should be VAR")
	}

	if len(genDecl.Specs) != 2 {
		t.Errorf("Expected 2 variable specs, got: %d", len(genDecl.Specs))
	}

	for i, spec := range genDecl.Specs {
		if _, ok := spec.(*goast.ValueSpec); !ok {
			t.Errorf("Spec %d is not a ValueSpec: %T", i, spec)
		}
	}
}

func TestBuildDeclarations_Empty(t *testing.T) {
	em := createTestEmitter()
	se := newStaticEmitter(em)

	declaration := se.buildDeclarations()

	if declaration != nil {
		t.Error("buildDeclarations should return nil when no nodes registered")
	}
}

func TestBuildInitFunction(t *testing.T) {
	ctx := context.Background()
	em := createTestEmitter()
	se := newStaticEmitter(em)

	node := createMockTemplateNode(ast_domain.NodeText, "", "Test")
	se.registerStaticNode(ctx, node, "")

	initFunc := se.buildInitFunction()

	require.NotNil(t, initFunc, "buildInitFunction returned nil")

	funcDecl, ok := initFunc.(*goast.FuncDecl)
	if !ok {
		t.Fatalf("Expected *goast.FuncDecl, got: %T", initFunc)
	}

	if funcDecl.Name.Name != "init" {
		t.Errorf("Expected function name 'init', got: %s", funcDecl.Name.Name)
	}

	if len(funcDecl.Body.List) == 0 {
		t.Error("Init function should have statements")
	}
}

func TestBuildInitFunction_Empty(t *testing.T) {
	em := createTestEmitter()
	se := newStaticEmitter(em)

	initFunc := se.buildInitFunction()

	if initFunc != nil {
		t.Error("buildInitFunction should return nil when no init statements")
	}
}

func TestIsContainerNode(t *testing.T) {
	se := &staticEmitter{}

	tests := []struct {
		name        string
		nodeType    ast_domain.NodeType
		isContainer bool
	}{
		{name: "element is container", nodeType: ast_domain.NodeElement, isContainer: true},
		{name: "fragment is container", nodeType: ast_domain.NodeFragment, isContainer: true},
		{name: "text is not container", nodeType: ast_domain.NodeText, isContainer: false},
		{name: "comment is not container", nodeType: ast_domain.NodeComment, isContainer: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			node := &ast_domain.TemplateNode{NodeType: tt.nodeType}
			result := se.isContainerNode(node)

			if result != tt.isContainer {
				t.Errorf("Expected isContainerNode=%v for %s, got: %v",
					tt.isContainer, tt.nodeType, result)
			}
		})
	}
}

func TestRegisterStaticVarDecl(t *testing.T) {
	em := createTestEmitter()
	se := newStaticEmitter(em)

	node := &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeText,
		Location: ast_domain.Location{Line: 1, Column: 1},
	}

	varName := "staticNode_1"
	varIdent := cachedIdent(varName)

	se.registerStaticVarDecl(node, varName, varIdent)

	if len(se.allStaticVarDecls) != 1 {
		t.Fatalf("Expected 1 var decl, got: %d", len(se.allStaticVarDecls))
	}

	spec, exists := se.allStaticVarDecls[varName]
	if !exists {
		t.Fatal("Variable declaration not registered")
	}

	if len(spec.Names) != 1 || spec.Names[0].Name != varName {
		t.Error("Variable name mismatch in spec")
	}

	if _, ok := spec.Type.(*goast.StarExpr); !ok {
		t.Errorf("Expected pointer type, got: %T", spec.Type)
	}
}

func createTestEmitter() *emitter {
	em := &emitter{
		ctx: NewEmitterContext(),
		AnnotationResult: &annotator_dto.AnnotationResult{
			VirtualModule: &annotator_dto.VirtualModule{
				ComponentsByHash: map[string]*annotator_dto.VirtualComponent{},
			},
		},
	}
	return em
}

func TestByteLit(t *testing.T) {
	t.Parallel()

	result := byteLit([]byte("hello"))

	callExpr, ok := result.(*goast.CallExpr)
	require.True(t, ok, "expected *goast.CallExpr, got %T", result)

	arrayType, ok := callExpr.Fun.(*goast.ArrayType)
	require.True(t, ok, "expected Fun to be *goast.ArrayType, got %T", callExpr.Fun)

	eltIdent, ok := arrayType.Elt.(*goast.Ident)
	require.True(t, ok, "expected Elt to be *goast.Ident, got %T", arrayType.Elt)
	assert.Equal(t, "byte", eltIdent.Name)

	require.Len(t, callExpr.Args, 1, "expected exactly 1 argument")

	basicLit, ok := callExpr.Args[0].(*goast.BasicLit)
	require.True(t, ok, "expected argument to be *goast.BasicLit, got %T", callExpr.Args[0])
	assert.Contains(t, basicLit.Value, "hello")
}

func TestComputeAttrHash(t *testing.T) {
	t.Parallel()

	t.Run("empty attrs returns empty string", func(t *testing.T) {
		t.Parallel()

		result := computeAttrHash([]optimisation.AttributeEntry{})
		assert.Empty(t, result)
	})

	t.Run("single attr returns non-empty string", func(t *testing.T) {
		t.Parallel()

		result := computeAttrHash([]optimisation.AttributeEntry{
			{Name: "class", Value: "container"},
		})
		assert.NotEmpty(t, result)
	})

	t.Run("same attrs return same hash", func(t *testing.T) {
		t.Parallel()

		attrs := []optimisation.AttributeEntry{
			{Name: "class", Value: "container"},
			{Name: "id", Value: "main"},
		}
		result1 := computeAttrHash(attrs)
		result2 := computeAttrHash(attrs)
		assert.Equal(t, result1, result2)
	})

	t.Run("different attrs return different hash", func(t *testing.T) {
		t.Parallel()

		attrs1 := []optimisation.AttributeEntry{
			{Name: "class", Value: "container"},
		}
		attrs2 := []optimisation.AttributeEntry{
			{Name: "class", Value: "wrapper"},
		}
		result1 := computeAttrHash(attrs1)
		result2 := computeAttrHash(attrs2)
		assert.NotEqual(t, result1, result2)
	})
}

const (
	sharedHoistRenderCount = 8
	sharedHoistRepetitions = 3
)

func buildSharedHoistSubtree() *ast_domain.TemplateNode {
	return &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "section",
		Attributes: []ast_domain.HTMLAttribute{
			{Name: "class", Value: "card"},
			{Name: "title", Value: "Card & <title>"},
		},
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{IsStatic: true, IsStructurallyStatic: true},
		Children: []*ast_domain.TemplateNode{
			{NodeType: ast_domain.NodeText, TextContent: "Heading"},
			{
				NodeType:   ast_domain.NodeElement,
				TagName:    "p",
				Attributes: []ast_domain.HTMLAttribute{{Name: "class", Value: "body"}},
				Children: []*ast_domain.TemplateNode{
					{NodeType: ast_domain.NodeText, TextContent: "Body text"},
				},
			},
			{NodeType: ast_domain.NodeComment, TextContent: "note"},
		},
	}
}

func registerSharedHoistedNode(t *testing.T) *ast_domain.TemplateNode {
	t.Helper()
	emitter := createTestEmitter()
	staticEmitter := newStaticEmitter(emitter)
	identifier, diagnostics := staticEmitter.registerStaticNode(t.Context(), buildSharedHoistSubtree(), "pages_main_1234")
	require.Empty(t, diagnostics)

	interpreter := newStaticInitInterpreter(t)
	interpreter.run(staticEmitter.initFunctionStatements)
	return interpreter.node(identifier.Name)
}

func treeSharingHoistedNode(hoisted *ast_domain.TemplateNode) *ast_domain.TemplateAST {
	children := make([]*ast_domain.TemplateNode, 0, sharedHoistRepetitions)
	for range sharedHoistRepetitions {
		children = append(children, hoisted)
	}
	return &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{
			{NodeType: ast_domain.NodeElement, TagName: "main", Children: children},
		},
	}
}

func renderConcurrently(t *testing.T, render func() (string, error)) []string {
	t.Helper()
	outputs := make([]string, sharedHoistRenderCount)
	errs := make([]error, sharedHoistRenderCount)
	var wg sync.WaitGroup
	for i := range sharedHoistRenderCount {
		wg.Go(func() {
			outputs[i], errs[i] = render()
		})
	}
	wg.Wait()
	for _, err := range errs {
		require.NoError(t, err)
	}
	return outputs
}

func TestHoistedNode_PageRenderingNeverMutatesASharedNode(t *testing.T) {
	t.Parallel()

	hoisted := registerSharedHoistedNode(t)
	before := hoisted.DeepClone()
	renderer := render_domain.NewRenderOrchestrator(nil, nil, nil, nil)

	outputs := renderConcurrently(t, func() (string, error) {
		return renderer.RenderASTToString(t.Context(), render_domain.RenderASTToStringOptions{
			Template: treeSharingHoistedNode(hoisted),
		})
	})

	assert.Equal(t, before, hoisted.DeepClone())
	for _, output := range outputs {
		assert.Equal(t, outputs[0], output)
		assert.Equal(t, sharedHoistRepetitions, strings.Count(output, "Body text"))
	}
}

func TestHoistedNode_EmailRenderingNeverMutatesASharedNode(t *testing.T) {
	t.Parallel()

	hoisted := registerSharedHoistedNode(t)
	before := hoisted.DeepClone()
	renderer := render_domain.NewRenderOrchestrator(&pml_domain.MockTransformer{}, nil, nil, nil)

	for range sharedHoistRenderCount {
		var builder strings.Builder
		_, err := renderer.RenderEmail(t.Context(), &builder, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil), render_domain.RenderEmailOptions{
			Template: treeSharingHoistedNode(hoisted),
			Metadata: &templater_dto.InternalMetadata{},
			PageID:   "emails/welcome",
			Styling:  ".card { color: red; } .body { margin: 0; }",
		})
		require.NoError(t, err)
		assert.Equal(t, sharedHoistRepetitions, strings.Count(builder.String(), "Body text"))
	}

	assert.Equal(t, before, hoisted.DeepClone())
}

func TestStaticNodeCacheKey(t *testing.T) {
	t.Parallel()

	paragraph := func(attributes ...ast_domain.HTMLAttribute) *ast_domain.TemplateNode {
		return &ast_domain.TemplateNode{
			NodeType: ast_domain.NodeElement,
			TagName:  "div",
			Children: []*ast_domain.TemplateNode{{NodeType: ast_domain.NodeElement, TagName: "p", Attributes: attributes}},
		}
	}
	testCases := []struct {
		left      *ast_domain.TemplateNode
		right     *ast_domain.TemplateNode
		name      string
		leftScope string
		sameKey   bool
	}{
		{name: "equal subtrees share a key", left: paragraph(ast_domain.HTMLAttribute{Name: "id", Value: "a"}), right: paragraph(ast_domain.HTMLAttribute{Name: "id", Value: "a"}), sameKey: true},
		{name: "a different attribute value", left: paragraph(ast_domain.HTMLAttribute{Name: "id", Value: "a"}), right: paragraph(ast_domain.HTMLAttribute{Name: "id", Value: "b"})},
		{name: "a different attribute position", left: paragraph(ast_domain.HTMLAttribute{Name: "id", Value: "a"}), right: paragraph(ast_domain.HTMLAttribute{Name: "id", Value: "a", Location: ast_domain.Location{Line: 2, Column: 4}})},
		{name: "a name and value split differently", left: paragraph(ast_domain.HTMLAttribute{Name: "ab", Value: "c"}), right: paragraph(ast_domain.HTMLAttribute{Name: "a", Value: "bc"})},
		{name: "an attribute on another node of the subtree", left: paragraph(ast_domain.HTMLAttribute{Name: "id", Value: "a"}), right: &ast_domain.TemplateNode{
			NodeType:   ast_domain.NodeElement,
			TagName:    "div",
			Attributes: []ast_domain.HTMLAttribute{{Name: "id", Value: "a"}},
			Children:   []*ast_domain.TemplateNode{{NodeType: ast_domain.NodeElement, TagName: "p"}},
		}},
		{name: "a different scope", left: paragraph(), right: paragraph(), leftScope: "partials_card_1111"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			left := staticNodeCacheKey(testCase.left, testCase.leftScope)
			right := staticNodeCacheKey(testCase.right, "")

			assert.Equal(t, testCase.sameKey, left == right)
		})
	}
}

func TestStaticPrerender_EscapesLikeHoistedEmission(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name           string
		textValue      string
		attributeValue string
		wantContains   []string
	}{
		{
			name:           "decoded entities",
			textValue:      "<b>bold</b> & more",
			attributeValue: `say "hi" & <wave>`,
			wantContains: []string{
				"&lt;b&gt;bold&lt;/b&gt; &amp; more",
				`title="say &quot;hi&quot; &amp; &lt;wave&gt;"`,
			},
		},
		{
			name:           "attribute breakout attempt",
			textValue:      "</div><script>alert(1)</script>",
			attributeValue: `x" onmouseover="alert(1)`,
			wantContains: []string{
				"&lt;/div&gt;&lt;script&gt;alert(1)&lt;/script&gt;",
				`title="x&quot; onmouseover=&quot;alert(1)"`,
			},
		},
		{
			name:           "single quotes and unicode",
			textValue:      "it's café 東京 🚀",
			attributeValue: "'quoted'",
			wantContains: []string{
				"it&#39;s café 東京 🚀",
				`title="&#39;quoted&#39;"`,
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			renderer := render_domain.NewRenderOrchestrator(nil, nil, nil, nil)
			hoisted := renderHoistedSubtree(t, renderer, buildParitySubtree(testCase.textValue, testCase.attributeValue))
			prerendered := renderPrerenderedSubtree(t, renderer, buildParitySubtree(testCase.textValue, testCase.attributeValue))

			assert.Equal(t, hoisted, prerendered)
			for _, want := range testCase.wantContains {
				assert.Contains(t, prerendered, want)
			}
		})
	}
}

func TestStaticPrerender_LeavesSourceNodeUnchanged(t *testing.T) {
	t.Parallel()

	renderer := render_domain.NewRenderOrchestrator(nil, nil, nil, nil)
	node := buildParitySubtree("<b>", `"q"`)
	renderPrerenderedSubtree(t, renderer, node)

	assert.Equal(t, "<b>", node.Children[0].TextContent)
	assert.Equal(t, `"q"`, node.Attributes[0].Value)
}

func TestStaticPrerender_RefScopeAndKeyMatchHoistedEmission(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name           string
		partialScopeID string
		componentHash  string
		wantContains   []string
	}{
		{
			name:           "scoped component with a hash",
			partialScopeID: "partial_abc",
			componentHash:  "partial_abc",
			wantContains: []string{
				`<section partial="partial_abc" p-key="r.0:x" p-ref="cardx" data-pk-partial="partial_abc" class="card" title="x">`,
				`<p partial="partial_abc" p-key="r.0:0" p-ref="intro" data-pk-partial="partial_abc" id="intro">`,
			},
		},
		{
			name:           "unscoped without a hash",
			partialScopeID: "",
			componentHash:  "",
			wantContains: []string{
				`<section p-key="r.0:x" p-ref="cardx" class="card" title="x">`,
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			renderer := render_domain.NewRenderOrchestrator(nil, nil, nil, nil)
			hoisted := renderHoistedScopedSubtree(t, renderer, buildScopedParitySubtree("text", "x"), testCase.partialScopeID, testCase.componentHash)
			prerendered := renderPrerenderedScopedSubtree(t, renderer, buildScopedParitySubtree("text", "x"), testCase.partialScopeID, testCase.componentHash)

			assert.Equal(t, hoisted, prerendered)
			for _, want := range testCase.wantContains {
				assert.Contains(t, prerendered, want)
			}
		})
	}
}

func FuzzStaticPrerenderMatchesHoistedEmission(f *testing.F) {
	f.Add("<b>bold</b> & more", `say "hi" & <wave>`)
	f.Add("</div><script>alert(1)</script>", `x" onmouseover="alert(1)`)
	f.Add("it's café 東京 🚀", "'quoted'")
	f.Add("", "")
	f.Add("&amp;&lt;", "\x00\xff")

	renderer := render_domain.NewRenderOrchestrator(nil, nil, nil, nil)

	f.Fuzz(func(t *testing.T, textValue string, attributeValue string) {
		hoisted := renderHoistedSubtree(t, renderer, buildParitySubtree(textValue, attributeValue))
		prerendered := renderPrerenderedSubtree(t, renderer, buildParitySubtree(textValue, attributeValue))
		require.Equal(t, hoisted, prerendered)

		scopedHoisted := renderHoistedScopedSubtree(t, renderer, buildScopedParitySubtree(textValue, attributeValue), "partial_abc", "partial_abc")
		scopedPrerendered := renderPrerenderedScopedSubtree(t, renderer, buildScopedParitySubtree(textValue, attributeValue), "partial_abc", "partial_abc")
		require.Equal(t, scopedHoisted, scopedPrerendered)
	})
}

const (
	minimumCorpusStaticSubtrees = 374
	corpusComponentHash         = "partials_corpus_0a1b2c3d"
)

func TestPrerenderedBytesRenderLikeTheHoistedFormAndThePreviewAcrossTheGoldenCorpus(t *testing.T) {
	t.Parallel()

	renderer := render_domain.NewRenderOrchestrator(nil, nil, nil, nil)
	compared, renderTime := 0, 0
	for _, templatePath := range goldenCorpusTemplates(t) {
		for _, root := range fullyStaticSubtrees(parseCorpusTemplate(t, templatePath)) {
			folded := prerenderedInScope(t, renderer, annotatedAsFullyStatic(root), "", corpusComponentHash)
			require.True(t, folded.IsHoisted, "%s: <%s> is not hoisted", templatePath, root.TagName)
			if folded.PrerenderedHTML == nil {
				renderTime++
				continue
			}
			compared++

			hoisted := *folded
			hoisted.PrerenderedHTML = nil
			fromHoistedForm := renderHoistedForm(t, renderer, &hoisted, "", corpusComponentHash)
			fromPreview, err := renderer.RenderStaticNode(t.Context(), previewedInScope(t, root, "", corpusComponentHash), render_dto.StaticRenderOptions{})
			require.NoError(t, err)
			assert.Equal(t, fromHoistedForm, string(folded.PrerenderedHTML), "%s: <%s> prerenders differently from its hoisted form", templatePath, root.TagName)
			assert.Equal(t, string(fromPreview), string(folded.PrerenderedHTML), "%s: <%s> renders differently in the preview", templatePath, root.TagName)
		}
	}
	t.Logf("compared %d prerendered subtrees; %d more need render-time work and stay hoisted", compared, renderTime)
	require.GreaterOrEqual(t, compared, minimumCorpusStaticSubtrees, "the corpus yielded too few prerendered subtrees to guard anything")
}

func goldenCorpusTemplates(t *testing.T) []string {
	t.Helper()
	root := filepath.Join("..", "..", "generator_test", "generator", "testdata")
	var templates []string
	require.NoError(t, filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() && (entry.Name() == "dist" || entry.Name() == ".piko") {
			return filepath.SkipDir
		}
		if !entry.IsDir() && strings.HasSuffix(path, ".pk") && strings.Contains(filepath.ToSlash(path), "/src/") {
			templates = append(templates, path)
		}
		return nil
	}))
	require.NotEmpty(t, templates)
	return templates
}

func parseCorpusTemplate(t *testing.T, templatePath string) *ast_domain.TemplateAST {
	t.Helper()
	content, err := os.ReadFile(templatePath)
	require.NoError(t, err)
	sfc, err := sfcparser.Parse(content)
	if err != nil || strings.TrimSpace(sfc.Template) == "" {
		return nil
	}
	tree, err := ast_domain.ParseWithOptions(t.Context(), sfc.Template, templatePath, nil, &ast_domain.ParseOptions{
		RawMode:                false,
		DecodeStaticAttributes: true,
		PreserveRawText:        false,
	})
	if err != nil {
		return nil
	}
	return tree
}

func fullyStaticSubtrees(tree *ast_domain.TemplateAST) []*ast_domain.TemplateNode {
	if tree == nil {
		return nil
	}
	var roots []*ast_domain.TemplateNode
	var visit func(node *ast_domain.TemplateNode)
	visit = func(node *ast_domain.TemplateNode) {
		if node.NodeType == ast_domain.NodeElement && isFullyStatic(node) {
			roots = append(roots, node)
			return
		}
		for _, child := range node.Children {
			visit(child)
		}
	}
	for _, root := range tree.RootNodes {
		visit(root)
	}
	return roots
}

func isFullyStatic(node *ast_domain.TemplateNode) bool {
	if len(node.Directives()) > 0 || len(node.DynamicAttributes()) > 0 || len(node.RichText()) > 0 ||
		node.GetDirective(ast_domain.DirectiveIf) != nil || node.GetDirective(ast_domain.DirectiveFor) != nil || node.GetDirective(ast_domain.DirectiveShow) != nil || node.GetDirective(ast_domain.DirectiveText) != nil || node.GetDirective(ast_domain.DirectiveHTML) != nil ||
		len(node.OnEvents()) > 0 || len(node.CustomEvents()) > 0 ||
		strings.Contains(node.TagName, ":") || strings.Contains(node.TagName, "-") ||
		node.NodeType == ast_domain.NodeRawHTML {
		return false
	}
	for _, child := range node.Children {
		if !isFullyStatic(child) {
			return false
		}
	}
	return true
}

func annotatedAsFullyStatic(node *ast_domain.TemplateNode) *ast_domain.TemplateNode {
	annotated := node.DeepClone()
	var annotate func(*ast_domain.TemplateNode)
	annotate = func(current *ast_domain.TemplateNode) {
		current.GoAnnotations = &ast_domain.GoGeneratorAnnotation{IsStatic: true, IsStructurallyStatic: true, IsFullyPrerenderable: true}
		current.SetDirective(ast_domain.DirectiveElse, nil)
		current.SetDirective(ast_domain.DirectiveElseIf, nil)
		for _, child := range current.Children {
			annotate(child)
		}
	}
	annotate(annotated)
	return annotated
}

const (
	minimumGoldenPrerenderedStubs = 503
)

func TestGoldenPrerenderedStubsRenderLikeTheirHoistedFormAcrossEveryGolden(t *testing.T) {
	t.Parallel()

	renderer := render_domain.NewRenderOrchestrator(nil, nil, nil, nil)
	root := filepath.Join("..", "..", "generator_test", "generator", "testdata")
	compared := 0
	require.NoError(t, filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || entry.IsDir() || entry.Name() != "golden.go" || !strings.Contains(filepath.ToSlash(path), "/golden/") {
			return walkErr
		}
		stubs := initAssignments(t, path)
		prerendered := newStaticInitInterpreter(t)
		for _, statement := range stubs {
			if isPrerenderedStubStatement(statement) {
				prerendered.run([]goast.Stmt{statement})
			}
		}
		if len(prerendered.prerenderedHTML) == 0 {
			return nil
		}
		playground := initAssignments(t, strings.Replace(filepath.ToSlash(path), "/golden/", "/golden_playground/", 1))
		for name, bytes := range prerendered.prerenderedHTML {
			hoisted := newStaticInitInterpreter(t)
			hoisted.run(statementsBuilding(playground, name))
			rendered, err := renderer.RenderStaticNode(t.Context(), hoisted.node(name), render_dto.StaticRenderOptions{})
			require.NoError(t, err)
			assert.Equal(t, string(rendered), string(bytes), "%s: %s prerenders differently from its hoisted form", path, name)
			compared++
		}
		return nil
	}))
	t.Logf("compared %d prerendered stubs with their hoisted form", compared)
	require.GreaterOrEqual(t, compared, minimumGoldenPrerenderedStubs, "the goldens yielded too few prerendered stubs to guard anything")
}

func initAssignments(t *testing.T, path string) []goast.Stmt {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
	require.NoError(t, err, "%s has no counterpart", path)
	var statements []goast.Stmt
	for _, declaration := range file.Decls {
		function, ok := declaration.(*goast.FuncDecl)
		if ok && function.Name.Name == "init" && function.Recv == nil {
			statements = append(statements, function.Body.List...)
		}
	}
	return statements
}

func isPrerenderedStubStatement(statement goast.Stmt) bool {
	assignment, ok := statement.(*goast.AssignStmt)
	if !ok || len(assignment.Lhs) != 1 {
		return false
	}
	if selector, isSelector := assignment.Lhs[0].(*goast.SelectorExpr); isSelector {
		return selector.Sel.Name == "PrerenderedHTML"
	}
	return false
}

func statementsBuilding(statements []goast.Stmt, name string) []goast.Stmt {
	var building []goast.Stmt
	for _, statement := range statements {
		assignment, ok := statement.(*goast.AssignStmt)
		if !ok || len(assignment.Lhs) != 1 {
			continue
		}
		target := assignment.Lhs[0]
		if selector, isSelector := target.(*goast.SelectorExpr); isSelector {
			target = selector.X
		}
		identifier, isIdent := target.(*goast.Ident)
		if isIdent && (identifier.Name == name || strings.HasPrefix(identifier.Name, name+"_")) {
			building = append(building, statement)
		}
	}
	return building
}
