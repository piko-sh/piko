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

package optimisation

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

const (
	hoistTestAlias = "partials_card_2222"
)

type hoistBodyCase struct {
	name      string
	children  func() []*ast_domain.TemplateNode
	hoisting  bool
	wantHoist bool
}

func staticChild(tagName string) *ast_domain.TemplateNode {
	node := element(tagName)
	node.GoAnnotations = &ast_domain.GoGeneratorAnnotation{IsStatic: true, IsStructurallyStatic: true}
	text := &ast_domain.TemplateNode{NodeType: ast_domain.NodeText, TextContent: "text"}
	text.GoAnnotations = &ast_domain.GoGeneratorAnnotation{IsStatic: true, IsStructurallyStatic: true}
	node.Children = []*ast_domain.TemplateNode{text}
	return node
}

func nonStaticChild(tagName string, structurallyStatic bool, configure func(*ast_domain.TemplateNode)) *ast_domain.TemplateNode {
	node := staticChild(tagName)
	node.GoAnnotations.IsStatic = false
	node.GoAnnotations.IsStructurallyStatic = structurallyStatic
	configure(node)
	return node
}

func hoistBodyCases() []hoistBodyCase {
	state := &ast_domain.Identifier{Name: "state"}
	return []hoistBodyCase{
		{
			name: "every child static hoists",
			children: func() []*ast_domain.TemplateNode {
				return []*ast_domain.TemplateNode{staticChild("p"), staticChild("span")}
			},
			hoisting:  true,
			wantHoist: true,
		},
		{
			name:     "the row not selected",
			children: func() []*ast_domain.TemplateNode { return []*ast_domain.TemplateNode{staticChild("p")} },
			hoisting: false,
		},
		{
			name: "a child with p-show",
			children: func() []*ast_domain.TemplateNode {
				return []*ast_domain.TemplateNode{nonStaticChild("p", false, func(node *ast_domain.TemplateNode) {
					node.SetDirective(ast_domain.DirectiveShow, &ast_domain.Directive{Expression: state})
				})}
			},
			hoisting: true,
		},
		{
			name: "a child with p-class",
			children: func() []*ast_domain.TemplateNode {
				return []*ast_domain.TemplateNode{nonStaticChild("p", false, func(node *ast_domain.TemplateNode) {
					node.SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{Expression: state})
				})}
			},
			hoisting: true,
		},
		{
			name: "a child with a nested p-if and p-else",
			children: func() []*ast_domain.TemplateNode {
				return []*ast_domain.TemplateNode{
					nonStaticChild("span", true, func(node *ast_domain.TemplateNode) {
						node.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{Expression: state})
					}),
					nonStaticChild("span", true, func(node *ast_domain.TemplateNode) {
						node.SetDirective(ast_domain.DirectiveElse, &ast_domain.Directive{})
					}),
				}
			},
			hoisting: true,
		},
		{
			name: "a child with p-bind",
			children: func() []*ast_domain.TemplateNode {
				return []*ast_domain.TemplateNode{nonStaticChild("a", false, func(node *ast_domain.TemplateNode) {
					node.SetBinds(map[string]*ast_domain.Directive{"href": {Arg: "href", Expression: state}})
				})}
			},
			hoisting: true,
		},
		{
			name: "a child with a p-on handler",
			children: func() []*ast_domain.TemplateNode {
				return []*ast_domain.TemplateNode{nonStaticChild("button", false, func(node *ast_domain.TemplateNode) {
					node.SetOnEvents(map[string][]ast_domain.Directive{"click": {{Arg: "click", Expression: state}}})
				})}
			},
			hoisting: true,
		},
		{
			name: "a piko:img child",
			children: func() []*ast_domain.TemplateNode {
				return []*ast_domain.TemplateNode{nonStaticChild("piko:img", false, func(*ast_domain.TemplateNode) {})}
			},
			hoisting: true,
		},
		{
			name: "a piko:content child",
			children: func() []*ast_domain.TemplateNode {
				return []*ast_domain.TemplateNode{nonStaticChild("piko:content", false, func(*ast_domain.TemplateNode) {})}
			},
			hoisting: true,
		},
		{
			name: "a dynamic grandchild",
			children: func() []*ast_domain.TemplateNode {
				return []*ast_domain.TemplateNode{nonStaticChild("div", true, func(node *ast_domain.TemplateNode) {
					node.Children = append(node.Children, nonStaticChild("p", false, func(grandchild *ast_domain.TemplateNode) {
						grandchild.SetDirective(ast_domain.DirectiveShow, &ast_domain.Directive{Expression: state})
					}))
				})}
			},
			hoisting: true,
		},
	}
}

