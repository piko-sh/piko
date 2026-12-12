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

package verify_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/verify"
	"piko.sh/piko/internal/midend/midend_dto"
)

func TestTreeSnapshot_DetectsInPlaceMutation(t *testing.T) {
	t.Parallel()

	child := ast_domain.NewTextNode("hello")
	root := ast_domain.NewElementNode("p", []ast_domain.HTMLAttribute{{Name: "class", Value: "lead"}}, []*ast_domain.TemplateNode{child})
	tree := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{root}}

	snapshot, err := verify.CaptureTreeSnapshot(tree)
	require.NoError(t, err)
	require.NoError(t, snapshot.VerifyUnchanged(tree))

	child.TextContent = "mutated"
	err = snapshot.VerifyUnchanged(tree)
	require.ErrorIs(t, err, verify.ErrInputMutated)
}

func TestTreeSnapshot_DetectsRootPointerReplacement(t *testing.T) {
	t.Parallel()

	root := ast_domain.NewElementNode("div", nil, nil)
	tree := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{root}}

	snapshot, err := verify.CaptureTreeSnapshot(tree)
	require.NoError(t, err)

	tree.RootNodes[0] = ast_domain.NewElementNode("div", nil, nil)
	err = snapshot.VerifyUnchanged(tree)
	require.ErrorIs(t, err, verify.ErrInputMutated)
}

func TestTreeSnapshot_NilTemplate(t *testing.T) {
	t.Parallel()

	snapshot, err := verify.CaptureTreeSnapshot(nil)
	require.NoError(t, err)
	require.NoError(t, snapshot.VerifyUnchanged(nil))
	require.ErrorIs(t, snapshot.VerifyUnchanged(&ast_domain.TemplateAST{}), verify.ErrInputMutated)
}

func TestVerifyTree_ValidConditionalChainAndAttributePlan(t *testing.T) {
	t.Parallel()

	ifNode := ast_domain.NewElementNode("div", nil, nil)
	ifNode.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
		Type:       ast_domain.DirectiveIf,
		Expression: &ast_domain.Identifier{Name: "a"},
		ChainID:    1,
	})
	elseIfNode := ast_domain.NewElementNode("div", nil, nil)
	elseIfNode.SetDirective(ast_domain.DirectiveElseIf, &ast_domain.Directive{
		Type:       ast_domain.DirectiveElseIf,
		Expression: &ast_domain.Identifier{Name: "b"},
		ChainID:    1,
	})
	elseNode := ast_domain.NewElementNode("div", nil, nil)
	elseNode.SetDirective(ast_domain.DirectiveElse, &ast_domain.Directive{
		Type:    ast_domain.DirectiveElse,
		ChainID: 1,
	})

	tree := &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{
			ifNode,
			ast_domain.NewTextNode(" \n "),
			elseIfNode,
			elseNode,
		},
	}

	plan := &midend_dto.AttributePlan{
		Slots: []midend_dto.AttributeSlot{
			midend_dto.NewAttributeSlot(midend_dto.AttributeSlotStatic, "id"),
			midend_dto.NewAttributeSlot(midend_dto.AttributeSlotWriter, "class"),
		},
		StaticCount: 1,
		WriterCount: 1,
	}

	unit := &midend_dto.TreeUnit{
		Template: tree,
		AttributePlans: map[*ast_domain.TemplateNode]*midend_dto.AttributePlan{
			ifNode: plan,
		},
		IfChains: map[uint32]*midend_dto.IfChain{
			1: {
				ChainID: 1,
				HasElse: true,
				Branches: []midend_dto.IfBranch{
					{Node: ifNode, DirectiveType: ast_domain.DirectiveIf},
					{Node: elseIfNode, DirectiveType: ast_domain.DirectiveElseIf},
					{Node: elseNode, DirectiveType: ast_domain.DirectiveElse},
				},
			},
		},
	}

	require.NoError(t, verify.VerifyTree(unit))
}

