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

package midend_domain_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_domain/passes"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/render/render_dto"
)

func TestValidatePolicy_TargetsDisabledPassesAndDependencies(t *testing.T) {
	t.Parallel()

	require.NoError(t, midend_domain.ValidatePolicy(midend_dto.DefaultPolicy()))
	assert.Equal(t, midend_dto.AllKinds, midend_domain.SupportedTargetKinds(midend_dto.TargetTree))
	assert.Equal(t, midend_dto.KindsOf(midend_dto.ComponentPage, midend_dto.ComponentPartial), midend_domain.SupportedTargetKinds(midend_dto.TargetHTML))
	assert.Equal(t, midend_dto.NoKinds, midend_domain.SupportedTargetKinds(midend_dto.Target(99)))
	assert.NotEmpty(t, midend_domain.PassTable())
	assert.Equal(t, midend_dto.AllKinds, midend_domain.SupportedPassKinds(midend_dto.PassFoldClassObjects))
	assert.Equal(t, midend_dto.NoKinds, midend_domain.SupportedPassKinds(midend_dto.PassID("does-not-exist")))

	t.Run("TargetHTML rejected for email", func(t *testing.T) {
		t.Parallel()
		policy := midend_dto.DefaultPolicy()
		policy.Targets = policy.Targets.With(midend_dto.TargetHTML, midend_dto.KindsOf(midend_dto.ComponentEmail))
		require.ErrorIs(t, midend_domain.ValidatePolicy(policy), midend_domain.ErrTargetUnsupported)
	})

	t.Run("disabling mandatory pass fails loudly", func(t *testing.T) {
		t.Parallel()
		policy := midend_dto.DefaultPolicy()
		policy.DisabledPasses = midend_dto.NewDisabledPasses(midend_dto.PassLowerIfChains)
		require.ErrorIs(t, midend_domain.ValidatePolicy(policy), midend_domain.ErrMandatoryPassDisabled)
	})

	t.Run("unknown pass in DisabledPasses fails loudly", func(t *testing.T) {
		t.Parallel()
		policy := midend_dto.DefaultPolicy()
		policy.DisabledPasses = midend_dto.NewDisabledPasses(midend_dto.PassID("bogus-pass"))
		require.ErrorIs(t, midend_domain.ValidatePolicy(policy), midend_domain.ErrUnknownPass)
	})

	t.Run("disabling hoist while prerender is enabled breaks dependency", func(t *testing.T) {
		t.Parallel()
		policy := midend_dto.DefaultPolicy()
		policy.Prerendering = midend_dto.KindsOf(midend_dto.ComponentPage)
		policy.DisabledPasses = midend_dto.NewDisabledPasses(midend_dto.PassHoistStaticSubtrees)
		require.ErrorIs(t, midend_domain.ValidatePolicy(policy), midend_domain.ErrPassRequirement)
	})

	t.Run("enabling prerender for email fails unsupported kind check", func(t *testing.T) {
		t.Parallel()
		policy := midend_dto.DefaultPolicy()
		policy.Prerendering = midend_dto.KindsOf(midend_dto.ComponentEmail)
		require.ErrorIs(t, midend_domain.ValidatePolicy(policy), midend_domain.ErrPassUnsupported)
	})
}

func TestPassContext_LazyCachingAndTargetedInvalidation(t *testing.T) {
	t.Parallel()

	ifNode := ast_domain.NewElementNode("div", nil, nil)
	ifNode.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{Type: ast_domain.DirectiveIf, ChainID: 1})
	tree := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{ifNode}}
	mainComp := &annotator_dto.VirtualComponent{HashedName: "page_cache", IsPage: true}

	passCtx := midend_domain.NewPassContext(
		tree,
		midend_dto.CompileRequest{MainComponent: mainComp, Kind: midend_dto.ComponentPage},
		midend_dto.TargetTree,
		nil,
		analysis.PlanModeCompiled,
	)

	assert.False(t, passCtx.HasAnalysis(midend_domain.AnalysisScopeChains))
	scopes, err := passCtx.ScopeChains()
	require.NoError(t, err)
	assert.Equal(t, "page_cache", scopes[ifNode])
	assert.True(t, passCtx.HasAnalysis(midend_domain.AnalysisScopeChains))

	chains, err := passCtx.IfChains()
	require.NoError(t, err)
	assert.Len(t, chains, 1)
	assert.True(t, passCtx.HasAnalysis(midend_domain.AnalysisIfChains))

	plans, err := passCtx.AttributePlans()
	require.NoError(t, err)
	assert.Contains(t, plans, ifNode)
	assert.True(t, passCtx.HasAnalysis(midend_domain.AnalysisAttributePlans))

	_ = passCtx.PartialPlacement()
	assert.True(t, passCtx.HasAnalysis(midend_domain.AnalysisPartialPlacement))

	passCtx.Invalidate(midend_domain.AnalysisIfChains | midend_domain.AnalysisPartialPlacement)
	assert.False(t, passCtx.HasAnalysis(midend_domain.AnalysisScopeChains))
	assert.False(t, passCtx.HasAnalysis(midend_domain.AnalysisAttributePlans))
	assert.True(t, passCtx.HasAnalysis(midend_domain.AnalysisIfChains))
	assert.True(t, passCtx.HasAnalysis(midend_domain.AnalysisPartialPlacement))
}

