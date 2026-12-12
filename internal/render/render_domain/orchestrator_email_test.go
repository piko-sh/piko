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

package render_domain

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	qt "github.com/valyala/quicktemplate"
	"go.opentelemetry.io/otel/trace/noop"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/email/email_dto"
	"piko.sh/piko/internal/pml/pml_domain"
	"piko.sh/piko/internal/pml/pml_dto"
	"piko.sh/piko/internal/premailer"
	"piko.sh/piko/internal/templater/templater_dto"
)

func TestExtractPreservedBlocks_FindsMSOComments(t *testing.T) {
	ro := NewTestOrchestratorBuilder().Build()

	ast := &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{
			{
				NodeType:    ast_domain.NodeRawHTML,
				TextContent: "<!--[if mso]><table><tr><td>Outlook content</td></tr></table><![endif]-->",
			},
			{
				NodeType:    ast_domain.NodeElement,
				TagName:     "p",
				TextContent: "Regular content",
			},
		},
	}

	blocks := ro.extractPreservedBlocks(ast)

	require.Len(t, blocks, 1)
	assert.Contains(t, blocks[0], "<!--[if mso]>")
	assert.Contains(t, blocks[0], "Outlook content")
}

func TestExtractPreservedBlocks_MultipleMSOBlocks(t *testing.T) {
	ro := NewTestOrchestratorBuilder().Build()

	ast := &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{
			{
				NodeType:    ast_domain.NodeRawHTML,
				TextContent: "<!--[if mso]>Block 1<![endif]-->",
			},
			{
				NodeType: ast_domain.NodeElement,
				TagName:  "div",
			},
			{
				NodeType:    ast_domain.NodeRawHTML,
				TextContent: "<!--[if mso 15]>Block 2<![endif]-->",
			},
		},
	}

	blocks := ro.extractPreservedBlocks(ast)

	require.Len(t, blocks, 2)
	assert.Contains(t, blocks[0], "Block 1")
	assert.Contains(t, blocks[1], "Block 2")
}

func TestExtractPreservedBlocks_NoMSOComments(t *testing.T) {
	ro := NewTestOrchestratorBuilder().Build()

	ast := &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{
			{
				NodeType:    ast_domain.NodeElement,
				TagName:     "p",
				TextContent: "Regular paragraph",
			},
			{
				NodeType:    ast_domain.NodeRawHTML,
				TextContent: "<!-- Regular HTML comment -->",
			},
		},
	}

	blocks := ro.extractPreservedBlocks(ast)

	assert.Empty(t, blocks)
}

func TestExtractPreservedBlocks_NilAST(t *testing.T) {
	ro := NewTestOrchestratorBuilder().Build()

	blocks := ro.extractPreservedBlocks(nil)

	assert.Nil(t, blocks)
}

func TestExtractPreservedBlocks_EmptyAST(t *testing.T) {
	ro := NewTestOrchestratorBuilder().Build()

	ast := &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{},
	}

	blocks := ro.extractPreservedBlocks(ast)

	assert.Empty(t, blocks)
}

func TestExtractPreservedBlocks_NestedMSOComment(t *testing.T) {
	ro := NewTestOrchestratorBuilder().Build()

	ast := &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{
			{
				NodeType: ast_domain.NodeElement,
				TagName:  "div",
				Children: []*ast_domain.TemplateNode{
					{
						NodeType:    ast_domain.NodeRawHTML,
						TextContent: "<!--[if mso]>Nested MSO<![endif]-->",
					},
				},
			},
		},
	}

	blocks := ro.extractPreservedBlocks(ast)

	require.Len(t, blocks, 1)
	assert.Contains(t, blocks[0], "Nested MSO")
}

func TestExtractPremailerLeftoverCSS_FindsStyleTag(t *testing.T) {
	ro := NewTestOrchestratorBuilder().Build()

	ast := &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{
			{
				NodeType:   ast_domain.NodeElement,
				TagName:    "head",
				Attributes: []ast_domain.HTMLAttribute{},
				Children: []*ast_domain.TemplateNode{
					{
						NodeType:   ast_domain.NodeElement,
						TagName:    "style",
						Attributes: []ast_domain.HTMLAttribute{},
						Children: []*ast_domain.TemplateNode{
							{
								NodeType:    ast_domain.NodeText,
								TextContent: "@media screen { .mobile { display: block; } }",
							},
						},
					},
				},
			},
		},
	}

	css := ro.extractPremailerLeftoverCSS(t.Context(), ast)

	assert.Contains(t, css, "@media screen")
	assert.Contains(t, css, ".mobile")
}

func TestExtractPremailerLeftoverCSS_IgnoresStyleWithAttributes(t *testing.T) {
	ro := NewTestOrchestratorBuilder().Build()

	ast := &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{
			{
				NodeType: ast_domain.NodeElement,
				TagName:  "head",
				Children: []*ast_domain.TemplateNode{
					{
						NodeType: ast_domain.NodeElement,
						TagName:  "style",
						Attributes: []ast_domain.HTMLAttribute{
							{Name: "type", Value: "text/css"},
						},
						Children: []*ast_domain.TemplateNode{
							{
								NodeType:    ast_domain.NodeText,
								TextContent: "body { color: red; }",
							},
						},
					},
				},
			},
		},
	}

	css := ro.extractPremailerLeftoverCSS(t.Context(), ast)

	assert.Empty(t, css)
}

func TestExtractPremailerLeftoverCSS_NoHeadTag(t *testing.T) {
	ro := NewTestOrchestratorBuilder().Build()

	ast := &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{
			{
				NodeType: ast_domain.NodeElement,
				TagName:  "body",
				Children: []*ast_domain.TemplateNode{
					{
						NodeType:    ast_domain.NodeText,
						TextContent: "Body content",
					},
				},
			},
		},
	}

	css := ro.extractPremailerLeftoverCSS(t.Context(), ast)

	assert.Empty(t, css)
}

func TestExtractPremailerLeftoverCSS_NilAST(t *testing.T) {
	ro := NewTestOrchestratorBuilder().Build()

	css := ro.extractPremailerLeftoverCSS(t.Context(), nil)

	assert.Empty(t, css)
}

func TestExtractPremailerLeftoverCSS_EmptyHeadTag(t *testing.T) {
	ro := NewTestOrchestratorBuilder().Build()

	ast := &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{
			{
				NodeType: ast_domain.NodeElement,
				TagName:  "head",
				Children: []*ast_domain.TemplateNode{},
			},
		},
	}

	css := ro.extractPremailerLeftoverCSS(t.Context(), ast)

	assert.Empty(t, css)
}

