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

func TestShortenScopes_MapsScopeTableAndComponentFallback(t *testing.T) {
	t.Parallel()

	outcome, err := passes.ShortenScopes(nil, midend_domain.NewSlabs(passes.SlabBounds{}), nil, nil, nil)
	require.NoError(t, err)
	assert.False(t, outcome.Changed)

	child := ast_domain.NewElementNode("span", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "partial_card_hash page_home_hash unknown_scope"},
	}, nil)
	untouched := ast_domain.NewElementNode("p", []ast_domain.HTMLAttribute{
		{Name: "class", Value: "body"},
	}, nil)
	root := ast_domain.NewElementNode("div", []ast_domain.HTMLAttribute{
		{Name: "partial", Value: "page_home_hash"},
	}, []*ast_domain.TemplateNode{child, untouched})

	template := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{root}}
	var bounds passes.SlabBounds
	require.NoError(t, passes.CountShortenScopes(&bounds, root))
	slabs := midend_domain.NewSlabs(bounds)

	scopeTable := annotator_dto.BuildScopeTable([]*annotator_dto.VirtualComponent{
		{HashedName: "page_home_hash", IsPage: true},
	})
	cardComp := &annotator_dto.VirtualComponent{
		HashedName:   "partial_card_hash",
		ShortScopeID: "c1a2b",
	}
	remarks := midend_dto.NewRemarkSink(true, 16)

	outcome, err = passes.ShortenScopes(
		template,
		slabs,
		scopeTable,
		map[string]*annotator_dto.VirtualComponent{"partial_card_hash": cardComp},
		remarks,
	)
	require.NoError(t, err)
	assert.True(t, outcome.Changed)
	assert.Equal(t, 2, outcome.Rewrites)
	assert.Positive(t, remarks.Count())

	pageShort := scopeTable.TokenFor("page_home_hash")
	require.NotEmpty(t, pageShort)

	rootVal, hasRoot := attrValue(template.RootNodes[0], "partial")
	assert.True(t, hasRoot)
	assert.Equal(t, pageShort, rootVal)

	childVal, hasChild := attrValue(template.RootNodes[0].Children[0], "partial")
	assert.True(t, hasChild)
	assert.Equal(t, "c1a2b "+pageShort+" unknown_scope", childVal)
}
