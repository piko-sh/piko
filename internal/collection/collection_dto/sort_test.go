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

package collection_dto

import (
	"math"
	mathrand "math/rand/v2"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSortItems_SingleField(t *testing.T) {
	items := []*ContentItem{
		createTestItem("3", map[string]any{"title": "Zebra"}),
		createTestItem("1", map[string]any{"title": "Apple"}),
		createTestItem("2", map[string]any{"title": "Banana"}),
	}

	sortOptions := []SortOption{
		{Field: "title", Order: SortAsc},
	}

	SortItems(items, sortOptions)

	expectedOrder := []string{"Apple", "Banana", "Zebra"}
	for i, item := range items {
		assert.Equal(t, expectedOrder[i], item.Metadata["title"], "position %d", i)
	}
}

func TestSortItems_Descending(t *testing.T) {
	items := []*ContentItem{
		createTestItem("1", map[string]any{"views": 100}),
		createTestItem("2", map[string]any{"views": 500}),
		createTestItem("3", map[string]any{"views": 250}),
	}

	sortOptions := []SortOption{
		{Field: "views", Order: SortDesc},
	}

	SortItems(items, sortOptions)

	expectedOrder := []int{500, 250, 100}
	for i, item := range items {
		assert.Equal(t, expectedOrder[i], item.Metadata["views"], "position %d", i)
	}
}

func TestSortItems_MultipleFields(t *testing.T) {
	items := []*ContentItem{
		createTestItem("1", map[string]any{"category": "tech", "title": "Zebra"}),
		createTestItem("2", map[string]any{"category": "tech", "title": "Apple"}),
		createTestItem("3", map[string]any{"category": "news", "title": "Banana"}),
		createTestItem("4", map[string]any{"category": "news", "title": "Apple"}),
	}

	sortOptions := []SortOption{
		{Field: "category", Order: SortAsc},
		{Field: "title", Order: SortAsc},
	}

	SortItems(items, sortOptions)

	expected := []struct {
		category string
		title    string
	}{
		{category: "news", title: "Apple"},
		{category: "news", title: "Banana"},
		{category: "tech", title: "Apple"},
		{category: "tech", title: "Zebra"},
	}

	for i, item := range items {
		category, ok := item.Metadata["category"].(string)
		require.True(t, ok, "Expected category to be string at position %d", i)
		title, ok := item.Metadata["title"].(string)
		require.True(t, ok, "Expected title to be string at position %d", i)

		assert.Equal(t, expected[i].category, category, "category at position %d", i)
		assert.Equal(t, expected[i].title, title, "title at position %d", i)
	}
}

func TestSortItems_MissingFields(t *testing.T) {
	items := []*ContentItem{
		createTestItem("1", map[string]any{"title": "Has Title"}),
		createTestItem("2", map[string]any{}),
		createTestItem("3", map[string]any{"title": "Another Title"}),
	}

	sortOptions := []SortOption{
		{Field: "title", Order: SortAsc},
	}

	SortItems(items, sortOptions)

	assert.NotContains(t, items[0].Metadata, "title", "Expected item without title to be first")
}

func TestSortItems_EmptyOptions(t *testing.T) {
	items := []*ContentItem{
		createTestItem("1", map[string]any{"title": "Zebra"}),
		createTestItem("2", map[string]any{"title": "Apple"}),
	}

	originalOrder := []string{
		items[0].Metadata["title"].(string),
		items[1].Metadata["title"].(string),
	}

	SortItems(items, []SortOption{})

	for i, item := range items {
		assert.Equal(t, originalOrder[i], item.Metadata["title"], "Order should not change with empty sort options")
	}
}

func TestPaginateItems_PageBased(t *testing.T) {
	items := make([]*ContentItem, 25)
	for i := range 25 {
		items[i] = createTestItem(string(rune(i)), map[string]any{"index": i})
	}

	pagination := &PaginationOptions{
		Page:     2,
		PageSize: 10,
	}

	result := PaginateItems(items, pagination)

	require.Len(t, result, 10)
	assert.Equal(t, 10, result[0].Metadata["index"], "first item index")
	assert.Equal(t, 19, result[9].Metadata["index"], "last item index")
}

func TestPaginateItems_LastPage(t *testing.T) {
	items := make([]*ContentItem, 25)
	for i := range 25 {
		items[i] = createTestItem(string(rune(i)), map[string]any{"index": i})
	}

	pagination := &PaginationOptions{
		Page:     3,
		PageSize: 10,
	}

	result := PaginateItems(items, pagination)

	require.Len(t, result, 5)
	assert.Equal(t, 20, result[0].Metadata["index"], "first item index")
}

func TestPaginateItems_OffsetBased(t *testing.T) {
	items := make([]*ContentItem, 25)
	for i := range 25 {
		items[i] = createTestItem(string(rune(i)), map[string]any{"index": i})
	}

	pagination := &PaginationOptions{
		Offset: 5,
		Limit:  10,
	}

	result := PaginateItems(items, pagination)

	require.Len(t, result, 10)
	assert.Equal(t, 5, result[0].Metadata["index"], "first item index")
}

func TestPaginateItems_BeyondRange(t *testing.T) {
	items := make([]*ContentItem, 10)
	for i := range 10 {
		items[i] = createTestItem(string(rune(i)), map[string]any{"index": i})
	}

	pagination := &PaginationOptions{
		Page:     10,
		PageSize: 10,
	}

	result := PaginateItems(items, pagination)

	assert.Empty(t, result)
}

func TestPaginateItems_NilPagination(t *testing.T) {
	items := make([]*ContentItem, 10)
	for i := range 10 {
		items[i] = createTestItem(string(rune(i)), map[string]any{"index": i})
	}

	result := PaginateItems(items, nil)

	assert.Len(t, result, 10)
}

func TestCalculatePaginationMeta(t *testing.T) {
	pagination := &PaginationOptions{
		Page:     2,
		PageSize: 10,
	}

	meta := CalculatePaginationMeta(25, pagination)

	assert.Equal(t, 2, meta.CurrentPage)
	assert.Equal(t, 10, meta.PageSize)
	assert.Equal(t, 25, meta.TotalItems)
	assert.Equal(t, 3, meta.TotalPages)
	assert.True(t, meta.HasNextPage, "Expected HasNextPage to be true")
	assert.True(t, meta.HasPrevPage, "Expected HasPrevPage to be true")
}

func TestCalculatePaginationMeta_FirstPage(t *testing.T) {
	pagination := &PaginationOptions{
		Page:     1,
		PageSize: 10,
	}

	meta := CalculatePaginationMeta(25, pagination)

	assert.False(t, meta.HasPrevPage, "Expected HasPrevPage to be false on first page")
	assert.True(t, meta.HasNextPage, "Expected HasNextPage to be true")
}

func TestCalculatePaginationMeta_LastPage(t *testing.T) {
	pagination := &PaginationOptions{
		Page:     3,
		PageSize: 10,
	}

	meta := CalculatePaginationMeta(25, pagination)

	assert.True(t, meta.HasPrevPage, "Expected HasPrevPage to be true")
	assert.False(t, meta.HasNextPage, "Expected HasNextPage to be false on last page")
}

func TestCompareStrings(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		a    string
		b    string
		want int
	}{
		{name: "equal strings", a: "hello", b: "hello", want: 0},
		{name: "case insensitive equal", a: "Hello", b: "hello", want: 0},
		{name: "a less than b", a: "apple", b: "banana", want: -1},
		{name: "a greater than b", a: "zebra", b: "apple", want: 1},
		{name: "empty strings equal", a: "", b: "", want: 0},
		{name: "empty less than non-empty", a: "", b: "a", want: -1},
		{name: "non-empty greater than empty", a: "a", b: "", want: 1},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := compareStrings(tc.a, tc.b)
			assert.Equal(t, tc.want, got, "compareStrings(%q, %q)", tc.a, tc.b)
		})
	}
}

