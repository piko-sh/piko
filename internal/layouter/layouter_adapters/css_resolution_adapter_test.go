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

package layouter_adapters

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/layouter/layouter_domain"
	"piko.sh/piko/internal/layouter/layouter_dto"
)

func TestCSSResolutionAdapter_TruncatedFunctionsDoNotPanic(t *testing.T) {
	t.Parallel()

	declarations := []string{
		"background-image: url(",
		"background-image: linear-gradient(",
		"background: url(",
		"background: repeating-linear-gradient(",
		"mask-image: url(",
		"clip-path: circle(",
		"content: '",
	}

	for _, declaration := range declarations {
		t.Run("inline "+declaration, func(t *testing.T) {
			t.Parallel()

			node := &ast_domain.TemplateNode{
				NodeType:   ast_domain.NodeElement,
				TagName:    "div",
				Attributes: []ast_domain.HTMLAttribute{{Name: "style", Value: declaration}},
			}
			tree := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{node}}

			assert.NotPanics(t, func() {
				styles, _, err := NewCSSResolutionAdapter(16).ResolveStyles(t.Context(), tree, "", nil)
				require.NoError(t, err)
				assert.Empty(t, styles[node].BgImages)
			})
		})

		t.Run("stylesheet "+declaration, func(t *testing.T) {
			t.Parallel()

			node := &ast_domain.TemplateNode{
				NodeType:   ast_domain.NodeElement,
				TagName:    "div",
				Attributes: []ast_domain.HTMLAttribute{{Name: "class", Value: "x"}},
			}
			tree := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{node}}

			assert.NotPanics(t, func() {
				_, _, err := NewCSSResolutionAdapter(16).ResolveStyles(t.Context(), tree, ".x { "+declaration+" }", nil)
				require.NoError(t, err)
			})
		})
	}
}

func TestCSSResolutionAdapter_SetLimitTrackerAppliesToStyles(t *testing.T) {
	t.Parallel()

	node := &ast_domain.TemplateNode{
		NodeType:   ast_domain.NodeElement,
		TagName:    "div",
		Attributes: []ast_domain.HTMLAttribute{{Name: "style", Value: "display: grid; grid-template-columns: repeat(50, 1px)"}},
	}
	tree := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{node}}
	tracker := layouter_domain.NewLimitTracker(layouter_dto.LayoutLimits{MaxRepeatCount: 10})

	adapter := NewCSSResolutionAdapter(16)
	adapter.SetLimitTracker(tracker)
	styles, _, err := adapter.ResolveStyles(t.Context(), tree, "", nil)

	require.NoError(t, err)
	assert.Empty(t, styles[node].GridTemplateColumns)
	assert.ErrorIs(t, tracker.Err(), layouter_dto.ErrRepeatCountTooLarge)
}

func TestCSSResolutionAdapter_SetArenaMatchesHeapStyles(t *testing.T) {
	t.Parallel()

	newTree := func() (*ast_domain.TemplateAST, *ast_domain.TemplateNode, *ast_domain.TemplateNode) {
		child := &ast_domain.TemplateNode{
			NodeType: ast_domain.NodeElement,
			TagName:  "span",
		}
		parent := &ast_domain.TemplateNode{
			NodeType:   ast_domain.NodeElement,
			TagName:    "div",
			Attributes: []ast_domain.HTMLAttribute{{Name: "style", Value: "color: red; width: 40px"}},
			Children:   []*ast_domain.TemplateNode{child},
		}
		return &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{parent}}, parent, child
	}

	heapTree, heapParent, heapChild := newTree()
	heapStyles, _, err := NewCSSResolutionAdapter(16).ResolveStyles(t.Context(), heapTree, "", nil)
	require.NoError(t, err)

	arena := layouter_domain.GetLayoutArena()
	t.Cleanup(func() { layouter_domain.PutLayoutArena(arena) })

	arenaTree, arenaParent, arenaChild := newTree()
	adapter := NewCSSResolutionAdapter(16)
	adapter.SetArena(arena)
	arenaStyles, _, err := adapter.ResolveStyles(t.Context(), arenaTree, "", nil)
	require.NoError(t, err)

	assert.Equal(t, *heapStyles[heapParent], *arenaStyles[arenaParent])
	assert.Equal(t, *heapStyles[heapChild], *arenaStyles[arenaChild])
	assert.Equal(t, arenaStyles[arenaParent].Colour, arenaStyles[arenaChild].Colour)
}

func TestCSSResolutionAdapter_BuildNodePropertiesDoesNotShareBuffer(t *testing.T) {
	t.Parallel()

	adapter := NewCSSResolutionAdapter(16)
	parentMap := map[*ast_domain.TemplateNode]*ast_domain.TemplateNode{}
	first := &ast_domain.TemplateNode{
		TagName:    "img",
		Attributes: []ast_domain.HTMLAttribute{{Name: "width", Value: "100"}},
	}
	second := &ast_domain.TemplateNode{
		TagName:    "img",
		Attributes: []ast_domain.HTMLAttribute{{Name: "height", Value: "50"}},
	}

	firstResult := adapter.buildNodeProperties(first, nil, parentMap)
	secondResult := adapter.buildNodeProperties(second, nil, parentMap)

	assert.Equal(t, "100px", firstResult["width"])
	assert.NotContains(t, firstResult, "height")
	assert.Equal(t, "50px", secondResult["height"])
	assert.NotContains(t, secondResult, "width")
}

func TestCSSResolutionAdapter_EmbeddedStyleElementsApply(t *testing.T) {
	t.Parallel()

	rawHTML := `<style>.parent > div:only-child { width: 100px; }</style>` +
		`<style media="speech">.parent > div:only-child { width: 300px; }</style>` +
		`<div class="parent"><div id="target"></div></div>`

	tree, err := ast_domain.ParseWithOptions(t.Context(), rawHTML, "embedded.html", nil, &ast_domain.ParseOptions{
		RawMode:                true,
		DecodeStaticAttributes: true,
		PreserveRawText:        true,
	})
	require.NoError(t, err)

	styles, _, err := NewCSSResolutionAdapter(16).ResolveStyles(t.Context(), tree, "", nil)
	require.NoError(t, err)

	target := ast_domain.MustQuery(tree, "#target")
	require.NotNil(t, target)
	computed := styles[target]
	require.NotNil(t, computed)
	assert.InDelta(t, 75.0, computed.Width.Value, 0.01)
}
