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

package annotator_domain

import (
	goast "go/ast"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/testutil/allocbudget"
)

type scopeFixture struct {
	result   *annotator_dto.AnnotationResult
	itemType *ast_domain.ResolvedTypeInfo
	nodes    map[string]*ast_domain.TemplateNode
}

func newScopeFixture(withPartialFrame bool) scopeFixture {
	page := &annotator_dto.VirtualComponent{HashedName: "pages_index", CanonicalGoPackagePath: "example.org/pages", VirtualGoFilePath: "/v/index.go"}
	card := &annotator_dto.VirtualComponent{HashedName: "partials_card", CanonicalGoPackagePath: "example.org/partials", VirtualGoFilePath: "/v/card.go"}
	virtualModule := &annotator_dto.VirtualModule{
		ComponentsByHash:   map[string]*annotator_dto.VirtualComponent{page.HashedName: page, card.HashedName: card},
		ComponentsByGoPath: map[string]*annotator_dto.VirtualComponent{page.CanonicalGoPackagePath: page, card.CanonicalGoPackagePath: card},
	}

	itemType := &ast_domain.ResolvedTypeInfo{TypeExpression: goast.NewIdent("Item"), CanonicalPackagePath: "example.org/pages"}
	indexType := &ast_domain.ResolvedTypeInfo{TypeExpression: goast.NewIdent("int")}
	loop := &ast_domain.ForInExpression{
		ItemVariable:  &ast_domain.Identifier{Name: "item", GoAnnotations: &ast_domain.GoGeneratorAnnotation{ResolvedType: itemType}},
		IndexVariable: &ast_domain.Identifier{Name: "i", GoAnnotations: &ast_domain.GoGeneratorAnnotation{ResolvedType: indexType}},
		Collection:    &ast_domain.Identifier{Name: "items"},
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{ResolvedType: &ast_domain.ResolvedTypeInfo{TypeExpression: goast.NewIdent("Items")}},
	}
	invocation := &ast_domain.PartialInvocationInfo{PartialPackageName: card.HashedName, InvocationKey: "inv1"}

	span := &ast_domain.TemplateNode{TagName: "span"}
	section := (&ast_domain.TemplateNode{TagName: "section", Children: []*ast_domain.TemplateNode{span}}).
		SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{Type: ast_domain.DirectiveFor, Expression: loop})
	paragraph := &ast_domain.TemplateNode{TagName: "p", GoAnnotations: origin(card.HashedName, "/p/card.pk")}
	slotted := &ast_domain.TemplateNode{TagName: "em", GoAnnotations: origin(page.HashedName, "/p/index.pk")}
	cardAnnotations := origin(card.HashedName, "/p/card.pk")
	cardAnnotations.PartialInfo = invocation
	cardRoot := &ast_domain.TemplateNode{TagName: "article", GoAnnotations: cardAnnotations, Children: []*ast_domain.TemplateNode{paragraph, slotted}}
	root := &ast_domain.TemplateNode{TagName: "div", Children: []*ast_domain.TemplateNode{section, cardRoot}}

	pageSymbols := NewSymbolTable(nil)
	pageSymbols.Define(Symbol{Name: "state", CodeGenVarName: "pageData", TypeInfo: nil, SourceInvocationKey: ""})
	frames := annotator_dto.NewEditorScopeFrames(annotator_dto.EditorScopeFrameKey{Component: page.HashedName},
		&annotator_dto.EditorScope{Symbols: pageSymbols, CurrentGoFullPackagePath: page.CanonicalGoPackagePath, CurrentGoSourcePath: page.VirtualGoFilePath})
	if withPartialFrame {
		cardSymbols := NewSymbolTable(nil)
		cardSymbols.Define(Symbol{Name: "props", CodeGenVarName: "props_inv1", TypeInfo: nil, SourceInvocationKey: "inv1"})
		frames.Record(annotator_dto.EditorScopeFrameKey{Component: card.HashedName, InvocationKey: "inv1"},
			&annotator_dto.EditorScope{Symbols: cardSymbols, CurrentGoFullPackagePath: card.CanonicalGoPackagePath, CurrentGoSourcePath: card.VirtualGoFilePath})
	}

	result := &annotator_dto.AnnotationResult{}
	result.AnnotatedAST = &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{root}}
	result.VirtualModule = virtualModule
	result.EditorScopes = frames
	return scopeFixture{
		result:   result,
		itemType: itemType,
		nodes: map[string]*ast_domain.TemplateNode{
			"div": root, "section": section, "span": span, "article": cardRoot, "p": paragraph, "em": slotted,
		},
	}
}

func origin(hashedName, sourcePath string) *ast_domain.GoGeneratorAnnotation {
	annotations := &ast_domain.GoGeneratorAnnotation{}
	annotations.OriginalPackageAlias = new(hashedName)
	annotations.OriginalSourcePath = new(sourcePath)
	return annotations
}

func TestEditorScopeOf(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name        string
		node        string
		packagePath string
		names       []string
	}{
		{name: "a root node has the component's own symbols", node: "div", packagePath: "example.org/pages", names: []string{"state"}},
		{name: "a loop node sees its own loop variables", node: "section", packagePath: "example.org/pages", names: []string{"i", "item", "state"}},
		{name: "a loop body sees the loop variables", node: "span", packagePath: "example.org/pages", names: []string{"i", "item", "state"}},
		{name: "a partial root enters the invocation's context", node: "article", packagePath: "example.org/partials", names: []string{"props", "state"}},
		{name: "partial content stays in the invocation's context", node: "p", packagePath: "example.org/partials", names: []string{"props", "state"}},
		{name: "slotted content returns to its author's context", node: "em", packagePath: "example.org/pages", names: []string{"props", "state"}},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			fixture := newScopeFixture(true)

			scope, ok := EditorScopeOf(fixture.result, fixture.nodes[testCase.node])

			require.True(t, ok)
			assert.Equal(t, testCase.packagePath, scope.CurrentGoFullPackagePath)
			assert.Equal(t, testCase.names, scope.Symbols.AllSymbolNames())
		})
	}
}