func TestCompareNumbers(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		a    float64
		b    float64
		want int
	}{
		{name: "equal", a: 1.0, b: 1.0, want: 0},
		{name: "a less than b", a: 1.0, b: 2.0, want: -1},
		{name: "a greater than b", a: 5.0, b: 2.0, want: 1},
		{name: "negative values", a: -3.0, b: -1.0, want: -1},
		{name: "zero equal", a: 0.0, b: 0.0, want: 0},
		{name: "zero less than positive", a: 0.0, b: 1.0, want: -1},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := compareNumbers(tc.a, tc.b)
			assert.Equal(t, tc.want, got, "compareNumbers(%f, %f)", tc.a, tc.b)
		})
	}
}

func TestCompareTimes(t *testing.T) {
	t.Parallel()

	now := time.Now()
	earlier := now.Add(-time.Hour)
	later := now.Add(time.Hour)

	tests := []struct {
		a    time.Time
		b    time.Time
		name string
		want int
	}{
		{name: "equal times", a: now, b: now, want: 0},
		{name: "a before b", a: earlier, b: later, want: -1},
		{name: "a after b", a: later, b: earlier, want: 1},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := compareTimes(tc.a, tc.b)
			assert.Equal(t, tc.want, got, "compareTimes()")
		})
	}
}

