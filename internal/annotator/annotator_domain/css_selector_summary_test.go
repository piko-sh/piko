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

package annotator_domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	esbuildconfig "piko.sh/piko/internal/esbuild/config"
)

func TestCSSProcessor_SelectorReachabilitySummary(t *testing.T) {
	t.Parallel()

	template, err := ast_domain.Parse(t.Context(), `<section class="showcase-hero"><h1>Hi</h1><span class="pill active">x</span></section>`, "pages/showcase.pk", nil)
	require.NoError(t, err)

	processor := NewCSSProcessor(esbuildconfig.LoaderLocalCSS, &esbuildconfig.Options{MinifyWhitespace: true}, nil)
	const scopeID = "pages_showcase_1234"

	testCases := []struct {
		name           string
		css            string
		expectedFilter annotator_dto.ScopeSelectorFilter
		expectedStyled bool
	}{
		{
			name:           "descendant selector records ancestor class and target tag",
			css:            `.showcase-hero h1 { font-size: 2rem; }`,
			expectedStyled: true,
			expectedFilter: annotator_dto.ScopeSelectorFilter{
				ScopeID: scopeID,
				Tags:    []string{"h1"},
				Classes: []string{"showcase-hero"},
			},
		},
		{
			name:           "compound multi-class picks deterministic single class guard",
			css:            `.pill.active { background: green; }`,
			expectedStyled: true,
			expectedFilter: annotator_dto.ScopeSelectorFilter{
				ScopeID: scopeID,
				Classes: []string{"active"},
			},
		},
		{
			name:           "priority selects ID over Class over Attr over Tag",
			css:            `section#hero.wrapper[data-role] { display: block; } a.btn[data-cta] { color: blue; } span[data-highlight="true"] { font-weight: bold; }`,
			expectedStyled: true,
			expectedFilter: annotator_dto.ScopeSelectorFilter{
				ScopeID:   scopeID,
				Classes:   []string{"btn"},
				IDs:       []string{"hero"},
				AttrNames: []string{"data-highlight"},
			},
		},
		{
			name:           "attribute selector records lowercased attribute name",
			css:            `[data-highlight="true"] { background: yellow; }`,
			expectedStyled: true,
			expectedFilter: annotator_dto.ScopeSelectorFilter{
				ScopeID:   scopeID,
				AttrNames: []string{"data-highlight"},
			},
		},
		{
			name:           "universal selector falls back to MatchAll",
			css:            `* { box-sizing: border-box; }`,
			expectedStyled: true,
			expectedFilter: annotator_dto.ScopeSelectorFilter{
				ScopeID:  scopeID,
				MatchAll: true,
			},
		},
		{
			name:           "bare pseudo-class falls back to MatchAll",
			css:            `:hover { opacity: 0.8; }`,
			expectedStyled: true,
			expectedFilter: annotator_dto.ScopeSelectorFilter{
				ScopeID:  scopeID,
				MatchAll: true,
			},
		},
		{
			name:           "bare :not pseudo-class falls back to MatchAll",
			css:            `:not(.excluded) { color: red; }`,
			expectedStyled: true,
			expectedFilter: annotator_dto.ScopeSelectorFilter{
				ScopeID:  scopeID,
				MatchAll: true,
			},
		},
		{
			name:           "bare :is pseudo-class falls back to MatchAll",
			css:            `:is(.a, .b) { color: red; }`,
			expectedStyled: true,
			expectedFilter: annotator_dto.ScopeSelectorFilter{
				ScopeID:  scopeID,
				MatchAll: true,
			},
		},
		{
			name:           "bare :where pseudo-class falls back to MatchAll",
			css:            `:where(h1, h2) { color: red; }`,
			expectedStyled: true,
			expectedFilter: annotator_dto.ScopeSelectorFilter{
				ScopeID:  scopeID,
				MatchAll: true,
			},
		},
		{
			name:           "bare :has pseudo-class falls back to MatchAll",
			css:            `:has(> img) { padding: 0; }`,
			expectedStyled: true,
			expectedFilter: annotator_dto.ScopeSelectorFilter{
				ScopeID:  scopeID,
				MatchAll: true,
			},
		},
		{
			name:           "qualified :not keeps outer concrete class guard",
			css:            `.card:not(.disabled) { cursor: pointer; }`,
			expectedStyled: true,
			expectedFilter: annotator_dto.ScopeSelectorFilter{
				ScopeID: scopeID,
				Classes: []string{"card"},
			},
		},
		{
			name:           "leading :deep falls back to MatchAll",
			css:            `:deep(.child) { font-weight: bold; }`,
			expectedStyled: true,
			expectedFilter: annotator_dto.ScopeSelectorFilter{
				ScopeID:  scopeID,
				MatchAll: true,
			},
		},
		{
			name:           "ancestor-prefixed :deep records only scoped ancestor compound",
			css:            `.wrapper :deep(.child) { font-weight: bold; }`,
			expectedStyled: true,
			expectedFilter: annotator_dto.ScopeSelectorFilter{
				ScopeID: scopeID,
				Classes: []string{"wrapper"},
			},
		},
		{
			name:           ":global only does not mark scope as styled",
			css:            `:global(.outside) { color: blue; }`,
			expectedStyled: false,
			expectedFilter: annotator_dto.ScopeSelectorFilter{},
		},
		{
			name:           "media query collects nested scoped selectors",
			css:            `@media (min-width: 600px) { .showcase-hero h1 { font-size: 3rem; } }`,
			expectedStyled: true,
			expectedFilter: annotator_dto.ScopeSelectorFilter{
				ScopeID: scopeID,
				Tags:    []string{"h1"},
				Classes: []string{"showcase-hero"},
			},
		},
		{
			name:           "layer rule collects nested scoped selectors",
			css:            `@layer components { [data-card] { border: 1px solid #ccc; } }`,
			expectedStyled: true,
			expectedFilter: annotator_dto.ScopeSelectorFilter{
				ScopeID:   scopeID,
				AttrNames: []string{"data-card"},
			},
		},
		{
			name:           "empty rule stripped during cleanup does not pollute filter",
			css:            `.unused {} .pill { color: red; }`,
			expectedStyled: true,
			expectedFilter: annotator_dto.ScopeSelectorFilter{
				ScopeID: scopeID,
				Classes: []string{"pill"},
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			cssBlock := testCase.css
			summary, diags, procErr := processor.processAndScopeWithFilter(t.Context(), &processAndScopeParams{
				template:      template,
				cssBlock:      &cssBlock,
				scopeID:       scopeID,
				sourcePath:    "pages/showcase.pk",
				startLocation: ast_domain.Location{Line: 1, Column: 1},
				fsReader:      nil,
			})
			require.NoError(t, procErr)
			assert.Empty(t, diags)
			assert.Equal(t, testCase.expectedStyled, summary.styledScopeApplied)
			assert.Equal(t, testCase.expectedFilter, summary.selectorFilter)
		})
	}
}