func TestEditorScopeOf_LoopVariablesTakeTheirAnnotatedTypes(t *testing.T) {
	t.Parallel()
	fixture := newScopeFixture(true)

	scope, ok := EditorScopeOf(fixture.result, fixture.nodes["span"])

	require.True(t, ok)
	item, found := scope.Symbols.Find("item")
	require.True(t, found)
	assert.Same(t, fixture.itemType, item.TypeInfo)
	assert.Equal(t, "item", item.CodeGenVarName)
}

func TestEditorScopeOf_WithoutAScope(t *testing.T) {
	t.Parallel()

	fixture := newScopeFixture(true)
	unrecorded := newScopeFixture(true)
	unrecorded.result.EditorScopes = nil
	missingFrame := newScopeFixture(false)

	testCases := []struct {
		result *annotator_dto.AnnotationResult
		node   *ast_domain.TemplateNode
		name   string
	}{
		{name: "no result", result: nil, node: fixture.nodes["div"]},
		{name: "no recorded frames", result: unrecorded.result, node: unrecorded.nodes["div"]},
		{name: "a node outside the tree", result: fixture.result, node: &ast_domain.TemplateNode{TagName: "div"}},
		{name: "no node", result: fixture.result, node: nil},
		{name: "a context without a recorded frame", result: missingFrame.result, node: missingFrame.nodes["p"]},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			scope, ok := EditorScopeOf(testCase.result, testCase.node)

			assert.False(t, ok)
			assert.Nil(t, scope)
		})
	}
}

func TestEditorScopesOf_YieldsEveryNodeInTreeOrder(t *testing.T) {
	t.Parallel()
	fixture := newScopeFixture(true)

	var tags []string
	for node, scope := range EditorScopesOf(fixture.result) {
		tags = append(tags, node.TagName)
		single, ok := EditorScopeOf(fixture.result, node)
		require.True(t, ok)
		assert.Equal(t, single.CurrentGoFullPackagePath, scope.CurrentGoFullPackagePath, node.TagName)
		assert.Equal(t, single.Symbols.AllSymbolNames(), scope.Symbols.AllSymbolNames(), node.TagName)
	}

	assert.Equal(t, []string{"div", "section", "span", "article", "p", "em"}, tags)
}

func TestEditorScopesOf_SkipsAContextWithoutARecordedFrame(t *testing.T) {
	t.Parallel()
	fixture := newScopeFixture(false)

	var tags []string
	for node := range EditorScopesOf(fixture.result) {
		tags = append(tags, node.TagName)
	}

	assert.Equal(t, []string{"div", "section", "span"}, tags)
}

func TestEditorScopeOf_NeverWritesTheRecordedFrames(t *testing.T) {
	t.Parallel()

	for _, node := range []string{"div", "span", "article", "p", "em"} {
		t.Run(node, func(t *testing.T) {
			t.Parallel()
			fixture := newScopeFixture(true)
			partialFrame, ok := fixture.result.EditorScopes.Frame(annotator_dto.EditorScopeFrameKey{Component: "partials_card", InvocationKey: "inv1"})
			require.True(t, ok)

			for range EditorScopesOf(fixture.result) {
			}
			scope, ok := EditorScopeOf(fixture.result, fixture.nodes[node])
			require.True(t, ok)
			scope.Symbols.Define(Symbol{Name: "extra", CodeGenVarName: "extra", TypeInfo: nil, SourceInvocationKey: ""})

			assert.Contains(t, scope.Symbols.AllSymbolNames(), "extra")
			assert.Equal(t, []string{"state"}, fixture.result.EditorScopes.Root().Symbols.AllSymbolNames())
			assert.Equal(t, []string{"props"}, partialFrame.Symbols.AllSymbolNames())
		})
	}
}

func TestEditorScopeOf_AllocationBudget(t *testing.T) {
	testCases := []struct {
		name   string
		node   string
		depth  int
		budget allocbudget.Budget
	}{
		{name: "a root node", node: "div", budget: allocbudget.Budget{Allocs: 5.5, Bytes: 290}},
		{name: "a loop body", node: "span", budget: allocbudget.Budget{Allocs: 9.5, Bytes: 1240}},
		{name: "partial content", node: "p", budget: allocbudget.Budget{Allocs: 9.5, Bytes: 770}},
		{name: "slotted content", node: "em", budget: allocbudget.Budget{Allocs: 11.5, Bytes: 940}},
		{name: "a node two hundred levels deep", node: "span", depth: 200, budget: allocbudget.Budget{Allocs: 9.5, Bytes: 3190}},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newScopeFixture(true)
			target := fixture.nodes[testCase.node]
			for range testCase.depth {
				child := &ast_domain.TemplateNode{TagName: "div"}
				target.Children = append(target.Children, child)
				target = child
			}
			_, ok := EditorScopeOf(fixture.result, target)
			require.True(t, ok)

			allocbudget.Assert(t, testCase.budget, func() {
				_, _ = EditorScopeOf(fixture.result, target)
			})
		})
	}
}