func TestCombineEmailCSS_BothInputsPresent(t *testing.T) {
	premailerCSS := "@media screen { .desktop { display: block; } }"
	pmlCSS := ".pml-button { background: blue; }"

	bodyStyles, finalCSS := combineEmailCSS(t.Context(), premailerCSS, pmlCSS)

	assert.Empty(t, bodyStyles)
	assert.Contains(t, finalCSS, "@media screen")
	assert.Contains(t, finalCSS, ".pml-button")
}

func TestCombineEmailCSS_OnlyPremailerCSS(t *testing.T) {
	premailerCSS := ".container { max-width: 600px; }"
	pmlCSS := ""

	bodyStyles, finalCSS := combineEmailCSS(t.Context(), premailerCSS, pmlCSS)

	assert.Empty(t, bodyStyles)
	assert.Contains(t, finalCSS, ".container")
	assert.Contains(t, finalCSS, "max-width")
}

func TestCombineEmailCSS_OnlyPmlCSS(t *testing.T) {
	premailerCSS := ""
	pmlCSS := ".pml-container { width: 100%; }"

	bodyStyles, finalCSS := combineEmailCSS(t.Context(), premailerCSS, pmlCSS)

	assert.Empty(t, bodyStyles)
	assert.Contains(t, finalCSS, ".pml-container")
}

func TestCombineEmailCSS_BothEmpty(t *testing.T) {
	bodyStyles, finalCSS := combineEmailCSS(t.Context(), "", "")

	assert.Empty(t, bodyStyles)
	assert.Empty(t, finalCSS)
}

func TestCombineEmailCSS_PreservesWhitespace(t *testing.T) {
	premailerCSS := "  .trimmed { color: red; }  "
	pmlCSS := "  .also-trimmed { color: blue; }  "

	_, finalCSS := combineEmailCSS(t.Context(), premailerCSS, pmlCSS)

	assert.False(t, strings.HasPrefix(finalCSS, " "))
	assert.False(t, strings.HasSuffix(finalCSS, " "))
}

func TestLogPmlErrors_NoErrors(t *testing.T) {

	logPmlErrors(t.Context(), []*pml_domain.Error{})
}

func TestLogPmlErrors_WarningLevel(t *testing.T) {
	errors := []*pml_domain.Error{
		{
			Message:  "Missing alt attribute",
			Severity: pml_domain.SeverityWarning,
			Location: ast_domain.Location{Line: 10, Column: 5},
			TagName:  "pml-img",
		},
	}

	logPmlErrors(t.Context(), errors)
}

func TestLogPmlErrors_ErrorLevel(t *testing.T) {
	errors := []*pml_domain.Error{
		{
			Message:  "Invalid attribute value",
			Severity: pml_domain.SeverityError,
			Location: ast_domain.Location{Line: 25, Column: 10},
			TagName:  "pml-button",
		},
	}

	logPmlErrors(t.Context(), errors)
}

func TestLogPmlErrors_MultipleErrors(t *testing.T) {
	errors := []*pml_domain.Error{
		{
			Message:  "Warning 1",
			Severity: pml_domain.SeverityWarning,
			Location: ast_domain.Location{Line: 1, Column: 1},
			TagName:  "pml-container",
		},
		{
			Message:  "Error 1",
			Severity: pml_domain.SeverityError,
			Location: ast_domain.Location{Line: 2, Column: 2},
			TagName:  "pml-row",
		},
		{
			Message:  "Warning 2",
			Severity: pml_domain.SeverityWarning,
			Location: ast_domain.Location{Line: 3, Column: 3},
			TagName:  "pml-col",
		},
	}

	logPmlErrors(t.Context(), errors)
}

func TestLogEmailDiagnostics_NoWarningsOrErrors(t *testing.T) {
	rctx := NewTestRenderContextBuilder().Build()

	logEmailDiagnostics(t.Context(), rctx)
}

func TestLogEmailDiagnostics_WithWarnings(t *testing.T) {
	rctx := NewTestRenderContextBuilder().Build()
	rctx.diagnostics.AddWarning("test", "Test warning", nil)

	logEmailDiagnostics(t.Context(), rctx)
}

func TestLogEmailDiagnostics_WithErrors(t *testing.T) {
	rctx := NewTestRenderContextBuilder().Build()
	rctx.diagnostics.AddError("test", nil, "Test error", nil)

	logEmailDiagnostics(t.Context(), rctx)
}

func TestLogEmailDiagnostics_WithBothWarningsAndErrors(t *testing.T) {
	rctx := NewTestRenderContextBuilder().Build()
	rctx.diagnostics.AddWarning("test", "Test warning", nil)
	rctx.diagnostics.AddError("test", nil, "Test error", nil)

	logEmailDiagnostics(t.Context(), rctx)
}

func TestPerformPremailerPass(t *testing.T) {
	testCases := []struct {
		inputAST         *ast_domain.TemplateAST
		premailerOptions *premailer.Options
		name             string
		styling          string
		wantCSSContains  string
		wantSameAST      bool
		wantCSSEmpty     bool
	}{
		{
			name: "empty AST with no styling returns transformed AST",
			inputAST: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{},
			},
			styling:      "",
			wantSameAST:  false,
			wantCSSEmpty: true,
		},
		{
			name: "styling inlines CSS into AST elements",
			inputAST: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{
					{
						NodeType: ast_domain.NodeElement,
						TagName:  "div",
						Attributes: []ast_domain.HTMLAttribute{
							{Name: "class", Value: "container"},
						},
					},
				},
			},
			styling:      ".container { color: red; }",
			wantSameAST:  false,
			wantCSSEmpty: true,
		},
		{
			name: "media queries remain as leftover CSS",
			inputAST: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{
					{
						NodeType: ast_domain.NodeElement,
						TagName:  "div",
						Attributes: []ast_domain.HTMLAttribute{
							{Name: "class", Value: "mobile"},
						},
					},
				},
			},
			styling:         ".mobile { color: blue; } @media screen and (max-width: 480px) { .mobile { font-size: 14px; } }",
			wantSameAST:     false,
			wantCSSContains: "@media",
		},
		{
			name: "nil premailer options uses defaults",
			inputAST: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{
					{
						NodeType: ast_domain.NodeElement,
						TagName:  "p",
					},
				},
			},
			styling:          "p { margin: 0; }",
			premailerOptions: nil,
			wantSameAST:      false,
			wantCSSEmpty:     true,
		},
		{
			name: "premailer options with RemoveClasses are respected",
			inputAST: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{
					{
						NodeType: ast_domain.NodeElement,
						TagName:  "p",
						Attributes: []ast_domain.HTMLAttribute{
							{Name: "class", Value: "test"},
						},
					},
				},
			},
			styling: ".test { color: green; }",
			premailerOptions: &premailer.Options{
				RemoveClasses: true,
			},
			wantSameAST:  false,
			wantCSSEmpty: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ro := NewTestOrchestratorBuilder().Build()
			span := noop.Span{}

			resultAST, leftoverCSS := ro.performPremailerPass(t.Context(), tc.inputAST, tc.styling, tc.premailerOptions, span)

			if tc.wantSameAST {
				assert.Equal(t, tc.inputAST, resultAST, "expected the same AST to be returned")
			} else {
				assert.NotNil(t, resultAST, "expected a non-nil result AST")
			}

			if tc.wantCSSEmpty {
				assert.Empty(t, leftoverCSS, "expected no leftover CSS")
			}

			if tc.wantCSSContains != "" {
				assert.Contains(t, leftoverCSS, tc.wantCSSContains)
			}
		})
	}
}