func TestVerifyTree_RejectsBrokenInvariants(t *testing.T) {
	t.Parallel()

	t.Run("nil tree unit", func(t *testing.T) {
		t.Parallel()
		require.ErrorIs(t, verify.VerifyTree(nil), verify.ErrNilTreeUnit)
	})

	t.Run("nil node in roots", func(t *testing.T) {
		t.Parallel()
		unit := &midend_dto.TreeUnit{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{nil}},
		}
		require.ErrorIs(t, verify.VerifyTree(unit), verify.ErrNilTemplateNode)
	})

	t.Run("zero ChainID on p-if", func(t *testing.T) {
		t.Parallel()
		ifNode := ast_domain.NewElementNode("div", nil, nil)
		ifNode.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{Type: ast_domain.DirectiveIf, ChainID: 0})
		unit := &midend_dto.TreeUnit{Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{ifNode}}}
		require.ErrorIs(t, verify.VerifyTree(unit), verify.ErrInvalidIfChain)
	})

	t.Run("mismatched ChainID on p-else", func(t *testing.T) {
		t.Parallel()
		ifNode := ast_domain.NewElementNode("div", nil, nil)
		ifNode.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{Type: ast_domain.DirectiveIf, ChainID: 1})
		elseNode := ast_domain.NewElementNode("div", nil, nil)
		elseNode.SetDirective(ast_domain.DirectiveElse, &ast_domain.Directive{Type: ast_domain.DirectiveElse, ChainID: 2})
		unit := &midend_dto.TreeUnit{Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{ifNode, elseNode}}}
		require.ErrorIs(t, verify.VerifyTree(unit), verify.ErrInvalidIfChain)
	})

	t.Run("orphan p-else-if without p-if", func(t *testing.T) {
		t.Parallel()
		elseIfNode := ast_domain.NewElementNode("div", nil, nil)
		elseIfNode.SetDirective(ast_domain.DirectiveElseIf, &ast_domain.Directive{Type: ast_domain.DirectiveElseIf, ChainID: 1})
		unit := &midend_dto.TreeUnit{Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{elseIfNode}}}
		require.ErrorIs(t, verify.VerifyTree(unit), verify.ErrInvalidIfChain)
	})

	t.Run("mismatched IfChains table", func(t *testing.T) {
		t.Parallel()
		ifNode := ast_domain.NewElementNode("div", nil, nil)
		ifNode.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{Type: ast_domain.DirectiveIf, ChainID: 1})
		unit := &midend_dto.TreeUnit{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{ifNode}},
			IfChains: map[uint32]*midend_dto.IfChain{},
		}
		require.ErrorIs(t, verify.VerifyTree(unit), verify.ErrInvalidIfChain)
	})

	t.Run("bad attribute plan counts", func(t *testing.T) {
		t.Parallel()
		node := ast_domain.NewElementNode("div", nil, nil)
		unit := &midend_dto.TreeUnit{
			Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{node}},
			AttributePlans: map[*ast_domain.TemplateNode]*midend_dto.AttributePlan{
				node: {
					Slots:       []midend_dto.AttributeSlot{midend_dto.NewAttributeSlot(midend_dto.AttributeSlotStatic, "id")},
					StaticCount: 2,
				},
			},
		}
		require.ErrorIs(t, verify.VerifyTree(unit), verify.ErrInvalidAttributePlan)
	})

	t.Run("exceeds MaxCloneDepth", func(t *testing.T) {
		t.Parallel()
		root := ast_domain.NewElementNode("div", nil, nil)
		cursor := root
		for range ast_domain.MaxCloneDepth + 2 {
			child := ast_domain.NewElementNode("div", nil, nil)
			cursor.Children = []*ast_domain.TemplateNode{child}
			cursor = child
		}
		unit := &midend_dto.TreeUnit{Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{root}}}
		require.ErrorIs(t, verify.VerifyTree(unit), ast_domain.ErrCloneDepthExceeded)
	})

	t.Run("snapshot hashes events, dynamic attrs, annotations and prerendered HTML", func(t *testing.T) {
		t.Parallel()

		scope := "partial_a"
		node := ast_domain.NewElementNode("div", []ast_domain.HTMLAttribute{{Name: "id", Value: "x"}}, nil)
		node.PrerenderedHTML = []byte("<div></div>")
		node.Key = &ast_domain.StringLiteral{Value: "k"}
		node.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
			IsStatic:             true,
			OriginalPackageAlias: &scope,
		}
		node.SetDynamicAttributes([]ast_domain.DynamicAttribute{
			{Name: "title", Expression: &ast_domain.Identifier{Name: "t"}},
		})
		node.SetOnEvents(map[string][]ast_domain.Directive{
			"click": {{Type: ast_domain.DirectiveOn, RawExpression: "go()"}},
		})
		tree := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{node}}
		snapshot, err := verify.CaptureTreeSnapshot(tree)
		require.NoError(t, err)
		require.NoError(t, snapshot.VerifyUnchanged(tree))

		node.PrerenderedHTML = []byte("<span></span>")
		require.ErrorIs(t, snapshot.VerifyUnchanged(tree), verify.ErrInputMutated)
	})
}
