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

package streamir_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/streamir"
	"piko.sh/piko/internal/midend/midend_dto"
)

func TestLower_PikoAWithoutI18nAndExternalLinks(t *testing.T) {
	t.Parallel()

	localLink := ast_domain.NewElementNode(ast_domain.TagPikoA, []ast_domain.HTMLAttribute{
		{Name: "class", Value: "nav"},
		{Name: "href", Value: "/about"},
		{Name: "lang", Value: "fr"},
	}, []*ast_domain.TemplateNode{ast_domain.NewTextNode("About")})

	program := mustLowerVerified(t, streamir.LowerInput{
		Template:    &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{localLink}},
		I18nEnabled: false,
	})

	assert.True(t, program.IsPureStream())
	require.Len(t, program.Ops, 1)
	assert.Equal(t, `<a class="nav" href="/about" piko:a="">About</a>`, program.LiteralText(program.Ops[0]))

	for _, href := range []string{"https://piko.sh", "http://example.com", "#section", "mailto:hi@piko.sh", "tel:+441234", ""} {
		link := ast_domain.NewElementNode(ast_domain.TagPikoA, []ast_domain.HTMLAttribute{
			{Name: "href", Value: href},
		}, []*ast_domain.TemplateNode{ast_domain.NewTextNode("Go")})
		out := mustLowerVerified(t, streamir.LowerInput{
			Template:    &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{link}},
			I18nEnabled: true,
		})
		assert.True(t, out.IsPureStream())
		require.Len(t, out.Ops, 1)
		assert.Equal(t, `<a href="`+href+`" piko:a="">Go</a>`, out.LiteralText(out.Ops[0]))
	}
}

func TestLower_PikoAWithI18nEmitsOpLocaleHrefWithoutArena(t *testing.T) {
	t.Parallel()

	staticLocal := ast_domain.NewElementNode(ast_domain.TagPikoA, []ast_domain.HTMLAttribute{
		{Name: "href", Value: "/pricing"},
		{Name: "lang", Value: "de"},
		{Name: "data-locale", Value: "en-GB"},
	}, []*ast_domain.TemplateNode{ast_domain.NewTextNode("Pricing")})

	dynLocal := ast_domain.NewElementNode(ast_domain.TagPikoA, nil, []*ast_domain.TemplateNode{ast_domain.NewTextNode("Item")})
	dynLocal.SetDynamicAttributes([]ast_domain.DynamicAttribute{
		{Name: "href", Expression: typedIdent("itemURL", "string")},
	})

	program := mustLowerVerified(t, streamir.LowerInput{
		Template:    &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{staticLocal, dynLocal}},
		I18nEnabled: true,
	})

	assert.True(t, program.IsPureStream(), "OpLocaleHref does not require a render arena")
	assert.Equal(t, 0, program.HoleCount)

	var localeOps []midend_dto.StreamOp
	for _, op := range program.Ops {
		if op.Kind == midend_dto.OpLocaleHref {
			localeOps = append(localeOps, op)
		}
	}
	require.Len(t, localeOps, 2)
	assert.Equal(t, "/pricing", program.LiteralText(localeOps[0]))
	assert.Equal(t, "en-GB", localeOps[0].Name, "data-locale takes precedence over lang")
	assert.Nil(t, localeOps[0].Expr)
	assert.NotNil(t, localeOps[1].Expr)
	assert.Equal(t, midend_dto.ExprFormatEscapedString, localeOps[1].Format)

	dynLocale := ast_domain.NewElementNode(ast_domain.TagPikoA, []ast_domain.HTMLAttribute{
		{Name: "href", Value: "/docs"},
	}, nil)
	dynLocale.SetDynamicAttributes([]ast_domain.DynamicAttribute{
		{Name: "data-locale", Expression: typedIdent("loc", "string")},
	})
	fallback := mustLowerVerified(t, streamir.LowerInput{
		Template:    &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{dynLocale}},
		I18nEnabled: true,
	})
	assert.Equal(t, 1, fallback.HoleCount)

	dynNoI18n := ast_domain.NewElementNode(ast_domain.TagPikoA, nil, []*ast_domain.TemplateNode{ast_domain.NewTextNode("Link")})
	dynNoI18n.SetDynamicAttributes([]ast_domain.DynamicAttribute{
		{Name: "href", Expression: typedIdent("url", "string")},
		{Name: "download", Expression: typedIdent("canDownload", "bool")},
	})
	dynNoI18n.SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{
		Type:       ast_domain.DirectiveClass,
		Expression: typedIdent("cls", "string"),
	})
	dynNoI18n.GoAnnotations = &ast_domain.GoGeneratorAnnotation{NeedsCSRF: true}

	directDyn := mustLowerVerified(t, streamir.LowerInput{
		Template:    &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{dynNoI18n}},
		I18nEnabled: false,
	})
	assert.True(t, directDyn.IsPureStream())
	assert.True(t, directDyn.HasCapability(midend_dto.CapNeedsCSRF))
	for _, op := range directDyn.Ops {
		assert.NotEqual(t, midend_dto.OpLocaleHref, op.Kind)
	}
}

