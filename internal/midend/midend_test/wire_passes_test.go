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

package midend_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/midend/midend_dto"
)

func TestElideHydrationKeys_KeepsKeysTheClientRuntimeNeeds(t *testing.T) {
	t.Parallel()

	t.Run("static web page without client runtime elides 100 percent of keys", func(t *testing.T) {
		t.Parallel()
		child := keyedElement("p", "r.0:0", nil)
		input := keyedElement("input", "r.0:1", nil)
		root := keyedElement("div", "r.0", []*ast_domain.TemplateNode{child, input})

		policy := midend_dto.DefaultPolicy()
		policy.ElideHydrationKeys = midend_dto.AllKinds
		policy.VerifyAfterPasses = true

		result, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
			Template:            &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{root}},
			MainComponent:       &annotator_dto.VirtualComponent{HashedName: "pages_static_1111", IsPage: true},
			Policy:              policy,
			Kind:                midend_dto.ComponentPage,
			ClientRuntimeActive: false,
		})
		require.NoError(t, err)
		report := passReport(t, result, midend_dto.PassElideHydrationKeys)
		assert.Equal(t, 3, report.Rewrites)
		assert.Equal(t, 0, report.Refused)
		for _, node := range collectAllElements(result.Tree.Template) {
			_, hasKey := node.GetAttribute("p-key")
			assert.False(t, hasKey, "static page must elide p-key on <%s>", node.TagName)
		}
	})

	t.Run("interactive web page keeps only the keys the client runtime needs", func(t *testing.T) {
		t.Parallel()

		plainPara := keyedElement("p", "r.0:0", nil)

		statefulInput := keyedElement("input", "r.0:1", nil)
		statefulDetails := keyedElement("details", "r.0:2", nil)
		stableInput := keyedElement("input", "r.0:3", nil)
		stableInput.Attributes = []ast_domain.HTMLAttribute{{Name: "id", Value: "email-input"}}
		editableDiv := keyedElement("div", "r.0:4", nil)
		editableDiv.Attributes = []ast_domain.HTMLAttribute{{Name: "contenteditable", Value: "true"}}
		focusableSpan := keyedElement("span", "r.0:5", nil)
		focusableSpan.Attributes = []ast_domain.HTMLAttribute{{Name: "tabindex", Value: "0"}}

		refSpan := keyedElement("span", "r.0:6", nil)
		refSpan.SetDirective(ast_domain.DirectiveRef, &ast_domain.Directive{Type: ast_domain.DirectiveRef, RawExpression: "badge"})
		linkNode := keyedElement(ast_domain.TagPikoA, "r.0:7", nil)

		customChild := keyedElement("span", "r.0:8:0", nil)
		customElem := keyedElement("my-widget", "r.0:8", []*ast_domain.TemplateNode{customChild})

		posLoopItem := keyedElement("li", "r.0:9:0", nil)
		posLoopItem.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
			Type: ast_domain.DirectiveFor,
			Expression: &ast_domain.ForInExpression{
				ItemVariable: &ast_domain.Identifier{Name: "item"},
				Collection: &ast_domain.Identifier{
					Name:          "items",
					GoAnnotations: &ast_domain.GoGeneratorAnnotation{CollectionKind: ast_domain.CollectionPositional},
				},
			},
		})
		posList := keyedElement("ul", "r.0:9", []*ast_domain.TemplateNode{posLoopItem})

		mapLoopItem := keyedElement("li", "r.0:10:0", nil)
		mapLoopItem.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
			Type: ast_domain.DirectiveFor,
			Expression: &ast_domain.ForInExpression{
				ItemVariable: &ast_domain.Identifier{Name: "val"},
				Collection: &ast_domain.Identifier{
					Name:          "lookup",
					GoAnnotations: &ast_domain.GoGeneratorAnnotation{CollectionKind: ast_domain.CollectionMap},
				},
			},
		})
		mapList := keyedElement("ul", "r.0:10", []*ast_domain.TemplateNode{mapLoopItem})

		condBanner := keyedElement("div", "r.0:11:0", nil)
		condBanner.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
			Type:       ast_domain.DirectiveIf,
			Expression: &ast_domain.BooleanLiteral{Value: true},
		})
		survivingSibling := keyedElement("article", "r.0:11:1", nil)
		mobileContainer := keyedElement("section", "r.0:11", []*ast_domain.TemplateNode{condBanner, survivingSibling})

		explicitKey := keyedElement("div", "r.0:12", nil)
		explicitKey.SetDirective(ast_domain.DirectiveKey, &ast_domain.Directive{
			Type:       ast_domain.DirectiveKey,
			Expression: &ast_domain.StringLiteral{Value: "card-42"},
		})

		root := keyedElement("main", "r.0", []*ast_domain.TemplateNode{
			plainPara,
			statefulInput,
			statefulDetails,
			stableInput,
			editableDiv,
			focusableSpan,
			refSpan,
			linkNode,
			customElem,
			posList,
			mapList,
			mobileContainer,
			explicitKey,
		})

		policy := midend_dto.DefaultPolicy()
		policy.ElideHydrationKeys = midend_dto.AllKinds
		policy.VerifyAfterPasses = true

		result, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
			Template:            &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{root}},
			MainComponent:       &annotator_dto.VirtualComponent{HashedName: "pages_app_2222", IsPage: true},
			Policy:              policy,
			Kind:                midend_dto.ComponentPage,
			ClientRuntimeActive: true,
		})
		require.NoError(t, err)

		outRoot := result.Tree.Template.RootNodes[0]
		assertHasKey(t, outRoot, true, "root must keep p-key")
		assertHasKey(t, outRoot.Children[0], false, "plain static <p> should elide p-key")
		assertHasKey(t, outRoot.Children[1], true, "<input> without id must keep p-key")
		assertHasKey(t, outRoot.Children[2], true, "<details> without id must keep p-key")
		assertHasKey(t, outRoot.Children[3], false, "<input id=...> can elide p-key")
		assertHasKey(t, outRoot.Children[4], true, "[contenteditable] must keep p-key")
		assertHasKey(t, outRoot.Children[5], true, "[tabindex] must keep p-key")
		assertHasKey(t, outRoot.Children[6], true, "p-ref must keep p-key")
		assertHasKey(t, outRoot.Children[7], true, "<piko:a> must keep p-key")
		assertHasKey(t, outRoot.Children[8], true, "custom element must keep p-key")
		assertHasKey(t, outRoot.Children[8].Children[0], true, "custom element direct child must keep p-key")
		assertHasKey(t, outRoot.Children[9].Children[0], false, "lone CollectionPositional p-for can elide p-key")
		assertHasKey(t, outRoot.Children[10].Children[0], true, "CollectionMap p-for must keep p-key")
		assertHasKey(t, outRoot.Children[11].Children[0], true, "p-if must keep p-key")
		assertHasKey(t, outRoot.Children[11].Children[1], true, "sibling of p-if must keep p-key")
		assertHasKey(t, outRoot.Children[12], true, "explicit author p-key must keep p-key")
	})
}