func TestCompareBools(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		a    bool
		b    bool
		want int
	}{
		{name: "both true", a: true, b: true, want: 0},
		{name: "both false", a: false, b: false, want: 0},
		{name: "false before true", a: false, b: true, want: -1},
		{name: "true after false", a: true, b: false, want: 1},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := compareBools(tc.a, tc.b)
			assert.Equal(t, tc.want, got, "compareBools(%v, %v)", tc.a, tc.b)
		})
	}
}

func TestToString(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		value any
		want  string
	}{
		{name: "nil returns empty", value: nil, want: ""},
		{name: "string passthrough", value: "hello", want: "hello"},
		{name: "bool true", value: true, want: "true"},
		{name: "bool false", value: false, want: "false"},
		{name: "int value", value: 65, want: "A"},
		{name: "unsupported type returns empty", value: 3.14, want: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := toString(tc.value)
			assert.Equal(t, tc.want, got, "toString(%v)", tc.value)
		})
	}
}

func TestCompareValues(t *testing.T) {
	t.Parallel()

	now := time.Now()
	earlier := now.Add(-time.Hour)

	tests := []struct {
		a    any
		b    any
		name string
		want int
	}{
		{name: "both nil", a: nil, b: nil, want: 0},
		{name: "a nil b not nil", a: nil, b: "hello", want: -1},
		{name: "a not nil b nil", a: "hello", b: nil, want: 1},
		{name: "string comparison", a: "apple", b: "banana", want: -1},
		{name: "number comparison", a: 100, b: 200, want: -1},
		{name: "time comparison", a: earlier, b: now, want: -1},
		{name: "bool comparison", a: false, b: true, want: -1},
		{name: "mixed types fall back to string", a: true, b: "true", want: 0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := compareValues(tc.a, tc.b)
			assert.Equal(t, tc.want, got, "compareValues(%v, %v)", tc.a, tc.b)
		})
	}
}

func TestCompareField(t *testing.T) {
	t.Parallel()

	tests := []struct {
		a    *ContentItem
		b    *ContentItem
		name string
		want int
	}{
		{
			name: "both missing field",
			a:    createTestItem("1", map[string]any{}),
			b:    createTestItem("2", map[string]any{}),
			want: 0,
		},
		{
			name: "a missing field sorts first",
			a:    createTestItem("1", map[string]any{}),
			b:    createTestItem("2", map[string]any{"title": "hello"}),
			want: -1,
		},
		{
			name: "b missing field sorts first",
			a:    createTestItem("1", map[string]any{"title": "hello"}),
			b:    createTestItem("2", map[string]any{}),
			want: 1,
		},
		{
			name: "equal values",
			a:    createTestItem("1", map[string]any{"title": "same"}),
			b:    createTestItem("2", map[string]any{"title": "same"}),
			want: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := compareField(tc.a, tc.b, "title")
			assert.Equal(t, tc.want, got, "compareField()")
		})
	}
}

func TestPaginateItems_LimitOnly(t *testing.T) {
	items := make([]*ContentItem, 20)
	for i := range 20 {
		items[i] = createTestItem(string(rune(i)), map[string]any{"index": i})
	}

	result := PaginateItems(items, &PaginationOptions{
		Limit: 5,
	})

	assert.Len(t, result, 5)
}

func TestPaginateItems_EmptySlice(t *testing.T) {
	result := PaginateItems([]*ContentItem{}, &PaginationOptions{
		Page:     1,
		PageSize: 10,
	})

	assert.Empty(t, result)
}

