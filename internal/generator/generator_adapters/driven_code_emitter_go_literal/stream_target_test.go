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
	"go/format"
	"go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/midend/midend_dto"
)

func TestEmitCode_TargetHTML_RenderDirectEmission(t *testing.T) {
	t.Parallel()

	t.Run("IslandFreePageEmitsAndRegistersRenderDirect", func(t *testing.T) {
		t.Parallel()

		result := createMinimalAnnotationResult("home_hash")
		template := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{{
				NodeType: ast_domain.NodeElement,
				TagName:  "main",
				Children: []*ast_domain.TemplateNode{{NodeType: ast_domain.NodeText, TextContent: "Hello"}},
			}},
		}
		program := &midend_dto.StreamProgram{
			Ops: []midend_dto.StreamOp{
				{Kind: midend_dto.OpLiteral, TextOffset: 0, TextLength: uint32(len("<main>Hello</main>"))},
			},
			StaticText:   "<main>Hello</main>",
			Capabilities: 0,
			BufferHint:   midend_dto.StreamBufferHint{StaticRootBytes: len("<main>Hello</main>")},
		}
		compiled := &midend_dto.CompileResult{
			Tree:    &midend_dto.TreeUnit{Template: template},
			Stream:  program,
			Target:  midend_dto.TargetHTML,
			Verdict: midend_dto.VerdictHTML,
		}
		request := generator_dto.GenerateRequest{
			SourcePath:             "/test/pages/home.pk",
			PackageName:            "homepkg",
			HashedName:             "home_hash",
			CanonicalGoPackagePath: "test.com/dist/pages/home",
			BaseDir:                "/test",
			IsPage:                 true,
			Policy:                 generator_dto.EmissionPolicy{FormatGeneratedCode: true, VerifyGeneratedCode: true},
		}

		em := NewEmitter()
		code, _, err := em.EmitCode(t.Context(), result, compiled, request)
		require.NoError(t, err)

		fset := token.NewFileSet()
		_, parseErr := parser.ParseFile(fset, "home.go", code, parser.AllErrors)
		require.NoError(t, parseErr, "generated code must parse:\n%s", string(code))
		_, fmtErr := format.Source(code)
		require.NoError(t, fmtErr)

		source := string(code)
		assert.Contains(t, source, "func BuildAST(")
		assert.Contains(t, source, "func RenderDirect(r *piko.RequestData, propsData any, _pikoEC *pikoruntime.DirectEmitContext) (internalMetaResult pikoruntime.InternalMetadata, diagnostics []*pikoruntime.RuntimeDiagnostic)")
		assert.Contains(t, source, "return nil, pikoruntime.InternalMetadata{RenderError: renderErr}, diagnostics")
		assert.Contains(t, source, "return pikoruntime.InternalMetadata{RenderError: renderErr}, diagnostics")
		assert.Contains(t, source, `pikoruntime.RegisterASTFunc("test.com/pkg", BuildAST)`)
		assert.Contains(t, source, `pikoruntime.RegisterDirectRenderFunc("test.com/pkg", RenderDirect)`)
	})

	t.Run("PageWithCapNeedsArenaOmitsRenderDirect", func(t *testing.T) {
		t.Parallel()

		result := createMinimalAnnotationResult("island_hash")
		islandNode := &ast_domain.TemplateNode{
			NodeType: ast_domain.NodeElement,
			TagName:  ast_domain.TagPikoImg,
			Attributes: []ast_domain.HTMLAttribute{
				{Name: "src", Value: "/hero.png"},
			},
		}
		template := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{islandNode},
		}
		program := &midend_dto.StreamProgram{
			Ops: []midend_dto.StreamOp{
				{Kind: midend_dto.OpTreeHole, Node: islandNode},
			},
			Capabilities: midend_dto.CapNeedsArena,
		}
		compiled := &midend_dto.CompileResult{
			Tree:    &midend_dto.TreeUnit{Template: template},
			Stream:  program,
			Target:  midend_dto.TargetHTML,
			Verdict: midend_dto.VerdictHTML,
		}
		request := generator_dto.GenerateRequest{
			SourcePath:             "/test/pages/island.pk",
			PackageName:            "islandpkg",
			HashedName:             "island_hash",
			CanonicalGoPackagePath: "test.com/dist/pages/island",
			BaseDir:                "/test",
			IsPage:                 true,
			Policy:                 generator_dto.EmissionPolicy{FormatGeneratedCode: true, VerifyGeneratedCode: true},
		}

		em := NewEmitter()
		code, _, err := em.EmitCode(t.Context(), result, compiled, request)
		require.NoError(t, err)

		fset := token.NewFileSet()
		_, parseErr := parser.ParseFile(fset, "island.go", code, parser.AllErrors)
		require.NoError(t, parseErr, "generated code must parse:\n%s", string(code))

		source := string(code)
		assert.Contains(t, source, "func BuildAST(")
		assert.NotContains(t, source, "func RenderDirect(")
		assert.NotContains(t, source, "RegisterDirectRenderFunc")
	})

	t.Run("TreeHoleInsideForLoopDoesNotReEmitLoop", func(t *testing.T) {
		t.Parallel()

		result := createMinimalAnnotationResult("stars_hash")
		result.VirtualModule.ComponentsByHash["stars_hash"].Source.Script.RenderReturnTypeExpression = &goast.Ident{Name: "Response"}
		collectionExpr := &ast_domain.MemberExpression{
			Base:     &ast_domain.Identifier{Name: "pageData"},
			Property: &ast_domain.Identifier{Name: "Sources"},
		}
		forExpr := &ast_domain.ForInExpression{
			IndexVariable: &ast_domain.Identifier{Name: "i"},
			ItemVariable:  &ast_domain.Identifier{Name: "src"},
			Collection:    collectionExpr,
		}
		islandNode := &ast_domain.TemplateNode{
			NodeType: ast_domain.NodeElement,
			TagName:  ast_domain.TagPikoSVG,
		}
		islandNode.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
			Type:       ast_domain.DirectiveFor,
			Expression: forExpr,
		})
		islandNode.SetDynamicAttributes([]ast_domain.DynamicAttribute{{
			Name:       "src",
			Expression: &ast_domain.Identifier{Name: "src"},
		}})
		template := &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{islandNode},
		}
		program := &midend_dto.StreamProgram{
			Ops: []midend_dto.StreamOp{
				{Kind: midend_dto.OpForBegin, Node: islandNode, Expr: collectionExpr, MetaIndex: 0},
				{Kind: midend_dto.OpTreeHole, Node: islandNode},
				{Kind: midend_dto.OpForEnd, Node: islandNode},
			},
			ForMetas: []midend_dto.StreamForMeta{{
				Iterable: collectionExpr,
				IndexVar: "i",
				ItemVar:  "src",
				HasIndex: true,
			}},
			Capabilities: midend_dto.CapNeedsArena,
		}
		compiled := &midend_dto.CompileResult{
			Tree:    &midend_dto.TreeUnit{Template: template},
			Stream:  program,
			Target:  midend_dto.TargetHTML,
			Verdict: midend_dto.VerdictHTML,
		}
		request := generator_dto.GenerateRequest{
			SourcePath:             "/test/partials/stars.pk",
			PackageName:            "starspkg",
			HashedName:             "stars_hash",
			CanonicalGoPackagePath: "test.com/dist/partials/stars",
			BaseDir:                "/test",
			IsPage:                 false,
			Policy:                 generator_dto.EmissionPolicy{FormatGeneratedCode: true, VerifyGeneratedCode: true},
		}

		em := NewEmitter()
		code, _, err := em.EmitCode(t.Context(), result, compiled, request)
		require.NoError(t, err)

		fset := token.NewFileSet()
		_, parseErr := parser.ParseFile(fset, "stars.go", code, parser.AllErrors)
		require.NoError(t, parseErr, "generated code must parse:\n%s", string(code))

		source := string(code)
		assert.Equal(t, 1, strings.Count(source, "for _, src := range"),
			"p-for tree hole must emit exactly one loop with unused index pruned, not a duplicate inner loop:\n%s", source)
	})
}