func TestShortenAndElideScopes_KeepClientScopes(t *testing.T) {
	t.Parallel()

	pageComp := &annotator_dto.VirtualComponent{
		HashedName: "pages_home_1111",
		IsPage:     true,
		Source:     &annotator_dto.ParsedComponent{SourcePath: "pages/home.pk"},
	}
	partialComp := &annotator_dto.VirtualComponent{
		HashedName:  "partials_card_2222",
		PartialName: "card",
		PartialSrc:  "/_piko/partial/card",
		IsPublic:    true,
		Source:      &annotator_dto.ParsedComponent{SourcePath: "partials/card.pk"},
	}
	table := annotator_dto.BuildScopeTable([]*annotator_dto.VirtualComponent{pageComp, partialComp})
	pageShort := table.TokenFor(pageComp.HashedName)
	partialShort := table.TokenFor(partialComp.HashedName)
	require.NotEmpty(t, pageShort)
	require.NotEmpty(t, partialShort)

	components := map[string]*annotator_dto.VirtualComponent{
		pageComp.HashedName:    pageComp,
		partialComp.HashedName: partialComp,
	}

	pageAlias := pageComp.HashedName
	partialAlias := partialComp.HashedName

	unstyledChild := ast_domain.NewElementNode("span", nil, nil)
	unstyledChild.GoAnnotations = &ast_domain.GoGeneratorAnnotation{OriginalPackageAlias: &partialAlias}

	partialRoot := ast_domain.NewElementNode("section", nil, []*ast_domain.TemplateNode{unstyledChild})
	partialRoot.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
		OriginalPackageAlias: &partialAlias,
		PartialInfo: &ast_domain.PartialInvocationInfo{
			PartialPackageName: partialComp.HashedName,
			InvocationKey:      "card_1",
		},
	}

	plainChild := ast_domain.NewElementNode("p", nil, nil)
	plainChild.GoAnnotations = &ast_domain.GoGeneratorAnnotation{OriginalPackageAlias: &pageAlias}

	refChild := ast_domain.NewElementNode("button", nil, nil)
	refChild.GoAnnotations = &ast_domain.GoGeneratorAnnotation{OriginalPackageAlias: &pageAlias}
	refChild.SetDirective(ast_domain.DirectiveRef, &ast_domain.Directive{Type: ast_domain.DirectiveRef, RawExpression: "cta"})

	root := ast_domain.NewElementNode("div", nil, []*ast_domain.TemplateNode{plainChild, refChild, partialRoot})
	root.GoAnnotations = &ast_domain.GoGeneratorAnnotation{OriginalPackageAlias: &pageAlias}

	policy := midend_dto.DefaultPolicy()
	policy.ElideScopeAttributes = midend_dto.AllKinds
	policy.ShortenScopes = midend_dto.AllKinds
	policy.VerifyAfterPasses = true

	result, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
		Template:            &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{root}},
		MainComponent:       pageComp,
		Components:          components,
		ScopeTable:          table,
		ScopedCSS:           annotator_dto.NewScopedCSSSummary(nil),
		Policy:              policy,
		Kind:                midend_dto.ComponentPage,
		ClientRuntimeActive: true,
	})
	require.NoError(t, err)
	assert.True(t, passReport(t, result, midend_dto.PassShortenScopes).Ran)

	outRoot := result.Tree.Template.RootNodes[0]
	rootScope, hasRootScope := outRoot.GetAttribute("partial")
	require.True(t, hasRootScope, "#app direct child retains scope")
	assert.Equal(t, pageShort, rootScope)

	_, hasPlainScope := outRoot.Children[0].GetAttribute("partial")
	assert.False(t, hasPlainScope, "unstyled plain child elides partial=")

	refScope, hasRefScope := outRoot.Children[1].GetAttribute("partial")
	require.True(t, hasRefScope, "p-ref retains scope")
	assert.Equal(t, pageShort, refScope)

	partialRootScope, hasPartialRootScope := outRoot.Children[2].GetAttribute("partial")
	require.True(t, hasPartialRootScope, "partial root retains self scope")
	assert.Equal(t, partialShort, partialRootScope)

	multiTokenChild := ast_domain.NewElementNode("span", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: partialComp.HashedName + " " + pageComp.HashedName},
	}, nil)
	multiTokenPartialRoot := ast_domain.NewElementNode("section", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: partialComp.HashedName + " " + pageComp.HashedName},
		{Name: "partial_name", Value: "card"},
	}, []*ast_domain.TemplateNode{multiTokenChild})
	multiTokenRoot := ast_domain.NewElementNode("div", nil, []*ast_domain.TemplateNode{multiTokenPartialRoot})
	multiTokenRoot.GoAnnotations = &ast_domain.GoGeneratorAnnotation{OriginalPackageAlias: &pageAlias}

	longPolicy := policy
	longPolicy.DisabledPasses = midend_dto.NewDisabledPasses(midend_dto.PassShortenScopes)
	longResult, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
		Template:            &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{multiTokenRoot}},
		MainComponent:       pageComp,
		Components:          components,
		ScopeTable:          table,
		ScopedCSS:           annotator_dto.NewScopedCSSSummary([]string{pageComp.HashedName}),
		Policy:              longPolicy,
		Kind:                midend_dto.ComponentPage,
		ClientRuntimeActive: true,
	})
	require.NoError(t, err)
	assert.False(t, passReport(t, longResult, midend_dto.PassShortenScopes).Ran)
	longRoot := longResult.Tree.Template.RootNodes[0]
	longPartialScope, _ := longRoot.Children[0].GetAttribute("partial")
	assert.Equal(t, partialComp.HashedName+" "+pageComp.HashedName, longPartialScope)
	anchorScope, hasAnchor := longRoot.Children[0].Children[0].GetAttribute("partial")
	require.True(t, hasAnchor, "styled parent scope anchored on first non-slot child")
	assert.Equal(t, pageComp.HashedName, anchorScope)
}