func TestCompile_EndToEndWithVerificationAndRemarks(t *testing.T) {
	t.Parallel()

	keyExpr := &ast_domain.StringLiteral{Value: "k-if"}
	ifNode := ast_domain.NewElementNode("p", nil, []*ast_domain.TemplateNode{ast_domain.NewTextNode("hi & bye")})
	ifNode.Key = keyExpr
	ifNode.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
		Type:       ast_domain.DirectiveIf,
		Expression: &ast_domain.Identifier{Name: "cond"},
	})
	elseNode := ast_domain.NewElementNode("p", nil, []*ast_domain.TemplateNode{ast_domain.NewTextNode("fallback")})
	elseNode.Key = &ast_domain.StringLiteral{Value: "k-else"}
	elseNode.SetDirective(ast_domain.DirectiveElse, &ast_domain.Directive{
		Type:     ast_domain.DirectiveElse,
		ChainKey: keyExpr,
	})

	inputTree := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{ifNode, elseNode}}
	mainComp := &annotator_dto.VirtualComponent{HashedName: "email_welcome", IsEmail: true}
	policy := midend_dto.DefaultPolicy()
	policy.CollectRemarks = true
	policy.VerifyAfterPasses = true

	result, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
		Template:      inputTree,
		MainComponent: mainComp,
		Policy:        policy,
		Kind:          midend_dto.ComponentEmail,
	})
	require.NoError(t, err)
	require.NotNil(t, result)
	assert.Equal(t, midend_dto.SchemaVersion, result.SchemaVersion)
	assert.Equal(t, midend_dto.VerdictTree, result.Verdict)
	assert.Nil(t, result.Stream)
	require.NotNil(t, result.Tree)
	assert.Len(t, result.Tree.IfChains, 1)
	assert.Nil(t, result.Tree.Template.RootNodes[0].Key, "email keys are elided")
	assert.Equal(t, "hi &amp; bye", result.Tree.Template.RootNodes[0].Children[0].TextContent)
	assert.NotEmpty(t, result.Remarks)
	assert.NotNil(t, ifNode.Key, "frozen input must remain unmodified")
}

func TestCompile_TargetHTMLAndCachePolicyVerdict(t *testing.T) {
	t.Parallel()

	node := ast_domain.NewElementNode("div", nil, []*ast_domain.TemplateNode{ast_domain.NewTextNode("ok")})
	inputTree := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{node}}
	policy := midend_dto.DefaultPolicy()
	policy.Targets = policy.Targets.With(midend_dto.TargetHTML, midend_dto.KindsOf(midend_dto.ComponentPage))
	policy.VerifyAfterPasses = true

	t.Run("lowers TargetHTML with built-in streamir.Lower", func(t *testing.T) {
		t.Parallel()
		result, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
			Template:      inputTree,
			MainComponent: &annotator_dto.VirtualComponent{HashedName: "page_stream", IsPage: true},
			Policy:        policy,
			Kind:          midend_dto.ComponentPage,
		})
		require.NoError(t, err)
		assert.Equal(t, midend_dto.VerdictHTML, result.Verdict)
		require.NotNil(t, result.Stream)
		assert.True(t, result.Stream.IsPureStream())
		assert.Equal(t, `<div partial="page_stream">ok</div>`, result.Stream.StaticText)
		assert.Len(t, result.Stream.Ops, 1)
	})

	t.Run("cache policy keeps TargetHTML component on TargetTree", func(t *testing.T) {
		t.Parallel()
		cachedComp := &annotator_dto.VirtualComponent{
			HashedName: "page_cached",
			IsPage:     true,
			Source: &annotator_dto.ParsedComponent{
				Script: &annotator_dto.ParsedScript{HasCachePolicy: true},
			},
		}
		policyWithRemarks := policy
		policyWithRemarks.CollectRemarks = true
		result, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
			Template:      inputTree,
			MainComponent: cachedComp,
			Policy:        policyWithRemarks,
			Kind:          midend_dto.ComponentPage,
		})
		require.NoError(t, err)
		assert.Equal(t, midend_dto.VerdictTreeCachePolicy, result.Verdict)
		assert.Nil(t, result.Stream)
		assert.NotEmpty(t, result.Remarks)
	})
}