func TestPerformPremailerPass_InlinesStyleAttribute(t *testing.T) {
	ro := NewTestOrchestratorBuilder().Build()
	span := noop.Span{}

	inputAST := &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{
			{
				NodeType: ast_domain.NodeElement,
				TagName:  "div",
				Attributes: []ast_domain.HTMLAttribute{
					{Name: "class", Value: "highlight"},
				},
			},
		},
	}

	resultAST, _ := ro.performPremailerPass(t.Context(), inputAST, ".highlight { background: yellow; }", nil, span)

	require.NotNil(t, resultAST)
	require.NotEmpty(t, resultAST.RootNodes)

	var hasStyle bool
	for _, attr := range resultAST.RootNodes[0].Attributes {
		if attr.Name == "style" {
			hasStyle = true
			assert.Contains(t, attr.Value, "background")
		}
	}
	assert.True(t, hasStyle, "expected a style attribute to be inlined onto the element")
}

func TestPerformPmlTransformation(t *testing.T) {
	testCases := []struct {
		inputAST                  *ast_domain.TemplateAST
		transformForEmailFunction func(*ast_domain.TemplateAST, *pml_dto.Config) (*ast_domain.TemplateAST, string, []*email_dto.EmailAssetRequest, []*pml_domain.Error)
		name                      string
		wantCSS                   string
		wantAssetRequestsLen      int
		wantNilAST                bool
	}{
		{
			name: "returns transformed AST from engine",
			inputAST: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{
					{
						NodeType: ast_domain.NodeElement,
						TagName:  "pml-button",
					},
				},
			},
			transformForEmailFunction: func(_ *ast_domain.TemplateAST, _ *pml_dto.Config) (*ast_domain.TemplateAST, string, []*email_dto.EmailAssetRequest, []*pml_domain.Error) {
				return &ast_domain.TemplateAST{
					RootNodes: []*ast_domain.TemplateNode{
						{
							NodeType: ast_domain.NodeElement,
							TagName:  "a",
						},
					},
				}, ".pml-button { display: inline-block; }", nil, nil
			},
			wantNilAST:           false,
			wantCSS:              ".pml-button { display: inline-block; }",
			wantAssetRequestsLen: 0,
		},
		{
			name: "stores asset requests on orchestrator",
			inputAST: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{
					{
						NodeType: ast_domain.NodeElement,
						TagName:  "pml-img",
					},
				},
			},
			transformForEmailFunction: func(_ *ast_domain.TemplateAST, _ *pml_dto.Config) (*ast_domain.TemplateAST, string, []*email_dto.EmailAssetRequest, []*pml_domain.Error) {
				return &ast_domain.TemplateAST{
					RootNodes: []*ast_domain.TemplateNode{
						{
							NodeType: ast_domain.NodeElement,
							TagName:  "img",
						},
					},
				}, "", []*email_dto.EmailAssetRequest{
					{SourcePath: "assets/logo.png", Profile: "email-default"},
					{SourcePath: "assets/banner.jpg", Profile: "email-outlook"},
				}, nil
			},
			wantNilAST:           false,
			wantCSS:              "",
			wantAssetRequestsLen: 2,
		},
		{
			name: "handles PML errors without failing",
			inputAST: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{
					{
						NodeType: ast_domain.NodeElement,
						TagName:  "pml-section",
					},
				},
			},
			transformForEmailFunction: func(inputAST *ast_domain.TemplateAST, _ *pml_dto.Config) (*ast_domain.TemplateAST, string, []*email_dto.EmailAssetRequest, []*pml_domain.Error) {
				return inputAST, "", nil, []*pml_domain.Error{
					{
						Message:  "Unknown tag",
						Severity: pml_domain.SeverityWarning,
						Location: ast_domain.Location{Line: 1, Column: 1},
						TagName:  "pml-section",
					},
				}
			},
			wantNilAST:           false,
			wantCSS:              "",
			wantAssetRequestsLen: 0,
		},
		{
			name: "nil AST from engine returns nil",
			inputAST: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{},
			},
			transformForEmailFunction: func(_ *ast_domain.TemplateAST, _ *pml_dto.Config) (*ast_domain.TemplateAST, string, []*email_dto.EmailAssetRequest, []*pml_domain.Error) {
				return nil, "", nil, nil
			},
			wantNilAST:           true,
			wantCSS:              "",
			wantAssetRequestsLen: 0,
		},
		{
			name: "default mock engine returns input AST unchanged",
			inputAST: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{
					{
						NodeType:    ast_domain.NodeText,
						TextContent: "passthrough",
					},
				},
			},
			transformForEmailFunction: nil,
			wantNilAST:                false,
			wantCSS:                   "",
			wantAssetRequestsLen:      0,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			mockEngine := &pml_domain.MockTransformer{}
			if tc.transformForEmailFunction != nil {
				mockEngine.TransformForEmailFunc = tc.transformForEmailFunction
			}
			ro := NewTestOrchestratorBuilder().
				WithPmlEngine(mockEngine).
				Build()

			resultAST, css, assetRequests := ro.performPmlTransformation(t.Context(), tc.inputAST, false)

			if tc.wantNilAST {
				assert.Nil(t, resultAST)
			} else {
				assert.NotNil(t, resultAST)
			}

			assert.Equal(t, tc.wantCSS, css)
			assert.NotNil(t, assetRequests)
			assert.Len(t, assetRequests, tc.wantAssetRequestsLen)
		})
	}
}