func TestPruneTreeOffline_PreservesPartialScope(t *testing.T) {
	t.Parallel()

	button := ast_domain.NewElementNode("a", []ast_domain.HTMLAttribute{
		{Name: "href", Value: "https://example.com"},
		{Name: "p-modal:open", Value: "confirm"},
		{Name: "pk-no-refresh", Value: ""},
	}, []*ast_domain.TemplateNode{ast_domain.NewTextNode("Read more")})
	button.SetDirective(ast_domain.DirectiveRef, &ast_domain.Directive{Type: ast_domain.DirectiveRef, RawExpression: "cta"})
	button.SetOnEvents(map[string][]ast_domain.Directive{
		"click": {{Type: ast_domain.DirectiveOn, RawExpression: "handleClick()"}},
	})
	root := ast_domain.NewElementNode("div", nil, []*ast_domain.TemplateNode{button})

	policy := midend_dto.DefaultPolicy()
	policy.PruneTreeOffline = midend_dto.KindsOf(midend_dto.ComponentEmail, midend_dto.ComponentPDF)
	policy.VerifyAfterPasses = true

	result, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
		Template:      &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{root}},
		MainComponent: &annotator_dto.VirtualComponent{HashedName: "emails_welcome_3333", IsEmail: true},
		Policy:        policy,
		Kind:          midend_dto.ComponentEmail,
	})
	require.NoError(t, err)

	outRoot := result.Tree.Template.RootNodes[0]
	rootPartial, hasPartial := outRoot.GetAttribute("partial")
	require.True(t, hasPartial, "prune-tree-offline must preserve partial= for Premailer/Layouter CSS")
	assert.Equal(t, "emails_welcome_3333", rootPartial)

	outButton := outRoot.Children[0]
	buttonPartial, hasButtonPartial := outButton.GetAttribute("partial")
	require.True(t, hasButtonPartial)
	assert.Equal(t, "emails_welcome_3333", buttonPartial)
	_, hasHref := outButton.GetAttribute("href")
	assert.True(t, hasHref)
	_, hasModal := outButton.GetAttribute("p-modal:open")
	assert.False(t, hasModal, "client-only p-modal:* must be stripped offline")
	_, hasNoRefresh := outButton.GetAttribute("pk-no-refresh")
	assert.False(t, hasNoRefresh, "client-only pk-no-refresh must be stripped offline")
	_, hasRef := outButton.GetAttribute("p-ref")
	assert.False(t, hasRef, "client-only p-ref must be stripped offline")
	assert.Empty(t, outButton.OnEvents())
	assert.Nil(t, outButton.GetDirective(ast_domain.DirectiveRef))
}

func TestStreamIR_PartialPurityPropagatesAndClearsCapBodyCanFail(t *testing.T) {
	t.Parallel()

	purePartial := &annotator_dto.VirtualComponent{
		HashedName:  "partials_badge_4444",
		PartialName: "badge",
		RenderPurity: annotator_dto.RenderPurityFacts{
			IsDefaultRender:  false,
			ReturnsEmptyMeta: true,
			ReturnsNilError:  true,
		},
	}
	pageComp := &annotator_dto.VirtualComponent{HashedName: "pages_pure_5555", IsPage: true}

	partialNode := ast_domain.NewElementNode("span", nil, []*ast_domain.TemplateNode{ast_domain.NewTextNode("ok")})
	partialNode.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
		Type:       ast_domain.DirectiveIf,
		Expression: &ast_domain.BooleanLiteral{Value: true},
	})
	partialNode.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
		PartialInfo: &ast_domain.PartialInvocationInfo{
			PartialPackageName: purePartial.HashedName,
			InvocationKey:      "badge_1",
		},
	}

	policy := midend_dto.DefaultPolicy()
	policy.Targets = policy.Targets.With(midend_dto.TargetHTML, midend_dto.KindsOf(midend_dto.ComponentPage))
	policy.VerifyAfterPasses = true

	result, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
		Template:      &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{partialNode}},
		MainComponent: pageComp,
		Components: map[string]*annotator_dto.VirtualComponent{
			pageComp.HashedName:    pageComp,
			purePartial.HashedName: purePartial,
		},
		Invocations: []*annotator_dto.PartialInvocation{{
			PartialHashedName: purePartial.HashedName,
			InvocationKey:     "badge_1",
		}},
		Policy:              policy,
		Kind:                midend_dto.ComponentPage,
		ClientRuntimeActive: true,
	})
	require.NoError(t, err)
	require.NotNil(t, result.Stream)
	require.Len(t, result.Stream.PartialCalls, 1)
	assert.True(t, result.Stream.PartialCalls[0].ReturnsEmptyMeta)
	assert.True(t, result.Stream.PartialCalls[0].ReturnsNilError)
	assert.False(t, result.Stream.HasCapability(midend_dto.CapBodyCanFail),
		"nil-error partial inside p-if must keep CapBodyCanFail clear")
}

