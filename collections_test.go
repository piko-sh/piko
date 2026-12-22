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

package piko

import (
	"context"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/bootstrap/runtimeservices"
	"piko.sh/piko/internal/collection/collection_domain"
	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/markdown/markdown_dto"
	"piko.sh/piko/internal/templater/templater_dto"
	"piko.sh/piko/wdk/runtime"
)

type collectionTestPage struct {
	Title string `json:"title"`
}

type capturingSearchService struct {
	configs []collection_domain.SearchConfig
	modes   []string
}

func (s *capturingSearchService) Search(
	_ context.Context,
	_ string,
	_ map[string]any,
	config collection_domain.SearchConfig,
	searchMode string,
) ([]collection_domain.SearchResult, error) {
	s.configs = append(s.configs, config)
	s.modes = append(s.modes, searchMode)
	return []collection_domain.SearchResult{
		{Item: collection_dto.MetadataMap{"title": "Getting started"}, Score: 2.5, FieldScores: map[string]float64{"title": 2.5}},
	}, nil
}

func publishCapturingSearchService(t *testing.T) *capturingSearchService {
	t.Helper()

	service := &capturingSearchService{}
	runtimeservices.SetSearchServiceSource(func() (collection_domain.SearchServicePort, error) {
		return service, nil
	})
	t.Cleanup(func() { runtimeservices.SetSearchServiceSource(nil) })
	return service
}

func collectionRequest(t *testing.T, collectionData any) *RequestData {
	t.Helper()

	request := templater_dto.NewRequestDataBuilder().WithContext(t.Context()).WithCollectionData(collectionData).Build()
	t.Cleanup(request.Release)
	return request
}

func TestGetData_ConvertsTheCurrentPage(t *testing.T) {
	t.Parallel()

	request := collectionRequest(t, map[string]any{"page": map[string]any{"title": "Guide"}})

	assert.Equal(t, collectionTestPage{Title: "Guide"}, GetData[collectionTestPage](request))
	assert.Equal(t, collectionTestPage{Title: "Guide"}, GetDataLink(reflect.TypeFor[collectionTestPage](), request).Interface())
}

func TestGetSectionsTree_NestsAndFiltersSectionsByLevel(t *testing.T) {
	t.Parallel()

	sections := []Section{
		{Title: "Overview", Slug: "overview", Level: 1},
		{Title: "Install", Slug: "install", Level: 2},
		{Title: "Linux", Slug: "linux", Level: 3},
		{Title: "Usage", Slug: "usage", Level: 2},
	}
	request := collectionRequest(t, map[string]any{"page": map[string]any{"Sections": sections}})

	testCases := []struct {
		name      string
		opts      []SectionTreeOption
		wantRoots []string
	}{
		{name: "the default levels", opts: nil, wantRoots: []string{"install", "usage"}},
		{name: "levels two and three", opts: []SectionTreeOption{WithMinLevel(2), WithMaxLevel(3)}, wantRoots: []string{"install", "usage"}},
		{name: "level one only", opts: []SectionTreeOption{WithMinLevel(1), WithMaxLevel(1)}, wantRoots: []string{"overview"}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			tree := GetSectionsTree(request, testCase.opts...)

			roots := make([]string, 0, len(tree))
			for _, node := range tree {
				roots = append(roots, node.Slug)
			}
			assert.Equal(t, testCase.wantRoots, roots)
		})
	}

	assert.Equal(t, []markdown_dto.SectionData(sections), GetSections(request))
}

func TestCollectionBuilders_DescribeTheQuery(t *testing.T) {
	t.Parallel()

	published := NewFilter("status", FilterOpEquals, "published")
	featured := NewFilter("featured", FilterOpEquals, true)

	assert.Equal(t, "status", published.Field)
	assert.Equal(t, FilterOpEquals, published.Operator)
	assert.Equal(t, "AND", And(published, featured).Logic)
	assert.Equal(t, "OR", Or(published, featured).Logic)
	assert.Len(t, Or(published, featured).Filters, 2)
	assert.Equal(t, SortOption{Field: "date", Order: SortDesc}, NewSortOption("date", SortDesc))
	assert.Equal(t, PaginationOptions{Limit: 10, Offset: 20}, NewPaginationOptions(10, 20))
	assert.True(t, DefaultNavigationConfig().GroupBySection)
}