func TestExpansionContext_MergesMultipleScopeSelectorFilters(t *testing.T) {
	t.Parallel()

	ctx := &expansionContext{
		styledScopeIDs:       make(map[string]struct{}),
		scopeSelectorFilters: make(map[string]annotator_dto.ScopeSelectorFilter),
	}

	ctx.recordStyledScope("scope_a", annotator_dto.ScopeSelectorFilter{
		ScopeID: "scope_a",
		Classes: []string{"hero"},
	})
	ctx.recordStyledScope("scope_a", annotator_dto.ScopeSelectorFilter{
		ScopeID: "scope_a",
		Tags:    []string{"h1"},
	})
	ctx.recordStyledScope("scope_b", annotator_dto.ScopeSelectorFilter{
		ScopeID:  "scope_b",
		MatchAll: true,
	})

	summary := ctx.scopedCSSSummary()
	assert.Equal(t, []string{"scope_a", "scope_b"}, summary.StyledScopeIDs)

	filterA, ok := summary.FilterFor("scope_a")
	require.True(t, ok)
	assert.Equal(t, annotator_dto.ScopeSelectorFilter{
		ScopeID: "scope_a",
		Tags:    []string{"h1"},
		Classes: []string{"hero"},
	}, filterA)

	filterB, ok := summary.FilterFor("scope_b")
	require.True(t, ok)
	assert.True(t, filterB.MatchAll)
}

func TestRulesContainScopeID_DepthLimitFailsClosed(t *testing.T) {
	t.Parallel()

	assert.False(t, rulesContainScopeID(nil, "", maxCSSRuleDepth))
	assert.True(t, rulesContainScopeID(nil, "pages_index_1234", maxCSSRuleDepth))
	assert.True(t, rulesContainScopeID(nil, "pages_index_1234", maxCSSRuleDepth+1))
}
