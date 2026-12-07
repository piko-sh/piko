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

package annotator_dto

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestScopedCSSSummary(t *testing.T) {
	t.Parallel()

	summary := NewScopedCSSSummary([]string{"s_b", "", "s_a", "s_b", "s_c"})
	assert.Equal(t, []string{"s_a", "s_b", "s_c"}, summary.StyledScopeIDs)
	assert.True(t, summary.HasStyledScope("s_a"))
	assert.True(t, summary.HasStyledScope("s_b"))
	assert.True(t, summary.HasStyledScope("s_c"))
	assert.False(t, summary.HasStyledScope("s_missing"))
	assert.False(t, summary.HasStyledScope(""))

	empty := NewScopedCSSSummary([]string{"", ""})
	assert.Nil(t, empty.StyledScopeIDs)
	assert.Nil(t, empty.SelectorFilters)
	assert.False(t, empty.HasStyledScope("s_a"))
	_, ok := empty.FilterFor("s_a")
	assert.False(t, ok)
}

func TestScopedCSSSummaryWithFilters(t *testing.T) {
	t.Parallel()

	summary := NewScopedCSSSummaryWithFilters(
		[]string{"s_b", "s_a"},
		[]ScopeSelectorFilter{
			{
				ScopeID:   "s_b",
				Tags:      []string{"H1", "a", "h1"},
				Classes:   []string{"hero", "hero", "Card"},
				IDs:       []string{"main"},
				AttrNames: []string{"Data-Highlight", ""},
			},
			{
				ScopeID: "s_b",
				Tags:    []string{"p"},
				Classes: []string{"pill"},
			},
			{
				ScopeID:  "s_a",
				Tags:     []string{"div"},
				MatchAll: true,
			},
			{
				ScopeID: "",
				Tags:    []string{"ignored"},
			},
		},
	)

	assert.Equal(t, []string{"s_a", "s_b"}, summary.StyledScopeIDs)

	filterA, ok := summary.FilterFor("s_a")
	assert.True(t, ok)
	assert.True(t, filterA.MatchAll)
	assert.Nil(t, filterA.Tags)

	filterB, ok := summary.FilterFor("s_b")
	assert.True(t, ok)
	assert.False(t, filterB.MatchAll)
	assert.Equal(t, []string{"a", "h1", "p"}, filterB.Tags)
	assert.Equal(t, []string{"Card", "hero", "pill"}, filterB.Classes)
	assert.Equal(t, []string{"main"}, filterB.IDs)
	assert.Equal(t, []string{"data-highlight"}, filterB.AttrNames)

	_, missing := summary.FilterFor("s_missing")
	assert.False(t, missing)
	_, emptyID := summary.FilterFor("")
	assert.False(t, emptyID)
}

func TestRenderPurityFacts_IsSafeStringField(t *testing.T) {
	t.Parallel()

	facts := RenderPurityFacts{
		SafeStringFields: []string{"ActiveClass", "HomeClass", "JournalClass"},
		IsSideEffectFree: true,
	}

	assert.True(t, facts.IsSafeStringField("ActiveClass"))
	assert.True(t, facts.IsSafeStringField("HomeClass"))
	assert.True(t, facts.IsSafeStringField("JournalClass"))
	assert.False(t, facts.IsSafeStringField("Title"))
	assert.False(t, facts.IsSafeStringField(""))
}

func TestPureRenderSummary_Field(t *testing.T) {
	t.Parallel()

	var nilSummary *PureRenderSummary
	_, ok := nilSummary.Field("HomeClass")
	assert.False(t, ok)

	expr := &PureValueExpr{Kind: PureExprStringLit, StringVal: "nav-link"}
	summary := &PureRenderSummary{
		Fields: []PureRenderField{
			{Name: "HomeClass", Expr: expr},
		},
	}
	found, ok := summary.Field("HomeClass")
	assert.True(t, ok)
	assert.Equal(t, expr, found)

	_, ok = summary.Field("Missing")
	assert.False(t, ok)
	_, ok = summary.Field("")
	assert.False(t, ok)
}
