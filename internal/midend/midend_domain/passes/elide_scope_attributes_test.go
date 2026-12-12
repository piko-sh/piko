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

package passes_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/midend/midend_domain/passes"
	"piko.sh/piko/internal/midend/midend_dto"
)

func attrValue(node *ast_domain.TemplateNode, name string) (string, bool) {
	for index := range node.Attributes {
		if node.Attributes[index].Name == name {
			return node.Attributes[index].Value, true
		}
	}
	return "", false
}

func runElideScope(
	t *testing.T,
	roots []*ast_domain.TemplateNode,
	options passes.ElideScopeOptions,
) (*ast_domain.TemplateAST, passes.PassOutcome, *midend_dto.RemarkSink) {
	t.Helper()

	template := &ast_domain.TemplateAST{RootNodes: roots}
	var bounds passes.SlabBounds
	for _, root := range template.RootNodes {
		require.NoError(t, passes.CountElideScopeAttributes(&bounds, root))
	}
	slabs := midend_domain.NewSlabs(bounds)
	remarks := midend_dto.NewRemarkSink(true, 64)
	outcome, err := passes.ElideScopeAttributes(template, slabs, options, remarks)
	require.NoError(t, err)
	return template, outcome, remarks
}

func TestElideScopeAttributes_ElidesUnstyledScopes(t *testing.T) {
	t.Parallel()

	outcome, err := passes.ElideScopeAttributes(nil, midend_domain.NewSlabs(passes.SlabBounds{}), passes.ElideScopeOptions{}, nil)
	require.NoError(t, err)
	assert.False(t, outcome.Changed)

	child := ast_domain.NewElementNode("span", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "scope_unstyled"},
		{Name: "class", Value: "label"},
	}, nil)
	root := ast_domain.NewElementNode("div", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "scope_unstyled"},
	}, []*ast_domain.TemplateNode{child})

	template, outcome, remarks := runElideScope(t, []*ast_domain.TemplateNode{root}, passes.ElideScopeOptions{
		ClientRuntimeActive: false,
	})
	assert.True(t, outcome.Changed)
	assert.Equal(t, 2, outcome.Rewrites)
	assert.Positive(t, remarks.Count())

	_, hasRootPartial := attrValue(template.RootNodes[0], "partial")
	assert.False(t, hasRootPartial)
	_, hasChildPartial := attrValue(template.RootNodes[0].Children[0], "partial")
	assert.False(t, hasChildPartial)
}

func TestElideScopeAttributes_PikoImgMatchesBothImgAndPicture(t *testing.T) {
	t.Parallel()

	imgNode := ast_domain.NewElementNode(ast_domain.TagPikoImg, []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "scope_pic"},
	}, nil)
	otherNode := ast_domain.NewElementNode("span", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "scope_pic"},
	}, nil)
	wrapper := ast_domain.NewElementNode("div", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "scope_pic"},
	}, []*ast_domain.TemplateNode{imgNode, otherNode})

	options := passes.ElideScopeOptions{
		ClientRuntimeActive: false,
		ScopedCSS: annotator_dto.ScopedCSSSummary{
			StyledScopeIDs: []string{"scope_pic"},
			SelectorFilters: []annotator_dto.ScopeSelectorFilter{
				{
					ScopeID: "scope_pic",
					Tags:    []string{"picture"},
				},
			},
		},
	}

	template, outcome, _ := runElideScope(t, []*ast_domain.TemplateNode{wrapper}, options)
	assert.True(t, outcome.Changed)

	imgVal, hasImgPartial := attrValue(template.RootNodes[0].Children[0], "partial")
	assert.True(t, hasImgPartial, "<piko:img> must keep scope when CSS targets picture")
	assert.Equal(t, "scope_pic", imgVal)

	_, hasSpanPartial := attrValue(template.RootNodes[0].Children[1], "partial")
	assert.False(t, hasSpanPartial, "unmatched <span> should still be elided by the selector filter")
}