func TestElideScopeAttributes_SelectorReachability(t *testing.T) {
	t.Parallel()

	t.Run("selective stylesheet keeps targeted elements and elides untargeted ones", func(t *testing.T) {
		t.Parallel()

		pageComp := &annotator_dto.VirtualComponent{
			HashedName: "pages_showcase_1111",
			IsPage:     true,
			Source:     &annotator_dto.ParsedComponent{SourcePath: "pages/showcase.pk"},
		}
		table := annotator_dto.BuildScopeTable([]*annotator_dto.VirtualComponent{pageComp})
		shortScope := table.TokenFor(pageComp.HashedName)

		heroHeading := ast_domain.NewElementNode("h1", nil, []*ast_domain.TemplateNode{ast_domain.NewTextNode("Title")})
		pillSpan := ast_domain.NewElementNode("span", []ast_domain.HTMLAttribute{{Name: "class", Value: "pill"}}, nil)
		activePillSpan := ast_domain.NewElementNode("span", []ast_domain.HTMLAttribute{{Name: "class", Value: "pill active"}}, nil)
		highlightArticle := ast_domain.NewElementNode("article", []ast_domain.HTMLAttribute{{Name: "data-highlight", Value: "true"}}, nil)
		plainDiv := ast_domain.NewElementNode("div", nil, nil)
		plainPara := ast_domain.NewElementNode("p", nil, nil)
		priceSpan := ast_domain.NewElementNode("span", []ast_domain.HTMLAttribute{{Name: "class", Value: "sc-price"}}, nil)

		heroSection := ast_domain.NewElementNode("section", []ast_domain.HTMLAttribute{{Name: "class", Value: "showcase-hero"}}, []*ast_domain.TemplateNode{
			heroHeading,
			pillSpan,
			activePillSpan,
			highlightArticle,
			plainDiv,
			plainPara,
			priceSpan,
		})
		root := ast_domain.NewElementNode("main", nil, []*ast_domain.TemplateNode{heroSection})

		scopedCSS := annotator_dto.NewScopedCSSSummaryWithFilters(
			[]string{pageComp.HashedName},
			[]annotator_dto.ScopeSelectorFilter{{
				ScopeID:   pageComp.HashedName,
				Tags:      []string{"h1"},
				Classes:   []string{"active", "pill", "showcase-hero"},
				AttrNames: []string{"data-highlight"},
			}},
		)

		policy := midend_dto.DefaultPolicy()
		policy.ElideScopeAttributes = midend_dto.AllKinds
		policy.ShortenScopes = midend_dto.AllKinds
		policy.CollectRemarks = true
		policy.VerifyAfterPasses = true

		result, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
			Template:            &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{root}},
			MainComponent:       pageComp,
			Components:          map[string]*annotator_dto.VirtualComponent{pageComp.HashedName: pageComp},
			ScopeTable:          table,
			ScopedCSS:           scopedCSS,
			Policy:              policy,
			Kind:                midend_dto.ComponentPage,
			ClientRuntimeActive: false,
		})
		require.NoError(t, err)

		outRoot := result.Tree.Template.RootNodes[0]
		assertPartialAttr(t, outRoot, "", false, "untargeted <main> without client runtime should elide partial=")

		outSection := outRoot.Children[0]
		assertPartialAttr(t, outSection, shortScope, true, "<section class=showcase-hero> must keep partial=")
		assertPartialAttr(t, outSection.Children[0], shortScope, true, "<h1> must keep partial=")
		assertPartialAttr(t, outSection.Children[1], shortScope, true, "<span class=pill> must keep partial=")
		assertPartialAttr(t, outSection.Children[2], shortScope, true, "<span class='pill active'> must keep partial=")
		assertPartialAttr(t, outSection.Children[3], shortScope, true, "<article data-highlight=true> must keep partial=")
		assertPartialAttr(t, outSection.Children[4], "", false, "untargeted <div> must elide partial=")
		assertPartialAttr(t, outSection.Children[5], "", false, "untargeted <p> must elide partial=")
		assertPartialAttr(t, outSection.Children[6], "", false, "untargeted <span class=sc-price> must elide partial=")

		selectorRemarks := 0
		for _, remark := range result.Remarks {
			if remark.Pass == midend_dto.PassElideScopeAttributes && remark.Code == "scope-elided-selector-unreachable" {
				assert.Equal(t, midend_dto.RemarkApplied, remark.Kind)
				selectorRemarks++
			}
		}
		assert.Equal(t, 4, selectorRemarks, "main, div, p, and sc-price span should emit selector unreachable remarks")
	})

	t.Run("dynamic class bindings keep scope only when filter has classes", func(t *testing.T) {
		t.Parallel()

		pageComp := &annotator_dto.VirtualComponent{
			HashedName: "pages_dynclass_2222",
			IsPage:     true,
			Source:     &annotator_dto.ParsedComponent{SourcePath: "pages/dynclass.pk"},
		}
		table := annotator_dto.BuildScopeTable([]*annotator_dto.VirtualComponent{pageComp})
		shortScope := table.TokenFor(pageComp.HashedName)

		buildTree := func() *ast_domain.TemplateAST {
			colonClass := ast_domain.NewElementNode("div", nil, nil)
			colonClass.SetDynamicAttributes([]ast_domain.DynamicAttribute{{
				Name:       "class",
				Expression: &ast_domain.Identifier{Name: "cls"},
			}})

			pClass := ast_domain.NewElementNode("span", nil, nil)
			pClass.SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{
				Type:       ast_domain.DirectiveClass,
				Expression: &ast_domain.Identifier{Name: "classMap"},
			})

			writerClass := ast_domain.NewElementNode("p", nil, nil)
			writer := &ast_domain.DirectWriter{Name: "class"}
			writerClass.AttributeWriters = []*ast_domain.DirectWriter{writer}

			root := ast_domain.NewElementNode("main", nil, []*ast_domain.TemplateNode{colonClass, pClass, writerClass})
			return &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{root}}
		}

		policy := midend_dto.DefaultPolicy()
		policy.ElideScopeAttributes = midend_dto.AllKinds
		policy.ShortenScopes = midend_dto.AllKinds
		policy.VerifyAfterPasses = true

		withClasses, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
			Template:      buildTree(),
			MainComponent: pageComp,
			Components:    map[string]*annotator_dto.VirtualComponent{pageComp.HashedName: pageComp},
			ScopeTable:    table,
			ScopedCSS: annotator_dto.NewScopedCSSSummaryWithFilters(
				[]string{pageComp.HashedName},
				[]annotator_dto.ScopeSelectorFilter{{
					ScopeID: pageComp.HashedName,
					Classes: []string{"active"},
				}},
			),
			Policy:              policy,
			Kind:                midend_dto.ComponentPage,
			ClientRuntimeActive: false,
		})
		require.NoError(t, err)
		outWithClasses := withClasses.Tree.Template.RootNodes[0]
		assertPartialAttr(t, outWithClasses.Children[0], shortScope, true, ":class must conservatively keep partial= when filter has classes")
		assertPartialAttr(t, outWithClasses.Children[1], shortScope, true, "p-class must conservatively keep partial= when filter has classes")
		assertPartialAttr(t, outWithClasses.Children[2], shortScope, true, "class AttributeWriter must conservatively keep partial= when filter has classes")

		tagsOnly, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
			Template:      buildTree(),
			MainComponent: pageComp,
			Components:    map[string]*annotator_dto.VirtualComponent{pageComp.HashedName: pageComp},
			ScopeTable:    table,
			ScopedCSS: annotator_dto.NewScopedCSSSummaryWithFilters(
				[]string{pageComp.HashedName},
				[]annotator_dto.ScopeSelectorFilter{{
					ScopeID: pageComp.HashedName,
					Tags:    []string{"h1"},
				}},
			),
			Policy:              policy,
			Kind:                midend_dto.ComponentPage,
			ClientRuntimeActive: false,
		})
		require.NoError(t, err)
		outTagsOnly := tagsOnly.Tree.Template.RootNodes[0]
		assertPartialAttr(t, outTagsOnly.Children[0], "", false, ":class should elide partial= when filter has only tags")
		assertPartialAttr(t, outTagsOnly.Children[1], "", false, "p-class should elide partial= when filter has only tags")
		assertPartialAttr(t, outTagsOnly.Children[2], "", false, "class AttributeWriter should elide partial= when filter has only tags")
	})

	t.Run("dynamic id, dynamic attributes, directive attributes, piko:element, and MatchAll stay conservative", func(t *testing.T) {
		t.Parallel()

		pageComp := &annotator_dto.VirtualComponent{
			HashedName: "pages_conserv_3333",
			IsPage:     true,
			Source:     &annotator_dto.ParsedComponent{SourcePath: "pages/conserv.pk"},
		}
		table := annotator_dto.BuildScopeTable([]*annotator_dto.VirtualComponent{pageComp})
		shortScope := table.TokenFor(pageComp.HashedName)

		dynID := ast_domain.NewElementNode("div", nil, nil)
		dynID.SetDynamicAttributes([]ast_domain.DynamicAttribute{{
			Name:       "id",
			Expression: &ast_domain.Identifier{Name: "elemID"},
		}})

		staticIDMatch := ast_domain.NewElementNode("div", []ast_domain.HTMLAttribute{{Name: "id", Value: "hero-banner"}}, nil)
		staticIDMiss := ast_domain.NewElementNode("div", []ast_domain.HTMLAttribute{{Name: "id", Value: "footer-note"}}, nil)

		dynHighlight := ast_domain.NewElementNode("div", nil, nil)
		dynHighlight.SetDynamicAttributes([]ast_domain.DynamicAttribute{{
			Name:       "data-highlight",
			Expression: &ast_domain.Identifier{Name: "isHighlighted"},
		}})

		showNode := ast_domain.NewElementNode("div", nil, nil)
		showNode.SetDirective(ast_domain.DirectiveShow, &ast_domain.Directive{
			Type:       ast_domain.DirectiveShow,
			Expression: &ast_domain.Identifier{Name: "visible"},
		})

		modelNode := ast_domain.NewElementNode("input", nil, nil)
		modelNode.SetDirective(ast_domain.DirectiveModel, &ast_domain.Directive{
			Type:       ast_domain.DirectiveModel,
			Expression: &ast_domain.Identifier{Name: "email"},
		})

		pikoElement := ast_domain.NewElementNode("piko:element", nil, nil)
		pikoElement.SetDynamicAttributes([]ast_domain.DynamicAttribute{{
			Name:       "is",
			Expression: &ast_domain.Identifier{Name: "tag"},
		}})

		pikoLink := ast_domain.NewElementNode(ast_domain.TagPikoA, []ast_domain.HTMLAttribute{{Name: "href", Value: "/about"}}, nil)

		plainUntargeted := ast_domain.NewElementNode("span", nil, nil)

		root := ast_domain.NewElementNode("main", nil, []*ast_domain.TemplateNode{
			dynID,
			staticIDMatch,
			staticIDMiss,
			dynHighlight,
			showNode,
			modelNode,
			pikoElement,
			pikoLink,
			plainUntargeted,
		})

		policy := midend_dto.DefaultPolicy()
		policy.ElideScopeAttributes = midend_dto.AllKinds
		policy.ShortenScopes = midend_dto.AllKinds
		policy.VerifyAfterPasses = true

		selectiveResult, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
			Template:      &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{root}},
			MainComponent: pageComp,
			Components:    map[string]*annotator_dto.VirtualComponent{pageComp.HashedName: pageComp},
			ScopeTable:    table,
			ScopedCSS: annotator_dto.NewScopedCSSSummaryWithFilters(
				[]string{pageComp.HashedName},
				[]annotator_dto.ScopeSelectorFilter{{
					ScopeID:   pageComp.HashedName,
					Tags:      []string{"a"},
					IDs:       []string{"hero-banner"},
					AttrNames: []string{"data-highlight", "style", "value"},
				}},
			),
			Policy:              policy,
			Kind:                midend_dto.ComponentPage,
			ClientRuntimeActive: false,
		})
		require.NoError(t, err)

		out := selectiveResult.Tree.Template.RootNodes[0]
		assertPartialAttr(t, out.Children[0], shortScope, true, "dynamic :id must conservatively keep partial=")
		assertPartialAttr(t, out.Children[1], shortScope, true, "matching static #hero-banner must keep partial=")
		assertPartialAttr(t, out.Children[2], "", false, "non-matching static #footer-note should elide partial=")
		assertPartialAttr(t, out.Children[3], shortScope, true, "dynamic :data-highlight must conservatively keep partial=")
		assertPartialAttr(t, out.Children[4], shortScope, true, "p-show must match [style] attribute filter")
		assertPartialAttr(t, out.Children[5], shortScope, true, "p-model must match [value] attribute filter")
		assertPartialAttr(t, out.Children[6], shortScope, true, "<piko:element> must conservatively keep partial= when filter has tags")
		assertPartialAttr(t, out.Children[7], shortScope, true, "<piko:a> must match 'a' tag filter")
		assertPartialAttr(t, out.Children[8], "", false, "plain untargeted <span> should elide partial=")

		matchAllRoot := ast_domain.NewElementNode("main", nil, []*ast_domain.TemplateNode{
			ast_domain.NewElementNode("span", nil, nil),
		})
		matchAllResult, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
			Template:      &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{matchAllRoot}},
			MainComponent: pageComp,
			Components:    map[string]*annotator_dto.VirtualComponent{pageComp.HashedName: pageComp},
			ScopeTable:    table,
			ScopedCSS: annotator_dto.NewScopedCSSSummaryWithFilters(
				[]string{pageComp.HashedName},
				[]annotator_dto.ScopeSelectorFilter{{
					ScopeID:  pageComp.HashedName,
					MatchAll: true,
				}},
			),
			Policy:              policy,
			Kind:                midend_dto.ComponentPage,
			ClientRuntimeActive: false,
		})
		require.NoError(t, err)
		assertPartialAttr(t, matchAllResult.Tree.Template.RootNodes[0], shortScope, true, "MatchAll keeps partial= on root")
		assertPartialAttr(t, matchAllResult.Tree.Template.RootNodes[0].Children[0], shortScope, true, "MatchAll keeps partial= on untargeted child")
	})

	t.Run("client scopes are kept even when the selector filter does not match", func(t *testing.T) {
		t.Parallel()

		pageComp := &annotator_dto.VirtualComponent{
			HashedName: "pages_inv_4444",
			IsPage:     true,
			Source:     &annotator_dto.ParsedComponent{SourcePath: "pages/inv.pk"},
		}
		partialComp := &annotator_dto.VirtualComponent{
			HashedName:  "partials_panel_5555",
			PartialName: "panel",
			PartialSrc:  "/_piko/partial/panel",
			IsPublic:    true,
			Source:      &annotator_dto.ParsedComponent{SourcePath: "partials/panel.pk"},
		}
		table := annotator_dto.BuildScopeTable([]*annotator_dto.VirtualComponent{pageComp, partialComp})
		pageShort := table.TokenFor(pageComp.HashedName)
		partialShort := table.TokenFor(partialComp.HashedName)

		slottedHeader := ast_domain.NewElementNode("header", []ast_domain.HTMLAttribute{
			{Name: "slot", Value: "head"},
			{Name: "partial", Value: pageComp.HashedName + " " + partialComp.HashedName},
		}, nil)
		slottedEvent := ast_domain.NewElementNode("button", []ast_domain.HTMLAttribute{
			{Name: "slot", Value: "actions"},
			{Name: "partial", Value: partialComp.HashedName + " " + pageComp.HashedName},
		}, nil)
		slottedEvent.SetOnEvents(map[string][]ast_domain.Directive{
			"click": {{Type: ast_domain.DirectiveOn, RawExpression: "save()"}},
		})
		anchorChild := ast_domain.NewElementNode("span", []ast_domain.HTMLAttribute{
			{Name: "partial", Value: partialComp.HashedName + " " + pageComp.HashedName},
		}, nil)
		secondChild := ast_domain.NewElementNode("p", []ast_domain.HTMLAttribute{
			{Name: "partial", Value: partialComp.HashedName + " " + pageComp.HashedName},
		}, nil)
		partialRoot := ast_domain.NewElementNode("section", []ast_domain.HTMLAttribute{
			{Name: "partial", Value: partialComp.HashedName + " " + pageComp.HashedName},
			{Name: "partial_name", Value: "panel"},
		}, []*ast_domain.TemplateNode{slottedHeader, slottedEvent, anchorChild, secondChild})

		refButton := ast_domain.NewElementNode("button", nil, nil)
		refButton.SetDirective(ast_domain.DirectiveRef, &ast_domain.Directive{Type: ast_domain.DirectiveRef, RawExpression: "submit"})

		untargetedPara := ast_domain.NewElementNode("p", nil, nil)
		root := ast_domain.NewElementNode("div", nil, []*ast_domain.TemplateNode{untargetedPara, refButton, partialRoot})

		scopedCSS := annotator_dto.NewScopedCSSSummaryWithFilters(
			[]string{pageComp.HashedName, partialComp.HashedName},
			[]annotator_dto.ScopeSelectorFilter{
				{ScopeID: pageComp.HashedName, Classes: []string{"never-present"}},
				{ScopeID: partialComp.HashedName, Classes: []string{"never-present"}},
			},
		)

		policy := midend_dto.DefaultPolicy()
		policy.ElideScopeAttributes = midend_dto.AllKinds
		policy.ShortenScopes = midend_dto.AllKinds
		policy.VerifyAfterPasses = true

		result, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
			Template:      &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{root}},
			MainComponent: pageComp,
			Components: map[string]*annotator_dto.VirtualComponent{
				pageComp.HashedName:    pageComp,
				partialComp.HashedName: partialComp,
			},
			ScopeTable:          table,
			ScopedCSS:           scopedCSS,
			Policy:              policy,
			Kind:                midend_dto.ComponentPage,
			ClientRuntimeActive: true,
		})
		require.NoError(t, err)

		outRoot := result.Tree.Template.RootNodes[0]
		assertPartialAttr(t, outRoot, pageShort, true, "#app direct child retains owner scope")
		assertPartialAttr(t, outRoot.Children[0], "", false, "untargeted <p> elides unreachable page scope")
		assertPartialAttr(t, outRoot.Children[1], pageShort, true, "p-ref retains owner scope")

		outPartial := outRoot.Children[2]
		assertPartialAttr(t, outPartial, partialShort+" "+pageShort, true, "partial root retains own and styled parent scope")
		assertPartialAttr(t, outPartial.Children[0], pageShort, true, "slot-root scope transition retains owner scope")
		assertPartialAttr(t, outPartial.Children[1], partialShort+" "+pageShort, true, "slotted p-on retains all tokens")
		assertPartialAttr(t, outPartial.Children[2], pageShort, true, "first non-slot child anchors styled parent scope")
		assertPartialAttr(t, outPartial.Children[3], "", false, "second non-slot child elides unreachable scopes")
	})
}

