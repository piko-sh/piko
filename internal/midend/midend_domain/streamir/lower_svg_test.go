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

func testSVGCatalogue() *midend_dto.SVGCatalogueSnapshot {
	return &midend_dto.SVGCatalogueSnapshot{
		Assets: map[string]midend_dto.SVGAssetEntry{
			"@/lib/icons/star.svg": {
				AssetID:      "example.com/app/lib/icons/star.svg",
				EscapedID:    "example.com/app/lib/icons/star.svg",
				Digest:       "sha256:abc",
				OpenTagAttrs: `viewBox="0 0 24 24" fill="none"`,
				SymbolMarkup: `<symbol id="example.com/app/lib/icons/star.svg" viewBox="0 0 24 24"><path d="M1 1"/></symbol>`,
				ViewBox:      "0 0 24 24",
				Valid:        true,
			},
			"@/lib/icons/broken.svg": {
				AssetID: "example.com/app/lib/icons/broken.svg",
				Valid:   false,
			},
			"@/lib/icons/classed.svg": {
				AssetID:      "example.com/app/lib/icons/classed.svg",
				EscapedID:    "example.com/app/lib/icons/classed.svg",
				OpenTagAttrs: `class="root-icon" viewBox="0 0 16 16"`,
				SymbolMarkup: `<symbol id="example.com/app/lib/icons/classed.svg"></symbol>`,
				Valid:        true,
			},
		},
		DynamicDirectories: map[string]midend_dto.SVGDynamicDirectoryEntry{
			"@/lib/icons/": {
				DirectoryPrefix: "@/lib/icons/",
				HelperName:      "LookupSVG_lib_icons_deadbeef",
				Entries: []midend_dto.SVGAssetEntry{
					{AssetID: "example.com/app/lib/icons/star.svg", Valid: true},
				},
			},
		},
	}
}

func TestLower_StaticPikoSVGInlinesAndDeduplicatesSymbols(t *testing.T) {
	t.Parallel()

	first := ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{
		{Name: "src", Value: "@/lib/icons/star.svg"},
		{Name: "class", Value: "icon icon-sm"},
		{Name: "fill", Value: "currentColor"},
	}, nil)
	second := ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{
		{Name: "src", Value: "@/lib/icons/star.svg"},
		{Name: "aria-hidden", Value: "true"},
	}, nil)

	remarks := midend_dto.NewRemarkSink(true, 32)
	program := mustLowerVerified(t, streamir.LowerInput{
		Template:     &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{first, second}},
		SVGCatalogue: testSVGCatalogue(),
		Remarks:      remarks,
	})

	assert.True(t, program.IsPureStream(), "inlined static SVGs must not require an arena or tree hole")
	assert.True(t, program.HasCapability(midend_dto.CapUsesSVGSprite))
	assert.Equal(t, 0, program.HoleCount)

	require.Len(t, program.StaticSVGSymbols, 1, "duplicate SVG symbol registrations must deduplicate")
	assert.Equal(t, "example.com/app/lib/icons/star.svg", program.StaticSVGSymbols[0].AssetID)

	require.Len(t, program.Ops, 2, "OpRegisterSVGSymbols followed by one coalesced OpLiteral")
	assert.Equal(t, midend_dto.OpRegisterSVGSymbols, program.Ops[0].Kind)
	assert.Equal(t, midend_dto.OpLiteral, program.Ops[1].Kind)

	want := `<svg class="icon icon-sm" viewBox="0 0 24 24" fill="currentColor"><use href="#example.com/app/lib/icons/star.svg"></use></svg>` +
		`<svg viewBox="0 0 24 24" fill="none" aria-hidden="true"><use href="#example.com/app/lib/icons/star.svg"></use></svg>`
	assert.Equal(t, want, program.LiteralText(program.Ops[1]))
	assert.Equal(t, 2, remarks.Count())
}