func TestElideScopeAttributes_ReloadAnchorIsUnconditional(t *testing.T) {
	t.Parallel()

	condChild := ast_domain.NewElementNode("p", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "child_scope parent_scope"},
	}, nil)
	condChild.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
		Type:       ast_domain.DirectiveIf,
		Expression: &ast_domain.Identifier{Name: "showBanner"},
	})

	loopChild := ast_domain.NewElementNode("li", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "child_scope parent_scope"},
	}, nil)
	loopChild.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
		Type: ast_domain.DirectiveFor,
	})

	uncondChild := ast_domain.NewElementNode("section", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "child_scope parent_scope"},
	}, nil)

	trailingChild := ast_domain.NewElementNode("footer", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "child_scope parent_scope"},
	}, nil)

	partialRoot := ast_domain.NewElementNode("div", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "child_scope parent_scope"},
		{Name: "partial_name", Value: "card"},
		{Name: "partial_src", Value: "/_piko/partial/card"},
	}, []*ast_domain.TemplateNode{condChild, loopChild, uncondChild, trailingChild})

	options := passes.ElideScopeOptions{
		ClientRuntimeActive: true,
		ScopedCSS: annotator_dto.ScopedCSSSummary{
			StyledScopeIDs: []string{"parent_scope"},
			SelectorFilters: []annotator_dto.ScopeSelectorFilter{
				{
					ScopeID: "parent_scope",
					Tags:    []string{"aside"},
				},
			},
		},
	}

	template, _, _ := runElideScope(t, []*ast_domain.TemplateNode{partialRoot}, options)
	children := template.RootNodes[0].Children

	condVal, hasCond := attrValue(children[0], "partial")
	assert.True(t, hasCond)
	assert.Contains(t, condVal, "parent_scope", "conditional first child retains parent scope as potential anchor")

	loopVal, hasLoop := attrValue(children[1], "partial")
	assert.True(t, hasLoop)
	assert.Contains(t, loopVal, "parent_scope", "loop child retains parent scope because earlier conditional may be absent")

	uncondVal, hasUncond := attrValue(children[2], "partial")
	assert.True(t, hasUncond)
	assert.Contains(t, uncondVal, "parent_scope", "first unconditional child must still receive parent scope anchor")

	_, hasTrailing := attrValue(children[3], "partial")
	assert.False(t, hasTrailing, "child after unconditional anchor does not need parent scope")
}

func TestElideScopeAttributes_SelectorFiltersKeepClientScopes(t *testing.T) {
	t.Parallel()

	classMatch := ast_domain.NewElementNode("span", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "scope_a"},
		{Name: "class", Value: "hero"},
	}, nil)
	idMatch := ast_domain.NewElementNode("span", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "scope_a"},
		{Name: "id", Value: "main-id"},
	}, nil)
	attrMatch := ast_domain.NewElementNode("span", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "scope_a"},
		{Name: "data-role", Value: "badge"},
	}, nil)
	refNode := ast_domain.NewElementNode("button", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "scope_a"},
		{Name: "p-ref", Value: "btn"},
	}, nil)
	dynClass := ast_domain.NewElementNode("i", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "scope_a"},
	}, nil)
	dynClass.SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{Type: ast_domain.DirectiveClass})

	svgNode := ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "scope_a"},
	}, nil)
	linkNode := ast_domain.NewElementNode(ast_domain.TagPikoA, []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "scope_a"},
	}, nil)
	captchaNode := ast_domain.NewElementNode(ast_domain.TagPikoCaptcha, []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "scope_a"},
	}, nil)
	spreadNode := ast_domain.NewElementNode("b", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "scope_a"},
	}, nil)
	spreadNode.SetBinds(map[string]*ast_domain.Directive{"": {Type: ast_domain.DirectiveBind}})

	root := ast_domain.NewElementNode("div", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "scope_a"},
	}, []*ast_domain.TemplateNode{classMatch, idMatch, attrMatch, refNode, dynClass, svgNode, linkNode, captchaNode, spreadNode})

	options := passes.ElideScopeOptions{
		ClientRuntimeActive: true,
		ScopedCSS: annotator_dto.ScopedCSSSummary{
			StyledScopeIDs: []string{"scope_a"},
			SelectorFilters: []annotator_dto.ScopeSelectorFilter{
				{
					ScopeID:   "scope_a",
					Tags:      []string{"a"},
					Classes:   []string{"hero"},
					IDs:       []string{"main-id"},
					AttrNames: []string{"data-role"},
				},
			},
		},
	}

	template, _, _ := runElideScope(t, []*ast_domain.TemplateNode{root}, options)
	for index, child := range template.RootNodes[0].Children {
		val, ok := attrValue(child, "partial")
		assert.True(t, ok, "child %d (%s) should keep scope_a", index, child.TagName)
		assert.Equal(t, "scope_a", val)
	}
}