func TestCompile_RequiresEnabledStaticRendererForPrerendering(t *testing.T) {
	t.Parallel()

	node := ast_domain.NewElementNode("div", nil, nil)
	node.GoAnnotations = &ast_domain.GoGeneratorAnnotation{IsStatic: true, IsFullyPrerenderable: true}
	policy := midend_dto.DefaultPolicy()
	policy.Prerendering = midend_dto.KindsOf(midend_dto.ComponentPage)

	req := midend_dto.CompileRequest{
		Template:      &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{node}},
		MainComponent: &annotator_dto.VirtualComponent{HashedName: "page_pre", IsPage: true},
		Policy:        policy,
		Kind:          midend_dto.ComponentPage,
	}

	_, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), req)
	require.ErrorIs(t, err, midend_domain.ErrMissingStaticRenderer)
	require.ErrorIs(t, err, midend_domain.ErrStaticRendererDisabled)

	result, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(newEnabledStaticRenderer([]byte("<div></div>"))), req)
	require.NoError(t, err)
	assert.Equal(t, []byte("<div></div>"), result.Tree.Template.RootNodes[0].PrerenderedHTML)
}

func TestPreparePreview_PreservesStaticClassStyleAndClearsRefDirective(t *testing.T) {
	t.Parallel()

	node := ast_domain.NewElementNode("button", []ast_domain.HTMLAttribute{{Name: "class", Value: "btn"}}, nil)
	node.SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{
		Type:       ast_domain.DirectiveClass,
		Expression: &ast_domain.Identifier{Name: "extra"},
	})
	node.SetDirective(ast_domain.DirectiveRef, &ast_domain.Directive{
		Type:          ast_domain.DirectiveRef,
		RawExpression: "btnRef",
	})
	inputTree := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{node}}

	result, err := midend_domain.PreparePreview(t.Context(), midend_dto.PreviewRequest{
		Template:          inputTree,
		MainComponent:     &annotator_dto.VirtualComponent{HashedName: "page_preview", IsPage: true},
		VerifyAfterPasses: true,
	})
	require.NoError(t, err)
	outNode := result.Tree.Template.RootNodes[0]
	classValue, hasClass := outNode.GetAttribute("class")
	assert.True(t, hasClass, "preview mode must keep static class attribute")
	assert.Equal(t, "btn", classValue)
	assert.Nil(t, outNode.GetDirective(ast_domain.DirectiveRef), "preview mode clears materialised p-ref")
	refValue, hasRef := outNode.GetAttribute("p-ref")
	assert.True(t, hasRef)
	assert.Equal(t, "btnRef", refValue)
}

func TestCompile_HonoursContextCancellationAndSlabsGrowth(t *testing.T) {
	t.Parallel()

	cancelCause := errors.New("superseded by edit")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(cancelCause)

	_, err := midend_domain.Compile(ctx, midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
		MainComponent: &annotator_dto.VirtualComponent{HashedName: "page_cancel", IsPage: true},
		Kind:          midend_dto.ComponentPage,
	})
	require.ErrorIs(t, err, cancelCause)

	slabs := midend_domain.NewSlabs(passes.SlabBounds{})
	for range 12 {
		copied := slabs.Node(ast_domain.NewElementNode("span", nil, nil))
		assert.Equal(t, "span", copied.TagName)
		_ = slabs.EmptyNode()
		_ = slabs.Annotation(&ast_domain.GoGeneratorAnnotation{IsStatic: true})
		assert.Len(t, slabs.ChildSlice(3), 3)
		assert.Len(t, slabs.AttributeSlice(2), 2)
	}
	assert.Nil(t, slabs.ChildSlice(0))
	assert.Nil(t, slabs.AttributeSlice(0))
}

func newEnabledStaticRenderer(html []byte) *midend_domain.MockStaticRenderer {
	return &midend_domain.MockStaticRenderer{
		RenderStaticNodeFunc: func(context.Context, *ast_domain.TemplateNode, render_dto.StaticRenderOptions) ([]byte, error) {
			return html, nil
		},
		IsEnabledFunc: func() bool { return true },
	}
}