func TestLower_StaticPikoSVGWithDynamicAttrsSplitsOpenTag(t *testing.T) {
	t.Parallel()

	svgNode := ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{
		{Name: "src", Value: "@/lib/icons/star.svg"},
	}, nil)
	svgNode.SetDynamicAttributes([]ast_domain.DynamicAttribute{
		{Name: "fill", Expression: typedIdent("colour", "string")},
		{Name: "aria-label", Expression: typedIdent("label", "string")},
	})
	svgNode.SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{
		Type:       ast_domain.DirectiveClass,
		Expression: typedIdent("extraClass", "string"),
	})

	program := mustLowerVerified(t, streamir.LowerInput{
		Template:     &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{svgNode}},
		SVGCatalogue: testSVGCatalogue(),
	})

	assert.True(t, program.IsPureStream())
	assert.True(t, program.HasCapability(midend_dto.CapUsesSVGSprite))
	assert.Contains(t, program.StaticText, ` viewBox="0 0 24 24"`)
	assert.NotContains(t, program.StaticText, `fill="none"`, "dynamic fill overrides root fill")
	assert.Contains(t, program.StaticText, `><use href="#example.com/app/lib/icons/star.svg"></use></svg>`)

	classedNode := ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{
		{Name: "src", Value: "@/lib/icons/classed.svg"},
	}, nil)
	classedNode.SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{
		Type:       ast_domain.DirectiveClass,
		Expression: typedIdent("extraClass", "string"),
	})

	fallbackProgram := mustLowerVerified(t, streamir.LowerInput{
		Template:     &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{classedNode}},
		SVGCatalogue: testSVGCatalogue(),
	})
	assert.Equal(t, 1, fallbackProgram.HoleCount)
	assert.True(t, fallbackProgram.HasCapability(midend_dto.CapNeedsArena))
}