func TestElideScopeAttributes_SelectorFilterMatching(t *testing.T) {
	t.Parallel()

	twChild := ast_domain.NewElementNode("div", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "scope_tw"},
		{Name: "class", Value: "[&amp;&gt;svg]:w-4 flex"},
	}, nil)
	twQuoteChild := ast_domain.NewElementNode("span", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "scope_tw"},
		{Name: "class", Value: "after:content-[&#39;*&#39;]"},
	}, nil)
	escapedID := ast_domain.NewElementNode("p", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "scope_tw"},
		{Name: "id", Value: "a&amp;b"},
	}, nil)
	effectiveKeyNode := ast_domain.NewElementNode("section", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "scope_tw"},
	}, nil)
	effectiveKeyNode.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
		EffectiveKeyExpression: &ast_domain.StringLiteral{Value: "ek1"},
	}
	pikoALink := ast_domain.NewElementNode(ast_domain.TagPikoA, []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "scope_tw"},
	}, nil)
	unmatched := ast_domain.NewElementNode("em", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "scope_tw"},
		{Name: "class", Value: "plain"},
	}, nil)

	root := ast_domain.NewElementNode("main", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "scope_tw"},
	}, []*ast_domain.TemplateNode{twChild, twQuoteChild, escapedID, effectiveKeyNode, pikoALink, unmatched})

	options := passes.ElideScopeOptions{
		ClientRuntimeActive: false,
		ScopedCSS: annotator_dto.ScopedCSSSummary{
			StyledScopeIDs: []string{"scope_tw"},
			SelectorFilters: []annotator_dto.ScopeSelectorFilter{
				{
					ScopeID:   "scope_tw",
					Classes:   []string{"[&>svg]:w-4", "after:content-['*']"},
					IDs:       []string{"a&b"},
					AttrNames: []string{"p-key", "piko:a"},
				},
			},
		},
	}

	template, _, _ := runElideScope(t, []*ast_domain.TemplateNode{root}, options)
	children := template.RootNodes[0].Children

	for index := range 5 {
		val, ok := attrValue(children[index], "partial")
		assert.True(t, ok, "matched child %d (%s) must retain scope_tw", index, children[index].TagName)
		assert.Equal(t, "scope_tw", val)
	}
	_, unmatchedHasScope := attrValue(children[5], "partial")
	assert.False(t, unmatchedHasScope, "unmatched <em> should elide scope_tw")
}

func TestElideScopeAttributes_PreservesSlottedOwnerBoundaryInsidePartial(t *testing.T) {
	t.Parallel()

	layoutScope := "partials_layout_ee037d9a"
	pageScope := "pages_main_594861c5"

	watcher := ast_domain.NewElementNode("filter-watcher", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: pageScope},
	}, nil)
	watcher.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
		OriginalPackageAlias: new(pageScope),
	}

	filterBar := ast_domain.NewElementNode("div", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: layoutScope + " " + pageScope},
		{Name: "class", Value: "filter-bar"},
	}, []*ast_domain.TemplateNode{watcher})
	filterBar.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
		OriginalPackageAlias: new(pageScope),
	}

	layoutContent := ast_domain.NewElementNode("div", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: layoutScope},
		{Name: "class", Value: "layout-content"},
	}, []*ast_domain.TemplateNode{filterBar})
	layoutContent.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
		OriginalPackageAlias: new(layoutScope),
	}

	layoutRoot := ast_domain.NewElementNode("div", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: layoutScope},
		{Name: "partial_name", Value: "layout"},
	}, []*ast_domain.TemplateNode{layoutContent})
	layoutRoot.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
		OriginalPackageAlias: new(layoutScope),
	}

	options := passes.ElideScopeOptions{
		MainScopeID:         pageScope,
		ClientRuntimeActive: true,
	}

	template, _, _ := runElideScope(t, []*ast_domain.TemplateNode{layoutRoot}, options)
	outFilterBar := template.RootNodes[0].Children[0].Children[0]
	outWatcher := outFilterBar.Children[0]

	filterBarScope, hasFilterBarScope := attrValue(outFilterBar, "partial")
	assert.True(t, hasFilterBarScope, "slotted wrapper must keep page scope at partial boundary")
	assert.Equal(t, pageScope, filterBarScope)

	_, hasWatcherScope := attrValue(outWatcher, "partial")
	assert.False(t, hasWatcherScope, "child inside slotted wrapper inherits page scope and elides redundant partial")
}