func TestProcessEmailPipeline(t *testing.T) {
	testCases := []struct {
		inputAST                  *ast_domain.TemplateAST
		premailerOptions          *premailer.Options
		transformForEmailFunction func(*ast_domain.TemplateAST, *pml_dto.Config) (*ast_domain.TemplateAST, string, []*email_dto.EmailAssetRequest, []*pml_domain.Error)
		name                      string
		styling                   string
		wantFinalCSSContains      string
		wantNilHTMLAST            bool
	}{
		{
			name: "basic pipeline with passthrough engine",
			inputAST: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{
					{
						NodeType:    ast_domain.NodeText,
						TextContent: "Hello",
					},
				},
			},
			styling:        "",
			wantNilHTMLAST: false,
		},
		{
			name: "pipeline combines premailer leftover and PML CSS",
			inputAST: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{
					{
						NodeType: ast_domain.NodeElement,
						TagName:  "div",
						Attributes: []ast_domain.HTMLAttribute{
							{Name: "class", Value: "wrapper"},
						},
					},
				},
			},
			styling: ".wrapper { padding: 10px; } @media (max-width: 600px) { .wrapper { padding: 5px; } }",
			transformForEmailFunction: func(inputAST *ast_domain.TemplateAST, _ *pml_dto.Config) (*ast_domain.TemplateAST, string, []*email_dto.EmailAssetRequest, []*pml_domain.Error) {
				return inputAST, ".pml-generated { font-size: 16px; }", nil, nil
			},
			wantNilHTMLAST:       false,
			wantFinalCSSContains: ".pml-generated",
		},
		{
			name: "nil AST from PML engine falls back to pre-inlined AST",
			inputAST: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{
					{
						NodeType:    ast_domain.NodeText,
						TextContent: "Fallback content",
					},
				},
			},
			transformForEmailFunction: func(_ *ast_domain.TemplateAST, _ *pml_dto.Config) (*ast_domain.TemplateAST, string, []*email_dto.EmailAssetRequest, []*pml_domain.Error) {
				return nil, "", nil, nil
			},
			wantNilHTMLAST: false,
		},
		{
			name: "empty styling and no PML CSS produces empty final CSS",
			inputAST: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{
					{
						NodeType:    ast_domain.NodeText,
						TextContent: "Plain",
					},
				},
			},
			styling:        "",
			wantNilHTMLAST: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			engineBuilder := NewTestOrchestratorBuilder()
			if tc.transformForEmailFunction != nil {
				engineBuilder = engineBuilder.WithPmlEngine(&pml_domain.MockTransformer{
					TransformForEmailFunc: tc.transformForEmailFunction,
				})
			}
			ro := engineBuilder.Build()
			span := noop.Span{}

			result := ro.processEmailPipeline(t.Context(), tc.inputAST, tc.styling, tc.premailerOptions, false, span)

			if tc.wantNilHTMLAST {
				assert.Nil(t, result.HTMLAST)
			} else {
				assert.NotNil(t, result.HTMLAST)
			}

			if tc.wantFinalCSSContains != "" {
				assert.Contains(t, result.FinalCSS, tc.wantFinalCSSContains)
			}
		})
	}
}

func TestEmbedEmailSVGSprite(t *testing.T) {
	testCases := []struct {
		registry        *MockRegistryPort
		name            string
		wantContains    string
		wantNotContain  string
		svgSymbols      []svgSymbolEntry
		wantOutputEmpty bool
	}{
		{
			name: "with SVG symbols embeds sprite sheet",
			registry: newTestRegistryBuilder().
				withSVG("icon-star", `<path d="M12 2l3 7h7l-5.5 4 2 7L12 16l-6.5 4 2-7L2 9h7z"/>`, ast_domain.HTMLAttribute{Name: "viewBox", Value: "0 0 24 24"}).
				build(),
			svgSymbols: func() []svgSymbolEntry {
				svg := &ParsedSvgData{
					InnerHTML:  `<path d="M12 2l3 7h7l-5.5 4 2 7L12 16l-6.5 4 2-7L2 9h7z"/>`,
					Attributes: []ast_domain.HTMLAttribute{{Name: "viewBox", Value: "0 0 24 24"}},
				}
				svg.CachedSymbol, svg.CachedDefs, _ = ComputeSymbolAndDefs("icon-star", svg)
				return []svgSymbolEntry{{id: "icon-star", data: svg}}
			}(),
			wantOutputEmpty: false,
			wantContains:    "icon-star",
		},
		{
			name: "SVG error still writes sprite container but no symbols",
			registry: newTestRegistryBuilder().
				withSVGError(assert.AnError).
				build(),
			svgSymbols: []svgSymbolEntry{
				{id: "missing-icon", data: nil},
			},
			wantOutputEmpty: false,
			wantNotContain:  "missing-icon",
		},
		{
			name: "multiple SVG symbols embeds all in sprite",
			registry: newTestRegistryBuilder().
				withSVG("icon-home", `<path d="M10 20v-6h4v6"/>`, ast_domain.HTMLAttribute{Name: "viewBox", Value: "0 0 24 24"}).
				withSVG("icon-mail", `<rect x="2" y="4" width="20" height="16"/>`, ast_domain.HTMLAttribute{Name: "viewBox", Value: "0 0 24 24"}).
				build(),
			svgSymbols: func() []svgSymbolEntry {
				svgHome := &ParsedSvgData{
					InnerHTML:  `<path d="M10 20v-6h4v6"/>`,
					Attributes: []ast_domain.HTMLAttribute{{Name: "viewBox", Value: "0 0 24 24"}},
				}
				svgHome.CachedSymbol, svgHome.CachedDefs, _ = ComputeSymbolAndDefs("icon-home", svgHome)
				svgMail := &ParsedSvgData{
					InnerHTML:  `<rect x="2" y="4" width="20" height="16"/>`,
					Attributes: []ast_domain.HTMLAttribute{{Name: "viewBox", Value: "0 0 24 24"}},
				}
				svgMail.CachedSymbol, svgMail.CachedDefs, _ = ComputeSymbolAndDefs("icon-mail", svgMail)
				return []svgSymbolEntry{
					{id: "icon-home", data: svgHome},
					{id: "icon-mail", data: svgMail},
				}
			}(),
			wantOutputEmpty: false,
			wantContains:    "icon-home",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ro := NewTestOrchestratorBuilder().
				WithRegistry(tc.registry).
				Build()

			rctx := NewTestRenderContextBuilder().
				WithRegistry(tc.registry).
				Build()

			if tc.svgSymbols != nil {
				rctx.requiredSvgSymbols = tc.svgSymbols
			}

			var buffer bytes.Buffer
			qw := qt.AcquireWriter(&buffer)
			defer qt.ReleaseWriter(qw)
			span := noop.Span{}

			ro.embedEmailSVGSprite(t.Context(), qw, rctx, span)
			output := buffer.String()

			if tc.wantOutputEmpty {
				assert.Empty(t, output)
			} else {
				assert.NotEmpty(t, output)
			}

			if tc.wantContains != "" {
				assert.Contains(t, output, tc.wantContains)
			}

			if tc.wantNotContain != "" {
				assert.NotContains(t, output, tc.wantNotContain)
			}
		})
	}
}