func TestLower_DynamicPikoSVGAndFallbacks(t *testing.T) {
	t.Parallel()

	t.Run("template literal prefix lowers to OpDynamicSVGCall", func(t *testing.T) {
		t.Parallel()
		svgNode := ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{
			{Name: "class", Value: "w-4 h-4"},
		}, nil)
		svgNode.SetDynamicAttributes([]ast_domain.DynamicAttribute{
			{
				Name: "src",
				Expression: &ast_domain.TemplateLiteral{
					Parts: []ast_domain.TemplateLiteralPart{
						{IsLiteral: true, Literal: "@/lib/icons/"},
						{IsLiteral: false, Expression: typedIdent("iconName", "string")},
						{IsLiteral: true, Literal: ".svg"},
					},
				},
			},
		})

		remarks := midend_dto.NewRemarkSink(true, 16)
		program := mustLowerVerified(t, streamir.LowerInput{
			Template:     &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{svgNode}},
			SVGCatalogue: testSVGCatalogue(),
			Remarks:      remarks,
		})

		assert.True(t, program.HasCapability(midend_dto.CapUsesSVGSprite))
		assert.False(t, program.HasCapability(midend_dto.CapNeedsArena), "OpDynamicSVGCall must not require a RenderArena")
		assert.True(t, program.IsPureStream())
		require.Len(t, program.DynamicSVGRefs, 1)
		ref := program.DynamicSVGRefs[0]
		assert.Equal(t, "@/lib/icons/", ref.DirectoryPrefix)
		assert.Equal(t, "LookupSVG_lib_icons_deadbeef", ref.HelperName)
		assert.Same(t, svgNode, ref.FallbackNode)
		assert.Equal(t, ` class="w-4 h-4"`, ref.ExtraClassAttr)
		assert.Empty(t, ref.ExtraStaticAttrs)
		assert.False(t, ref.HasDynamicAttrs)
		require.Len(t, program.Ops, 1)
		assert.Equal(t, midend_dto.OpDynamicSVGCall, program.Ops[0].Kind)
		assert.Equal(t, 1, remarks.Count())
	})

	t.Run("binary concat subdirectory prefix matches parent catalogue dir", func(t *testing.T) {
		t.Parallel()
		svgNode := ast_domain.NewElementNode(ast_domain.TagPikoSVG, nil, nil)
		svgNode.SetDynamicAttributes([]ast_domain.DynamicAttribute{
			{
				Name: "src",
				Expression: &ast_domain.BinaryExpression{
					Operator: "+",
					Left:     &ast_domain.StringLiteral{Value: "@/lib/icons/solid/"},
					Right:    typedIdent("name", "string"),
				},
			},
		})

		program := mustLowerVerified(t, streamir.LowerInput{
			Template:     &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{svgNode}},
			SVGCatalogue: testSVGCatalogue(),
		})
		require.Len(t, program.DynamicSVGRefs, 1)
		assert.Equal(t, "LookupSVG_lib_icons_deadbeef", program.DynamicSVGRefs[0].HelperName)
	})

	t.Run("missing invalid uncatalogued and disabled catalogue fall back with remarks", func(t *testing.T) {
		t.Parallel()
		missing := ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{{Name: "src", Value: "@/lib/icons/nope.svg"}}, nil)
		broken := ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{{Name: "src", Value: "@/lib/icons/broken.svg"}}, nil)
		noSrc := ast_domain.NewElementNode(ast_domain.TagPikoSVG, nil, nil)
		uncataloguedDyn := ast_domain.NewElementNode(ast_domain.TagPikoSVG, nil, nil)
		uncataloguedDyn.SetDynamicAttributes([]ast_domain.DynamicAttribute{
			{Name: "src", Expression: typedIdent("arbitraryPath", "string")},
		})

		remarks := midend_dto.NewRemarkSink(true, 16)
		program := mustLowerVerified(t, streamir.LowerInput{
			Template:     &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{missing, broken, noSrc, uncataloguedDyn}},
			SVGCatalogue: testSVGCatalogue(),
			Remarks:      remarks,
		})
		assert.Equal(t, 4, program.HoleCount)
		assert.True(t, program.HasCapability(midend_dto.CapNeedsArena))
		assert.True(t, program.HasCapability(midend_dto.CapUsesSVGSprite))
		assert.Equal(t, 4, remarks.Count())

		valid := ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{{Name: "src", Value: "@/lib/icons/star.svg"}}, nil)
		disabledProgram := mustLowerVerified(t, streamir.LowerInput{
			Template:     &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{valid}},
			SVGCatalogue: nil,
		})
		assert.Equal(t, 1, disabledProgram.HoleCount)
		assert.Empty(t, disabledProgram.StaticSVGSymbols)
	})

	t.Run("constant string literal dynamic src and normalised paths inline cleanly", func(t *testing.T) {
		t.Parallel()
		constDyn := ast_domain.NewElementNode(ast_domain.TagPikoSVG, nil, nil)
		constDyn.SetDynamicAttributes([]ast_domain.DynamicAttribute{
			{Name: "src", Expression: &ast_domain.StringLiteral{Value: "@/lib/icons/star.svg"}},
		})

		constDynWithAttr := ast_domain.NewElementNode(ast_domain.TagPikoSVG, nil, nil)
		constDynWithAttr.SetDynamicAttributes([]ast_domain.DynamicAttribute{
			{Name: "src", Expression: &ast_domain.StringLiteral{Value: "@/lib/icons/star.svg"}},
			{Name: "aria-label", Expression: typedIdent("title", "string")},
		})

		normalisedStatic := ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{
			{Name: "src", Value: "@/lib/./icons/star.svg"},
		}, nil)

		unknownPrefixDyn := ast_domain.NewElementNode(ast_domain.TagPikoSVG, nil, nil)
		unknownPrefixDyn.SetDynamicAttributes([]ast_domain.DynamicAttribute{
			{
				Name: "src",
				Expression: &ast_domain.BinaryExpression{
					Operator: "+",
					Left:     &ast_domain.StringLiteral{Value: "other/icons/"},
					Right:    typedIdent("name", "string"),
				},
			},
		})

		program := mustLowerVerified(t, streamir.LowerInput{
			Template:     &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{constDyn, constDynWithAttr, normalisedStatic, unknownPrefixDyn}},
			SVGCatalogue: testSVGCatalogue(),
		})
		require.Len(t, program.StaticSVGSymbols, 1)
		assert.Equal(t, 1, program.HoleCount, "only unknownPrefixDyn falls back")
		assert.Contains(t, program.StaticText, `aria-label="`)
	})

	t.Run("variable src uses LookupSVG_project with dynamic p-key and non-conflicting attrs without CapNeedsArena", func(t *testing.T) {
		t.Parallel()
		projectCatalogue := testSVGCatalogue()
		projectCatalogue.DynamicDirectories[midend_dto.SVGProjectDirectoryPrefix] = midend_dto.SVGDynamicDirectoryEntry{
			DirectoryPrefix: midend_dto.SVGProjectDirectoryPrefix,
			HelperName:      midend_dto.SVGProjectHelperName,
			Entries: []midend_dto.SVGAssetEntry{
				{
					AssetID:      "example.com/app/lib/icons/star.svg",
					RelativePath: "lib/icons/star.svg",
					OpenTagAttrs: `viewBox="0 0 24 24" fill="currentColor"`,
					Valid:        true,
				},
			},
		}

		svgNode := ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{
			{Name: "class", Value: "star-icon"},
			{Name: "aria-hidden", Value: "true"},
		}, nil)
		svgNode.Key = &ast_domain.TemplateLiteral{
			Parts: []ast_domain.TemplateLiteralPart{
				{IsLiteral: true, Literal: "r.0."},
				{IsLiteral: false, Expression: typedIdent("i", "int")},
			},
		}
		svgNode.SetDynamicAttributes([]ast_domain.DynamicAttribute{
			{Name: "src", Expression: typedIdent("src", "string")},
			{Name: "aria-label", Expression: typedIdent("label", "string")},
			{Name: "hidden", Expression: typedIdent("isHidden", "bool")},
		})

		program := mustLowerVerified(t, streamir.LowerInput{
			Template:     &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{svgNode}},
			SVGCatalogue: projectCatalogue,
		})

		assert.True(t, program.IsPureStream(), "variable :src with dynamic p-key must stay arena-free")
		assert.False(t, program.HasCapability(midend_dto.CapNeedsArena))
		assert.True(t, program.HasCapability(midend_dto.CapUsesSVGSprite))
		assert.Equal(t, 0, program.HoleCount)

		require.Len(t, program.DynamicSVGRefs, 1)
		ref := program.DynamicSVGRefs[0]
		assert.Equal(t, midend_dto.SVGProjectDirectoryPrefix, ref.DirectoryPrefix)
		assert.Equal(t, midend_dto.SVGProjectHelperName, ref.HelperName)
		assert.Equal(t, ` class="star-icon"`, ref.ExtraClassAttr)
		assert.Equal(t, ` aria-hidden="true"`, ref.ExtraStaticAttrs)
		assert.True(t, ref.HasDynamicAttrs)
		require.Len(t, ref.StaticAttrs, 2)
		require.Len(t, ref.DynamicAttrs, 3)

		assert.True(t, ref.DynamicAttrs[0].IsBool)
		assert.Equal(t, "hidden", ref.DynamicAttrs[0].Name)
		assert.False(t, ref.DynamicAttrs[1].IsBool)
		assert.Equal(t, "p-key", ref.DynamicAttrs[1].Name)
		assert.False(t, ref.DynamicAttrs[2].IsBool)
		assert.Equal(t, "aria-label", ref.DynamicAttrs[2].Name)
	})

	t.Run("conflicting dynamic attr or dynamic class on variable src falls back to OpTreeHole", func(t *testing.T) {
		t.Parallel()
		projectCatalogue := testSVGCatalogue()
		projectCatalogue.DynamicDirectories[midend_dto.SVGProjectDirectoryPrefix] = midend_dto.SVGDynamicDirectoryEntry{
			DirectoryPrefix: midend_dto.SVGProjectDirectoryPrefix,
			HelperName:      midend_dto.SVGProjectHelperName,
			Entries: []midend_dto.SVGAssetEntry{
				{
					AssetID:      "example.com/app/lib/icons/star.svg",
					RelativePath: "lib/icons/star.svg",
					OpenTagAttrs: `viewBox="0 0 24 24" fill="currentColor"`,
					Valid:        true,
				},
			},
		}

		conflictNode := ast_domain.NewElementNode(ast_domain.TagPikoSVG, nil, nil)
		conflictNode.SetDynamicAttributes([]ast_domain.DynamicAttribute{
			{Name: "src", Expression: typedIdent("src", "string")},
			{Name: "fill", Expression: typedIdent("colour", "string")},
		})

		dynClassNode := ast_domain.NewElementNode(ast_domain.TagPikoSVG, nil, nil)
		dynClassNode.SetDynamicAttributes([]ast_domain.DynamicAttribute{
			{Name: "src", Expression: typedIdent("src", "string")},
		})
		dynClassNode.SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{
			Type:       ast_domain.DirectiveClass,
			Expression: typedIdent("cls", "string"),
		})

		program := mustLowerVerified(t, streamir.LowerInput{
			Template:     &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{conflictNode, dynClassNode}},
			SVGCatalogue: projectCatalogue,
		})
		assert.Equal(t, 2, program.HoleCount)
		assert.True(t, program.HasCapability(midend_dto.CapNeedsArena))
		assert.Empty(t, program.DynamicSVGRefs)
	})

	t.Run("untyped or non-string dynamic :src fails closed to OpTreeHole", func(t *testing.T) {
		t.Parallel()
		projectCatalogue := testSVGCatalogue()
		projectCatalogue.DynamicDirectories[midend_dto.SVGProjectDirectoryPrefix] = midend_dto.SVGDynamicDirectoryEntry{
			DirectoryPrefix: midend_dto.SVGProjectDirectoryPrefix,
			HelperName:      midend_dto.SVGProjectHelperName,
			Entries: []midend_dto.SVGAssetEntry{
				{
					AssetID:      "example.com/app/lib/icons/star.svg",
					RelativePath: "lib/icons/star.svg",
					OpenTagAttrs: `viewBox="0 0 24 24"`,
					Valid:        true,
				},
			},
		}

		untypedSrc := ast_domain.NewElementNode(ast_domain.TagPikoSVG, nil, nil)
		untypedSrc.SetDynamicAttributes([]ast_domain.DynamicAttribute{
			{Name: "src", Expression: &ast_domain.Identifier{Name: "unknownSrc"}},
		})

		intSrc := ast_domain.NewElementNode(ast_domain.TagPikoSVG, nil, nil)
		intSrc.SetDynamicAttributes([]ast_domain.DynamicAttribute{
			{Name: "src", Expression: typedIdent("iconID", "int")},
		})

		remarks := midend_dto.NewRemarkSink(true, 16)
		program := mustLowerVerified(t, streamir.LowerInput{
			Template:     &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{untypedSrc, intSrc}},
			SVGCatalogue: projectCatalogue,
			Remarks:      remarks,
		})
		assert.Equal(t, 2, program.HoleCount)
		assert.Empty(t, program.DynamicSVGRefs)
		assert.True(t, program.HasCapability(midend_dto.CapNeedsArena))
		for _, remark := range remarks.Remarks() {
			assert.Equal(t, "svg-dynamic-non-string-src", remark.Code)
		}
	})
}