func bodyRoot(children []*ast_domain.TemplateNode) *ast_domain.TemplateNode {
	node := element("section")
	node.GoAnnotations = &ast_domain.GoGeneratorAnnotation{IsStructurallyStatic: true, OriginalPackageAlias: new(hoistTestAlias)}
	node.Key = &ast_domain.StringLiteral{Value: "r.0"}
	node.Children = children
	return node
}

func loopDirective(item string) *ast_domain.Directive {
	return &ast_domain.Directive{Type: ast_domain.DirectiveFor, Expression: &ast_domain.ForInExpression{
		ItemVariable: &ast_domain.Identifier{Name: item},
		Collection:   &ast_domain.Identifier{Name: "items"},
	}}
}

func hoistRoots(t *testing.T, hoisting bool, roots ...*ast_domain.TemplateNode) *Result {
	t.Helper()
	passes := NoPasses
	if hoisting {
		passes = Set(1) << HoistStaticSubtrees
	}
	result, err := Run(t.Context(), nil, Input{
		Template:      &ast_domain.TemplateAST{RootNodes: roots},
		MainComponent: &annotator_dto.VirtualComponent{HashedName: testMainScope, IsPage: true},
		Passes:        passes,
	})
	require.NoError(t, err)
	return result
}

func isSplit(node *ast_domain.TemplateNode, structural ast_domain.DirectiveType) bool {
	return node.NodeType == ast_domain.NodeFragment && node.GetDirective(structural) != nil &&
		len(node.Children) == 1 && node.Children[0].IsHoisted && node.Children[0].GetDirective(structural) == nil
}

func TestHoistStaticSubtrees_ABranchBodyIsHoistedWhenEveryChildIsStatic(t *testing.T) {
	t.Parallel()

	for _, structural := range []ast_domain.DirectiveType{ast_domain.DirectiveIf, ast_domain.DirectiveElseIf, ast_domain.DirectiveElse} {
		for _, testCase := range hoistBodyCases() {
			t.Run(testCase.name, func(t *testing.T) {
				t.Parallel()

				root := bodyRoot(testCase.children())
				root.SetDirective(structural, &ast_domain.Directive{Type: structural, Expression: &ast_domain.Identifier{Name: "state"}})

				result := hoistRoots(t, testCase.hoisting, root)

				assert.Equal(t, testCase.wantHoist, isSplit(result.Template.RootNodes[0], structural))
				assert.NotNil(t, root.GetDirective(structural), "the input keeps its directive")
				assert.False(t, root.IsHoisted, "the input is never marked")
			})
		}
	}
}

func TestHoistStaticSubtrees_ALoopBodyIsHoistedWhenEveryChildIsStatic(t *testing.T) {
	t.Parallel()

	for _, testCase := range hoistBodyCases() {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			root := bodyRoot(testCase.children())
			root.SetDirective(ast_domain.DirectiveFor, loopDirective("item"))

			result := hoistRoots(t, testCase.hoisting, root)

			assert.Equal(t, testCase.wantHoist, isSplit(result.Template.RootNodes[0], ast_domain.DirectiveFor))
			assert.NotNil(t, root.GetDirective(ast_domain.DirectiveFor), "the input keeps its directive")
		})
	}
}