func TestRenderEmailContent(t *testing.T) {
	testCases := []struct {
		metadata    *templater_dto.InternalMetadata
		name        string
		wantContain string
		params      emailContentParams
		wantErr     bool
	}{
		{
			name: "renders email with simple text node",
			params: emailContentParams{
				HTMLAST: &ast_domain.TemplateAST{
					RootNodes: []*ast_domain.TemplateNode{
						{
							NodeType:    ast_domain.NodeText,
							TextContent: "Hello Email",
						},
					},
				},
				FinalCSS:         ".test { color: red; }",
				BodyInlineStyles: "background-color: white;",
			},
			metadata: &templater_dto.InternalMetadata{
				Title: "Test Email", Language: "en",
			},
			wantErr:     false,
			wantContain: "Hello Email",
		},
		{
			name:   "renders email with nil AST and no error",
			params: emailContentParams{},
			metadata: &templater_dto.InternalMetadata{
				Title: "Empty Email", Language: "en",
			},
			wantErr: false,
		},
		{
			name: "renders email with element node containing children",
			params: emailContentParams{
				HTMLAST: &ast_domain.TemplateAST{
					RootNodes: []*ast_domain.TemplateNode{
						{
							NodeType: ast_domain.NodeElement,
							TagName:  "table",
							Children: []*ast_domain.TemplateNode{
								{
									NodeType: ast_domain.NodeElement,
									TagName:  "tr",
									Children: []*ast_domain.TemplateNode{
										{
											NodeType: ast_domain.NodeElement,
											TagName:  "td",
											Children: []*ast_domain.TemplateNode{
												{
													NodeType:    ast_domain.NodeText,
													TextContent: "Cell Content",
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			metadata: &templater_dto.InternalMetadata{
				Title: "Table Email", Language: "en",
			},
			wantErr:     false,
			wantContain: "Cell Content",
		},
		{
			name: "includes preserved head blocks in output",
			params: emailContentParams{
				HTMLAST: &ast_domain.TemplateAST{
					RootNodes: []*ast_domain.TemplateNode{
						{
							NodeType:    ast_domain.NodeText,
							TextContent: "Body",
						},
					},
				},
				PreservedBlocks: []string{
					"<!--[if mso]><style>body{margin:0}</style><![endif]-->",
				},
			},
			metadata: &templater_dto.InternalMetadata{
				Title: "MSO Email", Language: "en",
			},
			wantErr:     false,
			wantContain: "<!--[if mso]>",
		},
		{
			name: "includes styling in output",
			params: emailContentParams{
				HTMLAST: &ast_domain.TemplateAST{
					RootNodes: []*ast_domain.TemplateNode{
						{
							NodeType:    ast_domain.NodeText,
							TextContent: "Styled",
						},
					},
				},
				FinalCSS: ".custom-class { font-weight: bold; }",
			},
			metadata: &templater_dto.InternalMetadata{
				Title: "Styled Email", Language: "en",
			},
			wantErr:     false,
			wantContain: ".custom-class",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ro := NewTestOrchestratorBuilder().Build()

			rctx := NewTestRenderContextBuilder().Build()
			rctx.isEmailMode = true

			var buffer bytes.Buffer
			qw := qt.AcquireWriter(&buffer)
			defer qt.ReleaseWriter(qw)
			span := noop.Span{}

			err := ro.renderEmailContent(t.Context(), qw, rctx, tc.metadata, tc.params, span)

			if tc.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}

			output := buffer.String()
			if tc.wantContain != "" {
				assert.Contains(t, output, tc.wantContain)
			}
		})
	}
}

func TestRenderEmail(t *testing.T) {
	testCases := []struct {
		transformForEmailFunction func(*ast_domain.TemplateAST, *pml_dto.Config) (*ast_domain.TemplateAST, string, []*email_dto.EmailAssetRequest, []*pml_domain.Error)
		name                      string
		wantContains              string
		opts                      RenderEmailOptions
		wantErr                   bool
	}{
		{
			name: "empty template renders without error",
			opts: RenderEmailOptions{
				Template: &ast_domain.TemplateAST{
					RootNodes: []*ast_domain.TemplateNode{},
				},
				Metadata: &templater_dto.InternalMetadata{
					Title: "Empty Template", Language: "en",
				},
				PageID: "test-empty",
			},
			wantErr: false,
		},
		{
			name: "basic email with text node",
			opts: RenderEmailOptions{
				Template: &ast_domain.TemplateAST{
					RootNodes: []*ast_domain.TemplateNode{
						{
							NodeType:    ast_domain.NodeText,
							TextContent: "Welcome to Piko",
						},
					},
				},
				Metadata: &templater_dto.InternalMetadata{
					Title: "Welcome", Language: "en",
				},
				PageID:  "test-basic",
				Styling: "",
			},
			wantErr:      false,
			wantContains: "Welcome to Piko",
		},
		{
			name: "email with styling applies premailer pass",
			opts: RenderEmailOptions{
				Template: &ast_domain.TemplateAST{
					RootNodes: []*ast_domain.TemplateNode{
						{
							NodeType: ast_domain.NodeElement,
							TagName:  "p",
							Attributes: []ast_domain.HTMLAttribute{
								{Name: "class", Value: "intro"},
							},
							Children: []*ast_domain.TemplateNode{
								{
									NodeType:    ast_domain.NodeText,
									TextContent: "Styled paragraph",
								},
							},
						},
					},
				},
				Metadata: &templater_dto.InternalMetadata{
					Title: "Styled", Language: "en",
				},
				PageID:  "test-styled",
				Styling: ".intro { color: navy; }",
			},
			wantErr:      false,
			wantContains: "Styled paragraph",
		},
		{
			name: "email with PML engine generating CSS",
			opts: RenderEmailOptions{
				Template: &ast_domain.TemplateAST{
					RootNodes: []*ast_domain.TemplateNode{
						{
							NodeType:    ast_domain.NodeText,
							TextContent: "PML content",
						},
					},
				},
				Metadata: &templater_dto.InternalMetadata{
					Title: "PML Email", Language: "en",
				},
				PageID: "test-pml",
			},
			transformForEmailFunction: func(inputAST *ast_domain.TemplateAST, _ *pml_dto.Config) (*ast_domain.TemplateAST, string, []*email_dto.EmailAssetRequest, []*pml_domain.Error) {
				return inputAST, ".pml-generated { margin: 0; }", nil, nil
			},
			wantErr:      false,
			wantContains: ".pml-generated",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			builder := NewTestOrchestratorBuilder()
			if tc.transformForEmailFunction != nil {
				builder = builder.WithPmlEngine(&pml_domain.MockTransformer{
					TransformForEmailFunc: tc.transformForEmailFunction,
				})
			}
			ro := builder.Build()

			var buffer bytes.Buffer
			request := testHTTPRequest()
			ctx := t.Context()

			_, err := ro.RenderEmail(ctx, &buffer, request, tc.opts)

			if tc.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}

			output := buffer.String()
			if tc.wantContains != "" {
				assert.Contains(t, output, tc.wantContains)
			}
		})
	}
}

func TestRenderEmail_IncludesBaseStyles(t *testing.T) {
	ro := NewTestOrchestratorBuilder().Build()

	var buffer bytes.Buffer
	request := testHTTPRequest()
	ctx := t.Context()

	_, err := ro.RenderEmail(ctx, &buffer, request, RenderEmailOptions{
		Template: &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				{
					NodeType:    ast_domain.NodeText,
					TextContent: "Test",
				},
			},
		},
		Metadata: &templater_dto.InternalMetadata{
			Title: "Base Styles Test", Language: "en",
		},
		PageID: "test-base-styles",
	})

	require.NoError(t, err)

	output := buffer.String()

	assert.Contains(t, output, "#outlook a{padding:0}")
	assert.Contains(t, output, "border-collapse:collapse")
}

func TestRenderEmail_TransformedASTAppearsInOutput(t *testing.T) {

	transformedAST := &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{
			{
				NodeType:    ast_domain.NodeText,
				TextContent: "TRANSFORMED",
			},
		},
	}

	ro := NewTestOrchestratorBuilder().
		WithPmlEngine(&pml_domain.MockTransformer{
			TransformForEmailFunc: func(_ *ast_domain.TemplateAST, _ *pml_dto.Config) (*ast_domain.TemplateAST, string, []*email_dto.EmailAssetRequest, []*pml_domain.Error) {
				return transformedAST, "", nil, nil
			},
		}).
		Build()

	var buffer bytes.Buffer
	request := testHTTPRequest()
	ctx := t.Context()

	_, err := ro.RenderEmail(ctx, &buffer, request, RenderEmailOptions{
		Template: &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				{
					NodeType:    ast_domain.NodeText,
					TextContent: "ORIGINAL",
				},
			},
		},
		Metadata: &templater_dto.InternalMetadata{
			Title: "Transform Test", Language: "en",
		},
		PageID: "test-transform",
	})

	require.NoError(t, err)
	output := buffer.String()
	assert.Contains(t, output, "TRANSFORMED")
}

func TestRenderEmail_StoresAssetRequestsFromPipeline(t *testing.T) {
	expectedAssets := []*email_dto.EmailAssetRequest{
		{SourcePath: "assets/logo.png", Profile: "email-default"},
	}

	ro := NewTestOrchestratorBuilder().
		WithPmlEngine(&pml_domain.MockTransformer{
			TransformForEmailFunc: func(inputAST *ast_domain.TemplateAST, _ *pml_dto.Config) (*ast_domain.TemplateAST, string, []*email_dto.EmailAssetRequest, []*pml_domain.Error) {
				return inputAST, "", expectedAssets, nil
			},
		}).
		Build()

	var buffer bytes.Buffer
	request := testHTTPRequest()
	ctx := t.Context()

	requests, err := ro.RenderEmail(ctx, &buffer, request, RenderEmailOptions{
		Template: &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{
				{
					NodeType:    ast_domain.NodeText,
					TextContent: "Image email",
				},
			},
		},
		Metadata: &templater_dto.InternalMetadata{
			Title: "Asset Test", Language: "en",
		},
		PageID: "test-assets",
	})

	require.NoError(t, err)
	require.Len(t, requests, 1)
	assert.Equal(t, "assets/logo.png", requests[0].SourcePath)
	assert.Equal(t, "email-default", requests[0].Profile)
}

