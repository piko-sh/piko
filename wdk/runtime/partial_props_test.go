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

package runtime

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/collection/collection_domain"
	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/search/search_dto"
	"piko.sh/piko/internal/templater/templater_dto"
)

func TestBuildPartialPropsQuery(t *testing.T) {
	t.Parallel()

	assert.Empty(t, BuildPartialPropsQuery())
	assert.Empty(t, BuildPartialPropsQuery("only-one"))
	assert.Empty(t, BuildPartialPropsQuery("a", "1", "odd"))
	assert.Equal(t, "name=alice+smith&page=2", BuildPartialPropsQuery("name", "alice smith", "page", "2"))
}

func TestAppendHelpers(t *testing.T) {
	t.Parallel()

	assert.Equal(t, `&lt;b&gt;&quot;hi&quot;&lt;/b&gt;`, string(AppendHTMLEscaped(nil, `<b>"hi"</b>`)))
	assert.Equal(t, `&lt;x&gt;`, string(AppendHTMLEscapedBytes(nil, []byte("<x>"))))
	assert.Equal(t, "-42", string(AppendIntFast(nil, -42)))
	assert.Equal(t, "42", string(AppendUintFast(nil, 42)))
	assert.Equal(t, "&lt;a&gt;", string(AppendValueEscaped(nil, "<a>")))

	assert.Len(t, AppendFNVString(nil, "hello"), 8)
	assert.Len(t, AppendFNVInt64(nil, -7), 8)
	assert.Len(t, AppendFNVUint64(nil, 7), 8)
	assert.Len(t, AppendFNVFloat64(nil, 3.14), 8)
	assert.Len(t, AppendFNVAny(nil, true), 8)

	assert.Contains(t, string(AppendStyleAttrFromString(nil, "color: red")), "color:red")
	assert.Empty(t, string(AppendStyleAttrFromString(nil, "")))
	assert.Equal(t, ` class="btn active"`, string(AppendClassAttrFromString(nil, " btn  active btn ")))
	assert.Empty(t, string(AppendClassAttrFromString(nil, "   ")))
	assert.Equal(t, ` class="btn active"`, string(AppendMergedClassAttrStrings(nil, "btn", "active btn")))
}

func TestApplyCollectionOptions(t *testing.T) {
	t.Parallel()

	var fetchOpts FetchOptions
	ApplyCollectionOptions(&fetchOpts,
		WithFilter(FilterGroup{}),
		WithSort(SortOption{}),
		WithPagination(PaginationOptions{Limit: 10, Offset: 5}),
	)
	assert.NotNil(t, fetchOpts.FilterGroup)
	assert.Len(t, fetchOpts.Sort, 1)
	require.NotNil(t, fetchOpts.Pagination)
	assert.Equal(t, 10, fetchOpts.Pagination.Limit)
	assert.Equal(t, 5, fetchOpts.Pagination.Offset)

	ApplyCollectionOptions(&fetchOpts, WithLimit(25))
	require.NotNil(t, fetchOpts.Pagination)
	assert.Equal(t, 25, fetchOpts.Pagination.Limit)
}

func TestApplySearchOptions(t *testing.T) {
	t.Parallel()

	sc := applySearchOptions(
		WithSearchFields(SearchField{Name: "Title", Weight: 2.0}),
		WithFuzzyThreshold(0.5),
		WithSearchLimit(10),
		WithSearchOffset(3),
		WithMinScore(0.25),
		WithCaseSensitive(true),
		WithSearchMode("smart"),
	)
	assert.Len(t, sc.fields, 1)
	assert.InDelta(t, 0.5, sc.fuzzyThreshold, 1e-9)
	assert.Equal(t, 10, sc.limit)
	assert.Equal(t, 3, sc.offset)
	assert.InDelta(t, 0.25, sc.minScore, 1e-9)
	assert.True(t, sc.caseSensitive)
	assert.Equal(t, "smart", sc.searchMode)
}

func TestApplyAdvancedSearchOptions(t *testing.T) {
	t.Parallel()

	asc := applyAdvancedSearchOptions(
		WithMode(SearchModeSmart),
		WithAdvancedSearchFields(search_dto.SearchField{Name: "title", Weight: 3.0}),
		WithAdvancedSearchLimit(15),
		WithAdvancedSearchOffset(2),
		WithAdvancedMinScore(0.4),
	)
	assert.Equal(t, SearchModeSmart, asc.mode)
	assert.Len(t, asc.fields, 1)
	assert.Equal(t, 15, asc.limit)
	assert.Equal(t, 2, asc.offset)
	assert.InDelta(t, 0.4, asc.minScore, 1e-9)
	assert.True(t, asc.fuzzyFallback, "fuzzy matching stays on unless turned off")
	assert.False(t, applyAdvancedSearchOptions(WithAdvancedFuzzyFallback(false)).fuzzyFallback)
}

