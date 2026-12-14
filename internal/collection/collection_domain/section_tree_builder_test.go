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

package collection_domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/markdown/markdown_dto"
)

func TestBuildSectionTree(t *testing.T) {
	testCases := []struct {
		checkStructure func(t *testing.T, result []collection_dto.SectionNode)
		name           string
		sections       []markdown_dto.SectionData
		opts           []SectionTreeOption
		wantTopLevel   int
		wantNil        bool
	}{
		{
			name:     "EmptySections",
			sections: nil,
			wantNil:  true,
		},
		{
			name: "SingleH2",
			sections: []markdown_dto.SectionData{
				{Title: "Introduction", Slug: "introduction", Level: 2},
			},
			wantTopLevel: 1,
			checkStructure: func(t *testing.T, result []collection_dto.SectionNode) {
				t.Helper()
				assert.Equal(t, "Introduction", result[0].Title)
				assert.Equal(t, "introduction", result[0].Slug)
				assert.Equal(t, 2, result[0].Level)
				assert.Empty(t, result[0].Children)
			},
		},
		{
			name: "TwoH2Siblings",
			sections: []markdown_dto.SectionData{
				{Title: "First", Slug: "first", Level: 2},
				{Title: "Second", Slug: "second", Level: 2},
			},
			wantTopLevel: 2,
			checkStructure: func(t *testing.T, result []collection_dto.SectionNode) {
				t.Helper()
				assert.Equal(t, "First", result[0].Title)
				assert.Equal(t, "Second", result[1].Title)
			},
		},
		{
			name: "H2WithH3Children",
			sections: []markdown_dto.SectionData{
				{Title: "Parent", Slug: "parent", Level: 2},
				{Title: "Child A", Slug: "child-a", Level: 3},
				{Title: "Child B", Slug: "child-b", Level: 3},
			},
			wantTopLevel: 1,
			checkStructure: func(t *testing.T, result []collection_dto.SectionNode) {
				t.Helper()
				assert.Equal(t, "Parent", result[0].Title)
				require.Len(t, result[0].Children, 2)
				assert.Equal(t, "Child A", result[0].Children[0].Title)
				assert.Equal(t, "Child B", result[0].Children[1].Title)
			},
		},
		{
			name: "ThreeLevelHierarchy",
			sections: []markdown_dto.SectionData{
				{Title: "H2", Slug: "h2", Level: 2},
				{Title: "H3", Slug: "h3", Level: 3},
				{Title: "H4", Slug: "h4", Level: 4},
			},
			wantTopLevel: 1,
			checkStructure: func(t *testing.T, result []collection_dto.SectionNode) {
				t.Helper()
				require.Len(t, result[0].Children, 1, "expected 1 child of h2")
				h3 := result[0].Children[0]
				assert.Equal(t, "H3", h3.Title)
				require.Len(t, h3.Children, 1, "expected 1 child of h3")
				assert.Equal(t, "H4", h3.Children[0].Title)
			},
		},
		{
			name: "AllFilteredOut",
			sections: []markdown_dto.SectionData{
				{Title: "H1", Slug: "h1", Level: 1},
				{Title: "H5", Slug: "h5", Level: 5},
			},
			wantNil: true,
		},
		{
			name: "WithMinLevel3",
			sections: []markdown_dto.SectionData{
				{Title: "H2", Slug: "h2", Level: 2},
				{Title: "H3", Slug: "h3", Level: 3},
				{Title: "H4", Slug: "h4", Level: 4},
			},
			opts:         []SectionTreeOption{WithMinLevel(3)},
			wantTopLevel: 1,
			checkStructure: func(t *testing.T, result []collection_dto.SectionNode) {
				t.Helper()
				assert.Equal(t, "H3", result[0].Title, "expected root to be H3 (min=3)")
				require.Len(t, result[0].Children, 1)
				assert.Equal(t, "H4", result[0].Children[0].Title)
			},
		},
		{
			name: "WithMaxLevel3",
			sections: []markdown_dto.SectionData{
				{Title: "H2", Slug: "h2", Level: 2},
				{Title: "H3", Slug: "h3", Level: 3},
				{Title: "H4", Slug: "h4", Level: 4},
			},
			opts:         []SectionTreeOption{WithMaxLevel(3)},
			wantTopLevel: 1,
			checkStructure: func(t *testing.T, result []collection_dto.SectionNode) {
				t.Helper()
				require.Len(t, result[0].Children, 1, "expected 1 child (h3)")
				assert.Equal(t, "H3", result[0].Children[0].Title)
				assert.Empty(t, result[0].Children[0].Children, "expected no grandchildren (h4 filtered)")
			},
		},
		{
			name: "WithBothMinAndMaxLevel",
			sections: []markdown_dto.SectionData{
				{Title: "H2", Slug: "h2", Level: 2},
				{Title: "H3", Slug: "h3", Level: 3},
				{Title: "H4", Slug: "h4", Level: 4},
			},
			opts:         []SectionTreeOption{WithMinLevel(3), WithMaxLevel(3)},
			wantTopLevel: 1,
			checkStructure: func(t *testing.T, result []collection_dto.SectionNode) {
				t.Helper()
				assert.Equal(t, "H3", result[0].Title, "expected only H3")
				assert.Empty(t, result[0].Children, "expected no children with max=3")
			},
		},
		{
			name: "OrphanDeeperSection",
			sections: []markdown_dto.SectionData{
				{Title: "H3 Orphan", Slug: "h3-orphan", Level: 3},
				{Title: "H2 After", Slug: "h2-after", Level: 2},
			},
			wantTopLevel: 2,
			checkStructure: func(t *testing.T, result []collection_dto.SectionNode) {
				t.Helper()
				assert.Equal(t, "H3 Orphan", result[0].Title)
				assert.Equal(t, "H2 After", result[1].Title)
			},
		},
		{
			name: "H2ThenH4DirectlySkipH3",
			sections: []markdown_dto.SectionData{
				{Title: "H2", Slug: "h2", Level: 2},
				{Title: "H4 Deep", Slug: "h4-deep", Level: 4},
			},
			wantTopLevel: 1,
			checkStructure: func(t *testing.T, result []collection_dto.SectionNode) {
				t.Helper()
				require.Len(t, result[0].Children, 1, "expected 1 child (h4 attached directly)")
				assert.Equal(t, "H4 Deep", result[0].Children[0].Title)
			},
		},
		{
			name: "ComplexRealisticToC",
			sections: []markdown_dto.SectionData{
				{Title: "Getting Started", Slug: "getting-started", Level: 2},
				{Title: "Installation", Slug: "installation", Level: 3},
				{Title: "Configuration", Slug: "configuration", Level: 3},
				{Title: "Advanced Options", Slug: "advanced-options", Level: 4},
				{Title: "API Reference", Slug: "api-reference", Level: 2},
				{Title: "Endpoints", Slug: "endpoints", Level: 3},
			},
			wantTopLevel: 2,
			checkStructure: func(t *testing.T, result []collection_dto.SectionNode) {
				t.Helper()
				gs := result[0]
				assert.Equal(t, "Getting Started", gs.Title)
				require.Len(t, gs.Children, 2, "expected 2 children under Getting Started")
				config := gs.Children[1]
				assert.Equal(t, "Configuration", config.Title)
				require.Len(t, config.Children, 1, "expected 1 child under Configuration")
				assert.Equal(t, "Advanced Options", config.Children[0].Title)

				api := result[1]
				assert.Equal(t, "API Reference", api.Title)
				require.Len(t, api.Children, 1, "expected 1 child under API Reference")
			},
		},
		{
			name: "H1FilteredByDefault",
			sections: []markdown_dto.SectionData{
				{Title: "Page Title", Slug: "page-title", Level: 1},
				{Title: "Content", Slug: "content", Level: 2},
			},
			wantTopLevel: 1,
			checkStructure: func(t *testing.T, result []collection_dto.SectionNode) {
				t.Helper()
				assert.Equal(t, "Content", result[0].Title, "expected 'Content' (h1 filtered)")
			},
		},
		{
			name: "H5FilteredByDefault",
			sections: []markdown_dto.SectionData{
				{Title: "H2", Slug: "h2", Level: 2},
				{Title: "H5 Deep", Slug: "h5-deep", Level: 5},
			},
			wantTopLevel: 1,
			checkStructure: func(t *testing.T, result []collection_dto.SectionNode) {
				t.Helper()
				assert.Empty(t, result[0].Children, "expected no children (h5 filtered by default max=4)")
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			result := BuildSectionTree(tc.sections, tc.opts...)

			if tc.wantNil {
				require.Nil(t, result)
				return
			}

			require.NotNil(t, result)
			require.Len(t, result, tc.wantTopLevel)

			if tc.checkStructure != nil {
				tc.checkStructure(t, result)
			}
		})
	}
}