func TestPaginateItems_InvalidPagination(t *testing.T) {
	items := make([]*ContentItem, 10)
	for i := range 10 {
		items[i] = createTestItem(string(rune(i)), map[string]any{"index": i})
	}

	result := PaginateItems(items, &PaginationOptions{})

	assert.Len(t, result, 10, "Expected original 10 items")
}

func TestCalculatePaginationMeta_NilPagination(t *testing.T) {
	meta := CalculatePaginationMeta(25, nil)

	assert.Equal(t, 1, meta.CurrentPage)
	assert.Equal(t, 1, meta.TotalPages)
	assert.Equal(t, 25, meta.PageSize)
	assert.False(t, meta.HasNextPage, "Expected HasNextPage to be false")
	assert.False(t, meta.HasPrevPage, "Expected HasPrevPage to be false")
}

func TestCalculatePaginationMeta_ZeroPageDefaultsToOne(t *testing.T) {
	meta := CalculatePaginationMeta(25, &PaginationOptions{
		Page:     0,
		PageSize: 10,
	})

	assert.Equal(t, 1, meta.CurrentPage)
}

func TestSortItems_RandomOrder(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name      string
		itemCount int
	}{
		{name: "empty slice", itemCount: 0},
		{name: "single item", itemCount: 1},
		{name: "two items", itemCount: 2},
		{name: "many items", itemCount: 200},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			items := make([]*ContentItem, testCase.itemCount)
			for index := range testCase.itemCount {
				items[index] = createTestItem(strconv.Itoa(index), map[string]any{"index": index})
			}
			original := slices.Clone(items)

			SortItems(items, []SortOption{{Field: "index", Order: SortRandom}})

			assert.ElementsMatch(t, original, items, "a random sort must be a permutation of the input")
		})
	}
}

func TestShuffleItems_ProducesDifferentOrders(t *testing.T) {
	t.Parallel()

	items := make([]*ContentItem, 50)
	for index := range items {
		items[index] = createTestItem(strconv.Itoa(index), map[string]any{"index": index})
	}
	original := slices.Clone(items)

	shuffled := false
	for range 10 {
		candidate := slices.Clone(original)
		shuffleItems(candidate)
		require.ElementsMatch(t, original, candidate)
		if !slices.Equal(original, candidate) {
			shuffled = true
		}
	}

	assert.True(t, shuffled, "ten shuffles of fifty items should not all keep the original order")
}

func TestBoundedIndex(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name  string
		bound uint64
	}{
		{name: "bound of one always yields zero", bound: 1},
		{name: "small bound", bound: 7},
		{name: "power of two bound", bound: 64},
		{name: "large bound", bound: 1 << 40},
		{name: "maximum bound", bound: math.MaxUint64},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			source := mathrand.NewChaCha8([32]byte{1, 2, 3})
			for range 1000 {
				assert.Less(t, boundedIndex(source, testCase.bound), testCase.bound)
			}
		})
	}
}

func TestPaginateItems_Page0WithPageSize(t *testing.T) {
	t.Parallel()

	items := make([]*ContentItem, 10)
	for i := range 10 {
		items[i] = createTestItem(string(rune(i)), map[string]any{"index": i})
	}

	result := PaginateItems(items, &PaginationOptions{Page: 0, PageSize: 10})
	assert.Len(t, result, 10, "Expected all 10 items (Page=0 is invalid)")
}

func TestPaginateItems_OffsetExceedsTotal(t *testing.T) {
	t.Parallel()

	items := make([]*ContentItem, 5)
	for i := range 5 {
		items[i] = createTestItem(string(rune(i)), map[string]any{"index": i})
	}

	result := PaginateItems(items, &PaginationOptions{Offset: 10, Limit: 5})
	assert.Empty(t, result, "Expected 0 items when offset exceeds total")
}

func TestPaginateItems_OffsetClipsEnd(t *testing.T) {
	t.Parallel()

	items := make([]*ContentItem, 10)
	for i := range 10 {
		items[i] = createTestItem(string(rune(i)), map[string]any{"index": i})
	}

	result := PaginateItems(items, &PaginationOptions{Offset: 7, Limit: 10})
	require.Len(t, result, 3, "Expected 3 items (10 - 7)")
	assert.Equal(t, 7, result[0].Metadata["index"], "first item index")
}