func TestGetSectionsTree_EmptyWithoutSections(t *testing.T) {
	t.Parallel()

	rd := templater_dto.NewRequestDataBuilder().Build()
	defer rd.Release()
	assert.Empty(t, GetSectionsTree(rd, WithMinLevel(2), WithMaxLevel(4)))
}

func TestBuildNavigation_ReturnsGroups(t *testing.T) {
	t.Parallel()

	navMeta := BuildNavigationFromMetadata(t.Context(), []map[string]any{
		{"ID": "1", "Slug": "intro", "Locale": "en", "URL": "/intro"},
	}, NavigationConfig{})
	assert.NotNil(t, navMeta)

	navItems := BuildNavigationFromContentItems(t.Context(), []collection_dto.ContentItem{
		{ID: "1", Slug: "intro", Locale: "en", URL: "/intro"},
	}, NavigationConfig{})
	assert.NotNil(t, navItems)
}

func TestRegistryLookups_MissingNames(t *testing.T) {
	t.Parallel()

	assert.False(t, HasHybridCollection("provider", "nonexistent"))
	assert.Empty(t, GetHybridETag("provider", "nonexistent"))
	_, ok := GetHybridBlob(t.Context(), "provider", "nonexistent")
	assert.False(t, ok)
	assert.False(t, HasSearchIndex("nonexistent", "fast"))
	assert.NotContains(t, ListSearchIndexes(), "nonexistent")
	_, err := GetSearchIndexMetadata("nonexistent", "fast")
	assert.Error(t, err)
}

func TestConvertSearchFieldsAndResults(t *testing.T) {
	t.Parallel()

	fields := convertSearchFields([]SearchField{{Name: "title", Weight: 2.0}})
	require.Len(t, fields, 1)
	assert.Equal(t, "title", fields[0].Name)

	type sampleDoc struct {
		Title string `json:"title"`
	}
	converted := convertSearchResults[sampleDoc]([]collection_domain.SearchResult{
		{Item: collection_dto.MetadataMap{"title": "doc"}, Score: 1.5, FieldScores: map[string]float64{"title": 1.5}},
	})
	require.Len(t, converted, 1)
	assert.Equal(t, "doc", converted[0].Item.Title)
	assert.InDelta(t, 1.5, converted[0].Score, 1e-9)
}

func TestCoerceAdditionalNumericTypes(t *testing.T) {
	t.Parallel()

	for _, input := range []any{int64(7), int(7), int32(7), int16(7), int8(7), float64(7), float32(7)} {
		v64, ok := CoerceInt64(input)
		assert.True(t, ok)
		assert.Equal(t, int64(7), v64)

		vs, ok := CoerceSignedInt[int32](input)
		assert.True(t, ok)
		assert.Equal(t, int32(7), vs)
	}
	_, ok := CoerceInt64("bad")
	assert.False(t, ok)
	_, ok = CoerceSignedInt[int32]("bad")
	assert.False(t, ok)

	for _, input := range []any{int(5), int64(5), int32(5), float64(5), uint(5), uint64(5), uint32(5), uint16(5), uint8(5)} {
		vu, ok := CoerceUnsignedInt[uint64](input)
		assert.True(t, ok)
		assert.Equal(t, uint64(5), vu)
	}
	for _, bad := range []any{int(-1), int64(-1), int32(-1), float64(-1), "bad"} {
		_, ok := CoerceUnsignedInt[uint64](bad)
		assert.False(t, ok)
	}

	for _, input := range []any{float32(3), float64(3), int(3), int64(3), int32(3)} {
		vf32, ok := CoerceFloat32(input)
		assert.True(t, ok)
		assert.InDelta(t, float32(3), vf32, 1e-6)

		vf64, ok := CoerceFloat64(input)
		assert.True(t, ok)
		assert.InDelta(t, float64(3), vf64, 1e-6)
	}
	_, ok = CoerceFloat32("bad")
	assert.False(t, ok)
	_, ok = CoerceFloat64("bad")
	assert.False(t, ok)
}