func TestHoistStaticSubtrees_ALoopBodyReadingALoopVariableIsNotHoisted(t *testing.T) {
	t.Parallel()

	item := func() ast_domain.Expression { return &ast_domain.Identifier{Name: "item"} }
	member := func(base ast_domain.Expression, property string) ast_domain.Expression {
		return &ast_domain.MemberExpression{Base: base, Property: &ast_domain.Identifier{Name: property}}
	}
	testCases := []struct {
		configure func(body, child *ast_domain.TemplateNode)
		name      string
		wantHoist bool
	}{
		{
			name:      "a body that reads nothing",
			configure: func(_, _ *ast_domain.TemplateNode) {},
			wantHoist: true,
		},
		{
			name:      "a key reading the loop variable",
			configure: func(body, _ *ast_domain.TemplateNode) { body.Key = item() },
		},
		{
			name: "a dynamic attribute of the body reading the loop variable",
			configure: func(body, _ *ast_domain.TemplateNode) {
				body.SetDynamicAttributes([]ast_domain.DynamicAttribute{{Name: "data-item", Expression: item()}})
			},
		},
		{
			name: "a p-if on the loop node reading the loop variable, which the loop evaluates itself",
			configure: func(body, _ *ast_domain.TemplateNode) {
				body.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{Type: ast_domain.DirectiveIf, Expression: member(item(), "Open")})
			},
			wantHoist: true,
		},
		{
			name: "a child p-context reading the loop variable",
			configure: func(_, child *ast_domain.TemplateNode) {
				child.SetDirective(ast_domain.DirectiveContext, &ast_domain.Directive{Expression: item()})
			},
		},
		{
			name: "a child p-scaffold reading the loop variable",
			configure: func(_, child *ast_domain.TemplateNode) {
				child.SetDirective(ast_domain.DirectiveScaffold, &ast_domain.Directive{Expression: item()})
			},
		},
		{
			name: "a nested p-for collection reading the loop variable",
			configure: func(_, child *ast_domain.TemplateNode) {
				child.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{Expression: &ast_domain.ForInExpression{
					ItemVariable: &ast_domain.Identifier{Name: "child"},
					Collection:   member(item(), "Children"),
				}})
			},
		},
		{
			name:      "an effective key reading the loop variable",
			configure: func(_, child *ast_domain.TemplateNode) { child.GoAnnotations.EffectiveKeyExpression = item() },
		},
		{
			name: "p-ref and p-slot are raw strings, not reads",
			configure: func(_, child *ast_domain.TemplateNode) {
				child.SetDirective(ast_domain.DirectiveRef, &ast_domain.Directive{RawExpression: "item"})
				child.SetDirective(ast_domain.DirectiveSlot, &ast_domain.Directive{RawExpression: "item"})
			},
			wantHoist: true,
		},
		{
			name: "a linked message key path is not a read",
			configure: func(_, child *ast_domain.TemplateNode) {
				child.SetDirective(ast_domain.DirectiveText, &ast_domain.Directive{Expression: &ast_domain.LinkedMessageExpression{Path: item()}})
			},
			wantHoist: true,
		},
		{
			name: "a member property named like the loop variable is not a read",
			configure: func(_, child *ast_domain.TemplateNode) {
				child.SetDirective(ast_domain.DirectiveText, &ast_domain.Directive{Expression: member(&ast_domain.Identifier{Name: "state"}, "item")})
			},
			wantHoist: true,
		},
		{
			name: "a nested p-for shadowing the loop variable",
			configure: func(_, child *ast_domain.TemplateNode) {
				child.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{Expression: &ast_domain.ForInExpression{
					ItemVariable: &ast_domain.Identifier{Name: "item"},
					Collection:   member(&ast_domain.Identifier{Name: "state"}, "Other"),
				}})
				child.SetDirective(ast_domain.DirectiveText, &ast_domain.Directive{Expression: item()})
			},
			wantHoist: true,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			child := staticChild("p")
			root := bodyRoot([]*ast_domain.TemplateNode{child})
			root.SetDirective(ast_domain.DirectiveFor, loopDirective("item"))
			testCase.configure(root, child)

			result := hoistRoots(t, true, root)

			assert.Equal(t, testCase.wantHoist, isSplit(result.Template.RootNodes[0], ast_domain.DirectiveFor))
		})
	}
}

func TestHoistStaticSubtrees_TheSplitMovesOnlyTheStructuralDirectives(t *testing.T) {
	t.Parallel()

	ref := &ast_domain.Directive{Type: ast_domain.DirectiveRef, RawExpression: "row"}
	condition := &ast_domain.Directive{Type: ast_domain.DirectiveIf, Expression: &ast_domain.Identifier{Name: "state"}}
	loop := loopDirective("item")
	root := bodyRoot([]*ast_domain.TemplateNode{staticChild("p")})
	root.GoAnnotations.OriginalSourcePath = new("pages/main.pk")
	root.Attributes = []ast_domain.HTMLAttribute{{Name: "class", Value: "row"}}
	root.Location = ast_domain.Location{Line: 4, Column: 3}
	root.SetDirective(ast_domain.DirectiveFor, loop).SetDirective(ast_domain.DirectiveIf, condition).SetDirective(ast_domain.DirectiveRef, ref)

	result := hoistRoots(t, true, root)

	wrapper := result.Template.RootNodes[0]
	require.True(t, isSplit(wrapper, ast_domain.DirectiveFor))
	body := wrapper.Children[0]
	assert.Same(t, loop, wrapper.GetDirective(ast_domain.DirectiveFor))
	assert.Same(t, condition, wrapper.GetDirective(ast_domain.DirectiveIf))
	assert.Nil(t, wrapper.GetDirective(ast_domain.DirectiveRef))
	assert.Empty(t, wrapper.Attributes)
	assert.Same(t, root.Key, wrapper.Key, "the wrapper keeps the key its chain is matched by")
	assert.Equal(t, root.Location, wrapper.Location)
	assert.Equal(t, "pages/main.pk", *wrapper.GoAnnotations.OriginalSourcePath)
	assert.Nil(t, wrapper.GoAnnotations.OriginalPackageAlias, "the wrapper hands its child the scope it receives")
	assert.Equal(t, hoistTestAlias, *root.GoAnnotations.OriginalPackageAlias, "the input annotation is not written")

	assert.Nil(t, body.GetDirective(ast_domain.DirectiveFor))
	assert.Nil(t, body.GetDirective(ast_domain.DirectiveIf))
	assert.Same(t, ref, body.GetDirective(ast_domain.DirectiveRef))
	assert.Same(t, root.Key, body.Key)
	assert.Same(t, root.GoAnnotations, body.GoAnnotations)
	require.Len(t, body.Children, 1)
	assert.Equal(t, "p", body.Children[0].TagName)
	assert.Contains(t, attributePairs(body), "class=row")
	assert.Same(t, loop, root.GetDirective(ast_domain.DirectiveFor), "the input keeps its directives")
	assert.Same(t, condition, root.GetDirective(ast_domain.DirectiveIf))
}