func TestElideScopeAttributes_SelectorReachabilitySoundness(t *testing.T) {
	t.Parallel()

	pageComp := &annotator_dto.VirtualComponent{
		HashedName: "pages_sound_6666",
		IsPage:     true,
		Source:     &annotator_dto.ParsedComponent{SourcePath: "pages/sound.pk"},
	}
	table := annotator_dto.BuildScopeTable([]*annotator_dto.VirtualComponent{pageComp})
	shortScope := table.TokenFor(pageComp.HashedName)

	type elementCase struct {
		name      string
		build     func() *ast_domain.TemplateNode
		matchTags []string
		matchCls  []string
		matchIDs  []string
		matchAttr []string
		anyTag    bool
		anyCls    bool
		anyID     bool
	}

	testCases := []elementCase{
		{
			name: "static h1 with class id and data attr",
			build: func() *ast_domain.TemplateNode {
				return ast_domain.NewElementNode("h1", []ast_domain.HTMLAttribute{{Name: "class", Value: "hero title"}, {Name: "id", Value: "main-h1"}, {Name: "data-state", Value: "open"}}, nil)
			},
			matchTags: []string{"h1"},
			matchCls:  []string{"hero", "title"},
			matchIDs:  []string{"main-h1"},
			matchAttr: []string{"class", "id", "data-state"},
		},
		{
			name: "dynamic class binding",
			build: func() *ast_domain.TemplateNode {
				node := ast_domain.NewElementNode("div", nil, nil)
				node.SetDynamicAttributes([]ast_domain.DynamicAttribute{{Name: "class", Expression: &ast_domain.Identifier{Name: "c"}}})
				return node
			},
			matchTags: []string{"div"},
			matchAttr: []string{"class"},
			anyCls:    true,
		},
		{
			name: "dynamic id and attr binding",
			build: func() *ast_domain.TemplateNode {
				node := ast_domain.NewElementNode("section", nil, nil)
				node.SetDynamicAttributes([]ast_domain.DynamicAttribute{
					{Name: "id", Expression: &ast_domain.Identifier{Name: "i"}},
					{Name: "data-mode", Expression: &ast_domain.Identifier{Name: "m"}},
				})
				return node
			},
			matchTags: []string{"section"},
			matchAttr: []string{"id", "data-mode"},
			anyID:     true,
		},
		{
			name: "dynamic piko:element",
			build: func() *ast_domain.TemplateNode {
				node := ast_domain.NewElementNode("piko:element", nil, nil)
				node.SetDynamicAttributes([]ast_domain.DynamicAttribute{{Name: "is", Expression: &ast_domain.Identifier{Name: "tag"}}})
				return node
			},
			anyTag: true,
		},
		{
			name: "piko:a link",
			build: func() *ast_domain.TemplateNode {
				return ast_domain.NewElementNode(ast_domain.TagPikoA, []ast_domain.HTMLAttribute{{Name: "href", Value: "/go"}}, nil)
			},
			matchTags: []string{"a"},
			matchAttr: []string{"href"},
		},
		{
			name: "p-show and p-model directives",
			build: func() *ast_domain.TemplateNode {
				node := ast_domain.NewElementNode("input", nil, nil)
				node.SetDirective(ast_domain.DirectiveShow, &ast_domain.Directive{Type: ast_domain.DirectiveShow, Expression: &ast_domain.BooleanLiteral{Value: true}})
				node.SetDirective(ast_domain.DirectiveModel, &ast_domain.Directive{Type: ast_domain.DirectiveModel, Expression: &ast_domain.Identifier{Name: "v"}})
				return node
			},
			matchTags: []string{"input"},
			matchAttr: []string{"style", "value", "checked"},
		},
	}

	filters := []annotator_dto.ScopeSelectorFilter{
		{ScopeID: pageComp.HashedName, Tags: []string{"h1"}},
		{ScopeID: pageComp.HashedName, Tags: []string{"a"}},
		{ScopeID: pageComp.HashedName, Tags: []string{"aside"}},
		{ScopeID: pageComp.HashedName, Classes: []string{"hero"}},
		{ScopeID: pageComp.HashedName, Classes: []string{"missing"}},
		{ScopeID: pageComp.HashedName, IDs: []string{"main-h1"}},
		{ScopeID: pageComp.HashedName, IDs: []string{"other"}},
		{ScopeID: pageComp.HashedName, AttrNames: []string{"data-state"}},
		{ScopeID: pageComp.HashedName, AttrNames: []string{"data-mode"}},
		{ScopeID: pageComp.HashedName, AttrNames: []string{"style"}},
		{ScopeID: pageComp.HashedName, AttrNames: []string{"checked"}},
		{ScopeID: pageComp.HashedName, MatchAll: true},
	}

	policy := midend_dto.DefaultPolicy()
	policy.ElideScopeAttributes = midend_dto.AllKinds
	policy.ShortenScopes = midend_dto.AllKinds
	policy.VerifyAfterPasses = true

	for _, filter := range filters {
		children := make([]*ast_domain.TemplateNode, len(testCases))
		for index, elemCase := range testCases {
			children[index] = elemCase.build()
		}
		root := ast_domain.NewElementNode("main", nil, children)

		result, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
			Template:      &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{root}},
			MainComponent: pageComp,
			Components:    map[string]*annotator_dto.VirtualComponent{pageComp.HashedName: pageComp},
			ScopeTable:    table,
			ScopedCSS: annotator_dto.NewScopedCSSSummaryWithFilters(
				[]string{pageComp.HashedName},
				[]annotator_dto.ScopeSelectorFilter{filter},
			),
			Policy:              policy,
			Kind:                midend_dto.ComponentPage,
			ClientRuntimeActive: false,
		})
		require.NoError(t, err)

		outRoot := result.Tree.Template.RootNodes[0]
		for index, elemCase := range testCases {
			mustKeep := filter.MatchAll ||
				(len(filter.Tags) > 0 && (elemCase.anyTag || slicesOverlap(elemCase.matchTags, filter.Tags))) ||
				(len(filter.Classes) > 0 && (elemCase.anyCls || slicesOverlap(elemCase.matchCls, filter.Classes))) ||
				(len(filter.IDs) > 0 && (elemCase.anyID || slicesOverlap(elemCase.matchIDs, filter.IDs))) ||
				(len(filter.AttrNames) > 0 && slicesOverlap(elemCase.matchAttr, filter.AttrNames))
			if mustKeep {
				assertPartialAttr(t, outRoot.Children[index], shortScope, true,
					"soundness violation for "+elemCase.name+" under filter")
			}
		}
	}
}