func TestRenderEmail_ConcurrentRendersKeepTheirOwnAssetRequests(t *testing.T) {
	ro := NewTestOrchestratorBuilder().
		WithPmlEngine(&pml_domain.MockTransformer{
			TransformForEmailFunc: func(inputAST *ast_domain.TemplateAST, _ *pml_dto.Config) (*ast_domain.TemplateAST, string, []*email_dto.EmailAssetRequest, []*pml_domain.Error) {
				source := inputAST.RootNodes[0].TextContent
				return inputAST, "", []*email_dto.EmailAssetRequest{{SourcePath: source, Profile: "email-default"}}, nil
			},
		}).
		Build()

	const renders = 32
	var wg sync.WaitGroup
	results := make([]string, renders)
	for i := range renders {
		wg.Go(func() {
			var buffer bytes.Buffer
			source := fmt.Sprintf("assets/%d.png", i)
			requests, err := ro.RenderEmail(t.Context(), &buffer, testHTTPRequest(), RenderEmailOptions{
				Template: &ast_domain.TemplateAST{
					RootNodes: []*ast_domain.TemplateNode{{NodeType: ast_domain.NodeText, TextContent: source}},
				},
				Metadata: &templater_dto.InternalMetadata{Title: "Concurrent", Language: "en"},
				PageID:   "concurrent",
			})
			if err != nil {
				results[i] = err.Error()
				return
			}
			if len(requests) == 1 {
				results[i] = requests[0].SourcePath
			}
		})
	}
	wg.Wait()

	for i, got := range results {
		assert.Equal(t, fmt.Sprintf("assets/%d.png", i), got)
	}
}

func TestRenderEmail_LeavesTheTemplatesPreservedBlocksInPlace(t *testing.T) {
	ro := NewTestOrchestratorBuilder().Build()

	msoBlock := &ast_domain.TemplateNode{
		NodeType:    ast_domain.NodeRawHTML,
		TextContent: "<!--[if mso]><table><tr><td>Outlook</td></tr></table><![endif]-->",
	}
	sharedParent := &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "div",
		Children: []*ast_domain.TemplateNode{msoBlock},
	}

	var buffer bytes.Buffer
	_, err := ro.RenderEmail(t.Context(), &buffer, testHTTPRequest(), RenderEmailOptions{
		Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{sharedParent}},
		Metadata: &templater_dto.InternalMetadata{Title: "Preserved", Language: "en"},
		PageID:   "test-preserved-blocks",
	})

	require.NoError(t, err)
	assert.Contains(t, buffer.String(), "Outlook")
	require.Len(t, sharedParent.Children, 1, "the template's shared nodes must not lose their preserved blocks")
	assert.Same(t, msoBlock, sharedParent.Children[0])
}