func TestLower_PikoImgStaticVsPipelineFallback(t *testing.T) {
	t.Parallel()

	relativeImg := ast_domain.NewElementNode(ast_domain.TagPikoImg, []ast_domain.HTMLAttribute{
		{Name: "src", Value: "images/hero.png"},
		{Name: "alt", Value: "Hero"},
		{Name: "loading", Value: "lazy"},
	}, nil)

	externalImg := ast_domain.NewElementNode(ast_domain.TagPikoImg, []ast_domain.HTMLAttribute{
		{Name: "src", Value: "https://cdn.example.com/pic.webp"},
		{Name: "alt", Value: "CDN"},
	}, nil)

	program := mustLowerVerified(t, streamir.LowerInput{
		Template: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{relativeImg, externalImg}},
	})

	assert.True(t, program.IsPureStream())
	require.Len(t, program.Ops, 1)
	want := `<img src="/_piko/assets/images/hero.png" alt="Hero" loading="lazy" />` +
		`<img src="https://cdn.example.com/pic.webp" alt="CDN" />`
	assert.Equal(t, want, program.LiteralText(program.Ops[0]))

	t.Run("responsive CMS dynamic-src and missing-src stay on OpTreeHole", func(t *testing.T) {
		t.Parallel()

		responsive := ast_domain.NewElementNode(ast_domain.TagPikoImg, []ast_domain.HTMLAttribute{
			{Name: "src", Value: "images/photo.jpg"},
			{Name: "widths", Value: "400,800"},
		}, nil)
		cmsImg := ast_domain.NewElementNode(ast_domain.TagPikoImg, []ast_domain.HTMLAttribute{
			{Name: "src", Value: "images/photo.jpg"},
			{Name: "cms-media", Value: ""},
		}, nil)
		dynSrc := ast_domain.NewElementNode(ast_domain.TagPikoImg, nil, nil)
		dynSrc.SetDynamicAttributes([]ast_domain.DynamicAttribute{
			{Name: "src", Expression: typedIdent("media", "any")},
		})
		missingSrc := ast_domain.NewElementNode(ast_domain.TagPikoImg, []ast_domain.HTMLAttribute{
			{Name: "alt", Value: "No source"},
		}, nil)
		srcsetAnnotated := ast_domain.NewElementNode(ast_domain.TagPikoImg, []ast_domain.HTMLAttribute{
			{Name: "src", Value: "images/photo.jpg"},
		}, nil)
		srcsetAnnotated.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
			Srcset: []ast_domain.ResponsiveVariantMetadata{{URL: "/_piko/assets/a.webp", Width: 400}},
		}

		remarks := midend_dto.NewRemarkSink(true, 16)
		out := mustLowerVerified(t, streamir.LowerInput{
			Template: &ast_domain.TemplateAST{
				RootNodes: []*ast_domain.TemplateNode{responsive, cmsImg, dynSrc, missingSrc, srcsetAnnotated},
			},
			Remarks: remarks,
		})
		assert.Equal(t, 5, out.HoleCount)
		assert.True(t, out.HasCapability(midend_dto.CapNeedsArena))
		assert.Equal(t, 5, remarks.Count())
	})
}

func TestLower_OpLocaleHrefUnescapesStaticQueryParamsAndSetsDynamicContract(t *testing.T) {
	t.Parallel()

	staticLink := ast_domain.NewElementNode(ast_domain.TagPikoA, []ast_domain.HTMLAttribute{
		{Name: "href", Value: "/search?a=1&amp;b=2"},
		{Name: "lang", Value: "fr"},
	}, []*ast_domain.TemplateNode{ast_domain.NewTextNode("Search")})

	dynExpr := typedIdent("targetPath", "string")
	dynLink := ast_domain.NewElementNode(ast_domain.TagPikoA, []ast_domain.HTMLAttribute{
		{Name: "lang", Value: "fr"},
		{Name: "data-locale", Value: "de"},
	}, []*ast_domain.TemplateNode{ast_domain.NewTextNode("Dynamic")})
	dynLink.SetDynamicAttributes([]ast_domain.DynamicAttribute{
		{Name: "href", Expression: dynExpr},
	})

	program := mustLowerVerified(t, streamir.LowerInput{
		Template: &ast_domain.TemplateAST{
			RootNodes: []*ast_domain.TemplateNode{staticLink, dynLink},
		},
		I18nEnabled: true,
	})

	var localeOps []midend_dto.StreamOp
	for _, op := range program.Ops {
		if op.Kind == midend_dto.OpLocaleHref {
			localeOps = append(localeOps, op)
		}
	}
	require.Len(t, localeOps, 2)

	staticOp := localeOps[0]
	assert.Nil(t, staticOp.Expr)
	assert.Equal(t, "fr", staticOp.Name)
	assert.Equal(t, "/search?a=1&b=2", program.LiteralText(staticOp), "static locale href must be unescaped before storing in StaticText")
	assert.Greater(t, staticOp.TextLength, uint32(0))

	dynOp := localeOps[1]
	assert.Same(t, dynExpr, dynOp.Expr)
	assert.Equal(t, "de", dynOp.Name)
	assert.Equal(t, uint32(0), dynOp.TextOffset)
	assert.Equal(t, uint32(0), dynOp.TextLength)
	assert.Equal(t, midend_dto.ExprFormatEscapedString, dynOp.Format)
}