func passReport(t *testing.T, result *midend_dto.CompileResult, pass midend_dto.PassID) midend_dto.PassReport {
	t.Helper()

	for _, report := range result.PassReports {
		if report.Pass == pass {
			return report
		}
	}
	require.Failf(t, "missing pass report", "no report for %s", pass)
	return midend_dto.PassReport{}
}

func FuzzWireInvariants(f *testing.F) {
	f.Add(uint8(0), uint8(0), true, true)
	f.Add(uint8(7), uint8(5), true, false)
	f.Add(uint8(15), uint8(31), false, true)
	f.Add(uint8(3), uint8(63), true, true)

	f.Fuzz(func(t *testing.T, mask uint8, filterMask uint8, clientRuntimeActive bool, styled bool) {
		pageComp := &annotator_dto.VirtualComponent{
			HashedName: "pages_fuzz_aaaa",
			IsPage:     true,
			Source:     &annotator_dto.ParsedComponent{SourcePath: "pages/fuzz.pk"},
		}
		table := annotator_dto.BuildScopeTable([]*annotator_dto.VirtualComponent{pageComp})
		pageShort := table.TokenFor(pageComp.HashedName)

		inputNode := keyedElement("input", "r.0:0", nil)
		if mask&1 != 0 {
			inputNode.Attributes = []ast_domain.HTMLAttribute{{Name: "id", Value: "f1"}}
		}
		refNode := keyedElement("button", "r.0:1", nil)
		if mask&2 != 0 {
			refNode.SetDirective(ast_domain.DirectiveRef, &ast_domain.Directive{Type: ast_domain.DirectiveRef, RawExpression: "btn"})
		}
		taggedSpan := keyedElement("span", "r.0:3", nil)
		if mask&4 != 0 {
			taggedSpan.Attributes = append(taggedSpan.Attributes, ast_domain.HTMLAttribute{Name: "class", Value: "badge"})
		}
		if mask&8 != 0 {
			taggedSpan.Attributes = append(taggedSpan.Attributes, ast_domain.HTMLAttribute{Name: "data-hi", Value: "1"})
		}
		customNode := keyedElement("x-card", "r.0:2", []*ast_domain.TemplateNode{keyedElement("p", "r.0:2:0", nil)})
		root := keyedElement("div", "r.0", []*ast_domain.TemplateNode{inputNode, refNode, customNode, taggedSpan})

		var styledIDs []string
		var filters []annotator_dto.ScopeSelectorFilter
		var activeFilter annotator_dto.ScopeSelectorFilter
		hasSelectorFilter := false
		if styled {
			styledIDs = []string{pageComp.HashedName}
			if filterMask&1 != 0 {
				hasSelectorFilter = true
				activeFilter.ScopeID = pageComp.HashedName
				if filterMask&2 != 0 {
					activeFilter.Tags = append(activeFilter.Tags, "span")
				}
				if filterMask&4 != 0 {
					activeFilter.Classes = append(activeFilter.Classes, "badge")
				}
				if filterMask&8 != 0 {
					activeFilter.IDs = append(activeFilter.IDs, "f1")
				}
				if filterMask&16 != 0 {
					activeFilter.AttrNames = append(activeFilter.AttrNames, "data-hi")
				}
				if filterMask&32 != 0 {
					activeFilter.MatchAll = true
				}
				filters = []annotator_dto.ScopeSelectorFilter{activeFilter}
			}
		}

		policy := midend_dto.DefaultPolicy()
		policy.ElideHydrationKeys = midend_dto.AllKinds
		policy.ElideScopeAttributes = midend_dto.AllKinds
		policy.ShortenScopes = midend_dto.AllKinds
		policy.VerifyAfterPasses = true

		result, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
			Template:            &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{root}},
			MainComponent:       pageComp,
			Components:          map[string]*annotator_dto.VirtualComponent{pageComp.HashedName: pageComp},
			ScopeTable:          table,
			ScopedCSS:           annotator_dto.NewScopedCSSSummaryWithFilters(styledIDs, filters),
			Policy:              policy,
			Kind:                midend_dto.ComponentPage,
			ClientRuntimeActive: clientRuntimeActive,
		})
		require.NoError(t, err)

		outRoot := result.Tree.Template.RootNodes[0]
		if clientRuntimeActive {

			assertPartialAttr(t, outRoot, pageShort, true, "fuzz root scope")

			assertHasKey(t, outRoot, true, "fuzz root")

			if mask&1 == 0 {
				assertHasKey(t, outRoot.Children[0], true, "fuzz input without id")
			}

			if mask&2 != 0 {
				assertHasKey(t, outRoot.Children[1], true, "fuzz p-ref")
				assertPartialAttr(t, outRoot.Children[1], pageShort, true, "fuzz p-ref scope")
			}

			assertHasKey(t, outRoot.Children[2], true, "fuzz custom element")
			assertHasKey(t, outRoot.Children[2].Children[0], true, "fuzz custom child")
		}

		if styled && hasSelectorFilter {
			spanMustKeep := activeFilter.MatchAll ||
				len(activeFilter.Tags) > 0 ||
				(mask&4 != 0 && len(activeFilter.Classes) > 0) ||
				(mask&8 != 0 && len(activeFilter.AttrNames) > 0)
			if spanMustKeep {
				assertPartialAttr(t, outRoot.Children[3], pageShort, true, "fuzz selector soundness on <span>")
			}
			if activeFilter.MatchAll || (mask&1 != 0 && len(activeFilter.IDs) > 0) {
				assertPartialAttr(t, outRoot.Children[0], pageShort, true, "fuzz selector soundness on <input id=f1>")
			}
		}

		for _, elem := range collectAllElements(result.Tree.Template) {
			if val, ok := elem.GetAttribute("partial"); ok {
				assert.False(t, strings.Contains(val, pageComp.HashedName), "shortened partial must not leak long hashed name")
			}
		}
	})
}