func themedDivAST() *ast_domain.TemplateAST {
	return &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{
			{
				NodeType:   ast_domain.NodeElement,
				TagName:    "div",
				Attributes: []ast_domain.HTMLAttribute{{Name: "class", Value: "brand"}},
			},
		},
	}
}

func styleOf(t *testing.T, tree *ast_domain.TemplateAST) string {
	t.Helper()
	require.NotNil(t, tree)
	require.NotEmpty(t, tree.RootNodes)
	for _, attr := range tree.RootNodes[0].Attributes {
		if attr.Name == "style" {
			return attr.Value
		}
	}
	return ""
}

func TestPerformPremailerPass_ResolvesSiteTheme(t *testing.T) {
	ro := NewTestOrchestratorBuilder().Build()
	WithEmailTheme(SiteThemeVariables(map[string]string{"colour-primary": "#ff0000"}))(ro)

	defaults := premailer.Options{ExpandShorthands: true, Theme: map[string]string{}}
	result, leftover := ro.performPremailerPass(t.Context(), themedDivAST(),
		".brand { color: var(--g-colour-primary); }", &defaults, noop.Span{})

	style := styleOf(t, result)
	assert.Contains(t, style, "#ff0000")
	assert.NotContains(t, style, "var(")
	assert.Empty(t, leftover, "a rule that fully inlines leaves no CSS behind")
}

func TestPerformPremailerPass_CallerThemeWins(t *testing.T) {
	ro := NewTestOrchestratorBuilder().Build()
	WithEmailTheme(SiteThemeVariables(map[string]string{"colour-primary": "#ff0000"}))(ro)

	custom := premailer.Options{ExpandShorthands: true, Theme: map[string]string{"g-colour-primary": "#00ff00"}}
	result, leftover := ro.performPremailerPass(t.Context(), themedDivAST(),
		".brand { color: var(--g-colour-primary); }", &custom, noop.Span{})

	assert.Contains(t, styleOf(t, result), "#00ff00")
	assert.Empty(t, leftover, "a rule that fully inlines leaves no CSS behind")
}

func TestPerformPmlTransformation_UsesConfiguredBreakpoint(t *testing.T) {
	testCases := []struct {
		name       string
		breakpoint string
		want       string
	}{
		{name: "no breakpoint keeps the PML default", breakpoint: "", want: pml_dto.DefaultConfig().Breakpoint},
		{name: "pixel breakpoint is used", breakpoint: "600px", want: "600px"},
		{name: "decimal em breakpoint is used", breakpoint: "37.5em", want: "37.5em"},
		{name: "rem breakpoint is used", breakpoint: "40rem", want: "40rem"},
		{name: "CSS injection is ignored", breakpoint: "1px) { body { display:none } } @media (x", want: pml_dto.DefaultConfig().Breakpoint},
		{name: "unitless number is ignored", breakpoint: "600", want: pml_dto.DefaultConfig().Breakpoint},
		{name: "unit without a number is ignored", breakpoint: "px", want: pml_dto.DefaultConfig().Breakpoint},
		{name: "negative length is ignored", breakpoint: "-600px", want: pml_dto.DefaultConfig().Breakpoint},
		{name: "two decimal points are ignored", breakpoint: "1.2.3px", want: pml_dto.DefaultConfig().Breakpoint},
		{name: "overlong value is ignored", breakpoint: strings.Repeat("9", maxEmailBreakpointLength) + "px", want: pml_dto.DefaultConfig().Breakpoint},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			var gotBreakpoint string
			engine := &pml_domain.MockTransformer{
				TransformForEmailFunc: func(tree *ast_domain.TemplateAST, config *pml_dto.Config) (*ast_domain.TemplateAST, string, []*email_dto.EmailAssetRequest, []*pml_domain.Error) {
					gotBreakpoint = config.Breakpoint
					return tree, "", nil, nil
				},
			}

			ro := NewTestOrchestratorBuilder().WithPmlEngine(engine).Build()
			WithEmailBreakpoint(testCase.breakpoint)(ro)
			input := themedDivAST()

			tree, generatedCSS, assets := ro.performPmlTransformation(t.Context(), input, false)

			assert.Equal(t, testCase.want, gotBreakpoint)
			assert.Same(t, input, tree)
			assert.Empty(t, generatedCSS)
			assert.NotNil(t, assets, "the asset requests are never nil")
		})
	}
}

type mutatingEmailComponent struct {
	tagName     string
	outputTag   string
	isEndingTag bool
}

func (c *mutatingEmailComponent) TagName() string {
	return c.tagName
}

func (c *mutatingEmailComponent) IsEndingTag() bool {
	return c.isEndingTag
}

func (*mutatingEmailComponent) AllowedParents() []string {
	return nil
}

func (*mutatingEmailComponent) AllowedAttributes() map[string]pml_domain.AttributeDefinition {
	return nil
}

func (*mutatingEmailComponent) DefaultAttributes() map[string]string {
	return nil
}

func (*mutatingEmailComponent) GetAttributePrecedence() []pml_domain.AttributeSource {
	return []pml_domain.AttributeSource{pml_domain.SourceDefault, pml_domain.SourceInline}
}

func (*mutatingEmailComponent) GetStyleTargets() []pml_domain.StyleTarget {
	return nil
}

func (c *mutatingEmailComponent) Transform(
	node *ast_domain.TemplateNode,
	_ *pml_domain.TransformationContext,
) (*ast_domain.TemplateNode, []*pml_domain.Error) {
	node.Attributes = append(node.Attributes, ast_domain.HTMLAttribute{Name: "data-mutated", Value: "true"})
	return &ast_domain.TemplateNode{
		NodeType:   ast_domain.NodeElement,
		TagName:    c.outputTag,
		Attributes: node.Attributes,
		Children:   node.Children,
		Location:   node.Location,
	}, nil
}

type emailTestComponentRegistry struct {
	components map[string]pml_domain.Component
}

func (r *emailTestComponentRegistry) Register(_ context.Context, comp pml_domain.Component) error {
	r.components[comp.TagName()] = comp
	return nil
}

func (r *emailTestComponentRegistry) Get(tagName string) (pml_domain.Component, bool) {
	comp, found := r.components[tagName]
	return comp, found
}