func TestBuildNavigationFromMetadata_GroupsItems(t *testing.T) {
	t.Parallel()

	items := []map[string]any{
		{
			"ID":     "intro",
			"Slug":   "intro",
			"Locale": "en",
			"URL":    "/docs/intro",
			"Title":  "Intro",
			"Navigation": &markdown_dto.NavigationMetadata{
				Groups: map[string]*markdown_dto.NavGroupMetadata{"sidebar": {Section: "guides", Order: 1}},
			},
		},
	}

	groups := BuildNavigationFromMetadata(t.Context(), items, DefaultNavigationConfig())

	require.NotNil(t, groups)
	assert.Contains(t, groups.Groups, "sidebar")
}

func TestGetAllCollectionItems_ReportsAnUnknownCollection(t *testing.T) {
	t.Parallel()

	items, err := GetAllCollectionItems(t.Context(), "collections-test-unknown")

	require.Error(t, err)
	assert.Nil(t, items)
}

func TestSearchCollection_PassesSearchOptionsToTheSearchService(t *testing.T) {
	service := publishCapturingSearchService(t)
	request := collectionRequest(t, nil)

	results, err := SearchCollection[collectionTestPage](request, "docs", "start",
		WithSearchFields(SearchField{Name: "title", Weight: 2}),
		WithFuzzyThreshold(0.5),
		WithSearchLimit(3),
		WithSearchOffset(1),
		WithMinScore(0.2),
		WithCaseSensitive(true),
		WithSearchMode("smart"),
	)

	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, collectionTestPage{Title: "Getting started"}, results[0].Item)
	require.Len(t, service.configs, 1)
	searchConfig := service.configs[0]
	require.Len(t, searchConfig.Fields, 1)
	assert.Equal(t, "title", searchConfig.Fields[0].Name)
	assert.InDelta(t, 0.5, searchConfig.FuzzyThreshold, 1e-9)
	assert.Equal(t, 3, searchConfig.Limit)
	assert.Equal(t, 1, searchConfig.Offset)
	assert.InDelta(t, 0.2, searchConfig.MinScore, 1e-9)
	assert.True(t, searchConfig.CaseSensitive)
	assert.Equal(t, []string{"smart"}, service.modes)
}

func TestQuickSearch_ReturnsMatchingItems(t *testing.T) {
	publishCapturingSearchService(t)
	request := collectionRequest(t, nil)

	items, err := QuickSearch[collectionTestPage](request, "docs", "start")
	require.NoError(t, err)
	assert.Equal(t, []collectionTestPage{{Title: "Getting started"}}, items)

	linkedItems, err := QuickSearchLink(reflect.TypeFor[collectionTestPage](), request, "docs", "start")
	require.NoError(t, err)
	assert.Equal(t, []collectionTestPage{{Title: "Getting started"}}, linkedItems.Interface())

	linkedResults, err := SearchCollectionLink(reflect.TypeFor[collectionTestPage](), request, "docs", "start")
	require.NoError(t, err)
	assert.Equal(t, 1, linkedResults.Len())
}

// collectionPage is the page shape the collection tests decode into.
type collectionPage struct {
	// Title is the page title.
	Title string
}

func TestGetDataDecodesThePage(t *testing.T) {
	t.Parallel()

	request := collectionRequest(t, map[string]any{"page": map[string]any{"Title": "Hello"}})

	assert.Equal(t, "Hello", GetData[collectionPage](request).Title)

	linked := GetDataLink(reflect.TypeFor[collectionPage](), request)
	require.True(t, linked.IsValid())
	assert.Equal(t, "Hello", linked.Interface().(collectionPage).Title)
}

func TestGetDataWithoutCollectionDataIsZero(t *testing.T) {
	t.Parallel()

	request := collectionRequest(t, nil)

	assert.Equal(t, collectionPage{}, GetData[collectionPage](request))
	assert.Equal(t, collectionPage{}, GetDataLink(reflect.TypeFor[collectionPage](), request).Interface())
}