func TestHoistStaticSubtrees_MarksStaticNodesWithoutDescending(t *testing.T) {
	t.Parallel()

	static := staticChild("p")
	content := staticChild(contentTagName)
	dynamic := nonStaticChild("div", false, func(node *ast_domain.TemplateNode) {
		node.SetDirective(ast_domain.DirectiveShow, &ast_domain.Directive{Expression: &ast_domain.Identifier{Name: "state"}})
	})
	withSrcset := staticChild("img")
	withSrcset.GoAnnotations.Srcset = []ast_domain.ResponsiveVariantMetadata{{URL: "/a.png", Density: "1x"}}
	root := element("main")
	root.Children = []*ast_domain.TemplateNode{static, content, dynamic, withSrcset}

	result := hoistRoots(t, true, root)

	children := result.Template.RootNodes[0].Children
	assert.True(t, children[0].IsHoisted)
	assert.False(t, children[0].Children[0].IsHoisted, "a marked node's subtree is built with it")
	assert.False(t, children[1].IsHoisted || children[1].Children[0].IsHoisted, "piko:content is left alone")
	assert.False(t, children[2].IsHoisted)
	assert.True(t, children[2].Children[0].IsHoisted, "the static text of a dynamic node is marked")
	assert.False(t, children[3].IsHoisted, "a node with srcset data is written dynamically")
	assert.True(t, children[3].Children[0].IsHoisted)
	assert.Equal(t, 3, result.Report.Rewrites[HoistStaticSubtrees])
	assert.False(t, static.IsHoisted, "the input is never marked")
	assert.False(t, dynamic.Children[0].IsHoisted)
}

func TestHoistStaticSubtrees_IsIdempotent(t *testing.T) {
	t.Parallel()

	branch := bodyRoot([]*ast_domain.TemplateNode{staticChild("p")})
	branch.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{Type: ast_domain.DirectiveIf, Expression: &ast_domain.Identifier{Name: "state"}})
	root := element("main")
	root.Children = []*ast_domain.TemplateNode{branch, staticChild("p")}
	first := hoistRoots(t, true, root)
	second := first.Template.Clone()

	rewrites, err := hoistStaticSubtrees(context.Background(), &unit{template: second, slabs: newSlabs(slabBounds{})})

	require.NoError(t, err)
	assert.Zero(t, rewrites)
	assert.Same(t, first.Template.RootNodes[0], second.RootNodes[0], "a second run copies nothing")
	assert.Equal(t, ast_domain.DumpAST(t.Context(), first.Template), ast_domain.DumpAST(t.Context(), second))
}

func TestHoistStaticSubtrees_MarkingAddsNoAllocation(t *testing.T) {
	children := make([]*ast_domain.TemplateNode, 0, 50)
	for range 50 {
		children = append(children, staticChild("p"))
	}
	root := element("main")
	root.Children = children
	allocationsWith := func(passes Set) float64 {
		input := Input{
			Template:      &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{root}},
			MainComponent: &annotator_dto.VirtualComponent{HashedName: testMainScope, IsPage: true},
			Passes:        passes,
		}
		return testing.AllocsPerRun(20, func() {
			_, err := Run(t.Context(), nil, input)
			require.NoError(t, err)
		})
	}

	assert.Equal(t, allocationsWith(NoPasses), allocationsWith(Set(1)<<HoistStaticSubtrees), "the marks and the copies on their paths come from the slabs")
}