func (r *emailTestComponentRegistry) Lookup(tagName string) (pml_domain.Component, error) {
	comp, found := r.components[tagName]
	if !found {
		return nil, fmt.Errorf("%w: %q", pml_domain.ErrComponentNotFound, tagName)
	}
	return comp, nil
}

func (r *emailTestComponentRegistry) GetAll() []pml_domain.Component {
	result := make([]pml_domain.Component, 0, len(r.components))
	for _, comp := range r.components {
		result = append(result, comp)
	}
	return result
}

func (r *emailTestComponentRegistry) MustGet(tagName string) pml_domain.Component {
	comp, found := r.components[tagName]
	if !found {
		panic("component not found: " + tagName)
	}
	return comp
}

type noopMediaQueryCollector struct{}

func (noopMediaQueryCollector) RegisterClass(string, string)      {}
func (noopMediaQueryCollector) RegisterFluidClass(string, string) {}
func (noopMediaQueryCollector) GenerateCSS(string) string         { return "" }

type noopMSOConditionalCollector struct{}

func (noopMSOConditionalCollector) RegisterStyle(string, string)     {}
func (noopMSOConditionalCollector) GenerateConditionalBlock() string { return "" }

func TestRenderEmail_RepeatedRendersPreserveSharedHoistedSubtrees(t *testing.T) {
	registry := &emailTestComponentRegistry{
		components: map[string]pml_domain.Component{
			"pml-row": &mutatingEmailComponent{tagName: "pml-row", outputTag: "section", isEndingTag: false},
			"pml-col": &mutatingEmailComponent{tagName: "pml-col", outputTag: "div", isEndingTag: false},
			"pml-p":   &mutatingEmailComponent{tagName: "pml-p", outputTag: "p", isEndingTag: true},
		},
	}
	realPMLEngine := pml_domain.NewTransformer(registry, noopMediaQueryCollector{}, noopMSOConditionalCollector{})
	ro := NewTestOrchestratorBuilder().WithPmlEngine(realPMLEngine).Build()

	msoBlock := &ast_domain.TemplateNode{
		NodeType:    ast_domain.NodeRawHTML,
		TextContent: "<!--[if mso]><table><tr><td>Outlook Header</td></tr></table><![endif]-->",
		IsHoisted:   true,
	}
	sharedText := &ast_domain.TemplateNode{
		NodeType:    ast_domain.NodeText,
		TextContent: "Hoisted body copy",
		IsHoisted:   true,
	}
	sharedParagraph := &ast_domain.TemplateNode{
		NodeType:   ast_domain.NodeElement,
		TagName:    "pml-p",
		Attributes: []ast_domain.HTMLAttribute{{Name: "class", Value: "promo"}},
		Children:   []*ast_domain.TemplateNode{sharedText},
		IsHoisted:  true,
	}
	sharedCol := &ast_domain.TemplateNode{
		NodeType:  ast_domain.NodeElement,
		TagName:   "pml-col",
		Children:  []*ast_domain.TemplateNode{sharedParagraph},
		IsHoisted: true,
	}
	sharedRow := &ast_domain.TemplateNode{
		NodeType:  ast_domain.NodeElement,
		TagName:   "pml-row",
		Children:  []*ast_domain.TemplateNode{msoBlock, sharedCol},
		IsHoisted: true,
	}

	renderOnce := func() string {
		t.Helper()
		var buffer bytes.Buffer
		_, err := ro.RenderEmail(t.Context(), &buffer, testHTTPRequest(), RenderEmailOptions{
			Template: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{sharedRow},
			},
			Metadata: &templater_dto.InternalMetadata{Title: "Hoisted", Language: "en"},
			PageID:   "test-hoisted-shared",
			Styling:  ".promo { color: #112233; }",
		})
		require.NoError(t, err)
		return buffer.String()
	}

	firstOutput := renderOnce()
	secondOutput := renderOnce()

	assert.Equal(t, firstOutput, secondOutput, "repeated email renders must produce byte-identical output")
	assert.Contains(t, firstOutput, "Hoisted body copy")
	assert.Contains(t, firstOutput, "Outlook Header")
	assert.Contains(t, firstOutput, "#112233")

	require.Len(t, sharedRow.Children, 2, "shared hoisted row children must not be mutated")
	assert.Same(t, msoBlock, sharedRow.Children[0])
	assert.Same(t, sharedCol, sharedRow.Children[1])
	assert.Empty(t, sharedRow.Attributes, "shared hoisted row attributes must not be mutated")

	require.Len(t, sharedCol.Children, 1, "shared hoisted col children must not be mutated")
	assert.Same(t, sharedParagraph, sharedCol.Children[0])
	assert.Empty(t, sharedCol.Attributes, "shared hoisted col attributes must not be mutated")

	assert.Equal(t, "pml-p", sharedParagraph.TagName)
	require.Len(t, sharedParagraph.Attributes, 1, "shared hoisted paragraph must not gain inlined or PML attributes")
	assert.Equal(t, "class", sharedParagraph.Attributes[0].Name)
	assert.Equal(t, "promo", sharedParagraph.Attributes[0].Value)
	require.Len(t, sharedParagraph.Children, 1)
	assert.Same(t, sharedText, sharedParagraph.Children[0])
}

func TestRenderEmail_ReleasesTransformedArenaTreeOnlyAfterStreaming(t *testing.T) {
	arena := ast_domain.GetArena()
	arenaNode := arena.GetNode()
	arenaNode.NodeType = ast_domain.NodeText
	arenaNode.TextContent = "Arena Output"

	arenaTree := arena.GetTemplateAST()
	arenaTree.RootNodes = []*ast_domain.TemplateNode{arenaNode}
	arenaTree.SetArena(arena)

	ro := NewTestOrchestratorBuilder().
		WithPmlEngine(&pml_domain.MockTransformer{
			TransformForEmailFunc: func(_ *ast_domain.TemplateAST, _ *pml_dto.Config) (*ast_domain.TemplateAST, string, []*email_dto.EmailAssetRequest, []*pml_domain.Error) {
				return arenaTree, "", nil, nil
			},
		}).
		Build()

	var buffer bytes.Buffer
	_, err := ro.RenderEmail(t.Context(), &buffer, testHTTPRequest(), RenderEmailOptions{
		Template: &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{{NodeType: ast_domain.NodeText, TextContent: "Input"}},
		},
		Metadata: &templater_dto.InternalMetadata{Title: "Arena", Language: "en"},
		PageID:   "test-arena-lifecycle",
	})

	require.NoError(t, err)
	assert.Contains(t, buffer.String(), "Arena Output", "transformed arena tree must stay live until streaming completes")
	assert.Empty(t, arenaNode.TextContent, "transformed arena tree must be released when RenderEmail returns")
}