func TestGetSections(t *testing.T) {
	t.Parallel()

	request := collectionRequest(t, map[string]any{
		"page": map[string]any{
			"Sections": []any{
				map[string]any{"Title": "Intro", "Slug": "intro", "Level": 2},
				map[string]any{"Title": "Detail", "Slug": "detail", "Level": 3},
				map[string]any{"Title": "Deep", "Slug": "deep", "Level": 4},
			},
		},
	})

	sections := GetSections(request)
	require.Len(t, sections, 3)
	assert.Equal(t, "intro", sections[0].Slug)
	assert.Equal(t, 3, sections[1].Level)

	tree := GetSectionsTree(request)
	require.Len(t, tree, 1, "lower levels nest under the first heading")
	assert.Equal(t, "Intro", tree[0].Title)
	require.Len(t, tree[0].Children, 1)
	assert.Equal(t, "Detail", tree[0].Children[0].Title)

	limited := GetSectionsTree(request, WithMinLevel(3), WithMaxLevel(3))
	require.Len(t, limited, 1, "only level three headings are kept")
	assert.Equal(t, "Detail", limited[0].Title)
	assert.Empty(t, limited[0].Children)

	assert.Nil(t, GetSections(collectionRequest(t, nil)), "a request without collection data has no sections")
}

func TestQueryBuilders(t *testing.T) {
	t.Parallel()

	filter := NewFilter("status", FilterOpEquals, "published")
	assert.Equal(t, "status", filter.Field)
	assert.Equal(t, FilterOpEquals, filter.Operator)
	assert.Equal(t, "published", filter.Value)

	other := NewFilter("featured", FilterOpExists, nil)
	assert.Equal(t, "AND", And(filter, other).Logic)
	assert.Equal(t, "OR", Or(filter, other).Logic)
	assert.Len(t, Or(filter, other).Filters, 2)

	sortOption := NewSortOption("date", SortDesc)
	assert.Equal(t, "date", sortOption.Field)
	assert.Equal(t, SortDesc, sortOption.Order)

	pagination := NewPaginationOptions(10, 20)
	assert.Equal(t, 10, pagination.Limit)
	assert.Equal(t, 20, pagination.Offset)
}

func TestNavigationHelpers(t *testing.T) {
	t.Parallel()

	navigationConfig := DefaultNavigationConfig()
	groups := BuildNavigationFromMetadata(t.Context(), []map[string]any{}, navigationConfig)

	require.NotNil(t, groups)
	assert.Empty(t, groups.Groups, "no items build no navigation groups")
}

func TestSearchCollection(t *testing.T) {
	t.Parallel()

	options := []SearchOption{
		WithSearchFields(SearchField{Name: "Title", Weight: 2}),
		WithFuzzyThreshold(0.4),
		WithSearchLimit(5),
		WithSearchOffset(1),
		WithMinScore(0.1),
		WithCaseSensitive(true),
		WithSearchMode("fast"),
	}

	t.Run("an empty query returns nothing", func(t *testing.T) {
		t.Parallel()

		request := collectionRequest(t, nil)
		results, err := SearchCollection[collectionPage](request, "docs", "", options...)
		require.NoError(t, err)
		assert.Empty(t, results)

		linked, err := SearchCollectionLink(reflect.TypeFor[collectionPage](), request, "docs", "", options...)
		require.NoError(t, err)
		assert.Zero(t, linked.Len())

		items, err := QuickSearch[collectionPage](request, "docs", "")
		require.NoError(t, err)
		assert.Empty(t, items)

		quickLinked, err := QuickSearchLink(reflect.TypeFor[collectionPage](), request, "docs", "")
		require.NoError(t, err)
		assert.Zero(t, quickLinked.Len())
	})

	t.Run("collection data that is not a map is reported", func(t *testing.T) {
		t.Parallel()

		request := collectionRequest(t, "not a map")

		_, err := SearchCollection[collectionPage](request, "docs", "hello", options...)
		require.ErrorIs(t, err, runtime.ErrCollectionDataNotMap)

		_, err = QuickSearch[collectionPage](request, "docs", "hello")
		require.ErrorIs(t, err, runtime.ErrCollectionDataNotMap)

		_, err = SearchCollectionLink(reflect.TypeFor[collectionPage](), request, "docs", "hello", options...)
		require.ErrorIs(t, err, runtime.ErrCollectionDataNotMap)

		_, err = QuickSearchLink(reflect.TypeFor[collectionPage](), request, "docs", "hello")
		require.ErrorIs(t, err, runtime.ErrCollectionDataNotMap)
	})
}

func TestGetAllCollectionItemsForAnUnknownCollection(t *testing.T) {
	t.Parallel()

	items, err := GetAllCollectionItems(t.Context(), "collection-that-does-not-exist")

	assert.Error(t, err)
	assert.Empty(t, items)
}