func keyedElement(tag, key string, children []*ast_domain.TemplateNode) *ast_domain.TemplateNode {
	node := ast_domain.NewElementNode(tag, nil, children)
	node.Key = &ast_domain.StringLiteral{Value: key}
	return node
}

func assertHasKey(t *testing.T, node *ast_domain.TemplateNode, want bool, msg string) {
	t.Helper()
	_, hasKey := node.GetAttribute("p-key")
	assert.Equal(t, want, hasKey, msg)
}

func assertPartialAttr(t *testing.T, node *ast_domain.TemplateNode, wantVal string, wantPresent bool, msg string) {
	t.Helper()
	gotVal, hasPartial := node.GetAttribute("partial")
	assert.Equal(t, wantPresent, hasPartial, msg)
	if wantPresent {
		assert.Equal(t, wantVal, gotVal, msg)
	}
}

func slicesOverlap(left, right []string) bool {
	for _, value := range left {
		if slices.Contains(right, value) {
			return true
		}
	}
	return false
}

func collectAllElements(template *ast_domain.TemplateAST) []*ast_domain.TemplateNode {
	var elements []*ast_domain.TemplateNode
	var walk func(nodes []*ast_domain.TemplateNode)
	walk = func(nodes []*ast_domain.TemplateNode) {
		for _, node := range nodes {
			if node == nil {
				continue
			}
			if node.NodeType == ast_domain.NodeElement {
				elements = append(elements, node)
			}
			walk(node.Children)
		}
	}
	if template != nil {
		walk(template.RootNodes)
	}
	return elements
}
